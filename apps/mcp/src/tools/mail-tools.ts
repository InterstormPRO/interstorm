import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import type { InterstormAPIMailClient, ThreadRow } from "../api/index.js";
import { moreNotice, pagingFields, pagingProperties } from "../api/paginate.js";
import { formatList } from "../utils/index.js";

/** Every mail tool's name, so the dispatcher and the docs list them once. */
export const MAIL_TOOL_NAMES = [
	"mail_list_mailboxes",
	"mail_list_threads",
	"mail_get_thread",
	"mail_send_reply",
] as const;

/** Letters of one request in an answer. A long thread is cut here rather than
 *  sent whole: an agent reading a conversation needs its tail, not a token bill. */
const MAX_THREAD_MESSAGES = 30;

/** A body longer than this is shown as its beginning. Nothing in the product
 *  hides a letter from a caller who can read it — this only keeps one signature
 *  and a month of quoted history from pushing the rest of the thread out. */
const MAX_BODY_CHARS = 4000;

const ListMailboxesSchema = z.object({
	projectId: z.string().min(1),
});

const ListThreadsSchema = z.object({
	projectId: z.string().min(1),
	status: z.string().min(1).optional(),
	mailboxId: z.string().min(1).optional(),
	taskId: z.string().min(1).optional(),
	search: z.string().optional(),
	...pagingFields,
});

const GetThreadSchema = z.object({
	projectId: z.string().min(1),
	threadId: z.string().min(1),
});

const SendReplySchema = z.object({
	projectId: z.string().min(1),
	threadId: z.string().min(1),
	to: z.array(z.string().min(1)).optional(),
	cc: z.array(z.string().min(1)).optional(),
	subject: z.string().optional(),
	text: z.string().optional(),
	html: z.string().optional(),
	idempotencyKey: z.string().min(1),
});

function formatMailbox(box: {
	id: string;
	email: string;
	display_name: string;
	provider: string;
	status: string;
	allow_send: boolean;
	project_id: string | null;
	last_sync_at: string | null;
}): string {
	const lines = [
		`Mailbox: ${box.display_name || box.email}`,
		`- id: ${box.id}`,
		`- address: ${box.email}`,
		`- provider: ${box.provider}`,
		`- status: ${box.status}`,
		`- can send: ${box.allow_send ? "yes" : "no"}`,
		`- last sync: ${box.last_sync_at ?? "never"}`,
		`- project: ${box.project_id ?? "workspace-wide"}`,
	];
	return lines.join("\n");
}

function formatThread(thread: ThreadRow): string {
	return [
		`Request: ${thread.subject || "(no subject)"}`,
		`- id: ${thread.id}`,
		`- triage: ${thread.triage_status}`,
		`- letters: ${thread.message_count} (${thread.unread_count} unread)`,
		`- mailbox: ${thread.mailbox_id}`,
		`- task: ${thread.task_id ?? "none"}`,
		`- last letter: ${thread.last_message_at}`,
	].join("\n");
}

/** One letter of a thread, its body included only when the store has it. */
function formatMessage(message: {
	id: string;
	direction: string;
	from_addr: string;
	from_name: string;
	to_addrs: string[];
	subject: string;
	sent_at: string;
	body_state: string;
	body_text: string;
	is_auto_sender: boolean;
	has_attachments: boolean;
}): string {
	const head = [
		`[${message.direction}] ${message.from_name || message.from_addr} → ${message.to_addrs.join(", ") || "?"}`,
		`  at: ${message.sent_at}`,
		`  subject: ${message.subject}`,
	];
	if (message.is_auto_sender) {
		head.push(
			"  note: an automatic reply (out of office, bounce, list notice)",
		);
	}
	if (message.has_attachments) {
		head.push("  attachments: yes");
	}
	// "headers_only" is the store saying it kept the envelope and not the text,
	// which is a different fact from "the letter was empty". Only "full" carries a
	// body (see maildom.BodyState).
	if (message.body_state !== "full") {
		head.push(`  body: not stored (state: ${message.body_state})`);
		return head.join("\n");
	}
	const body =
		message.body_text.length > MAX_BODY_CHARS
			? `${message.body_text.slice(0, MAX_BODY_CHARS)}\n  … truncated`
			: message.body_text;
	head.push(`  body:\n${body}`);
	return head.join("\n");
}

/**
 * Returns the mail service desk's MCP tools.
 */
