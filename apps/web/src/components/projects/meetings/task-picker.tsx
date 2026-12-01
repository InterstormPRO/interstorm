import { useInfiniteQuery } from "@tanstack/react-query";
import { Check, Search } from "lucide-react";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { LoadMoreSentinel } from "@/components/shared/load-more-sentinel";
import { Input } from "@/components/ui/input";
import { useTaskPickerSearch } from "@/hooks/use-task-picker-search";
import {
	type Task,
	tasksPickerInfiniteQueryOptions,
} from "@/lib/interaction-api";
import { cn } from "@/lib/utils";

/** "#12 — Title", or the bare title when the number is not at hand. */
export function taskLabel(task: {
	task_number?: number;
	title: string;
}): string {
	return task.task_number ? `#${task.task_number} — ${task.title}` : task.title;
}

/** The search box and paginated task list shared by every "pick a task in this
 *  project" surface (protocol attach, meeting task link). Past two characters
 *  the search goes to the server, so a project with thousands of tasks is
 *  still reachable; below that the plain first page is listed.
 *
 *  `active` gates the queries on the surrounding dialog being open. Rows are
 *  buttons when `onSelect` is given (a single choice) and plain rows otherwise
 *  (the per-row `actionFor` button decides what happens). */
export function TaskPicker({
	projectId,
	active,
	searchPlaceholder,
	emptyLabel,
	selectedId,
	onSelect,
	noteFor,
	actionFor,
	listClassName,
}: {
	projectId: string;
	active: boolean;
	searchPlaceholder: string;
	emptyLabel: string;
	selectedId?: string | null;
	onSelect?: (task: Task) => void;
	noteFor?: (task: Task) => ReactNode;
	actionFor?: (task: Task) => ReactNode;
	listClassName?: string;
}) {
	const { t } = useTranslation("meetings");
	const search = useTaskPickerSearch(projectId, active);
	const tasksQuery = useInfiniteQuery({
		...tasksPickerInfiniteQueryOptions(projectId),
		enabled: active && !search.isSearching,
	});
	const tasks = search.isSearching
		? search.results
		: (tasksQuery.data?.pages.flatMap((page) => page.items) ?? []);
	const pagination = search.isSearching
		? search.pagination
		: {
				hasMore: !!tasksQuery.hasNextPage,
				isLoadingMore: tasksQuery.isFetchingNextPage,
				onLoadMore: () => void tasksQuery.fetchNextPage(),
			};

	return (
		<div className="space-y-3">
			<div className="relative">
				<Search className="pointer-events-none absolute top-2.5 left-3 size-4 text-muted-foreground" />
				<Input
					value={search.search}
					onChange={(event) => search.setSearch(event.target.value)}
					placeholder={searchPlaceholder}
					className="pl-9"
				/>
			</div>
			<div
				className={cn(
					"max-h-72 divide-y divide-border/50 overflow-y-auto rounded-lg border border-border/60",
					listClassName,
				)}
			>
				{tasks.length === 0 ? (
					<p className="p-6 text-center text-sm text-muted-foreground">
						{emptyLabel}
					</p>
				) : (
					tasks.map((task) => {
						const selected = task.id === selectedId;
						const body = (
							<>
								<p className="truncate text-sm font-medium">
									{taskLabel(task)}
								</p>
								{noteFor?.(task)}
							</>
						);
						return (
							<div
								key={task.id}
								className={cn(
									"flex items-center gap-3 p-3",
									selected && "bg-primary/5",
								)}
							>
								{onSelect ? (
									<button
										type="button"
										className="flex min-w-0 flex-1 items-center gap-2 text-left"
										aria-pressed={selected}
										onClick={() => onSelect(task)}
									>
										<span className="min-w-0 flex-1">{body}</span>
										{selected && (
											<Check
												className="size-4 shrink-0 text-primary"
												aria-label={t("taskPicker.selected")}
											/>
										)}
									</button>
								) : (
									<div className="min-w-0 flex-1">{body}</div>
								)}
								{actionFor?.(task)}
							</div>
						);
					})
				)}
				<LoadMoreSentinel
					hasMore={pagination.hasMore}
					isLoadingMore={pagination.isLoadingMore}
					onLoadMore={pagination.onLoadMore}
				/>
			</div>
		</div>
	);
}
