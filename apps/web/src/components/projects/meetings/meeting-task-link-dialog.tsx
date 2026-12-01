import { useMutation, useQueryClient } from "@tanstack/react-query";
import { CalendarClock, FileText } from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Spinner } from "@/components/ui/spinner";
import type { Task } from "@/lib/interaction-api";
import {
	type Meeting,
	meetingQueryKeys,
	updateMeeting,
} from "@/lib/meeting-api";
import { notifyError } from "@/lib/notify";
import { dueMomentValue } from "./schedule";
import { TaskPicker, taskLabel } from "./task-picker";

/** Relinks a scheduled meeting to another task, or to none at all. Saving a
 *  task also moves the meeting's start to that task's due moment — the same
 *  copy-on-link rule the create dialog follows, so "the task's time is the
 *  meeting's time" holds however the link was made. */
export function MeetingTaskLinkDialog({
	projectId,
	meeting,
	sourceTask,
	open,
	onOpenChange,
}: {
	projectId: string;
	meeting: Meeting;
	sourceTask?: Task | null;
	open: boolean;
	onOpenChange: (open: boolean) => void;
}) {
	const { t, i18n } = useTranslation("meetings");
	const queryClient = useQueryClient();
	const [selected, setSelected] = useState<Task | null>(sourceTask ?? null);

	// The page keeps this dialog mounted, and the linked task's own data can
	// still be on its way in on the first render, so the choice is re-seeded
	// every time the dialog is opened rather than only once.
	useEffect(() => {
		if (open) setSelected(sourceTask ?? null);
	}, [open, sourceTask]);

	const moment = selected ? dueMomentValue(selected) : null;
	const momentLabel = moment
		? new Intl.DateTimeFormat(i18n.language, {
				dateStyle: "medium",
				timeStyle: "short",
			}).format(new Date(moment))
		: null;

	const saveMutation = useMutation({
		mutationFn: (task: Task | null) => {
			const due = task ? dueMomentValue(task) : null;
			return updateMeeting(projectId, meeting.id, {
				source_task_id: task?.id ?? null,
				...(due ? { scheduled_at: new Date(due).toISOString() } : {}),
			});
		},
		onSuccess: () => {
			void queryClient.invalidateQueries({
				queryKey: meetingQueryKeys.all(projectId),
			});
			if (sourceTask?.id) {
				void queryClient.invalidateQueries({
					queryKey: ["projects", projectId, "tasks", sourceTask.id],
				});
			}
			onOpenChange(false);
		},
		onError: (error) => notifyError(error, t("taskLink.failed")),
	});

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="sm:max-w-xl">
				<DialogHeader>
					<DialogTitle className="flex items-center gap-2">
						<FileText className="size-4 text-primary" />
						{t("taskLink.title")}
					</DialogTitle>
					<DialogDescription>{t("taskLink.description")}</DialogDescription>
				</DialogHeader>
				<div className="space-y-3">
					<TaskPicker
						projectId={projectId}
						active={open}
						searchPlaceholder={t("taskLink.searchTasks")}
						emptyLabel={t("taskLink.noTasks")}
						selectedId={selected?.id ?? null}
						onSelect={setSelected}
						listClassName="max-h-60"
					/>
					{selected && (
						<div className="flex items-start gap-2 rounded-lg bg-muted/30 p-3 text-sm">
							<CalendarClock className="mt-0.5 size-3.5 shrink-0 text-primary" />
							<span>
								{momentLabel
									? t("taskLink.willStart", {
											task: taskLabel(selected),
											time: momentLabel,
										})
									: t("taskLink.noDueDate", { task: taskLabel(selected) })}
							</span>
						</div>
					)}
				</div>
				<DialogFooter className="sm:justify-between">
					{meeting.source_task_id ? (
						<Button
							variant="ghost"
							className="text-destructive"
							disabled={saveMutation.isPending}
							onClick={() => saveMutation.mutate(null)}
						>
							{t("taskLink.detach")}
						</Button>
					) : (
						<span />
					)}
					<div className="flex gap-2">
						<Button variant="outline" onClick={() => onOpenChange(false)}>
							{t("common.cancel")}
						</Button>
						<Button
							disabled={
								saveMutation.isPending ||
								(selected?.id ?? null) === (sourceTask?.id ?? null)
							}
							onClick={() => saveMutation.mutate(selected)}
						>
							{saveMutation.isPending ? <Spinner className="size-4" /> : null}
							{t("taskLink.save")}
						</Button>
					</div>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}
