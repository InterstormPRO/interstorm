// spec: features/projects/docauto-parse.feature
// seed: tests/seed.spec.ts
//
// Marking a template up is only half of the feature: a published form has to
// read a real scan and fill the template it was marked on.
//
// This spec runs that chain for real. The scan (a PDF fixture with a text
// layer) is read by the Python doc-worker, the values come out of the form's
// search patterns, and the fill block renders the marked-up Word template.
// scan-purchase-order.pdf is scan-purchase-order.docx converted with
// `soffice --headless --convert-to pdf`, which keeps the fixture editable and
// readable in a diff instead of committing only a binary.
// The chain is started through the automation the blocks belong to — an
// api_trigger node pinned to the scan's task, then the docauto parse block —
// which is the shape a "documents arrive by webhook" automation has.
//
// Everything here is API-driven: the run happens in the worker process, so a
// browser would add waiting and nothing to what is being verified. The Studio
// itself is exercised by docauto-studio.spec.ts.

import { readFileSync } from "node:fs";
import path from "node:path";

import { type APIRequestContext, expect, test } from "@playwright/test";

const BASE_URL = process.env.E2E_BASE_URL ?? "http://localhost";
const USERNAME = process.env.E2E_USERNAME ?? "admin";
const PASSWORD = process.env.E2E_PASSWORD ?? "e2e-admin-password";
const PROJECT_PREFIX = "E2E_DOCAUTO_PARSE_";
const RUN_ID = Date.now().toString(36).slice(-5).toUpperCase();

const TEMPLATE = readFileSync(
	path.resolve(__dirname, "../../fixtures/docauto/purchase-order.docx"),
);
const SCAN = readFileSync(
	path.resolve(__dirname, "../../fixtures/docauto/scan-purchase-order.pdf"),
);

/**
 * The two labelled paragraphs of the fixture. The search patterns are what
 * turns the recognised text into values without a model, and the paragraphs
 * are kept verbatim so the test reads like the document it marks up.
 */
const NUMBER_BLOCK = "Номер: 000000";
const DATE_BLOCK = "Дата: 00.00.0000";
const NUMBER_VALUE = "000000";
const DATE_VALUE = "00.00.0000";

const FIELDS = [
	{
		key: "contract_number",
		label: "Contract number",
		type: "text",
		search: "Номер:\\s*([0-9]{4}-[0-9]{2})",
	},
	{
		key: "contract_date",
		label: "Contract date",
		type: "date",
		search: "Дата:\\s*([0-9]{2}\\.[0-9]{2}\\.[0-9]{4})",
	},
];

interface Block {
	id: string;
	text: string;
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
	return (await resp.json()).data.id as string;
}

/**
 * Creates the form and marks its template up through the markup API: both
 * labelled paragraphs get a placeholder, so publishing has something to
 * check. The fields carry a search pattern, which is what the parse block
 * resolves the scan with.
 */
async function createMarkedForm(
	request: APIRequestContext,
	projectId: string,
	name: string,
): Promise<string> {
	const resp = await request.post(
		`${BASE_URL}/api/v1/projects/${projectId}/docauto/forms`,
		{
			multipart: {
				payload: JSON.stringify({
					name,
					description: "",
					output_format: "docx",
					fields: FIELDS,
					rules: [],
				}),
				template: {
					name: "purchase-order.docx",
					mimeType:
						"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
					buffer: TEMPLATE,
				},
			},
		},
	);
	expect(resp.ok()).toBeTruthy();
	const formId = (await resp.json()).data.id as string;

	const markup = await request.get(
		`${BASE_URL}/api/v1/projects/${projectId}/docauto/forms/${formId}/markup`,
	);
	expect(markup.ok()).toBeTruthy();
	const blocks = ((await markup.json()).data.blocks ?? []) as Block[];
	const byText = (text: string): Block => {
		const block = blocks.find((candidate) => candidate.text === text);
		expect(block, `template block ${JSON.stringify(text)}`).toBeTruthy();
		return block as Block;
	};

	for (const [key, blockText, value] of [
		["contract_number", NUMBER_BLOCK, NUMBER_VALUE],
		["contract_date", DATE_BLOCK, DATE_VALUE],
	] as const) {
		const block = byText(blockText);
		const marked = await request.post(
			`${BASE_URL}/api/v1/projects/${projectId}/docauto/forms/${formId}/markup/token`,
			{
				data: {
					field_key: key,
					block_id: block.id,
					offset: block.text.indexOf(value),
					length: value.length,
				},
			},
		);
		expect(marked.ok(), await marked.text()).toBeTruthy();
	}

	const published = await request.post(
		`${BASE_URL}/api/v1/projects/${projectId}/docauto/forms/${formId}/publish`,
	);
	expect(published.ok(), await published.text()).toBeTruthy();
	return formId;
}

