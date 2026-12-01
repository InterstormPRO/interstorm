import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Meeting } from "@/lib/meeting-api";

const mocks = vi.hoisted(() => ({
	createMeeting: vi.fn(),
	updateMeeting: vi.fn(),
	attachProtocolToTask: vi.fn(),
	navigate: vi.fn(),
}));

vi.mock("@tanstack/react-router", () => ({
	useNavigate: () => mocks.navigate,
}));
vi.mock("@/hooks/use-task-picker-search", () => ({
	useTaskPickerSearch: () => ({
		search: "",
		setSearch: vi.fn(),
		isSearching: true,
		results: [
			{
				id: "task-2",
				task_number: 2,
				title: "Second task",
				due_date: "2026-02-03",
				due_time: "14:30",
			},
			{ id: "task-1", task_number: 1, title: "Source task" },
		],
		pagination: { hasMore: false, isLoadingMore: false, onLoadMore: vi.fn() },
	}),
}));
vi.mock("@/lib/meeting-api", async (importOriginal) => {
	const actual = await importOriginal<typeof import("@/lib/meeting-api")>();
	return {
		...actual,
		createMeeting: mocks.createMeeting,
		updateMeeting: mocks.updateMeeting,
		attachProtocolToTask: mocks.attachProtocolToTask,
	};
});

import { MeetingAttachDialog } from "./meeting-attach-dialog";
import { MeetingCreateDialog } from "./meeting-create-dialog";
import { MeetingTaskLinkDialog } from "./meeting-task-link-dialog";

function wrapper({ children }: { children: ReactNode }) {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
	});
	return <QueryClientProvider client={client}>{children}</QueryClientProvider>;
}

const meeting: Meeting = {
	id: "meeting-1",
	project_id: "project-1",
	title: "Planning",
	description: "",
	scheduled_at: "2026-01-01T10:00:00Z",
	duration_minutes: 60,
	room_name: "random-room",
	status: "ended",
	recording_status: "ready",
	transcription_status: "ready",
	protocol_attachment_status: "ready",
	protocol_generation_status: "ready",
	processing_attempts: 1,
	created_at: "2026-01-01T09:00:00Z",
	updated_at: "2026-01-01T11:00:00Z",
};

beforeEach(() => {
	mocks.createMeeting.mockReset();
	mocks.updateMeeting.mockReset();
	mocks.attachProtocolToTask.mockReset();
	mocks.navigate.mockReset();
});

describe("meeting forms", () => {
	it("creates a scheduled meeting from its source task", async () => {
		mocks.createMeeting.mockResolvedValue(meeting);
		render(
			<MeetingCreateDialog
				projectId="project-1"
				open
				onOpenChange={vi.fn()}
				sourceTask={{ id: "task-1", title: "Source task" }}
			/>,
			{ wrapper },
		);
		await userEvent.click(
			screen.getByRole("switch", { name: "Schedule for later" }),
		);
		await userEvent.click(screen.getByRole("button", { name: "Create" }));
		await waitFor(() => expect(mocks.createMeeting).toHaveBeenCalledOnce());
		expect(mocks.createMeeting).toHaveBeenCalledWith(
			"project-1",
			expect.objectContaining({
				title: "Source task",
				source_task_id: "task-1",
				scheduled_at: expect.any(String),
			}),
		);
		expect(mocks.navigate).toHaveBeenCalledWith(
			expect.objectContaining({
				params: { projectId: "project-1", meetingId: "meeting-1" },
			}),
		);
	});

	it("starts the meeting at the source task's due moment", async () => {
		mocks.createMeeting.mockResolvedValue(meeting);
		render(
			<MeetingCreateDialog
				projectId="project-1"
				open
				onOpenChange={vi.fn()}
				sourceTask={{
					id: "task-1",
					title: "Source task",
					due_date: "2026-02-03",
					due_time: "14:30",
				}}
			/>,
			{ wrapper },
		);
		// The schedule switch is already on and the moment comes from the task,
		// so the form needs no extra click to be realistic.
		expect(screen.getByLabelText("Date and time")).toHaveValue(
			"2026-02-03T14:30",
		);
		await userEvent.click(screen.getByRole("button", { name: "Create" }));
		await waitFor(() => expect(mocks.createMeeting).toHaveBeenCalledOnce());
		expect(mocks.createMeeting).toHaveBeenCalledWith(
			"project-1",
			expect.objectContaining({
				source_task_id: "task-1",
				scheduled_at: new Date("2026-02-03T14:30").toISOString(),
			}),
		);
	});

	it("relinks a meeting to another task and copies its due moment", async () => {
		mocks.updateMeeting.mockResolvedValue(meeting);
		render(
			<MeetingTaskLinkDialog
				projectId="project-1"
				meeting={{ ...meeting, status: "scheduled" }}
				open
				onOpenChange={vi.fn()}
			/>,
			{ wrapper },
		);
		await userEvent.click(screen.getByRole("button", { name: /Second task/ }));
		await userEvent.click(screen.getByRole("button", { name: "Link task" }));
		await waitFor(() => expect(mocks.updateMeeting).toHaveBeenCalledOnce());
		expect(mocks.updateMeeting).toHaveBeenCalledWith("project-1", "meeting-1", {
			source_task_id: "task-2",
			scheduled_at: new Date("2026-02-03T14:30").toISOString(),
		});
	});

	it("attaches the protocol once and disables already attached tasks", async () => {
		mocks.attachProtocolToTask.mockResolvedValue({ id: "attachment-1" });
		render(
			<MeetingAttachDialog
				projectId="project-1"
				meeting={meeting}
				attachments={[
					{
						id: "attachment-1",
						task_id: "task-1",
						protocol_file_id: "file-1",
						created_at: "2026-01-01T11:00:00Z",
						updated_at: "2026-01-01T11:00:00Z",
					},
				]}
				open
				onOpenChange={vi.fn()}
			/>,
			{ wrapper },
		);
		expect(
			screen.getAllByRole("button", { name: "Attach protocol" })[1],
		).toBeDisabled();
		await userEvent.click(
			screen.getAllByRole("button", { name: "Attach protocol" })[0],
		);
		await waitFor(() =>
			expect(mocks.attachProtocolToTask).toHaveBeenCalledWith(
				"project-1",
				"meeting-1",
				"task-2",
				false,
			),
		);
	});
});
