// spec: features/admin/knowledge-base.feature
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
	cleanupKnowledgeBasesByPrefix,
	createKnowledgeBase,
	listKnowledgeBases,
	newRunId,
	type SeededKnowledgeBase,
	signIn,
} from "../helpers/e2e-api";

const PREFIX = "E2E_KB_";
const RUN_ID = newRunId();
const SETTINGS_URL = `${BASE_URL}/admin/settings`;
const KNOWLEDGE_URL = `${SETTINGS_URL}?section=knowledge`;

interface SeededDocument {
	id: string;
	kb_id: string;
	source_name: string;
	source_type: string;
	source_url?: string;
	mime: string;
	bytes: number;
	status: "pending" | "processing" | "ready" | "failed";
	error?: string;
	chunk_count: number;
	added_at: string;
	next_refresh_at?: string;
}

const baseName = (label: string) => `${PREFIX}${label}_${RUN_ID}`;

// ─── Page helpers ───────────────────────────────────────────────────────────

async function openKnowledge(page: Page, request: APIRequestContext) {
	await authRequest(request);
	await signIn(page);
	await page.goto(KNOWLEDGE_URL);
	await expect(
		page.getByRole("heading", { name: "Workspace Settings" }),
	).toBeVisible();
}

const nameField = (page: Page) => page.getByLabel("Name", { exact: true });
const descriptionField = (page: Page) =>
	page.getByLabel("Description", { exact: true });
const chunkSizeField = (page: Page) =>
	page.getByLabel("Chunk size", { exact: true });
const chunkOverlapField = (page: Page) =>
	page.getByLabel("Chunk overlap", { exact: true });

// The base's row in the section's left-hand list.
const baseListButton = (page: Page, name: string) =>
	page
		.getByRole("navigation", { name: "Knowledge bases" })
		.getByRole("button", { name: new RegExp(`^${name}`) });

const documentsTable = (page: Page) =>
	page.getByRole("table").filter({ has: page.getByRole("columnheader") });

function documentRow(page: Page, name: string) {
	return documentsTable(page).getByRole("row").filter({ hasText: name });
}

function seededDocument(
	kbId: string,
	name: string,
	status: SeededDocument["status"],
	chunkCount: number,
	error?: string,
): SeededDocument {
	return {
		id: `doc-${name}`,
		kb_id: kbId,
		source_name: name,
		// "upload" is the default source and carries no badge in the table;
		// web pages and project-document mirrors are marked.
		source_type: "upload",
		mime: "text/markdown",
		bytes: 1024,
		status,
		error,
		chunk_count: chunkCount,
		added_at: new Date().toISOString(),
	};
}

/**
 * Serves the documents endpoint from a fixture list so the table's rendering
 * does not depend on the ingestion worker or on an embedding provider.
 * Non-GET requests (upload, re-process, delete) still go to the API unless the
 * test overrides them afterwards.
 */
async function stubDocuments(page: Page, documents: SeededDocument[]) {
	await page.route("**/api/v1/knowledge-bases/*/documents", async (route) => {
		if (route.request().method() !== "GET") {
			await route.continue();
			return;
		}
		await route.fulfill({
			status: 200,
			contentType: "application/json",
			body: JSON.stringify({ success: true, data: { items: documents } }),
		});
	});
}

// ===========================================================================
// Rule: The knowledge section lives in Workspace Settings
// ===========================================================================

test.describe("The knowledge section in Workspace Settings", () => {
	test("The knowledge section is reachable from the Settings sidebar", async ({
		page,
		request,
	}) => {
		await authRequest(request);
		await signIn(page);
		await page.goto(SETTINGS_URL);

		await page.getByRole("link", { name: "Knowledge bases" }).click();

		await expect(page).toHaveURL(/section=knowledge/);
		await expect(
			page.getByRole("heading", { name: "Knowledge bases", level: 2 }),
		).toBeVisible();
		await expect(page.getByRole("button", { name: "New base" })).toBeVisible();
	});

	test("A workspace with no bases shows an empty state", async ({
		page,
		request,
	}) => {
		await page.route("**/api/v1/knowledge-bases", (route) =>
			route.request().method() === "GET"
				? route.fulfill({
						status: 200,
						contentType: "application/json",
						body: JSON.stringify({ success: true, data: { items: [] } }),
					})
				: route.continue(),
		);

		await openKnowledge(page, request);

		await expect(page.getByText("No knowledge bases yet")).toBeVisible();
		await expect(
			page.getByText(
				"Create a base and upload the documents agents should answer from.",
			),
		).toBeVisible();
		await expect(page.getByText("Drag files here, or choose them")).toHaveCount(
			0,
		);
	});
});

