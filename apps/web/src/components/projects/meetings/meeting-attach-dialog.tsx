import { useMutation, useQueryClient } from "@tanstack/react-query";
import { FileText } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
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
import { Label } from "@/components/ui/label";
import { Spinner } from "@/components/ui/spinner";
import {
	attachProtocolToTask,
	type Meeting,
	type MeetingProtocolAttachment,
	meetingQueryKeys,
} from "@/lib/meeting-api";
import { notifyError } from "@/lib/notify";
import { TaskPicker } from "./task-picker";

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
	const attachedIds = new Set(
		attachments.map((attachment) => attachment.task_id),
	);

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
					<TaskPicker
						projectId={projectId}
						active={open}
						searchPlaceholder={t("attachments.searchTasks")}
						emptyLabel={t("attachments.noTasks")}
						noteFor={(task) =>
							attachedIds.has(task.id) ? (
								<p className="text-xs text-emerald-600 dark:text-emerald-400">
									{t("attachments.alreadyAttached")}
								</p>
							) : null
						}
						actionFor={(task) => {
							const attached = attachedIds.has(task.id);
							return (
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
							);
						}}
					/>
					<div className="flex items-start gap-2 rounded-lg bg-muted/30 p-3">
						<Checkbox
							id="attach-with-audio"
							checked={withAudio}
							onCheckedChange={(checked) => setWithAudio(checked === true)}
							disabled={meeting.recording_status !== "ready"}
						/>
						<div>
							<Label htmlFor="attach-with-audio">
								{t("attachments.withAudio")}
							</Label>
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
