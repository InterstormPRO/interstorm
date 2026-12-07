import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { DocautoProviderSettings } from "@/lib/docauto-api";
import { renderWithQueries } from "@/test/render-with-queries";
import { DocautoProvidersSettings } from "./DocautoProvidersSettings";

const http = vi.hoisted(() => ({
	get: vi.fn(),
	put: vi.fn(),
	post: vi.fn(),
}));
vi.mock("@/lib/api-client", () => ({ apiClient: { instance: http } }));

const stored: DocautoProviderSettings = {
	extract_source: "env",
	extract_base_url: "",
	extract_model: "",
	has_api_key: false,
	updated_at: "2026-01-01T00:00:00.000Z",
	updated_by: null,
	recognition: [
		{ name: "doc_worker", configured: false, note: "DOC_WORKER_URL" },
		{
			name: "ocr",
			configured: true,
			note: "DOCAUTO_OCR_ENDPOINT, DOCAUTO_OCR_API_KEY",
		},
		{
			name: "vision",
			configured: false,
			note: "DOCAUTO_LLM_BASE_URL, DOCAUTO_VISION_MODEL",
		},
		{ name: "digital", configured: true },
	],
};

beforeEach(() => {
	vi.clearAllMocks();
	http.get.mockResolvedValue({ data: { data: stored } });
	http.put.mockImplementation(async (_url: string, input: unknown) => ({
		data: { data: { ...stored, ...(input as object) } },
	}));
	http.post.mockResolvedValue({
		data: { data: { ok: false, detail: "no model configured", latency_ms: 7 } },
	});
});

describe("DocautoProvidersSettings", () => {
	it("shows the stored source and the recognition tiers with their variables", async () => {
		renderWithQueries(<DocautoProvidersSettings />);

		expect(
			await screen.findByRole("heading", { name: "Extraction (model)" }),
		).toBeInTheDocument();
		// The label row is the radio's accessible name, hint included.
		expect(
			screen.getByRole("radio", { name: /server environment/i }),
		).toBeChecked();
		// Recognition is reported, not editable: what matters is that an admin
		// sees which tier is off and what switches it on.
		expect(screen.getByText("Document worker")).toBeInTheDocument();
		expect(screen.getByText("DOC_WORKER_URL")).toBeInTheDocument();
		expect(
			screen.getByText(
				/carries its own text, so it is read even when every tier/,
			),
		).toBeInTheDocument();
	});

	it("reveals the own-provider fields and saves them without touching the key", async () => {
		const user = userEvent.setup();
		const { client } = renderWithQueries(<DocautoProvidersSettings />);
		await screen.findByRole("heading", { name: "Extraction (model)" });

		expect(screen.queryByLabelText("Base URL")).not.toBeInTheDocument();
		await user.click(
			screen.getByRole("radio", { name: /block's own provider/i }),
		);

		await user.type(
			screen.getByLabelText("Base URL"),
			"https://api.example.com/v1",
		);
		await user.type(screen.getByLabelText("Model"), "gpt-4o-mini");
		await user.click(screen.getByRole("button", { name: "Save" }));

		await waitFor(() =>
			expect(http.put).toHaveBeenCalledWith(
				"/admin/settings/docauto-providers",
				{
					extract_source: "own",
					extract_base_url: "https://api.example.com/v1",
					extract_model: "gpt-4o-mini",
					api_key: null,
				},
			),
		);
		expect(await screen.findByText("Saved.")).toBeInTheDocument();
		expect(client.getQueryData(["admin", "docauto-providers"])).toMatchObject({
			extract_model: "gpt-4o-mini",
		});
	});

	it("reports a failing probe inline instead of as a page error", async () => {
		const user = userEvent.setup();
		renderWithQueries(<DocautoProvidersSettings />);
		await screen.findByRole("heading", { name: "Extraction (model)" });

		await user.click(
			screen.getByRole("radio", { name: /block's own provider/i }),
		);
		await user.click(screen.getByRole("button", { name: "Test" }));

		expect(await screen.findByRole("alert")).toHaveTextContent(
			"no model configured",
		);
		expect(http.post).toHaveBeenCalledWith(
			"/admin/settings/docauto-providers/test",
			expect.objectContaining({ extract_source: "own" }),
		);
	});

	it("keeps a stored key out of the form unless it is cleared", async () => {
		const user = userEvent.setup();
		http.get.mockResolvedValue({
			data: { data: { ...stored, has_api_key: true } },
		});
		renderWithQueries(<DocautoProvidersSettings />);
		await screen.findByRole("heading", { name: "Extraction (model)" });

		await user.click(
			screen.getByRole("radio", { name: /block's own provider/i }),
		);
		const key = screen.getByLabelText("API key");
		expect(key).toHaveValue("");
		expect(
			screen.getByPlaceholderText("Stored — leave empty to keep it"),
		).toBeInTheDocument();

		await user.click(
			screen.getByRole("checkbox", { name: /remove the stored key/i }),
		);
		await user.click(screen.getByRole("button", { name: "Save" }));
		await waitFor(() =>
			expect(http.put).toHaveBeenCalledWith(
				"/admin/settings/docauto-providers",
				expect.objectContaining({ api_key: "" }),
			),
		);
	});
});