// ===========================================================================
// Rule: Creating a knowledge base
// ===========================================================================

test.describe("Creating a knowledge base", () => {
	test.beforeEach(async ({ request, page }) => {
		await cleanupKnowledgeBasesByPrefix(request, PREFIX);
		await openKnowledge(page, request);
	});

	test.afterEach(async ({ request }) => {
		await cleanupKnowledgeBasesByPrefix(request, PREFIX);
	});

	test("The create dialog opens with the default chunking", async ({
		page,
	}) => {
		await page.getByRole("button", { name: "New base" }).click();
		const dialog = page.getByRole("dialog", { name: "New knowledge base" });
		await expect(dialog).toBeVisible();

		await expect(nameField(page)).toHaveValue("");
		await expect(chunkSizeField(page)).toHaveValue("800");
		await expect(chunkOverlapField(page)).toHaveValue("150");
		await expect(
			dialog.getByRole("button", { name: "Create base" }),
		).toBeDisabled();
	});

	test("A name is required before the base can be created", async ({
		page,
	}) => {
		await page.getByRole("button", { name: "New base" }).click();
		const dialog = page.getByRole("dialog", { name: "New knowledge base" });
		const create = dialog.getByRole("button", { name: "Create base" });

		await nameField(page).fill("   ");
		await expect(create).toBeDisabled();

		await nameField(page).fill(baseName("NAMED"));
		await expect(create).toBeEnabled();
	});

	test("Creating a base sends its name, description and chunking", async ({
		page,
		request,
	}) => {
		const name = baseName("CREATE");
		await page.getByRole("button", { name: "New base" }).click();
		const dialog = page.getByRole("dialog", { name: "New knowledge base" });
		await expect(dialog).toBeVisible();

		await nameField(page).fill(name);
		await descriptionField(page).fill("Runbooks the agents answer from.");
		await chunkSizeField(page).fill("1200");
		await chunkOverlapField(page).fill("200");

		const post = page.waitForRequest(
			(req) =>
				req.method() === "POST" &&
				req.url().endsWith("/api/v1/knowledge-bases"),
		);
		await dialog.getByRole("button", { name: "Create base" }).click();

		expect((await post).postDataJSON()).toEqual({
			name,
			description: "Runbooks the agents answer from.",
			chunk_size: 1200,
			chunk_overlap: 200,
		});

		await expect(
			page.getByText("Knowledge base saved successfully"),
		).toBeVisible();
		await expect(dialog).toBeHidden();
		await expect(baseListButton(page, name)).toBeVisible();

		const bases = await listKnowledgeBases(request);
		expect(bases.find((b) => b.name === name)).toMatchObject({
			name,
			description: "Runbooks the agents answer from.",
			chunk_size: 1200,
			chunk_overlap: 200,
		});
	});

	test("A duplicate name is rejected", async ({ page, request }) => {
		const name = baseName("DUPLICATE");
		await createKnowledgeBase(request, { name });
		await page.reload();
		await expect(baseListButton(page, name)).toBeVisible();

		await page.getByRole("button", { name: "New base" }).click();
		const dialog = page.getByRole("dialog", { name: "New knowledge base" });
		await nameField(page).fill(name);
		await dialog.getByRole("button", { name: "Create base" }).click();

		await expect(
			dialog.getByText("A knowledge base with this name already exists."),
		).toBeVisible();
		await expect(dialog).toBeVisible();
	});
});

// ===========================================================================
// Rule: Chunking belongs to the base
// ===========================================================================

