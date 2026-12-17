import { Video, VideoOff } from "lucide-react";
import { useEffect, useMemo, useRef } from "react";
import { useTranslation } from "react-i18next";
import {
	localToday,
	MS_PER_DAY,
} from "@/components/projects/interactions/gantt-scale";
import { Button } from "@/components/ui/button";
import type { Task } from "@/lib/interaction-api";
import type { Meeting } from "@/lib/meeting-api";
import { cn } from "@/lib/utils";
import { type TaskTone, TONE_CLASSES, taskTone } from "./task-tone";

/** Pixels per hour on the axis. 24 hours stay scrollable inside the panel. */
export const HOUR_PX = 44;
/** Clicking a free window schedules a meeting at this granularity. */
export const SLOT_MINUTES = 30;

const DAY_PX = HOUR_PX * 24;
const SLOTS_PER_DAY = (24 * 60) / SLOT_MINUTES;

/** The axis rows are a fixed 24 hours and 48 half-hours that never reorder, so
 *  their own value doubles as their identity. */
const HOURS = Array.from({ length: 24 }, (_, hour) => hour);
const SLOTS = Array.from({ length: SLOTS_PER_DAY }, (_, index) => index);

/** Minutes after local midnight of `dayNumber`, or null when the instant falls on
 *  another date — a meeting that starts at 23:30 still belongs to that day. */
export function minutesOnDay(iso: string, dayNumber: number): number | null {
	const at = new Date(iso);
	if (Number.isNaN(at.getTime())) return null;
	const asDay = Math.floor(
		Date.UTC(at.getFullYear(), at.getMonth(), at.getDate()) / MS_PER_DAY,
	);
	if (asDay !== dayNumber) return null;
	return at.getHours() * 60 + at.getMinutes();
}

/** "HH:MM" in the viewer's clock, matching how the meeting page prints the same
 *  instant. The 24-hour cycle is forced: a chip has no room for AM/PM, and the
 *  ranges would be ambiguous without it. */
export function clockLabel(iso: string, locale: string): string {
	const at = new Date(iso);
	if (Number.isNaN(at.getTime())) return "";
	return new Intl.DateTimeFormat(locale, {
		hour: "2-digit",
		minute: "2-digit",
		hour12: false,
	})
		.format(at)
		.replace(/\s*[AP]M\s*/i, "");
}

/** The instant a meeting ends: its scheduled start plus its planned length. */
export function meetingEndISO(meeting: Meeting): string {
	return new Date(
		new Date(meeting.scheduled_at).getTime() +
			meeting.duration_minutes * 60_000,
	).toISOString();
}

/** "09:00–10:30" — the range shown on the grid chip and the panel block. */
export function meetingRangeLabel(meeting: Meeting, locale: string): string {
	return `${clockLabel(meeting.scheduled_at, locale)}–${clockLabel(meetingEndISO(meeting), locale)}`;
}

export interface TimedMeeting {
	meeting: Meeting;
	/** Minutes from local midnight; negative for a meeting that started earlier. */
	start: number;
	/** Minutes at the end of the block, clamped to the day. */
	end: number;
}

/** Place each meeting on the axis, clamping a block that crosses midnight so it
 *  stays inside the day it is listed under. */
export function timedMeetings(
	meetings: readonly Meeting[],
	dayNumber: number,
): TimedMeeting[] {
	const out: TimedMeeting[] = [];
	for (const meeting of meetings) {
		const start = minutesOnDay(meeting.scheduled_at, dayNumber);
		if (start === null) continue;
		const end = Math.min(
			24 * 60,
			start + Math.max(15, meeting.duration_minutes),
		);
		out.push({ meeting, start, end });
	}
	return out.sort(
		(a, b) => a.start - b.start || a.meeting.id.localeCompare(b.meeting.id),
	);
}

/** Greedy interval packing: two meetings that overlap never share a column, so
 *  both stay readable instead of one hiding the other. */
