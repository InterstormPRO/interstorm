import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router";
import {
	ArrowLeft,
	CalendarClock,
	Check,
	Download,
	FileText,
	Link2,
	Mic,
	Pencil,
	PhoneOff,
	Plus,
	RefreshCw,
	Square,
	Trash2,
	UserPlus,
	Users,
	Video,
	X,
} from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { MeetingAttachDialog } from "@/components/projects/meetings/meeting-attach-dialog";
import { MeetingInviteDialog } from "@/components/projects/meetings/meeting-invite-dialog";
import { MeetingProtocolPanel } from "@/components/projects/meetings/meeting-protocol-panel";
import {
	MeetingStatusBadge,
	RecordingStatusBadge,
	TranscriptionStatusBadge,
} from "@/components/projects/meetings/meeting-status-badge";
import { MeetingTaskLinkDialog } from "@/components/projects/meetings/meeting-task-link-dialog";
import {
	dueMomentValue,
	scheduledLocalValue,
} from "@/components/projects/meetings/schedule";
import { taskLabel } from "@/components/projects/meetings/task-picker";
import { NoPermissionState } from "@/components/shared/no-permission-state";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { useProjectPermissions } from "@/hooks/use-project-permissions";
import { isForbiddenError } from "@/lib/api-error";
import { currentUserQueryOptions } from "@/lib/auth-api";
import { type Task, taskQueryOptions } from "@/lib/interaction-api";
import {
	cancelMeeting,
	deleteMeeting,
	endMeeting,
	getMeetingArtifactURL,
	meetingAttachmentsQueryOptions,
	meetingCapabilitiesQueryOptions,
	meetingInvitesQueryOptions,
	meetingParticipantsQueryOptions,
	meetingQueryKeys,
	respondToMeetingInvite,
	retryTranscription,
	revokeMeetingInvite,
	startRecording,
	stopRecording,
	updateMeeting,
	useMeeting,
} from "@/lib/meeting-api";
import { notifyError } from "@/lib/notify";

export const Route = createFileRoute(
	"/_authenticated/projects/$projectId/meetings/$meetingId/",
)({ component: MeetingDetailPage });