test.describe("Chunking belongs to the base", () => {
	let base: SeededKnowledgeBase;

	test.beforeEach(async ({ request, page }) => {
		await cleanupKnowledgeBasesByPrefix(request, PREFIX);
		base = await createKnowledgeBase(request, { name: baseName("CHUNKING") });
		await openKnowledge(page, request);
		await expect(baseListButton(page, base.name)).toBeVisible();
	});

	test.afterEach(async ({ request }) => {
		await cleanupKnowledgeBasesByPrefix(request, PREFIX);
	});

	test("The base header states its chunking", async ({ page }) => {
		await expect(
			page.getByText("Chunks of 800 tokens, 150 tokens of overlap."),
		).toBeVisible();
		await expect(
			page.getByText(
				"Applies to documents uploaded from now on. Re-process an existing document to apply the new settings to it.",
			),
		).toBeVisible();
	});

	test("Editing the chunking persists it", async ({ page, request }) => {
		await page.getByRole("button", { name: "Edit base" }).click();
		const dialog = page.getByRole("dialog", { name: "Edit knowledge base" });
		await expect(dialog).toBeVisible();
		await expect(nameField(page)).toHaveValue(base.name);

		await chunkSizeField(page).fill("1200");
		await chunkOverlapField(page).fill("200");

		const patch = page.waitForRequest(
			(req) => req.method() === "PATCH" && req.url().endsWith(base.id),
		);
		await dialog.getByRole("button", { name: "Save" }).click();

		expect((await patch).postDataJSON()).toMatchObject({
			name: base.name,
			chunk_size: 1200,
			chunk_overlap: 200,
		});

		await expect(
			page.getByText("Chunks of 1200 tokens, 200 tokens of overlap."),
		).toBeVisible();
		const stored = (await listKnowledgeBases(request)).find(
			(b) => b.id === base.id,
		);
		expect(stored?.chunk_size).toBe(1200);
		expect(stored?.chunk_overlap).toBe(200);
	});

	test("An overlap that is not smaller than the chunk size is rejected", async ({
		page,
	}) => {
		await page.getByRole("button", { name: "Edit base" }).click();
		const dialog = page.getByRole("dialog", { name: "Edit knowledge base" });
		await expect(dialog).toBeVisible();

		await chunkOverlapField(page).fill("800");
		await expect(dialog.getByRole("button", { name: "Save" })).toBeDisabled();

		await chunkOverlapField(page).fill("799");
		await expect(dialog.getByRole("button", { name: "Save" })).toBeEnabled();
	});
});

// ===========================================================================
// Rule: Deleting a knowledge base
// ===========================================================================

test.describe("Deleting a knowledge base", () => {
	let base: SeededKnowledgeBase;

	test.beforeEach(async ({ request, page }) => {
		await cleanupKnowledgeBasesByPrefix(request, PREFIX);
		base = await createKnowledgeBase(request, { name: baseName("DELETE") });
		await openKnowledge(page, request);
		await expect(baseListButton(page, base.name)).toBeVisible();
	});

	test.afterEach(async ({ request }) => {
		await cleanupKnowledgeBasesByPrefix(request, PREFIX);
	});

	test("Deleting asks for confirmation first", async ({ page }) => {
		await page.getByRole("button", { name: "Delete base" }).click();

		const dialog = page.getByRole("dialog", { name: "Delete knowledge base?" });
		await expect(dialog).toBeVisible();
		await expect(
			dialog.getByText(/every agent bound to it loses access/),
		).toBeVisible();

		await dialog.getByRole("button", { name: "Cancel" }).click();
		await expect(dialog).toBeHidden();
		await expect(baseListButton(page, base.name)).toBeVisible();
	});

	test("Confirming the dialog deletes the base", async ({ page, request }) => {
		await page.getByRole("button", { name: "Delete base" }).click();
		const dialog = page.getByRole("dialog", { name: "Delete knowledge base?" });
		await expect(dialog).toBeVisible();

		const remove = page.waitForRequest(
			(req) => req.method() === "DELETE" && req.url().endsWith(base.id),
		);
		await dialog.getByRole("button", { name: "Delete base" }).click();
		await remove;

		await expect(dialog).toBeHidden();
		await expect(page.getByText(base.name)).toHaveCount(0);
		const bases = await listKnowledgeBases(request);
		expect(bases.find((b) => b.id === base.id)).toBeUndefined();
	});
});

// ===========================================================================
// Rule: Documents of a base
// ===========================================================================

