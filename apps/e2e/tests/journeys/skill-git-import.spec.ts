// ТЗ 10.1, journey 5: a multi-file skill imported from Git, then attached.
//
// The dialog the catalog's "From Git" button opens really imports: the API
// downloads the repository archive at the given ref, keeps the files under the
// given path and validates SKILL.md at the result's root. In the e2e stack
// SKILL_IMPORT_ARCHIVE_MIRROR points the download at mock-git, which serves
// apps/e2e/fixtures/skill-git as a real gzipped tarball — so the whole path
// (host allowlist, tar reading, root stripping, path filtering) runs here
// without touching a public host. Production leaves that variable unset.
//
// The sandbox leg of the journey (a turn reading the skill's own files) is
// projects/chat-journey.spec.ts's escalation test: the e2e stack ships no
// agent-server image, so what the platform can be held to here is that every
// file of the package arrives in the catalog and reaches the agent's skills.

import {
	type APIRequestContext,
	expect,
	type Locator,
	type Page,
	test,
} from "@playwright/test";
import {
	authRequest,
	BASE_URL,
	cleanupProjectsByPrefix,
	cleanupSkillPackagesByPrefix,
	createProject,
	createProjectAgent,
	importSkillPackageFromGit,
	listAgentSkills,
	newRunId,
	type SeededAgent,
	SKILL_GIT_FILES,
	SKILL_GIT_PATH,
	SKILL_GIT_REF,
	SKILL_GIT_REPOSITORY_URL,
	signIn,
} from "../helpers/e2e-api";

const PROJECT_PREFIX = "E2E_JOURNEY_GIT_";
// The fixture's SKILL.md names the skill "release-notes"; the catalog upserts by
// name, so re-importing the same fixture updates the same row instead of
// stacking copies.
const SKILL_NAME = "release-notes";
const RUN_ID = newRunId();

async function cleanup(request: APIRequestContext): Promise<void> {
	await cleanupProjectsByPrefix(request, PROJECT_PREFIX);
	await cleanupSkillPackagesByPrefix(request, SKILL_NAME);
}

const agentUrl = (projectId: string, agent: SeededAgent) =>
	`${BASE_URL}/projects/${projectId}/agents/${agent.id}`;

async function openSkillsTab(
	page: Page,
	projectId: string,
	agent: SeededAgent,
): Promise<void> {
	await signIn(page);
	await page.goto(agentUrl(projectId, agent));
	await page.getByRole("tab", { name: "Skills" }).click();
	await expect(page.getByText("Skill catalog", { exact: true })).toBeVisible();
}

// The catalog block is the <div class="space-y-2"> holding the "Skill catalog"
// heading; scoping to it keeps the catalog's checkboxes apart from the attached
// skills' switches above.
const catalogSection = (page: Page) =>
	page.getByText("Skill catalog", { exact: true }).locator("..").locator("..");

const catalogRow = (page: Page, name: string): Locator =>
	catalogSection(page).locator("div.rounded-lg").filter({ hasText: name });

/** Fills and submits the "From Git" dialog with the fixture repository. */
async function importFromGitDialog(page: Page): Promise<void> {
	await page.getByRole("button", { name: "From Git" }).click();
	const dialog = page.getByRole("dialog", { name: "Import a skill from Git" });
	await expect(dialog).toBeVisible();
	await dialog
		.getByPlaceholder("https://github.com/org/skills")
		.fill(SKILL_GIT_REPOSITORY_URL);
	await dialog.getByPlaceholder("skills/pdf-report").fill(SKILL_GIT_PATH);
	await dialog.getByPlaceholder("main").fill(SKILL_GIT_REF);
	await dialog.getByRole("button", { name: "Import", exact: true }).click();
	await expect(dialog).toBeHidden();
}

test.describe("A skill imported from Git", () => {
	let projectId: string;
	let agent: SeededAgent;

	test.beforeEach(async ({ request }) => {
		await authRequest(request);
		await cleanup(request);
		projectId = await createProject(
			request,
			`${PROJECT_PREFIX}PROJECT_${RUN_ID}`,
		);
		// llm, not chat: a chat agent lists the catalog but cannot mount a
		// multi-file skill (the catalog says so next to the row).
		agent = await createProjectAgent(
			request,
			projectId,
			`${PROJECT_PREFIX}BOT_${RUN_ID}`,
		);
	});

	test.afterEach(async ({ request }) => {
		await cleanup(request);
	});

	test("Importing a repository brings every file the skill references", async ({
		page,
	}) => {
		await openSkillsTab(page, projectId, agent);
		await importFromGitDialog(page);

		const row = catalogRow(page, SKILL_NAME);
		await expect(row).toBeVisible({ timeout: 30_000 });
		await expect(row.getByText("Git", { exact: true })).toBeVisible();
		await expect(row.getByText(/3 files .* updated/)).toBeVisible();

		// "Preview files" opens the package: the file list the sandbox would
		// receive, plus SKILL.md verbatim.
		await row.getByRole("button", { name: "Preview files" }).click();
		const detail = page.getByRole("dialog", { name: new RegExp(SKILL_NAME) });
		await expect(detail).toBeVisible();
		await expect(detail.getByText("Files (3)")).toBeVisible();
		for (const path of SKILL_GIT_FILES) {
			// Each path shows twice: in the file list and as the heading of the
			// file the dialog opened on.
			await expect(
				detail.getByText(path, { exact: true }).first(),
			).toBeVisible();
		}
		await expect(detail.locator("pre")).toContainText(
			"Fixture marker: MARKER-E2E-RELEASE-NOTES.",
		);
		// A Git-sourced package can be re-fetched; an upload cannot.
		await expect(
			detail.getByRole("button", { name: "Refresh from Git" }),
		).toBeVisible();
	});

	test("The imported skill attaches to an agent", async ({ page, request }) => {
		const pkg = await importSkillPackageFromGit(request);
		expect(pkg.source).toBe("git");
		expect(pkg.fileCount).toBe(SKILL_GIT_FILES.length);

		await openSkillsTab(page, projectId, agent);
		const row = catalogRow(page, SKILL_NAME);
		await expect(row).toBeVisible();

		await row.getByRole("checkbox").click();
		const toggle = page.getByRole("switch", { name: SKILL_NAME });
		await expect(toggle).toHaveCount(1);
		await expect(toggle).toHaveAttribute("aria-checked", "true");

		// The switch is one POST away from the agent's own skill rows, and the
		// package_id on that row is what makes the files reach the sandbox.
		await expect
			.poll(
				async () =>
					(await listAgentSkills(request, projectId, agent.id)).some(
						(skill) => skill.package_id === pkg.id,
					),
				{ timeout: 15_000, intervals: [500, 1_000] },
			)
			.toBe(true);
		await expect(row.getByText(/Attached to 1 agent/)).toBeVisible();
	});
});
