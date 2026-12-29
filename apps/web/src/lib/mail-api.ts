import { infiniteQueryOptions, queryOptions } from "@tanstack/react-query";

import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";

/** Providers this build speaks, in the order the connect dialog offers them. */
export type MailProvider = "o365" | "yandex360" | "vk_workspace" | "generic";

/** oauth: a token the provider's consent screen issued (pasted until there is a
 * callback route). app_password: a provider-issued app password. */
export type MailAuthKind = "oauth" | "app_password";

/** A mailbox's state. frozen is the worker's pause after a refused credential,
 * revoked is a person's decision; both keep the row so its threads can say why
 * they stopped moving instead of disappearing. */
export type MailboxStatus = "active" | "frozen" | "revoked";

/** Where a request stands in the service desk. */
export type MailTriageStatus = "new" | "in_progress" | "resolved" | "skipped";

/** Why a request is resolved. Only the derived ones roll back when new mail
 * arrives: a person's decision stays made. */
export type MailResolutionReason =
	| "none"
	| "manual"
	| "answered"
	| "task_done"
	| "final";

export type MailDirection = "in" | "out";

/** full: the body is stored. headers_only: the letter fell outside the mailbox's
 * activity window, and opening it fetches the text from the provider. */
export type MailBodyState = "full" | "headers_only";

export type MailOutboxStatus = "queued" | "sent" | "failed";

/**
 * One connected team address. The credential never comes back — `has_credential`
 * is the whole of it, and an oauth mailbox with false waits for its token.
 */
export interface Mailbox {
	id: string;
	/** null is a workspace-wide mailbox; slice 1 only creates project rows. */
	project_id: string | null;
	provider: MailProvider;
	email: string;
	display_name: string;
	auth_kind: MailAuthKind;
	imap_host: string;
	imap_port: number;
	smtp_host: string;
	smtp_port: number;
	username: string;
	has_credential: boolean;
	token_expires_at: string | null;
	folders: string[];
	/** The activity window: 0 stores headers only. */
	body_window_days: number;
	allow_send: boolean;
	status: MailboxStatus;
	last_sync_at: string | null;
	next_attempt_at: string | null;
	/** The block's answer to "why is there nothing here": how many passes refused, and the
	 * provider's own sentence about the last one. */
	consecutive_failures: number;
	last_error: string;
	created_by: string | null;
	created_at: string;
	updated_at: string;
}

/** One request: the letters about it, where triage stands, the task it became. */
export interface MailThread {
	id: string;
	mailbox_id: string;
	project_id: string | null;
	subject: string;
	task_id: string | null;
	triage_status: MailTriageStatus;
	resolution_reason: MailResolutionReason;
	assignee_id: string | null;
	first_message_at: string;
	last_message_at: string;
	unread_count: number;
	message_count: number;
	created_at: string;
	updated_at: string;
}

/** One letter. BodyText/BodyHTML are empty while body_state is headers_only. */
export interface MailMessage {
	id: string;
	thread_id: string;
	mailbox_id: string;
	/** Empty on a letter that carried none; it is not a missing row. */
	message_id: string;
	direction: MailDirection;
	from_addr: string;
	from_name: string;
	to_addrs: string[];
	cc_addrs: string[];
	subject: string;
	sent_at: string;
	size_bytes: number;
	has_attachments: boolean;
	/** An out-of-office reply, an NDN, a list notice: shown, never a reopened request. */
	is_auto_sender: boolean;
	body_state: MailBodyState;
	body_text: string;
	body_html: string;
	body_fetched_at: string | null;
	seen: boolean;
	flags: string[];
	created_at: string;
	updated_at: string;
}

/** A request with its letters, oldest first, in one read. */
export interface MailThreadDetail {
	thread: MailThread;
	mailbox?: Mailbox;
	messages: MailMessage[];
	/** Letters left as headers: the pane offers one "load the rest" for the number. */
	body_pending: number;
}

/** One part of one letter. `stored` says the bytes were fetched; the name and the
 * size are known from the headers either way. */
export interface MailAttachment {
	id: string;
	part_name: string;
	file_name: string;
	content_type: string;
	size_bytes: number;
	stored: boolean;
	attachment_id: string | null;
	created_at: string;
}

