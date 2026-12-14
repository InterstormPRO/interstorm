// ТЗ 10.1, journey 4: a schedule fires, the automation dispatches an AI agent,
// and the agent's answer lands in the project.
//
// Written against the behaviour as it is, not as the ТЗ phrases it: the
// conversation the engine starts is *not* a dialog. trigger_ai_agent's task-less
// path goes through agent.TriggerDirectMessage, which creates the conversation
// with trigger_type "automation_message" and no chat channel — so it shows up in
// the "Runs" tab (with the "Automation" trigger label), while the "Dialogs" tab
// only ever lists source_channel='chat'. The run itself — one per firing — is
// the automation's own history, listed on the automation, and its action step
// carries the conversation id it started.
//
// The run also never reaches "completed" for a chat agent: the walk pauses at
// trigger_ai_agent until the conversation finishes, and a chat turn ends
// "paused" so the dialog can be resumed. That is what this spec waits on — the
// step being applied (its conversation exists and answers) rather than the run
// closing.
//
// The scheduler ticks once a minute (worker.cronSchedulerInterval) and a freshly
// activated cron node has never fired, so the assertions allow two ticks.

import { type APIRequestContext, expect, test } from "@playwright/test";
import {
	activateAutomation,
	addAutomationEdge,
	addAutomationNode,
	authRequest,
	BASE_URL,
	cleanupProjectsByPrefix,
	conversationReplyText,
	createAutomation,
	createMockChatAgent,
	createProject,
	listAutomationRunSteps,
	listAutomationRuns,
	listConversationEvents,
	listProjectConversations,
	newRunId,
	type SeededAgent,
	type SeededAutomationRun,
	type SeededAutomationRunStep,
	signIn,
} from "../helpers/e2e-api";

test.skip(
	({ isMobile }) => isMobile,
	"Conversations use a mobile master/detail layout; desktop only",
);

const PROJECT_PREFIX = "E2E_JOURNEY_AUTOMATION_";
const RUN_ID = newRunId();
// cronSchedulerInterval is one minute; two ticks leave room for a tick that
// starts just before the graph is activated.
const CRON_WAIT = 150_000;

const conversationsUrl = (projectId: string) =>
	`${BASE_URL}/projects/${projectId}/conversations`;

interface Fixture {
	projectId: string;
	agent: SeededAgent;
	automationId: string;
	actionNodeId: string;
	instruction: string;
}

async function cleanup(request: APIRequestContext): Promise<void> {
	await cleanupProjectsByPrefix(request, PROJECT_PREFIX);
}

/**
 * A project with a mock-backed chat agent and an active "every minute → tell
 * the agent to write the release notes" graph. The agent is a chat agent on
 * purpose: its turns run in the backend, so the automation's conversation gets
 * a real answer without an environment or a provider key.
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
	expect(agent.memberId, "a project agent owns a project_members row").toBeTruthy();

	const automationId = await createAutomation(
		request,
		projectId,
		`${PROJECT_PREFIX}AUTOMATION_${RUN_ID}`,
	);
	// A task-less trigger may only reach call_api or trigger_ai_agent — nothing
	// else has a task to act on.
	const trigger = await addAutomationNode(request, projectId, automationId, {
		kind: "trigger",
		type: "cron",
		config: { cron_expression: "* * * * *" },
	});
	const instruction = `Draft the release notes for run ${RUN_ID}. [[interstorm-echo-context:${RUN_ID}]]`;
	const action = await addAutomationNode(request, projectId, automationId, {
		kind: "action",
		type: "trigger_ai_agent",
		config: { member_id: agent.memberId, message: instruction },
	});
	await addAutomationEdge(
		request,
		projectId,
		automationId,
		trigger.id,
		action.id,
	);
	await activateAutomation(request, projectId, automationId);

	return {
		projectId,
		agent,
		automationId,
		actionNodeId: action.id,
		instruction,
	};
}

/** The conversation id the trigger_ai_agent step reported, once there is one. */
function conversationIdFromStep(
	step: SeededAutomationRunStep,
): string | null {
	const output = step.output_snapshot as
		| { conversation_id?: string }
		| null
		| undefined;
	return output?.conversation_id ?? null;
}

