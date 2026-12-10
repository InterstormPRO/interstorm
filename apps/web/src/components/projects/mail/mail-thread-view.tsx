import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
	ArrowLeft,
	Download,
	FileText,
	Link2,
	Loader2,
	LogOut,
	Mail,
	Paperclip,
	Reply,
	Unlink,
	UserPlus,
} from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { InlineNotice } from "@/components/shared/inline-notice";
import { NoPermissionState } from "@/components/shared/no-permission-state";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import {
	Dialog,
	DialogClose,
	DialogContent,
	DialogDescription,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { useProjectPermissions } from "@/hooks/use-project-permissions";
import { useTaskPickerSearch } from "@/hooks/use-task-picker-search";
import {
	ApiErrorCode,
	getApiErrorCode,
	isForbiddenError,
} from "@/lib/api-error";
import { currentUserQueryOptions } from "@/lib/auth-api";
import { formatDate } from "@/lib/format-date";
import {
	createMailThreadTask,
	fetchMailMessageBody,
	linkMailThreadTask,
	type MailMessage,
	type MailThreadDetail,
	type MailTriageStatus,
	mailAttachmentsQueryOptions,
	mailThreadQueryOptions,
	newMailIdempotencyKey,
	replyMailThread,
	unlinkMailThreadTask,
	updateMailThread,
} from "@/lib/mail-api";
import { useMemberDirectory } from "@/lib/member-directory";
import { cn } from "@/lib/utils";

/** The moves a person can make, in the order the service desk reads them. */
const TRIAGE_ACTIONS: MailTriageStatus[] = [
	"new",
	"in_progress",
	"resolved",
	"skipped",
];

function formatBytes(bytes: number): string {
	if (bytes < 1024) return `${bytes} B`;
	if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} kB`;
	return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

/** One address per line or comma, the way people paste a recipient list. */
function parseAddresses(raw: string): string[] {
	return raw
		.split(/[\s,;]+/)
		.map((addr) => addr.trim())
		.filter(Boolean);
}

/**
 * A letter's HTML is the sender's own, and nothing on this installation sanitizes it
 * on the way in, so it never reaches the DOM as markup: the text it carries is
 * extracted instead. A script cannot run out of a text node, and a support team
 * reading an answer does not need the sender's styling.
 */
function htmlToText(html: string): string {
	if (typeof window === "undefined" || !window.DOMParser) return html;
	try {
		return (
			new DOMParser().parseFromString(html, "text/html").body?.textContent ?? ""
		);
	} catch {
		return "";
	}
}

/**
 * One request: its letters oldest first, the triage move, the task it became, and the
 * answer typed at the bottom.
 *
 * Opening it clears the unread badge on the server, so this screen never posts
 * `/seen` for the thread it is showing. Everything else is a person's decision: the
 * mailbox and the threading headers of a reply come from the request, and no
 * derivation moves a triage state that a human has just set.
 */
export function MailThreadView({
	projectId,
	threadId,
}: {
	projectId: string;
	threadId: string;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const { hasProjectPermission, isLoading: isPermissionsLoading } =
		useProjectPermissions(projectId);
	const canRead = hasProjectPermission("mail:read");
	const canWrite = hasProjectPermission("mail:write");
	const canCreateTask =
		canWrite &&
		(hasProjectPermission("tasks:write") || hasProjectPermission("tasks:*"));
	const getMember = useMemberDirectory(projectId);
	const { data: me } = useQuery(currentUserQueryOptions);

	const queryOptions = mailThreadQueryOptions(projectId, threadId);
	const detailQuery = useQuery({ ...queryOptions, enabled: canRead });
	const detail = detailQuery.data;
	const thread = detail?.thread;

	const triageMutation = useMutation({
		mutationFn: (status: MailTriageStatus) =>
			updateMailThread(projectId, threadId, {
				status,
				// A closing move has to say why, and the why decides what may undo it:
				// an answer that already left the mailbox is 'answered' (a later letter
				// reopens it), a hand closure is 'manual' (nothing reopens it), and a
				// skipped request is 'final'.
				...(status === "resolved"
					? {
							resolution_reason: detail?.messages.some(
								(m) => m.direction === "out",
							)
								? ("answered" as const)
								: ("manual" as const),
						}
					: status === "skipped"
						? { resolution_reason: "final" as const }
						: {}),
			}),
		onSuccess: (updated) => {
			queryClient.setQueryData(
				queryOptions.queryKey,
				(previous: MailThreadDetail | undefined) =>
					previous ? { ...previous, thread: updated } : previous,
			);
			void queryClient.invalidateQueries({
				queryKey: ["projects", projectId, "mail", "threads"],
			});
		},
	});

	const assignMutation = useMutation({
		mutationFn: (account: { assignee_id?: string; clear_assignee?: boolean }) =>
			updateMailThread(projectId, threadId, account),
		onSuccess: (updated) => {
			queryClient.setQueryData(
				queryOptions.queryKey,
				(previous: MailThreadDetail | undefined) =>
					previous ? { ...previous, thread: updated } : previous,
			);
		},
	});

	const createTaskMutation = useMutation({
		mutationFn: () => createMailThreadTask(projectId, threadId, {}),
		onSuccess: () => {
			void queryClient.invalidateQueries(queryOptions);
			void queryClient.invalidateQueries({
				queryKey: ["projects", projectId, "mail", "threads"],
			});
		},
	});

	const noPermission =
		!isPermissionsLoading &&
		(!canRead || (detailQuery.isError && isForbiddenError(detailQuery.error)));

	const [linkOpen, setLinkOpen] = useState(false);
	const linkMutation = useMutation({
		mutationFn: (taskId: string) =>
			linkMailThreadTask(projectId, threadId, taskId),
		onSuccess: (updated) => {
			setLinkOpen(false);
			queryClient.setQueryData(
				queryOptions.queryKey,
				(previous: MailThreadDetail | undefined) =>
					previous ? { ...previous, thread: updated } : previous,
			);
		},
	});

	if (noPermission) {
		return (
			<NoPermissionState
				icon={Mail}
				title={t("mail.thread.noPermission.title")}
				description={t("mail.thread.noPermission.description")}
			/>
		);
	}

	if (detailQuery.isPending) {
		return (
			<div className="flex flex-col gap-3">
				<Skeleton className="h-24 rounded-xl" />
				{Array.from({ length: 2 }).map((_, i) => (
					// biome-ignore lint/suspicious/noArrayIndexKey: skeleton
					<Skeleton key={i} className="h-40 rounded-xl" />
				))}
			</div>
		);
	}

	if (detailQuery.isError) {
		return (
			<InlineNotice tone="error">{t("mail.thread.loadFailed")}</InlineNotice>
		);
	}

	if (!thread) {
		return (
			<p className="rounded-xl border border-dashed px-4 py-10 text-center text-sm text-muted-foreground">
				{t("mail.thread.notFound")}
			</p>
		);
	}

	const assignee = thread.assignee_id
		? getMember(thread.assignee_id)
		: undefined;
	const isMine = !!me?.id && thread.assignee_id === me.id;

	return (
		<div className="flex flex-col gap-4">
			<Link
				to="/projects/$projectId/mail"
				params={{ projectId }}
				search={{ view: "requests" }}
				className={cn(
					buttonVariants({ variant: "ghost", size: "sm" }),
					"w-fit",
				)}
			>
				<ArrowLeft className="size-4" />
				{t("mail.thread.back")}
			</Link>

			<header className="flex flex-col gap-3 rounded-xl border border-border/60 bg-card p-4">
				<div className="flex flex-wrap items-start justify-between gap-3">
					<div className="min-w-0">
						<h2 className="text-base font-semibold break-words">
							{thread.subject || t("mail.triage.noSubject")}
						</h2>
						<p className="mt-0.5 text-xs text-muted-foreground">
							{t("mail.thread.letters", { count: thread.message_count })} ·{" "}
							{formatDate(thread.first_message_at, {
								month: "long",
								day: "numeric",
								hour: "2-digit",
								minute: "2-digit",
							})}
							{detail?.mailbox
								? ` · ${detail.mailbox.display_name || detail.mailbox.email}`
								: ""}
						</p>
					</div>
					<div className="flex flex-wrap items-center gap-2">
						<Badge variant="secondary">
							{t(`mail.triage.statuses.${thread.triage_status}`)}
						</Badge>
						{thread.resolution_reason && thread.resolution_reason !== "none" ? (
							<Badge variant="outline">
								{t(`mail.reasons.${thread.resolution_reason}`)}
							</Badge>
						) : null}
					</div>
				</div>

				{canWrite ? (
					<div className="flex flex-wrap items-center gap-1">
						{TRIAGE_ACTIONS.map((status) => (
							<Button
								key={status}
								size="sm"
								variant={
									status === thread.triage_status ? "secondary" : "outline"
								}
								disabled={
									status === thread.triage_status ||
									triageMutation.isPending ||
									// A request already closed by its task answers this move from the
									// board instead: the derivation is one-directional.
									(status === "resolved" && thread.triage_status === "resolved")
								}
								onClick={() => triageMutation.mutate(status)}
							>
								{triageMutation.isPending && status !== thread.triage_status ? (
									<Loader2 className="size-3.5 animate-spin" />
								) : null}
								{t(`mail.thread.actions.${status}`)}
							</Button>
						))}
						{triageMutation.isError ? (
							<span className="text-xs text-destructive">
								{getApiErrorCode(triageMutation.error) ===
								ApiErrorCode.MailStatusInvalid
									? t("mail.thread.errors.transitionInvalid")
									: t("mail.thread.errors.triageFailed")}
							</span>
						) : null}
					</div>
				) : null}

				<div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
					{assignee ? (
						<span className="flex items-center gap-1.5">
							{t("mail.thread.assignee", {
								name: assignee.full_name || assignee.username,
							})}
						</span>
					) : (
						<span>{t("mail.thread.unassigned")}</span>
					)}
					{canWrite ? (
						isMine ? (
							<Button
								size="sm"
								variant="ghost"
								disabled={assignMutation.isPending}
								onClick={() => assignMutation.mutate({ clear_assignee: true })}
							>
								<LogOut className="size-3.5" />
								{t("mail.thread.release")}
							</Button>
						) : (
							<Button
								size="sm"
								variant="ghost"
								disabled={!me?.id || assignMutation.isPending}
								onClick={() =>
									me?.id && assignMutation.mutate({ assignee_id: me.id })
								}
							>
								<UserPlus className="size-3.5" />
								{t("mail.thread.take")}
							</Button>
						)
					) : null}
				</div>

				<div className="flex flex-wrap items-center gap-2">
					{thread.task_id ? (
						<>
							<Link
								to="/projects/$projectId/tasks/$taskId"
								params={{ projectId, taskId: thread.task_id }}
								className={buttonVariants({
									variant: "outline",
									size: "sm",
									className: "gap-1.5",
								})}
							>
								<FileText className="size-3.5" />
								{t("mail.thread.openTask")}
							</Link>
							{canWrite ? (
								<Button
									size="sm"
									variant="ghost"
									disabled={linkMutation.isPending}
									onClick={() =>
										unlinkMailThreadTask(projectId, threadId).then(
											(updated) => {
												queryClient.setQueryData(
													queryOptions.queryKey,
													(previous: MailThreadDetail | undefined) =>
														previous
															? { ...previous, thread: updated }
															: previous,
												);
											},
										)
									}
								>
									<Unlink className="size-3.5" />
									{t("mail.thread.unlink")}
								</Button>
							) : null}
						</>
					) : (
						<>
							{canCreateTask ? (
								<Button
									size="sm"
									disabled={createTaskMutation.isPending}
									onClick={() => createTaskMutation.mutate()}
								>
									{createTaskMutation.isPending ? (
										<Spinner className="size-3.5" />
									) : (
										<FileText className="size-3.5" />
									)}
									{t("mail.thread.createTask")}
								</Button>
							) : null}
							{canWrite ? (
								<Button
									size="sm"
									variant="outline"
									onClick={() => setLinkOpen(true)}
								>
									<Link2 className="size-3.5" />
									{t("mail.thread.linkTask")}
								</Button>
							) : null}
							{createTaskMutation.isError ? (
								<span className="text-xs text-destructive">
									{getApiErrorCode(createTaskMutation.error) ===
									ApiErrorCode.MailTaskInProgress
										? t("mail.thread.errors.taskInProgress")
										: t("mail.thread.errors.taskFailed")}
								</span>
							) : null}
						</>
					)}
				</div>
			</header>

			{detail?.body_pending ? (
				<InlineNotice tone="info">
					{t("mail.thread.bodyPending", { count: detail.body_pending })}
				</InlineNotice>
			) : null}

			<div className="flex flex-col gap-3">
				{(detail?.messages ?? []).map((message) => (
					<LetterCard
						key={message.id}
						projectId={projectId}
						message={message}
					/>
				))}
			</div>

			{canWrite ? (
				<ReplyComposer
					key={threadId}
					projectId={projectId}
					threadId={threadId}
					queryKey={queryOptions.queryKey}
					subject={thread.subject}
				/>
			) : null}

			<LinkTaskDialog
				projectId={projectId}
				open={linkOpen}
				onOpenChange={setLinkOpen}
				pending={linkMutation.isPending}
				onPick={(taskId) => linkMutation.mutate(taskId)}
			/>
		</div>
	);
}

/** One letter. Its body may be a header only — the window a mailbox keeps is a
 * retention decision, not a missing letter — so the card can go and fetch the text
 * from the provider, and the answer lands in the same cache entry. */
function LetterCard({
	projectId,
	message,
}: {
	projectId: string;
	message: MailMessage;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const [showAttachments, setShowAttachments] = useState(false);

	const bodyMutation = useMutation({
		mutationFn: () => fetchMailMessageBody(projectId, message.id),
		onSuccess: (loaded) => {
			// The thread's own entry holds the letters, so the fetched body is merged
			// there rather than kept as this card's private copy.
			queryClient.setQueryData(
				mailThreadQueryOptions(projectId, message.thread_id).queryKey,
				(previous: MailThreadDetail | undefined) =>
					previous
						? {
								...previous,
								messages: previous.messages.map((m) =>
									m.id === loaded.id ? loaded : m,
								),
							}
						: previous,
			);
		},
	});

	// The text part is what a person wrote; an HTML-only letter has its markup read
	// out into text rather than rendered (see htmlToText).
	const htmlOnly = !message.body_text && !!message.body_html;
	const body = message.body_text || htmlToText(message.body_html);
	const outgoing = message.direction === "out";

	return (
		<article className="flex flex-col gap-2 rounded-xl border border-border/60 bg-card p-4">
			<div className="flex flex-wrap items-start justify-between gap-2">
				<div className="min-w-0 text-xs text-muted-foreground">
					<span className="font-medium text-foreground">
						{message.from_name || message.from_addr}
					</span>{" "}
					{outgoing ? t("mail.letter.sent") : t("mail.letter.received")}
					{message.to_addrs.length > 0 ? (
						<p className="mt-0.5 truncate">
							{t("mail.letter.to")}: {message.to_addrs.join(", ")}
						</p>
					) : null}
					{message.cc_addrs.length > 0 ? (
						<p className="mt-0.5 truncate">
							{t("mail.letter.cc")}: {message.cc_addrs.join(", ")}
						</p>
					) : null}
				</div>
				<span className="shrink-0 text-xs text-muted-foreground">
					{formatDate(message.sent_at, {
						month: "short",
						day: "numeric",
						hour: "2-digit",
						minute: "2-digit",
					})}
				</span>
			</div>

			{message.is_auto_sender ? (
				<Badge variant="outline" className="w-fit">
					{t("mail.letter.autoSender")}
				</Badge>
			) : null}

			{message.body_state === "headers_only" ? (
				<div className="flex flex-col items-start gap-2 rounded-lg border border-dashed p-3">
					<p className="text-xs text-muted-foreground">
						{t("mail.letter.bodyOutsideWindow")}
					</p>
					<Button
						size="sm"
						variant="outline"
						disabled={bodyMutation.isPending}
						onClick={() => bodyMutation.mutate()}
					>
						{bodyMutation.isPending ? (
							<Spinner className="size-3.5" />
						) : (
							<Download className="size-3.5" />
						)}
						{t("mail.letter.loadBody")}
					</Button>
					{bodyMutation.isError ? (
						<span className="text-xs text-destructive">
							{getApiErrorCode(bodyMutation.error) ===
							ApiErrorCode.MailBodyUnavailable
								? t("mail.letter.errors.bodyUnavailable")
								: t("mail.letter.errors.bodyFailed")}
						</span>
					) : null}
				</div>
			) : body ? (
				<div className="flex flex-col gap-1">
					{htmlOnly ? (
						<p className="text-xs text-muted-foreground">
							{t("mail.letter.htmlRenderedAsText")}
						</p>
					) : null}
					<p className="text-sm break-words whitespace-pre-wrap">{body}</p>
				</div>
			) : (
				<p className="text-sm text-muted-foreground italic">
					{t("mail.letter.noBody")}
				</p>
			)}

			{message.has_attachments ? (
				<div className="flex flex-col gap-2">
					<Button
						size="sm"
						variant="ghost"
						className="w-fit text-muted-foreground"
						onClick={() => setShowAttachments((prev) => !prev)}
					>
						<Paperclip className="size-3.5" />
						{t("mail.letter.attachments")}
					</Button>
					{showAttachments ? (
						<AttachmentList
							projectId={projectId}
							messageId={message.id}
							sizeBytes={message.size_bytes}
						/>
					) : null}
				</div>
			) : null}
		</article>
	);
}

/** An attachment's identity is known from the headers; its bytes are only here when
 * the letter was inside the mailbox's window. Nothing pretends a missing part can be
 * downloaded. */
function AttachmentList({
	projectId,
	messageId,
	sizeBytes,
}: {
	projectId: string;
	messageId: string;
	sizeBytes: number;
}) {
	const { t } = useTranslation("projects");
	const query = useQuery(
		mailAttachmentsQueryOptions(projectId, messageId, true),
	);

	if (query.isPending) {
		return (
			<Spinner aria-hidden="true" className="size-4 text-muted-foreground" />
		);
	}
	if (query.isError || (query.data ?? []).length === 0) {
		return (
			<p className="text-xs text-muted-foreground">
				{t("mail.letter.attachmentsFailed", { size: formatBytes(sizeBytes) })}
			</p>
		);
	}

	return (
		<ul className="flex flex-col gap-1">
			{query.data?.map((attachment) => (
				<li
					key={attachment.id}
					className="flex flex-wrap items-center gap-2 rounded-lg border border-border/60 px-3 py-2 text-xs"
				>
					<Paperclip className="size-3.5 shrink-0 text-muted-foreground" />
					<span className="truncate font-medium">
						{attachment.file_name || attachment.part_name}
					</span>
					<span className="text-muted-foreground">
						{attachment.content_type} · {formatBytes(attachment.size_bytes)}
					</span>
					{attachment.stored ? (
						<Badge variant="secondary" className="text-xs">
							{t("mail.letter.attachmentStored")}
						</Badge>
					) : (
						<Badge variant="outline" className="text-xs">
							{t("mail.letter.attachmentMissing")}
						</Badge>
					)}
				</li>
			))}
		</ul>
	);
}

/** The answer. Recipients default to whoever wrote the newest letter of the request,
 * so the fields that matter are usually the text and nothing else. */
function ReplyComposer({
	projectId,
	threadId,
	queryKey,
	subject,
}: {
	projectId: string;
	threadId: string;
	queryKey: readonly unknown[];
	subject: string;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const [text, setText] = useState("");
	const [to, setTo] = useState("");
	const [showRecipients, setShowRecipients] = useState(false);
	const [error, setError] = useState<string | null>(null);
	// One key per draft, so pressing Send twice is one send. The parent keys this
	// component by thread, which is what hands a different request a fresh draft
	// rather than whatever was half-typed into the previous one.
	const [idempotencyKey, setIdempotencyKey] = useState(newMailIdempotencyKey);

	const mutation = useMutation({
		mutationFn: () =>
			replyMailThread(projectId, threadId, {
				text,
				...(showRecipients && to.trim() ? { to: parseAddresses(to) } : {}),
				// An empty subject keeps the request's own, which is what holds the
				// conversation together in the client's mail app.
				subject: subject || undefined,
				idempotency_key: idempotencyKey,
			}),
		onSuccess: () => {
			setText("");
			setIdempotencyKey(newMailIdempotencyKey());
			void queryClient.invalidateQueries({ queryKey });
			void queryClient.invalidateQueries({
				queryKey: ["projects", projectId, "mail", "threads"],
			});
			void queryClient.invalidateQueries({
				queryKey: ["projects", projectId, "mail", "outbox"],
			});
		},
		onError: (err: unknown) => {
			switch (getApiErrorCode(err)) {
				case ApiErrorCode.MailSendRefused:
					setError(t("mail.reply.errors.sendRefused"));
					break;
				case ApiErrorCode.MailboxRevoked:
					setError(t("mail.reply.errors.revoked"));
					break;
				case ApiErrorCode.MailAuthFailed:
					setError(t("mail.reply.errors.authFailed"));
					break;
				case ApiErrorCode.MailUnreachable:
					setError(t("mail.reply.errors.unreachable"));
					break;
				default:
					setError(t("mail.reply.errors.generic"));
			}
		},
	});

	return (
		<section className="flex flex-col gap-2 rounded-xl border border-border/60 bg-card p-4">
			<Label htmlFor="mail-reply" className="text-sm">
				{t("mail.reply.title")}
			</Label>
			{showRecipients ? (
				<Input
					aria-label={t("mail.reply.to")}
					value={to}
					placeholder="client@example.com"
					onChange={(e) => setTo(e.target.value)}
				/>
			) : (
				<button
					type="button"
					className="self-start text-xs font-medium text-muted-foreground underline underline-offset-4 hover:text-foreground"
					onClick={() => setShowRecipients(true)}
				>
					{t("mail.reply.editRecipients")}
				</button>
			)}
			<Textarea
				id="mail-reply"
				rows={6}
				value={text}
				placeholder={t("mail.reply.placeholder")}
				className="font-sans"
				onChange={(e) => setText(e.target.value)}
			/>
			{error ? <p className="text-sm text-destructive">{error}</p> : null}
			<div className="flex items-center justify-between gap-3">
				<p className="text-xs text-muted-foreground">
					{t("mail.reply.queuedHint")}
				</p>
				<Button
					size="sm"
					className="gap-1.5"
					disabled={mutation.isPending || text.trim().length === 0}
					onClick={() => mutation.mutate()}
				>
					{mutation.isPending ? (
						<Spinner className="size-3.5" />
					) : (
						<Reply className="size-3.5" />
					)}
					{t("mail.reply.send")}
				</Button>
			</div>
		</section>
	);
}

/** Binds the request to a task that already exists — the case a client mails about
 * something the board already holds. */
function LinkTaskDialog({
	projectId,
	open,
	onOpenChange,
	pending,
	onPick,
}: {
	projectId: string;
	open: boolean;
	onOpenChange: (open: boolean) => void;
	pending: boolean;
	onPick: (taskId: string) => void;
}) {
	const { t } = useTranslation("projects");
	const picker = useTaskPickerSearch(projectId, open);

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="sm:max-w-md">
				<DialogHeader>
					<DialogTitle className="text-base">
						{t("mail.linkTask.title")}
					</DialogTitle>
					<DialogDescription>
						{t("mail.linkTask.description")}
					</DialogDescription>
				</DialogHeader>
				<Input
					value={picker.search}
					autoFocus
					placeholder={t("mail.linkTask.searchPlaceholder")}
					aria-label={t("mail.linkTask.searchPlaceholder")}
					onChange={(e) => picker.setSearch(e.target.value)}
				/>
				{picker.isLoading ? (
					<Spinner
						aria-hidden="true"
						className="size-4 text-muted-foreground"
					/>
				) : picker.isSearching && picker.results.length === 0 ? (
					<p className="py-4 text-center text-sm text-muted-foreground">
						{t("mail.linkTask.noResults")}
					</p>
				) : (
					<ul className="flex max-h-80 flex-col gap-1 overflow-y-auto">
						{picker.results.map((task) => (
							<li key={task.id}>
								<button
									type="button"
									disabled={pending}
									className="flex w-full items-center gap-2 rounded-lg px-3 py-2 text-left text-sm hover:bg-accent"
									onClick={() => onPick(task.id)}
								>
									<span className="shrink-0 font-mono text-xs text-muted-foreground">
										#{task.task_number}
									</span>
									<span className="truncate">{task.title}</span>
								</button>
							</li>
						))}
					</ul>
				)}
				<DialogClose render={<Button variant="outline" />}>
					{t("mail.linkTask.cancel")}
				</DialogClose>
			</DialogContent>
		</Dialog>
	);
}
