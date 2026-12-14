// ТЗ 10.1, journeys 1–3: the full chat path inside a project.
//
// An agent appears in the composer's picker → a dialog opens → the agent
// remembers what was saved for it → a bound knowledge base answers and the
// reply cites its passage → the agent is offered the SQL tool → Code
// Interpreter turns escalate to the sandbox twin.
//
// Every turn is answered by mock-llm (MOCK_LLM_BASE_URL, see
// scripts/perf/mock-llm.py), which reads the prompt it was sent and echoes the
// part carrying a `[[interstorm-echo-context:<needle>]]` marker back. That is what
// makes the *content* of a turn assertable without a provider key: the marker
// only steers what the mock replies with, the prompt itself is built by the
// real agent loop (system prompt with memory, rag_sources, toolset).
//
// Producing and previewing a file — the docx leg of the same journey — is
// projects/chat-artifacts.spec.ts: it owns the artifact-attachment flow for both
// desktop and mobile viewports.
//
// The sandbox leg stops at the escalation. The e2e stack ships no
// interstorm-agent-server-goose image, so the twin's container cannot start; what the
// backend records before it tries (escalated_agent_id on the conversation and
// the "in sandbox" chip in the list) is what this spec asserts.
//
// Dialog pages use the master/detail conversation layout, which on mobile is a
// different flow — desktop projects only.

import {
	type APIRequestContext,
	expect,
	type Locator,
	type Page,
	test,
} from "@playwright/test";
import {
	addProjectAgentMemory,
	authRequest,
	BASE_URL,
	cleanupKnowledgeBasesByPrefix,
	cleanupProjectsByPrefix,
	cleanupSqlConnectionsByPrefix,
	conversationReplyText,
	createKnowledgeBase,
	createMockChatAgent,
	createProject,
	createProjectChatDialog,
	createSqlConnection,
	getProjectConversation,
	listConversationEvents,
	newRunId,
	type SeededAgent,
	setAgentKnowledgeBindings,
	setAgentSqlBindings,
	signIn,
	updateProjectAgent,
	uploadKnowledgeDocument,
	waitForConversationTerminal,
	waitForKnowledgeDocumentReady,
} from "../helpers/e2e-api";

test.skip(
	({ isMobile }) => isMobile,
	"Dialogs use a mobile master/detail layout; desktop only",
);

const PROJECT_PREFIX = "E2E_JOURNEY_CHAT_";
const KB_PREFIX = "E2E_JOURNEY_CHAT_KB_";
const RUN_ID = newRunId();

const MEMORY_NEEDLE = `MEMORY-NEEDLE-${RUN_ID}`;
const RAG_NEEDLE = `RAG-NEEDLE-${RUN_ID}`;