export function meetingLanes(items: readonly TimedMeeting[]): number[] {
	const laneEnds: number[] = [];
	const lanes = new Array<number>(items.length).fill(0);
	items.forEach((item, index) => {
		let lane = laneEnds.findIndex((end) => end <= item.start);
		if (lane === -1) {
			lane = laneEnds.length;
			laneEnds.push(item.end);
		} else {
			laneEnds[lane] = item.end;
		}
		lanes[index] = lane;
	});
	return lanes;
}

function slotLabel(hour: number, minute: number, locale: string): string {
	// The instant is built with Date.UTC, so the formatter has to read it back in
	// UTC — otherwise the gutter prints the viewer's offset instead of the hour.
	return new Intl.DateTimeFormat(locale, {
		hour: "2-digit",
		minute: "2-digit",
		hour12: false,
		timeZone: "UTC",
	})
		.format(new Date(Date.UTC(1970, 0, 2, hour, minute)))
		.replace(/\s*[AP]M\s*/i, "");
}

/** Where "New meeting" lands when no slot was clicked: the next free half-hour on
 *  a day that is still running, otherwise the start of the working morning. */
export function defaultSlotIndex(nowMinutes: number | null): number {
	if (nowMinutes === null) return (9 * 60) / SLOT_MINUTES;
	return Math.min(SLOTS_PER_DAY - 1, Math.ceil(nowMinutes / SLOT_MINUTES));
}

/** A task on the day's axis. It carries the same tone as the chip in the grid, so
 *  the panel and the month cannot disagree about what is late or finished. */
function TaskMark({
	task,
	top,
	tone,
	onOpen,
	label,
}: {
	task: Task;
	top: number | null;
	tone: TaskTone;
	onOpen: () => void;
	label: string;
}) {
	return (
		<button
			type="button"
			onClick={onOpen}
			title={task.title}
			aria-label={label}
			data-tone={tone}
			style={top === null ? undefined : { top }}
			className={cn(
				"flex w-full min-w-0 items-center gap-1.5 rounded-md border px-2 text-left text-[11px] transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary/40",
				top === null ? "py-1" : "absolute h-5",
				TONE_CLASSES[tone],
			)}
		>
			<span className="truncate font-medium">{task.title}</span>
		</button>
	);
}

/**
 * The right-hand column of the home calendar: one day drawn as a 24-hour axis,
 * with meetings as blocks at their scheduled moment, tasks as a mark at their
 * due time (or a whole-day chip when they have none), and every free half-hour
 * clickable so a meeting can be created straight onto the slot.
 */
