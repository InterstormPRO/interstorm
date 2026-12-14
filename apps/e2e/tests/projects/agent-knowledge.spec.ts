// spec: features/projects/agent-knowledge.feature
// seed: tests/seed.spec.ts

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
	cleanupKnowledgeBasesByPrefix,
	cleanupProjectsByPrefix,
	createKnowledgeBase,
	createProject,
	createProjectAgent,
	newRunId,
	type SeededAgent,
	type SeededKnowledgeBase,
	signIn,
} from "../helpers/e2e-api";

const PREFIX = "E2E_AGENT_KB_";
const RUN_ID = newRunId();

interface AgentFixture {
	projectId: string;
	agent: SeededAgent;
	base: SeededKnowledgeBase;
}

async function cleanup(request: APIRequestContext) {
	await cleanupProjectsByPrefix(request, PREFIX);
	await cleanupKnowledgeBasesByPrefix(request, PREFIX);
}

/**
 * One project with one agent and one base. `kind` decides whether the agent has
 * a Knowledge tab at all: ACP agents run their own tooling, so Interstorm PRO never
 * retrieves for them and the tab is hidden.
 */
async function seed(
	request: APIRequestContext,
	kind: "llm" | "acp",
): Promise<AgentFixture> {
	const projectId = await createProject(request, `${PREFIX}PROJECT_${RUN_ID}`);
	const agent = await createProjectAgent(
		request,
		projectId,
		`${PREFIX}BOT_${RUN_ID}`,
		kind,
	);
	const base = await createKnowledgeBase(request, {
		name: `${PREFIX}BASE_${RUN_ID}`,
	});
	return { projectId, agent, base };
}

const agentUrl = (fixture: AgentFixture) =>
	`${BASE_URL}/projects/${fixture.projectId}/agents/${fixture.agent.id}`;

async function openAgent(page: Page, fixture: AgentFixture) {
	await signIn(page);
	await page.goto(agentUrl(fixture));
}

// The binding row is a <label> wrapping the checkbox and the base's details, so
// anchoring on the base name is the most stable handle.
const bindingRow = (page: Page, name: string) =>
	page.locator("label").filter({ hasText: name });

const bindingsUrl = (fixture: AgentFixture) =>
	`${API_URL}/projects/${fixture.projectId}/agents/${fixture.agent.id}/kb-bindings`;

async function bindThroughApi(
	request: APIRequestContext,
	fixture: AgentFixture,
	kbIds: string[],
) {
	await authRequest(request);
	const response = await request.put(bindingsUrl(fixture), {
		data: { kb_ids: kbIds },
	});
	expect(response.ok()).toBeTruthy();
}

// ===========================================================================
// Rule: The Knowledge tab of an LLM agent
// ===========================================================================

test.describe("The Knowledge tab of an LLM agent", () => {
	let fixture: AgentFixture;

	test.beforeEach(async ({ request, page }) => {
		await cleanup(request);
		fixture = await seed(request, "llm");
		await openAgent(page, fixture);
	});

	test.afterEach(async ({ request }) => {
		await cleanup(request);
	});

	test("The tab lists the workspace bases", async ({ page }) => {
		await page.getByRole("tab", { name: "Knowledge" }).click();

		await expect(
			page.getByRole("heading", { name: "Knowledge and data" }),
		).toBeVisible();
		await expect(bindingRow(page, fixture.base.name)).toBeVisible();
		await expect(bindingRow(page, fixture.base.name)).toContainText(
			"0 documents",
		);
		await expect(
			bindingRow(page, fixture.base.name).getByRole("checkbox"),
		).not.toBeChecked();
		await expect(
			page.getByText(/An agent searches only the bases bound to it/),
		).toBeVisible();
	});

	test("An administrator gets a shortcut to the workspace library", async ({
		page,
	}) => {
		await page.getByRole("tab", { name: "Knowledge" }).click();

		const manage = page.getByRole("link", { name: "Manage knowledge bases" });
		await expect(manage).toBeVisible();
		await expect(manage).toHaveAttribute("href", /section=knowledge/);
	});

	test("Checking a base binds it to the agent", async ({ page }) => {
		await page.getByRole("tab", { name: "Knowledge" }).click();
		const checkbox = bindingRow(page, fixture.base.name).getByRole("checkbox");

		const put = page.waitForRequest(
			(req) => req.method() === "PUT" && req.url().endsWith("/kb-bindings"),
		);
		await checkbox.click();

		expect((await put).postDataJSON()).toEqual({
			kb_ids: [fixture.base.id],
		});
		await expect(checkbox).toBeChecked();
	});

	test("Unchecking the last base clears the agent's bindings", async ({
		page,
		request,
	}) => {
		await bindThroughApi(request, fixture, [fixture.base.id]);
		await page.reload();
		await page.getByRole("tab", { name: "Knowledge" }).click();

		const checkbox = bindingRow(page, fixture.base.name).getByRole("checkbox");
		await expect(checkbox).toBeChecked();

		const put = page.waitForRequest(
			(req) => req.method() === "PUT" && req.url().endsWith("/kb-bindings"),
		);
		await checkbox.click();

		expect((await put).postDataJSON()).toEqual({ kb_ids: [] });
		await expect(checkbox).not.toBeChecked();
	});
});

// ===========================================================================
// Rule: ACP agents have no knowledge tab
// ===========================================================================

test.describe("An ACP agent", () => {
	let fixture: AgentFixture;

	test.beforeEach(async ({ request, page }) => {
		await cleanup(request);
		fixture = await seed(request, "acp");
		await openAgent(page, fixture);
	});

	test.afterEach(async ({ request }) => {
		await cleanup(request);
	});

	test("The Knowledge tab is hidden for an ACP agent", async ({ page }) => {
		// The tab strip renders, so the missing tab below is a real absence.
		await expect(page.getByRole("tab", { name: "Overview" })).toBeVisible();
		await expect(page.getByRole("tab", { name: "Knowledge" })).toHaveCount(0);
	});
});
