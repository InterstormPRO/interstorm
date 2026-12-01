import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { renderWithQueries } from "@/test/render-with-queries";
import { CostDisplaySettings } from "./CostDisplaySettings";

const http = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn() }));
vi.mock("@/lib/api-client", () => ({ apiClient: { instance: http } }));

/** What a workspace that never touched the section reads as. */
const SAVED = {
	cost_currency: "USD",
	cost_usd_factor: 1,
	cost_rub_per_usd: null,
	updated_at: "2026-01-01T00:00:00.000Z",
	updated_by_name: "Aleksey",
};

beforeEach(() => {
	vi.clearAllMocks();
	http.get.mockResolvedValue({ data: { data: SAVED } });
	http.put.mockImplementation(async (_url: string, body: unknown) => ({
		data: { data: { ...SAVED, ...(body as object) } },
	}));
});

describe("CostDisplaySettings", () => {
	it("names who last saved the modifiers", async () => {
		renderWithQueries(<CostDisplaySettings />);
		expect(await screen.findByText(/updated by aleksey/i)).toBeInTheDocument();
	});

	// The same guard the rest of the admin form uses: an unchanged section has
	// nothing to write, so the button never fires a redundant PUT.
	it("disables Save while nothing has changed", async () => {
		renderWithQueries(<CostDisplaySettings />);
		const save = await screen.findByRole("button", { name: /save changes/i });
		expect(save).toBeDisabled();
	});

	it("sends the whole section on save", async () => {
		const user = userEvent.setup();
		renderWithQueries(<CostDisplaySettings />);

		const factor = await screen.findByLabelText(/dollar coefficient/i);
		await user.clear(factor);
		await user.type(factor, "1.4");
		await user.click(screen.getByRole("button", { name: /save changes/i }));

		await waitFor(() =>
			expect(http.put).toHaveBeenCalledWith("/admin/settings/cost-display", {
				cost_currency: "USD",
				cost_usd_factor: 1.4,
				cost_rub_per_usd: null,
			}),
		);
	});

	// The pair the server refuses too: rubles with no rate would leave every
	// member's spend column showing "—", so the form never offers it.
	it("refuses rubles until a rate is entered, then saves both", async () => {
		const user = userEvent.setup();
		renderWithQueries(<CostDisplaySettings />);

		await user.click(await screen.findByRole("button", { name: /^rubles$/i }));
		expect(
			await screen.findByText(/enter a rubles-per-dollar rate/i),
		).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: /save changes/i }),
		).toBeDisabled();

		await user.type(screen.getByLabelText(/rubles per dollar/i), "92.5");
		await user.click(screen.getByRole("button", { name: /save changes/i }));

		await waitFor(() =>
			expect(http.put).toHaveBeenCalledWith("/admin/settings/cost-display", {
				cost_currency: "RUB",
				cost_usd_factor: 1,
				cost_rub_per_usd: 92.5,
			}),
		);
	});

	// Bound enforcement mirrors the migration's CHECK and the service, stated in
	// the message so a typo is explainable.
	it("blocks an out-of-range coefficient with the range", async () => {
		const user = userEvent.setup();
		renderWithQueries(<CostDisplaySettings />);

		const factor = await screen.findByLabelText(/dollar coefficient/i);
		await user.clear(factor);
		await user.type(factor, "50");

		expect(await screen.findByText(/between 0\.1 and 10/i)).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: /save changes/i }),
		).toBeDisabled();
	});
});
