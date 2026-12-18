import { useInfiniteQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import {
	AlertCircle,
	CheckCircle2,
	ChevronLeft,
	ChevronRight,
	Inbox,
	Video,
} from "lucide-react";
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import {
	dayToISO,
	localToday,
	MS_PER_DAY,
	nextUnit,
	taskSpan,
	toDay,
	unitStart,
} from "@/components/projects/interactions/gantt-scale";
import { MeetingCreateDialog } from "@/components/projects/meetings/meeting-create-dialog";
import { ReportIssueButton } from "@/components/report-issue-button";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import {
	assignedTasksQueryOptions,
	assignedTasksWindowQueryOptions,
	type Task,
} from "@/lib/interaction-api";
import {
	type Meeting,
	myMeetingsInfiniteQueryOptions,
} from "@/lib/meeting-api";
import { cn } from "@/lib/utils";
import { DayPanel, meetingRangeLabel, minutesOnDay } from "./day-panel";
import { type TaskTone, TONE_CLASSES, taskTone } from "./task-tone";
import { useProjectsLookup } from "./use-projects-lookup";

interface CalendarDay {
	day: number;
	date: Date;
	isCurrentMonth: boolean;
	isToday: boolean;
}

function previousMonthStart(monthStart: number): number {
	const date = new Date(monthStart * MS_PER_DAY);
	return Math.floor(
		Date.UTC(date.getUTCFullYear(), date.getUTCMonth() - 1, 1) / MS_PER_DAY,
	);
}

/** Local midnight of a calendar day, as the instant the meetings feed expects.
 *
 *  Task dates are stored as UTC midnight, so a grid day is a calendar date; a
 *  meeting is an absolute instant. Asking for local midnights keeps both lanes on
 *  the same calendar day the viewer sees on their clock. */
function dayStartISO(day: number): string {
	const utc = new Date(day * MS_PER_DAY);
	return new Date(
		utc.getUTCFullYear(),
		utc.getUTCMonth(),
		utc.getUTCDate(),
	).toISOString();
}

function AssignedTasksCalendarSkeleton() {
	return (
		<div className="overflow-hidden rounded-xl border border-border/60 bg-card">
			<div className="flex items-center gap-3 border-b border-border/25 px-4 py-3">
				<Skeleton className="size-7" />
				<Skeleton className="h-4 w-36" />
				<Skeleton className="ml-auto h-7 w-16" />
			</div>
			<div className="grid grid-cols-7 gap-px bg-border/25">
				{Array.from({ length: 42 }, (_, index) => `cell-${index}`).map(
					(key) => (
						<div key={key} className="h-28 bg-card p-2">
							<Skeleton className="mb-2 ml-auto size-3" />
							<Skeleton className="h-5 w-full" />
						</div>
					),
				)}
			</div>
		</div>
	);
}

/** One task in the grid. Its tone is the whole point of the chip: the title says
 *  what, the cell says when, and only the colour says whether it is late, due now
 *  or already finished. `data-tone` is that colour made readable to a test or an
 *  e2e assertion, since a class list is a fragile thing to assert on. */
function CalendarTaskButton({
	task,
	projectName,
	dateLabel,
	tone,
	sublabel,
	onClick,
}: {
	task: Task;
	projectName: string;
	dateLabel: string;
	tone: TaskTone;
	/** Extra prefix on the second line — the section above the grid uses it for the
	 *  deadline that slipped, since those rows have no cell to show it. */
	sublabel?: string;
	onClick: () => void;
}) {
	return (
		<button
			type="button"
			onClick={onClick}
			title={task.title}
			aria-label={`${task.title}, ${projectName}, ${dateLabel}`}
			data-tone={tone}
			className={cn(
				"flex w-full min-w-0 items-start gap-1.5 rounded-md border px-1.5 py-1 text-left transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary/40",
				TONE_CLASSES[tone],
			)}
		>
			<span className="min-w-0 flex-1">
				<span className="block truncate text-[11px] font-medium leading-4">
					{task.title}
				</span>
				<span className="block truncate text-[10px] leading-3 text-muted-foreground">
					{sublabel ? `${sublabel} · ${projectName}` : projectName}
				</span>
			</span>
		</button>
	);
}

/** A meeting as the grid shows it: its time range, then its title. Status drives
 *  the accent — live pulses, ended is muted. */
function CalendarMeetingButton({
	meeting,
	range,
	dateLabel,
	onClick,
}: {
	meeting: Meeting;
	range: string;
	dateLabel: string;
	onClick: () => void;
}) {
	const isLive = meeting.status === "live";
	const isEnded = meeting.status === "ended";
	return (
		<button
			type="button"
			onClick={onClick}
			title={`${meeting.title} · ${range}`}
			aria-label={`${meeting.title}, ${range}, ${dateLabel}`}
			data-status={meeting.status}
			className={cn(
				"flex w-full min-w-0 items-center gap-1.5 rounded-md border border-primary/25 bg-primary/12 px-1.5 py-0.5 text-left transition-colors hover:bg-primary/20 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary/40",
				isLive && "border-primary/60 bg-primary/20",
				isEnded && "border-border/50 bg-muted/30 opacity-70",
			)}
		>
			{isLive ? (
				<span
					aria-hidden="true"
					className="inline-block size-1.5 shrink-0 animate-pulse rounded-full bg-primary"
				/>
			) : (
				<Video aria-hidden="true" className="size-3 shrink-0 text-primary/70" />
			)}
			<span className="shrink-0 text-[10px] font-semibold tabular-nums">
				{range}
			</span>
			<span className="min-w-0 flex-1 truncate text-[11px] leading-4">
				{meeting.title}
			</span>
		</button>
	);
}

/** The three tones a chip can carry beyond "scheduled", each with the words that
 *  stand for its colour — a hue alone is not something every viewer reads. */
const TONE_LEGEND = [
	{ key: "home.myTasks.calendar.legendOverdue", tone: "overdue" },
	{ key: "home.myTasks.calendar.legendToday", tone: "today" },
	{ key: "home.myTasks.calendar.legendDone", tone: "done" },
] as const;

export function AssignedTasksCalendar() {
	const { t, i18n } = useTranslation("shared");
	const navigate = useNavigate();
	const { projectsById } = useProjectsLookup();
	const [today] = useState(() => localToday());
	const [visibleMonth, setVisibleMonth] = useState(() =>
		unitStart(localToday(), "month"),
	);
	const [selectedDay, setSelectedDay] = useState(() => localToday());
	const [createAt, setCreateAt] = useState<string | null>(null);
	// Admin scope toggle: when true, show every task in the projects the caller
	// belongs to, not just the ones assigned to them. The backend still applies
	// IAM scope, so a non-admin cannot escalate.
	const [scopeAll, setScopeAll] = useState(false);

	// The grid's own window, shared by both lanes: one request per visible month
	// instead of a fan-out over projects.
	const monthStart = unitStart(visibleMonth, "month");
	const monthDate = useMemo(
		() => new Date(monthStart * MS_PER_DAY),
		[monthStart],
	);
	const gridStart = unitStart(monthStart, "week");
	const gridEnd = nextUnit(nextUnit(monthStart, "month"), "week");
	const dayCount = gridEnd - gridStart;
	const locale = i18n.resolvedLanguage ?? i18n.language;

	const taskWindow = useMemo(
		() => ({
			from: dayToISO(gridStart).slice(0, 10),
			to: dayToISO(gridEnd - 1).slice(0, 10),
		}),
		[gridStart, gridEnd],
	);
	const meetingWindow = useMemo(
		() => ({ from: dayStartISO(gridStart), to: dayStartISO(gridEnd) }),
		[gridStart, gridEnd],
	);

	const {
		data: assignedData,
		isLoading: assignedLoading,
		isError: assignedError,
		error: assignedErrorObject,
		fetchNextPage,
		hasNextPage,
		isFetchingNextPage,
	} = useInfiniteQuery(assignedTasksQueryOptions());
	const windowed = useInfiniteQuery(
		assignedTasksWindowQueryOptions(taskWindow.from, taskWindow.to, {
			// The grid asks for both widenings: a deadline that fell before this
			// month is exactly what the viewer needs shouted at them, and a closed
			// task has to stay on its day to be drawn as closed.
			includeOverdue: true,
			includeDone: true,
			scope: scopeAll ? "all" : undefined,
		}),
	);
	const meetings = useInfiniteQuery(
		myMeetingsInfiniteQueryOptions(meetingWindow.from, meetingWindow.to),
	);

	const unscheduledTasks = useMemo(() => {
		const out: Task[] = [];
		for (const task of assignedData?.pages.flatMap((page) => page.items) ??
			[]) {
			if (!taskSpan(task.start_date, task.due_date)) out.push(task);
		}
		return out;
	}, [assignedData]);

	const windowTasks = useMemo(
		() => windowed.data?.pages.flatMap((page) => page.items) ?? [],
		[windowed.data],
	);

	// A row whose deadline fell before the drawn grid has no cell to sit in, so the
	// section above it carries the alarm. A late task whose day IS on the grid stays
	// on that day: the section is for what the month cannot show, not a second copy
	// of what it already does.
	const { gridTasks, overdueTasks } = useMemo(() => {
		const overdue: Task[] = [];
		const grid: Task[] = [];
		for (const task of windowTasks) {
			const due = toDay(task.due_date);
			if (
				due !== null &&
				due < gridStart &&
				taskTone(task, today) === "overdue"
			) {
				overdue.push(task);
			} else {
				grid.push(task);
			}
		}
		// Longest-overdue first, whatever order the pages arrived in.
		overdue.sort(
			(a, b) =>
				(toDay(a.due_date) ?? 0) - (toDay(b.due_date) ?? 0) ||
				a.created_at.localeCompare(b.created_at),
		);
		return { gridTasks: grid, overdueTasks: overdue };
	}, [windowTasks, gridStart, today]);

	// Meetings are switched off server-side: the feed says so in its envelope, and
	// the calendar must fall back to the plain task grid rather than show an error
	// for a feature nobody turned on. A failed request is treated the same way.
	const meetingsEnabled =
		!meetings.isError && (meetings.data?.pages[0]?.enabled ?? false);
	const meetingsByDay = useMemo(() => {
		const byDay = new Map<number, Meeting[]>();
		if (!meetingsEnabled) return byDay;
		for (const meeting of meetings.data?.pages.flatMap((page) => page.items) ??
			[]) {
			const day = localToday(new Date(meeting.scheduled_at));
			const list = byDay.get(day);
			if (list) list.push(meeting);
			else byDay.set(day, [meeting]);
		}
		for (const list of byDay.values()) {
			list.sort(
				(a, b) =>
					new Date(a.scheduled_at).getTime() -
						new Date(b.scheduled_at).getTime() || a.id.localeCompare(b.id),
			);
		}
		return byDay;
	}, [meetings.data, meetingsEnabled]);

	const isLoading =
		assignedLoading ||
		windowed.isLoading ||
		meetings.isLoading ||
		meetings.isPending;

	const monthTitle = useMemo(
		() =>
			new Intl.DateTimeFormat(locale, {
				month: "long",
				year: "numeric",
				timeZone: "UTC",
			}).format(monthDate),
		[locale, monthDate],
	);
	const fullDateFormatter = useMemo(
		() =>
			new Intl.DateTimeFormat(locale, {
				dateStyle: "full",
				timeZone: "UTC",
			}),
		[locale],
	);
	// The rows listed above the grid have no cell to date them, so the chip carries
	// the deadline itself.
	const shortDateFormatter = useMemo(
		() =>
			new Intl.DateTimeFormat(locale, {
				month: "short",
				day: "numeric",
				timeZone: "UTC",
			}),
		[locale],
	);

	const days = useMemo<CalendarDay[]>(
		() =>
			Array.from({ length: dayCount }, (_, index) => {
				const day = gridStart + index;
				const date = new Date(day * MS_PER_DAY);
				return {
					day,
					date,
					isCurrentMonth: date.getUTCMonth() === monthDate.getUTCMonth(),
					isToday: day === today,
				};
			}),
		[dayCount, gridStart, monthDate, today],
	);

	const weekdayLabels = useMemo(() => {
		const formatter = new Intl.DateTimeFormat(locale, {
			weekday: "short",
			timeZone: "UTC",
		});
		return Array.from({ length: 7 }, (_, index) =>
			formatter.format(new Date(Date.UTC(1970, 0, 5 + index))),
		);
	}, [locale]);

	const { tasksByDay } = useMemo(() => {
		const byDay = new Map<number, Task[]>();

		for (const task of gridTasks) {
			const span = taskSpan(task.start_date, task.due_date);
			if (!span) continue;

			const firstDay = Math.max(span.start, gridStart);
			const lastDay = Math.min(span.end, gridEnd - 1);
			for (let day = firstDay; day <= lastDay; day += 1) {
				const dayTasks = byDay.get(day);
				if (dayTasks) dayTasks.push(task);
				else byDay.set(day, [task]);
			}
		}

		return { tasksByDay: byDay };
	}, [gridTasks, gridStart, gridEnd]);

	const openTask = (task: Task) => {
		void navigate({
			to: "/projects/$projectId/tasks/$taskId",
			params: { projectId: task.project_id, taskId: task.id },
		});
	};

	const openMeeting = (meeting: Meeting) => {
		void navigate({
			to: "/projects/$projectId/meetings/$meetingId",
			params: { projectId: meeting.project_id, meetingId: meeting.id },
		});
	};

	const dueLabel = (task: Task) => {
		const due = toDay(task.due_date);
		return due === null
			? null
			: shortDateFormatter.format(new Date(due * MS_PER_DAY));
	};

	// Moving the grid moves the selection with it: the panel never shows a day that
	// the queries did not fetch.
	const showMonth = (monthStartNext: number) => {
		setVisibleMonth(monthStartNext);
		const start = unitStart(monthStartNext, "week");
		const end = nextUnit(nextUnit(monthStartNext, "month"), "week");
		setSelectedDay((current) =>
			current >= start && current < end
				? current
				: Math.min(end - 1, Math.max(start, today)),
		);
	};

	const selectedDate = new Date(selectedDay * MS_PER_DAY);
	const selectedMeetings = meetingsByDay.get(selectedDay) ?? [];
	const selectedTasks = tasksByDay.get(selectedDay) ?? [];
	const timedTasks = selectedTasks.filter((task) => !!task.due_time);
	const allDayTasks = selectedTasks.filter((task) => !task.due_time);

	if (isLoading) {
		return <AssignedTasksCalendarSkeleton />;
	}

	if (assignedError || windowed.error) {
		return (
			<div className="flex flex-col items-center justify-center gap-2 rounded-xl border border-destructive/20 bg-destructive/5 py-10 text-center">
				<AlertCircle className="size-6 text-destructive/40" />
				<p className="text-sm font-medium text-destructive">
					{t("home.myTasks.loadError")}
				</p>
				<ReportIssueButton error={assignedErrorObject ?? windowed.error} />
			</div>
		);
	}

	// An empty month the person navigated to is not "nothing assigned to you":
	// the grid has to stay so they can keep moving and schedule something. Only
	// the current month may collapse into the shared empty state. Meetings live
	// in their own map, so an empty map alongside empty lanes is the honest case.
	const isViewingCurrentMonth = monthStart === unitStart(today, "month");
	if (
		isViewingCurrentMonth &&
		windowTasks.length === 0 &&
		unscheduledTasks.length === 0 &&
		meetingsByDay.size === 0
	) {
		return (
			<div className="flex flex-col items-center justify-center gap-2 rounded-xl border border-dashed border-border/60 bg-muted/10 py-10 text-center">
				<CheckCircle2 className="size-6 text-muted-foreground/30" />
				<p className="text-sm font-medium text-foreground/70">
					{t("home.myTasks.emptyTitle")}
				</p>
				<p className="max-w-xs text-xs text-muted-foreground/70">
					{t("home.myTasks.emptyDescription")}
				</p>
			</div>
		);
	}

	const meetingCount = selectedMeetings.length;
	const meetingMinutes = selectedMeetings.reduce(
		(sum, meeting) => sum + Math.max(0, meeting.duration_minutes),
		0,
	);

	return (
		<div className="space-y-4" data-testid="assigned-tasks-calendar">
			<div className="flex flex-wrap items-center gap-2">
				<Button
					type="button"
					variant="outline"
					size="icon-sm"
					aria-label={t("home.myTasks.calendar.previousMonth")}
					onClick={() => showMonth(previousMonthStart(monthStart))}
				>
					<ChevronLeft className="size-4" />
				</Button>
				<h3
					className="min-w-40 flex-1 text-center font-[Syne] text-base font-bold first-letter:uppercase"
					aria-live="polite"
				>
					{monthTitle}
				</h3>
				<Button
					type="button"
					variant="outline"
					size="icon-sm"
					aria-label={t("home.myTasks.calendar.nextMonth")}
					onClick={() => showMonth(nextUnit(monthStart, "month"))}
				>
					<ChevronRight className="size-4" />
				</Button>
				<Button
					type="button"
					variant="outline"
					size="sm"
					onClick={() => showMonth(unitStart(today, "month"))}
				>
					{t("home.myTasks.calendar.today")}
				</Button>
				{/* Admin scope toggle: switch between "my tasks" and "all tasks" in
				    the projects I belong to. The backend enforces IAM scope, so only
				    users with broad permissions will see a difference. */}
				<Button
					type="button"
					variant={scopeAll ? "default" : "outline"}
					size="sm"
					onClick={() => setScopeAll((prev) => !prev)}
					title={
						scopeAll
							? t("home.myTasks.calendar.scopeAllActive", "Showing all tasks")
							: t("home.myTasks.calendar.scopeMyTasks", "Showing my tasks")
					}
				>
					{scopeAll
						? t("home.myTasks.calendar.scopeAllLabel", "All tasks")
						: t("home.myTasks.calendar.scopeMyTasksLabel", "My tasks")}
				</Button>
			</div>

			{overdueTasks.length > 0 ? (
				<section
					aria-labelledby="home-calendar-overdue-title"
					data-testid="overdue-tasks"
					className="rounded-xl border border-destructive/25 bg-destructive/5 p-4"
				>
					<div className="mb-1 flex items-center gap-2">
						<AlertCircle className="size-4 text-destructive" />
						<h3
							id="home-calendar-overdue-title"
							className="font-[Syne] text-sm font-bold"
						>
							{t("home.myTasks.calendar.overdueTitle")}
						</h3>
						<Badge variant="secondary">{overdueTasks.length}</Badge>
					</div>
					<p className="mb-3 text-xs text-muted-foreground">
						{t("home.myTasks.calendar.overdueDescription")}
					</p>
					<div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
						{overdueTasks.map((task) => {
							const due = toDay(task.due_date);
							return (
								<CalendarTaskButton
									key={task.id}
									task={task}
									tone="overdue"
									sublabel={dueLabel(task) ?? undefined}
									projectName={
										projectsById.get(task.project_id)?.name ?? task.project_id
									}
									dateLabel={fullDateFormatter.format(
										new Date((due ?? today) * MS_PER_DAY),
									)}
									onClick={() => openTask(task)}
								/>
							);
						})}
					</div>
				</section>
			) : null}

			<div className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_320px]">
				<div className="min-w-0 space-y-2">
					<div className="flex flex-wrap items-center gap-3 px-1 text-[11px] text-muted-foreground">
						{meetingsEnabled ? (
							<span className="inline-flex items-center gap-1.5">
								<Video aria-hidden="true" className="size-3" />
								{t("home.myTasks.calendar.laneMeetings")}
							</span>
						) : null}
						<span className="inline-flex items-center gap-1.5">
							<span
								aria-hidden="true"
								className="inline-block size-2 rounded-sm border border-primary/25 bg-primary/12"
							/>
							{t("home.myTasks.calendar.laneTasks")}
						</span>
						{TONE_LEGEND.map(({ key, tone }) => (
							<span
								key={tone}
								data-tone={tone}
								className="inline-flex items-center gap-1.5"
							>
								<span
									aria-hidden="true"
									className={cn(
										"inline-block size-2 rounded-full border",
										TONE_CLASSES[tone],
									)}
								/>
								{t(key)}
							</span>
						))}
						{meetingCount > 0 ? (
							<span className="ml-auto tabular-nums">
								{t("home.myTasks.calendar.day.load", {
									count: meetingCount,
									hours: Math.floor(meetingMinutes / 60),
									minutes: meetingMinutes % 60,
								})}
							</span>
						) : null}
					</div>
					<div className="overflow-x-auto rounded-xl border border-border/60 bg-card">
						<table className="w-full min-w-[56rem] table-fixed border-collapse">
							<caption className="sr-only">{monthTitle}</caption>
							<thead>
								<tr>
									{weekdayLabels.map((label) => (
										<th
											key={label}
											scope="col"
											className="border-b border-r border-border/25 bg-muted/20 px-2 py-2 text-[11px] font-semibold uppercase tracking-wide text-muted-foreground last:border-r-0"
										>
											{label}
										</th>
									))}
								</tr>
							</thead>
							<tbody>
								{Array.from({ length: dayCount / 7 }, (_, weekIndex) => (
									<tr key={days[weekIndex * 7].day}>
										{days
											.slice(weekIndex * 7, weekIndex * 7 + 7)
											.map(({ day, date, isCurrentMonth, isToday }) => {
												const dateKey = dayToISO(day).slice(0, 10);
												const dayTasks = tasksByDay.get(day) ?? [];
												const dayMeetings = meetingsEnabled
													? (meetingsByDay.get(day) ?? [])
													: [];
												const isSelected = day === selectedDay;
												return (
													<td
														key={dateKey}
														data-date={dateKey}
														className={cn(
															"h-32 border-b border-r border-border/25 p-1.5 align-top last:border-r-0",
															!isCurrentMonth &&
																"bg-muted/15 text-muted-foreground/45",
															isToday && "bg-primary/5",
															isSelected && "ring-2 ring-inset ring-primary/35",
														)}
													>
														<div className="mb-1 flex justify-end">
															<button
																type="button"
																onClick={() => setSelectedDay(day)}
																aria-pressed={isSelected}
																aria-label={fullDateFormatter.format(date)}
																className={cn(
																	"inline-flex size-6 items-center justify-center rounded-full text-xs tabular-nums transition-colors hover:bg-primary/15 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary/40",
																	isToday &&
																		"bg-primary font-semibold text-primary-foreground hover:bg-primary/90",
																)}
															>
																{date.getUTCDate()}
															</button>
														</div>
														<div className="max-h-24 space-y-1 overflow-y-auto">
															{dayMeetings.length > 0 ? (
																<div
																	data-testid={`day-meetings-${dateKey}`}
																	className="space-y-1"
																>
																	{dayMeetings.map((meeting) => (
																		<CalendarMeetingButton
																			key={meeting.id}
																			meeting={meeting}
																			range={meetingRangeLabel(meeting, locale)}
																			dateLabel={fullDateFormatter.format(date)}
																			onClick={() => openMeeting(meeting)}
																		/>
																	))}
																</div>
															) : null}
															{dayTasks.length > 0 ? (
																<div
																	data-testid={`day-tasks-${dateKey}`}
																	className="space-y-1"
																>
																	{dayTasks.map((task) => (
																		<CalendarTaskButton
																			key={task.id}
																			task={task}
																			tone={taskTone(task, today)}
																			projectName={
																				projectsById.get(task.project_id)
																					?.name ?? task.project_id
																			}
																			dateLabel={fullDateFormatter.format(date)}
																			onClick={() => openTask(task)}
																		/>
																	))}
																</div>
															) : null}
														</div>
													</td>
												);
											})}
									</tr>
								))}
							</tbody>
						</table>
					</div>

					{tasksByDay.size === 0 &&
					meetingsByDay.size === 0 &&
					overdueTasks.length === 0 ? (
						<p className="rounded-xl border border-dashed border-border/60 bg-muted/10 px-4 py-6 text-center text-sm text-muted-foreground">
							{t("home.myTasks.calendar.emptyMonth")}
						</p>
					) : null}

					{windowed.hasNextPage || meetings.hasNextPage ? (
						<p className="px-1 text-[11px] text-muted-foreground">
							{t("home.myTasks.calendar.partialMonth")}
						</p>
					) : null}
				</div>

				<DayPanel
					dayNumber={selectedDay}
					title={fullDateFormatter.format(selectedDate)}
					meetings={selectedMeetings}
					tasks={timedTasks}
					allDayTasks={allDayTasks}
					meetingsEnabled={meetingsEnabled}
					isBusy={windowed.isFetching || meetings.isFetching}
					onOpenMeeting={openMeeting}
					onOpenTask={openTask}
					onCreateMeeting={(scheduledAt) => {
						setCreateAt(scheduledAt);
					}}
				/>
			</div>

			{unscheduledTasks.length > 0 ? (
				<section
					aria-labelledby="home-calendar-unscheduled-title"
					className="rounded-xl border border-border/60 bg-card p-4"
				>
					<div className="mb-1 flex items-center gap-2">
						<Inbox className="size-4 text-muted-foreground" />
						<h3
							id="home-calendar-unscheduled-title"
							className="font-[Syne] text-sm font-bold"
						>
							{t("home.myTasks.calendar.unscheduledTitle")}
						</h3>
						<Badge variant="secondary">{unscheduledTasks.length}</Badge>
					</div>
					<p className="mb-3 text-xs text-muted-foreground">
						{t("home.myTasks.calendar.unscheduledDescription")}
					</p>
					<div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
						{unscheduledTasks.map((task) => (
							<CalendarTaskButton
								key={task.id}
								task={task}
								tone={taskTone(task, today)}
								projectName={
									projectsById.get(task.project_id)?.name ?? task.project_id
								}
								dateLabel={t("home.myTasks.calendar.unscheduledTitle")}
								onClick={() => openTask(task)}
							/>
						))}
					</div>
				</section>
			) : null}

			{hasNextPage ? (
				<Button
					type="button"
					variant="outline"
					size="sm"
					className="mx-auto flex"
					disabled={isFetchingNextPage}
					onClick={() => void fetchNextPage()}
				>
					{isFetchingNextPage ? (
						<Spinner aria-hidden="true" className="size-3.5" />
					) : null}
					{isFetchingNextPage
						? t("home.myTasks.loading")
						: t("home.myTasks.loadMore")}
				</Button>
			) : null}

			{meetingsEnabled ? (
				<MeetingCreateDialog
					open={createAt !== null}
					onOpenChange={(next) => {
						if (!next) setCreateAt(null);
					}}
					initialScheduledAt={createAt ?? undefined}
					onCreated={() => setCreateAt(null)}
				/>
			) : null}
		</div>
	);
}

/** Re-exported so the day panel's slot arithmetic stays testable without rendering
 *  the whole grid. */
export { minutesOnDay };
