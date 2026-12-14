import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Task } from "@/lib/interaction-api";
import type { Meeting } from "@/lib/meeting-api";

import {
	clockLabel,
	DayPanel,
	defaultSlotIndex,
	meetingEndISO,
	meetingLanes,
	meetingRangeLabel,
	minutesOnDay,
	timedMeetings,
} from "./day-panel";

function makeMeeting(overrides: Partial<Meeting> = {}): Meeting {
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

function makeTask(overrides: Partial<Task> = {}): Task {
	return {
		id: "task-1",
		project_id: "proj-a",
		title: "Write the protocol",
		task_number: 1,
		importance: 0,
		custom_fields: {},
		created_at: "2026-01-01T00:00:00Z",
		updated_at: "2026-01-01T00:00:00Z",
		...overrides,
	} as Task;
}

/** Day number of the local 24 November 2026, the date the fake clock points at. */
const DAY = Math.floor(
	Date.UTC(new Date(2026, 10, 24).getFullYear(), 10, 24) / 86_400_000,
);

function wrapper({ children }: { children: ReactNode }) {
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
	});
	return (
		<QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
	);
}

function renderPanel(props: Partial<Parameters<typeof DayPanel>[0]> = {}) {
	const onCreateMeeting = vi.fn();
	const onOpenMeeting = vi.fn();
	const onOpenTask = vi.fn();
	render(
		<DayPanel
			dayNumber={DAY}
			title="Tuesday, November 24, 2026"
			meetings={[]}
			tasks={[]}
			allDayTasks={[]}
			meetingsEnabled
			isBusy={false}
			onCreateMeeting={onCreateMeeting}
			onOpenMeeting={onOpenMeeting}
			onOpenTask={onOpenTask}
			{...props}
		/>,
		{ wrapper },
	);
	return { onCreateMeeting, onOpenMeeting, onOpenTask };
}

beforeEach(() => {
	vi.useFakeTimers({ toFake: ["Date"] });
	vi.setSystemTime(new Date(2026, 10, 24, 12, 0));
});

afterEach(() => {
	vi.useRealTimers();
});

describe("day-panel arithmetic", () => {
	it("maps an instant onto the minutes of its own local day", () => {
		expect(minutesOnDay(new Date(2026, 10, 24, 9, 5).toISOString(), DAY)).toBe(
			545,
		);
		// An instant that belongs to the neighbouring local date is not this day's.
		expect(
			minutesOnDay(new Date(2026, 10, 25, 0, 30).toISOString(), DAY),
		).toBeNull();
		expect(minutesOnDay("not a date", DAY)).toBeNull();
	});

	it("prints a 24-hour clock and a meeting range", () => {
		const meeting = makeMeeting({ duration_minutes: 90 });
		expect(clockLabel(meeting.scheduled_at, "en-US")).toBe("09:30");
		expect(meetingEndISO(meeting)).toBe(
			new Date(2026, 10, 24, 11, 0).toISOString(),
		);
		expect(meetingRangeLabel(meeting, "en-US")).toBe("09:30–11:00");
	});

	it("clamps a block that runs past midnight to the day it is listed under", () => {
		const late = makeMeeting({
			id: "late",
			scheduled_at: new Date(2026, 10, 24, 23, 30).toISOString(),
			duration_minutes: 120,
		});
		const [only] = timedMeetings([late], DAY);
		expect(only.start).toBe(23 * 60 + 30);
		expect(only.end).toBe(24 * 60);
		// A meeting under five minutes is still drawn with a legible floor.
		const [short] = timedMeetings(
			[makeMeeting({ id: "short", duration_minutes: 1 })],
			DAY,
		);
		expect(short.end - short.start).toBe(15);
	});

	it("gives overlapping meetings different lanes", () => {
		const items = timedMeetings(
			[
				makeMeeting({ id: "a", duration_minutes: 60 }),
				makeMeeting({
					id: "b",
					scheduled_at: new Date(2026, 10, 24, 10, 0).toISOString(),
					duration_minutes: 60,
				}),
				makeMeeting({
					id: "c",
					scheduled_at: new Date(2026, 10, 24, 11, 0).toISOString(),
					duration_minutes: 60,
				}),
			],
			DAY,
		);
		expect(meetingLanes(items)).toEqual([0, 1, 0]);
	});

	it("starts a fresh meeting at the next half-hour, or in the morning", () => {
		expect(defaultSlotIndex(null)).toBe(18); // 09:00
		expect(defaultSlotIndex(12 * 60 + 5)).toBe(25); // 12:30
		expect(defaultSlotIndex(23 * 60 + 59)).toBe(47); // the last slot
	});
});

