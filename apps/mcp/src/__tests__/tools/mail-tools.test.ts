import { describe, expect, it, vi } from "vitest";

import {
	getMailTools,
	handleMailTool,
	MAIL_TOOL_NAMES,
} from "../../tools/mail-tools.js";

const thread = {
	id: "t1",
	mailbox_id: "m1",
	project_id: "p1",
	subject: "Invoice does not open",
	task_id: null,
	triage_status: "new",
	resolution_reason: "",
	assignee_id: null,
	first_message_at: "2026-12-01T09:00:00Z",
	last_message_at: "2026-12-02T10:00:00Z",
	unread_count: 2,
	message_count: 3,
};

const mailbox = {
	id: "m1",
	project_id: "p1",
	provider: "m365",
	email: "help@acme.test",
	display_name: "Helpdesk",
	auth_kind: "oauth",
	status: "active",
	allow_send: true,
	last_sync_at: null,
};

function letter(over: Record<string, unknown> = {}) {
	return {
		id: "msg1",
		thread_id: "t1",
		mailbox_id: "m1",
		message_id: "<a@x>",
		direction: "in",
		from_addr: "customer@acme.test",
		from_name: "Customer",
		to_addrs: ["help@acme.test"],
		cc_addrs: [],
		subject: "Invoice does not open",
		sent_at: "2026-12-01T09:00:00Z",
		has_attachments: false,
		is_auto_sender: false,
		body_state: "full",
		body_text: "The link 404s.",
		body_html: "",
		...over,
	};
}

function makeClient(overrides: Record<string, unknown> = {}) {
	return {
		listMailboxes: vi.fn().mockResolvedValue({ items: [mailbox] }),
		listThreads: vi
			.fn()
			.mockResolvedValue({ items: [thread], nextCursor: null }),
		getThread: vi
			.fn()
			.mockResolvedValue({ thread, messages: [letter()], body_pending: 0 }),
		sendReply: vi.fn().mockResolvedValue({
			id: "o1",
			mailbox_id: "m1",
			thread_id: "t1",
			idempotency_key: "k1",
			to_addrs: ["customer@acme.test"],
			subject: "Re: Invoice does not open",
			status: "queued",
			last_error: "",
			created_at: "2026-12-03T10:00:00Z",
		}),
		...overrides,
	} as any;
}

describe("getMailTools", () => {
	it("offers exactly the four documented tools, in order", () => {
		expect(getMailTools().map((t) => t.name)).toEqual([...MAIL_TOOL_NAMES]);
	});

	it("requires a project id on every one of them", () => {
		for (const tool of getMailTools()) {
			expect(tool.inputSchema).toMatchObject({
				type: "object",
				required: expect.arrayContaining(["projectId"]),
			});
		}
	});
});

describe("handleMailTool – mail_list_mailboxes", () => {
	it("names the addresses and whether each may send", async () => {
		const client = makeClient();
		const result = await handleMailTool(
			"mail_list_mailboxes",
			{ projectId: "p1" },
			client,
		);
		expect(client.listMailboxes).toHaveBeenCalledWith("p1");
		expect(result.content[0].text).toContain("help@acme.test");
		expect(result.content[0].text).toContain("can send: yes");
	});

	it("says there is nothing to answer through, rather than an empty list", async () => {
		const client = makeClient({
			listMailboxes: vi.fn().mockResolvedValue({ items: [] }),
		});
		const result = await handleMailTool(
			"mail_list_mailboxes",
			{ projectId: "p1" },
			client,
		);
		expect(result.content[0].text).toContain("no mailbox connected");
	});
});

describe("handleMailTool – mail_list_threads", () => {
	it("passes the filters and the page through", async () => {
		const client = makeClient();
		await handleMailTool(
			"mail_list_threads",
			{ projectId: "p1", status: "new", search: "invoice", pageSize: 5 },
			client,
		);
		expect(client.listThreads).toHaveBeenCalledWith("p1", {
			status: "new",
			mailboxId: undefined,
			taskId: undefined,
			search: "invoice",
			limit: 5,
			offset: undefined,
		});
	});

	it("reads the cursor back as an offset and offers the next one", async () => {
		const client = makeClient({
			listThreads: vi.fn().mockResolvedValue({
				items: [{ ...thread, subject: "Second" }],
				nextCursor: "50",
			}),
		});
		const result = await handleMailTool(
			"mail_list_threads",
			{ projectId: "p1", cursor: "40" },
			client,
		);
		expect(client.listThreads).toHaveBeenCalledWith(
			"p1",
			expect.objectContaining({ offset: 40 }),
		);
		expect(result.content[0].text).toContain(
			'call mail_list_threads again with cursor="50"',
		);
	});

	it("carries a permission failure out as the API said it", async () => {
		const client = makeClient({
			listThreads: vi
				.fn()
				.mockRejectedValue(
					new Error("HTTP 403 forbidden: mail:read is required"),
				),
		});
		await expect(
			handleMailTool("mail_list_threads", { projectId: "p1" }, client),
		).rejects.toThrow(/403/);
	});

	it("throws without a projectId", async () => {
		await expect(
			handleMailTool("mail_list_threads", {}, makeClient()),
		).rejects.toThrow();
	});
});

