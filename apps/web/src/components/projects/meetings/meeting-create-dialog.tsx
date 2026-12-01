import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { CalendarClock, FileText, Video, X } from "lucide-react";
import { useState } from "react";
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
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import type { Task } from "@/lib/interaction-api";
import {
	createMeeting,
	type Meeting,
	meetingQueryKeys,
} from "@/lib/meeting-api";
import { notifyError } from "@/lib/notify";
import { defaultScheduledValue, dueMomentValue } from "./schedule";
import { TaskPicker, taskLabel } from "./task-picker";

/** The task a meeting is planned from: just enough of a task to name it and to
 *  read its due moment. */
export type MeetingSourceTask = Pick<Task, "id" | "title"> &
	Partial<Pick<Task, "task_number" | "due_date" | "due_time">>;

export function MeetingCreateDialog({
	projectId,
	open,
	onOpenChange,
	sourceTask: sourceTaskProp,
	onCreated,
}: {
	projectId: string;
	open: boolean;
	onOpenChange: (open: boolean) => void;
	sourceTask?: MeetingSourceTask | null;
	onCreated?: (meeting: Meeting) => void;
}) {
	const { t } = useTranslation("meetings");
	const navigate = useNavigate();
	const queryClient = useQueryClient();
	// A meeting planned from a task starts at that task's due moment, so it is
	// scheduled by default and the switch is already on.
	const initialMoment = sourceTaskProp ? dueMomentValue(sourceTaskProp) : null;
	const [sourceTask, setSourceTask] = useState<MeetingSourceTask | null>(
		sourceTaskProp ?? null,
	);
	const [pickerOpen, setPickerOpen] = useState(false);
	const [title, setTitle] = useState(sourceTaskProp?.title ?? "");
	const [description, setDescription] = useState("");
	const [scheduled, setScheduled] = useState(initialMoment !== null);
	const [scheduledAt, setScheduledAt] = useState(
		() => initialMoment ?? defaultScheduledValue(),
	);
	const [duration, setDuration] = useState(60);

	/** Linking a task copies its due moment into the meeting's start: "the
	 *  task's time is the meeting's time". The meeting keeps its own copy from
	 *  then on — editing the task later does not move it silently. */
	const chooseTask = (next: Task) => {
		setSourceTask(next);
		setTitle((current) =>
			current.trim() === "" || current === sourceTask?.title
				? next.title
				: current,
		);
		const moment = dueMomentValue(next);
		if (moment) {
			setScheduledAt(moment);
			setScheduled(true);
		}
		setPickerOpen(false);
	};

	const detachTask = () => {
		setSourceTask(null);
		setPickerOpen(false);
	};

	const createMutation = useMutation({
		mutationFn: () =>
			createMeeting(projectId, {
				title: title.trim(),
				description: description.trim(),
				duration_minutes: duration,
				scheduled_at: scheduled ? new Date(scheduledAt).toISOString() : null,
				source_task_id: sourceTask?.id ?? null,
			}),
		onSuccess: (meeting) => {
			void queryClient.invalidateQueries({
				queryKey: meetingQueryKeys.all(projectId),
			});
			onOpenChange(false);
			onCreated?.(meeting);
			navigate({
				to: "/projects/$projectId/meetings/$meetingId",
				params: { projectId, meetingId: meeting.id },
			});
		},
		onError: (error) => notifyError(error, t("meetings.create.failed")),
	});

	const canSubmit =
		!!title.trim() &&
		Number.isInteger(duration) &&
		duration >= 5 &&
		duration <= 480 &&
		(!scheduled || !!scheduledAt) &&
		!createMutation.isPending;

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="sm:max-w-lg">
				<DialogHeader>
					<DialogTitle className="flex items-center gap-2">
						<Video className="size-4 text-primary" />
						{t("meetings.create.title")}
					</DialogTitle>
					<DialogDescription>
						{sourceTask
							? t("meetings.create.fromTask", { title: sourceTask.title })
							: t("meetings.create.description")}
					</DialogDescription>
				</DialogHeader>
				<div className="space-y-4">
					<div className="space-y-1.5">
						<Label htmlFor="meeting-title">{t("fields.title")}</Label>
						<Input
							id="meeting-title"
							autoFocus
							value={title}
							onChange={(event) => setTitle(event.target.value)}
							placeholder={t("fields.titlePlaceholder")}
						/>
					</div>
					<div className="space-y-1.5">
						<Label htmlFor="meeting-description">
							{t("fields.description")}
						</Label>
						<Textarea
							id="meeting-description"
							value={description}
							onChange={(event) => setDescription(event.target.value)}
							placeholder={t("fields.descriptionPlaceholder")}
							rows={3}
						/>
					</div>
					<div className="space-y-1.5">
						<Label>{t("fields.task")}</Label>
						{sourceTask ? (
							<div className="flex items-center gap-2 rounded-lg border border-border/60 bg-muted/25 px-3 py-2">
								<FileText className="size-3.5 shrink-0 text-primary" />
								<span className="min-w-0 flex-1 truncate text-sm">
									{taskLabel(sourceTask)}
								</span>
								<Button
									type="button"
									size="sm"
									variant="ghost"
									onClick={() => setPickerOpen((prev) => !prev)}
								>
									{t("meetings.create.changeTask")}
								</Button>
								<Button
									type="button"
									size="sm"
									variant="ghost"
									className="text-destructive"
									aria-label={t("meetings.create.detachTask")}
									onClick={detachTask}
								>
									<X className="size-3.5" />
								</Button>
							</div>
						) : (
							<Button
								type="button"
								variant="outline"
								className="w-full justify-start"
								onClick={() => setPickerOpen((prev) => !prev)}
							>
								<FileText className="size-3.5" />
								{t("meetings.create.linkTask")}
							</Button>
						)}
						{pickerOpen && (
							<TaskPicker
								projectId={projectId}
								active={open && pickerOpen}
								searchPlaceholder={t("meetings.create.searchTasks")}
								emptyLabel={t("meetings.create.noTasks")}
								selectedId={sourceTask?.id}
								onSelect={chooseTask}
								listClassName="max-h-48"
							/>
						)}
					</div>
					<div className="flex items-center justify-between gap-4 rounded-lg border border-border/60 p-3">
						<div>
							<p className="text-sm font-medium">
								{t("meetings.create.schedule")}
							</p>
							<p className="text-xs text-muted-foreground">
								{t("meetings.create.scheduleHint")}
							</p>
						</div>
						<Switch
							checked={scheduled}
							onCheckedChange={setScheduled}
							aria-label={t("meetings.create.schedule")}
						/>
					</div>
					{scheduled && (
						<div className="space-y-1.5">
							<Label
								htmlFor="meeting-scheduled-at"
								className="flex items-center gap-1.5"
							>
								<CalendarClock className="size-3.5" />
								{t("fields.scheduledAt")}
							</Label>
							<Input
								id="meeting-scheduled-at"
								type="datetime-local"
								value={scheduledAt}
								onChange={(event) => setScheduledAt(event.target.value)}
							/>
						</div>
					)}
					<div className="space-y-1.5">
						<Label htmlFor="meeting-duration">
							{t("fields.durationMinutes")}
						</Label>
						<Input
							id="meeting-duration"
							type="number"
							min={5}
							max={480}
							value={duration}
							onChange={(event) => setDuration(Number(event.target.value))}
						/>
					</div>
				</div>
				<DialogFooter>
					<Button variant="outline" onClick={() => onOpenChange(false)}>
						{t("common.cancel")}
					</Button>
					<Button disabled={!canSubmit} onClick={() => createMutation.mutate()}>
						{createMutation.isPending ? <Spinner className="size-4" /> : null}
						{t("meetings.create.submit")}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}
