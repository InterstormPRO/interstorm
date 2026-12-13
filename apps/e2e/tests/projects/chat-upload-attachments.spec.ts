// spec: features/projects/chat-upload-attachments.feature
// seed: tests/seed.spec.ts
//
// A person's own file in a chat dialog (migration 000119). An agent has always
// been able to put a file into a conversation; these scenarios are the other
// direction — a file picked from the user's disk, which has to
//   - reach the dialog and show as a card under the sender's own message, and
//     download back byte for byte,
//   - be readable by the agent answering the turn: services/agent-runner takes
//     the ids out of the trigger payload and fetches the bytes through the agent
//     content route, which is also what puts them in the sandbox's .attachments,
//   - obey the workspace policy a superadmin edits under ?section=security,
//   - stay removable only by the person who brought it.
//
// The reply is produced by mock-llm, which echoes the part of the prompt around
// a `[[interstorm-echo-context:<needle>]]` marker (scripts/perf/mock-llm.py). Keeping
// that marker inside the file — and nowhere else — is what turns "the agent saw
// the file" into an assertion: only the runner's own attachment read can carry
// it into a prompt.
//
// The sandbox leg stops where chat-journey.spec.ts stops. The e2e stack ships no
// interstorm-agent-server-goose image, so the escalated container cannot start; what is
// checked is that an escalated turn carries its attachment ids and the file stays
// on the dialog. Whether the bytes land in <workdir>/.attachments is a container
// fact, covered by services/agent-runner's own tests and a manual check.

import { Buffer } from "node:buffer";
import {
	type APIRequestContext,
	expect,
	type Locator,
	type Page,
	test,
} from "@playwright/test";
import {
	API_URL,
	authRequest,
	BASE_URL,
	cleanupProjectsByPrefix,
	conversationReplyText,
	createMockChatAgent,
	createProject,
	createProjectChatDialog,
	createUserWithProjectPermissions,
	getProjectConversation,
	listConversationEvents,
	listProjectChatDialogIds,
	newRunId,
	type SeededAgent,
	signIn,
	waitForConversationTerminal,
} from "../helpers/e2e-api";
import { asAgent, asUser, createAgentKey, errorCode } from "../helpers/iam";

test.skip(
	({ isMobile }) => isMobile,
	"Dialogs use a mobile master/detail layout; desktop only",
);

const PROJECT_PREFIX = "E2E_UPATT_";
const RUN_ID = newRunId();
const MIB = 1024 * 1024;

/** What the dialog's file list answers with — the fields these tests read. */
interface AttachmentRow {
	id: string;
	file_id: string;
	extract_status?: string;
	file?: { file_name: string; content_type: string; file_size: number };
}

/** A marker only the attached file carries, so an echo proves the read happened. */
const NEEDLE = `ATTACH-NEEDLE-${RUN_ID}`;
const NOTES_NAME = "release-notes.md";
const NOTES_BODY = Buffer.from(
	`# Release notes\n\n[[interstorm-echo-context:${NEEDLE}]]\n\n- fixed the import\n`,
	"utf8",
);

const attachmentsPath = (projectId: string, conversationId: string) =>
	`${API_URL}/projects/${projectId}/conversations/${conversationId}/attachments`;

function composerInput(page: Page): Locator {
	return page.getByRole("textbox", { name: "Message input" });
}

function userBubble(page: Page): Locator {
	return page.locator('[data-role="user"]').last();
}

async function selectAgent(page: Page, agentName: string): Promise<void> {
	// The picker's trigger is addressed by its slot: its label is the placeholder
	// only while nothing is picked, and a fresh composer picks a default agent on
	// its own now (see agent-picker.tsx's defaultAgentId).
	await page.locator('[data-slot="agent-picker"]').click();
	await page.getByRole("option", { name: agentName, exact: true }).click();
}

/** The tray above the composer, where a staged file lives until it is sent. */
function stagedTray(page: Page): Locator {
	return page.locator('[data-slot="staged-attachments"]');
}

/** Opens the composer's file picker and hands it `files`, as a real click does. */
async function pickFiles(
	page: Page,
	files: { name: string; buffer: Buffer }[],
) {
	const [chooser] = await Promise.all([
		page.waitForEvent("filechooser"),
		page.getByRole("button", { name: "Attach file" }).click(),
	]);
	await chooser.setFiles(
		files.map((f) => ({
			name: f.name,
			mimeType: f.name.endsWith(".md") ? "text/markdown" : "text/plain",
			buffer: f.buffer,
		})),
	);
}

