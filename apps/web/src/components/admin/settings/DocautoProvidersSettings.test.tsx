import { screen, waitFor, within } from "@testing-library/react";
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

/**
 * A row as the API returns it: the resolved tier states next to the stored settings,
 * and no secret anywhere — only the `*_set` flags.
 */
const stored: DocautoProviderSettings = {
	extract_source: "env",
	extract_base_url: "",
	extract_model: "",
	has_api_key: false,
	extract_timeout_seconds: 0,
	updated_at: "2026-01-01T00:00:00.000Z",
	updated_by: null,
	recognition: {
		tiers: [
			{
				name: "doc_worker",
				source: "env",
				state: "incomplete",
				configured: false,
				note: "DOC_WORKER_URL",
			},
			{
				name: "ocr",
				source: "env",
				state: "ready",
				configured: true,
				note: "DOCAUTO_OCR_ENDPOINT, DOCAUTO_OCR_API_KEY",
			},
			{
				name: "vision",
				source: "env",
				state: "incomplete",
				configured: false,
				note: "DOCAUTO_LLM_BASE_URL, DOCAUTO_VISION_MODEL",
			},
			{ name: "digital", source: "", state: "ready", configured: true },
		],
		worker: { source: "env", url: "", token_set: false, timeout_seconds: 0 },
		ocr: {
			source: "env",
			endpoint: "",
			api_key_set: true,
			folder_id: "",
			model: "",
			timeout_seconds: 0,
		},
		vision: {
			source: "env",
			base_url: "",
			api_key_set: false,
			model: "",
			timeout_seconds: 0,
		},
		escalation: {
			min_avg_confidence: 0.6,
			max_low_confidence_share: 0.35,
			min_word_count: 8,
		},
	},
};

beforeEach(() => {
	vi.clearAllMocks();
	http.get.mockResolvedValue({ data: { data: stored } });
	http.put.mockImplementation(async (_url: string, input: unknown) => ({
		data: { data: { ...stored, ...(input as object) } },
	}));
	http.post.mockImplementation(async (url: string) => ({
		data: {
			data: url.includes("recognition-test")
				? {
						ok: false,
						detail: "the container answered 502",
						latency_ms: 12,
					}
				: { ok: false, detail: "no model configured", latency_ms: 7 },
		},
	}));
});

/** The tier block a test is about, found by the group its heading names. */
async function tierBlock(title: string) {
	return screen.findByRole("group", { name: title });
}