test.describe("Documents of a base", () => {
	let base: SeededKnowledgeBase;

	test.beforeEach(async ({ request }) => {
		await cleanupKnowledgeBasesByPrefix(request, PREFIX);
		base = await createKnowledgeBase(request, { name: baseName("DOCS") });
	});

	test.afterEach(async ({ request }) => {
		await cleanupKnowledgeBasesByPrefix(request, PREFIX);
	});

	test("The documents table renders every ingestion status", async ({
		page,
		request,
	}) => {
		await stubDocuments(page, [
			seededDocument(base.id, "queued.md", "pending", 0),
			seededDocument(base.id, "processing.md", "processing", 0),
			seededDocument(base.id, "ready.md", "ready", 7),
			seededDocument(base.id, "broken.md", "failed", 0, "unsupported layout"),
		]);
		await openKnowledge(page, request);

		for (const status of ["Queued", "Processing", "Ready", "Failed"]) {
			await expect(page.getByText(status, { exact: true })).toBeVisible();
		}
		await expect(
			documentRow(page, "broken.md").getByText("unsupported layout"),
		).toBeVisible();
		await expect(
			documentRow(page, "ready.md").getByRole("cell", { name: "7" }),
		).toBeVisible();
		await expect(
			documentRow(page, "queued.md").getByRole("cell", {
				name: "—",
				exact: true,
			}),
		).toBeVisible();
	});

	test("Uploading a file posts it to the base", async ({ page, request }) => {
		const documents: SeededDocument[] = [];
		await page.route(
			`**/api/v1/knowledge-bases/${base.id}/documents`,
			async (route) => {
				if (route.request().method() === "GET") {
					await route.fulfill({
						status: 200,
						contentType: "application/json",
						body: JSON.stringify({ success: true, data: { items: documents } }),
					});
					return;
				}
				const doc = seededDocument(base.id, "handbook.md", "ready", 3);
				documents.push(doc);
				await route.fulfill({
					status: 201,
					contentType: "application/json",
					body: JSON.stringify({
						success: true,
						data: { document: doc, queued: true },
					}),
				});
			},
		);
		await openKnowledge(page, request);
		await expect(page.getByText("No documents yet")).toBeVisible();

		const post = page.waitForRequest(
			(req) =>
				req.method() === "POST" &&
				req.url().endsWith(`/knowledge-bases/${base.id}/documents`),
		);
		await page.locator('input[type="file"]').setInputFiles({
			name: "handbook.md",
			mimeType: "text/markdown",
			buffer: Buffer.from("# Handbook\n\nThe deploy runbook lives here.\n"),
		});

		const uploadRequest = await post;
		expect(uploadRequest.headers()["content-type"]).toContain(
			"multipart/form-data",
		);
		expect(uploadRequest.postData() ?? "").toContain('name="file"');

		await expect(documentRow(page, "handbook.md")).toBeVisible();
		await expect(page.getByText(/Could not upload/)).toHaveCount(0);
	});

	test("Uploading a file the base already holds is reported, not repeated", async ({
		page,
		request,
	}) => {
		await page.route(
			`**/api/v1/knowledge-bases/${base.id}/documents`,
			async (route) => {
				if (route.request().method() === "GET") {
					await route.fulfill({
						status: 200,
						contentType: "application/json",
						body: JSON.stringify({ success: true, data: { items: [] } }),
					});
					return;
				}
				await route.fulfill({
					status: 200,
					contentType: "application/json",
					body: JSON.stringify({
						success: true,
						data: {
							document: seededDocument(base.id, "handbook.md", "ready", 3),
							queued: false,
						},
					}),
				});
			},
		);
		await openKnowledge(page, request);

		await page.locator('input[type="file"]').setInputFiles({
			name: "handbook.md",
			mimeType: "text/markdown",
			buffer: Buffer.from("# Handbook\n"),
		});

		await expect(page.getByText(/is already in this base/)).toBeVisible();
	});

	test("Re-processing a document queues it again", async ({
		page,
		request,
	}) => {
		await stubDocuments(page, [
			seededDocument(base.id, "ready.md", "ready", 7),
		]);
		await page.route(
			"**/api/v1/knowledge-bases/*/documents/*/reprocess",
			(route) =>
				route.fulfill({
					status: 200,
					contentType: "application/json",
					body: JSON.stringify({
						success: true,
						data: seededDocument(base.id, "ready.md", "processing", 0),
					}),
				}),
		);
		await openKnowledge(page, request);

		const reprocess = page.waitForRequest(
			(req) =>
				req.method() === "POST" &&
				req.url().endsWith("/documents/doc-ready.md/reprocess"),
		);
		await page.getByRole("button", { name: "Re-process" }).click();
		await reprocess;
	});

	test("Deleting a document asks for confirmation", async ({
		page,
		request,
	}) => {
		await stubDocuments(page, [
			seededDocument(base.id, "ready.md", "ready", 7),
		]);
		await page.route("**/api/v1/knowledge-bases/*/documents/*", (route) =>
			route.request().method() === "DELETE"
				? route.fulfill({
						status: 200,
						contentType: "application/json",
						body: JSON.stringify({ success: true, data: {} }),
					})
				: route.continue(),
		);
		await openKnowledge(page, request);

		await page.getByRole("button", { name: "Delete document" }).click();
		const dialog = page.getByRole("dialog", { name: "Delete document?" });
		await expect(dialog).toBeVisible();
		await expect(
			dialog.getByText(/will be removed from this base/),
		).toBeVisible();

		const remove = page.waitForRequest(
			(req) =>
				req.method() === "DELETE" &&
				req.url().endsWith("/documents/doc-ready.md"),
		);
		await dialog.getByRole("button", { name: "Delete", exact: true }).click();
		await remove;
		await expect(dialog).toBeHidden();
	});
});

