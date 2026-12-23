import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
	navigateMock: vi.fn(),
	listAssignedTasksMock: vi.fn(),
	listWindowTasksMock: vi.fn(),
	listMeetingsMock: vi.fn(),
	listProjectsMock: vi.fn(),
}));

vi.mock("@tanstack/react-router", () => ({
	useNavigate: () => mocks.navigateMock,
}));

vi.mock("@/lib/interaction-api", async () => {
	const actual = await vi.importActual<typeof import("@/lib/interaction-api")>(
		"@/lib/interaction-api",
	);
	return {
		...actual,
		assignedTasksQueryOptions: () => ({
			queryKey: ["test", "assigned-tasks"],
			queryFn: mocks.listAssignedTasksMock,
			initialPageParam: undefined,
			getNextPageParam: (lastPage: { next_cursor?: string | null }) =>
				lastPage.next_cursor ?? undefined,
		}),
		assignedTasksWindowQueryOptions: (
			from: string,
			to: string,
			opts: { includeOverdue?: boolean; includeDone?: boolean } = {},
		) => ({
			queryKey: ["test", "assigned-tasks", "window", from, to],
			queryFn: () => mocks.listWindowTasksMock(from, to, opts),
			initialPageParam: undefined,
			getNextPageParam: (lastPage: { next_cursor?: string | null }) =>
				lastPage.next_cursor ?? undefined,
		}),
	};
});

vi.mock("@/lib/meeting-api", async () => {
	const actual =
		await vi.importActual<typeof import("@/lib/meeting-api")>(
			"@/lib/meeting-api",
		);
	return {
		...actual,
		myMeetingsInfiniteQueryOptions: (from: string, to: string) => ({
			queryKey: ["test", "my-meetings", from, to],
			queryFn: () => mocks.listMeetingsMock(from, to),
			initialPageParam: undefined,
			getNextPageParam: () => undefined,
		}),
	};
});

// The real dialog owns its own project/capability queries; the calendar only has
// to hand it the slot that was clicked, so the test reads the prefill back.
vi.mock("@/components/projects/meetings/meeting-create-dialog", () => ({
	MeetingCreateDialog: ({
		open,
		initialScheduledAt,
	}: {
		open: boolean;
		initialScheduledAt?: string;
	}) =>
		open ? <div data-testid="create-dialog">{initialScheduledAt}</div> : null,
}));

vi.mock("@/lib/project-api", async () => {
	const actual =
		await vi.importActual<typeof import("@/lib/project-api")>(
			"@/lib/project-api",
		);
	return {
		...actual,
		projectsLookupInfiniteQueryOptions: () => ({
			queryKey: ["test", "projects", "lookup"],
			queryFn: mocks.listProjectsMock,
			initialPageParam: 1,
			getNextPageParam: () => undefined,
		}),
	};
});

vi.mock("@/components/report-issue-button", () => ({
	ReportIssueButton: () => <button type="button">Report issue</button>,
}));

import { AssignedTasksCalendar } from "./assigned-tasks-calendar";

/** What the calendar is expected to ask the window read for. */
type WindowOpts = { includeOverdue?: boolean; includeDone?: boolean };

function makeTask(overrides: Record<string, unknown> = {}) {
	return {
		id: "task-1",
		project_id: "proj-a",
		title: "Do the thing",
		task_number: 1,
		importance: 0,
		custom_fields: {},
		// The assigned-to-me read carries the workflow category, so a fixture standing
		// for a real row has one. Without it the task looks like a deleted status,
		// which is deliberately never coloured as open.
		status_category: "todo",
		created_at: "2026-01-01T00:00:00Z",
		updated_at: "2026-01-01T00:00:00Z",
		...overrides,
	};
}

function makeMeeting(overrides: Record<string, unknown> = {}) {
	return {
		id: "meeting-1",
		project_id: "proj-a",
		title: "Standup",
		description: "",
		scheduled_at: new Date(2026, 10, 24, 9, 30).toISOString(),
		duration_minutes: 30,
		room_name: "room",
		status: "scheduled",
		recording_status: "idle",
		transcription_status: "pending",
		protocol_attachment_status: "not_needed",
		protocol_generation_status: "none",
		processing_attempts: 0,
		created_at: "2026-01-01T00:00:00Z",
		updated_at: "2026-01-01T00:00:00Z",
		...overrides,
	};
}

function wrapper({ children }: { children: ReactNode }) {
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
	});
	return (
		<QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
	);
}

function renderCalendar() {
	return render(<AssignedTasksCalendar />, { wrapper });
}

