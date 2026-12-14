// spec: features/admin/onec-connections.feature
// seed: tests/seed.spec.ts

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
	cleanupOnecConnectionsByPrefix,
	cleanupProjectsByPrefix,
	createOnecConnection,
	createProject,
	createProjectAgent,
	listAgentOnecBindings,
	listOnecConnections,
	newRunId,
	type SeededAgent,
	type SeededOnecConnection,
	signIn,
} from "../helpers/e2e-api";

const PREFIX = "E2E_ONEC_";
const RUN_ID = newRunId();
const SETTINGS_URL = `${BASE_URL}/admin/settings`;
const CONNECTIONS_URL = `${SETTINGS_URL}?section=connections`;
const PUBLICATION_URL = "http://1c.internal/accounting/odata/standard.odata";

const baseName = (label: string) => `${PREFIX}${label}_${RUN_ID}`;

async function cleanup(request: APIRequestContext) {
	await cleanupProjectsByPrefix(request, PREFIX);
	await cleanupOnecConnectionsByPrefix(request, PREFIX);
}

// ─── Page helpers ───────────────────────────────────────────────────────────

async function openConnections(page: Page, request: APIRequestContext) {
	await authRequest(request);
	await signIn(page);
	await page.goto(CONNECTIONS_URL);
	await expect(
		page.getByRole("heading", { name: "1C publications (OData)" }),
	).toBeVisible();
}

const newConnectionButton = (page: Page) =>
	page.getByRole("button", { name: "New 1C connection" });

const dialogFor = (page: Page, name: string) =>
	page.getByRole("dialog", { name });

// One publication's row in the section's list.
const rowFor = (page: Page, name: string) =>
	page.getByRole("listitem").filter({ hasText: name });

const createButton = (dialog: Locator) =>
	dialog.getByRole("button", { name: "Create 1C connection" });

const nameField = (dialog: Locator) =>
	dialog.getByLabel("Name", { exact: true });
const urlField = (dialog: Locator) =>
	dialog.getByLabel("Publication URL", { exact: true });
const infobaseField = (dialog: Locator) =>
	dialog.getByLabel("Infobase", { exact: true });
const userField = (dialog: Locator) =>
	dialog.getByLabel("User", { exact: true });
const passwordField = (dialog: Locator) =>
	dialog.getByLabel("Password", { exact: true });

/** Everything the form insists on and the API validates. */
async function fillRequiredFields(dialog: Locator, name: string) {
	await nameField(dialog).fill(name);
	await urlField(dialog).fill(PUBLICATION_URL);
	await userField(dialog).fill("reader");
}

/** Serves one test-button answer, so nothing is sent to a real 1C. */
async function stubTestResult(
	page: Page,
	result: {
		ok: boolean;
		latency_ms: number;
		entity_count?: number;
		entities?: string[];
		error?: string;
	},
) {
	await page.route("**/api/v1/onec-connections/*/test", async (route) => {
		if (route.request().method() !== "POST") {
			await route.continue();
			return;
		}
		await route.fulfill({
			status: 200,
			contentType: "application/json",
			body: JSON.stringify({
				success: true,
				data: { entity_count: 0, entities: [], ...result },
			}),
		});
	});
}

// ===========================================================================
// Rule: The 1C section lives in Workspace Settings
// ===========================================================================

test.describe("The 1C section in Workspace Settings", () => {
	test.beforeEach(async ({ request }) => {
		await cleanup(request);
	});

	test.afterEach(async ({ request }) => {
		await cleanup(request);
	});

	test("The 1C publications block sits under the database connections", async ({
		page,
		request,
	}) => {
		await authRequest(request);
		await signIn(page);
		await page.goto(SETTINGS_URL);

		await page
			.getByRole("navigation", { name: "Workspace Settings" })
			.getByRole("link", { name: "Databases" })
			.click();

		await expect(page).toHaveURL(/section=connections/);
		await expect(
			page.getByRole("heading", { name: "Database connections" }),
		).toBeVisible();
		await expect(
			page.getByRole("heading", { name: "1C publications (OData)" }),
		).toBeVisible();
		await expect(newConnectionButton(page)).toBeVisible();
	});

	test("A workspace with no 1C connections shows an empty state", async ({
		page,
		request,
	}) => {
		await page.route("**/api/v1/onec-connections", async (route) => {
			if (route.request().method() !== "GET") {
				await route.continue();
				return;
			}
			await route.fulfill({
				status: 200,
				contentType: "application/json",
				body: JSON.stringify({ success: true, data: { items: [] } }),
			});
		});

		await openConnections(page, request);

		await expect(page.getByText("No 1C publications yet")).toBeVisible();
		await expect(
			page.getByText(/Publish the infobase with OData/),
		).toBeVisible();
	});
});

// ===========================================================================
// Rule: Creating a 1C connection
// ===========================================================================

