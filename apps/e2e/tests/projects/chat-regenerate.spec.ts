// seed: tests/seed.spec.ts
//
// "Regenerate" — replaying a dialog's last turn (see services/api's
// RegenerateConversation and agent-runner's regenerate flag).
//
// The turn is driven by the fake ACP bridge, exactly as chat-artifacts.spec.ts
// drives one, because that is what makes the two properties testable at all:
//   - the conversation is verifiably "running" while the bridge holds the turn,
//     so "you cannot regenerate an answer that has not ended" is not a race;
//   - the replayed turn really reaches the runner, so the runner's own rule —
//     write no second user_message for a regenerate — is what the transcript
//     ends up proving. The superseded answer stays in the table and disappears
//     from the feed, which is the read-side filter the API applies.
// The sandbox is not involved: nothing here depends on Code Interpreter.

import {
	type APIRequestContext,
	expect,
	type Page,
	test,
} from "@playwright/test";
import {
	API_URL,
	authRequest,
	BASE_URL,
	type ChatConversationEvent,
	cleanupGlobalAgentsByPrefix,
	cleanupGlobalConversationsByAgentPrefix,
	cleanupProjectsByPrefix,
	createGlobalAgent,
	createGlobalChatDialog,
	createProject,
	createProjectAgent,
	listConversationEvents,
	listGlobalConversationEvents,
	MOCK_LLM_BASE_URL,
	newRunId,
	signIn,
	startProjectChat,
	waitForConversationTerminal,
} from "../helpers/e2e-api";
import { FakeBridge } from "../helpers/fake-bridge";
import { errorCode } from "../helpers/iam";

test.skip(
	({ isMobile }) => isMobile,
	"Dialogs use a mobile master/detail layout; desktop only",
);

const PROJECT_PREFIX = "E2E_REGEN_";
const GLOBAL_AGENT_PREFIX = "E2E_REGEN_GLOBAL_";
const RUN_ID = newRunId();

const QUESTION = "Write me the quarterly summary.";
const FIRST_ANSWER = `The first answer, about to be replaced. ${RUN_ID}`;
const SECOND_ANSWER = `The regenerated answer. ${RUN_ID}`;

function userBubbles(page: Page) {
	return page.locator('[data-role="user"]');
}

/** The questions a transcript still shows, oldest first. A replay must leave
 *  this list untouched: the boundary hides answers, never the question. */
function userTexts(events: ChatConversationEvent[]): string[] {
	return events
		.filter((event) => event.event_type === "user_message")
		.map((event) => event.payload?.content?.text ?? "");
}

function countType(events: ChatConversationEvent[], eventType: string): number {
	return events.filter((event) => event.event_type === eventType).length;
}

/** POSTs the project-scope replay of a dialog's last turn. */
function regenerateProject(
	request: APIRequestContext,
	projectId: string,
	conversationId: string,
) {
	return request.post(
		`${API_URL}/projects/${projectId}/conversations/${conversationId}/regenerate`,
	);
}

const conversationPath = (projectId: string, conversationId: string) =>
	`/projects/${projectId}/conversations/${conversationId}`;