function dayCell(date: string): HTMLElement {
	const cell = document.querySelector<HTMLElement>(`td[data-date="${date}"]`);
	if (!cell) throw new Error(`Missing calendar cell for ${date}`);
	return cell;
}

function lane(kind: "day-meetings" | "day-tasks", date: string): HTMLElement {
	const el = document.querySelector<HTMLElement>(
		`[data-testid="${kind}-${date}"]`,
	);
	if (!el) throw new Error(`Missing ${kind} lane for ${date}`);
	return el;
}

/** The window query is date-filtered by the API, so the fake has to be too:
 *  otherwise a month switch would still see the previous month's rows. The two
 *  calendar widenings are mirrored as well, so a test cannot pass on rows the
 *  server would only send when asked for. */
function windowTasksIn(
	from: string,
	to: string,
	items: Array<Record<string, unknown>>,
	opts: { includeOverdue?: boolean; includeDone?: boolean } = {},
) {
	return {
		items: items.filter((item) => {
			const start = String(item.start_date ?? "").slice(0, 10);
			const due = String(item.due_date ?? "").slice(0, 10);
			if (!start && !due) return false;
			const done = item.status_category === "done";
			if (done && !opts.includeDone) return false;
			const fromDay = start || due;
			const toDay = due || start;
			if (fromDay <= to && from <= toDay) return true;
			// An open deadline that fell before the window is chased from the past;
			// a finished one is history, not something overdue.
			return Boolean(opts.includeOverdue && due && due < from && !done);
		}),
		page_size: 200,
		next_cursor: null,
	};
}

const NOVEMBER_TASKS = [
	makeTask({
		id: "span-task",
		title: "Multi-day task",
		start_date: "2026-11-10T00:00:00Z",
		due_date: "2026-11-12T00:00:00Z",
	}),
	makeTask({
		id: "due-task",
		title: "Due-only task",
		due_date: "2026-11-20T00:00:00Z",
	}),
	makeTask({ id: "undated-task", title: "Undated task" }),
];

beforeEach(() => {
	vi.useFakeTimers({ toFake: ["Date"] });
	vi.setSystemTime(new Date(2026, 10, 24, 12));
	mocks.navigateMock.mockReset();
	mocks.listAssignedTasksMock.mockReset();
	mocks.listWindowTasksMock.mockReset();
	mocks.listMeetingsMock.mockReset();
	mocks.listProjectsMock.mockReset();
	mocks.listProjectsMock.mockResolvedValue({
		items: [
			{
				id: "proj-a",
				name: "Project Alpha",
				task_id_prefix: "ALP",
				settings: {},
				created_at: "2026-01-01T00:00:00Z",
			},
		],
		total: 1,
		page: 1,
		page_size: 50,
	});
	mocks.listAssignedTasksMock.mockResolvedValue({
		items: [],
		page_size: 10,
		next_cursor: null,
	});
	mocks.listWindowTasksMock.mockImplementation((from: string, to: string) =>
		windowTasksIn(from, to, []),
	);
	mocks.listMeetingsMock.mockResolvedValue({
		items: [],
		page_size: 200,
		next_cursor: null,
		enabled: true,
	});
});

afterEach(() => {
	vi.useRealTimers();
});

