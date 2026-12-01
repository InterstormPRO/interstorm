// spec: features/projects/docauto-studio.feature
// seed: tests/seed.spec.ts
//
// The Studio is where a template is marked up: every field gets a place in the
// file, and publishing is refused until it has one.
//
// Two branches. A JSON form needs no binary: the structure is uploaded as JSON,
// the tree in the middle pane is the template, and a click binds the active
// field to a path. A Word form is uploaded as the real file (the small fixture in
// fixtures/docauto), its paragraphs and table cells become the outline on the
// left, and marking a block writes the placeholder into the OOXML. Both run the
// whole route: create a form, mark it up, publish, and read the result back from
// the API.
//
// The third case is the same Word form marked up by the system: it reads the
// labels the template already prints and fills in only what is unambiguous.
// The last case is the way in — the forms list and the editor's own action, both
// of which land on the Studio rather than on a field list.
//
// The editor also has to create a form, which no other case does: a form saved
// with its template goes out as multipart, and only a browser builds that body.

import { readFileSync } from "node:fs";
import path from "node:path";

import {
	type APIRequestContext,
	expect,
	type Page,
	test,
} from "@playwright/test";
import { ensureLoginForm } from "../helpers/e2e-api";

const BASE_URL = process.env.E2E_BASE_URL ?? "http://localhost";
const USERNAME = process.env.E2E_USERNAME ?? "admin";
const PASSWORD = process.env.E2E_PASSWORD ?? "e2e-admin-password";
const PROJECT_PREFIX = "E2E_DOCAUTO_STUDIO_";
const RUN_ID = Date.now().toString(36).slice(-5).toUpperCase();

/** A purchase order: a title, two labelled paragraphs and a two-row table. */
const DOCX_TEMPLATE = readFileSync(
	path.resolve(__dirname, "../../fixtures/docauto/purchase-order.docx"),
);

const TEMPLATE = {
	contract: { number: "", date: "" },
	items: [{ name: "", price: "" }],
};

/** The purchase order's fields, named the way the form's owner names them. */
const DOCX_FIELDS = [
	{ key: "contract_number", label: "Contract number", type: "text" },
	{ key: "contract_date", label: "Contract date", type: "date" },
	{ key: "item_name", label: "Item name", type: "text", repeat: "items" },
	{ key: "item_qty", label: "Item quantity", type: "number", repeat: "items" },
	{ key: "item_price", label: "Item price", type: "number", repeat: "items" },
];

interface CreatedForm {
	id: string;
	name: string;
}

async function signIn(request: APIRequestContext): Promise<void> {
	const resp = await request.post(`${BASE_URL}/api/v1/auth/login`, {
		data: { username: USERNAME, password: PASSWORD, rememberMe: false },
	});
	expect(resp.ok()).toBeTruthy();
}

async function cleanup(request: APIRequestContext): Promise<void> {
	await signIn(request);
	const all: Array<{ id: string; name: string }> = [];
	let page = 1;
	while (true) {
		const resp = await request.get(
			`${BASE_URL}/api/v1/projects?page=${page}&page_size=100`,
		);
		if (!resp.ok()) break;
		const body = await resp.json();
		const items: Array<{ id: string; name: string }> = body?.data?.items ?? [];
		if (items.length === 0) break;
		all.push(...items);
		const counts = body.data as {
			page: number;
			page_size: number;
			total: number;
		};
		if (counts.page * counts.page_size >= counts.total) break;
		page++;
	}
	await Promise.all(
		all
			.filter((project) => project.name.startsWith(PROJECT_PREFIX))
			.map((project) =>
				request.delete(`${BASE_URL}/api/v1/projects/${project.id}`),
			),
	);
}

async function createProject(
	request: APIRequestContext,
	name: string,
): Promise<string> {
	const resp = await request.post(`${BASE_URL}/api/v1/projects`, {
		data: { name },
	});
	expect(resp.ok()).toBeTruthy();
	const body = await resp.json();
	return body.data.id as string;
}

async function createJsonForm(
	request: APIRequestContext,
	projectId: string,
	name: string,
	fields: Array<{ key: string; label: string }>,
): Promise<CreatedForm> {
	const resp = await request.post(
		`${BASE_URL}/api/v1/projects/${projectId}/docauto/forms`,
		{
			data: {
				name,
				description: "",
				output_format: "json",
				fields: fields.map((field) => ({ ...field, type: "text" })),
				rules: [],
				json_template: TEMPLATE,
			},
		},
	);
	expect(resp.ok()).toBeTruthy();
	const body = await resp.json();
	return { id: body.data.id as string, name: body.data.name as string };
}