/** One row of the send ledger: what was mailed, to whom, what the provider said. */
export interface MailOutboxEntry {
	id: string;
	mailbox_id: string;
	thread_id: string | null;
	account_id: string | null;
	idempotency_key: string;
	to_addrs: string[];
	cc_addrs: string[];
	subject: string;
	size_bytes: number;
	status: MailOutboxStatus;
	provider_message_id: string;
	attempts: number;
	last_error: string;
	created_at: string;
	updated_at: string;
}

/** One provider's registered application, without its secret. */
export interface MailOAuthApplication {
	provider: MailProvider;
	client_id: string;
	has_credential: boolean;
	redirect_url: string;
	authorize_url: string;
	token_url: string;
	scopes: string[];
	updated_by: string | null;
	updated_at: string;
}

/** The "Check" answer: a refused credential is ok=false with its message, not
 * an HTTP error. send_ready splits reading from sending, because a Microsoft
 * tenant with SMTP AUTH switched off can still receive everything. */
export interface MailTestResult {
	ok: boolean;
	folders: string[];
	send_ready: boolean;
	send_detail?: string;
	error?: string;
}

/** One sync pass's accounting. */
export interface MailSyncResult {
	mailbox_id: string;
	pages: number;
	letters: number;
	threads: number;
	reopened: number;
	/** Letters left as headers because they fell outside the activity window. */
	bodyless: number;
	frozen: boolean;
}

/** The thread after its task was created, beside the new task's id — the screen
 * links the card it just made without a second read to learn it. */
export interface MailThreadTask {
	thread: MailThread;
	task_id: string;
}

export interface CreateMailboxInput {
	provider: MailProvider;
	email: string;
	display_name?: string;
	auth_kind?: MailAuthKind;
	/** The app password or the access token, once: sealed on the way in. */
	credential?: string;
	username?: string;
	/** Empty means the provider's preset; only "generic" has nothing to fall back to. */
	imap_host?: string;
	imap_port?: number;
	smtp_host?: string;
	smtp_port?: number;
	folders?: string[];
	body_window_days?: number;
	allow_send?: boolean;
}

/** A partial edit. An omitted credential keeps the stored one — a blank value is
 * refused rather than read as "clear it". */
export type UpdateMailboxInput = Partial<Omit<CreateMailboxInput, "provider">>;

export interface ListThreadsFilter {
	status?: MailTriageStatus;
	mailbox?: string;
	task?: string;
	q?: string;
	limit?: number;
	offset?: number;
}

export interface MailThreadsPage {
	items: MailThread[];
	/** Absent once a page came back short, which is the screen's "that is all". */
	next_offset?: number;
}

export interface SendMailInput {
	mailbox_id: string;
	/** Optional: a letter with none opens its own request. */
	thread_id?: string;
	to: string[];
	cc?: string[];
	subject: string;
	text?: string;
	html?: string;
	/** The same key on the same mailbox is one send, so a double click cannot mail
	 * a client twice. */
	idempotency_key: string;
}

/** A reply's mailbox, recipients and threading headers come from the request rather
 * than the composer: an answer with no recipients goes to whoever wrote the newest
 * letter, and an empty subject keeps the request's own. */
export interface ReplyMailInput {
	to?: string[];
	cc?: string[];
	subject?: string;
	text?: string;
	html?: string;
	idempotency_key: string;
}

export interface CreateThreadTaskInput {
	task_type_id?: string;
	status_id?: string;
	assignee_ids?: string[];
}

/** Mirrored from the domain so the dialog refuses an over-long value instead of
 * getting an error back for one. */
export const MAIL_SUBJECT_MAX = 1000;
export const MAIL_DISPLAY_NAME_MAX = 100;
export const MAIL_DEFAULT_BODY_WINDOW = 90;
export const MAIL_MAX_BODY_WINDOW = 3650;
/** An address, as the domain measures it — long enough for any real one. */
export const MAIL_ADDRESS_MAX = 254;
/** The queue's dedup label; the automation's default (`run:<run>:<node>`) always fits. */
export const MAIL_IDEMPOTENCY_KEY_MAX = 200;

/** The list's page size, sent explicitly: the API answers `next_offset` only for
 * a page it can measure against the limit it was given. */
export const MAIL_THREAD_PAGE_SIZE = 50;

/** How many new requests the sidebar counts before it stops counting. */
export const MAIL_UNTRIAGED_COUNT_LIMIT = 25;

export const MAIL_PROVIDERS: MailProvider[] = [
	"o365",
	"yandex360",
	"vk_workspace",
	"generic",
];