describe("DocautoProvidersSettings", () => {
	it("shows both layers with the stored row's tier states", async () => {
		renderWithQueries(<DocautoProvidersSettings />);

		expect(
			await screen.findByRole("heading", { name: "Extraction (model)" }),
		).toBeInTheDocument();
		// The label row is the radio's accessible name, hint included.
		expect(
			screen.getByRole("radio", { name: /server environment/i }),
		).toBeChecked();
		expect(
			await screen.findByRole("heading", {
				name: "Recognition (how a scan becomes text)",
			}),
		).toBeInTheDocument();
		// Every tier starts where the deployment left it: three "environment"
		// choices, and the variables they read named beside the state.
		expect(
			screen.getAllByRole("radio", { name: /deployment environment/i }),
		).toHaveLength(3);
		expect(screen.getByText("DOC_WORKER_URL")).toBeInTheDocument();
		// The two states are told apart, because they need different fixes.
		expect(screen.getAllByText("Needs a value")).toHaveLength(2);
		expect(screen.getByText("Ready")).toBeInTheDocument();
		expect(
			screen.getByText(/is read without any tier, even when all three/),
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

		await waitFor(() => expect(http.put).toHaveBeenCalled());
		const [path, payload] = http.put.mock.calls[0];
		expect(path).toBe("/admin/settings/docauto-providers");
		expect(payload).toMatchObject({
			extract_source: "own",
			extract_base_url: "https://api.example.com/v1",
			extract_model: "gpt-4o-mini",
			api_key: null,
		});
		// One row, one write: the untouched tiers travel as they were stored, with
		// null secrets so saving a model cannot erase the OCR key.
		expect(payload.recognition.worker).toEqual({
			source: "env",
			url: "",
			token: null,
			timeout_seconds: 0,
		});
		expect(payload.recognition.ocr.api_key).toBeNull();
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

	it("saves a tier switched off and hides the fields that source does not read", async () => {
		// `off` is a choice, not an empty box: the payload has to carry it, and the
		// URL fields have to go, because a filled-in box for a tier no run may use
		// is a page that lies about what will happen.
		const user = userEvent.setup();
		http.get.mockResolvedValue({
			data: {
				data: {
					...stored,
					recognition: {
						...stored.recognition,
						worker: {
							source: "own",
							url: "http://doc-worker:8080",
							token_set: true,
							timeout_seconds: 45,
						},
					},
				},
			},
		});
		renderWithQueries(<DocautoProvidersSettings />);
		const block = await tierBlock("Document worker");

		expect(within(block).getByLabelText("Worker URL")).toHaveValue(
			"http://doc-worker:8080",
		);
		// A number box answers with a number, and 45 here came from the row.
		expect(within(block).getByLabelText("Timeout, seconds")).toHaveValue(45);

		await user.click(
			within(block).getByRole("radio", { name: /do not use this tier/i }),
		);
		expect(
			within(block).queryByLabelText("Worker URL"),
		).not.toBeInTheDocument();
		// A tier nobody dials has nothing to ping.
		expect(
			within(block).getByRole("button", { name: "Test worker" }),
		).toBeDisabled();

		await user.click(screen.getByRole("button", { name: "Save" }));
		await waitFor(() => expect(http.put).toHaveBeenCalled());
		const [, payload] = http.put.mock.calls[0];
		expect(payload.recognition.worker.source).toBe("off");
	});

	it("clears one tier's secret and leaves the other two alone", async () => {
		// Three accounts, three keys, one PUT. The checkbox next to a stored key is
		// the only thing that means "erase", so a blank box in another tier must not
		// read as an erasure of that one.
		const user = userEvent.setup();
		renderWithQueries(<DocautoProvidersSettings />);
		const block = await tierBlock("Cloud OCR");

		await user.click(
			within(block).getByRole("radio", { name: /own credentials/i }),
		);
		// Each tier names its own boxes: "Endpoint" here is not the worker's "URL",
		// and the words come from that tier's keys rather than one shared set.
		expect(within(block).getByLabelText("Endpoint")).toBeInTheDocument();
		expect(within(block).getByLabelText("Folder ID")).toBeInTheDocument();
		expect(within(block).getByLabelText("Model")).toBeInTheDocument();
		expect(within(block).getByLabelText("API key")).toBeInTheDocument();
		expect(
			within(block).getByPlaceholderText("Saved — leave empty to keep it"),
		).toBeInTheDocument();
		await user.click(
			within(block).getByRole("checkbox", {
				name: /remove the stored ocr key/i,
			}),
		);
		await user.click(screen.getByRole("button", { name: "Save" }));

		await waitFor(() => expect(http.put).toHaveBeenCalled());
		const [, payload] = http.put.mock.calls[0];
		expect(payload.recognition.ocr.api_key).toBe("");
		expect(payload.recognition.worker.token).toBeNull();
		expect(payload.recognition.vision.api_key).toBeNull();
	});

	it("gives the vision tier one box when it borrows, three when it does not", async () => {
		// `extraction` reads the URL and the key of the model above it, so showing an
		// empty "Base URL" box under it would advertise a field that does nothing.
		const user = userEvent.setup();
		renderWithQueries(<DocautoProvidersSettings />);
		const block = await tierBlock("Vision model");

		await user.click(
			within(block).getByRole("radio", { name: /same endpoint as the model/i }),
		);
		expect(within(block).getByLabelText("Model")).toBeInTheDocument();
		expect(within(block).getByText(/must accept images/i)).toBeInTheDocument();
		expect(within(block).queryByLabelText("Base URL")).not.toBeInTheDocument();
		expect(
			within(block).queryByPlaceholderText("Paste to store"),
		).not.toBeInTheDocument();
		expect(
			within(block).getByText(/are the extraction block/),
		).toBeInTheDocument();

		await user.click(
			within(block).getByRole("radio", { name: /own credentials/i }),
		);
		expect(within(block).getByLabelText("Base URL")).toBeInTheDocument();
		expect(within(block).getByLabelText("API key")).toBeInTheDocument();
	});

	it("shows what a tier answered to the probe, next to that tier", async () => {
		// The probe speaks about the values on the screen, and its refusal is
		// information rather than a page error: "502" belongs under the worker block.
		const user = userEvent.setup();
		renderWithQueries(<DocautoProvidersSettings />);
		const block = await tierBlock("Document worker");

		await user.click(
			within(block).getByRole("button", { name: "Test worker" }),
		);

		await waitFor(() =>
			expect(http.post).toHaveBeenCalledWith(
				"/admin/settings/docauto-providers/recognition-test",
				expect.objectContaining({ tier: "doc_worker" }),
			),
		);
		const notice = await within(block).findByRole("alert");
		expect(notice).toHaveTextContent("the container answered 502");
		// The other tiers keep their own silence: one tier's failure is not theirs.
		expect(screen.queryAllByRole("alert")).toHaveLength(1);
	});

	it("sends the thresholds as the numbers they are, 0 included", async () => {
		// A threshold of 0 is an administrator switching one check off, which is a
		// different answer from "I did not touch this box" — so the box has to carry
		// the typed zero rather than drop the field.
		const user = userEvent.setup();
		renderWithQueries(<DocautoProvidersSettings />);
		await screen.findByRole("heading", { name: "Escalation thresholds" });

		const words = screen.getByLabelText("Minimum words");
		await user.clear(words);
		await user.type(words, "0");
		await user.clear(screen.getByLabelText("Minimum average confidence"));
		await user.type(screen.getByLabelText("Minimum average confidence"), "0.8");
		await user.click(screen.getByRole("button", { name: "Save" }));

		await waitFor(() => expect(http.put).toHaveBeenCalled());
		const [, payload] = http.put.mock.calls[0];
		expect(payload.recognition.escalation).toEqual({
			min_avg_confidence: 0.8,
			max_low_confidence_share: 0.35,
			min_word_count: 0,
		});
	});
});