/**
 * A Word form: the fields exist up front (they come from the template's blanks),
 * the template has no placeholders yet, and the table's data row is the "items"
 * group's row — exactly the state a user reaches after creating the form.
 */
async function createDocxForm(
	request: APIRequestContext,
	projectId: string,
	name: string,
	fields: Array<Record<string, unknown>> = DOCX_FIELDS,
): Promise<CreatedForm> {
	const resp = await request.post(
		`${BASE_URL}/api/v1/projects/${projectId}/docauto/forms`,
		{
			multipart: {
				payload: JSON.stringify({
					name,
					description: "",
					output_format: "docx",
					fields,
					rules: [],
				}),
				template: {
					name: "purchase-order.docx",
					mimeType:
						"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
					buffer: DOCX_TEMPLATE,
				},
			},
		},
	);
	expect(resp.ok()).toBeTruthy();
	const body = await resp.json();
	return { id: body.data.id as string, name: body.data.name as string };
}

/**
 * Selects a block in the outline, then writes the field's placeholder there.
 *
 * Placing is a request that ends in a re-render of the map (the template is
 * re-rendered to PDF on every read), and the panel is disabled while it is in
 * flight — so the next step waits for the placed counter, not for the button.
 */
async function placeOnBlock(
	page: Page,
	blockText: string,
	fieldLabel: string,
	placedCount: number,
): Promise<void> {
	await page.getByRole("button", { name: new RegExp(blockText) }).click();
	await page
		.getByRole("button", { name: new RegExp(`^${fieldLabel}`) })
		.click();
	await page.getByRole("button", { name: "Mark the whole block" }).click();
	await expect(
		page.getByText(`${placedCount} of 5 placed`).first(),
	).toBeVisible({ timeout: 20_000 });
}

async function signInToStudio(page: Page): Promise<void> {
	await page.goto(`${BASE_URL}/`);
	await ensureLoginForm(page);
	await page.getByRole("textbox", { name: "Username" }).fill(USERNAME);
	await page.getByRole("textbox", { name: "Password" }).fill(PASSWORD);
	await page.getByRole("button", { name: "Sign in" }).click();
	await expect(
		page.getByRole("heading", { name: /Good (morning|afternoon|evening)/i }),
	).toBeVisible();
}