test.describe("Replaying a dialog's last turn", () => {
	test.setTimeout(180_000);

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

	/**
	 * Plays one turn the way the real local daemon does (apps/acp-bridge's
	 * runner.go): the question is recorded from the dispatched turn's own
	 * display_message, and is NOT recorded when the dispatch marks itself a
	 * replay — carrying that flag to the bridge is the runner half of
	 * regenerate's contract, so the transcript, not the model, decides whether a
	 * second copy of the question exists.
	 */
	async function runTurn(
		request: APIRequestContext,
		conversationId: string,
		answer: string,
	) {
		const dispatched = await bridge.next("start_turn", conversationId);
		if (dispatched.regenerate !== true) {
			bridge.sendEvent(
				conversationId,
				projectId,
				"user_message",
				"user",
				String(dispatched.display_message ?? ""),
			);
		}
		bridge.sendEvent(
			conversationId,
			projectId,
			"agent_message_chunk",
			"agent",
			answer,
		);
		bridge.reportTurnStatus(conversationId, "finished");
		await waitForConversationTerminal(
			request,
			conversationPath(projectId, conversationId),
		);
		return dispatched;
	}

	test("A replay replaces the answer, not the question", async ({
		page,
		request,
	}) => {
		const { id } = await startProjectChat(
			request,
			projectId,
			agentId,
			QUESTION,
		);
		const first = await runTurn(request, id, FIRST_ANSWER);
		expect(first.regenerate, "an ordinary turn is not a replay").not.toBe(true);
		expect(first.display_message).toBe(QUESTION);

		const response = await regenerateProject(request, projectId, id);
		expect(response.status(), await response.text()).toBe(200);

		// The runner asks the bridge for the same turn again, and tells it so.
		const replay = await runTurn(request, id, SECOND_ANSWER);
		expect(replay.regenerate, "the replay must be marked as one").toBe(true);
		expect(replay.display_message).toBe(QUESTION);

		// One question, one boundary, and the replaced answer is out of the feed.
		const events = await listConversationEvents(request, projectId, id);
		expect(userTexts(events)).toEqual([QUESTION]);
		expect(countType(events, "turn_restarted")).toBe(1);
		expect(
			events.some((event) =>
				(event.payload?.content?.text ?? "").includes(FIRST_ANSWER),
			),
			"the superseded answer must not be listed",
		).toBe(false);

		await page.goto(`${BASE_URL}/projects/${projectId}/conversations/${id}`);
		await expect(userBubbles(page)).toHaveCount(1);
		await expect(page.getByText(SECOND_ANSWER)).toBeVisible();
		await expect(page.getByText(FIRST_ANSWER)).toHaveCount(0);
	});

	test("The thread's regenerate button replays the turn", async ({
		page,
		request,
	}) => {
		const { id } = await startProjectChat(
			request,
			projectId,
			agentId,
			QUESTION,
		);
		await runTurn(request, id, FIRST_ANSWER);

		await page.goto(`${BASE_URL}/projects/${projectId}/conversations/${id}`);
		await expect(page.getByText(FIRST_ANSWER)).toBeVisible();
		await expect(userBubbles(page)).toHaveCount(1);

		// The action sits on the newest answer, and only once it has ended.
		await page.getByRole("button", { name: "Regenerate", exact: true }).click();
		await runTurn(request, id, SECOND_ANSWER);

		await expect(userBubbles(page)).toHaveCount(1);
		await expect(page.getByText(SECOND_ANSWER)).toBeVisible();
		expect(
			userTexts(await listConversationEvents(request, projectId, id)),
		).toEqual([QUESTION]);
	});

	test("A turn still running cannot be replayed", async ({ page, request }) => {
		const { id } = await startProjectChat(
			request,
			projectId,
			agentId,
			QUESTION,
		);
		const dispatched = await bridge.next("start_turn", id);
		// The turn is held open mid-flight: record the question, as the daemon
		// does first, but no answer yet.
		bridge.sendEvent(
			id,
			projectId,
			"user_message",
			"user",
			String(dispatched.display_message ?? ""),
		);

		// Nothing to replay from yet, and the thread says so by not offering it.
		await page.goto(`${BASE_URL}/projects/${projectId}/conversations/${id}`);
		await expect(
			page.getByRole("button", { name: "Regenerate", exact: true }),
		).toHaveCount(0);

		// The bridge holds the turn open, so "running" here is a fact, not a race.
		const response = await regenerateProject(request, projectId, id);
		expect(response.status(), await response.text()).toBe(409);
		expect(await errorCode(response)).toBe(
			"AGENT_CONVERSATION_NOT_REGENERABLE",
		);

		// A refusal draws no boundary: the transcript is exactly what it was.
		const events = await listConversationEvents(request, projectId, id);
		expect(countType(events, "turn_restarted")).toBe(0);
		expect(userTexts(events)).toEqual([QUESTION]);

		bridge.sendEvent(
			id,
			projectId,
			"agent_message_chunk",
			"agent",
			FIRST_ANSWER,
		);
		bridge.reportTurnStatus(id, "finished");
		await waitForConversationTerminal(request, conversationPath(projectId, id));
	});

	test("A dialog that was never asked a question cannot be replayed", async ({
		request,
	}) => {
		// A draft: the conversation exists so files can be staged into it, but no
		// turn has run, so there is no user_message to replay.
		const created = await request.post(
			`${API_URL}/projects/${projectId}/chat/dialogs`,
			{ data: { agent_id: agentId, message: "", draft: true } },
		);
		expect(created.ok(), await created.text()).toBeTruthy();
		const conversationId = (await created.json()).data.id as string;

		const response = await regenerateProject(
			request,
			projectId,
			conversationId,
		);
		expect(response.status(), await response.text()).toBe(409);
		expect(await errorCode(response)).toBe(
			"AGENT_CONVERSATION_NOT_REGENERABLE",
		);
		expect(
			countType(
				await listConversationEvents(request, projectId, conversationId),
				"turn_restarted",
			),
		).toBe(0);
	});

	test("A workspace dialog replays through its own route", async ({
		request,
	}) => {
		// A workspace dialog has no ACP bridge to drive it, so its agent is a
		// backend chat agent pointed at mock-llm: the turn really runs, really
		// ends, and writes real events — which is all this scope needs.
		const agent = await createGlobalAgent(
			request,
			`${GLOBAL_AGENT_PREFIX}${RUN_ID}`,
			"chat",
			{
				llmProvider: "openai",
				llmModel: "mock",
				llmApiKey: "e2e-mock-llm",
				llmBaseURL: MOCK_LLM_BASE_URL,
			},
		);
		try {
			const conversationId = await createGlobalChatDialog(
				request,
				agent.id,
				QUESTION,
			);
			const dialogPath = `/agents/conversations/${conversationId}`;
			await waitForConversationTerminal(request, dialogPath);
			expect(
				userTexts(await listGlobalConversationEvents(request, conversationId)),
			).toEqual([QUESTION]);

			const response = await request.post(`${API_URL}${dialogPath}/regenerate`);
			expect(response.status(), await response.text()).toBe(200);

			// The boundary is written by the request itself, so it is already there…
			const events = await listGlobalConversationEvents(
				request,
				conversationId,
			);
			const marker = events.find(
				(event) => event.event_type === "turn_restarted",
			);
			expect(
				marker,
				"the replay must leave a turn_restarted boundary",
			).toBeTruthy();

			// …and the replayed turn has to end before the transcript can prove it
			// wrote no second question: wait for events past the boundary.
			await expect
				.poll(
					async () =>
						(await listGlobalConversationEvents(request, conversationId)).some(
							(event) => event.event_index > (marker?.event_index ?? -1),
						),
					{ message: "the replayed turn wrote nothing" },
				)
				.toBe(true);
			await waitForConversationTerminal(request, dialogPath);

			const replayed = await listGlobalConversationEvents(
				request,
				conversationId,
			);
			expect(userTexts(replayed)).toEqual([QUESTION]);
			expect(countType(replayed, "turn_restarted")).toBe(1);
		} finally {
			await cleanupGlobalConversationsByAgentPrefix(
				request,
				GLOBAL_AGENT_PREFIX,
			);
			await cleanupGlobalAgentsByPrefix(request, GLOBAL_AGENT_PREFIX);
		}
	});
});