test.describe("Creating a 1C connection", () => {
	test.beforeEach(async ({ request }) => {
		await cleanup(request);
	});

	test.afterEach(async ({ request }) => {
		await cleanup(request);
	});

	test("The form has to be filled in before the publication can be created", async ({
		page,
		request,
	}) => {
		await openConnections(page, request);
		await newConnectionButton(page).click();

		const dialog = dialogFor(page, "New 1C connection");
		await expect(dialog).toBeVisible();
		await expect(createButton(dialog)).toBeDisabled();

		await nameField(dialog).fill(baseName("FORM"));
		await expect(createButton(dialog)).toBeDisabled();

		// An infobase label is optional; the URL and the user are not.
		await urlField(dialog).fill(PUBLICATION_URL);
		await expect(createButton(dialog)).toBeDisabled();

		await userField(dialog).fill("reader");
		await expect(createButton(dialog)).toBeEnabled();
	});

	test("A URL that is not http(s) is refused with an explanation", async ({
		page,
		request,
	}) => {
		await openConnections(page, request);
		await newConnectionButton(page).click();

		const dialog = dialogFor(page, "New 1C connection");
		await nameField(dialog).fill(baseName("URL"));
		await urlField(dialog).fill("not-a-url");
		await userField(dialog).fill("reader");

		await expect(
			dialog.getByText(
				"The URL must start with http:// or https:// and name a host.",
			),
		).toBeVisible();
		await expect(createButton(dialog)).toBeDisabled();

		await urlField(dialog).fill(PUBLICATION_URL);
		await expect(createButton(dialog)).toBeEnabled();
	});

	test("Read-only is shown ticked and cannot be switched off", async ({
		page,
		request,
	}) => {
		await openConnections(page, request);
		await newConnectionButton(page).click();

		const dialog = dialogFor(page, "New 1C connection");
		const readOnly = dialog.getByRole("checkbox", { name: "Read-only" });

		await expect(readOnly).toBeChecked();
		await expect(readOnly).toBeDisabled();
	});

	test("Saving the form stores the publication and lists it", async ({
		page,
		request,
	}) => {
		const name = baseName("CREATE");
		await openConnections(page, request);
		await newConnectionButton(page).click();

		const dialog = dialogFor(page, "New 1C connection");
		await nameField(dialog).fill(name);
		await urlField(dialog).fill(PUBLICATION_URL);
		await infobaseField(dialog).fill("Accounting 3.0");
		await userField(dialog).fill("reader");
		await passwordField(dialog).fill("s3cret");

		const posted = page.waitForRequest(
			(req) =>
				req.method() === "POST" &&
				new URL(req.url()).pathname === "/api/v1/onec-connections",
		);
		await createButton(dialog).click();

		expect((await posted).postDataJSON()).toMatchObject({
			name,
			url: PUBLICATION_URL,
			database: "Accounting 3.0",
			username: "reader",
			password: "s3cret",
		});

		await expect(dialog).toBeHidden();
		const row = rowFor(page, name);
		await expect(row).toBeVisible();
		await expect(row.getByText(PUBLICATION_URL)).toBeVisible();
		await expect(row.getByText("OData", { exact: true })).toBeVisible();
		await expect(row.getByText("Read-only")).toBeVisible();

		const stored = (await listOnecConnections(request)).find(
			(c) => c.name === name,
		);
		expect(stored?.url).toBe(PUBLICATION_URL);
		expect(stored?.database).toBe("Accounting 3.0");
		expect(stored?.has_password).toBe(true);
		expect(stored?.read_only).toBe(true);
	});

	test("A name already taken is reported in the dialog", async ({
		page,
		request,
	}) => {
		const name = baseName("DUP");
		await createOnecConnection(request, { name });
		await openConnections(page, request);

		await newConnectionButton(page).click();
		const dialog = dialogFor(page, "New 1C connection");
		await fillRequiredFields(dialog, name);
		await createButton(dialog).click();

		await expect(
			dialog.getByText("Another connection already uses this name."),
		).toBeVisible();
		await expect(dialog).toBeVisible();
	});
});

// ===========================================================================
// Rule: Testing and deleting a publication
// ===========================================================================