/** The providers that have a consent screen to register: a generic IMAP/SMTP
 * profile has no identity provider to send a browser to, so the administrator's
 * form never offers it. Kept as its own type so the administrator's screen can
 * only ever ask for a label that exists.
 */
export type MailOAuthProvider = Exclude<MailProvider, "generic">;

export const MAIL_OAUTH_PROVIDERS: MailOAuthProvider[] = [
	"o365",
	"yandex360",
	"vk_workspace",
];

export const MAIL_TRIAGE_STATUSES: MailTriageStatus[] = [
	"new",
	"in_progress",
	"resolved",
	"skipped",
];

/** The idempotency key one click of the composer gets: a retry of the same click
 * reuses it, and the API answers with the letter it already queued. */
export function newMailIdempotencyKey(): string {
	return globalThis.crypto?.randomUUID?.() ?? `mail-${Date.now()}`;
}

// ── Mailboxes ─────────────────────────────────────────────────────────────────

function mailboxesBase(projectId: string): string {
	return `/projects/${projectId}/mailboxes`;
}

export async function listMailboxes(projectId: string): Promise<Mailbox[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: Mailbox[] }>
	>(mailboxesBase(projectId));
	return data.data.items;
}

/** Keyed under the mail prefix, which is what the realtime mail rule clears (see
 * lib/project-event-rules.ts). */
export function mailboxesQueryOptions(projectId: string) {
	return queryOptions({
		queryKey: ["projects", projectId, "mail", "mailboxes"],
		queryFn: () => listMailboxes(projectId),
	});
}

export async function createMailbox(
	projectId: string,
	input: CreateMailboxInput,
): Promise<Mailbox> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<Mailbox>>(
		mailboxesBase(projectId),
		input,
	);
	return data.data;
}

export async function updateMailbox(
	projectId: string,
	mailboxId: string,
	patch: UpdateMailboxInput,
): Promise<Mailbox> {
	const { data } = await apiClient.instance.patch<SuccessEnvelope<Mailbox>>(
		`${mailboxesBase(projectId)}/${mailboxId}`,
		patch,
	);
	return data.data;
}

export async function deleteMailbox(
	projectId: string,
	mailboxId: string,
): Promise<void> {
	await apiClient.instance.delete(`${mailboxesBase(projectId)}/${mailboxId}`);
}

export async function setMailboxStatus(
	projectId: string,
	mailboxId: string,
	status: MailboxStatus,
): Promise<Mailbox> {
	const { data } = await apiClient.instance.put<SuccessEnvelope<Mailbox>>(
		`${mailboxesBase(projectId)}/${mailboxId}/status`,
		{ status },
	);
	return data.data;
}

/** Opens the provider and reports what the credential can do. A refusal answers
 * 200 with ok=false, so the block can show what the server said. */
export async function testMailbox(
	projectId: string,
	mailboxId: string,
): Promise<MailTestResult> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<MailTestResult>
	>(`${mailboxesBase(projectId)}/${mailboxId}/test`);
	return data.data;
}

/** One pass now, instead of on the worker's schedule. */
export async function syncMailbox(
	projectId: string,
	mailboxId: string,
): Promise<MailSyncResult> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<MailSyncResult>
	>(`${mailboxesBase(projectId)}/${mailboxId}/sync`);
	return data.data;
}

export async function listOutbox(
	projectId: string,
	mailboxId: string,
): Promise<MailOutboxEntry[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: MailOutboxEntry[] }>
	>(`${mailboxesBase(projectId)}/${mailboxId}/outbox`);
	return data.data.items;
}

export function mailOutboxQueryOptions(projectId: string, mailboxId: string) {
	return queryOptions({
		queryKey: ["projects", projectId, "mail", "outbox", mailboxId],
		queryFn: () => listOutbox(projectId, mailboxId),
	});
}

// ── The connect dialog's question ─────────────────────────────────────────────

/** Which providers can offer a consent flow on this installation. No client id
 * rides along: a member choosing a login mode has no use for the administrator's
 * registration. */
export async function getMailOAuthStatuses(
	projectId: string,
): Promise<Record<string, boolean>> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ providers: Record<string, boolean> }>
	>(`/projects/${projectId}/mail/oauth-statuses`);
	return data.data.providers;
}

export function mailOAuthStatusesQueryOptions(projectId: string) {
	return queryOptions({
		queryKey: ["projects", projectId, "mail", "oauth-statuses"],
		queryFn: () => getMailOAuthStatuses(projectId),
	});
}