export function DayPanel({
	dayNumber,
	title,
	meetings,
	tasks,
	allDayTasks,
	meetingsEnabled,
	isBusy,
	onOpenMeeting,
	onOpenTask,
	onCreateMeeting,
}: {
	dayNumber: number;
	title: string;
	meetings: readonly Meeting[];
	/** Tasks with a due time: they get a mark on the hour they are due. */
	tasks: readonly Task[];
	/** Tasks occupying the day without a time: listed as whole-day work. */
	allDayTasks: readonly Task[];
	meetingsEnabled: boolean;
	/** The feed is refetching. A refetch does not unmount the panel, so the busy
	 *  state is read from isFetching rather than from a transient placeholder. */
	isBusy: boolean;
	onOpenMeeting: (meeting: Meeting) => void;
	onOpenTask: (task: Task) => void;
	/** Receives a `datetime-local` value pre-filled from the clicked slot. */
	onCreateMeeting: (scheduledAt: string) => void;
}) {
	const { t, i18n } = useTranslation("shared");
	const locale = i18n.resolvedLanguage ?? i18n.language;
	const scrollRef = useRef<HTMLDivElement>(null);
	// One clock for the panel: the tone of every mark on this day is measured
	// against the same "today" the grid used.
	const today = localToday();

	const timed = useMemo(
		() => timedMeetings(meetings, dayNumber),
		[meetings, dayNumber],
	);
	const lanes = useMemo(() => meetingLanes(timed), [timed]);
	const laneCount = Math.max(1, ...lanes);

	const taskMarks = useMemo(() => {
		const out: { task: Task; minutes: number | null; time: string }[] = [];
		for (const task of tasks) {
			const [hour, minute] = (task.due_time ?? "").split(":").map(Number);
			const valid =
				Number.isInteger(hour) &&
				hour >= 0 &&
				hour < 24 &&
				Number.isInteger(minute);
			if (!valid) {
				out.push({ task, minutes: null, time: "" });
				continue;
			}
			const at = hour * 60 + (minute || 0);
			out.push({
				task,
				minutes: at,
				time: slotLabel(Math.floor(at / 60), at % 60, locale),
			});
		}
		return out.sort((a, b) => (a.minutes ?? 0) - (b.minutes ?? 0));
	}, [tasks, locale]);

	// Land on the first appointment of the day instead of on an empty morning.
	const firstTop =
		timed.length > 0
			? (timed[0].start / 60) * HOUR_PX
			: taskMarks.length > 0 && taskMarks[0].minutes !== null
				? (taskMarks[0].minutes / 60) * HOUR_PX
				: null;
	useEffect(() => {
		const el = scrollRef.current;
		if (!el) return;
		el.scrollTop = firstTop === null ? 0 : Math.max(0, firstTop - HOUR_PX);
	}, [firstTop]);

	const totalMinutes = meetings.reduce(
		(sum, meeting) => sum + Math.max(0, meeting.duration_minutes),
		0,
	);
	const nowMinutes = minutesOnDay(new Date().toISOString(), dayNumber);

	const pad = (value: number) => String(value).padStart(2, "0");
	const slotValue = (index: number) => {
		const hour = Math.floor((index * SLOT_MINUTES) / 60);
		const minute = (index * SLOT_MINUTES) % 60;
		return `${new Date(dayNumber * MS_PER_DAY).toISOString().slice(0, 10)}T${pad(hour)}:${pad(minute)}`;
	};

	return (
		<aside
			aria-labelledby="home-day-panel-title"
			data-testid="home-day-panel"
			className="flex h-full min-h-0 flex-col rounded-xl border border-border/60 bg-card"
		>
			<div className="border-b border-border/25 px-3 py-2.5">
				<h3
					id="home-day-panel-title"
					className="truncate font-[Syne] text-sm font-bold first-letter:uppercase"
					aria-live="polite"
				>
					{title}
				</h3>
				<p className="mt-0.5 text-[11px] text-muted-foreground tabular-nums">
					{meetingsEnabled
						? t("home.myTasks.calendar.day.load", {
								count: meetings.length,
								hours: Math.floor(totalMinutes / 60),
								minutes: totalMinutes % 60,
							})
						: t("home.myTasks.calendar.day.taskLoad", {
								count: allDayTasks.length + tasks.length,
							})}
				</p>
				{meetingsEnabled ? (
					<Button
						type="button"
						size="sm"
						variant="outline"
						className="mt-2 w-full justify-center gap-1.5"
						onClick={() =>
							onCreateMeeting(slotValue(defaultSlotIndex(nowMinutes)))
						}
					>
						<Video className="size-3.5" />
						{t("home.myTasks.calendar.day.newMeeting")}
					</Button>
				) : null}
			</div>

			{meetingsEnabled &&
			timed.length === 0 &&
			allDayTasks.length === 0 &&
			taskMarks.length === 0 ? (
				<p className="flex items-center gap-2 px-3 py-3 text-xs text-muted-foreground">
					<VideoOff className="size-3.5" />
					{t("home.myTasks.calendar.day.empty")}
				</p>
			) : null}

			{allDayTasks.length > 0 ? (
				<div
					className="space-y-1 border-b border-border/25 px-3 py-2"
					data-testid="home-day-all-day"
				>
					{allDayTasks.map((task) => (
						<TaskMark
							key={task.id}
							task={task}
							top={null}
							tone={taskTone(task, today)}
							label={t("home.myTasks.calendar.day.allDayTask", {
								title: task.title,
							})}
							onOpen={() => onOpenTask(task)}
						/>
					))}
				</div>
			) : null}

			<div ref={scrollRef} className="min-h-0 flex-1 overflow-y-auto">
				<div className="relative flex" style={{ height: DAY_PX }}>
					{/* Hour gutter. */}
					<div className="w-11 shrink-0 border-r border-border/25">
						{HOURS.map((hour) => (
							<div key={hour} style={{ height: HOUR_PX }} className="relative">
								<span className="absolute -top-1.5 right-1 text-[10px] text-muted-foreground tabular-nums">
									{slotLabel(hour, 0, locale)}
								</span>
							</div>
						))}
					</div>

					<div className="relative min-w-0 flex-1">
						{/* Free half-hours: the whole column is clickable, occupied
							blocks sit above them and take the click instead. */}
						{meetingsEnabled
							? SLOTS.map((index) => {
									const hour = Math.floor((index * SLOT_MINUTES) / 60);
									const minute = (index * SLOT_MINUTES) % 60;
									return (
										<button
											key={index}
											type="button"
											aria-label={t("home.myTasks.calendar.day.createAt", {
												time: slotLabel(hour, minute, locale),
											})}
											onClick={() => onCreateMeeting(slotValue(index))}
											style={{
												top: (index * HOUR_PX) / 2,
												height: HOUR_PX / 2,
											}}
											className="absolute right-0 left-0 border-t border-transparent transition-colors hover:bg-primary/8 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-primary/40"
										/>
									);
								})
							: null}

						{/* Hour lines above the slots, below the blocks. */}
						<div
							aria-hidden="true"
							className="pointer-events-none absolute inset-0"
						>
							{HOURS.map((hour) => (
								<div
									key={hour}
									style={{ top: hour * HOUR_PX, height: HOUR_PX }}
									className="border-t border-border/20 odd:bg-muted/10"
								/>
							))}
							{nowMinutes !== null ? (
								<div
									aria-hidden="true"
									data-testid="home-day-now"
									style={{ top: (nowMinutes / 60) * HOUR_PX }}
									className="absolute right-0 left-0 border-t-2 border-destructive/60"
								/>
							) : null}
						</div>

						{taskMarks.map(({ task, minutes, time }) =>
							minutes === null ? null : (
								<div
									key={task.id}
									className="pointer-events-none absolute right-1 left-1"
									style={{ top: (minutes / 60) * HOUR_PX }}
								>
									<div className="pointer-events-auto">
										<TaskMark
											task={task}
											top={null}
											tone={taskTone(task, today)}
											label={t("home.myTasks.calendar.day.taskAt", {
												title: task.title,
												time,
											})}
											onOpen={() => onOpenTask(task)}
										/>
									</div>
								</div>
							),
						)}

						{timed.map((item, index) => {
							const isLive = item.meeting.status === "live";
							const isEnded = item.meeting.status === "ended";
							return (
								<button
									key={item.meeting.id}
									type="button"
									onClick={() => onOpenMeeting(item.meeting)}
									aria-label={t("home.myTasks.calendar.day.meetingLabel", {
										title: item.meeting.title,
										start: clockLabel(item.meeting.scheduled_at, locale),
									})}
									data-status={item.meeting.status}
									style={{
										top: (item.start / 60) * HOUR_PX,
										height: Math.max(
											18,
											((item.end - item.start) / 60) * HOUR_PX - 2,
										),
										left: `${(lanes[index] / laneCount) * 100}%`,
										width: `${100 / laneCount}%`,
									}}
									className={cn(
										"absolute overflow-hidden rounded-md border px-1.5 py-1 text-left transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary/40",
										"border-primary/30 bg-primary/14 hover:bg-primary/22",
										isLive && "border-primary/60 bg-primary/22",
										isEnded && "border-border/50 bg-muted/30 opacity-70",
									)}
								>
									<span className="flex items-center gap-1 text-[10px] font-semibold tabular-nums">
										{isLive ? (
											<span
												aria-hidden="true"
												className="inline-block size-1.5 animate-pulse rounded-full bg-primary"
											/>
										) : null}
										{clockLabel(item.meeting.scheduled_at, locale)}–
										{clockLabel(meetingEndISO(item.meeting), locale)}
									</span>
									<span className="block truncate text-[11px] leading-4">
										{item.meeting.title}
									</span>
								</button>
							);
						})}
					</div>
				</div>
			</div>

			{isBusy ? (
				<p className="border-t border-border/25 px-3 py-1.5 text-[10px] text-muted-foreground">
					{t("home.myTasks.loading")}
				</p>
			) : null}
		</aside>
	);
}