/** POSTs one multipart file the way apps/web's uploader does. */
async function postForm(
	request: APIRequestContext,
	path: string,
	fileName: string,
	buffer: Buffer,
) {
	return request.post(path, {
		multipart: {
			file: { name: fileName, mimeType: "application/octet-stream", buffer },
		},
	});
}

async function listAttachments(
	request: APIRequestContext,
	projectId: string,
	conversationId: string,
): Promise<AttachmentRow[]> {
	const response = await request.get(
		attachmentsPath(projectId, conversationId),
	);
	expect(response.ok(), await response.text()).toBeTruthy();
	return (await response.json()).data as AttachmentRow[];
}

/**
 * A dialog that exists but has run no turn: the composer's draft step, reached
 * through the same request. Uploads need a conversation id before the first
 * message exists, so this is what the file routes are tested against.
 */
async function createDraftDialog(
	request: APIRequestContext,
	projectId: string,
	agentId: string,
): Promise<string> {
	const response = await request.post(
		`${API_URL}/projects/${projectId}/chat/dialogs`,
		{ data: { agent_id: agentId, message: "", draft: true } },
	);
	expect(response.ok(), await response.text()).toBeTruthy();
	return (await response.json()).data.id as string;
}

test.describe("A person's own files in a chat dialog", () => {
	let projectId: string;
	let agent: SeededAgent;

	test.beforeEach(async ({ request }) => {
		await authRequest(request);
		await cleanupProjectsByPrefix(request, PROJECT_PREFIX);
		projectId = await createProject(request, `${PROJECT_PREFIX}${RUN_ID}`);
		agent = await createMockChatAgent(
			request,
			projectId,
			`${PROJECT_PREFIX}BOT_${RUN_ID}`,
		);
	});

	test.afterEach(async ({ request }) => {
		await cleanupProjectsByPrefix(request, PROJECT_PREFIX);
	});

	test("An attached file shows in the composer, then as a card that downloads", async ({
		page,
		request,
	}) => {
		test.setTimeout(180_000);
		await signIn(page);
		await page.goto(`${BASE_URL}/projects/${projectId}/conversations`);
		await selectAgent(page, agent.name);

		await pickFiles(page, [{ name: NOTES_NAME, buffer: NOTES_BODY }]);

		const tray = stagedTray(page);
		await expect(
			tray.getByText(NOTES_NAME, { exact: true }).first(),
		).toBeVisible();
		// A project dialog is shared, and the composer says so before the bytes
		// go anywhere.
		await expect(
			tray.getByText(
				"This dialog is shared with your project — everyone with access will see the file.",
			),
		).toBeVisible();
		// The upload itself: the chip leaves "uploading" once the row exists.
		await expect(tray.getByText("Uploading…")).toHaveCount(0, {
			timeout: 30_000,
		});

		await composerInput(page).fill("Summarize the file I attached.");
		await page.getByRole("button", { name: "Send message" }).click();
		await page.waitForURL(/\/conversations\/[0-9a-f-]{36}/, {
			timeout: 30_000,
		});
		const conversationId = page.url().split("/").pop() as string;

		const bubble = userBubble(page);
		await expect(bubble.getByText("Attached file")).toBeVisible();
		await expect(bubble.getByText(NOTES_NAME, { exact: true })).toBeVisible();

		const link = bubble.getByRole("link", { name: "Download" });
		await expect(link).toHaveAttribute("download", NOTES_NAME);
		const rows = await listAttachments(request, projectId, conversationId);
		expect(rows.map((r) => r.file?.file_name)).toContain(NOTES_NAME);
		const href = (await link.getAttribute("href")) ?? "";
		const card = rows.find((r) => r.file?.file_name === NOTES_NAME);
		expect(href).toContain(`/attachments/${card?.id}/content`);
		expect(href).toContain("?download=1");

		await waitForConversationTerminal(
			request,
			`/projects/${projectId}/conversations/${conversationId}`,
		);

		// The bytes come back exactly as they went in, through the API's own
		// content route rather than a presigned URL.
		const download = await request.get(`${BASE_URL}${href}`);
		expect(download.status()).toBe(200);
		expect(await download.body()).toEqual(NOTES_BODY);

		// And the card survives a reload, which means the ids are persisted on the
		// turn rather than held in the composer's memory.
		await page.reload();
		await expect(
			userBubble(page).getByText(NOTES_NAME, { exact: true }),
		).toBeVisible();
	});

	test("The first file picks an agent itself instead of failing", async ({
		page,
		request,
	}) => {
		test.setTimeout(180_000);
		// Two agents, and Jev is unconfigured in this stack, so neither of the
		// picker's older auto-selection rules can fire. This is the case that used
		// to make the attach control throw: an upload has to create a draft, and a
		// draft names an agent.
		const other = await createMockChatAgent(
			request,
			projectId,
			`${PROJECT_PREFIX}BEE_${RUN_ID}`,
		);

		await signIn(page);
		await page.goto(`${BASE_URL}/projects/${projectId}/conversations`);
		await expect(
			page.getByRole("button", { name: "Select an agent…" }),
		).toHaveCount(0);

		await pickFiles(page, [{ name: NOTES_NAME, buffer: NOTES_BODY }]);

		const tray = stagedTray(page);
		await expect(
			tray.getByText(NOTES_NAME, { exact: true }).first(),
		).toBeVisible();
		// The agent the file just fixed for this dialog was picked by the composer,
		// not by the person, so the tray says so while it is still news.
		await expect(
			tray.getByText("pins the conversation to the default agent"),
		).toBeVisible();
		await expect(tray.getByText("Uploading…")).toHaveCount(0, {
			timeout: 30_000,
		});

		// The draft exists and is bound to one of the project's agents — the upload
		// could not have happened without naming one.
		const dialogIds = await listProjectChatDialogIds(request, projectId);
		expect(dialogIds).toHaveLength(1);
		const conversationId = dialogIds[0];
		const detail = await getProjectConversation(
			request,
			projectId,
			conversationId,
		);
		expect([agent.id, other.id]).toContain(detail.agent_id);

		// And that agent really answers: the reply is the pinned agent's own turn,
		// with the staged file in front of it.
		await composerInput(page).fill("Summarize the file I attached.");
		await page.getByRole("button", { name: "Send message" }).click();
		await page.waitForURL(/\/conversations\/[0-9a-f-]{36}/, {
			timeout: 30_000,
		});
		await waitForConversationTerminal(
			request,
			`/projects/${projectId}/conversations/${conversationId}`,
		);
		expect(
			conversationReplyText(
				await listConversationEvents(request, projectId, conversationId),
			),
		).toContain(NEEDLE);
	});

	test("The attached file is visible to the agent that answers the turn", async ({
		request,
	}) => {
		test.setTimeout(180_000);
		const conversationId = await createProjectChatDialog(
			request,
			projectId,
			agent.id,
			"First turn, no file yet.",
		);
		await waitForConversationTerminal(
			request,
			`/projects/${projectId}/conversations/${conversationId}`,
		);

		const uploaded = await postForm(
			request,
			attachmentsPath(projectId, conversationId),
			NOTES_NAME,
			NOTES_BODY,
		);
		expect(uploaded.status(), await uploaded.text()).toBe(201);
		const row = (await uploaded.json()).data as AttachmentRow;
		expect(row.extract_status).toBe("ready");
		expect(row.file?.file_size).toBe(NOTES_BODY.length);

		const sent = await request.post(
			`${API_URL}/projects/${projectId}/conversations/${conversationId}/messages`,
			{
				data: {
					message: "Read the file I attached.",
					attachment_ids: [row.id],
				},
			},
		);
		expect(sent.status(), await sent.text()).toBe(200);
		await waitForConversationTerminal(
			request,
			`/projects/${projectId}/conversations/${conversationId}`,
		);

		const events = await listConversationEvents(
			request,
			projectId,
			conversationId,
		);
		// The runner records the turn's ids on the user_message row it persists.
		const turn = events.find((e) => e.event_type === "user_message");
		const ids = (
			(turn?.payload as { attachment_ids?: string[] } | null)?.attachment_ids ??
			[]
		).slice();
		expect(ids).toContain(row.id);
		// Only the file carried the marker, so its presence in the reply means the
		// runner resolved the attachment and put its text in front of the model.
		expect(conversationReplyText(events)).toContain(NEEDLE);
	});

	test("The dialog's own file is readable through the agent's content route", async ({
		request,
		playwright,
	}) => {
		test.setTimeout(120_000);
		const conversationId = await createDraftDialog(
			request,
			projectId,
			agent.id,
		);
		const uploaded = await postForm(
			request,
			attachmentsPath(projectId, conversationId),
			NOTES_NAME,
			NOTES_BODY,
		);
		const row = (await uploaded.json()).data as AttachmentRow;

		// This is the route services/agent-runner's artifactclient.Download calls
		// before it writes .attachments, and it is fail-closed on the agent's own
		// key: a key of another agent must not read the file.
		const apiKey = await createAgentKey(request, agent.id, projectId);
		const asSelf = await asAgent(playwright, apiKey, (api) =>
			api.get(
				`${API_URL}/agents/me/conversations/${conversationId}/attachments/${row.id}/content?download=1`,
			),
		);
		expect(asSelf.status()).toBe(200);
		expect(await asSelf.body()).toEqual(NOTES_BODY);

		const other = await createMockChatAgent(
			request,
			projectId,
			`${PROJECT_PREFIX}OTHER_${RUN_ID}`,
		);
		const otherKey = await createAgentKey(request, other.id, projectId);
		const asStranger = await asAgent(playwright, otherKey, (api) =>
			api.get(
				`${API_URL}/agents/me/conversations/${conversationId}/attachments/${row.id}/content`,
			),
		);
		expect(asStranger.status(), await asStranger.text()).toBe(404);
	});

	test("A blocked extension is refused by the composer and by the server", async ({
		page,
		request,
	}) => {
		test.setTimeout(120_000);
		const conversationId = await createDraftDialog(
			request,
			projectId,
			agent.id,
		);

		// The server's answer, with the default blacklist from migration 000119.
		const refused = await postForm(
			request,
			attachmentsPath(projectId, conversationId),
			"installer.exe",
			Buffer.alloc(64, 0x4d),
		);
		expect(refused.status()).toBe(415);
		expect(await errorCode(refused)).toBe("ATTACHMENT_TYPE_BLOCKED");
		expect(
			(await listAttachments(request, projectId, conversationId)).length,
		).toBe(0);

		await signIn(page);
		await page.goto(
			`${BASE_URL}/projects/${projectId}/conversations/${conversationId}`,
		);
		await pickFiles(page, [
			{ name: "installer.exe", buffer: Buffer.alloc(64, 0x4d) },
		]);
		// The chip refuses before the bytes leave the tab, saying why.
		await expect(
			stagedTray(page).getByText("This kind of file is not allowed."),
		).toBeVisible();
		await expect(
			stagedTray(page).getByText("Remove installer.exe"),
		).toBeVisible();
	});

	test("A file past the form ceiling goes direct and still downloads whole", async ({
		request,
	}) => {
		test.setTimeout(180_000);
		const conversationId = await createDraftDialog(
			request,
			projectId,
			agent.id,
		);
		const big = Buffer.alloc(11 * MIB, 0x70);

		// The form path cannot carry it: 11 MiB is past max_file_bytes.
		const overflow = await postForm(
			request,
			attachmentsPath(projectId, conversationId),
			"big.bin",
			Buffer.alloc(Math.round(10.5 * MIB), 0x70),
		);
		expect(overflow.status(), await overflow.text()).toBe(413);
		expect(await errorCode(overflow)).toBe("ATTACHMENT_TOO_LARGE");

		const initiated = await request.post(
			`${attachmentsPath(projectId, conversationId)}/initiate-upload`,
			{
				data: {
					file_name: "big.bin",
					content_type: "application/octet-stream",
					file_size: big.length,
				},
			},
		);
		expect(initiated.status(), await initiated.text()).toBe(201);
		const session = (await initiated.json()).data as {
			file_id: string;
			is_multipart: boolean;
			multipart?: {
				upload_id: string;
				parts: { part_number: number; upload_url: string }[];
			};
		};
		expect(session.is_multipart).toBe(true);
		const parts = session.multipart?.parts ?? [];
		// 5 MiB parts, so 11 MiB is three.
		expect(parts.length).toBe(3);

		const completed: { part_number: number; etag: string }[] = [];
		for (const [index, part] of parts.entries()) {
			const chunk = big.subarray(index * 5 * MIB, (index + 1) * 5 * MIB);
			const put = await request.put(part.upload_url, {
				data: chunk,
				headers: { "Content-Type": "application/octet-stream" },
			});
			expect(put.status(), await put.text()).toBe(200);
			const etag = put.headers().etag;
			expect(etag, "the store must expose the part ETag").toBeTruthy();
			completed.push({ part_number: part.part_number, etag });
		}

		const finished = await request.post(
			`${attachmentsPath(projectId, conversationId)}/complete-upload`,
			{
				data: {
					file_id: session.file_id,
					upload_id: session.multipart?.upload_id,
					parts: completed,
				},
			},
		);
		expect(finished.status(), await finished.text()).toBe(201);
		const row = (await finished.json()).data as AttachmentRow;
		expect(row.file?.file_size).toBe(big.length);
		// Too big for the inline read extraction needs, and said so rather than
		// pretending to have failed.
		expect(row.extract_status).toBe("too_large");

		// Still readable end to end: the API streams it instead of answering 413,
		// which is what both the person's download and the sandbox copy depend on.
		const fetched = await request.get(
			`${attachmentsPath(projectId, conversationId)}/${row.id}/content?download=1`,
		);
		expect(fetched.status()).toBe(200);
		expect(Number(fetched.headers()["content-length"])).toBe(big.length);
		expect((await fetched.body()).length).toBe(big.length);
	});

	test("Only the person who attached a file can remove it", async ({
		request,
		playwright,
	}) => {
		test.setTimeout(120_000);
		const conversationId = await createDraftDialog(
			request,
			projectId,
			agent.id,
		);
		const uploaded = await postForm(
			request,
			attachmentsPath(projectId, conversationId),
			NOTES_NAME,
			NOTES_BODY,
		);
		const row = (await uploaded.json()).data as AttachmentRow;

		// A colleague who may write in this dialog still may not delete the file.
		const username = `${PROJECT_PREFIX}COLLEAGUE_${RUN_ID}`.toLowerCase();
		await createUserWithProjectPermissions(request, playwright, {
			projectId,
			username,
			roleName: `${PROJECT_PREFIX}COLLAB_${RUN_ID}`.toLowerCase(),
			permissions: { "conversations:read": true, "conversations:write": true },
		});
		const path = `${attachmentsPath(projectId, conversationId)}/${row.id}`;

		const foreign = await asUser(playwright, username, (api) =>
			api.delete(path),
		);
		expect(foreign.status(), await foreign.text()).toBe(403);
		expect(await errorCode(foreign)).toBe("ATTACHMENT_NOT_AUTHOR");
		expect(
			(await listAttachments(request, projectId, conversationId)).length,
		).toBe(1);

		const mine = await request.delete(path);
		expect(mine.status(), await mine.text()).toBe(204);
		expect(
			(await listAttachments(request, projectId, conversationId)).length,
		).toBe(0);
	});

	test("An escalated turn keeps its attachment on the dialog", async ({
		page,
		request,
	}) => {
		test.setTimeout(180_000);
		await signIn(page);
		await page.goto(`${BASE_URL}/projects/${projectId}/conversations`);
		await selectAgent(page, agent.name);

		// The sandbox toggle is part of the composer, so the file and the mode are
		// chosen in the same breath — which is the case the draft dialog exists for.
		await page.getByRole("button", { name: "Sandbox" }).click();
		await expect
			.poll(() =>
				page
					.getByRole("button", { name: "Sandbox" })
					.getAttribute("aria-pressed"),
			)
			.toBe("true");

		await pickFiles(page, [{ name: NOTES_NAME, buffer: NOTES_BODY }]);
		await composerInput(page).fill(
			"Plot the numbers from the file in the sandbox.",
		);
		await page.getByRole("button", { name: "Send message" }).click();
		await page.waitForURL(/\/conversations\/[0-9a-f-]{36}/, {
			timeout: 30_000,
		});
		const conversationId = page.url().split("/").pop() as string;

		// The escalation is stamped before the container is even pulled, and the
		// dialog keeps the file: the runner of the escalated twin reads it through
		// the same conversation, so a file must not be owned by the mode.
		await expect
			.poll(
				async () =>
					(await getProjectConversation(request, projectId, conversationId))
						.escalated_agent_id ?? null,
				{ timeout: 90_000, intervals: [500, 1_000] },
			)
			.not.toBeNull();

		const rows = await listAttachments(request, projectId, conversationId);
		expect(rows.map((r) => r.file?.file_name)).toContain(NOTES_NAME);
		await expect(
			userBubble(page).getByText(NOTES_NAME, { exact: true }),
		).toBeVisible();
	});
});