// ── Requests ──────────────────────────────────────────────────────────────────

function threadsBase(projectId: string): string {
	return `/projects/${projectId}/mail/threads`;
}

function threadParams(filter: ListThreadsFilter): string {
	const query = new URLSearchParams();
	if (filter.status) query.set("status", filter.status);
	if (filter.mailbox) query.set("mailbox", filter.mailbox);
	if (filter.task) query.set("task", filter.task);
	if (filter.q) query.set("q", filter.q);
	query.set("limit", String(filter.limit ?? MAIL_THREAD_PAGE_SIZE));
	if (filter.offset) query.set("offset", String(filter.offset));
	return query.toString();
}

export async function listMailThreads(
	projectId: string,
	filter: ListThreadsFilter,
): Promise<MailThreadsPage> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<MailThreadsPage>
	>(`${threadsBase(projectId)}?${threadParams(filter)}`);
	return data.data;
}

export function mailThreadsQueryOptions(
	projectId: string,
	filter: ListThreadsFilter,
) {
	return queryOptions({
		queryKey: ["projects", projectId, "mail", "threads", filter],
		queryFn: () => listMailThreads(projectId, filter),
	});
}

/** The triage list, walked by offset. The filter is the key and the cursor rides in
 * the page param, so one cache entry holds the whole walk and the realtime rule's
 * "threads" prefix still clears it. */
export function mailThreadsInfiniteQueryOptions(
	projectId: string,
	filter: ListThreadsFilter,
) {
	// The filters a walk is made of, not the cursor or the page size: one entry per
	// search, whichever page of it is on screen.
	const key = {
		status: filter.status,
		mailbox: filter.mailbox,
		task: filter.task,
		q: filter.q,
	};
	return infiniteQueryOptions({
		queryKey: ["projects", projectId, "mail", "threads", "page", key],
		queryFn: ({ pageParam }) =>
			listMailThreads(projectId, {
				...filter,
				offset: pageParam,
			}),
		initialPageParam: 0,
		getNextPageParam: (last) => last.next_offset,
	});
}

/** The sidebar's counter: new requests, capped, so a mailbox with years of them
 * still costs one small page. Under the "threads" prefix the realtime rule clears. */
export function mailUntriagedCountQueryOptions(
	projectId: string,
	enabled: boolean,
) {
	return queryOptions({
		queryKey: [
			"projects",
			projectId,
			"mail",
			"threads",
			{
				status: "new",
				limit: MAIL_UNTRIAGED_COUNT_LIMIT,
				offset: 0,
			} satisfies ListThreadsFilter,
		],
		queryFn: () =>
			listMailThreads(projectId, {
				status: "new",
				limit: MAIL_UNTRIAGED_COUNT_LIMIT,
			}),
		enabled,
	});
}

/** Opens a request, which is what clears its unread badge server-side. */
export async function getMailThread(
	projectId: string,
	threadId: string,
): Promise<MailThreadDetail> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<MailThreadDetail>
	>(`${threadsBase(projectId)}/${threadId}`);
	return data.data;
}

export function mailThreadQueryOptions(projectId: string, threadId: string) {
	return queryOptions({
		queryKey: ["projects", projectId, "mail", "thread", threadId],
		queryFn: () => getMailThread(projectId, threadId),
	});
}

export async function updateMailThread(
	projectId: string,
	threadId: string,
	patch: {
		status?: MailTriageStatus;
		resolution_reason?: MailResolutionReason;
		assignee_id?: string;
		clear_assignee?: boolean;
	},
): Promise<MailThread> {
	const { data } = await apiClient.instance.patch<SuccessEnvelope<MailThread>>(
		`${threadsBase(projectId)}/${threadId}`,
		patch,
	);
	return data.data;
}

/** Clears the badge for a request the screen showed without opening. */
export async function markMailThreadSeen(
	projectId: string,
	threadId: string,
): Promise<void> {
	await apiClient.instance.post(
		`${threadsBase(projectId)}/${threadId}/seen`,
		{},
	);
}

export async function replyMailThread(
	projectId: string,
	threadId: string,
	input: ReplyMailInput,
): Promise<MailOutboxEntry> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<MailOutboxEntry>
	>(`${threadsBase(projectId)}/${threadId}/messages`, input);
	return data.data;
}

