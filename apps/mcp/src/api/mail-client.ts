import type { InterstormConfig, SuccessEnvelope } from "../types/index.js";
import { formatApiRequestError } from "../utils/index.js";
import type { Page } from "./paginate.js";

/**
 * API client for the mail service desk: a project's team mailboxes, the requests
 * their letters form, and the answer to one of those requests.
 *
 * Nothing here connects to a provider. The server owns the IMAP/SMTP round trips;
 * a read returns what the store holds, and a send is queued in the ledger and
 * delivered later. That is why `sendReply` answers with an outbox row rather than
 * with a delivered letter.
 */

/** One connected team mailbox. Only the fields a triage agent decides with. */
export interface MailboxRow {
	id: string;
	/** Null on a workspace-wide mailbox; the server still refuses to send through
	 *  one from a project that does not own it. */
	project_id: string | null;
	provider: string;
	email: string;
	display_name: string;
	auth_kind: string;
	status: string;
	allow_send: boolean;
	last_sync_at: string | null;
}

/** One request: the letters about a subject, where triage stands, the task it made. */
export interface ThreadRow {
	id: string;
	mailbox_id: string;
	project_id: string | null;
	subject: string;
	task_id: string | null;
	triage_status: string;
	resolution_reason: string;
	assignee_id: string | null;
	first_message_at: string;
	last_message_at: string;
	unread_count: number;
	message_count: number;
}

/** One letter. `body_state` is "full" when the text is in the store and
 *  "headers_only" when the letter fell outside the mailbox's activity window. */
export interface MessageRow {
	id: string;
	thread_id: string;
	mailbox_id: string;
	message_id: string;
	direction: string;
	from_addr: string;
	from_name: string;
	to_addrs: string[];
	cc_addrs: string[];
	subject: string;
	sent_at: string;
	has_attachments: boolean;
	/** An out-of-office reply or an NDN: a letter that never reopened the request. */
	is_auto_sender: boolean;
	body_state: string;
	body_text: string;
	body_html: string;
}

/** A request with its letters, oldest first. */
export interface ThreadDetail {
	thread: ThreadRow;
	mailbox?: MailboxRow;
	messages: MessageRow[];
	/** Letters whose body the store does not have yet. */
	body_pending: number;
}

/** The send ledger's row a reply comes back as. */
export interface OutboxRow {
	id: string;
	mailbox_id: string;
	thread_id: string | null;
	idempotency_key: string;
	to_addrs: string[];
	subject: string;
	status: string;
	last_error: string;
	created_at: string;
}

export interface ThreadQuery {
	/** "new", "pending", "resolved", "escalated" — as the board names them. */
	status?: string;
	mailboxId?: string;
	taskId?: string;
	search?: string;
	limit?: number;
	offset?: number;
}

export interface ReplyInput {
	to?: string[];
	cc?: string[];
	subject?: string;
	text?: string;
	html?: string;
	/** Carried both as the body field and as the Idempotency-Key header, because
	 *  the header overrides the body server-side and an agent retried by its
	 *  transport gets the header for free. */
	idempotencyKey: string;
}

export class InterstormAPIMailClient {
	private config: InterstormConfig;

	constructor(config: InterstormConfig) {
		this.config = config;
	}

	/**
	 * Makes an HTTP request to the Interstorm PRO API, unwrapping the SuccessEnvelope.
	 * `headers` carries the Idempotency-Key a send needs.
	 */
	private async request(
		method: string,
		path: string,
		body?: unknown,
		headers?: Record<string, string>,
	): Promise<any> {
		const url = `${this.config.baseURL}${path}`;
		const options: RequestInit = {
			method,
			headers: {
				"Content-Type": "application/json",
				"X-API-Key": this.config.apiKey,
				...headers,
			},
		};
		if (body !== undefined) {
			options.body = JSON.stringify(body);
		}

		const response = await fetch(url, options);
		if (!response.ok) {
			const errorText = await response.text();
			throw new Error(
				formatApiRequestError(response.status, response.statusText, errorText),
			);
		}
		if (response.status === 204) {
			return undefined;
		}

		const jsonResponse = await response.json();

		// Handle SuccessEnvelope wrapper. A failure envelope arrives with a
		// non-2xx status, which the branch above already turned into an error, so
		// only the success case is unwrapped here — same as every other client.
		if (
			jsonResponse &&
			typeof jsonResponse === "object" &&
			"success" in jsonResponse
		) {
			const envelope = jsonResponse as SuccessEnvelope<any>;
			if (envelope.success) {
				return envelope.data;
			}
		}

		return jsonResponse;
	}

	/**
	 * GET /projects/{id}/mailboxes — the project's connected team mailboxes. The
	 * list is not paged by the server, so the page shape here is a formality.
	 */
	async listMailboxes(projectId: string): Promise<Page<MailboxRow>> {
		const response = await this.request(
			"GET",
			`/api/v1/projects/${projectId}/mailboxes`,
		);
		const items = (response?.items ?? []) as MailboxRow[];
		return { items: Array.isArray(items) ? items : [], nextCursor: null };
	}

	/**
	 * GET /projects/{id}/mail/threads — one page of the triage list.
	 *
	 * Paging here is by offset, not a cursor: the list is filtered by a status the
	 * reader itself changes, so the server hands back the next offset and this
	 * client passes it on as the page's cursor. The agent sees one paging shape.
	 */
	async listThreads(
		projectId: string,
		query: ThreadQuery = {},
	): Promise<Page<ThreadRow>> {
		const params = new URLSearchParams();
		if (query.status) params.set("status", query.status);
		if (query.mailboxId) params.set("mailbox", query.mailboxId);
		if (query.taskId) params.set("task", query.taskId);
		if (query.search) params.set("q", query.search);
		if (query.limit) params.set("limit", String(query.limit));
		if (query.offset) params.set("offset", String(query.offset));
		const qs = params.toString();
		const response = await this.request(
			"GET",
			`/api/v1/projects/${projectId}/mail/threads${qs ? `?${qs}` : ""}`,
		);
		const items = (response?.items ?? []) as ThreadRow[];
		const next = response?.next_offset;
		return {
			items: Array.isArray(items) ? items : [],
			nextCursor: typeof next === "number" ? String(next) : null,
		};
	}

	/**
	 * GET /projects/{id}/mail/threads/{threadId} — the request and its letters,
	 * oldest first. Opening one clears its unread badge server-side.
	 */
	async getThread(projectId: string, threadId: string): Promise<ThreadDetail> {
		return await this.request(
			"GET",
			`/api/v1/projects/${projectId}/mail/threads/${threadId}`,
		);
	}

	/**
	 * POST /projects/{id}/mail/threads/{threadId}/messages — an answer to a
	 * request. An empty `to` answers whoever wrote the newest letter, which is
	 * what a reply means. The row comes back from the send ledger: the letter is
	 * queued, and a second call with the same key reuses that row instead of
	 * mailing twice.
	 */
	async sendReply(
		projectId: string,
		threadId: string,
		input: ReplyInput,
	): Promise<OutboxRow> {
		const key = input.idempotencyKey;
		return await this.request(
			"POST",
			`/api/v1/projects/${projectId}/mail/threads/${threadId}/messages`,
			{
				to: input.to ?? [],
				cc: input.cc ?? [],
				subject: input.subject ?? "",
				text: input.text ?? "",
				html: input.html ?? "",
				idempotency_key: key,
			},
			{ "Idempotency-Key": key },
		);
	}
}
