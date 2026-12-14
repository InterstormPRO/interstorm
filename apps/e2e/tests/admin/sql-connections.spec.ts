// spec: features/admin/sql-connections.feature
// seed: tests/seed.spec.ts

import {
	type APIRequestContext,
	expect,
	type Page,
	test,
} from "@playwright/test";
import {
	authRequest,
	BASE_URL,
	cleanupProjectsByPrefix,
	cleanupSqlConnectionsByPrefix,
	createProject,
	createProjectAgent,
	createSqlConnection,
	listAgentSqlBindings,
	listSqlConnections,
	newRunId,
	type SeededAgent,
	type SeededSqlConnection,
	signIn,
} from "../helpers/e2e-api";

const PREFIX = "E2E_SQL_";
const RUN_ID = newRunId();
const SETTINGS_URL = `${BASE_URL}/admin/settings`;
const CONNECTIONS_URL = `${SETTINGS_URL}?section=connections`;

const baseName = (label: string) => `${PREFIX}${label}_${RUN_ID}`;

async function cleanup(request: APIRequestContext) {
	await cleanupProjectsByPrefix(request, PREFIX);
	await cleanupSqlConnectionsByPrefix(request, PREFIX);
}

// ─── Page helpers ───────────────────────────────────────────────────────────

async function openConnections(page: Page, request: APIRequestContext) {
	await authRequest(request);
	await signIn(page);
	await page.goto(CONNECTIONS_URL);
	await expect(
		page.getByRole("heading", { name: "Database connections" }),
	).toBeVisible();
}

const newConnectionButton = (page: Page) =>
	page.getByRole("button", { name: "New connection" });

const dialogFor = (page: Page, name: string) =>
	page.getByRole("dialog", { name });

// One connection's row in the section's list.
const rowFor = (page: Page, name: string) =>
	page.getByRole("listitem").filter({ hasText: name });

const nameField = (page: Page) => page.getByLabel("Name", { exact: true });
const engineField = (page: Page) => page.getByLabel("Engine", { exact: true });
const hostField = (page: Page) => page.getByLabel("Host", { exact: true });
const portField = (page: Page) => page.getByLabel("Port", { exact: true });
const databaseField = (page: Page) =>
	page.getByLabel("Database", { exact: true });
const userField = (page: Page) => page.getByLabel("User", { exact: true });
const passwordField = (page: Page) =>
	page.getByLabel("Password", { exact: true });

/** Fills every field the form insists on, leaving the port to its default. */
async function fillRequiredFields(page: Page, name: string) {
	await nameField(page).fill(name);
	await hostField(page).fill("db.internal");
	await databaseField(page).fill("reporting");
	await userField(page).fill("reader");
}

/** Serves one test-button answer so no socket is opened to a real server. */
async function stubTestResult(
	page: Page,
	result: { ok: boolean; latency_ms: number; error?: string },
	serverVersion = "",
) {
	await page.route("**/api/v1/sql-connections/*/test", async (route) => {
		if (route.request().method() !== "POST") {
			await route.continue();
			return;
		}
		await route.fulfill({
			status: 200,
			contentType: "application/json",
			body: JSON.stringify({
				success: true,
				data: { server_version: serverVersion, ...result },
			}),
		});
	});
}

// ===========================================================================
// Rule: The connections section lives in Workspace Settings
// ===========================================================================

