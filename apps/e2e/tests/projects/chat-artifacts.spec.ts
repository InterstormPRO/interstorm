// spec: features/projects/chat-artifacts.feature
// seed: tests/seed.spec.ts
//
// Phase 4.8. The e2e stack has neither an LLM nor a sandbox, so the reply side
// of both modes is played by the fake ACP bridge (as acp-agent-conversations
// does): a plain WebSocket client streams the same event vocabulary the real
// agent-runner persists - agent_message_chunk, tool_call/tool_call_update and
// attachment. The attachment itself is real: uploaded through the agent API
// (POST /agents/me/conversations/:id/attachments) and served by the API's own
// content endpoint, which is what the card's preview and download buttons hit.
//
// The thread is reached by its own URL, so these scenarios run on the desktop
// and mobile projects alike: the Conversations layout is a master/detail split
// only when it has to choose between list and detail, and a detail URL is
// always the detail.

import { Buffer } from "node:buffer";
import {
	type APIRequest,
	type APIRequestContext,
	expect,
	type Page,
	test,
} from "@playwright/test";
import {
	API_URL,
	authRequest,
	BASE_URL,
	cleanupProjectsByPrefix,
	createProject,
	createProjectAgent,
	listConversationEvents,
	newRunId,
	signIn,
	startProjectChat,
	waitForConversationTerminal,
} from "../helpers/e2e-api";
import { FakeBridge } from "../helpers/fake-bridge";
import { asAgent, createAgentKey } from "../helpers/iam";

const PROJECT_PREFIX = "E2E_ART_";
const RUN_ID = newRunId();

const DOCX_MIME =
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document";

// A 1x1 PNG is enough for the card, the preview <img> and a real download.
const PNG = Buffer.from(
	"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==",
	"base64",
);
// The bytes of a .docx are never parsed by the browser here: the card is
// download-only, and the download is whatever the content endpoint serves.
const DOCX = Buffer.from("PK\u0003\u0004 E2E sales report", "utf8");

const MERMAID_REPLY = `Here is the approval flow:

\`\`\`mermaid
flowchart TD
  Request[Request] --> Review[Review]
  Review --> Approve[Approve]
\`\`\`
`;

const HTML_REPLY = `Here is the card:

\`\`\`html
<!doctype html>
<html>
  <body><h1>Interstorm PRO business card</h1></body>
</html>
\`\`\`
`;

const PLAN_REPLY = `Here is the plan for the report:

1. Read the sales rows from the database
2. Plot monthly sales as a PNG diagram
3. Put the diagram into a .docx report and save the files
`;

interface UploadedAttachment {
	id: string;
	file_id: string;
	created_at: string;
	file: { file_name: string; content_type: string; file_size: number };
}

/** The slice of Playwright that asAgent/keyContext need (see helpers/iam). */
type Playwright = { request: Pick<APIRequest, "newContext"> };

