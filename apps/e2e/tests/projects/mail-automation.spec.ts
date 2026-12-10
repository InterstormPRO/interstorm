// spec: features/projects/mail-automation.feature
// seed: tests/seed.spec.ts
//
// The mail blocks' browser surface: what the palette offers, what the node panel
// stores, and what the superadmin's block registry decides.
//
// No IMAP or SMTP server is involved, on purpose. Connecting an address and reading
// it is the mail service's own contract, covered by the Go suites; what is untested
// until now is that a person drawing a graph can see these blocks at all, that the
// mailbox they pick is the one that ends up on the node, and that a block the
// administrator switched off is both absent from the palette and refused by the API.
// Those three are exactly what a browser is needed for.
//
// A mailbox is created through the API rather than the connect dialog: the dialog
// walks an OAuth consent round trip this stack has no registration for, while an
// app-password row is stored without ever reaching a provider. The provider preset
// supplies the hosts, so the request names no server.
//
// The block registry is instance-wide, so every case that switches a block off puts
// it back on in a finally — otherwise a palette assertion in another spec file would
// start depending on this one's ordering.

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
	createProject,
	newRunId,
	signIn,
} from "../helpers/e2e-api";

const PROJECT_PREFIX = "E2E_MAILAUTO_";
const RUN_ID = newRunId();
let projectCounter = 0;

/** The English palette labels, mirrored from en/projects.json's actionTypes. */
const TRIGGER_LETTER = "New letter arrives";
const ACTION_SEND = "Send a letter";
const ACTION_WAIT = "Wait for a reply";
const MAIL_GROUP = "Mail";

interface GraphNode {
	id: string;
	kind: string;
	type: string;
	config: Record<string, any>;
}

// ─── API helpers ──────────────────────────────────────────────────────────────

async function api<T = any>(
	request: APIRequestContext,
	method: "get" | "post" | "patch" | "put",
	path: string,
	data?: unknown,
): Promise<T> {
	const response = await request[method](
		`${API_URL}${path}`,
		data ? { data } : {},
	);
	expect(
		response.ok(),
		`${method} ${path} -> ${response.status()}`,
	).toBeTruthy();
	return (await response.json()).data as T;
}

async function createAutomation(
	request: APIRequestContext,
	projectId: string,
	name: string,
): Promise<string> {
	return (
		await api(request, "post", `/projects/${projectId}/automations`, { name })
	).id;
}

/**
 * Connects a team address without touching a provider. The row is stored active and
 * allowed to send, which is what makes it appear in a block's mailbox picker; the
 * credential is a dummy, because nothing in these cases reads or sends mail.
 */
async function createMailbox(
	request: APIRequestContext,
	projectId: string,
	displayName: string,
): Promise<string> {
	const mailbox = await api(
		request,
		"post",
		`/projects/${projectId}/mailboxes`,
		{
			provider: "yandex360",
			email: `e2e-${RUN_ID.toLowerCase()}@acme.test`,
			display_name: displayName,
			auth_kind: "app_password",
			credential: "e2e-app-password",
			allow_send: true,
		},
	);
	return mailbox.id as string;
}

async function nodesOf(
	request: APIRequestContext,
	projectId: string,
	automationId: string,
): Promise<GraphNode[]> {
	const graph = await api(
		request,
		"get",
		`/projects/${projectId}/automations/${automationId}`,
	);
	return graph.nodes as GraphNode[];
}

async function nodeOfType(
	request: APIRequestContext,
	projectId: string,
	automationId: string,
	type: string,
): Promise<GraphNode> {
	const node = (await nodesOf(request, projectId, automationId)).find(
		(n) => n.type === type,
	);
	expect(node, `a ${type} node`).toBeTruthy();
	return node as GraphNode;
}

/** Switches a built-in block off or on. Superadmin-only, and instance-wide. */
async function setBlockEnabled(
	request: APIRequestContext,
	blockType: string,
	enabled: boolean,
): Promise<void> {
	await api(request, "put", `/admin/automation-blocks/${blockType}`, {
		enabled,
	});
}

async function addMailSendNode(
	request: APIRequestContext,
	projectId: string,
	automationId: string,
): Promise<number> {
	const response = await request.post(
		`${API_URL}/projects/${projectId}/automations/${automationId}/nodes`,
		{
			data: {
				kind: "action",
				type: "mail_send",
				config: { mail: { to: ["customer@acme.test"], text: "Hello" } },
				pos_x: 320,
				pos_y: 120,
			},
		},
	);
	return response.status();
}

// ─── UI helpers ───────────────────────────────────────────────────────────────

async function openBuilder(
	page: Page,
	projectId: string,
	automationId: string,
	name: string,
): Promise<void> {
	await page.goto(
		`${BASE_URL}/projects/${projectId}/automation/${automationId}`,
	);
	await expect(page.getByRole("heading", { name })).toBeVisible();
}