// ===========================================================================
// Rule: Web pages, the project mirror and the reconcile report
// ===========================================================================

test.describe("Web pages, the project mirror and the reconcile report", () => {
	let base: SeededKnowledgeBase;

	// The mirror selector reads the workspace project list; a project that
	// exists only in the stub keeps the scenario free of project cleanup.
	const MIRROR_PROJECT = {
		id: "proj-e2e-mirror",
		name: "E2E_KB_Mirror project",
	};

	/** The base as the API would answer a sync save. The block re-seeds from
	 * this answer, so every KnowledgeBase field has to be present. */
	function savedBase(projectId: string, sync: boolean) {
		return {
			id: base.id,
			name: base.name,
			description: base.description,
			chunk_size: base.chunk_size,
			chunk_overlap: base.chunk_overlap,
			project_id: projectId,
			sync_project_docs: sync,
			document_count: 0,
			chunk_count: 0,
			created_at: new Date().toISOString(),
			updated_at: new Date().toISOString(),
		};
	}

	const mirrorSwitch = (page: Page) =>
		page.getByRole("switch", { name: "Mirror the project's documents" });

	test.beforeEach(async ({ request }) => {
		await cleanupKnowledgeBasesByPrefix(request, PREFIX);
		base = await createKnowledgeBase(request, { name: baseName("SYNC") });
	});

	test.afterEach(async ({ request }) => {
		await cleanupKnowledgeBasesByPrefix(request, PREFIX);
	});

	test("Adding a web page sends its URL and marks its source type", async ({
		page,
		request,
	}) => {
		const documents: SeededDocument[] = [];
		const pageDoc: SeededDocument = {
			...seededDocument(base.id, "Deployment guide.md", "ready", 4),
			source_type: "web",
			source_url: "https://example.com/guide",
		};

		await page.route(
			`**/api/v1/knowledge-bases/${base.id}/documents`,
			async (route) => {
				if (route.request().method() !== "GET") {
					await route.continue();
					return;
				}
				await route.fulfill({
					status: 200,
					contentType: "application/json",
					body: JSON.stringify({ success: true, data: { items: documents } }),
				});
			},
		);
		await page.route(
			`**/api/v1/knowledge-bases/${base.id}/sources`,
			async (route) => {
				documents.push(pageDoc);
				await route.fulfill({
					status: 201,
					contentType: "application/json",
					body: JSON.stringify({
						success: true,
						data: { document: pageDoc, queued: true },
					}),
				});
			},
		);
		await openKnowledge(page, request);

		await page.getByRole("button", { name: "Add link" }).click();
		const dialog = page.getByRole("dialog", { name: "Add web page" });
		await expect(dialog).toBeVisible();
		await dialog.getByLabel("Page URL").fill("https://example.com/guide");

		const post = page.waitForRequest(
			(req) =>
				req.method() === "POST" &&
				req.url().endsWith(`/knowledge-bases/${base.id}/sources`),
		);
		await dialog.getByRole("button", { name: "Add link" }).click();

		expect((await post).postDataJSON()).toEqual({
			url: "https://example.com/guide",
		});
		await expect(dialog).toBeHidden();

		const row = documentRow(page, "Deployment guide.md");
		await expect(row).toBeVisible();
		await expect(row.getByText("Web page")).toBeVisible();
		await expect(row.getByRole("link")).toHaveAttribute(
			"href",
			"https://example.com/guide",
		);
	});

	test("A page the server cannot fetch keeps the dialog open", async ({
		page,
		request,
	}) => {
		await page.route(`**/api/v1/knowledge-bases/${base.id}/sources`, (route) =>
			route.fulfill({
				status: 502,
				contentType: "application/json",
				body: JSON.stringify({
					success: false,
					error_code: "KNOWLEDGE_SOURCE_UNREACHABLE",
					error: "the page could not be fetched",
				}),
			}),
		);
		await openKnowledge(page, request);

		await page.getByRole("button", { name: "Add link" }).click();
		const dialog = page.getByRole("dialog", { name: "Add web page" });
		await dialog.getByLabel("Page URL").fill("https://example.com/gone");
		await dialog.getByRole("button", { name: "Add link" }).click();

		await expect(
			dialog.getByText(/The page could not be fetched/),
		).toBeVisible();
		await expect(dialog).toBeVisible();
	});

	test("The project mirror is saved explicitly", async ({ page, request }) => {
		await page.route(/\/api\/v1\/projects(\?|$)/, (route) =>
			route.fulfill({
				status: 200,
				contentType: "application/json",
				body: JSON.stringify({
					success: true,
					data: {
						items: [MIRROR_PROJECT],
						total: 1,
						page: 1,
						page_size: 100,
					},
				}),
			}),
		);
		await page.route(`**/api/v1/knowledge-bases/${base.id}/sync`, (route) =>
			route.fulfill({
				status: 200,
				contentType: "application/json",
				body: JSON.stringify({
					success: true,
					data: savedBase(MIRROR_PROJECT.id, true),
				}),
			}),
		);
		await openKnowledge(page, request);

		await expect(mirrorSwitch(page)).toBeVisible();
		await page
			.getByLabel("Project", { exact: true })
			.selectOption(MIRROR_PROJECT.id);
		await mirrorSwitch(page).click();
		await expect(
			page.getByRole("button", { name: "Save", exact: true }),
		).toBeEnabled();

		const put = page.waitForRequest(
			(req) =>
				req.method() === "PUT" &&
				req.url().endsWith(`/knowledge-bases/${base.id}/sync`),
		);
		await page.getByRole("button", { name: "Save", exact: true }).click();

		expect((await put).postDataJSON()).toEqual({
			project_id: MIRROR_PROJECT.id,
			sync_project_docs: true,
		});
	});

	test("The reconcile report shows the last pass and can run one now", async ({
		page,
		request,
	}) => {
		const now = new Date().toISOString();
		const lastRun = {
			id: "run-e2e-1",
			started_at: now,
			finished_at: now,
			status: "ok",
			orphan_bindings: 1,
			orphan_documents: 2,
			stale_base_links: 1,
		};
		const nextRun = {
			...lastRun,
			id: "run-e2e-2",
			orphan_bindings: 0,
			orphan_documents: 0,
			stale_base_links: 0,
		};

		await page.route("**/api/v1/knowledge-sync/report", (route) =>
			route.fulfill({
				status: 200,
				contentType: "application/json",
				body: JSON.stringify({ success: true, data: { run: lastRun } }),
			}),
		);
		await page.route("**/api/v1/knowledge-sync/reconcile", (route) =>
			route.fulfill({
				status: 200,
				contentType: "application/json",
				body: JSON.stringify({ success: true, data: nextRun }),
			}),
		);
		await openKnowledge(page, request);

		await expect(
			page.getByText(
				"Removed 1 orphan bindings, 2 orphan documents and 1 stale base links.",
			),
		).toBeVisible();

		const post = page.waitForRequest(
			(req) =>
				req.method() === "POST" &&
				req.url().endsWith("/knowledge-sync/reconcile"),
		);
		await page.getByRole("button", { name: "Run now" }).click();
		await post;

		await expect(
			page.getByText("Everything is in step; nothing needed removing."),
		).toBeVisible();
	});
});