function MeetingDetailPage() {
	const { t, i18n } = useTranslation("meetings");
	const { projectId, meetingId } = Route.useParams();
	const navigate = useNavigate();
	const queryClient = useQueryClient();
	const meetingQuery = useMeeting(projectId, meetingId);
	const meeting = meetingQuery.data;
	const currentUser = useQuery(currentUserQueryOptions);
	const capabilities = useQuery(meetingCapabilitiesQueryOptions(projectId));
	const { hasProjectPermission } = useProjectPermissions(projectId);
	const participants = useQuery({
		...meetingParticipantsQueryOptions(projectId, meetingId),
		enabled: !!meeting,
	});
	const invites = useQuery({
		...meetingInvitesQueryOptions(projectId, meetingId),
		enabled: !!meeting,
	});
	const attachments = useQuery({
		...meetingAttachmentsQueryOptions(projectId, meetingId),
		enabled: !!meeting,
	});
	const [inviteOpen, setInviteOpen] = useState(false);
	const [attachOpen, setAttachOpen] = useState(false);
	const [taskLinkOpen, setTaskLinkOpen] = useState(false);
	const [editing, setEditing] = useState(false);
	const [title, setTitle] = useState("");
	const [description, setDescription] = useState("");
	const [duration, setDuration] = useState(60);
	const [scheduledAt, setScheduledAt] = useState("");
	const canWrite = capabilities.data?.can_write === true;
	// The linked task is only known by id on the meeting, so its number and due
	// moment are read from the task itself.
	const sourceTask = useQuery({
		...taskQueryOptions(projectId, meeting?.source_task_id ?? ""),
		enabled: !!meeting?.source_task_id,
	});
	const linkedTask = sourceTask.data ?? null;
	const isHost =
		!!currentUser.data?.id && meeting?.created_by === currentUser.data.id;
	const canAttach = canWrite && hasProjectPermission("tasks:write");
	const dateFormat = new Intl.DateTimeFormat(i18n.language, {
		dateStyle: "medium",
		timeStyle: "short",
	});

	useEffect(() => {
		if (!meeting) return;
		setTitle(meeting.title);
		setDescription(meeting.description);
		setDuration(meeting.duration_minutes);
		setScheduledAt(scheduledLocalValue(meeting.scheduled_at));
	}, [meeting]);

	function invalidate() {
		void queryClient.invalidateQueries({
			queryKey: meetingQueryKeys.all(projectId),
		});
	}

	const updateMutation = useMutation({
		mutationFn: () =>
			updateMeeting(projectId, meetingId, {
				title: title.trim(),
				description: description.trim(),
				duration_minutes: duration,
				scheduled_at: new Date(scheduledAt).toISOString(),
			}),
		onSuccess: () => {
			setEditing(false);
			invalidate();
		},
		onError: (error) => notifyError(error, t("detail.updateFailed")),
	});
	const cancelMutation = useMutation({
		mutationFn: () => cancelMeeting(projectId, meetingId),
		onSuccess: invalidate,
		onError: (error) => notifyError(error, t("detail.cancelFailed")),
	});
	// "Line up with the task": copies the task's due moment onto this meeting's
	// start, one way only — the task is never moved to suit the meeting.
	const alignMutation = useMutation({
		mutationFn: (task: Task) => {
			const due = dueMomentValue(task);
			if (!due) throw new Error("task has no due date");
			return updateMeeting(projectId, meetingId, {
				scheduled_at: new Date(due).toISOString(),
			});
		},
		onSuccess: invalidate,
		onError: (error) => notifyError(error, t("detail.alignFailed")),
	});
	const deleteMutation = useMutation({
		mutationFn: () => deleteMeeting(projectId, meetingId),
		onSuccess: () => {
			invalidate();
			void navigate({
				to: "/projects/$projectId/meetings",
				params: { projectId },
				search: { filter: "upcoming" },
			});
		},
		onError: (error) => notifyError(error, t("detail.deleteFailed")),
	});
	const endMutation = useMutation({
		mutationFn: () => endMeeting(projectId, meetingId),
		onSuccess: invalidate,
		onError: (error) => notifyError(error, t("detail.endFailed")),
	});
	const recordingMutation = useMutation({
		mutationFn: () =>
			meeting?.recording_status === "recording" ||
			meeting?.recording_status === "starting"
				? stopRecording(projectId, meetingId)
				: startRecording(projectId, meetingId),
		onSuccess: invalidate,
		onError: (error) => notifyError(error, t("detail.recordingFailed")),
	});
	const retryMutation = useMutation({
		mutationFn: () => retryTranscription(projectId, meetingId),
		onSuccess: invalidate,
		onError: (error) => notifyError(error, t("detail.retryFailed")),
	});
	const respondMutation = useMutation({
		mutationFn: ({ inviteId, accept }: { inviteId: string; accept: boolean }) =>
			respondToMeetingInvite(projectId, meetingId, inviteId, accept),
		onSuccess: invalidate,
		onError: (error) => notifyError(error, t("invites.respondFailed")),
	});
	const revokeMutation = useMutation({
		mutationFn: (inviteId: string) =>
			revokeMeetingInvite(projectId, meetingId, inviteId),
		onSuccess: invalidate,
		onError: (error) => notifyError(error, t("invites.revokeFailed")),
	});

	if (meetingQuery.isLoading) {
		return (
			<div className="space-y-4 p-6">
				<Skeleton className="h-12 w-2/3" />
				<Skeleton className="h-48 w-full rounded-xl" />
			</div>
		);
	}
	if (meetingQuery.isError && isForbiddenError(meetingQuery.error)) {
		return (
			<div className="p-6">
				<NoPermissionState icon={Video} title={t("page.noPermission")} />
			</div>
		);
	}
	if (!meeting) {
		return (
			<div className="p-6 text-center text-muted-foreground">
				{t("detail.notFound")}
			</div>
		);
	}

	const recordingActive =
		meeting.recording_status === "recording" ||
		meeting.recording_status === "starting";
	const canJoin = meeting.status === "scheduled" || meeting.status === "live";
	const attachmentItems = attachments.data?.items ?? [];

	async function downloadAudio() {
		try {
			const url = await getMeetingArtifactURL(projectId, meetingId, "audio");
			window.open(url, "_blank", "noopener,noreferrer");
		} catch (error) {
			notifyError(error, t("detail.downloadFailed"));
		}
	}

	return (
		<div className="min-h-full">
			<div className="border-b border-border/50 px-6 py-5">
				<Link
					to="/projects/$projectId/meetings"
					params={{ projectId }}
					search={{ filter: "upcoming" }}
					className="mb-4 inline-flex items-center gap-1.5 text-sm text-muted-foreground hover:text-foreground"
				>
					<ArrowLeft className="size-3.5" />
					{t("page.title")}
				</Link>
				<div className="flex flex-wrap items-start justify-between gap-4">
					<div className="min-w-0">
						<div className="flex flex-wrap items-center gap-2">
							<MeetingStatusBadge status={meeting.status} />
							<RecordingStatusBadge status={meeting.recording_status} />
							<TranscriptionStatusBadge status={meeting.transcription_status} />
						</div>
						<h1 className="mt-3 break-words font-[Syne] text-2xl font-bold tracking-tight">
							{meeting.title}
						</h1>
						<div className="mt-2 flex items-center gap-2 text-sm text-muted-foreground">
							<CalendarClock className="size-4" />
							<span>{dateFormat.format(new Date(meeting.scheduled_at))}</span>
							<span>·</span>
							<span>
								{t("page.duration", { minutes: meeting.duration_minutes })}
							</span>
						</div>
					</div>
					<div className="flex flex-wrap gap-2">
						{canJoin && (
							<Button
								onClick={() =>
									void navigate({
										to: "/projects/$projectId/meetings/$meetingId/room",
										params: { projectId, meetingId },
									})
								}
							>
								<Video className="size-4" />
								{t("detail.join")}
							</Button>
						)}
						{canWrite && meeting.status === "scheduled" && (
							<Button variant="outline" onClick={() => setEditing(true)}>
								<Pencil className="size-4" />
								{t("detail.edit")}
							</Button>
						)}
					</div>
				</div>
			</div>

			<div className="grid gap-6 p-6 xl:grid-cols-[minmax(0,1fr)_22rem]">
				<div className="min-w-0 space-y-6">
					<section className="rounded-xl border border-border/60 bg-card p-5">
						<h2 className="text-sm font-semibold">{t("detail.about")}</h2>
						{meeting.description ? (
							<p className="mt-3 whitespace-pre-wrap text-sm text-muted-foreground">
								{meeting.description}
							</p>
						) : (
							<p className="mt-3 text-sm text-muted-foreground">
								{t("detail.noDescription")}
							</p>
						)}
						<div className="mt-4 flex flex-wrap items-center gap-2 border-t border-border/40 pt-4">
							<span className="text-xs font-medium tracking-[0.08em] text-muted-foreground/70 uppercase">
								{t("detail.task")}
							</span>
							{meeting.source_task_id ? (
								<Link
									to="/projects/$projectId/tasks/$taskId"
									params={{ projectId, taskId: meeting.source_task_id }}
									className="inline-flex min-w-0 items-center gap-1.5 text-sm text-primary hover:underline"
								>
									<FileText className="size-3.5 shrink-0" />
									<span className="truncate">
										{linkedTask
											? taskLabel(linkedTask)
											: t("detail.sourceTask")}
									</span>
								</Link>
							) : (
								<span className="text-sm text-muted-foreground">
									{t("detail.noTask")}
								</span>
							)}
							{canWrite && meeting.status === "scheduled" && (
								<div className="ms-auto flex flex-wrap items-center gap-2">
									<Button
										size="sm"
										variant="ghost"
										onClick={() => setTaskLinkOpen(true)}
									>
										<Pencil className="size-3.5" />
										{meeting.source_task_id
											? t("detail.changeTask")
											: t("detail.linkTask")}
									</Button>
									{linkedTask && dueMomentValue(linkedTask) && (
										<Button
											size="sm"
											variant="outline"
											disabled={alignMutation.isPending}
											title={t("detail.alignHint")}
											onClick={() => alignMutation.mutate(linkedTask)}
										>
											<CalendarClock className="size-3.5" />
											{t("detail.alignToTask")}
										</Button>
									)}
								</div>
							)}
						</div>
					</section>

					{meeting.protocol_attachment_status === "failed" && (
						<div className="rounded-xl border border-destructive/30 bg-destructive/5 p-4 text-sm text-destructive">
							{t("detail.attachmentFailed")}
						</div>
					)}
					{meeting.last_error && meeting.transcription_status === "failed" && (
						<div className="rounded-xl border border-destructive/30 bg-destructive/5 p-4 text-sm text-destructive">
							{t("detail.transcriptionFailed")}
						</div>
					)}

					<MeetingProtocolPanel
						projectId={projectId}
						meeting={meeting}
						canWrite={canWrite}
					/>

					{meeting.transcription_status === "ready" && (
						<section className="rounded-xl border border-border/60 bg-card p-5">
							<div className="flex flex-wrap items-center justify-between gap-3">
								<h2 className="flex items-center gap-2 text-sm font-semibold">
									<Link2 className="size-4 text-primary" />
									{t("attachments.title")}
								</h2>
								{canAttach && (
									<Button
										size="sm"
										variant="outline"
										onClick={() => setAttachOpen(true)}
									>
										<Plus className="size-3.5" />
										{t("attachments.add")}
									</Button>
								)}
							</div>
							{attachmentItems.length === 0 ? (
								<p className="mt-3 text-sm text-muted-foreground">
									{t("attachments.empty")}
								</p>
							) : (
								<ul className="mt-3 space-y-2">
									{attachmentItems.map((attachment) => (
										<li key={attachment.id}>
											<Link
												to="/projects/$projectId/tasks/$taskId"
												params={{ projectId, taskId: attachment.task_id }}
												className="flex items-center gap-2 rounded-lg bg-muted/30 px-3 py-2 text-sm hover:bg-muted/60"
											>
												<FileText className="size-3.5 text-primary" />
												<span>
													{t("attachments.task", {
														id: attachment.task_id.slice(0, 8),
													})}
												</span>
											</Link>
										</li>
									))}
								</ul>
							)}
						</section>
					)}
				</div>

				<aside className="space-y-6">
					<section className="rounded-xl border border-border/60 bg-card p-5">
						<h2 className="flex items-center gap-2 text-sm font-semibold">
							<Mic className="size-4 text-primary" />
							{t("detail.recording")}
						</h2>
						<div className="mt-3">
							<RecordingStatusBadge status={meeting.recording_status} />
						</div>
						<p className="mt-3 text-xs text-muted-foreground">
							{t("detail.consentHint")}
						</p>
						<div className="mt-4 flex flex-wrap gap-2">
							{isHost && meeting.status === "live" && (
								<Button
									size="sm"
									variant={recordingActive ? "destructive" : "default"}
									disabled={recordingMutation.isPending}
									onClick={() => recordingMutation.mutate()}
								>
									{recordingMutation.isPending ? (
										<Spinner className="size-3.5" />
									) : recordingActive ? (
										<Square className="size-3.5" />
									) : (
										<Mic className="size-3.5" />
									)}
									{t(
										recordingActive
											? "detail.stopRecording"
											: "detail.startRecording",
									)}
								</Button>
							)}
							{(meeting.recording_status === "ready" ||
								meeting.recording_status === "expired") && (
								<Button
									size="sm"
									variant="outline"
									onClick={() => void downloadAudio()}
									disabled={meeting.recording_status === "expired"}
								>
									<Download className="size-3.5" />
									{t("detail.downloadAudio")}
								</Button>
							)}
						</div>
						{meeting.transcription_status === "failed" && canWrite && (
							<Button
								className="mt-3 w-full"
								size="sm"
								variant="outline"
								disabled={retryMutation.isPending}
								onClick={() => retryMutation.mutate()}
							>
								<RefreshCw className="size-3.5" />
								{t("detail.retryTranscription")}
							</Button>
						)}
					</section>

					<section className="rounded-xl border border-border/60 bg-card p-5">
						<div className="flex items-center justify-between gap-2">
							<h2 className="flex items-center gap-2 text-sm font-semibold">
								<Users className="size-4 text-primary" />
								{t("participants.title")}
							</h2>
							{canWrite && (
								<Button
									size="sm"
									variant="ghost"
									onClick={() => setInviteOpen(true)}
								>
									<UserPlus className="size-3.5" />
									{t("invites.title")}
								</Button>
							)}
						</div>
						{participants.isLoading ? (
							<Spinner className="mt-4 size-4" />
						) : (
							<ul className="mt-3 space-y-2">
								{(participants.data?.items ?? []).map((participant) => (
									<li
										key={participant.id}
										className="flex items-center gap-2 text-sm"
									>
										<span className="size-2 rounded-full bg-emerald-500" />
										<span className="truncate">{participant.display_name}</span>
										{participant.role === "guest" && (
											<span className="text-xs text-muted-foreground">
												{t("participants.guest")}
											</span>
										)}
									</li>
								))}
								{(participants.data?.items.length ?? 0) === 0 && (
									<li className="text-sm text-muted-foreground">
										{t("participants.empty")}
									</li>
								)}
							</ul>
						)}
					</section>

					<section className="rounded-xl border border-border/60 bg-card p-5">
						<h2 className="text-sm font-semibold">{t("invites.title")}</h2>
						{invites.isLoading ? (
							<Spinner className="mt-4 size-4" />
						) : (
							<ul className="mt-3 space-y-3">
								{(invites.data?.items ?? []).map((invite) => (
									<li key={invite.id} className="rounded-lg bg-muted/25 p-3">
										<div className="flex items-center justify-between gap-2">
											<p className="truncate text-sm font-medium">
												{invite.kind === "member"
													? invite.member_name
													: invite.kind === "guest_link"
														? invite.label || t("invites.sharedLinkFallback")
														: invite.guest_name}
											</p>
											<span className="text-xs text-muted-foreground">
												{t(`invites.status.${invite.status}`)}
											</span>
										</div>
										{invite.kind === "guest_link" && invite.max_uses ? (
											<p className="mt-1 text-xs text-muted-foreground">
												{t("invites.activeUsage", {
													active: invite.active_count ?? 0,
													max: invite.max_uses,
												})}
											</p>
										) : null}
										<div className="mt-2 flex gap-2">
											{invite.can_respond && invite.status === "invited" && (
												<>
													<Button
														size="sm"
														variant="outline"
														disabled={respondMutation.isPending}
														onClick={() =>
															respondMutation.mutate({
																inviteId: invite.id,
																accept: true,
															})
														}
													>
														<Check className="size-3" />
														{t("invites.accept")}
													</Button>
													<Button
														size="sm"
														variant="ghost"
														disabled={respondMutation.isPending}
														onClick={() =>
															respondMutation.mutate({
																inviteId: invite.id,
																accept: false,
															})
														}
													>
														<X className="size-3" />
														{t("invites.decline")}
													</Button>
												</>
											)}
											{canWrite && invite.status !== "revoked" && (
												<Button
													size="sm"
													variant="ghost"
													className="ml-auto text-destructive"
													disabled={revokeMutation.isPending}
													onClick={() => revokeMutation.mutate(invite.id)}
												>
													<Trash2 className="size-3" />
													{t("invites.revoke")}
												</Button>
											)}
										</div>
									</li>
								))}
								{(invites.data?.items.length ?? 0) === 0 && (
									<li className="text-sm text-muted-foreground">
										{t("invites.empty")}
									</li>
								)}
							</ul>
						)}
					</section>

					{(canWrite || isHost) &&
						meeting.status !== "cancelled" &&
						meeting.status !== "ended" && (
							<section className="space-y-2 rounded-xl border border-border/60 p-5">
								{isHost && meeting.status === "live" && (
									<Button
										className="w-full"
										variant="destructive"
										disabled={endMutation.isPending}
										onClick={() => endMutation.mutate()}
									>
										<PhoneOff className="size-4" />
										{t("detail.end")}
									</Button>
								)}
								{canWrite && (
									<Button
										className="w-full"
										variant="outline"
										disabled={cancelMutation.isPending}
										onClick={() => {
											if (window.confirm(t("detail.cancelConfirm")))
												cancelMutation.mutate();
										}}
									>
										{t("detail.cancel")}
									</Button>
								)}
								{isHost && (
									<Button
										className="w-full"
										variant="ghost"
										disabled={deleteMutation.isPending}
										onClick={() => {
											if (window.confirm(t("detail.deleteConfirm")))
												deleteMutation.mutate();
										}}
									>
										<Trash2 className="size-4" />
										{t("detail.delete")}
									</Button>
								)}
							</section>
						)}
				</aside>
			</div>

			<MeetingInviteDialog
				projectId={projectId}
				meetingId={meetingId}
				open={inviteOpen}
				onOpenChange={setInviteOpen}
			/>
			<MeetingAttachDialog
				projectId={projectId}
				meeting={meeting}
				attachments={attachmentItems}
				open={attachOpen}
				onOpenChange={setAttachOpen}
			/>
			<MeetingTaskLinkDialog
				projectId={projectId}
				meeting={meeting}
				sourceTask={linkedTask}
				open={taskLinkOpen}
				onOpenChange={setTaskLinkOpen}
			/>
			{editing && (
				<div
					className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4"
					role="dialog"
					aria-modal="true"
					aria-label={t("detail.edit")}
				>
					<form
						className="w-full max-w-lg space-y-4 rounded-xl border bg-background p-6 shadow-xl"
						onSubmit={(event) => {
							event.preventDefault();
							updateMutation.mutate();
						}}
					>
						<h2 className="text-lg font-semibold">{t("detail.edit")}</h2>
						<div>
							<Label htmlFor="edit-meeting-title">{t("fields.title")}</Label>
							<Input
								id="edit-meeting-title"
								value={title}
								onChange={(event) => setTitle(event.target.value)}
								required
							/>
						</div>
						<div>
							<Label htmlFor="edit-meeting-description">
								{t("fields.description")}
							</Label>
							<Textarea
								id="edit-meeting-description"
								value={description}
								onChange={(event) => setDescription(event.target.value)}
							/>
						</div>
						<div>
							<Label htmlFor="edit-meeting-date">
								{t("fields.scheduledAt")}
							</Label>
							<Input
								id="edit-meeting-date"
								type="datetime-local"
								value={scheduledAt}
								onChange={(event) => setScheduledAt(event.target.value)}
								required
							/>
						</div>
						<div>
							<Label htmlFor="edit-meeting-duration">
								{t("fields.durationMinutes")}
							</Label>
							<Input
								id="edit-meeting-duration"
								type="number"
								min={5}
								max={480}
								value={duration}
								onChange={(event) => setDuration(Number(event.target.value))}
								required
							/>
						</div>
						<div className="flex justify-end gap-2">
							<Button
								type="button"
								variant="outline"
								onClick={() => setEditing(false)}
							>
								{t("common.cancel")}
							</Button>
							<Button
								type="submit"
								disabled={updateMutation.isPending || !title.trim()}
							>
								{updateMutation.isPending && <Spinner className="size-4" />}
								{t("detail.save")}
							</Button>
						</div>
					</form>
				</div>
			)}
		</div>
	);
}
