import { useInfiniteQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import {
	AlertCircle,
	CheckCircle2,
	ChevronLeft,
	ChevronRight,
	Inbox,
} from "lucide-react";
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import {
	dayToISO,
	localToday,
	MS_PER_DAY,
	nextUnit,
	taskSpan,
	unitStart,
} from "@/components/projects/interactions/gantt-scale";
import { ReportIssueButton } from "@/components/report-issue-button";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { assignedTasksQueryOptions, type Task } from "@/lib/interaction-api";
import { cn } from "@/lib/utils";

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

function CalendarTaskButton({
	task,
	projectName,
	dateLabel,
	onClick,
}: {
	task: Task;
	projectName: string;
	dateLabel: string;
	onClick: () => void;
}) {
	return (
		<button
			type="button"
			onClick={onClick}
			title={task.title}
			aria-label={`${task.title}, ${projectName}, ${dateLabel}`}
			className="flex w-full min-w-0 items-start gap-1.5 rounded-md border border-primary/15 bg-primary/8 px-1.5 py-1 text-left transition-colors hover:border-primary/30 hover:bg-primary/14 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary/40"
		>
			<span className="min-w-0 flex-1">
				<span className="block truncate text-[11px] font-medium leading-4">
					{task.title}
				</span>
				<span className="block truncate text-[10px] leading-3 text-muted-foreground">
					{projectName}
				</span>
			</span>
		</button>
	);
}

export function AssignedTasksCalendar() {
	const { t, i18n } = useTranslation("shared");
	const navigate = useNavigate();
	const { projectsById } = useProjectsLookup();
	const [today] = useState(() => localToday());
	const [visibleMonth, setVisibleMonth] = useState(() =>
		unitStart(localToday(), "month"),
	);

	const {
		data,
		isLoading,
		isError,
		error,
		fetchNextPage,
		hasNextPage,
		isFetchingNextPage,
	} = useInfiniteQuery(assignedTasksQueryOptions());

	const tasks = useMemo(
		() => data?.pages.flatMap((page) => page.items) ?? [],
		[data],
	);

	const monthStart = unitStart(visibleMonth, "month");
	const monthDate = useMemo(
		() => new Date(monthStart * MS_PER_DAY),
		[monthStart],
	);
	const gridStart = unitStart(monthStart, "week");
	const gridEnd = nextUnit(nextUnit(monthStart, "month"), "week");
	const dayCount = gridEnd - gridStart;
	const locale = i18n.resolvedLanguage ?? i18n.language;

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

	const { tasksByDay, unscheduledTasks } = useMemo(() => {
		const byDay = new Map<number, Task[]>();
		const unscheduled: Task[] = [];

		for (const task of tasks) {
			const span = taskSpan(task.start_date, task.due_date);
			if (!span) {
				unscheduled.push(task);
				continue;
			}

			const firstDay = Math.max(span.start, gridStart);
			const lastDay = Math.min(span.end, gridEnd - 1);
			for (let day = firstDay; day <= lastDay; day += 1) {
				const dayTasks = byDay.get(day);
				if (dayTasks) dayTasks.push(task);
				else byDay.set(day, [task]);
			}
		}

		return { tasksByDay: byDay, unscheduledTasks: unscheduled };
	}, [tasks, gridStart, gridEnd]);

	const openTask = (task: Task) => {
		void navigate({
			to: "/projects/$projectId/tasks/$taskId",
			params: { projectId: task.project_id, taskId: task.id },
		});
	};

	if (isLoading) {
		return <AssignedTasksCalendarSkeleton />;
	}

	if (isError) {
		return (
			<div className="flex flex-col items-center justify-center gap-2 rounded-xl border border-destructive/20 bg-destructive/5 py-10 text-center">
				<AlertCircle className="size-6 text-destructive/40" />
				<p className="text-sm font-medium text-destructive">
					{t("home.myTasks.loadError")}
				</p>
				<ReportIssueButton error={error} />
			</div>
		);
	}

	if (tasks.length === 0) {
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

	return (
		<div className="space-y-4" data-testid="assigned-tasks-calendar">
			<div className="flex flex-wrap items-center gap-2">
				<Button
					type="button"
					variant="outline"
					size="icon-sm"
					aria-label={t("home.myTasks.calendar.previousMonth")}
					onClick={() => setVisibleMonth(previousMonthStart(monthStart))}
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
					onClick={() => setVisibleMonth(nextUnit(monthStart, "month"))}
				>
					<ChevronRight className="size-4" />
				</Button>
				<Button
					type="button"
					variant="outline"
					size="sm"
					onClick={() => setVisibleMonth(unitStart(today, "month"))}
				>
					{t("home.myTasks.calendar.today")}
				</Button>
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
										return (
											<td
												key={dateKey}
												data-date={dateKey}
												className={cn(
													"h-32 border-b border-r border-border/25 p-1.5 align-top last:border-r-0",
													!isCurrentMonth &&
														"bg-muted/15 text-muted-foreground/45",
													isToday && "bg-primary/5",
												)}
											>
												<div className="mb-1 flex justify-end">
													<time
														dateTime={dateKey}
														className={cn(
															"inline-flex size-6 items-center justify-center rounded-full text-xs tabular-nums",
															isToday &&
																"bg-primary font-semibold text-primary-foreground",
														)}
													>
														{date.getUTCDate()}
													</time>
												</div>
												<div className="max-h-24 space-y-1 overflow-y-auto">
													{dayTasks.map((task) => (
														<CalendarTaskButton
															key={task.id}
															task={task}
															projectName={
																projectsById.get(task.project_id)?.name ??
																task.project_id
															}
															dateLabel={fullDateFormatter.format(date)}
															onClick={() => openTask(task)}
														/>
													))}
												</div>
											</td>
										);
									})}
							</tr>
						))}
					</tbody>
				</table>
			</div>

			{tasksByDay.size === 0 ? (
				<p className="rounded-xl border border-dashed border-border/60 bg-muted/10 px-4 py-6 text-center text-sm text-muted-foreground">
					{t("home.myTasks.calendar.emptyMonth")}
				</p>
			) : null}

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
		</div>
	);
}