test.describe("Docauto template Studio", () => {
	test.beforeEach(async ({ request, context }) => {
		await cleanup(request);
		await context.clearCookies();
		await context.clearPermissions();
	});

	test.afterEach(async ({ request }) => {
		await cleanup(request);
	});

	test("binds a field to a JSON path and publishes the form", async ({
		page,
		request,
	}) => {
		await signIn(request);
		const projectId = await createProject(
			request,
			`${PROJECT_PREFIX}${RUN_ID}`,
		);
		const form = await createJsonForm(request, projectId, "E2E contract", [
			{ key: "contract_number", label: "Contract number" },
			{ key: "item_name", label: "Item name" },
		]);

		await signInToStudio(page);
		await page.goto(
			`${BASE_URL}/projects/${projectId}/settings/forms/${form.id}`,
		);

		// The studio opens on the uploaded structure, with nothing bound yet.
		await expect(page.getByText("Template markup").first()).toBeVisible();
		await expect(page.getByText("Not ready:")).toBeVisible();
		await expect(
			page.getByText("not placed: contract_number, item_name"),
		).toBeVisible();
		await expect(page.getByRole("button", { name: "Publish" })).toBeDisabled();

		// Binding a scalar path places the field; the array path also makes it a
		// repeat, which is what the row badge in the tree shows.
		await page.getByRole("button", { name: /Contract number/ }).click();
		await page.getByRole("button", { name: /contract\.number/ }).click();
		await expect(page.getByText("not placed: item_name")).toBeVisible();

		await page.getByRole("button", { name: /Item name/ }).click();
		await page.getByRole("button", { name: /items\[\]\.name/ }).click();
		await expect(
			page.getByText("Every field is placed — the form can be published."),
		).toBeVisible();

		await page.getByRole("button", { name: "Publish" }).click();
		await expect(page.getByText(/Version 1 is published/)).toBeVisible();

		// The markup is on the form, not only in the page.
		const stored = await request.get(
			`${BASE_URL}/api/v1/projects/${projectId}/docauto/forms/${form.id}`,
		);
		expect(stored.ok()).toBeTruthy();
		const body = await stored.json();
		expect(body.data.status).toBe("published");
		const byKey = new Map<string, { path?: string; repeat?: string }>(
			body.data.fields.map(
				(field: { key: string; path?: string; repeat?: string }) => [
					field.key,
					field,
				],
			),
		);
		expect(byKey.get("contract_number")?.path).toBe("contract.number");
		expect(byKey.get("item_name")?.path).toBe("items[].name");
		expect(byKey.get("item_name")?.repeat).toBe("items");
	});

	test("refuses to publish while a field has no place", async ({
		page,
		request,
	}) => {
		await signIn(request);
		const projectId = await createProject(
			request,
			`${PROJECT_PREFIX}${RUN_ID}`,
		);
		const form = await createJsonForm(request, projectId, "E2E half marked", [
			{ key: "contract_number", label: "Contract number" },
		]);

		await signInToStudio(page);
		await page.goto(
			`${BASE_URL}/projects/${projectId}/settings/forms/${form.id}`,
		);

		// Nothing bound: the publish button says why it is off, and the API agrees.
		const publish = page.getByRole("button", { name: "Publish" });
		await expect(publish).toBeDisabled();
		await expect(publish).toHaveAttribute(
			"title",
			"Every field must be placed on the template, and a repeating row may only hold its own group's fields.",
		);

		const refused = await request.post(
			`${BASE_URL}/api/v1/projects/${projectId}/docauto/forms/${form.id}/publish`,
		);
		expect(refused.status()).toBe(422);
		const body = await refused.json();
		expect(body.error_code).toBe("DOCAUTO_TEMPLATE_NOT_MARKED");
	});

	test("writes placeholders into a Word template and publishes it", async ({
		page,
		request,
	}) => {
		// Every markup read re-renders the template to PDF, so five placements
		// cost more than the default budget.
		test.setTimeout(180_000);
		await signIn(request);
		const projectId = await createProject(
			request,
			`${PROJECT_PREFIX}${RUN_ID}`,
		);
		const form = await createDocxForm(request, projectId, "E2E purchase order");

		await signInToStudio(page);
		await page.goto(
			`${BASE_URL}/projects/${projectId}/settings/forms/${form.id}`,
		);

		// The uploaded file is the outline: nothing is placed yet.
		await expect(page.getByText("0 of 5 placed")).toBeVisible();
		await expect(
			page.getByText(
				"not placed: contract_number, contract_date, item_name, item_qty, item_price",
			),
		).toBeVisible();

		// A paragraph is marked by placing the field on the whole block; the
		// placeholder is what the tree shows afterwards.
		await placeOnBlock(page, "Номер: 000000", "Contract number", 1);
		// The outline shows the placeholder where the text used to be; the
		// field panel shows it too, hence the first match.
		await expect(
			page.getByText("{{contract_number}}", { exact: true }).first(),
		).toBeVisible();
		await placeOnBlock(page, "Дата: 00.00.0000", "Contract date", 2);
		await expect(
			page.getByText("{{contract_date}}", { exact: true }).first(),
		).toBeVisible();

		// The table's data row holds the group's three fields.
		await placeOnBlock(page, "Наименование товара", "Item name", 3);
		await placeOnBlock(page, "Количество товара", "Item quantity", 4);
		await placeOnBlock(page, "Цена товара", "Item price", 5);
		await expect(
			page.getByText("Every field is placed — the form can be published."),
		).toBeVisible();

		// Marked last: the markers wrap the row's first and last paragraph, so
		// they have to be written around the placeholders, not instead of them.
		// Placing a field clears the selection, so the row's cell is picked again;
		// the group name is already the field's, which is what the input shows.
		await page.getByRole("button", { name: /\{\{item_price\}\}/ }).click();
		await expect(page.getByPlaceholder("group name, e.g. items")).toHaveValue(
			"items",
		);
		await page.getByRole("button", { name: "Repeat this row" }).click();
		await expect(page.getByText("repeats items")).toBeVisible();

		await page.getByRole("button", { name: "Publish" }).click();
		await expect(page.getByText(/Version 1 is published/)).toBeVisible();

		// The placeholders and the repeat live in the file the filler will read.
		const markup = await request.get(
			`${BASE_URL}/api/v1/projects/${projectId}/docauto/forms/${form.id}/markup`,
		);
		expect(markup.ok()).toBeTruthy();
		const map = await markup.json();
		const text = (map.data.blocks as Array<{ text: string; repeat?: string }>)
			.map((block) => block.text)
			.join("\n");
		for (const token of [
			"{{contract_number}}",
			"{{contract_date}}",
			"{{item_name}}",
			"{{item_qty}}",
			"{{item_price}}",
		]) {
			expect(text).toContain(token);
		}
		expect(
			(map.data.blocks as Array<{ repeat?: string }>).some(
				(block) => block.repeat === "items",
			),
		).toBe(true);
	});

	test("marks up the places the template names itself", async ({
		page,
		request,
	}) => {
		test.setTimeout(180_000);
		await signIn(request);
		const projectId = await createProject(
			request,
			`${PROJECT_PREFIX}${RUN_ID}`,
		);
		// The labels are the words the file itself prints — "Номер: 000000",
		// "Дата: 00.00.0000" and the table's "Позиция" heading. "Примечание" is
		// nowhere in it, so the system must leave that one to the person.
		const form = await createDocxForm(request, projectId, "E2E auto markup", [
			{ key: "contract_number", label: "Номер", type: "text" },
			{ key: "contract_date", label: "Дата", type: "date" },
			{ key: "item_name", label: "Позиция", type: "text", repeat: "items" },
			{ key: "note", label: "Примечание", type: "text" },
		]);

		await signInToStudio(page);
		await page.goto(
			`${BASE_URL}/projects/${projectId}/settings/forms/${form.id}`,
		);
		// The counter is shown twice — in the header and in the field panel.
		await expect(page.getByText("0 of 4 placed").first()).toBeVisible();

		await page.getByRole("button", { name: "Automatically" }).click();
		const dialog = page.getByRole("dialog");
		await expect(
			dialog.getByText("Found 3 of 4, already marked: 0"),
		).toBeVisible();
		// The column rule points at the cell under the heading, and shows it.
		await expect(dialog.getByText("Наименование товара")).toBeVisible();
		await expect(dialog.getByText(/Not found:.*Примечание/)).toBeVisible();

		await dialog.getByRole("button", { name: "Apply (3)" }).click();
		// Applying re-reads the map, and reading it means rendering the template
		// to PDF again — so this waits for the counter, not for the dialog to go.
		await expect(page.getByText("3 of 4 placed").first()).toBeVisible({
			timeout: 20_000,
		});

		// The placeholders are in the file, and only for the fields it named.
		const markup = await request.get(
			`${BASE_URL}/api/v1/projects/${projectId}/docauto/forms/${form.id}/markup`,
		);
		expect(markup.ok()).toBeTruthy();
		const map = await markup.json();
		const text = (map.data.blocks as Array<{ text: string }>)
			.map((block) => block.text)
			.join("\n");
		expect(text).toContain("{{contract_number}}");
		expect(text).toContain("{{contract_date}}");
		expect(text).toContain("{{item_name}}");
		expect(text).not.toContain("{{note}}");
		expect(
			(map.data.blocks as Array<{ repeat?: string }>).some(
				(block) => block.repeat === "items",
			),
		).toBe(true);

		// Asking twice adds nothing: a field with a place keeps it.
		await page.getByRole("button", { name: "Automatically" }).click();
		await expect(
			dialog.getByText("Found 0 of 4, already marked: 3"),
		).toBeVisible();
		await expect(
			dialog.getByRole("button", { name: /Apply \(\d+\)/ }),
		).toBeDisabled();
	});

	test("both entry points hand over to the Studio", async ({
		page,
		request,
	}) => {
		test.setTimeout(180_000);
		await signIn(request);
		const projectId = await createProject(
			request,
			`${PROJECT_PREFIX}${RUN_ID}`,
		);
		const form = await createDocxForm(request, projectId, "E2E entry points");

		await signInToStudio(page);
		await page.goto(`${BASE_URL}/projects/${projectId}/settings#documents`);

		// The forms list links to the Studio by name, so the page is findable.
		const studio = new RegExp(`/settings/forms/${form.id}$`);
		await page.getByRole("link", { name: "Mark up" }).click();
		await expect(page).toHaveURL(studio);
		await expect(page.getByText("Template markup").first()).toBeVisible();

		// From the editor the way in saves first: a draft the user never stored
		// still gets its template marked up, and the hint no longer asks for
		// placeholders typed by hand.
		await page.goto(`${BASE_URL}/projects/${projectId}/settings#documents`);
		await page.getByRole("button", { name: "Open form" }).click();
		const editor = page.getByRole("dialog");
		await expect(
			editor.getByText("You don't have to type placeholders by hand"),
		).toBeVisible();
		await editor.getByRole("button", { name: "Mark up the template" }).click();
		await expect(page).toHaveURL(studio);
	});

	// Creating a form is the one docauto write the browser sends as multipart, so
	// it is the one route the API-level cases above never exercise: the payload
	// has to arrive as a form field next to the template file, or the server
	// answers that the payload part is empty and no Word form can be made.
	test("creates a Word form with its template from the editor", async ({
		page,
		request,
	}) => {
		test.setTimeout(180_000);
		await signIn(request);
		const projectId = await createProject(
			request,
			`${PROJECT_PREFIX}${RUN_ID}`,
		);

		await signInToStudio(page);
		await page.goto(`${BASE_URL}/projects/${projectId}/settings#documents`);
		await page.getByRole("button", { name: "Create a form" }).click();
		const editor = page.getByRole("dialog");
		await editor
			.getByPlaceholder("For example: Handover act")
			.fill("E2E editor form");
		await editor.locator("#docauto-form-template").setInputFiles({
			name: "purchase-order.docx",
			mimeType:
				"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
			buffer: DOCX_TEMPLATE,
		});
		await editor.getByPlaceholder("key").fill("contract_number");
		await editor.getByPlaceholder("Label").fill("Contract number");
		await editor.getByRole("button", { name: "Save the draft" }).click();

		// The footer hint flips once the draft has an id: the save came back OK.
		await expect(
			editor.getByText("Draft edits reach automations only after you publish"),
		).toBeVisible();

		await expect
			.poll(
				async () => {
					const resp = await request.get(
						`${BASE_URL}/api/v1/projects/${projectId}/docauto/forms`,
					);
					const body = await resp.json();
					const forms: Array<{
						name: string;
						template_file_id?: string | null;
					}> = body?.data ?? [];
					return (
						forms.find((form) => form.name === "E2E editor form")
							?.template_file_id ?? null
					);
				},
				{ message: "the form and its template file must be stored" },
			)
			.toBeTruthy();
	});

	// The editor opens with one empty field row so the author sees what a field
	// looks like. That row is scaffolding, not a field: sending it made the server
	// reject the whole form over an empty key, so publishing a form with nothing
	// typed in was impossible - and the button looked enabled while it did.
	test("does not send the empty field row the editor starts with", async ({
		page,
		request,
	}) => {
		test.setTimeout(180_000);
		await signIn(request);
		const projectId = await createProject(
			request,
			`${PROJECT_PREFIX}${RUN_ID}`,
		);

		await signInToStudio(page);
		await page.goto(`${BASE_URL}/projects/${projectId}/settings#documents`);
		await page.getByRole("button", { name: "Create a form" }).click();
		const editor = page.getByRole("dialog");
		await editor
			.getByPlaceholder("For example: Handover act")
			.fill("E2E scaffold row form");
		await editor.locator("#docauto-form-template").setInputFiles({
			name: "purchase-order.docx",
			mimeType:
				"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
			buffer: DOCX_TEMPLATE,
		});

		const save = editor.getByRole("button", { name: "Save the draft" });
		await expect(save).toBeDisabled();

		// A row the author did fill in, but forgot the key of, is named on the spot
		// instead of coming back as a rejected request.
		await editor.getByPlaceholder("Label").fill("Contract number");
		await expect(editor.getByText("Give the field a key")).toBeVisible();
		await expect(save).toBeDisabled();

		// Give it a key, then add a second untouched row: the save goes through and
		// only the keyed field is stored.
		await editor.getByPlaceholder("key").fill("contract_number");
		await editor.getByRole("button", { name: "Add a field" }).click();
		await expect(save).toBeEnabled();
		await save.click();

		await expect
			.poll(
				async () => {
					const resp = await request.get(
						`${BASE_URL}/api/v1/projects/${projectId}/docauto/forms`,
					);
					const body = await resp.json();
					const forms: Array<{ name: string; fields?: unknown[] }> =
						body?.data ?? [];
					return (
						forms.find((form) => form.name === "E2E scaffold row form")?.fields
							?.length ?? null
					);
				},
				{ message: "only the keyed field may reach the stored form" },
			)
			.toBe(1);
	});
});