async function waitForDispatch(
	request: APIRequestContext,
	fixture: Fixture,
): Promise<{ run: SeededAutomationRun; conversationId: string }> {
	let dispatch: { run: SeededAutomationRun; conversationId: string } | null =
		null;
	await expect
		.poll(
			async () => {
				const runs = await listAutomationRuns(
					request,
					fixture.projectId,
					fixture.automationId,
				);
				for (const run of runs) {
					const steps = await listAutomationRunSteps(
						request,
						fixture.projectId,
						fixture.automationId,
						run.id,
					);
					const step = steps.find((s) => s.node_id === fixture.actionNodeId);
					const conversationId = step ? conversationIdFromStep(step) : null;
					if (conversationId) {
						dispatch = { run, conversationId };
						return true;
					}
				}
				return false;
			},
			{ timeout: CRON_WAIT, intervals: [2_000, 5_000] },
		)
		.toBe(true);
	if (dispatch === null) {
		throw new Error("the cron run never dispatched an agent conversation");
	}
	return dispatch;
}

test.describe("A cron automation dispatching an AI agent", () => {
	// Waiting out a cron tick is the point of this spec, and Playwright's
	// default per-test budget (30s) is shorter than one tick.
	test.setTimeout(CRON_WAIT + 90_000);

	let fixture: Fixture;

	test.beforeEach(async ({ request }) => {
		await authRequest(request);
		fixture = await seed(request);
	});

	test.afterEach(async ({ request }) => {
		await cleanup(request);
	});

	test("The schedule starts a conversation whose agent answers", async ({
		request,
	}) => {
		const { conversationId } = await waitForDispatch(request, fixture);

		// The reply is the real agent loop's output: the instruction the
		// automation sent is in the prompt mock-llm echoes back.
		await expect
			.poll(
				async () => {
					const events = await listConversationEvents(
						request,
						fixture.projectId,
						conversationId,
					);
					return conversationReplyText(events);
				},
				{ timeout: 90_000, intervals: [1_000, 2_000] },
			)
			.toContain(RUN_ID);

		// The conversation is a run, not a dialog: trigger_type says so, and it
		// is listed where runs are.
		const conversations = await listProjectConversations(
			request,
			fixture.projectId,
		);
		const started = conversations.find((c) => c.id === conversationId);
		expect(started?.trigger_type).toBe("automation_message");
		expect(started?.agent_id).toBe(fixture.agent.id);
	});

	test("The conversation appears in the Runs tab as an automation", async ({
		page,
		request,
	}) => {
		const { conversationId } = await waitForDispatch(request, fixture);
		// The Runs list is what this asserts, so the listing must already
		// include the automation's conversation.
		await expect
			.poll(
				async () =>
					(await listProjectConversations(request, fixture.projectId)).some(
						(c) => c.id === conversationId,
					),
				{ timeout: 30_000, intervals: [500, 1_000] },
			)
			.toBe(true);

		await signIn(page);
		await page.goto(conversationsUrl(fixture.projectId));
		// Dialogs is the default tab and this conversation is not one.
		await expect(page.getByText("No dialogs yet")).toBeVisible();

		await page
			.getByRole("group", { name: "Conversation list" })
			.getByRole("button", { name: "Runs", exact: true })
			.click();

		const row = page.getByRole("link", {
			name: new RegExp(escapeRegExp(fixture.agent.name)),
		});
		await expect(row).toBeVisible();
		await expect(row.getByText("Automation", { exact: true })).toBeVisible();

		await row.click();
		await expect(page).toHaveURL(new RegExp(conversationId));
		await expect(
			page.locator('[data-role="assistant"]').last(),
		).toContainText(RUN_ID, { timeout: 30_000 });
	});
});

function escapeRegExp(text: string): string {
	return text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}