function escapeRegExp(text: string): string {
	return text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

const conversationsUrl = (projectId: string) =>
	`${BASE_URL}/projects/${projectId}/conversations`;

function composerInput(page: Page): Locator {
	return page.getByRole("textbox", { name: "Message input" });
}

/** The last assistant bubble — the reply the current turn produced. */
function lastReply(page: Page): Locator {
	return page.locator('[data-role="assistant"]').last();
}

async function selectAgent(page: Page, agentName: string): Promise<void> {
	// The picker's trigger is addressed by its slot: its label is the placeholder
	// only while nothing is picked, and a fresh composer picks a default agent on
	// its own now (see agent-picker.tsx's defaultAgentId).
	await page.locator('[data-slot="agent-picker"]').click();
	await page.getByRole("option", { name: agentName, exact: true }).click();
}

async function sendMessage(page: Page, text: string): Promise<void> {
	await composerInput(page).fill(text);
	await page.getByRole("button", { name: "Send message" }).click();
}

interface Fixture {
	projectId: string;
	agent: SeededAgent;
}

async function cleanup(request: APIRequestContext): Promise<void> {
	await cleanupProjectsByPrefix(request, PROJECT_PREFIX);
	await cleanupKnowledgeBasesByPrefix(request, KB_PREFIX);
	await cleanupSqlConnectionsByPrefix(request, PROJECT_PREFIX);
}

/**
 * A project with one mock-backed chat agent, one memory, one ingested
 * document and one bound SQL connection — the state a user reaches by hand
 * through the agent settings, seeded through the same API calls those tabs
 * make.
 *
 * The connection is only stored: the e2e stack has no database behind it, and
 * nothing here runs a query. What it is for is the toolset — an agent is
 * offered sql_list_connections / sql_query only for the connections bound to
 * it (see apps/mcp/src/tools/sql-tools.ts and the docs/architecture/
 * data-connectors.md note that every SQL tool is filtered by the caller's
 * bindings).
 */
async function seed(request: APIRequestContext): Promise<Fixture> {
	await cleanup(request);
	const projectId = await createProject(
		request,
		`${PROJECT_PREFIX}PROJECT_${RUN_ID}`,
	);
	const agent = await createMockChatAgent(
		request,
		projectId,
		`${PROJECT_PREFIX}BOT_${RUN_ID}`,
	);
	// rag_mode is chat-only and is not part of the create payload: without this
	// PATCH the agent searches a base only on an explicit rag_search call, so an
	// ordinary question would come back without sources.
	await updateProjectAgent(request, projectId, agent.id, { rag_mode: "auto" });

	await addProjectAgentMemory(
		request,
		projectId,
		agent.id,
		`The staging deploy key is ${MEMORY_NEEDLE}.`,
	);

	const kb = await createKnowledgeBase(request, {
		name: `${KB_PREFIX}${RUN_ID}`,
	});
	const documentId = await uploadKnowledgeDocument(
		request,
		kb.id,
		"release-train.txt",
		"Interstorm PRO release train notes.\n\n" +
			`The freeze window is recorded under ${RAG_NEEDLE} and applies to every service.\n`,
	);
	expect(await waitForKnowledgeDocumentReady(request, kb.id, documentId)).toBe(
		"ready",
	);
	await setAgentKnowledgeBindings(request, projectId, agent.id, [kb.id]);

	const connection = await createSqlConnection(request, {
		name: `${PROJECT_PREFIX}SQL_${RUN_ID}`,
	});
	await setAgentSqlBindings(request, agent.id, [connection.id], projectId);

	return { projectId, agent };
}

test.describe("A project dialog end to end", () => {
	let fixture: Fixture;

	test.beforeEach(async ({ request, page }) => {
		await authRequest(request);
		fixture = await seed(request);
		await signIn(page);
	});

	test.afterEach(async ({ request }) => {
		await cleanup(request);
	});

	test("The agent answers from its memory, then cites the bound document", async ({
		page,
	}) => {
		await page.goto(conversationsUrl(fixture.projectId));
		await expect(page.getByText("No dialogs yet")).toBeVisible();

		await selectAgent(page, fixture.agent.name);
		await sendMessage(
			page,
			`What is the staging deploy key? [[interstorm-echo-context:${MEMORY_NEEDLE}]]`,
		);

		// The turn's reply is the part of the prompt that carries the memory:
		// the agent loop put the saved memory into the system prompt, so the
		// mock echoes exactly that section back.
		await expect(lastReply(page)).toContainText("What you remember", {
			timeout: 60_000,
		});
		await expect(lastReply(page)).toContainText(MEMORY_NEEDLE);
		await expect(page).toHaveURL(
			new RegExp(`/projects/${fixture.projectId}/conversations/[0-9a-f-]{36}$`),
		);

		// Same dialog, next turn: a question the ingested document answers. In
		// auto mode the loop searches the agent's bound bases first and hands the
		// passages to the model, which is what the reply and the Sources block
		// below both come from.
		await sendMessage(
			page,
			`When is the freeze window? [[interstorm-echo-context:${RAG_NEEDLE}]]`,
		);

		await expect(lastReply(page)).toContainText(RAG_NEEDLE, {
			timeout: 60_000,
		});
		// The Sources block and the [1] marker: the citation, not just the text.
		// The title is pluralised ("Source (1)" / "Sources (2)"), and how many
		// fragments the search returns is the retriever's call, not this spec's.
		// Both are read off the last bubble: the earlier turn's reply can cite
		// sources of its own, and the echoed section names [1] twice (the
		// passage's caption and the passage itself).
		const reply = lastReply(page);
		await expect(reply.getByText(/^Sources? \(\d+\)$/)).toBeVisible();
		await expect(
			reply.getByRole("button", { name: "Source 1" }).first(),
		).toBeVisible();
	});

	test("The knowledge-base switch shows the saved mode and persists a change", async ({
		page,
	}) => {
		await page.goto(
			`/projects/${fixture.projectId}/agents/${fixture.agent.id}`,
		);
		const answer = page.getByRole("switch", {
			name: "Answer from the knowledge base",
		});
		// seed() set rag_mode=auto through the API; the switch on the Overview
		// tab is the only place a person can see or change it.
		await expect(answer).toBeChecked();

		await answer.click();
		const save = page.getByRole("button", { name: "Save changes" });
		await expect(save).toBeEnabled();
		await save.click();
		// A clean form disables the button again once the PATCH lands. The budget
		// stays under Playwright's own 30 s test timeout so a hung request fails
		// on this assertion rather than on the test.
		await expect(save).toBeDisabled({ timeout: 15_000 });

		await page.reload();
		await expect(
			page.getByRole("switch", { name: "Answer from the knowledge base" }),
		).not.toBeChecked();
	});

	test("The agent is offered the SQL toolset", async ({ page, request }) => {
		const conversationId = await createProjectChatDialog(
			request,
			fixture.projectId,
			fixture.agent.id,
			"Which tools were you offered? [[interstorm-echo-tools]]",
		);
		await waitForConversationTerminal(
			request,
			`/projects/${fixture.projectId}/conversations/${conversationId}`,
		);

		const events = await listConversationEvents(
			request,
			fixture.projectId,
			conversationId,
		);
		const reply = conversationReplyText(events);
		// mock-llm lists the tool names it was offered; sql_query is the tool a
		// "how many tasks closed last week" question rides on.
		expect(reply).toContain("sql_query");

		// The same reply is what the dialog page renders.
		await page.goto(conversationsUrl(fixture.projectId));
		await page
			.getByRole("link", { name: new RegExp(escapeRegExp("Which tools")) })
			.click();
		await expect(lastReply(page)).toContainText("sql_query", {
			timeout: 30_000,
		});
	});

	test("The sandbox pill stays visible on a fresh composer", async ({
		page,
		request,
	}) => {
		// The pill must never disappear unexplained. It used to be disabled here
		// because a second agent left the picker on its "Select an agent…"
		// placeholder; the composer now names a default agent itself, so what is
		// left to prove is that the control is there, off, and usable for a chat
		// agent (see agent-picker.tsx's defaultAgentId).
		await createMockChatAgent(
			request,
			fixture.projectId,
			`${PROJECT_PREFIX}BOT2_${RUN_ID}`,
		);
		await page.goto(conversationsUrl(fixture.projectId));

		const sandbox = page.getByRole("button", { name: "Sandbox" });
		await expect(sandbox).toBeVisible();
		// Off by default: a simple dialog must not pay for a sandbox.
		await expect(sandbox).toHaveAttribute("aria-pressed", "false");
		// The default agent is one of this project's chat agents, so escalating
		// is available without any manual pick.
		await expect(sandbox).toBeEnabled();

		// Picking the other agent explicitly changes nothing about the pill.
		await selectAgent(page, fixture.agent.name);
		await expect(sandbox).toBeEnabled();
	});

	test("A sandbox dialog escalates to the sandbox twin", async ({
		page,
		request,
	}) => {
		const conversationId = await createProjectChatDialog(
			request,
			fixture.projectId,
			fixture.agent.id,
			"Run the release-notes render script in the sandbox.",
			{ codeInterpreter: true },
		);

		// The escalation is stamped on the conversation when the first
		// sandboxed turn starts, before the container is pulled.
		await expect
			.poll(
				async () =>
					(
						await getProjectConversation(
							request,
							fixture.projectId,
							conversationId,
						)
					).escalated_agent_id ?? null,
				{ timeout: 60_000, intervals: [500, 1_000] },
			)
			.not.toBeNull();

		await page.goto(conversationsUrl(fixture.projectId));
		const row = page.getByRole("link", {
			name: /Run the release-notes render script in the sandbox/,
		});
		await expect(row).toBeVisible();
		await expect(row.getByText("in sandbox")).toBeVisible();
	});
});