test.describe("Testing and deleting a publication", () => {
	let connection: SeededOnecConnection;

	test.beforeEach(async ({ request }) => {
		await cleanup(request);
		connection = await createOnecConnection(request, {
			name: baseName("ROW"),
		});
	});

	test.afterEach(async ({ request }) => {
		await cleanup(request);
	});

	test("A successful test names the entity sets 1C answered with", async ({
		page,
		request,
	}) => {
		await stubTestResult(page, {
			ok: true,
			latency_ms: 42,
			entity_count: 4,
			entities: [
				"Catalog_Номенклатура",
				"Document_ЗаказКлиента",
				"Catalog_Склады",
				"Constant_ВалютаУчета",
			],
		});
		await openConnections(page, request);

		const row = rowFor(page, connection.name);
		await expect(row).toContainText(connection.url);
		await row.getByRole("button", { name: "Test" }).click();

		await expect(
			row.getByText(
				/1C answered in 42 ms: 4 entities, e\.g\. Catalog_Номенклатура/,
			),
		).toBeVisible();
	});

	test("A refused test shows 1C's own message", async ({ page, request }) => {
		await stubTestResult(page, {
			ok: false,
			latency_ms: 5,
			error: "401 Unauthorized",
		});
		await openConnections(page, request);

		const row = rowFor(page, connection.name);
		await row.getByRole("button", { name: "Test" }).click();

		await expect(
			row.getByText("1C did not answer: 401 Unauthorized"),
		).toBeVisible();
	});

	test("Deleting a publication removes it from the list", async ({
		page,
		request,
	}) => {
		await openConnections(page, request);

		const row = rowFor(page, connection.name);
		await row.getByRole("button", { name: "Delete 1C connection" }).click();

		const dialog = dialogFor(page, "Delete 1C connection");
		await expect(dialog).toBeVisible();
		await expect(dialog).toContainText(connection.name);

		const deleted = page.waitForResponse(
			(res) =>
				res.request().method() === "DELETE" &&
				res.url().endsWith(`/onec-connections/${connection.id}`),
		);
		await dialog.getByRole("button", { name: "Delete 1C connection" }).click();

		expect((await deleted).status()).toBe(204);
		await expect(row).toBeHidden();
		// The section refetches on its own; the API is the proof it is gone.
		await expect
			.poll(async () =>
				(await listOnecConnections(request)).some(
					(c) => c.id === connection.id,
				),
			)
			.toBe(false);
	});
});

// ===========================================================================
// Rule: An agent is bound to a publication on its Knowledge tab
// ===========================================================================

test.describe("Binding a publication to an agent", () => {
	let projectId: string;
	let agent: SeededAgent;
	let connection: SeededOnecConnection;

	test.beforeEach(async ({ request }) => {
		await cleanup(request);
		projectId = await createProject(request, `${PREFIX}PROJECT_${RUN_ID}`);
		agent = await createProjectAgent(
			request,
			projectId,
			`${PREFIX}BOT_${RUN_ID}`,
		);
		connection = await createOnecConnection(request, {
			name: baseName("BIND"),
		});
	});

	test.afterEach(async ({ request }) => {
		await cleanup(request);
	});

	test("The 1C block sits under the databases", async ({ page }) => {
		await signIn(page);
		await page.goto(`${BASE_URL}/projects/${projectId}/agents/${agent.id}`);
		await page.getByRole("tab", { name: "Knowledge" }).click();

		await expect(
			page.getByRole("heading", { name: "1C publications" }),
		).toBeVisible();
		const manage = page.getByRole("link", { name: "Manage 1C connections" });
		await expect(manage).toBeVisible();
		await expect(manage).toHaveAttribute("href", /section=connections/);
	});

	test("Checking a publication binds it to the agent", async ({
		page,
		request,
	}) => {
		await signIn(page);
		await page.goto(`${BASE_URL}/projects/${projectId}/agents/${agent.id}`);
		await page.getByRole("tab", { name: "Knowledge" }).click();

		// The row is a <label> wrapping the checkbox and the publication's
		// details, so anchoring on the name is the most stable handle.
		const row = page.locator("label").filter({ hasText: connection.name });
		const checkbox = row.getByRole("checkbox");
		await expect(checkbox).not.toBeChecked();

		const put = page.waitForRequest(
			(req) => req.method() === "PUT" && req.url().endsWith("/onec-bindings"),
		);
		await checkbox.click();

		expect((await put).postDataJSON()).toEqual({
			connection_ids: [connection.id],
		});
		await expect(checkbox).toBeChecked();

		const bindings = await listAgentOnecBindings(request, agent.id, projectId);
		expect(bindings.map((b) => b.connection_id)).toEqual([connection.id]);
	});

	test("An agent bound through the API shows the publication ticked", async ({
		page,
		request,
	}) => {
		await authRequest(request);
		const bound = await request.put(
			`${BASE_URL}/api/v1/projects/${projectId}/agents/${agent.id}/onec-bindings`,
			{ data: { connection_ids: [connection.id] } },
		);
		expect(bound.ok()).toBeTruthy();

		await signIn(page);
		await page.goto(`${BASE_URL}/projects/${projectId}/agents/${agent.id}`);
		await page.getByRole("tab", { name: "Knowledge" }).click();

		await expect(
			page
				.locator("label")
				.filter({ hasText: connection.name })
				.getByRole("checkbox"),
		).toBeChecked();
	});
});