test.describe("Artifacts in a chat reply", () => {
	let projectId: string;
	let agentId: string;
	let bridge: FakeBridge;

	test.beforeEach(async ({ request, page }) => {
		await authRequest(request);
		await cleanupProjectsByPrefix(request, PROJECT_PREFIX);
		projectId = await createProject(request, `${PROJECT_PREFIX}${RUN_ID}`);
		const agent = await createProjectAgent(
			request,
			projectId,
			`${PROJECT_PREFIX}BOT_${RUN_ID}`,
			"acp",
		);
		agentId = agent.id;

		const tokenResponse = await request.post(
			`${API_URL}/projects/${projectId}/agents/${agentId}/acp-bridge-token`,
		);
		expect(tokenResponse.ok()).toBeTruthy();
		const { token } = (await tokenResponse.json()).data;
		bridge = await FakeBridge.connect(agentId, token);

		await signIn(page);
	});

	test.afterEach(async ({ request }) => {
		bridge?.close();
		await cleanupProjectsByPrefix(request, PROJECT_PREFIX);
	});

	/** Starts a chat turn and waits until the bridge is asked to run it. */
	async function startTurn(
		request: APIRequestContext,
		message: string,
	): Promise<string> {
		const { id } = await startProjectChat(request, projectId, agentId, message);
		const dispatched = await bridge.next("start_turn", id);
		// Record the question the way the real daemon does (apps/acp-bridge), so
		// a later replay has an original to keep rather than a transcript with no
		// user_message at all.
		emitUserMessage(id, dispatched);
		return id;
	}

	/** Writes the turn's user_message, unless the dispatch marks a replay -
	 *  regenerate's contract: the question is reused, never duplicated. */
	function emitUserMessage(
		conversationId: string,
		dispatched: Record<string, unknown>,
	): void {
		if (dispatched.regenerate === true) return;
		bridge.sendEvent(
			conversationId,
			projectId,
			"user_message",
			"user",
			String(dispatched.display_message ?? ""),
		);
	}

	async function openConversation(
		page: Page,
		conversationId: string,
	): Promise<void> {
		await page.goto(
			`${BASE_URL}/projects/${projectId}/conversations/${conversationId}`,
		);
	}

	/** Uploads a file as the agent - the same route the runner and MCP use. */
	async function upload(
		playwright: Playwright,
		apiKey: string,
		conversationId: string,
		name: string,
		mimeType: string,
		buffer: Buffer,
	): Promise<UploadedAttachment> {
		return asAgent(playwright, apiKey, async (api) => {
			const response = await api.post(
				`${API_URL}/agents/me/conversations/${conversationId}/attachments`,
				{ multipart: { file: { name, mimeType, buffer } } },
			);
			expect(response.ok(), await response.text()).toBeTruthy();
			return (await response.json()).data as UploadedAttachment;
		});
	}

	/**
	 * Emits the "attachment" event the runner publishes after the turn, with
	 * the payload shape of internal/handler/artifacts.go's artifactEventPayload.
	 */
	function emitAttachment(
		conversationId: string,
		attachment: UploadedAttachment,
	): void {
		bridge.sendRawEvent(conversationId, projectId, "attachment", "agent", {
			attachment_id: attachment.id,
			file_id: attachment.file_id,
			file_name: attachment.file.file_name,
			content_type: attachment.file.content_type,
			file_size: attachment.file.file_size,
			created_at: attachment.created_at,
			url: `/api/v1/projects/${projectId}/conversations/${conversationId}/attachments/${attachment.id}/content`,
		});
	}

	test("A mermaid fence in the reply is drawn as a diagram", async ({
		page,
		request,
	}) => {
		const conversationId = await startTurn(request, "Draw the approval flow");
		bridge.sendEvent(
			conversationId,
			projectId,
			"agent_message_chunk",
			"agent",
			MERMAID_REPLY,
		);
		bridge.reportTurnStatus(conversationId, "finished");

		await openConversation(page, conversationId);

		// The fence is drawn by the same mermaid build the docs block uses -
		// mermaid.render() puts the (sanitized) id on the <svg> root.
		await expect(
			page.locator('svg[id^="chat-mermaid"]'),
			"the mermaid fence should be drawn",
		).toBeVisible({ timeout: 45_000 });
		await expect(page.getByText("Diagram", { exact: true })).toBeVisible();
		// Rendered, not shown as source: the fence's own text is gone.
		await expect(page.getByText("flowchart TD")).toHaveCount(0);
	});

	test("An HTML fence in the reply is previewed in a sandboxed iframe", async ({
		page,
		request,
	}) => {
		const conversationId = await startTurn(request, "Make a business card");
		bridge.sendEvent(
			conversationId,
			projectId,
			"agent_message_chunk",
			"agent",
			HTML_REPLY,
		);
		bridge.reportTurnStatus(conversationId, "finished");

		await openConversation(page, conversationId);

		const inline = page.locator("iframe[srcdoc]");
		await expect(inline).toHaveCount(1);
		// The security boundary - see apps/web/src/components/chat/artifacts.tsx.
		await expect(inline).toHaveAttribute("sandbox", "allow-scripts");
		await expect(inline).toHaveAttribute(
			"srcdoc",
			/Interstorm PRO business card/,
		);

		await page.getByRole("button", { name: "Preview" }).click();
		const dialog = page.getByRole("dialog");
		await expect(dialog).toBeVisible();
		// The enlarged preview keeps the same sandbox, not a looser one.
		await expect(dialog.locator("iframe[srcdoc]")).toHaveAttribute(
			"sandbox",
			"allow-scripts",
		);
	});

	test('The composer offers "Request a plan"', async ({ page, request }) => {
		const conversationId = await startTurn(request, "Hello");
		bridge.reportTurnStatus(conversationId, "finished");
		await openConversation(page, conversationId);

		await page.getByRole("button", { name: "Request a plan" }).click();

		// A prompt directive typed into the composer, not a separate API call.
		await expect(
			page.getByRole("textbox", { name: "Message input" }),
		).toHaveValue(/Work in plan mode: first give me a numbered plan/);
	});

	test("A planned turn leaves its files as attachments", async ({
		page,
		request,
		playwright,
	}) => {
		const conversationId = await startTurn(
			request,
			"Make a .docx sales report with a diagram",
		);

		// The reply: a numbered plan, the tool calls that carried it out...
		bridge.sendEvent(
			conversationId,
			projectId,
			"agent_message_chunk",
			"agent",
			PLAN_REPLY,
		);
		bridge.sendRawEvent(conversationId, projectId, "tool_call", "agent", {
			toolCallId: "call-1",
			title: "python",
			rawInput: { script: "import matplotlib.pyplot as plt" },
		});
		bridge.sendRawEvent(
			conversationId,
			projectId,
			"tool_call_update",
			"agent",
			{
				toolCallId: "call-1",
				status: "completed",
				content: [
					{
						type: "content",
						content: { type: "text", text: "saved chart.png" },
					},
				],
			},
		);

		// ...and the files themselves, uploaded as the agent and announced the
		// way the runner announces them.
		const apiKey = await createAgentKey(request, agentId, projectId);
		const chart = await upload(
			playwright,
			apiKey,
			conversationId,
			"chart.png",
			"image/png",
			PNG,
		);
		const report = await upload(
			playwright,
			apiKey,
			conversationId,
			"sales-report.docx",
			DOCX_MIME,
			DOCX,
		);
		emitAttachment(conversationId, chart);
		emitAttachment(conversationId, report);
		bridge.reportTurnStatus(conversationId, "finished");

		await openConversation(page, conversationId);

		await expect(
			page.getByText("Read the sales rows from the database"),
		).toBeVisible();
		await expect(page.getByText("Attached files")).toBeVisible();
		await expect(page.getByText("chart.png")).toBeVisible();
		await expect(page.getByText("sales-report.docx")).toBeVisible();
		// The card names the file's kind next to its size.
		await expect(page.getByText(/Office document/)).toBeVisible();

		// Every file has its own direct download link (the one on the card).
		const downloads = page.getByRole("link", { name: "Download" });
		await expect(downloads).toHaveCount(2);
		await expect(
			page.locator(`a[download][href*="${report.id}"]`),
		).toHaveAttribute("href", /\?download=1$/);

		// The image opens in the preview surface - a dialog on desktop, the
		// swipe-dismissable sheet on a phone. Both show the same body.
		await page.getByRole("button", { name: "Preview" }).click();
		const surface = page
			.getByRole("dialog")
			.or(page.locator('[data-slot="drawer-popup"]'));
		await expect(surface).toBeVisible();
		await expect(surface.getByRole("img", { name: "chart.png" })).toBeVisible();

		// And the bytes are really served, as a download (docx is not inline).
		const downloadResponse = await request.get(
			`${BASE_URL}/api/v1/projects/${projectId}/conversations/${conversationId}/attachments/${report.id}/content?download=1`,
		);
		expect(downloadResponse.ok()).toBeTruthy();
		expect(downloadResponse.headers()["content-disposition"]).toContain(
			"attachment",
		);
		expect((await downloadResponse.body()).length).toBe(DOCX.length);
	});

	test("A turn that delivered no file says so, and offers the turn again", async ({
		page,
		request,
	}) => {
		// This stack has no sandbox, so the collector's own verdict is played by
		// the bridge: the artifacts_missing event is exactly what
		// services/agent-runner publishes when a turn left a file behind that never
		// reached the conversation. What is under test is that the thread shows the
		// failure instead of a confident sentence and an empty gap.
		const conversationId = await startTurn(
			request,
			"Plot monthly sales and save the report.",
		);
		bridge.sendEvent(
			conversationId,
			projectId,
			"agent_message_chunk",
			"agent",
			"I created the sales-report.docx for you.",
		);
		bridge.sendRawEvent(
			conversationId,
			projectId,
			"artifacts_missing",
			"agent",
			{
				reason: "skipped_too_large",
				files: [
					{
						name: "sales-report.docx",
						size: 11 * 1024 * 1024,
						why: "over_file_limit",
					},
				],
				turn_started_at: new Date().toISOString(),
			},
		);
		bridge.reportTurnStatus(conversationId, "finished");

		await openConversation(page, conversationId);

		const notice = page
			.locator('[data-role="assistant"]')
			.last()
			.getByRole("alert");
		await expect(notice).toBeVisible();
		await expect(
			notice.getByText(
				"A file this turn produced is too large to attach here.",
			),
		).toBeVisible();
		await expect(notice.getByText("sales-report.docx")).toBeVisible();
		// No card appeared next to the notice: the file never reached the dialog.
		await expect(page.getByText("Attached files")).toHaveCount(0);

		// The way out is the replay of this turn (the same regenerate the thread's
		// own action uses), not a silent retry nobody asked for.
		await notice.getByRole("button", { name: "Try this turn again" }).click();
		const replay = await bridge.next("start_turn", conversationId);
		// The daemon writes the question from the dispatch it is given, so the
		// replay flag is what keeps this turn from appending a second copy.
		expect(replay.regenerate, "the retry must be marked as a replay").toBe(
			true,
		);
		emitUserMessage(conversationId, replay);
		bridge.sendEvent(
			conversationId,
			projectId,
			"agent_message_chunk",
			"agent",
			"Here is the report, smaller this time.",
		);
		bridge.reportTurnStatus(conversationId, "finished");
		await waitForConversationTerminal(
			request,
			`/projects/${projectId}/conversations/${conversationId}`,
		);

		// Retrying the turn repeats it, it does not repeat the question.
		const events = await listConversationEvents(
			request,
			projectId,
			conversationId,
		);
		expect(
			events.filter((event) => event.event_type === "user_message"),
			"a replay must not append a second user_message",
		).toHaveLength(1);
	});
});
