// spec: features/projects/skill-catalog.feature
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
	cleanupProjectsByPrefix,
	cleanupSkillPackagesByPrefix,
	createProject,
	createProjectAgent,
	newRunId,
	type SeededAgent,
	type SeededSkillPackage,
	signIn,
	uploadSkillPackage,
} from "../helpers/e2e-api";

const PROJECT_PREFIX = "E2E_SKILL_CATALOG_";
// A skill name may only hold lowercase letters, digits and hyphens — it
// becomes a directory name in the sandbox.
const SKILL_PREFIX = "e2e-catalog-";
const RUN_ID = newRunId();
const SKILL_SUFFIX = RUN_ID.toLowerCase();

const MANIFEST = `---
name: ${SKILL_PREFIX}${SKILL_SUFFIX}
description: E2E catalog skill
version: 1.0.0
---

# E2E catalog skill

Build the report with scripts/build.py.
`;

interface Fixture {
	projectId: string;
	agent: SeededAgent;
	pkg: SeededSkillPackage;
}

async function cleanup(request: APIRequestContext) {
	await cleanupProjectsByPrefix(request, PROJECT_PREFIX);
	await cleanupSkillPackagesByPrefix(request, SKILL_PREFIX);
}

async function seed(request: APIRequestContext): Promise<Fixture> {
	const projectId = await createProject(
		request,
		`${PROJECT_PREFIX}PROJECT_${RUN_ID}`,
	);
	const agent = await createProjectAgent(
		request,
		projectId,
		`${PROJECT_PREFIX}BOT_${RUN_ID}`,
	);
	const pkg = await uploadSkillPackage(request, [
		{ path: "SKILL.md", content: MANIFEST },
		{ path: "scripts/build.py", content: "print('report')\n" },
	]);
	return { projectId, agent, pkg };
}

const agentUrl = (fixture: Fixture) =>
	`${BASE_URL}/projects/${fixture.projectId}/agents/${fixture.agent.id}`;

async function openSkillsTab(page: Page, fixture: Fixture) {
	await signIn(page);
	await page.goto(agentUrl(fixture));
	await page.getByRole("tab", { name: "Skills" }).click();
	await expect(page.getByText("Skill catalog", { exact: true })).toBeVisible();
}

// The catalog block is the <div class="space-y-2"> that holds the "Skill
// catalog" heading: heading block -> section. Scoping to it separates the
// catalog's checkboxes from the attached skills' switches.
const catalogSection = (page: Page) =>
	page.getByText("Skill catalog", { exact: true }).locator("..").locator("..");

const catalogRow = (page: Page, name: string) =>
	catalogSection(page).locator("div.rounded-lg").filter({ hasText: name });

/** Attaches the catalog entry through its checkbox and waits for the row. */
async function attachFromCatalog(page: Page, name: string) {
	await catalogRow(page, name).getByRole("checkbox").click();
	// Scoped by name: the tab also lists the bundled system skills, each with
	// its own (disabled) switch.
	const toggle = page.getByRole("switch", { name });
	await expect(toggle).toHaveCount(1);
	await expect(toggle).toHaveAttribute("aria-checked", "true");
}

/** Opens the delete dialog from the catalog row and confirms it. */
async function deleteFromCatalog(page: Page, name: string) {
	await catalogRow(page, name)
		.getByRole("button", { name: "Delete from catalog" })
		.click();
	const dialog = page.getByRole("dialog", {
		name: /Delete .* from the catalog/,
	});
	await expect(dialog).toBeVisible();
	await dialog.getByRole("button", { name: "Delete skill" }).click();
}

const skillUrl = (fixture: Fixture) =>
	`${API_URL}/skill-packages/${fixture.pkg.id}`;

// ===========================================================================
// Rule: Attaching a catalog skill to an agent
// ===========================================================================

