// spec: features/projects/chat-dialogs.feature
// seed: tests/seed.spec.ts
//
// The Conversations page now opens on the "Dialogs" tab (see
// conversations-layout.tsx); conversations.feature covers the "Runs" tab,
// which this file only touches to prove the two lists are disjoint.
//
// The e2e stack has no valid LLM credentials, so a seeded dialog's turn ends
// "Failed" ("Authentication required") within seconds. Nothing here depends
// on a live agent reply — a dialog is replyable because of its
// source_channel ("chat"), not because its last turn succeeded.
//
// The Conversations layout is a master/detail split on mobile viewports, so
// this file only runs on the desktop projects.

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
	cleanupGlobalAgentsByPrefix,
	cleanupGlobalConversationsByAgentPrefix,
	cleanupProjectsByPrefix,
	cleanupUsersByPrefix,
	createGlobalAgent,
	createGlobalChatDialog,
	createProject,
	createProjectAgent,
	createProjectChatDialog,
	listGlobalChatDialogIds,
	listProjectChatDialogIds,
	listProjectConversationIds,
	newRunId,
	RESTRICTED_PASSWORD,
	signIn,
	startProjectChat,
	waitForConversationTerminal,
} from "../helpers/e2e-api";
import { createPerson } from "../helpers/iam";

test.skip(
	({ isMobile }) => isMobile,
	"Conversations use a mobile master/detail layout; desktop only",
);

const PROJECT_PREFIX = "E2E_DLG_";
const GLOBAL_AGENT_PREFIX = "E2E_DLG_GLOBAL_";
const MEMBER_PREFIX = "E2E_DLG_MEMBER_";
const RUN_ID = newRunId();

let counter = 0;

function uniqueName(label: string): string {
	counter += 1;
	return `${PROJECT_PREFIX}${label}_${RUN_ID}${counter}`;
}

