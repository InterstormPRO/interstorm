import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Meeting } from "@/lib/meeting-api";

const mocks = vi.hoisted(() => ({
	createMeeting: vi.fn(),
	updateMeeting: vi.fn(),
	attachProtocolToTask: vi.fn(),
	navigate: vi.fn(),
	capabilities: vi.fn(),
	projects: vi.fn(),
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
		// The dialog checks rights lazily, only for the project it was given, so
		// the test drives the answer instead of a server.
		meetingCapabilitiesQueryOptions: (projectId: string) => ({
			queryKey: ["test", "capabilities", projectId],
			queryFn: () => mocks.capabilities(projectId),
			staleTime: 0,
			retry: false,
		}),
	};
});

vi.mock("@/lib/project-api", async (importOriginal) => {
	const actual = await importOriginal<typeof import("@/lib/project-api")>();
	return {
		...actual,
		projectsLookupInfiniteQueryOptions: () => ({
			queryKey: ["test", "projects", "lookup"],
			queryFn: () => mocks.projects(),
			initialPageParam: 1,
			getNextPageParam: () => undefined,
		}),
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
	mocks.capabilities.mockReset();
	mocks.projects.mockReset();
	mocks.projects.mockResolvedValue({
		items: [
			{ id: "proj-a", name: "Project Alpha" },
			{ id: "proj-b", name: "Project Beta" },
		],
		next_cursor: null,
	});
});

/** Base-UI renders the project picker as a combobox whose popup is a portal, so
 *  the option only exists after the trigger is clicked. */
async function pickProject(name: string) {
	await userEvent.click(screen.getAllByRole("combobox")[0]);
	await userEvent.click(
		within(await screen.findByRole("listbox")).getByRole("option", { name }),
	);
}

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

	describe("without a project from the caller", () => {
		it("names what is missing before a project is picked", () => {
			render(<MeetingCreateDialog open onOpenChange={vi.fn()} />, { wrapper });
			expect(
				screen.getByText("Pick the project this meeting belongs to."),
			).toBeInTheDocument();
			expect(screen.getByRole("button", { name: "Create" })).toBeDisabled();
			expect(mocks.capabilities).not.toHaveBeenCalled();
		});

		it("keeps creating blocked where the person has no write rights", async () => {
			mocks.capabilities.mockResolvedValue({
				enabled: true,
				can_write: false,
			});
			render(<MeetingCreateDialog open onOpenChange={vi.fn()} />, { wrapper });
			await pickProject("Project Alpha");
			await waitFor(() =>
				expect(mocks.capabilities).toHaveBeenCalledWith("proj-a"),
			);
			expect(
				screen.getByText(
					"You can't create meetings in this project. Ask its administrator for the rights.",
				),
			).toBeInTheDocument();
			await userEvent.type(screen.getByLabelText("Title"), "Kickoff");
			expect(screen.getByRole("button", { name: "Create" })).toBeDisabled();
			expect(mocks.createMeeting).not.toHaveBeenCalled();
		});

		it("says when the server runs without meetings", async () => {
			mocks.capabilities.mockResolvedValue({
				enabled: false,
				can_write: false,
			});
			render(<MeetingCreateDialog open onOpenChange={vi.fn()} />, { wrapper });
			await pickProject("Project Alpha");
			await waitFor(() =>
				expect(
					screen.getByText("Meetings are turned off on this server."),
				).toBeInTheDocument(),
			);
		});

		it("says when the rights check itself failed", async () => {
			mocks.capabilities.mockRejectedValue(new Error("network"));
			render(<MeetingCreateDialog open onOpenChange={vi.fn()} />, { wrapper });
			await pickProject("Project Alpha");
			await waitFor(() =>
				expect(
					screen.getByText(
						"Couldn't check your rights in this project. Please try again.",
					),
				).toBeInTheDocument(),
			);
		});

		it("creates the meeting in the picked project", async () => {
			mocks.capabilities.mockResolvedValue({
				enabled: true,
				can_write: true,
			});
			mocks.createMeeting.mockResolvedValue({
				...meeting,
				project_id: "proj-b",
			});
			render(<MeetingCreateDialog open onOpenChange={vi.fn()} />, { wrapper });
			await pickProject("Project Beta");
			await userEvent.type(screen.getByLabelText("Title"), "Kickoff");
			await waitFor(() =>
				expect(screen.getByRole("button", { name: "Create" })).toBeEnabled(),
			);
			await userEvent.click(screen.getByRole("button", { name: "Create" }));
			await waitFor(() => expect(mocks.createMeeting).toHaveBeenCalledOnce());
			expect(mocks.createMeeting).toHaveBeenCalledWith(
				"proj-b",
				expect.objectContaining({ title: "Kickoff" }),
			);
			expect(mocks.navigate).toHaveBeenCalledWith(
				expect.objectContaining({
					params: { projectId: "proj-b", meetingId: "meeting-1" },
				}),
			);
		});

		it("drops the linked task when the project changes", async () => {
			mocks.capabilities.mockResolvedValue({
				enabled: true,
				can_write: true,
			});
			mocks.createMeeting.mockResolvedValue(meeting);
			render(<MeetingCreateDialog open onOpenChange={vi.fn()} />, { wrapper });
			await pickProject("Project Alpha");
			await userEvent.click(
				screen.getByRole("button", { name: "Link a task" }),
			);
			await userEvent.click(
				screen.getByRole("button", { name: /Source task/ }),
			);
			expect(screen.getByText("#1 — Source task")).toBeInTheDocument();
			await pickProject("Project Beta");
			// A task of the old project would break the foreign key of the new one.
			expect(screen.queryByText("#1 — Source task")).not.toBeInTheDocument();
			expect(
				screen.getByRole("button", { name: "Link a task" }),
			).toBeInTheDocument();
			await userEvent.click(screen.getByRole("button", { name: "Create" }));
			await waitFor(() => expect(mocks.createMeeting).toHaveBeenCalledOnce());
			expect(mocks.createMeeting).toHaveBeenCalledWith(
				"proj-b",
				expect.objectContaining({
					title: "Source task",
					source_task_id: null,
				}),
			);
		});

		it("starts at the calendar slot it was opened from", () => {
			render(
				<MeetingCreateDialog
					projectId="project-1"
					open
					onOpenChange={vi.fn()}
					initialScheduledAt="2026-11-24T14:00"
				/>,
				{ wrapper },
			);
			expect(screen.getByLabelText("Date and time")).toHaveValue(
				"2026-11-24T14:00",
			);
			expect(
				screen.getByRole("switch", { name: "Schedule for later" }),
			).toBeChecked();
		});
	});
});
