import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
	navigateMock: vi.fn(),
	listAssignedTasksMock: vi.fn(),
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
	};
});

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

function makeTask(overrides: Record<string, unknown> = {}) {
	return {
		id: "task-1",
		project_id: "proj-a",
		title: "Do the thing",
		task_number: 1,
		importance: 0,
		custom_fields: {},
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

beforeEach(() => {
	vi.useFakeTimers({ toFake: ["Date"] });
	vi.setSystemTime(new Date(2026, 10, 24, 12));
	mocks.navigateMock.mockReset();
	mocks.listAssignedTasksMock.mockReset();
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
		page_size: 50,
		next_cursor: null,
	});
});

afterEach(() => {
	vi.useRealTimers();
});

describe("AssignedTasksCalendar", () => {
	it("shows tasks on every day of their span and keeps undated tasks separate", async () => {
		mocks.listAssignedTasksMock.mockResolvedValue({
			items: [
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
			],
			page_size: 50,
			next_cursor: null,
		});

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

	it("navigates between months and returns to the current month", async () => {
		mocks.listAssignedTasksMock.mockResolvedValue({
			items: [
				makeTask({ due_date: "2026-11-24T00:00:00Z", title: "Today task" }),
			],
			page_size: 50,
			next_cursor: null,
		});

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
		mocks.listAssignedTasksMock.mockResolvedValue({
			items: [
				makeTask({
					id: "task-42",
					title: "Open me",
					due_date: "2026-11-18T00:00:00Z",
				}),
			],
			page_size: 50,
			next_cursor: null,
		});

		renderCalendar();
		const taskButton = await screen.findByRole("button", { name: /Open me/ });
		await userEvent.click(taskButton);

		expect(mocks.navigateMock).toHaveBeenCalledWith({
			to: "/projects/$projectId/tasks/$taskId",
			params: { projectId: "proj-a", taskId: "task-42" },
		});
	});

	it("loads another page of assigned tasks", async () => {
		mocks.listAssignedTasksMock.mockImplementation(
			async ({ pageParam }: { pageParam?: string }) => {
				if (!pageParam) {
					return {
						items: [
							makeTask({
								id: "task-1",
								title: "First page task",
								due_date: "2026-11-10T00:00:00Z",
							}),
						],
						page_size: 1,
						next_cursor: "cursor-2",
					};
				}
				return {
					items: [
						makeTask({
							id: "task-2",
							title: "Second page task",
							due_date: "2026-11-11T00:00:00Z",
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

	it("shows the shared empty state when no tasks are assigned", async () => {
		renderCalendar();

		expect(await screen.findByText("You're all caught up")).toBeInTheDocument();
		expect(
			screen.queryByTestId("assigned-tasks-calendar"),
		).not.toBeInTheDocument();
	});

	it("shows an error state when loading fails", async () => {
		mocks.listAssignedTasksMock.mockRejectedValue(new Error("network error"));

		renderCalendar();

		expect(
			await screen.findByText("Couldn't load your tasks. Please try again."),
		).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: "Report issue" }),
		).toBeInTheDocument();
	});
});