export function getMailTools(): Tool[] {
	return [
		{
			name: "mail_list_mailboxes",
			description:
				"List the team mailboxes connected to a project — the addresses requests arrive at and answers leave from. " +
				"Read this before answering anyone: a mailbox that cannot send rules out replying at all. " +
				"The addresses here belong to the team, never to a customer.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_projects to get the project ID. Do NOT use the project name.",
					},
				},
				required: ["projectId"],
			},
		},
		{
			name: "mail_list_threads",
			description:
				"List a project's incoming requests (one thread per subject), one page at a time. " +
				"Filter with status='new' for the queue nobody has touched; the other values are 'in_progress', 'resolved', 'skipped'. " +
				"A request is a customer's letter, not a task: task_id tells you whether one was made from it. " +
				"When more remain, the reply says so and gives a cursor to pass to the next call.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_projects to get the project ID. Do NOT use the project name.",
					},
					status: {
						type: "string",
						description:
							"Triage column to read: 'new', 'in_progress', 'resolved' or 'skipped'. Omit for every request, newest activity first.",
					},
					mailboxId: {
						type: "string",
						description:
							"Limit to requests that arrived at one mailbox (its id from mail_list_mailboxes).",
					},
					taskId: {
						type: "string",
						description:
							"Limit to requests bound to one task, to see what a task is being asked about.",
					},
					search: {
						type: "string",
						description:
							"Substring matched against the subject and the requesters. Use it for a named customer rather than paging the whole queue.",
					},
					...pagingProperties,
				},
				required: ["projectId"],
			},
		},
		{
			name: "mail_get_thread",
			description:
				"Read one request: its letters oldest first, with their bodies where the store keeps them. " +
				"Opening it marks the request seen, which is what clears the unread count for the team. " +
				"A letter marked 'not stored' was kept as headers only — say so instead of reporting an empty message, and do not guess its contents. " +
				"Automatic replies (out of office, bounces) are labelled and are not a customer answering.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_projects to get the project ID. Do NOT use the project name.",
					},
					threadId: {
						type: "string",
						description:
							"The technical UUID of the request (from mail_list_threads). Do NOT use the subject.",
					},
				},
				required: ["projectId", "threadId"],
			},
		},
		{
			name: "mail_send_reply",
			description:
				"Answer a request from the mailbox it arrived at. The letter is queued in the send ledger and delivered " +
				"asynchronously, so a successful call means 'accepted', not 'the customer received it'. " +
				"Leave `to` empty to answer whoever wrote the newest letter — that is a reply. " +
				"idempotencyKey is required and must be stable across a retry of this same answer: sending it again with the " +
				"same key returns the queued letter instead of mailing the customer twice. " +
				"Never write to a customer on a request they did not open, and never promise a date the team has not agreed.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_projects to get the project ID. Do NOT use the project name.",
					},
					threadId: {
						type: "string",
						description:
							"The technical UUID of the request being answered (from mail_list_threads).",
					},
					to: {
						type: "array",
						items: { type: "string" },
						description:
							"Explicit recipients. Omit to answer the requester, which is what a reply means.",
					},
					cc: {
						type: "array",
						items: { type: "string" },
						description: "Copied recipients.",
					},
					subject: {
						type: "string",
						description:
							"Subject line. Omit to reuse the request's subject with 'Re: ' in front.",
					},
					text: {
						type: "string",
						description:
							"Plain-text body. At least one of text and html is required.",
					},
					html: {
						type: "string",
						description: "HTML body, sent alongside text when both are given.",
					},
					idempotencyKey: {
						type: "string",
						description:
							"A key unique to this answer (for example a UUID, or '<task id>:reply-1'). Reuse it on a retry; change it to send a different letter.",
					},
				},
				required: ["projectId", "threadId", "idempotencyKey"],
			},
		},
	];
}

/**
 * Handles mail-related tool calls.
 */
export async function handleMailTool(
	toolName: string,
	args: any,
	client: InterstormAPIMailClient,
): Promise<any> {
	switch (toolName) {
		case "mail_list_mailboxes": {
			const { projectId } = ListMailboxesSchema.parse(args);
			const page = await client.listMailboxes(projectId);
			const formatted = formatList(page.items, formatMailbox);
			return {
				content: [
					{
						type: "text",
						text:
							page.items.length === 0
								? "This project has no mailbox connected, so nothing can be read from or sent to a customer through it."
								: `Mailboxes:\n\n${formatted}`,
					},
				],
			};
		}

		case "mail_list_threads": {
			const { projectId, status, mailboxId, taskId, search, cursor, pageSize } =
				ListThreadsSchema.parse(args);
			// The list pages by offset — see InterstormAPIMailClient.listThreads for why —
			// so the cursor an agent passes back is the offset itself.
			const offset = cursor ? Number(cursor) : 0;
			const page = await client.listThreads(projectId, {
				status,
				mailboxId,
				taskId,
				search,
				limit: pageSize,
				offset: Number.isFinite(offset) && offset > 0 ? offset : undefined,
			});
			const formatted = formatList(page.items, formatThread);
			return {
				content: [
					{
						type: "text",
						text: `Requests:\n\n${formatted}${moreNotice(page, "mail_list_threads")}`,
					},
				],
			};
		}

		case "mail_get_thread": {
			const { projectId, threadId } = GetThreadSchema.parse(args);
			const detail = await client.getThread(projectId, threadId);
			const letters = detail.messages ?? [];
			const shown = letters.slice(-MAX_THREAD_MESSAGES);
			const skipped = letters.length - shown.length;
			const header = formatThread(detail.thread);
			const note = detail.body_pending
				? `\n\n_${detail.body_pending} of these letters are stored as headers only; their body is not in the store and must not be guessed._`
				: "";
			return {
				content: [
					{
						type: "text",
						text: `${header}\n\nLetters${skipped > 0 ? ` (newest ${shown.length} of ${letters.length})` : ""}:\n\n${formatList(shown, formatMessage)}${note}`,
					},
				],
			};
		}

		case "mail_send_reply": {
			const {
				projectId,
				threadId,
				to,
				cc,
				subject,
				text,
				html,
				idempotencyKey,
			} = SendReplySchema.parse(args);
			if (!text?.trim() && !html?.trim()) {
				throw new Error(
					"A letter needs a body: pass text, html, or both. Nothing was queued.",
				);
			}
			const entry = await client.sendReply(projectId, threadId, {
				to,
				cc,
				subject,
				text,
				html,
				idempotencyKey,
			});
			return {
				content: [
					{
						type: "text",
						text:
							`Reply queued (ledger id ${entry.id}, status ${entry.status}).\n` +
							`- key: ${entry.idempotency_key}\n` +
							`- to: ${entry.to_addrs.join(", ")}\n` +
							`- subject: ${entry.subject}\n` +
							"_Delivery happens in the background: this says the letter was accepted, not that it arrived._",
					},
				],
			};
		}

		default:
			throw new Error(`Unknown mail tool: ${toolName}`);
	}
}