async function createTask(
	request: APIRequestContext,
	projectId: string,
	title: string,
): Promise<string> {
	const resp = await request.post(
		`${BASE_URL}/api/v1/projects/${projectId}/tasks`,
		{ data: { title } },
	);
	expect(resp.ok()).toBeTruthy();
	return (await resp.json()).data.id as string;
}

/**
 * Attaches the scan the way an operator would: presign, PUT the bytes, then
 * register the upload. The parse block picks the newest readable attachment,
 * so this is the whole input the run needs.
 */
async function attachScan(
	request: APIRequestContext,
	projectId: string,
	taskId: string,
): Promise<void> {
	const contentType = "application/pdf";
	const initiated = await request.post(
		`${BASE_URL}/api/v1/projects/${projectId}/tasks/${taskId}/attachments/initiate-upload`,
		{
			data: {
				file_name: "scan-purchase-order.pdf",
				content_type: contentType,
				file_size: SCAN.length,
			},
		},
	);
	expect(initiated.ok(), await initiated.text()).toBeTruthy();
	const session = (await initiated.json()).data as {
		file_id: string;
		upload_url: string;
	};

	// The presigned URL is built from the deployment's public host
	// (STORAGE_PUBLIC_URL); this suite talks to the gateway instead, so the
	// origin is swapped while the signed path and query stay untouched. The
	// gateway proxies /storage to the object store with the host the signature
	// was computed against.
	const uploadUrl = new URL(session.upload_url);
	const base = new URL(BASE_URL);
	uploadUrl.protocol = base.protocol;
	uploadUrl.host = base.host;

	const uploaded = await request.put(uploadUrl.toString(), {
		data: SCAN,
		headers: { "Content-Type": contentType },
	});
	expect(uploaded.ok(), await uploaded.text()).toBeTruthy();

	const completed = await request.post(
		`${BASE_URL}/api/v1/projects/${projectId}/tasks/${taskId}/attachments/complete-upload`,
		{ data: { file_id: session.file_id } },
	);
	expect(completed.ok(), await completed.text()).toBeTruthy();
}

/**
 * Wires the chain: an api_trigger pinned to the task, the parse block reading
 * the form, and the edge between them. The automation is activated because a
 * webhook trigger only fires for an active graph.
 */
async function createParseAutomation(
	request: APIRequestContext,
	projectId: string,
	taskId: string,
	formId: string,
): Promise<{ automationId: string; triggerNodeId: string }> {
	const created = await request.post(
		`${BASE_URL}/api/v1/projects/${projectId}/automations`,
		{ data: { name: `Parse scan ${RUN_ID}`, description: "" } },
	);
	expect(created.ok(), await created.text()).toBeTruthy();
	const automationId = (await created.json()).data.id as string;

	const addNode = async (
		kind: string,
		type: string,
		config: Record<string, unknown>,
	): Promise<string> => {
		const resp = await request.post(
			`${BASE_URL}/api/v1/projects/${projectId}/automations/${automationId}/nodes`,
			{ data: { kind, type, config, pos_x: 120, pos_y: 120 } },
		);
		expect(resp.ok(), await resp.text()).toBeTruthy();
		return (await resp.json()).data.id as string;
	};

	const triggerNodeId = await addNode("trigger", "api_trigger", {
		target_task_id: taskId,
	});
	const parseNodeId = await addNode("action", "docauto_parse_scan", {
		docauto: { form_id: formId, strategy: "rules" },
	});

	const edge = await request.post(
		`${BASE_URL}/api/v1/projects/${projectId}/automations/${automationId}/edges`,
		{ data: { source_node_id: triggerNodeId, target_node_id: parseNodeId } },
	);
	expect(edge.ok(), await edge.text()).toBeTruthy();

	const activated = await request.post(
		`${BASE_URL}/api/v1/projects/${projectId}/automations/${automationId}/activate`,
	);
	expect(activated.ok(), await activated.text()).toBeTruthy();
	return { automationId, triggerNodeId };
}

