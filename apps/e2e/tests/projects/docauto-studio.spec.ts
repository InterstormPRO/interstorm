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
): Promise<CreatedForm> {
	const resp = await request.post(
		`${BASE_URL}/api/v1/projects/${projectId}/docauto/forms`,
		{
			multipart: {
				payload: JSON.stringify({
					name,
					description: "",
					output_format: "docx",
					fields: [
						{ key: "contract_number", label: "Contract number", type: "text" },
						{ key: "contract_date", label: "Contract date", type: "date" },
						{
							key: "item_name",
							label: "Item name",
							type: "text",
							repeat: "items",
						},
						{
							key: "item_qty",
							label: "Item quantity",
							type: "number",
							repeat: "items",
						},
						{
							key: "item_price",
							label: "Item price",
							type: "number",
							repeat: "items",
						},
					],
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
});
