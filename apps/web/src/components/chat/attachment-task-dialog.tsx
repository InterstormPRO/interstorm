import {
	useInfiniteQuery,
	useMutation,
	useQueryClient,
} from "@tanstack/react-query";
import { Link2, Search } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { LoadMoreSentinel } from "@/components/shared/load-more-sentinel";
import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Spinner } from "@/components/ui/spinner";
import { useTaskPickerSearch } from "@/hooks/use-task-picker-search";
import { linkConversationAttachmentToTask } from "@/lib/attachment-api";
import type { ChatAttachment } from "@/lib/chat-attachments";
import {
	type Task,
	tasksPickerInfiniteQueryOptions,
} from "@/lib/interaction-api";
import { notifyError } from "@/lib/notify";

function taskLabel(task: Task): string {
	return `#${task.task_number} — ${task.title}`;
}

/**
 * Puts one artifact of a conversation onto a task: a picker over this
 * project's tasks, one Attach button per row. The server links the task to the
 * file the conversation already stores, so nothing is uploaded or copied, and
 * linking twice is a no-op. Kept open after attaching, like the meeting
 * protocol dialog, so one file can go to several tasks.
 */
export function AttachmentTaskDialog({
	projectId,
	conversationId,
	attachment,
	open,
	onClose,
}: {
	projectId: string;
	conversationId: string;
	/** The file being linked; kept mounted while the dialog closes. */
	attachment: ChatAttachment;
	open: boolean;
	onClose: () => void;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const attachmentId = attachment.attachmentId;
	const [linked, setLinked] = useState<ReadonlySet<string>>(new Set());

	const search = useTaskPickerSearch(projectId, open);
	const tasksQuery = useInfiniteQuery({
		...tasksPickerInfiniteQueryOptions(projectId),
		enabled: open && !search.isSearching,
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

	const linkMutation = useMutation({
		mutationFn: (taskId: string) =>
			linkConversationAttachmentToTask(
				projectId,
				conversationId,
				attachmentId,
				taskId,
			),
		onSuccess: (_taskAttachment, taskId) => {
			setLinked((prev) => new Set(prev).add(taskId));
			// The task's own view (and its attachment list, keyed as a prefix
			// of this one) now shows the file.
			void queryClient.invalidateQueries({
				queryKey: ["projects", projectId, "tasks", taskId],
			});
		},
		onError: (error) =>
			notifyError(error, t("agents.artifacts.attachDialog.failed")),
	});

	return (
		<Dialog open={open} onOpenChange={(next) => !next && onClose()}>
			<DialogContent className="sm:max-w-xl">
				<DialogHeader>
					<DialogTitle className="flex items-center gap-2">
						<Link2 className="size-4 text-primary" />
						{t("agents.artifacts.attachDialog.title")}
					</DialogTitle>
					<DialogDescription>
						{t("agents.artifacts.attachDialog.description", {
							fileName: attachment.fileName,
						})}
					</DialogDescription>
				</DialogHeader>
				<div className="space-y-3">
					<div className="relative">
						<Search className="pointer-events-none absolute top-2.5 left-3 size-4 text-muted-foreground" />
						<Input
							value={search.search}
							onChange={(event) => search.setSearch(event.target.value)}
							placeholder={t("agents.artifacts.attachDialog.searchTasks")}
							className="pl-9"
						/>
					</div>
					<div className="max-h-72 divide-y divide-border/50 overflow-y-auto rounded-lg border border-border/60">
						{tasks.length === 0 ? (
							<p className="p-6 text-center text-sm text-muted-foreground">
								{t("agents.artifacts.attachDialog.noTasks")}
							</p>
						) : (
							tasks.map((task) => {
								const attached = linked.has(task.id);
								return (
									<div key={task.id} className="flex items-center gap-3 p-3">
										<div className="min-w-0 flex-1">
											<p className="truncate text-sm font-medium">
												{taskLabel(task)}
											</p>
											{attached && (
												<p className="text-xs text-emerald-600 dark:text-emerald-400">
													{t("agents.artifacts.attachDialog.alreadyAttached")}
												</p>
											)}
										</div>
										<Button
											size="sm"
											variant="outline"
											disabled={attached || linkMutation.isPending}
											onClick={() => linkMutation.mutate(task.id)}
										>
											{linkMutation.isPending &&
											linkMutation.variables === task.id ? (
												<Spinner className="size-3.5" />
											) : null}
											{t("agents.artifacts.attachDialog.attach")}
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
				</div>
				<DialogFooter showCloseButton />
			</DialogContent>
		</Dialog>
	);
}