test.describe("The connections section in Workspace Settings", () => {
	test.beforeEach(async ({ request }) => {
		await cleanup(request);
	});

	test.afterEach(async ({ request }) => {
		await cleanup(request);
	});

	test("The databases section is reachable from the Settings sidebar", async ({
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
		await expect(newConnectionButton(page)).toBeVisible();
	});

	test("A workspace with no connections shows an empty state", async ({
		page,
		request,
	}) => {
		await page.route("**/api/v1/sql-connections", async (route) => {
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

		await expect(page.getByText("No connections yet")).toBeVisible();
		await expect(
			page.getByText(/Add a database, then bind it to an agent/),
		).toBeVisible();
	});
});

// ===========================================================================
// Rule: Creating a connection
// ===========================================================================

test.describe("Creating a connection", () => {
	test.beforeEach(async ({ request }) => {
		await cleanup(request);
	});

	test.afterEach(async ({ request }) => {
		await cleanup(request);
	});

	test("The form has to be filled in before the connection can be created", async ({
		page,
		request,
	}) => {
		await openConnections(page, request);
		await newConnectionButton(page).click();

		const dialog = dialogFor(page, "New connection");
		await expect(dialog).toBeVisible();
		const create = dialog.getByRole("button", {
			name: "Create connection",
		});

		await expect(create).toBeDisabled();

		await nameField(page).fill(baseName("FORM"));
		await expect(create).toBeDisabled();

		// Everything but the user is filled in, so the form still refuses.
		await hostField(page).fill("db.internal");
		await databaseField(page).fill("reporting");
		await expect(create).toBeDisabled();

		await userField(page).fill("reader");
		await expect(create).toBeEnabled();
	});

	test("A port out of range is refused with an explanation", async ({
		page,
		request,
	}) => {
		await openConnections(page, request);
		await newConnectionButton(page).click();

		const dialog = dialogFor(page, "New connection");
		await fillRequiredFields(page, baseName("PORT"));
		await portField(page).fill("70000");

		await expect(
			dialog.getByText("The port must be between 1 and 65535."),
		).toBeVisible();
		await expect(
			dialog.getByRole("button", { name: "Create connection" }),
		).toBeDisabled();

		await portField(page).fill("");
		await expect(
			dialog.getByRole("button", { name: "Create connection" }),
		).toBeEnabled();
	});

	test("Read-only is shown ticked and cannot be switched off", async ({
		page,
		request,
	}) => {
		await openConnections(page, request);
		await newConnectionButton(page).click();

		const dialog = dialogFor(page, "New connection");
		const readOnly = dialog.getByRole("checkbox", { name: "Read-only" });

		await expect(readOnly).toBeChecked();
		await expect(readOnly).toBeDisabled();
	});

	test("Saving the form stores the connection and lists it", async ({
		page,
		request,
	}) => {
		const name = baseName("CREATE");
		await openConnections(page, request);
		await newConnectionButton(page).click();

		const dialog = dialogFor(page, "New connection");
		await nameField(page).fill(name);
		await engineField(page).selectOption("mysql");
		await hostField(page).fill("db.internal");
		await databaseField(page).fill("reporting");
		await userField(page).fill("reader");
		await passwordField(page).fill("s3cret");

		const posted = page.waitForRequest(
			(req) =>
				req.method() === "POST" &&
				new URL(req.url()).pathname === "/api/v1/sql-connections",
		);
		await dialog.getByRole("button", { name: "Create connection" }).click();

		// An empty port means the engine's own default, not "no port".
		expect((await posted).postDataJSON()).toMatchObject({
			name,
			engine: "mysql",
			host: "db.internal",
			port: 0,
			database: "reporting",
			username: "reader",
			tls_mode: "disable",
		});

		await expect(dialog).toBeHidden();
		const row = rowFor(page, name);
		await expect(row).toBeVisible();
		await expect(row.getByText("MySQL")).toBeVisible();
		await expect(row.getByText("Read-only")).toBeVisible();

		const stored = (await listSqlConnections(request)).find(
			(c) => c.name === name,
		);
		expect(stored?.engine).toBe("mysql");
		expect(stored?.port).toBe(3306);
		expect(stored?.has_password).toBe(true);
	});

	test("A name already taken is reported in the dialog", async ({
		page,
		request,
	}) => {
		const name = baseName("DUP");
		await createSqlConnection(request, { name });
		await openConnections(page, request);

		await newConnectionButton(page).click();
		const dialog = dialogFor(page, "New connection");
		await fillRequiredFields(page, name);
		await dialog.getByRole("button", { name: "Create connection" }).click();

		await expect(
			dialog.getByText("Another connection already uses this name."),
		).toBeVisible();
		await expect(dialog).toBeVisible();
	});
});

// ===========================================================================
// Rule: Testing and deleting a connection
// ===========================================================================

test.describe("Testing and deleting a connection", () => {
	let connection: SeededSqlConnection;

	test.beforeEach(async ({ request }) => {
		await cleanup(request);
		connection = await createSqlConnection(request, {
			name: baseName("ROW"),
		});
	});

	test.afterEach(async ({ request }) => {
		await cleanup(request);
	});

	test("A successful test shows the latency and the server version", async ({
		page,
		request,
	}) => {
		await stubTestResult(
			page,
			{ ok: true, latency_ms: 42 },
			"PostgreSQL 16.3",
		);
		await openConnections(page, request);

		const row = rowFor(page, connection.name);
		await expect(row).toContainText("127.0.0.1:5432");
		await row.getByRole("button", { name: "Test" }).click();

		await expect(
			row.getByText("Connected in 42 ms · PostgreSQL 16.3"),
		).toBeVisible();
	});

	test("A refused test shows the database's own message", async ({
		page,
		request,
	}) => {
		await stubTestResult(page, {
			ok: false,
			latency_ms: 5,
			error: "connection refused",
		});
		await openConnections(page, request);

		const row = rowFor(page, connection.name);
		await row.getByRole("button", { name: "Test" }).click();

		await expect(
			row.getByText("Connection failed: connection refused"),
		).toBeVisible();
	});

	test("Deleting a connection removes it from the list", async ({
		page,
		request,
	}) => {
		await openConnections(page, request);

		const row = rowFor(page, connection.name);
		await row
			.getByRole("button", { name: "Delete connection" })
			.click();

		const dialog = dialogFor(page, "Delete connection");
		await expect(dialog).toBeVisible();
		await expect(dialog).toContainText(connection.name);

		const deleted = page.waitForResponse(
			(res) =>
				res.request().method() === "DELETE" &&
				res.url().endsWith(`/sql-connections/${connection.id}`),
		);
		await dialog
			.getByRole("button", { name: "Delete connection" })
			.click();

		expect((await deleted).status()).toBe(204);
		await expect(row).toBeHidden();
		// The section refetches on its own; the API is the proof it is gone.
		await expect
			.poll(async () =>
				(await listSqlConnections(request)).some(
					(c) => c.id === connection.id,
				),
			)
			.toBe(false);
	});
});

// ===========================================================================
// Rule: An agent is bound to a connection on its Knowledge tab
// ===========================================================================

test.describe("Binding a connection to an agent", () => {
	let projectId: string;
	let agent: SeededAgent;
	let connection: SeededSqlConnection;

	test.beforeEach(async ({ request }) => {
		await cleanup(request);
		projectId = await createProject(request, `${PREFIX}PROJECT_${RUN_ID}`);
		agent = await createProjectAgent(
			request,
			projectId,
			`${PREFIX}BOT_${RUN_ID}`,
		);
		connection = await createSqlConnection(request, {
			name: baseName("BIND"),
		});
	});

	test.afterEach(async ({ request }) => {
		await cleanup(request);
	});

	test("The Databases block sits under the knowledge bases", async ({
		page,
	}) => {
		await signIn(page);
		await page.goto(`${BASE_URL}/projects/${projectId}/agents/${agent.id}`);
		await page.getByRole("tab", { name: "Knowledge" }).click();

		await expect(
			page.getByRole("heading", { name: "Databases" }),
		).toBeVisible();
		const manage = page.getByRole("link", { name: "Manage connections" });
		await expect(manage).toBeVisible();
		await expect(manage).toHaveAttribute("href", /section=connections/);
	});

	test("Checking a connection binds it to the agent", async ({
		page,
		request,
	}) => {
		await signIn(page);
		await page.goto(`${BASE_URL}/projects/${projectId}/agents/${agent.id}`);
		await page.getByRole("tab", { name: "Knowledge" }).click();

		// The row is a <label> wrapping the checkbox and the connection's
		// details, so anchoring on the name is the most stable handle.
		const row = page.locator("label").filter({ hasText: connection.name });
		const checkbox = row.getByRole("checkbox");
		await expect(checkbox).not.toBeChecked();

		const put = page.waitForRequest(
			(req) => req.method() === "PUT" && req.url().endsWith("/sql-bindings"),
		);
		await checkbox.click();

		expect((await put).postDataJSON()).toEqual({
			connection_ids: [connection.id],
		});
		await expect(checkbox).toBeChecked();

		const bindings = await listAgentSqlBindings(request, agent.id, projectId);
		expect(bindings.map((b) => b.connection_id)).toEqual([connection.id]);
	});

	test("An agent bound through the API shows the connection ticked", async ({
		page,
		request,
	}) => {
		await authRequest(request);
		const bound = await request.put(
			`${BASE_URL}/api/v1/projects/${projectId}/agents/${agent.id}/sql-bindings`,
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
