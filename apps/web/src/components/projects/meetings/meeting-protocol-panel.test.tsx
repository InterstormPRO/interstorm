import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type {
	Meeting,
	MeetingCapabilities,
	MeetingProtocolTemplate,
	MeetingProtocolView,
} from "@/lib/meeting-api";

const mocks = vi.hoisted(() => ({
	generate: vi.fn(),
	protocol: null as MeetingProtocolView | null,
	templates: [] as MeetingProtocolTemplate[],
	capabilities: {} as MeetingCapabilities,
}));

vi.mock("@/lib/notify", () => ({ notifyError: vi.fn() }));
// The editor has its own tests; here the panel's states are what matters.
vi.mock("@/components/projects/meetings/meeting-protocol-editor", () => ({
	MeetingProtocolEditor: () => <div data-testid="protocol-editor" />,
}));
vi.mock("@/lib/meeting-api", () => ({
	meetingQueryKeys: {
		detail: (projectId: string, meetingId: string) => [
			"projects",
			projectId,
			"meetings",
			meetingId,
		],
	},
	meetingCapabilitiesQueryOptions: (projectId: string) => ({
		queryKey: ["projects", projectId, "meetings", "capabilities"],
		queryFn: () => Promise.resolve(mocks.capabilities),
	}),
	meetingProtocolQueryOptions: (projectId: string, meetingId: string) => ({
		queryKey: ["projects", projectId, "meetings", meetingId, "protocol"],
	}),
	useMeetingProtocol: () => ({ data: mocks.protocol }),
	useProtocolTemplates: () => ({ data: { items: mocks.templates } }),
	generateMeetingProtocol: mocks.generate,
}));

import { MeetingProtocolPanel } from "./meeting-protocol-panel";

function wrapper({ children }: { children: ReactNode }) {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
	});
	return <QueryClientProvider client={client}>{children}</QueryClientProvider>;
}

function renderPanel(meeting: Meeting, canWrite = true) {
	render(
		<MeetingProtocolPanel
			projectId="project-1"
			meeting={meeting}
			canWrite={canWrite}
		/>,
		{ wrapper },
	);
}

function meeting(overrides: Partial<Meeting> = {}): Meeting {
	return {
		id: "meeting-1",
		project_id: "project-1",
		title: "Weekly sync",
		description: "",
		scheduled_at: "2026-05-04T09:00:00Z",
		duration_minutes: 30,
		room_name: "room-1",
		status: "ended",
		recording_status: "ready",
		transcription_status: "ready",
		protocol_attachment_status: "not_needed",
		protocol_generation_status: "none",
		processing_attempts: 0,
		created_at: "2026-05-04T09:00:00Z",
		updated_at: "2026-05-04T10:00:00Z",
		...overrides,
	};
}

function baseTemplate(): MeetingProtocolTemplate {
	return {
		id: "00000000-0000-0000-0000-000000000000",
		name: "Base meeting protocol",
		description: "",
		instruction: "",
		sections: [],
		is_default: false,
		built_in: true,
	};
}

function ownTemplate(): MeetingProtocolTemplate {
	return {
		id: "tpl-own",
		name: "Weekly planning",
		description: "Planning of the week",
		instruction: "Summarize the planning.",
		sections: [{ title: "Decisions", hint: "What was decided" }],
		is_default: false,
		built_in: false,
	};
}

beforeEach(() => {
	mocks.generate.mockReset();
	mocks.protocol = null;
	mocks.templates = [baseTemplate(), ownTemplate()];
	mocks.capabilities = {
		enabled: true,
		can_write: true,
		recording_enabled: true,
		transcription_enabled: true,
		stt_ready: true,
		llm_ready: true,
	};
});

describe("meeting protocol panel", () => {
	it("asks for a transcript before a protocol can be created", () => {
		renderPanel(meeting({ transcription_status: "pending" }));

		expect(
			screen.getAllByText(
				"A protocol can be created once the recording is transcribed.",
			).length,
		).toBeGreaterThan(0);
		expect(
			screen.getByRole("button", { name: "Create protocol and transcript" }),
		).toBeDisabled();
	});

	it("creates the protocol with the project's default template", async () => {
		mocks.templates = [baseTemplate(), { ...ownTemplate(), is_default: true }];
		renderPanel(meeting());

		const button = screen.getByRole("button", {
			name: "Create protocol and transcript",
		});
		expect(button).toBeEnabled();
		await userEvent.click(button);

		expect(mocks.generate).toHaveBeenCalledWith(
			"project-1",
			"meeting-1",
			"tpl-own",
		);
	});

	it("lets the API pick the template when only the base one exists", async () => {
		mocks.templates = [baseTemplate()];
		renderPanel(meeting());

		await userEvent.click(
			screen.getByRole("button", { name: "Create protocol and transcript" }),
		);

		// A null template means "the project default, then the base one".
		expect(mocks.generate).toHaveBeenCalledWith("project-1", "meeting-1", null);
	});

	it("shows a generation in flight instead of offering a second request", () => {
		mocks.protocol = {
			markdown: "",
			template_name: "",
			generation_status: "queued",
			notice: "",
		};
		renderPanel(meeting({ protocol_generation_status: "queued" }));

		expect(
			screen.getByText(/The protocol is being written from the transcript/),
		).toBeInTheDocument();
		// While a generation runs the button carries a spinner, whose own
		// accessibility label joins the name.
		expect(
			screen.getByRole("button", { name: /Create protocol and transcript/ }),
		).toBeDisabled();
	});

	it("explains a protocol that fell back to the base template", () => {
		mocks.protocol = {
			markdown: "# Protocol",
			template_id: null,
			template_name: "Base meeting protocol",
			generation_status: "ready",
			notice: "the protocol provider is not configured",
		};
		renderPanel(meeting({ protocol_generation_status: "ready" }));

		expect(
			screen.getByText(
				"Showing the base protocol: the protocol provider is not configured",
			),
		).toBeInTheDocument();
		expect(screen.getByTestId("protocol-editor")).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Regenerate" })).toBeEnabled();
	});

	it("warns that the provider is missing while nothing is written yet", async () => {
		mocks.capabilities = { ...mocks.capabilities, llm_ready: false };
		renderPanel(meeting());

		expect(
			await screen.findByText(
				/The protocol provider is not configured, so a base protocol is created/,
			),
		).toBeInTheDocument();
	});

	it("regenerates with the template picked in the panel", async () => {
		mocks.protocol = {
			markdown: "# Protocol",
			template_id: null,
			template_name: "",
			generation_status: "ready",
			notice: "",
		};
		renderPanel(meeting({ protocol_generation_status: "ready" }));

		await userEvent.click(screen.getAllByRole("combobox")[0]);
		await userEvent.click(
			within(await screen.findByRole("listbox")).getByRole("option", {
				name: "Weekly planning",
			}),
		);
		await userEvent.click(screen.getByRole("button", { name: "Regenerate" }));

		expect(mocks.generate).toHaveBeenCalledWith(
			"project-1",
			"meeting-1",
			"tpl-own",
		);
	});

	it("reports a generation that is already running", async () => {
		mocks.generate.mockRejectedValue({
			response: { data: { error_code: "MEETING_PROTOCOL_BUSY" } },
		});
		renderPanel(meeting());

		await userEvent.click(
			screen.getByRole("button", { name: "Create protocol and transcript" }),
		);

		expect(
			await screen.findByText(
				"A protocol is already being written for this meeting.",
			),
		).toBeInTheDocument();
	});
});