/**
 * Fires the webhook and waits for the run to land on the task. The parse block
 * records the document it produced as a task activity, which is how the test
 * learns the document id without reading the database.
 */
async function runParse(
	request: APIRequestContext,
	projectId: string,
	taskId: string,
	automation: { automationId: string; triggerNodeId: string },
): Promise<string> {
	const issued = await request.post(
		`${BASE_URL}/api/v1/projects/${projectId}/automations/${automation.automationId}/nodes/${automation.triggerNodeId}/webhook-token`,
	);
	expect(issued.ok(), await issued.text()).toBeTruthy();
	const token = (await issued.json()).data.token as string;

	const fired = await request.post(
		`${BASE_URL}/api/v1/webhooks/automations/${automation.triggerNodeId}`,
		{ headers: { "X-Webhook-Token": token }, data: {} },
	);
	expect(fired.status()).toBe(202);

	const deadline = Date.now() + 180_000;
	while (Date.now() < deadline) {
		const activities = await request.get(
			`${BASE_URL}/api/v1/projects/${projectId}/tasks/${taskId}/activities?page_size=100`,
		);
		if (activities.ok()) {
			const body = await activities.json();
			// The activity is matched by the document it names rather than by
			// its type: a run may record more than one applied-block entry, and
			// only the parse block's entry carries a document.
			const items = (body.data?.items ?? []) as Array<{
				content?: { docauto_document_id?: string };
			}>;
			for (const item of items) {
				const documentId = item.content?.docauto_document_id;
				if (documentId) return documentId;
			}
		}
		await new Promise((resolve) => setTimeout(resolve, 2_000));
	}
	throw new Error("the parse run did not produce a document within 180s");
}

test.describe("Docauto parse and fill", () => {
	test.beforeAll(async ({ request }) => {
		await cleanup(request);
	});

	test("reads a scan through the document worker and fills the template", async ({
		request,
	}) => {
		// The run waits for the worker: OCR of the fixture plus the automation
		// wake-up. The default 30s budget is shorter than a cold worker.
		test.setTimeout(300_000);

		await signIn(request);
		const projectId = await createProject(
			request,
			`${PROJECT_PREFIX}${RUN_ID}`,
		);
		const formId = await createMarkedForm(
			request,
			projectId,
			`Scan form ${RUN_ID}`,
		);
		const taskId = await createTask(request, projectId, "Purchase order scan");
		await attachScan(request, projectId, taskId);
		const automation = await createParseAutomation(
			request,
			projectId,
			taskId,
			formId,
		);

		const documentId = await runParse(request, projectId, taskId, automation);

		// The values can only have come from the worker's recognised text: the
		// scan is a PDF and the form has no model to ask.
		const parsed = await request.get(
			`${BASE_URL}/api/v1/projects/${projectId}/docauto/documents/${documentId}`,
		);
		expect(parsed.ok()).toBeTruthy();
		const document = (await parsed.json()).data as {
			status: string;
			values: Record<string, string>;
			evidence?: Record<string, string>;
			source_file_id?: string;
		};
		expect(document.values.contract_number).toBe("4821-07");
		expect(document.values.contract_date).toBe("12.03.2025");
		expect(document.evidence?.contract_number).toContain("4821-07");
		expect(document.status).toBe("parsed");
		expect(document.source_file_id).toBeTruthy();

		// And filling renders the marked-up template with those values.
		const filled = await request.post(
			`${BASE_URL}/api/v1/projects/${projectId}/docauto/documents/${documentId}/fill`,
		);
		expect(filled.ok(), await filled.text()).toBeTruthy();
		const output = (await filled.json()).data as { output_file_id?: string };
		expect(output.output_file_id).toBeTruthy();

		const attachments = await request.get(
			`${BASE_URL}/api/v1/projects/${projectId}/tasks/${taskId}/attachments`,
		);
		expect(attachments.ok()).toBeTruthy();
		const files = ((await attachments.json()).data?.items ?? []) as Array<{
			file?: { file_name?: string };
		}>;
		expect(
			files.some((item) => (item.file?.file_name ?? "").endsWith(".docx")),
		).toBeTruthy();
	});
});
