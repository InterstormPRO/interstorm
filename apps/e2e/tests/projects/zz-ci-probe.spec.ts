// Throwaway probe: does the Code Interpreter ("Sandbox") composer control
// actually render for a chat dialog? Run with:
//   npx playwright test tests/projects/zz-ci-probe.spec.ts --project=chromium
import { expect, test } from "@playwright/test";
import {
	BASE_URL,
	cleanupProjectsByPrefix,
	createMockChatAgent,
	createProject,
	createProjectChatDialog,
	newRunId,
	signIn,
} from "../helpers/e2e-api";

const PREFIX = "E2E_CI_PROBE_";
const RUN = newRunId();

async function dumpButtons(page: import("@playwright/test").Page, label: string) {
	const rows = await page.getByRole("button").evaluateAll((els) =>
		els.map((el) => ({
			text: (el.textContent ?? "").trim().slice(0, 40),
			label: el.getAttribute("aria-label"),
			pressed: el.getAttribute("aria-pressed"),
			title: el.getAttribute("title"),
			visible: !!(el as HTMLElement).offsetParent,
		})),
	);
	console.log(`${label} BUTTONS: ${JSON.stringify(rows, null, 1)}`);
}

test("probe: code interpreter control", async ({ page, request }) => {
	await cleanupProjectsByPrefix(request, PREFIX);
	const projectId = await createProject(request, `${PREFIX}${RUN}`);
	const agent = await createMockChatAgent(
		request,
		projectId,
		`${PREFIX}BOT_${RUN}`,
	);
	console.log(`PROJECT ${projectId} AGENT ${agent.id} ${JSON.stringify(agent)}`);

	await signIn(page);

	// 1. The blank "new dialog" composer.
	await page.goto(`${BASE_URL}/projects/${projectId}/conversations`);
	await expect(
		page.getByRole("textbox", { name: "Message input" }),
	).toBeVisible();
	await page.waitForTimeout(1500);
	await dumpButtons(page, "NEW");

	// 1b. The same composer in a project with two agents: nothing is
	// auto-selected, so whatever depends on the picked agent disappears.
	await createMockChatAgent(request, projectId, `${PREFIX}BOT2_${RUN}`);
	await page.goto(`${BASE_URL}/projects/${projectId}/conversations`);
	await page.waitForTimeout(2500);
	await dumpButtons(page, "NEW-TWO-AGENTS");

	// 2. An existing dialog.
	const conversationId = await createProjectChatDialog(
		request,
		projectId,
		agent.id,
		"hello [[interstorm-echo-tools]]",
	);
	await page.goto(
		`${BASE_URL}/projects/${projectId}/conversations/${conversationId}`,
	);
	await page.waitForTimeout(2500);
	await dumpButtons(page, "EXISTING");

	await cleanupProjectsByPrefix(request, PREFIX);
});