describe("DayPanel", () => {
	it("reports the day load as meeting hours and minutes", () => {
		renderPanel({
			meetings: [
				makeMeeting({ duration_minutes: 90 }),
				makeMeeting({
					id: "m2",
					title: "Retro",
					scheduled_at: new Date(2026, 10, 24, 15, 0).toISOString(),
					duration_minutes: 30,
				}),
			],
		});

		expect(screen.getByTestId("home-day-panel")).toHaveTextContent(
			"2 meetings · 2h 0m",
		);
	});

	it("counts tasks instead of meetings when meetings are switched off", () => {
		renderPanel({
			meetingsEnabled: false,
			allDayTasks: [makeTask()],
			tasks: [makeTask({ id: "task-2", due_time: "16:00" })],
		});

		expect(screen.getByTestId("home-day-panel")).toHaveTextContent("2 tasks");
		expect(
			screen.queryByRole("button", { name: "New meeting" }),
		).not.toBeInTheDocument();
		// Without the feature there is nothing to schedule onto the axis.
		expect(
			screen.queryByRole("button", { name: /Create a meeting at/ }),
		).not.toBeInTheDocument();
	});

	it("opens a meeting and a task from the axis", async () => {
		const meeting = makeMeeting({ id: "open-me" });
		const task = makeTask({ id: "open-task", due_time: "16:00" });
		const { onOpenMeeting, onOpenTask } = renderPanel({
			meetings: [meeting],
			tasks: [task],
		});

		await userEvent.click(screen.getByRole("button", { name: /Standup/ }));
		expect(onOpenMeeting).toHaveBeenCalledWith(meeting);

		await userEvent.click(
			screen.getByRole("button", { name: "Write the protocol due at 16:00" }),
		);
		expect(onOpenTask).toHaveBeenCalledWith(task);
	});

	it("creates a meeting on the clicked half-hour", async () => {
		const { onCreateMeeting } = renderPanel();

		await userEvent.click(
			screen.getByRole("button", { name: "Create a meeting at 07:30" }),
		);
		expect(onCreateMeeting).toHaveBeenCalledWith("2026-11-24T07:30");
	});

	it("prefers the next half-hour when the day is already running", async () => {
		const { onCreateMeeting } = renderPanel();

		await userEvent.click(screen.getByRole("button", { name: "New meeting" }));
		expect(onCreateMeeting).toHaveBeenCalledWith("2026-11-24T12:00");
	});

	it("separates a live meeting and dims an ended one", () => {
		renderPanel({
			meetings: [
				makeMeeting({ id: "live", status: "live" }),
				makeMeeting({
					id: "done",
					status: "ended",
					scheduled_at: new Date(2026, 10, 24, 15, 0).toISOString(),
				}),
			],
		});

		expect(screen.getByTestId("home-day-now")).toBeInTheDocument();
		// The status rides on the block, which is what the styling keys off: live
		// gets the accent, ended is muted.
		expect(
			screen.getByRole("button", { name: "Standup at 09:30" }),
		).toHaveAttribute("data-status", "live");
		expect(
			screen.getByRole("button", { name: "Standup at 15:00" }),
		).toHaveAttribute("data-status", "ended");
	});

	it("lists tasks without a due time as whole-day work", () => {
		renderPanel({ allDayTasks: [makeTask({ title: "All day thing" })] });

		const strip = screen.getByTestId("home-day-all-day");
		expect(
			screen.getByRole("button", { name: "All day thing — all day" }),
		).toBeInTheDocument();
		expect(strip).toContainElement(
			screen.getByRole("button", { name: "All day thing — all day" }),
		);
	});

	it("says the day is clear and stays quiet while the feed refetches", () => {
		renderPanel({ isBusy: true });

		expect(
			screen.getByText("Nothing scheduled for this day"),
		).toBeInTheDocument();
		expect(screen.getByText("Loading…")).toBeInTheDocument();
	});
});