async function openPalette(
	page: Page,
	button: "Add Trigger" | "Add Action",
): Promise<void> {
	await page.getByRole("button", { name: button }).click();
}

function menuItem(page: Page, name: string) {
	return page.getByRole("menuitem", { name, exact: true });
}

function selectTrigger(page: Page, text: string) {
	return page.locator('[data-slot="select-trigger"]').filter({ hasText: text });
}

async function choose(
	page: Page,
	trigger: ReturnType<typeof selectTrigger>,
	option: string,
): Promise<void> {
	await trigger.first().click();
	await page.getByRole("option", { name: option, exact: true }).click();
}

async function save(page: Page): Promise<void> {
	await page.getByRole("button", { name: "Save", exact: true }).click();
}

function saveButton(page: Page) {
	return page.getByRole("button", { name: "Save", exact: true });
}

// ─── Tests ────────────────────────────────────────────────────────────────────

test.describe("Mail blocks in the automation builder", () => {
	let projectId: string;
	let automationId: string;
	let automationName: string;
	let mailboxId: string;
	const mailboxName = `E2E Helpdesk ${RUN_ID}`;

	test.beforeEach(async ({ request }) => {
		await authRequest(request);
		await cleanupProjectsByPrefix(request, PROJECT_PREFIX);
		projectCounter += 1;
		projectId = await createProject(
			request,
			`${PROJECT_PREFIX}${RUN_ID}_${projectCounter}`,
		);
		mailboxId = await createMailbox(request, projectId, mailboxName);
		automationName = `${PROJECT_PREFIX}GRAPH_${RUN_ID}_${projectCounter}`;
		automationId = await createAutomation(request, projectId, automationName);
	});

	test.afterEach(async ({ request }) => {
		await authRequest(request);
		await cleanupProjectsByPrefix(request, PROJECT_PREFIX);
	});

	// ── Palette ───────────────────────────────────────────────────────────────
	test.describe("The palette offers the mail blocks where they can fire", () => {
		test("a project with a mailbox offers all three, under a Mail group", async ({
			page,
		}) => {
			await signIn(page);
			await openBuilder(page, projectId, automationId, automationName);

			await openPalette(page, "Add Trigger");
			await expect(page.getByText(MAIL_GROUP, { exact: true })).toBeVisible();
			await expect(menuItem(page, TRIGGER_LETTER)).toBeVisible();

			await page.keyboard.press("Escape");
			await openPalette(page, "Add Action");
			await expect(page.getByText(MAIL_GROUP, { exact: true })).toBeVisible();
			await expect(menuItem(page, ACTION_SEND)).toBeVisible();
			await expect(menuItem(page, ACTION_WAIT)).toBeVisible();
		});

		test("a project with no mailbox has no letter to trigger on", async ({
			page,
			request,
		}) => {
			// A mailbox-less project is the interesting half: the trigger could never
			// fire there, so offering it would be an invitation to draw a dead graph.
			const bareId = await createProject(
				request,
				`${PROJECT_PREFIX}BARE_${RUN_ID}`,
			);
			const bareAutomation = await createAutomation(
				request,
				bareId,
				`${PROJECT_PREFIX}BARE_GRAPH_${RUN_ID}`,
			);

			await signIn(page);
			await openBuilder(
				page,
				bareId,
				bareAutomation,
				`${PROJECT_PREFIX}BARE_GRAPH_${RUN_ID}`,
			);

			await openPalette(page, "Add Trigger");
			await expect(menuItem(page, TRIGGER_LETTER)).toHaveCount(0);
			// The actions stay offered: a letter block is useful in a project whose
			// mailbox arrives later, and the trigger is the only one that cannot fire.
			await page.keyboard.press("Escape");
			await openPalette(page, "Add Action");
			await expect(menuItem(page, ACTION_SEND)).toBeVisible();
		});
	});

	// ── Stored configuration ──────────────────────────────────────────────────
	test.describe("What the panel holds is what the node stores", () => {
		test("the trigger narrows to one mailbox and stores its id", async ({
			page,
			request,
		}) => {
			await signIn(page);
			await openBuilder(page, projectId, automationId, automationName);
			await openPalette(page, "Add Trigger");
			await menuItem(page, TRIGGER_LETTER).click();

			await choose(
				page,
				selectTrigger(page, "Any mailbox of this project"),
				mailboxName,
			);
			await save(page);

			await expect
				.poll(
					async () =>
						(
							await nodeOfType(
								request,
								projectId,
								automationId,
								"mail_new_message",
							)
						).config.mailbox_id,
				)
				.toBe(mailboxId);
		});

		test("an un-narrowed trigger stores no mailbox at all", async ({
			page,
			request,
		}) => {
			// "Any mailbox of this project" is the default, so it must be absent rather
			// than an empty string: a stored "" is a value a later read has to interpret.
			await signIn(page);
			await openBuilder(page, projectId, automationId, automationName);
			await openPalette(page, "Add Trigger");
			await menuItem(page, TRIGGER_LETTER).click();
			await save(page);

			await expect
				.poll(
					async () =>
						(
							await nodeOfType(
								request,
								projectId,
								automationId,
								"mail_new_message",
							)
						).config.mailbox_id,
				)
				.toBeUndefined();
		});

		test("the letter block stores its subject and body", async ({
			page,
			request,
		}) => {
			await signIn(page);
			await openBuilder(page, projectId, automationId, automationName);
			await openPalette(page, "Add Action");
			await menuItem(page, ACTION_SEND).click();

			await page
				.locator("#automation-mail-subject")
				.fill("Re: {{mail.subject}}");
			await page
				.locator("#automation-mail-text")
				.fill("We have opened a task for your request.");
			await save(page);

			await expect
				.poll(
					async () =>
						(await nodeOfType(request, projectId, automationId, "mail_send"))
							.config.mail,
				)
				.toMatchObject({
					subject: "Re: {{mail.subject}}",
					text: "We have opened a task for your request.",
				});
		});

		test("a letter left without a body is warned about and still savable", async ({
			page,
			request,
		}) => {
			// A draft is allowed to be unfinished — only activation is strict, which is
			// the next case. Silently accepting an empty letter would be the other bug.
			await signIn(page);
			await openBuilder(page, projectId, automationId, automationName);
			await openPalette(page, "Add Action");
			await menuItem(page, ACTION_SEND).click();

			await expect(page.getByText("The letter needs a body")).toBeVisible();
			await expect(saveButton(page)).toBeEnabled();
			await save(page);

			await expect
				.poll(
					async () =>
						(await nodeOfType(request, projectId, automationId, "mail_send"))
							.config.mail?.text,
				)
				.toBeUndefined();
		});

		test("a pause needs a deadline before it can be stored", async ({
			page,
			request,
		}) => {
			await signIn(page);
			await openBuilder(page, projectId, automationId, automationName);
			await openPalette(page, "Add Action");
			await menuItem(page, ACTION_WAIT).click();

			await expect(saveButton(page)).toBeDisabled();

			await page.locator("#automation-mail-wait").fill("60");
			await expect(saveButton(page)).toBeEnabled();
			await save(page);

			await expect
				.poll(
					async () =>
						(
							await nodeOfType(
								request,
								projectId,
								automationId,
								"mail_wait_reply",
							)
						).config.mail,
				)
				.toMatchObject({ wait_minutes: 60 });
		});

		test("activation is what refuses an unfinished letter", async ({
			request,
		}) => {
			// The two strict rules the mail blocks add, in one graph: a trigger and a
			// mail_send with no recipients and no body. Both are legal drafts.
			await authRequest(request);
			await api(
				request,
				"post",
				`/projects/${projectId}/automations/${automationId}/nodes`,
				{
					kind: "trigger",
					type: "task_created",
					config: {},
					pos_x: 120,
					pos_y: 120,
				},
			);
			await api(
				request,
				"post",
				`/projects/${projectId}/automations/${automationId}/nodes`,
				{
					kind: "action",
					type: "mail_send",
					config: {},
					pos_x: 320,
					pos_y: 120,
				},
			);

			const response = await request.post(
				`${API_URL}/projects/${projectId}/automations/${automationId}/activate`,
			);
			expect(response.status()).toBeGreaterThanOrEqual(400);
			expect(await response.text()).toContain("mail_send");
		});
	});

	// ── Block registry ────────────────────────────────────────────────────────
	test.describe("The superadmin's block registry governs the mail blocks", () => {
		test("a switched-off block leaves the palette and is refused by the API", async ({
			page,
			request,
		}) => {
			await authRequest(request);
			await setBlockEnabled(request, "mail_send", false);
			try {
				await signIn(page);
				await openBuilder(page, projectId, automationId, automationName);
				await openPalette(page, "Add Action");
				await expect(menuItem(page, ACTION_SEND)).toHaveCount(0);
				// The sibling block is untouched: one row off is not the group off.
				await expect(menuItem(page, ACTION_WAIT)).toBeVisible();
				await page.keyboard.press("Escape");

				expect(
					await addMailSendNode(request, projectId, automationId),
				).toBeGreaterThanOrEqual(400);
			} finally {
				await authRequest(request);
				await setBlockEnabled(request, "mail_send", true);
			}

			// Back on, the same palette offers it again — which is what proves the
			// absence above came from the registry and not from the project.
			await signIn(page);
			await openBuilder(page, projectId, automationId, automationName);
			await openPalette(page, "Add Action");
			await expect(menuItem(page, ACTION_SEND)).toBeVisible();
		});
	});
});