function escapeRegExp(text: string): string {
	return text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

// ─── API helpers ─────────────────────────────────────────────────────────────

async function cleanup(request: APIRequestContext): Promise<void> {
	await cleanupGlobalConversationsByAgentPrefix(request, GLOBAL_AGENT_PREFIX);
	await cleanupGlobalAgentsByPrefix(request, GLOBAL_AGENT_PREFIX);
	await cleanupProjectsByPrefix(request, PROJECT_PREFIX);
	await cleanupUsersByPrefix(request, MEMBER_PREFIX);
}

async function seedProject(
	request: APIRequestContext,
	label: string,
): Promise<string> {
	return createProject(request, uniqueName(label));
}

async function seedAgent(
	request: APIRequestContext,
	projectId: string,
	label: string,
): Promise<{ id: string; name: string }> {
	const agent = await createProjectAgent(
		request,
		projectId,
		uniqueName(label),
		"llm",
	);
	return { id: agent.id, name: agent.name };
}

/** Ids on the legacy workspace list — the one dialogs are excluded from. */
async function globalRunIds(request: APIRequestContext): Promise<string[]> {
	const response = await request.get(
		`${API_URL}/agents/conversations?page_size=100`,
	);
	expect(response.ok()).toBeTruthy();
	const items: Array<{ id: string }> = (await response.json()).data.items ?? [];
	return items.map((c) => c.id);
}

async function conversationTitle(
	request: APIRequestContext,
	projectId: string,
	conversationId: string,
): Promise<string | null> {
	const response = await request.get(
		`${API_URL}/projects/${projectId}/conversations/${conversationId}`,
	);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data.title ?? null;
}

// ─── UI helpers ──────────────────────────────────────────────────────────────

const UUID = "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}";

const projectConversationsUrl = (projectId: string) =>
	`${BASE_URL}/projects/${projectId}/conversations`;
const projectConversationUrl = (projectId: string, conversationId: string) =>
	`${projectConversationsUrl(projectId)}/${conversationId}`;
const GLOBAL_CONVERSATIONS_URL = `${BASE_URL}/conversations`;

function tabGroup(page: Page): Locator {
	return page.getByRole("group", { name: "Conversation list" });
}

function tab(page: Page, name: "Dialogs" | "Runs"): Locator {
	return tabGroup(page).getByRole("button", { name, exact: true });
}

function listItem(page: Page, text: string): Locator {
	return page.getByRole("link", { name: new RegExp(escapeRegExp(text)) });
}

function composerInput(page: Page): Locator {
	return page.getByRole("textbox", { name: "Message input" });
}

async function selectAgent(page: Page, agentName: string): Promise<void> {
	// The agent picker is a popover button in the composer's action row. Its label
	// is the placeholder only while nothing is picked, and a fresh composer now
	// picks a default agent of its own, so the control is addressed by its slot
	// rather than by that text (see agent-picker.tsx's defaultAgentId).
	await page.locator('[data-slot="agent-picker"]').click();
	await page.getByRole("option", { name: agentName, exact: true }).click();
}

async function sendMessage(page: Page, text: string): Promise<void> {
	await composerInput(page).fill(text);
	await page.getByRole("button", { name: "Send message" }).click();
}

async function openItemMenu(
	page: Page,
	itemText: string,
	action: "Rename" | "Delete",
): Promise<void> {
	const item = listItem(page, itemText).locator("..");
	await item.hover();
	await item.getByRole("button", { name: "More actions" }).click();
	await page.getByRole("menuitem", { name: action, exact: true }).click();
}

test.afterEach(async ({ request }) => {
	await cleanup(request);
});

// ─── Project dialogs ─────────────────────────────────────────────────────────

test.describe("Project dialogs", () => {
	let projectId: string;
	let agentA: { id: string; name: string };

	test.beforeEach(async ({ request, page }) => {
		await authRequest(request);
		await cleanup(request);
		projectId = await seedProject(request, "PROJECT");
		// Two agents: a project with exactly one agent auto-selects it.
		agentA = await seedAgent(request, projectId, "AGENT");
		await seedAgent(request, projectId, "OTHER_AGENT");
		await signIn(page);
	});

	test("The Conversations page opens on the Dialogs tab", async ({ page }) => {
		await page.goto(projectConversationsUrl(projectId));

		await expect(tab(page, "Dialogs")).toHaveAttribute("aria-pressed", "true");
		await expect(tab(page, "Runs")).toHaveAttribute("aria-pressed", "false");
		await expect(page.getByText("No dialogs yet")).toBeVisible();
	});

	test("Switching to Runs shows the pre-dialog history and its own empty state", async ({
		page,
	}) => {
		await page.goto(projectConversationsUrl(projectId));
		await expect(page.getByText("No dialogs yet")).toBeVisible();

		await tab(page, "Runs").click();

		await expect(tab(page, "Runs")).toHaveAttribute("aria-pressed", "true");
		await expect(page.getByText("No conversations yet")).toBeVisible();
		await expect(page.getByText("No dialogs yet")).toHaveCount(0);
	});

	test("Sending a message from the Dialogs tab starts a dialog and opens it", async ({
		page,
		request,
	}) => {
		await page.goto(projectConversationsUrl(projectId));

		await selectAgent(page, agentA.name);
		await sendMessage(page, "E2E_DLG_FIRST_MESSAGE");

		await expect(page).toHaveURL(
			new RegExp(`/projects/${projectId}/conversations/${UUID}(\\?.*)?$`),
		);
		await expect(page.getByText("E2E_DLG_FIRST_MESSAGE").first()).toBeVisible();
		expect(await listProjectChatDialogIds(request, projectId)).toHaveLength(1);
		// The legacy list excludes source_channel 'chat', so the new dialog is
		// not a run.
		expect(await listProjectConversationIds(request, projectId)).toHaveLength(
			0,
		);
	});

	test("A dialog is titled after its first message", async ({
		page,
		request,
	}) => {
		await createProjectChatDialog(
			request,
			projectId,
			agentA.id,
			"E2E_DLG_TITLE_MESSAGE",
		);

		await page.goto(projectConversationsUrl(projectId));

		await expect(listItem(page, "E2E_DLG_TITLE_MESSAGE")).toBeVisible();
		// The list falls back to the agent's name only for an untitled
		// conversation; a dialog is named from its first turn.
		await expect(listItem(page, agentA.name)).toHaveCount(0);
	});

	test("Opening a dialog shows the chat session header and a reply composer", async ({
		page,
		request,
	}) => {
		const conversationId = await createProjectChatDialog(
			request,
			projectId,
			agentA.id,
			"E2E_DLG_OPEN_MESSAGE",
		);

		await page.goto(projectConversationUrl(projectId, conversationId));

		await expect(page.getByText("Chat session", { exact: true })).toBeVisible();
		await expect(page.getByText("E2E_DLG_OPEN_MESSAGE").first()).toBeVisible();
		// Sessionless or not, a dialog is answerable in place (see
		// canReplyToConversation), so the composer must stay on screen even
		// though this seeded turn already failed.
		await expect(composerInput(page)).toBeVisible();
	});

	test("Dialogs and runs are kept in separate lists", async ({
		page,
		request,
	}) => {
		const dialogId = await createProjectChatDialog(
			request,
			projectId,
			agentA.id,
			"E2E_DLG_ONLY_DIALOG",
		);
		// An agent runs one conversation at a time, and the dialog's seeded turn
		// holds that slot until it fails: starting the run before then is a 409.
		await waitForConversationTerminal(
			request,
			`/projects/${projectId}/conversations/${dialogId}`,
		);
		await startProjectChat(
			request,
			projectId,
			agentA.id,
			"E2E_DLG_RUN_MESSAGE",
		);

		await page.goto(projectConversationsUrl(projectId));

		await expect(listItem(page, "E2E_DLG_ONLY_DIALOG")).toBeVisible();
		// The run has no title, so its row is labelled with the agent's name.
		await expect(listItem(page, agentA.name)).toHaveCount(0);

		await tab(page, "Runs").click();

		await expect(listItem(page, agentA.name)).toBeVisible();
		await expect(listItem(page, "E2E_DLG_ONLY_DIALOG")).toHaveCount(0);
	});

	test("A dialog can be renamed from the Dialogs tab", async ({
		page,
		request,
	}) => {
		const conversationId = await createProjectChatDialog(
			request,
			projectId,
			agentA.id,
			"E2E_DLG_RENAME_BEFORE",
		);
		await page.goto(projectConversationsUrl(projectId));

		await openItemMenu(page, "E2E_DLG_RENAME_BEFORE", "Rename");
		const dialog = page.getByRole("dialog", { name: "Rename conversation" });
		await dialog.getByRole("textbox").fill("E2E_DLG_RENAME_AFTER");
		await dialog.getByRole("button", { name: "Rename", exact: true }).click();

		await expect(listItem(page, "E2E_DLG_RENAME_AFTER")).toBeVisible();
		expect(await conversationTitle(request, projectId, conversationId)).toBe(
			"E2E_DLG_RENAME_AFTER",
		);
	});
});

// ─── Workspace dialogs ───────────────────────────────────────────────────────

// Outside a project there is no permission to check: the workspace dialogs
// routes are open to every signed-in human (see router.go's global chat
// block), and a dialog is private to its creator by construction.
test.describe("Workspace dialogs", () => {
	let agent: { id: string; name: string };

	test.beforeEach(async ({ request }) => {
		await authRequest(request);
		await cleanup(request);
		const created = await createGlobalAgent(
			request,
			`${GLOBAL_AGENT_PREFIX}${RUN_ID}${++counter}`,
		);
		agent = { id: created.id, name: created.name };
	});

	test("Sending a message from the global Conversations page starts a workspace dialog", async ({
		page,
		request,
	}) => {
		// A second global agent so the picker really has a choice to make: the
		// composer picks a default on its own now, and this names one explicitly.
		await createGlobalAgent(
			request,
			`${GLOBAL_AGENT_PREFIX}OTHER_${RUN_ID}${++counter}`,
		);
		await signIn(page);
		await page.goto(GLOBAL_CONVERSATIONS_URL);

		await selectAgent(page, agent.name);
		await sendMessage(page, "What's on my plate today?");

		await expect(page).toHaveURL(new RegExp(`/conversations/${UUID}(\\?.*)?$`));
		const conversationId = new URL(page.url()).pathname.split("/").pop() ?? "";
		expect(await listGlobalChatDialogIds(request)).toContain(conversationId);
		expect(await globalRunIds(request)).not.toContain(conversationId);
	});

	test("A workspace dialog is private to its creator", async ({
		page,
		request,
		playwright,
	}) => {
		await createGlobalChatDialog(request, agent.id, "E2E_DLG_PRIVATE_MESSAGE");
		const person = await createPerson(
			request,
			playwright,
			`${MEMBER_PREFIX}${RUN_ID}_${++counter}`,
		);

		await signIn(page, person.username, RESTRICTED_PASSWORD);
		await page.goto(GLOBAL_CONVERSATIONS_URL);

		await expect(page.getByText("No dialogs yet")).toBeVisible();
		await expect(listItem(page, "E2E_DLG_PRIVATE_MESSAGE")).toHaveCount(0);
	});
});
