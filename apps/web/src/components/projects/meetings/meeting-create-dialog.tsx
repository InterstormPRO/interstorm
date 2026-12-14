import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { CalendarClock, FileText, Video, X } from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { useProjectsLookup } from "@/components/home/use-projects-lookup";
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
import {
	Select,
	SelectContent,
	SelectItem,
	SelectTrigger,
	SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import type { Task } from "@/lib/interaction-api";
import {
	createMeeting,
	invalidateMeetingFeeds,
	type Meeting,
	meetingCapabilitiesQueryOptions,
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
	initialScheduledAt,
	onCreated,
}: {
	/** Omitted when the meeting's project is still to be chosen, i.e. when the
	 *  dialog is opened from the home calendar rather than from a project. */
	projectId?: string;
	open: boolean;
	onOpenChange: (open: boolean) => void;
	sourceTask?: MeetingSourceTask | null;
	/** `datetime-local` value of the calendar slot the person clicked. */
	initialScheduledAt?: string;
	onCreated?: (meeting: Meeting) => void;
}) {
	const { t } = useTranslation("meetings");
	const navigate = useNavigate();
	const queryClient = useQueryClient();
	const { projects } = useProjectsLookup();
	const [pickedProject, setPickedProject] = useState("");
	const project = projectId ?? pickedProject;
	// Without a project id from the caller the meeting belongs to whatever the
	// person picks here, so its rights are unknown until capabilities answers.
	const picksProject = !projectId;
	// A meeting planned from a task starts at that task's due moment, so it is
	// scheduled by default and the switch is already on. A calendar slot wins
	// over the task, because it is the moment the person just clicked.
	const initialMoment =
		initialScheduledAt ??
		(sourceTaskProp ? dueMomentValue(sourceTaskProp) : null);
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

	// The calendar keeps the dialog mounted and moves it from slot to slot, so a
	// fresh opening has to re-seed the form instead of keeping the last draft.
	const seedTaskId = sourceTaskProp?.id ?? null;
	const seedMoment = initialScheduledAt ?? null;
	// biome-ignore lint/correctness/useExhaustiveDependencies: reseeding on every render would erase what the person typed; an opening is exactly one seed.
	useEffect(() => {
		if (!open) return;
		setSourceTask(sourceTaskProp ?? null);
		setTitle(sourceTaskProp?.title ?? "");
		setDescription("");
		setPickerOpen(false);
		setDuration(60);
		const moment = seedMoment ?? (seedTaskId ? initialMoment : null);
		setScheduled(moment !== null);
		setScheduledAt(moment ?? defaultScheduledValue());
	}, [open, seedTaskId, seedMoment]);

	const capabilities = useQuery({
		...meetingCapabilitiesQueryOptions(project),
		enabled: picksProject && open && !!project,
	});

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

	/** A meeting's project never changes after creation and `source_task_id` has
	 *  a foreign key into that same project, so picking another one invalidates
	 *  the task that was linked. */
	const chooseProject = (next: string) => {
		setPickedProject(next);
		setSourceTask(null);
		setPickerOpen(false);
	};

	const createMutation = useMutation({
		mutationFn: () =>
			createMeeting(project, {
				title: title.trim(),
				description: description.trim(),
				duration_minutes: duration,
				scheduled_at: scheduled ? new Date(scheduledAt).toISOString() : null,
				source_task_id: sourceTask?.id ?? null,
			}),
		onSuccess: (meeting) => {
			// The home calendar reads a cross-project feed, so the project's own
			// list alone would leave the month grid stale until reload.
			void invalidateMeetingFeeds(queryClient, meeting.project_id);
			onOpenChange(false);
			onCreated?.(meeting);
			navigate({
				to: "/projects/$projectId/meetings/$meetingId",
				params: { projectId: meeting.project_id, meetingId: meeting.id },
			});
		},
		onError: (error) => notifyError(error, t("meetings.create.failed")),
	});

	/** Why creating is not possible here yet, spelled out for the person rather
	 *  than left to a greyed-out button. */
	const blockedReason = !project
		? t("meetings.create.pickProjectHint")
		: capabilities.isError
			? t("meetings.create.capabilitiesFailed")
			: capabilities.data?.enabled === false
				? t("meetings.create.disabledInProject")
				: capabilities.data && capabilities.data.can_write !== true
					? t("meetings.create.noWriteHint")
					: null;

	const canSubmit =
		!!title.trim() &&
		!!project &&
		Number.isInteger(duration) &&
		duration >= 5 &&
		duration <= 480 &&
		(!scheduled || !!scheduledAt) &&
		(!picksProject || capabilities.data?.can_write === true) &&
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
					{picksProject && (
						<div className="space-y-1.5">
							<Label htmlFor="meeting-project">{t("fields.project")}</Label>
							<Select
								value={project}
								onValueChange={(next) => {
									if (next) chooseProject(next);
								}}
								disabled={createMutation.isPending}
							>
								<SelectTrigger
									id="meeting-project"
									className="w-full"
									aria-label={t("meetings.create.pickProject")}
								>
									<SelectValue
										placeholder={t("meetings.create.pickProjectPlaceholder")}
									/>
								</SelectTrigger>
								<SelectContent>
									{projects.map((option) => (
										<SelectItem key={option.id} value={option.id}>
											{option.name}
										</SelectItem>
									))}
								</SelectContent>
							</Select>
							{blockedReason ? (
								<p className="text-xs text-muted-foreground">{blockedReason}</p>
							) : capabilities.isPending ? (
								<p className="flex items-center gap-1.5 text-xs text-muted-foreground">
									<Spinner className="size-3" />
									{t("meetings.create.checkingProject")}
								</p>
							) : null}
						</div>
					)}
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
					{project && (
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
									key={project}
									projectId={project}
									active={open && pickerOpen}
									searchPlaceholder={t("meetings.create.searchTasks")}
									emptyLabel={t("meetings.create.noTasks")}
									selectedId={sourceTask?.id}
									onSelect={chooseTask}
									listClassName="max-h-48"
								/>
							)}
						</div>
					)}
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
