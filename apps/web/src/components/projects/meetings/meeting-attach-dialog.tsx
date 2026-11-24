import { useInfiniteQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { FileText, Search } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { LoadMoreSentinel } from "@/components/shared/load-more-sentinel";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Spinner } from "@/components/ui/spinner";
import { useTaskPickerSearch } from "@/hooks/use-task-picker-search";
import {
	attachProtocolToTask,
	type Meeting,
	type MeetingProtocolAttachment,
	meetingQueryKeys,
} from "@/lib/meeting-api";
import { tasksPickerInfiniteQueryOptions, type Task } from "@/lib/interaction-api";
import { notifyError } from "@/lib/notify";

function taskLabel(task: Task): string {
	return `#${task.task_number} — ${task.title}`;
}

export function MeetingAttachDialog({
	projectId,
	meeting,
	attachments,
	open,
	onOpenChange,
	onAttached,
}: {
	projectId: string;
	meeting: Meeting;
	attachments: MeetingProtocolAttachment[];
	open: boolean;
	onOpenChange: (open: boolean) => void;
	onAttached?: (taskId: string) => void;
}) {
	const { t } = useTranslation("meetings");
	const queryClient = useQueryClient();
	const [withAudio, setWithAudio] = useState(false);
	const search = useTaskPickerSearch(projectId, open);
	const tasksQuery = useInfiniteQuery({
		...tasksPickerInfiniteQueryOptions(projectId),
		enabled: open && !search.isSearching,
	});
	const tasks = search.isSearching
		? search.results
		: (tasksQuery.data?.pages.flatMap((page) => page.items) ?? []);
	const attachedIds = new Set(attachments.map((attachment) => attachment.task_id));
	const pagination = search.isSearching
		? search.pagination
		: {
				hasMore: !!tasksQuery.hasNextPage,
				isLoadingMore: tasksQuery.isFetchingNextPage,
				onLoadMore: () => void tasksQuery.fetchNextPage(),
			};

	const attachMutation = useMutation({
		mutationFn: (taskId: string) =>
			attachProtocolToTask(projectId, meeting.id, taskId, withAudio),
		onSuccess: (_attachment, taskId) => {
			void queryClient.invalidateQueries({
				queryKey: meetingQueryKeys.detail(projectId, meeting.id),
			});
			void queryClient.invalidateQueries({
				queryKey: ["projects", projectId, "tasks", taskId],
			});
			onAttached?.(taskId);
		},
		onError: (error) => notifyError(error, t("attachments.failed")),
	});

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="sm:max-w-xl">
				<DialogHeader>
					<DialogTitle className="flex items-center gap-2">
						<FileText className="size-4 text-primary" />
						{t("attachments.title")}
					</DialogTitle>
					<DialogDescription>{t("attachments.description")}</DialogDescription>
				</DialogHeader>
				<div className="space-y-3">
					<div className="relative">
						<Search className="pointer-events-none absolute top-2.5 left-3 size-4 text-muted-foreground" />
						<Input
							value={search.search}
							onChange={(event) => search.setSearch(event.target.value)}
							placeholder={t("attachments.searchTasks")}
							className="pl-9"
						/>
					</div>
					<div className="max-h-72 divide-y divide-border/50 overflow-y-auto rounded-lg border border-border/60">
						{tasks.length === 0 ? (
							<p className="p-6 text-center text-sm text-muted-foreground">
								{t("attachments.noTasks")}
							</p>
						) : (
							tasks.map((task) => {
								const attached = attachedIds.has(task.id);
								return (
									<div key={task.id} className="flex items-center gap-3 p-3">
										<div className="min-w-0 flex-1">
											<p className="truncate text-sm font-medium">{taskLabel(task)}</p>
											{attached && (
												<p className="text-xs text-emerald-600 dark:text-emerald-400">
													{t("attachments.alreadyAttached")}
												</p>
											)}
										</div>
										<Button
											size="sm"
											variant="outline"
											disabled={attached || attachMutation.isPending}
											onClick={() => attachMutation.mutate(task.id)}
										>
											{attachMutation.isPending &&
											attachMutation.variables === task.id ? (
												<Spinner className="size-3.5" />
												) : null}
											{t("attachments.attach")}
										</Button>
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
					<div className="flex items-start gap-2 rounded-lg bg-muted/30 p-3">
						<Checkbox
							id="attach-with-audio"
							checked={withAudio}
							onCheckedChange={(checked) => setWithAudio(checked === true)}
							disabled={meeting.recording_status !== "ready"}
						/>
						<div>
							<Label htmlFor="attach-with-audio">{t("attachments.withAudio")}</Label>
							<p className="text-xs text-muted-foreground">
								{t("attachments.withAudioHint")}
							</p>
						</div>
					</div>
				</div>
				<DialogFooter>
					<Button variant="outline" onClick={() => onOpenChange(false)}>
						{t("common.close")}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}
