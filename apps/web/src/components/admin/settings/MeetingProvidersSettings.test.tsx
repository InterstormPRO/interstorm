import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type {
	MeetingLLMSettings,
	MeetingSTTSettings,
} from "@/lib/meeting-providers-api";

const mocks = vi.hoisted(() => ({
	stt: {} as MeetingSTTSettings,
	llm: {} as MeetingLLMSettings,
	updateSTT: vi.fn(),
	updateLLM: vi.fn(),
	testSTT: vi.fn(),
	testLLM: vi.fn(),
}));

vi.mock("@/lib/meeting-providers-api", () => ({
	meetingSTTSettingsQueryOptions: {
		queryKey: ["admin", "meeting-providers", "stt"],
		queryFn: () => Promise.resolve(mocks.stt),
	},
	meetingLLMSettingsQueryOptions: {
		queryKey: ["admin", "meeting-providers", "llm"],
		queryFn: () => Promise.resolve(mocks.llm),
	},
	updateMeetingSTTSettings: mocks.updateSTT,
	updateMeetingLLMSettings: mocks.updateLLM,
	testMeetingSTTSettings: mocks.testSTT,
	testMeetingLLMSettings: mocks.testLLM,
}));

import { MeetingProvidersSettings } from "./MeetingProvidersSettings";

function wrapper({ children }: { children: ReactNode }) {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
	});
	return <QueryClientProvider client={client}>{children}</QueryClientProvider>;
}

/**
 * The card that owns the given heading, once its form has loaded — the headings
 * render before the settings arrive, so waiting on the save button is what
 * makes the two forms usable from a test.
 */
async function card(title: string) {
	const heading = await screen.findByRole("heading", { name: title });
	const section = heading.closest("section");
	if (!section) throw new Error(`no card around ${title}`);
	const form = within(section);
	await form.findByRole("button", { name: "Save" });
	return form;
}

beforeEach(() => {
	mocks.stt = {
		base_url: "https://stt.example/v1",
		model: "whisper-1",
		language: "ru",
		api_key_set: true,
	};
	mocks.llm = {
		base_url: "https://llm.example/v1",
		model: "gpt-4o-mini",
		api_key_set: false,
	};
	mocks.updateSTT.mockReset().mockResolvedValue(mocks.stt);
	mocks.updateLLM.mockReset().mockResolvedValue(mocks.llm);
	mocks.testSTT.mockReset();
	mocks.testLLM.mockReset();
});

describe("meeting provider settings", () => {
	it("shows a stored key as saved and keeps it when the field is empty", async () => {
		render(<MeetingProvidersSettings />, { wrapper });
		const stt = await card("Transcription (STT)");

		expect(
			stt.getByPlaceholderText("Saved — leave empty to keep it"),
		).toBeInTheDocument();
		await userEvent.click(stt.getByRole("button", { name: "Save" }));

		// null means "keep the stored key": the form never sees it.
		expect(mocks.updateSTT).toHaveBeenCalledWith({
			base_url: "https://stt.example/v1",
			model: "whisper-1",
			language: "ru",
			api_key: null,
		});
		expect(await stt.findByText("Saved")).toBeInTheDocument();
	});

	it("clears the stored key only when the checkbox says so", async () => {
		render(<MeetingProvidersSettings />, { wrapper });
		const stt = await card("Transcription (STT)");

		await userEvent.click(
			stt.getByRole("checkbox", { name: "Clear the stored key" }),
		);
		await userEvent.click(stt.getByRole("button", { name: "Save" }));

		expect(mocks.updateSTT).toHaveBeenCalledWith({
			base_url: "https://stt.example/v1",
			model: "whisper-1",
			language: "ru",
			api_key: "",
		});
	});

	it("saves the protocol provider without touching the transcription one", async () => {
		render(<MeetingProvidersSettings />, { wrapper });
		const llm = await card("Protocols (LLM)");

		await userEvent.click(llm.getByRole("button", { name: "Save" }));

		expect(mocks.updateLLM).toHaveBeenCalledWith({
			base_url: "https://llm.example/v1",
			model: "gpt-4o-mini",
			api_key: null,
		});
		expect(mocks.updateSTT).not.toHaveBeenCalled();
	});

	it("reports a working connection without saving the form", async () => {
		mocks.testSTT.mockResolvedValue({ ok: true, detail: "", latency_ms: 180 });
		render(<MeetingProvidersSettings />, { wrapper });
		const stt = await card("Transcription (STT)");

		await userEvent.click(stt.getByRole("button", { name: "Test connection" }));

		expect(
			await stt.findByText("Connection works (180 ms)."),
		).toBeInTheDocument();
		expect(mocks.updateSTT).not.toHaveBeenCalled();
	});

	it("shows the provider's own complaint when the probe fails", async () => {
		mocks.testLLM.mockResolvedValue({
			ok: false,
			detail: "401 invalid api key",
			latency_ms: 24,
		});
		render(<MeetingProvidersSettings />, { wrapper });
		const llm = await card("Protocols (LLM)");

		await userEvent.click(llm.getByRole("button", { name: "Test connection" }));

		expect(await llm.findByText(/401 invalid api key/)).toBeInTheDocument();
	});
});