test.describe("Attaching a catalog skill to an agent", () => {
	let fixture: Fixture;

	test.beforeEach(async ({ request, page }) => {
		await cleanup(request);
		fixture = await seed(request);
		await openSkillsTab(page, fixture);
	});

	test.afterEach(async ({ request }) => {
		await cleanup(request);
	});

	test("The catalog lists the skill with its metadata", async ({ page }) => {
		const row = catalogRow(page, fixture.pkg.name);
		await expect(row).toBeVisible();
		await expect(row.getByText("v1.0.0")).toBeVisible();
		await expect(row.getByText("Uploaded", { exact: true })).toBeVisible();
		await expect(row.getByText(/2 files .* updated/)).toBeVisible();
		// usage is shown only once somebody attaches the skill.
		await expect(row.getByText(/Attached to/)).toHaveCount(0);
		// Refresh re-imports a Git skill; an upload has nothing to re-fetch.
		await expect(
			row.getByRole("button", { name: "Refresh from Git" }),
		).toHaveCount(0);
	});

	test("Checking the catalog checkbox attaches the skill", async ({ page }) => {
		await attachFromCatalog(page, fixture.pkg.name);

		await expect(
			catalogRow(page, fixture.pkg.name).getByRole("checkbox"),
		).toBeChecked();
		await expect(page.getByText("1 skill attached")).toBeVisible();
		await expect(
			catalogRow(page, fixture.pkg.name).getByText("Attached to 1 agent"),
		).toBeVisible();
	});

	test("The attach toggle disables the skill without detaching it", async ({
		page,
	}) => {
		await attachFromCatalog(page, fixture.pkg.name);
		const toggle = page.getByRole("switch", { name: fixture.pkg.name });

		const patch = page.waitForRequest(
			(req) => req.method() === "PATCH" && /\/skills\//.test(req.url()),
		);
		await toggle.click();

		expect((await patch).postDataJSON()).toEqual({ is_enabled: false });
		await expect(toggle).toHaveAttribute("aria-checked", "false");
		// A toggle is not a detach: the catalog checkbox stays checked.
		await expect(
			catalogRow(page, fixture.pkg.name).getByRole("checkbox"),
		).toBeChecked();
	});

	test("The preview opens the file tree and the manifest", async ({ page }) => {
		await catalogRow(page, fixture.pkg.name)
			.getByRole("button", { name: "Preview files" })
			.click();

		const dialog = page.getByRole("dialog");
		await expect(dialog.getByText("Files (2)")).toBeVisible();
		await expect(dialog.getByText("scripts/build.py")).toBeVisible();
		await expect(dialog.locator("pre")).toContainText(
			`name: ${fixture.pkg.name}`,
		);
		await expect(dialog.locator("pre")).toContainText(
			"Build the report with scripts/build.py.",
		);
	});
});

// ===========================================================================
// Rule: Deleting a catalog skill
// ===========================================================================

test.describe("Deleting a catalog skill", () => {
	let fixture: Fixture;

	test.beforeEach(async ({ request, page }) => {
		await cleanup(request);
		fixture = await seed(request);
		await openSkillsTab(page, fixture);
	});

	test.afterEach(async ({ request }) => {
		await cleanup(request);
	});

	test("An attached skill is refused until the detach is confirmed", async ({
		page,
		request,
	}) => {
		await attachFromCatalog(page, fixture.pkg.name);

		// The guard the dialog's confirmation satisfies.
		await authRequest(request);
		const refused = await request.delete(skillUrl(fixture));
		expect(refused.status()).toBe(409);
		expect((await refused.json()).error_code).toBe("SKILL_PACKAGE_IN_USE");

		await deleteFromCatalog(page, fixture.pkg.name);

		await expect(
			catalogSection(page).getByText(fixture.pkg.name, { exact: true }),
		).toHaveCount(0);
		// The agent keeps the manifest text; only the package's files are gone.
		const toggle = page.getByRole("switch", { name: fixture.pkg.name });
		await expect(toggle).toHaveCount(1);
		await expect(toggle).toHaveAttribute("aria-checked", "true");
	});

	test("An unattached skill deletes after one confirmation", async ({
		page,
	}) => {
		await deleteFromCatalog(page, fixture.pkg.name);

		await expect(
			catalogSection(page).getByText(fixture.pkg.name, { exact: true }),
		).toHaveCount(0);
		await expect(
			page.getByRole("switch", { name: fixture.pkg.name }),
		).toHaveCount(0);
		await expect(page.getByText("0 skills attached")).toBeVisible();
	});
});
