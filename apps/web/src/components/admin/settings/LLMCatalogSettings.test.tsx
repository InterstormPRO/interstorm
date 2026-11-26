import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { LLMCatalog, UpdateLLMCatalogInput } from "@/lib/llm-catalog-api";
import { renderWithQueries } from "@/test/render-with-queries";
import { LLMCatalogSettings } from "./LLMCatalogSettings";

const http = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }));
vi.mock("@/lib/api-client", () => ({ apiClient: { instance: http } }));

const defaults: LLMCatalog = {
	providers: [
		{
			key: "anthropic",
			base_url: "https://api.anthropic.com",
			enabled: true,
			models: ["claude-sonnet"],
			default_models: ["claude-sonnet"],
		},
		{
			key: "openai",
			base_url: "https://api.openai.com/v1",
			enabled: true,
			models: ["gpt-5"],
			default_models: ["gpt-5"],
		},
	],
	updated_at: "2026-01-01T00:00:00.000Z",
	updated_by: null,
};

function savedCatalog(input: UpdateLLMCatalogInput): LLMCatalog {
	const disabled = new Set(input.disabled_providers);
	return {
		...defaults,
		providers: defaults.providers.map((provider) => ({
			...provider,
			enabled: !disabled.has(provider.key),
			models: input.model_overrides[provider.key] ?? provider.default_models,
		})),
	};
}

beforeEach(() => {
	vi.clearAllMocks();
	http.get.mockResolvedValue({ data: { data: defaults } });
	http.put.mockImplementation(
		async (_url: string, input: UpdateLLMCatalogInput) => ({
			data: { data: savedCatalog(input) },
		}),
	);
});

describe("LLMCatalogSettings", () => {
	it("loads, searches, toggles providers, edits models and saves overrides", async () => {
		const user = userEvent.setup();
		const { client } = renderWithQueries(<LLMCatalogSettings />);
		const invalidate = vi.spyOn(client, "invalidateQueries");

		expect(
			await screen.findByRole("heading", { name: "LLM providers & models" }),
		).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Save changes" })).toBeDisabled();
		expect(
			screen.getByText(/existing agents keep their current provider/i),
		).toBeInTheDocument();

		await user.type(
			screen.getByRole("textbox", { name: "Search by provider or base URL…" }),
			"openai",
		);
		expect(
			screen.queryByRole("button", { name: "anthropic" }),
		).not.toBeInTheDocument();
		await user.click(screen.getByRole("button", { name: "openai" }));
		expect(screen.getByRole("heading", { name: "openai" })).toBeInTheDocument();

		await user.click(screen.getByRole("switch", { name: "Disable openai" }));
		const modelInput = screen.getByRole("textbox", {
			name: "Provider model ID",
		});
		await user.type(modelInput, "  gpt-5.1  ");
		await user.click(screen.getByRole("button", { name: "Add model" }));
		expect(screen.getByText("gpt-5.1")).toBeInTheDocument();

		await user.type(modelInput, "gpt-5");
		await user.click(screen.getByRole("button", { name: "Add model" }));
		expect(screen.getByRole("alert", { name: "" })).toHaveTextContent(
			"That model is already active for this provider.",
		);

		await user.click(screen.getByRole("button", { name: "Remove gpt-5" }));
		await user.click(screen.getByRole("button", { name: "Save changes" }));

		await waitFor(() =>
			expect(http.put).toHaveBeenCalledWith("/admin/settings/llm-catalog", {
				disabled_providers: ["openai"],
				model_overrides: { openai: ["gpt-5.1"] },
			}),
		);
		expect(await screen.findByText("Catalog saved.")).toBeInTheDocument();
		expect(invalidate).toHaveBeenCalledWith({
			queryKey: ["admin", "settings", "llm-catalog"],
		});
		expect(invalidate).toHaveBeenCalledWith({
			queryKey: ["agents", "llm-models"],
		});
	});

	it("discards unsaved provider and model edits", async () => {
		const user = userEvent.setup();
		renderWithQueries(<LLMCatalogSettings />);
		await screen.findByRole("heading", { name: "anthropic" });

		await user.click(screen.getByRole("switch", { name: "Disable anthropic" }));
		await user.type(
			screen.getByRole("textbox", { name: "Provider model ID" }),
			"claude-new",
		);
		await user.click(screen.getByRole("button", { name: "Add model" }));
		expect(screen.getByText("You have unsaved changes.")).toBeInTheDocument();

		await user.click(screen.getByRole("button", { name: "Discard changes" }));

		expect(
			screen.getByRole("switch", { name: "Disable anthropic" }),
		).toBeChecked();
		expect(screen.queryByText("claude-new")).not.toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Save changes" })).toBeDisabled();
	});

	it("resets all providers and models to defaults and saves empty overrides", async () => {
		const user = userEvent.setup();
		http.get.mockResolvedValue({
			data: {
				data: {
					...defaults,
					providers: [
						{
							...defaults.providers[0],
							enabled: false,
							models: [],
						},
						{
							...defaults.providers[1],
							models: ["gpt-custom"],
						},
					],
				},
			},
		});
		renderWithQueries(<LLMCatalogSettings />);
		await screen.findByRole("heading", { name: "anthropic" });

		await user.click(screen.getByRole("button", { name: "Reset to defaults" }));
		expect(
			screen.getByRole("switch", { name: "Disable anthropic" }),
		).toBeChecked();
		expect(screen.getByText("claude-sonnet")).toBeInTheDocument();
		await user.click(screen.getByRole("button", { name: "Save changes" }));

		await waitFor(() =>
			expect(http.put).toHaveBeenCalledWith("/admin/settings/llm-catalog", {
				disabled_providers: [],
				model_overrides: {},
			}),
		);
	});

	it("blocks saving when no provider remains enabled", async () => {
		const user = userEvent.setup();
		renderWithQueries(<LLMCatalogSettings />);
		await screen.findByRole("heading", { name: "anthropic" });

		await user.click(screen.getByRole("switch", { name: "Disable anthropic" }));
		await user.click(screen.getByRole("button", { name: "openai" }));
		await user.click(screen.getByRole("switch", { name: "Disable openai" }));

		expect(
			screen.getByText("Keep at least one provider enabled."),
		).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Save changes" })).toBeDisabled();
	});

	it("shows a load error", async () => {
		http.get.mockRejectedValueOnce(new Error("offline"));
		renderWithQueries(<LLMCatalogSettings />);
		expect(
			await screen.findByText("Failed to load the LLM catalog."),
		).toBeInTheDocument();
	});
});