describe("AssignedTasksCalendar", () => {
	it("shows tasks on every day of their span and keeps undated tasks separate", async () => {
		mocks.listAssignedTasksMock.mockResolvedValue({
			items: [NOVEMBER_TASKS[2]],
			page_size: 10,
			next_cursor: null,
		});
		mocks.listWindowTasksMock.mockImplementation((from: string, to: string) =>
			windowTasksIn(from, to, NOVEMBER_TASKS),
		);

		renderCalendar();
		await screen.findByTestId("assigned-tasks-calendar");

		for (const date of ["2026-11-10", "2026-11-11", "2026-11-12"]) {
			expect(
				within(dayCell(date)).getByRole("button", {
					name: /Multi-day task/,
				}),
			).toBeInTheDocument();
		}
		expect(
			within(dayCell("2026-11-09")).queryByRole("button", {
				name: /Multi-day task/,
			}),
		).not.toBeInTheDocument();
		expect(
			within(dayCell("2026-11-20")).getByRole("button", {
				name: /Due-only task/,
			}),
		).toBeInTheDocument();

		const unscheduled = screen.getByRole("region", { name: "Unscheduled" });
		expect(
			within(unscheduled).getByRole("button", { name: /Undated task/ }),
		).toBeInTheDocument();
	});

	it("puts each meeting in its own lane above the tasks of the same day", async () => {
		mocks.listWindowTasksMock.mockImplementation((from: string, to: string) =>
			windowTasksIn(from, to, [
				makeTask({
					id: "today-task",
					title: "Today task",
					due_date: "2026-11-24T00:00:00Z",
				}),
			]),
		);
		mocks.listMeetingsMock.mockResolvedValue({
			items: [makeMeeting()],
			page_size: 200,
			next_cursor: null,
			enabled: true,
		});

		renderCalendar();
		await screen.findByTestId("assigned-tasks-calendar");

		const meetings = within(lane("day-meetings", "2026-11-24"));
		const tasks = within(lane("day-tasks", "2026-11-24"));
		expect(
			meetings.getByRole("button", { name: /Standup/ }),
		).toBeInTheDocument();
		expect(meetings.getByText("09:30–10:00")).toBeInTheDocument();
		expect(
			tasks.getByRole("button", { name: /Today task/ }),
		).toBeInTheDocument();
		expect(tasks.queryByRole("button", { name: /Standup/ })).toBeNull();
	});

	it("asks the window for the overdue and finished rows, and says so in the legend", async () => {
		// One row is enough to keep the grid on screen: an entirely empty month
		// collapses into the shared "nothing assigned" state instead.
		mocks.listWindowTasksMock.mockImplementation(
			(from: string, to: string, opts?: WindowOpts) =>
				windowTasksIn(
					from,
					to,
					[
						makeTask({
							id: "due-today",
							title: "Scheduled task",
							due_date: "2026-11-24T00:00:00Z",
						}),
					],
					opts,
				),
		);

		renderCalendar();
		await screen.findByTestId("assigned-tasks-calendar");

		expect(mocks.listWindowTasksMock).toHaveBeenCalledWith(
			expect.any(String),
			expect.any(String),
			{ includeOverdue: true, includeDone: true },
		);
		// Each tone is named as well as coloured, so the grid is readable without
		// distinguishing three hues.
		for (const tone of ["overdue", "today", "done"]) {
			expect(
				document.querySelector(`span[data-tone="${tone}"]`),
			).not.toBeNull();
		}
	});

	it("lists a deadline that fell before the grid above it, coloured as overdue", async () => {
		mocks.listWindowTasksMock.mockImplementation(
			(from: string, to: string, opts?: WindowOpts) =>
				windowTasksIn(
					from,
					to,
					[
						makeTask({
							id: "late-task",
							title: "Missed deadline",
							due_date: "2026-10-20T00:00:00Z",
						}),
					],
					opts,
				),
		);

		renderCalendar();
		const section = await screen.findByRole("region", { name: "Overdue" });
		const chip = within(section).getByRole("button", {
			name: /Missed deadline/,
		});
		expect(chip).toHaveAttribute("data-tone", "overdue");
		// The chip has to say which deadline slipped; it has no cell that could.
		expect(chip).toHaveTextContent("Oct 20");
		expect(
			document.querySelector("[data-testid='day-tasks-2026-10-20']"),
		).toBeNull();
	});

	it("keeps a late task on its own cell instead of repeating it above the grid", async () => {
		mocks.listWindowTasksMock.mockImplementation(
			(from: string, to: string, opts?: WindowOpts) =>
				windowTasksIn(
					from,
					to,
					[
						makeTask({
							id: "on-grid-late",
							title: "Late but visible",
							due_date: "2026-11-02T00:00:00Z",
						}),
					],
					opts,
				),
		);

		renderCalendar();
		await screen.findByTestId("assigned-tasks-calendar");

		expect(
			within(lane("day-tasks", "2026-11-02")).getByRole("button", {
				name: /Late but visible/,
			}),
		).toHaveAttribute("data-tone", "overdue");
		expect(screen.queryByRole("region", { name: "Overdue" })).toBeNull();
	});

	it("colours a chip by its status and by its deadline", async () => {
		mocks.listWindowTasksMock.mockImplementation(
			(from: string, to: string, opts?: WindowOpts) =>
				windowTasksIn(
					from,
					to,
					[
						makeTask({
							id: "due-today",
							title: "Due right now",
							due_date: "2026-11-24T00:00:00Z",
						}),
						makeTask({
							id: "closed",
							title: "Closed task",
							due_date: "2026-11-18T00:00:00Z",
							status_category: "done",
						}),
					],
					opts,
				),
		);

		renderCalendar();
		await screen.findByTestId("assigned-tasks-calendar");

		expect(
			within(lane("day-tasks", "2026-11-24")).getByRole("button", {
				name: /Due right now/,
			}),
		).toHaveAttribute("data-tone", "today");
		// A finished task is green even though its deadline passed days ago.
		expect(
			within(lane("day-tasks", "2026-11-18")).getByRole("button", {
				name: /Closed task/,
			}),
		).toHaveAttribute("data-tone", "done");
	});

	it("does not call a month empty when the only rows it has are overdue", async () => {
		mocks.listWindowTasksMock.mockImplementation(
			(from: string, to: string, opts?: WindowOpts) =>
				windowTasksIn(
					from,
					to,
					[
						makeTask({
							id: "late-task",
							title: "Missed deadline",
							due_date: "2026-10-20T00:00:00Z",
						}),
					],
					opts,
				),
		);

		renderCalendar();
		await screen.findByRole("region", { name: "Overdue" });

		expect(screen.queryByText("You're all caught up")).toBeNull();
		expect(screen.queryByText("No tasks scheduled this month")).toBeNull();
	});

	it("opens a meeting on its project page", async () => {
		mocks.listMeetingsMock.mockResolvedValue({
			items: [makeMeeting({ id: "meeting-9", project_id: "proj-b" })],
			page_size: 200,
			next_cursor: null,
			enabled: true,
		});

		renderCalendar();
		await screen.findByTestId("assigned-tasks-calendar");
		const chip = within(lane("day-meetings", "2026-11-24")).getByRole(
			"button",
			{
				name: /Standup/,
			},
		);
		await userEvent.click(chip);

		expect(mocks.navigateMock).toHaveBeenCalledWith({
			to: "/projects/$projectId/meetings/$meetingId",
			params: { projectId: "proj-b", meetingId: "meeting-9" },
		});
	});

	it("drops the meeting lanes and the create action when meetings are off", async () => {
		mocks.listWindowTasksMock.mockImplementation((from: string, to: string) =>
			windowTasksIn(from, to, [
				makeTask({
					id: "today-task",
					title: "Today task",
					due_date: "2026-11-24T00:00:00Z",
				}),
			]),
		);
		mocks.listMeetingsMock.mockResolvedValue({
			items: [makeMeeting()],
			page_size: 200,
			next_cursor: null,
			enabled: false,
		});

		renderCalendar();
		await screen.findByTestId("assigned-tasks-calendar");

		expect(document.querySelector("[data-testid^='day-meetings-']")).toBeNull();
		expect(
			screen.queryByRole("button", { name: /Standup/ }),
		).not.toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "New meeting" }),
		).not.toBeInTheDocument();
	});

	it("treats a failing meetings feed as meetings being unavailable", async () => {
		mocks.listWindowTasksMock.mockImplementation((from: string, to: string) =>
			windowTasksIn(from, to, [
				makeTask({
					id: "today-task",
					title: "Today task",
					due_date: "2026-11-24T00:00:00Z",
				}),
			]),
		);
		mocks.listMeetingsMock.mockRejectedValue(new Error("meetings are off"));

		renderCalendar();
		await screen.findByTestId("assigned-tasks-calendar");

		expect(document.querySelector("[data-testid^='day-meetings-']")).toBeNull();
		expect(
			screen.queryByRole("button", { name: "New meeting" }),
		).not.toBeInTheDocument();
	});

	it("selects a day for the panel and creates a meeting on a free slot", async () => {
		mocks.listMeetingsMock.mockResolvedValue({
			items: [makeMeeting()],
			page_size: 200,
			next_cursor: null,
			enabled: true,
		});

		renderCalendar();
		const panel = await screen.findByTestId("home-day-panel");
		expect(within(panel).getByRole("heading")).toHaveTextContent(
			/November 24, 2026/,
		);

		await userEvent.click(
			within(panel).getByRole("button", { name: "Create a meeting at 14:00" }),
		);
		const dialog = await screen.findByTestId("create-dialog");
		expect(dialog).toHaveTextContent("2026-11-24T14:00");
	});

	it("lists a timed task on the hour it is due", async () => {
		mocks.listWindowTasksMock.mockImplementation((from: string, to: string) =>
			windowTasksIn(from, to, [
				makeTask({
					id: "timed-task",
					title: "Review the protocol",
					due_date: "2026-11-24T00:00:00Z",
					due_time: "16:00",
				}),
			]),
		);

		renderCalendar();
		const panel = await screen.findByTestId("home-day-panel");
		expect(
			within(panel).getByRole("button", {
				name: "Review the protocol due at 16:00",
			}),
		).toBeInTheDocument();
	});

	it("navigates between months and returns to the current month", async () => {
		mocks.listWindowTasksMock.mockImplementation((from: string, to: string) =>
			windowTasksIn(from, to, [
				makeTask({
					id: "today-task",
					title: "Today task",
					due_date: "2026-11-24T00:00:00Z",
				}),
			]),
		);

		renderCalendar();
		expect(
			await screen.findByRole("heading", { name: "November 2026" }),
		).toBeInTheDocument();

		await userEvent.click(screen.getByRole("button", { name: "Next month" }));
		expect(
			screen.getByRole("heading", { name: "December 2026" }),
		).toBeInTheDocument();
		expect(
			screen.getByText("No tasks scheduled this month"),
		).toBeInTheDocument();

		await userEvent.click(screen.getByRole("button", { name: "Next month" }));
		expect(
			screen.getByRole("heading", { name: "January 2027" }),
		).toBeInTheDocument();

		await userEvent.click(
			screen.getByRole("button", { name: "Previous month" }),
		);
		expect(
			screen.getByRole("heading", { name: "December 2026" }),
		).toBeInTheDocument();

		await userEvent.click(screen.getByRole("button", { name: "Today" }));
		expect(
			screen.getByRole("heading", { name: "November 2026" }),
		).toBeInTheDocument();
	});

	it("opens the selected task", async () => {
		mocks.listWindowTasksMock.mockImplementation((from: string, to: string) =>
			windowTasksIn(from, to, [
				makeTask({
					id: "task-42",
					title: "Open me",
					due_date: "2026-11-18T00:00:00Z",
				}),
			]),
		);

		renderCalendar();
		const taskButton = await screen.findByRole("button", { name: /Open me/ });
		await userEvent.click(taskButton);

		expect(mocks.navigateMock).toHaveBeenCalledWith({
			to: "/projects/$projectId/tasks/$taskId",
			params: { projectId: "proj-a", taskId: "task-42" },
		});
	});

	it("pages the unscheduled section without touching the grid", async () => {
		mocks.listWindowTasksMock.mockImplementation((from: string, to: string) =>
			windowTasksIn(from, to, [
				makeTask({
					id: "task-1",
					title: "Scheduled task",
					due_date: "2026-11-10T00:00:00Z",
				}),
			]),
		);
		mocks.listAssignedTasksMock.mockImplementation(
			async ({ pageParam }: { pageParam?: string } = {}) => {
				if (!pageParam) {
					return {
						items: [
							makeTask({
								id: "undated-1",
								title: "First page task",
							}),
						],
						page_size: 1,
						next_cursor: "cursor-2",
					};
				}
				return {
					items: [
						makeTask({
							id: "undated-2",
							title: "Second page task",
						}),
					],
					page_size: 1,
					next_cursor: null,
				};
			},
		);

		renderCalendar();
		await screen.findByRole("button", { name: /First page task/ });
		await userEvent.click(screen.getByRole("button", { name: "Load more" }));

		expect(
			await screen.findByRole("button", { name: /Second page task/ }),
		).toBeInTheDocument();
		expect(mocks.listAssignedTasksMock).toHaveBeenCalledTimes(2);
		expect(
			screen.queryByRole("button", { name: "Load more" }),
		).not.toBeInTheDocument();
	});

	it("says when the window holds more tasks than it fetched", async () => {
		mocks.listWindowTasksMock.mockResolvedValue({
			items: [
				makeTask({
					id: "task-1",
					title: "Scheduled task",
					due_date: "2026-11-10T00:00:00Z",
				}),
			],
			page_size: 200,
			next_cursor: "cursor-2",
		});

		renderCalendar();
		await screen.findByTestId("assigned-tasks-calendar");

		expect(
			screen.getByText("Not every task in this range is shown."),
		).toBeInTheDocument();
	});

	it("shows the shared empty state when no tasks are assigned", async () => {
		renderCalendar();

		expect(await screen.findByText("You're all caught up")).toBeInTheDocument();
		expect(
			screen.queryByTestId("assigned-tasks-calendar"),
		).not.toBeInTheDocument();
	});

	it("shows an error state when loading fails", async () => {
		mocks.listAssignedTasksMock.mockRejectedValue(new Error("network error"));
		mocks.listWindowTasksMock.mockRejectedValue(new Error("network error"));

		renderCalendar();

		expect(
			await screen.findByText("Couldn't load your tasks. Please try again."),
		).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: "Report issue" }),
		).toBeInTheDocument();
	});
});
