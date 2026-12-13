// seed: tests/seed.spec.ts
//
// Task 4.8, the fast path: a chat agent runs inside the backend - no sandbox,
// no environment, no filesystem, no code execution - and still hands over a
// real file. The model calls create_document / create_spreadsheet /
// create_presentation (Interstorm PRO's own MCP tools, see apps/mcp/src/tools/
// office-tools.ts), the MCP server renders the bytes and uploads them through
// the agent API, and the runner announces the result as an "attachment" event.
//
// Nothing here uploads a file by hand and nothing here is a fixture: the mock
// model only *names* the call (scripts/perf/mock-llm.py, [[interstorm-tool:<preset>]]),
// and every byte downloaded below was rendered by the office writers. That is
// the difference from projects/chat-artifacts.spec.ts, which exercises the
// artifact surface with a fake bridge and pre-uploaded bytes - this leg
// exercises the generation behind it.
//
// The thread is opened by its own URL, so the scenarios run on the desktop and
// mobile projects alike.

import { Buffer } from "node:buffer";
import { type APIRequestContext, expect, test } from "@playwright/test";
import {
	authRequest,
	BASE_URL,
	cleanupProjectsByPrefix,
	conversationReplyText,
	createMockChatAgent,
	createProject,
	createProjectChatDialog,
	listConversationEvents,
	newRunId,
	type SeededAgent,
	signIn,
	waitForConversationTerminal,
} from "../helpers/e2e-api";

const PROJECT_PREFIX = "E2E_OFFICE_";
const RUN_ID = newRunId();

/** The "attachment" event the runner publishes for a file a turn produced. */
interface AttachmentEvent {
	attachment_id: string;
	file_name: string;
	content_type: string;
	file_size: number;
	url: string;
}

interface GeneratedFile {
	/** What the scenario builds, for the test's name. */
	subject: string;
	/** The stub's preset - keep in step with TOOL_PRESETS in mock-llm.py. */
	marker: string;
	/** The name the tool chose; the extension comes from the format. */
	fileName: string;
	contentType: string;
	/**
	 * A zip entry only an OOXML archive of this kind carries. Entry names are
	 * stored uncompressed, so three magic bytes plus a scan for this name
	 * prove the file really is the document it claims to be - no unzip and no
	 * Office renderer needed in the test.
	 */
	entry: string;
}

// One preset per office tool: the three formats the fast path exists for.
const GENERATED: GeneratedFile[] = [
	{
		subject: "a Word document",
		marker: "[[interstorm-tool:release-notes]]",
		fileName: "release-notes.docx",
		contentType:
			"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		entry: "word/document.xml",
	},
	{
		subject: "an Excel workbook",
		marker: "[[interstorm-tool:budget-sheet]]",
		fileName: "budget-2026.xlsx",
		contentType:
			"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		entry: "xl/workbook.xml",
	},
	{
		subject: "a slide deck",
		marker: "[[interstorm-tool:quarterly-deck]]",
		fileName: "quarterly-review.pptx",
		contentType:
			"application/vnd.openxmlformats-officedocument.presentationml.presentation",
		entry: "ppt/presentation.xml",
	},
];

interface Built {
	conversationId: string;
	attachment: AttachmentEvent;
	bytes: Buffer;
}

test.describe("Files a chat agent builds on the fast path", () => {
	let projectId: string;
	let agent: SeededAgent;

	test.beforeAll(async ({ request }) => {
		await authRequest(request);
		await cleanupProjectsByPrefix(request, PROJECT_PREFIX);
		projectId = await createProject(request, `${PROJECT_PREFIX}${RUN_ID}`);
		agent = await createMockChatAgent(
			request,
			projectId,
			`${PROJECT_PREFIX}BOT_${RUN_ID}`,
		);
	});

	test.afterAll(async ({ request }) => {
		await cleanupProjectsByPrefix(request, PROJECT_PREFIX);
	});

	/**
	 * Runs one turn through the real backend and returns the file it produced:
	 * the reply, the attachment the runner announced, and the bytes the content
	 * endpoint serves for it.
	 */
	async function build(
		request: APIRequestContext,
		file: GeneratedFile,
	): Promise<Built> {
		const conversationId = await createProjectChatDialog(
			request,
			projectId,
			agent.id,
			`Put it in a file for me, please. ${file.marker}`,
		);
		const status = await waitForConversationTerminal(
			request,
			`/projects/${projectId}/conversations/${conversationId}`,
		);
		// A failed turn is a failed tool call (an MCP server that did not
		// start, a renderer that threw) - say so here rather than in the UI.
		expect(status, "the turn should finish, not fail").toBe("finished");

		const events = await listConversationEvents(
			request,
			projectId,
			conversationId,
		);
		// The follow-up reply only exists once the tool's result is back, so
		// this is what proves the call ran rather than falling through to the
		// stub's fixed answer.
		expect(conversationReplyText(events)).toContain(file.fileName);

		const attachment = events
			.filter((event) => event.event_type === "attachment")
			.map((event) => event.payload as unknown as AttachmentEvent)
			.find((payload) => payload?.file_name === file.fileName);
		if (!attachment) {
			throw new Error(
				`the turn announced no attachment named ${file.fileName}; events: ` +
					events.map((event) => event.event_type).join(", "),
			);
		}
		expect(attachment.content_type).toBe(file.contentType);
		expect(attachment.file_size).toBeGreaterThan(1_000);

		const response = await request.get(
			`${BASE_URL}${attachment.url}?download=1`,
		);
		expect(response.ok(), await response.text()).toBeTruthy();
		expect(response.headers()["content-type"]).toContain(file.contentType);
		expect(response.headers()["content-disposition"]).toContain("attachment");
		return { conversationId, attachment, bytes: await response.body() };
	}

	for (const file of GENERATED) {
		test(`The agent hands over ${file.subject} as a real file`, async ({
			page,
			request,
		}) => {
			// The first call pays for the MCP server's start-up and the
			// renderer's own imports; 120 s keeps that out of Playwright's
			// 30 s default.
			test.setTimeout(120_000);
			await signIn(page);

			const { conversationId, attachment, bytes } = await build(request, file);

			// A real OOXML file: a zip whose parts belong to this kind.
			expect(bytes.subarray(0, 2).toString("latin1")).toBe("PK");
			expect(bytes.includes(Buffer.from(file.entry))).toBe(true);

			await page.goto(
				`${BASE_URL}/projects/${projectId}/conversations/${conversationId}`,
			);

			// The thread shows the reply the tool result led to...
			await expect(
				page.locator('[data-role="assistant"]').last(),
			).toContainText(file.fileName);
			// ...and the file as a card with its own download, the same way a
			// sandbox turn's artifacts are rendered.
			await expect(page.getByText("Attached files")).toBeVisible();
			await expect(page.getByText(file.fileName)).toBeVisible();
			await expect(
				page.getByText("Office document", { exact: true }),
			).toBeVisible();
			const download = page.locator(
				`a[download][href*="${attachment.attachment_id}"]`,
			);
			await expect(download).toHaveAttribute("href", /\?download=1$/);
		});
	}
});