describe("handleMailTool – mail_get_thread", () => {
	it("shows a stored body and marks the request's state", async () => {
		const result = await handleMailTool(
			"mail_get_thread",
			{ projectId: "p1", threadId: "t1" },
			makeClient(),
		);
		expect(result.content[0].text).toContain("Request: Invoice does not open");
		expect(result.content[0].text).toContain("triage: new");
		expect(result.content[0].text).toContain("The link 404s.");
	});

	it("reports a headers-only letter as not stored instead of an empty one", async () => {
		const client = makeClient({
			getThread: vi.fn().mockResolvedValue({
				thread,
				messages: [
					letter({ body_state: "headers_only", body_text: "", id: "msg2" }),
				],
				body_pending: 1,
			}),
		});
		const result = await handleMailTool(
			"mail_get_thread",
			{ projectId: "p1", threadId: "t1" },
			client,
		);
		expect(result.content[0].text).toContain("body: not stored");
		expect(result.content[0].text).toContain("stored as headers only");
	});

	it("labels an automatic reply so it is not read as the customer answering", async () => {
		const client = makeClient({
			getThread: vi.fn().mockResolvedValue({
				thread,
				messages: [letter({ is_auto_sender: true })],
				body_pending: 0,
			}),
		});
		const result = await handleMailTool(
			"mail_get_thread",
			{ projectId: "p1", threadId: "t1" },
			client,
		);
		expect(result.content[0].text).toContain("automatic reply");
	});

	it("keeps the newest letters of a long thread and says how many it left out", async () => {
		const letters = Array.from({ length: 40 }, (_, i) =>
			letter({
				id: `m${i}`,
				sent_at: `2026-12-01T00:00:${String(i).padStart(2, "0")}Z`,
			}),
		);
		const client = makeClient({
			getThread: vi
				.fn()
				.mockResolvedValue({ thread, messages: letters, body_pending: 0 }),
		});
		const result = await handleMailTool(
			"mail_get_thread",
			{ projectId: "p1", threadId: "t1" },
			client,
		);
		expect(result.content[0].text).toContain("newest 30 of 40");
		// The tail survives: index 39 is kept, index 9 is the oldest one dropped.
		expect(result.content[0].text).toContain("at: 2026-12-01T00:00:39Z");
		expect(result.content[0].text).not.toContain("at: 2026-12-01T00:00:09Z");
		expect(result.content[0].text).not.toContain("at: 2026-12-01T00:00:00Z");
	});
});

describe("handleMailTool – mail_send_reply", () => {
	it("sends the key it was given and reports the ledger row", async () => {
		const client = makeClient();
		const result = await handleMailTool(
			"mail_send_reply",
			{
				projectId: "p1",
				threadId: "t1",
				text: "Looking into it.",
				idempotencyKey: "k1",
			},
			client,
		);
		expect(client.sendReply).toHaveBeenCalledWith("p1", "t1", {
			to: undefined,
			cc: undefined,
			subject: undefined,
			text: "Looking into it.",
			html: undefined,
			idempotencyKey: "k1",
		});
		expect(result.content[0].text).toContain("queued");
		expect(result.content[0].text).toContain("not that it arrived");
	});

	it("refuses an empty letter before asking the server", async () => {
		const client = makeClient();
		await expect(
			handleMailTool(
				"mail_send_reply",
				{ projectId: "p1", threadId: "t1", text: "   ", idempotencyKey: "k1" },
				client,
			),
		).rejects.toThrow(/needs a body/);
		expect(client.sendReply).not.toHaveBeenCalled();
	});

	it("requires an idempotency key, because a retry must not mail twice", async () => {
		await expect(
			handleMailTool(
				"mail_send_reply",
				{ projectId: "p1", threadId: "t1", text: "Done." },
				makeClient(),
			),
		).rejects.toThrow();
	});
});

describe("handleMailTool – unknown tool", () => {
	it("throws for a name outside the mail family", async () => {
		await expect(
			handleMailTool("nonexistent", {}, makeClient()),
		).rejects.toThrow("Unknown mail tool");
	});
});