export async function sendMail(
	projectId: string,
	input: SendMailInput,
): Promise<MailOutboxEntry> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<MailOutboxEntry>
	>(`/projects/${projectId}/mail/send`, input);
	return data.data;
}

// ── Tasks ─────────────────────────────────────────────────────────────────────

/** Binds a request to a task that already exists. Re-linking is a correction. */
export async function linkMailThreadTask(
	projectId: string,
	threadId: string,
	taskId: string,
): Promise<MailThread> {
	const { data } = await apiClient.instance.put<SuccessEnvelope<MailThread>>(
		`${threadsBase(projectId)}/${threadId}/task`,
		{ task_id: taskId },
	);
	return data.data;
}

export async function unlinkMailThreadTask(
	projectId: string,
	threadId: string,
): Promise<MailThread> {
	const { data } = await apiClient.instance.delete<SuccessEnvelope<MailThread>>(
		`${threadsBase(projectId)}/${threadId}/task`,
	);
	return data.data;
}

/** Makes the task and links it in one call, so a person never holds a half-finished
 * action. A request that already has a task answers with that task. */
export async function createMailThreadTask(
	projectId: string,
	threadId: string,
	input: CreateThreadTaskInput,
): Promise<MailThreadTask> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<MailThreadTask>
	>(`${threadsBase(projectId)}/${threadId}/task`, input);
	return data.data;
}

/** The task card's "requests this task came from": the same list, filtered, so no
 * second route is needed and the project gate is the list's. */
export function taskMailThreadsQueryOptions(
	projectId: string,
	taskId: string,
	enabled: boolean,
) {
	return queryOptions({
		queryKey: [
			"projects",
			projectId,
			"mail",
			"threads",
			{
				task: taskId,
				limit: MAIL_THREAD_PAGE_SIZE,
			} satisfies ListThreadsFilter,
		],
		queryFn: () =>
			listMailThreads(projectId, {
				task: taskId,
				limit: MAIL_THREAD_PAGE_SIZE,
			}),
		enabled,
	});
}

// ── Letters ───────────────────────────────────────────────────────────────────

/** The body of a letter stored as headers only, fetched from the provider now. A
 * letter already stored answers the same way, which is what makes a retry safe. */
export async function fetchMailMessageBody(
	projectId: string,
	messageId: string,
): Promise<MailMessage> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<MailMessage>>(
		`/projects/${projectId}/mail/messages/${messageId}/body`,
		{},
	);
	return data.data;
}

export async function listMailMessageAttachments(
	projectId: string,
	messageId: string,
): Promise<MailAttachment[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: MailAttachment[] }>
	>(`/projects/${projectId}/mail/messages/${messageId}/attachments`);
	return data.data.items;
}

export function mailAttachmentsQueryOptions(
	projectId: string,
	messageId: string,
	enabled: boolean,
) {
	return queryOptions({
		queryKey: ["projects", projectId, "mail", "attachments", messageId],
		queryFn: () => listMailMessageAttachments(projectId, messageId),
		enabled,
	});
}

// ── Administrator: the OAuth applications ─────────────────────────────────────

const OAUTH_BASE = "/admin/settings/mail/oauth";

export async function listMailOAuthApplications(): Promise<
	MailOAuthApplication[]
> {
	const { data } =
		await apiClient.instance.get<
			SuccessEnvelope<{ items: MailOAuthApplication[] }>
		>(OAUTH_BASE);
	return data.data.items;
}

export function mailOAuthApplicationsQueryOptions(enabled: boolean) {
	return queryOptions({
		queryKey: ["settings", "mail", "oauth"],
		queryFn: listMailOAuthApplications,
		enabled,
	});
}

export interface PutMailOAuthApplicationInput {
	provider: MailProvider;
	client_id: string;
	/** null keeps the stored secret; an empty string erases it, which is how a
	 * tenant turns the consent flow off without losing the client id. */
	client_secret?: string | null;
	redirect_url?: string;
	authorize_url?: string;
	token_url?: string;
	scopes?: string[];
}

export async function putMailOAuthApplication(
	input: PutMailOAuthApplicationInput,
): Promise<MailOAuthApplication> {
	const { data } = await apiClient.instance.put<
		SuccessEnvelope<MailOAuthApplication>
	>(OAUTH_BASE, input);
	return data.data;
}

export async function deleteMailOAuthApplication(
	provider: MailProvider,
): Promise<void> {
	await apiClient.instance.delete(`${OAUTH_BASE}/${provider}`);
}
