import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { CalendarClock, Video } from "lucide-react";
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
import {
	createMeeting,
	type Meeting,
	meetingQueryKeys,
} from "@/lib/meeting-api";
import { notifyError } from "@/lib/notify";

function localDateTimeValue(date: Date): string {
	const offset = date.getTimezoneOffset() * 60_000;
	return new Date(date.getTime() - offset).toISOString().slice(0, 16);
}

export function MeetingCreateDialog({
	projectId,
	open,
	onOpenChange,
	sourceTask,
	onCreated,
}: {
	projectId: string;
	open: boolean;
	onOpenChange: (open: boolean) => void;
	sourceTask?: { id: string; title: string } | null;
	onCreated?: (meeting: Meeting) => void;
}) {
	const { t } = useTranslation("meetings");
	const navigate = useNavigate();
	const queryClient = useQueryClient();
	const [title, setTitle] = useState(sourceTask?.title ?? "");
	const [description, setDescription] = useState("");
	const [scheduled, setScheduled] = useState(false);
	const [scheduledAt, setScheduledAt] = useState(() =>
		localDateTimeValue(new Date(Date.now() + 60 * 60 * 1000)),
	);
	const [duration, setDuration] = useState(60);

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
						<Label htmlFor="meeting-title">{t("meetings.fields.title")}</Label>
						<Input
							id="meeting-title"
							autoFocus
							value={title}
							onChange={(event) => setTitle(event.target.value)}
							placeholder={t("meetings.fields.titlePlaceholder")}
						/>
					</div>
					<div className="space-y-1.5">
						<Label htmlFor="meeting-description">
							{t("meetings.fields.description")}
						</Label>
						<Textarea
							id="meeting-description"
							value={description}
							onChange={(event) => setDescription(event.target.value)}
							placeholder={t("meetings.fields.descriptionPlaceholder")}
							rows={3}
						/>
					</div>
					<div className="flex items-center justify-between gap-4 rounded-lg border border-border/60 p-3">
						<div>
							<p className="text-sm font-medium">{t("meetings.create.schedule")}</p>
							<p className="text-xs text-muted-foreground">
								{t("meetings.create.scheduleHint")}
							</p>
						</div>
						<Switch checked={scheduled} onCheckedChange={setScheduled} />
					</div>
					{scheduled && (
						<div className="space-y-1.5">
							<Label htmlFor="meeting-scheduled-at" className="flex items-center gap-1.5">
								<CalendarClock className="size-3.5" />
								{t("meetings.fields.scheduledAt")}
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
							{t("meetings.fields.durationMinutes")}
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
