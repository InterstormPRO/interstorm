// spec: features/projects/sites-studio.feature
// seed: tests/seed.spec.ts
//
// A site is provisioned by a background worker: POST /sites answers "creating"
// and the workspace only exists once agent-runner has launched the site's
// environment and scaffolded the starter. Whether that ever finishes depends on
// the stack's container runtime, so the whole suite skips (never fails) when the
// site does not reach "ready" — the same posture environments.spec.ts takes.
//
// Everything asserted here is the studio's own contract: the dev-server preview
// in an iframe, the page strip, inline editing through the kit's
// data-paca-field markers, the publish queue that follows a saved field, the
// public address that serves it, and the rollback the version-history sheet
// offers. Each step is slow by nature (an astro dev server, an astro build), so
// the timeouts are minutes rather than the default seconds.
//
// The agent's own reply is not driven here — it needs a real provider or a
// bridge, and conversations.spec.ts owns that transport. What the studio's
// assistant pane is checked for is its half of the hand-over: the conversation it
// starts opens in place and belongs to this site's environment.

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
	cleanupUsersByPrefix,
	createProject,
	createProjectAgent,
	newRunId,
	signIn,
} from "../helpers/e2e-api";
import {
	applySiteKit,
	cleanupSitesInProjectsByPrefix,
	createSite,
	type E2EPublishStatus,
	type E2ESite,
	enableSitesModule,
	listDeploys,
	listSitePages,
	publishStatus,
	waitForSiteSettled,
} from "../helpers/sites";

const PREFIX = "E2E_SITE_";
const RUN_ID = newRunId();
const SITE_NAME = `${PREFIX}S${RUN_ID}`;
const SITE_SLUG = `e2e-site-${RUN_ID.toLowerCase()}`;

test.describe.configure({ mode: "serial" });

let projectId = "";
let site: E2ESite | null = null;
/** Set once provisioning has definitively not produced a workspace. */
let unavailable = "";

const studioUrl = () =>
	`${BASE_URL}/projects/${projectId}/sites/${site?.id ?? ""}`;

/** Skips the rest of the suite when the stack cannot run a site. */
function requireSite(): E2ESite {
	if (unavailable) test.skip(true, unavailable);
	if (!site) throw new Error("the site was never created");
	return site;
}

async function requestStatus(request: APIRequestContext) {
	const current = requireSite();
	return publishStatus(request, projectId, current.id);
}

/**
 * Reads the site's public address. A local stand terminates TLS with a self-signed
 * certificate, so the certificate is not part of what is being asserted here and
 * http is the fallback when https cannot be reached at all.
 */
async function fetchPublic(request: APIRequestContext, url: string) {
	const seen: string[] = [];
	for (const candidate of [url, url.replace(/^https:/, "http:")]) {
		try {
			const response = await request.get(candidate, {
				ignoreHTTPSErrors: true,
				timeout: 30_000,
			});
			const text = await response.text();
			if (response.ok()) return { ok: true, text, attempts: seen };
			seen.push(`${response.status()}`);
		} catch (error) {
			seen.push(String(error).slice(0, 80));
		}
	}
	return { ok: false, text: "", attempts: seen };
}

/** The public address without its trailing slash, so a route can be appended. */
const rootUrl = (url: string) => url.replace(/\/+$/, "");

/**
 * Waits for the preview frame to show an editable field, climbing the toolbar's
 * own recovery ladder when it does not. Two cold starts sit between a click and a
 * field the studio can edit: a fresh workspace installs its dependencies the first
 * time the dev server is brought up, and the content layer re-reads a page written
 * while the server runs a few seconds after the write. Both settle on their own, so
 * the journey first just waits, then re-fetches the frame («Reload») and only then
 * brings the dev server back («Restart») — the two buttons the owner is shown.
 */
async function waitForEditableField(page: Page) {
	const frame = page.frameLocator("iframe").first();
	const marker = frame
		.locator('[data-paca-field][data-paca-kind="text"]')
		.first();
	// The frame dials the address the studio was handed from
	// GET /environments/config, so a refused connection is a deployment answer
	// (PORT_FORWARD_HOST has to be reachable by *this* browser) rather than a
	// studio bug. Naming the address and the frame's own text in the failure tells
	// a dead server, a page without markers and a wrong address apart.
	const src = await page.locator("iframe").first().getAttribute("src");
	const describeFrame = async () => {
		let body = "";
		try {
			body = (await frame.locator("body").innerText({ timeout: 4_000 }))
				.replace(/\s+/g, " ")
				.slice(0, 140);
		} catch {
			body = "(no readable document in the frame)";
		}
		return `frame src ${src ?? "none"}; frame says ${body || "(empty)"}`;
	};
	const visible = async (timeout: number) => {
		try {
			await expect(marker).toBeVisible({ timeout });
			return true;
		} catch {
			return false;
		}
	};
	// The owner's own ladder, in the order the toolbar offers it: wait, then
	// re-fetch the frame («Reload»), then bring the dev server back («Restart») — and
	// restart twice, because a workspace whose container was recreated underneath it
	// by the port forward has to be brought up again before it answers.
	if (await visible(150_000)) return { frame, marker };
	await page.getByRole("button", { name: "Reload" }).click();
	if (await visible(150_000)) return { frame, marker };
	for (let attempt = 0; attempt < 2; attempt++) {
		await page.getByRole("button", { name: "Restart" }).click();
		if (await visible(200_000)) return { frame, marker };
	}
	await expect(
		marker,
		`markers after two preview restarts (${await describeFrame()})`,
	).toBeVisible({ timeout: 5_000 });
	return { frame, marker };
}

test.beforeAll(async ({ request }) => {
	// Provisioning is the slow part and the hook owns it: `test.setTimeout` has
	// to be called here, because a timeout set inside the describe does not
	// reach a hook declared at the file's top level. The hook waits for the whole
	// bring-up — environment, scaffold, dependency install — plus the kit pass.
	test.setTimeout(600_000);
	await authRequest(request);
	await cleanupSitesInProjectsByPrefix(request, PREFIX);
	await cleanupProjectsByPrefix(request, PREFIX);
	projectId = await createProject(request, `${PREFIX}${RUN_ID}`);
	// The studio's routes sit behind the super admin's module switch, which no
	// project is born with. Without it every call below answers 403.
	await enableSitesModule(request, projectId);
	site = await createSite(request, projectId, SITE_NAME, SITE_SLUG);
	const settled = await waitForSiteSettled(request, projectId, site.id);
	if (!settled || settled.status !== "ready") {
		unavailable = `the site never reached "ready" (status: ${settled?.status ?? "gone"}) — this stack cannot provision a site workspace`;
		return;
	}
	// The starter has no kit, and the kit is what turns a content entry into a
	// rendered, marker-carrying route. Applying it is what the agent's tool does
	// on the first pass over a site, so the journey starts the same way.
	await applySiteKit(request, projectId, site.id);
});

test.afterAll(async ({ request }) => {
	test.setTimeout(180_000);
	await cleanupSitesInProjectsByPrefix(request, PREFIX);
	await cleanupProjectsByPrefix(request, PREFIX);
	await cleanupUsersByPrefix(request, PREFIX);
});

test.describe("The site studio", () => {
	// One pass over the studio is a dev server, an astro build and a live fetch,
	// and the preview's recovery ladder is walked before a case gives up.
	test.setTimeout(900_000);

	// The browser signs in for itself and the API context is a separate cookie
	// jar, so the jar the assertions read is refreshed per test instead of
	// trusting the worker's first login.
	test.beforeEach(async ({ request }) => {
		await authRequest(request);
	});

	test("the studio shows the preview, the page strip and the assistant", async ({
		page,
		request,
	}) => {
		const current = requireSite();
		await signIn(page);
		await page.goto(studioUrl());

		// The studio is the tab the URL lands on, and its header names the site.
		await expect(
			page.getByRole("link", { name: "Studio" }).first(),
		).toBeVisible();
		await expect(page.getByRole("heading", { name: SITE_NAME })).toBeVisible();
		await expect(
			page.getByRole("button", { name: "Publish" }).first(),
		).toBeVisible();

		// The page strip lists what the workspace answers at.
		const pages = await listSitePages(request, projectId, current.id);
		await expect(page.getByRole("button", { name: "New page" })).toBeVisible();
		for (const entry of pages.slice(0, 3)) {
			await expect(
				page.getByText(entry.route, { exact: true }).first(),
			).toBeVisible();
		}

		// The assistant lives next to the preview, and the preview is a real
		// frame. The pane is recognised by what it hosts rather than by the word
		// "Assistant": at this width the narrow layout's switch is in the DOM but
		// hidden, and a text match would land on it.
		await expect(page.getByRole("button", { name: "New chat" })).toBeVisible();
		// The first bring-up of a fresh workspace also installs its dependencies,
		// which is minutes rather than the seconds every later one takes.
		const frame = page.frameLocator("iframe").first();
		await expect(frame.locator("body")).toBeVisible({ timeout: 420_000 });

		// Narrow screens stack the two panes behind a switch instead of showing
		// both, and the page does not scroll sideways.
		await page.setViewportSize({ width: 720, height: 900 });
		await expect(
			page.getByRole("button", { name: "Assistant" }).first(),
		).toBeVisible();
		await expect(
			page.getByRole("button", { name: "Preview" }).first(),
		).toBeVisible();
		expect(
			await page.evaluate(
				() => document.documentElement.scrollWidth <= window.innerWidth,
			),
		).toBe(true);
		await page.setViewportSize({ width: 1280, height: 720 });
	});

	test("a page created from the strip answers in the preview", async ({
		page,
		request,
	}) => {
		const current = requireSite();
		const route = `e2e-page-${RUN_ID.toLowerCase()}`;
		await signIn(page);
		await page.goto(studioUrl());

		await page.getByRole("button", { name: "New page" }).click();
		const dialog = page.getByRole("dialog");
		await expect(dialog).toBeVisible();
		await dialog.getByLabel("Title").fill("E2E Check Page");
		await dialog.getByLabel("Route").fill(route);
		await dialog.getByRole("button", { name: "Create page" }).click();

		await expect
			.poll(
				async () =>
					(await listSitePages(request, projectId, current.id)).some(
						(p) => p.route === `/${route}`,
					),
				{ timeout: 120_000, intervals: [3_000] },
			)
			.toBe(true);

		// The strip follows the new route and the frame loads the new document.
		await expect(page.getByText(`/${route}`).first()).toBeVisible({
			timeout: 60_000,
		});
	});

	test("a clicked field is edited in place, published and served", async ({
		page,
		request,
	}) => {
		const current = requireSite();
		await signIn(page);
		await page.goto(studioUrl());

		// Only a template page carries the markers, and the strip's pill is what
		// points the iframe at it — the starter's home page is the owner's file.
		const created = `e2e-page-${RUN_ID.toLowerCase()}`;
		await page.getByRole("button", { name: created }).first().click();
		const { frame, marker } = await waitForEditableField(page);
		const address = await marker.getAttribute("data-paca-field");
		expect(address).toBeTruthy();

		await marker.click();
		const editor = page.getByRole("dialog");
		await expect(editor).toBeVisible();
		const value = `E2E ${RUN_ID}`;
		await editor.locator("input, textarea").first().fill(value);
		await editor.getByRole("button", { name: "Save" }).click();
		await expect(editor).toBeHidden({ timeout: 120_000 });

		// The dev server recompiles and the content layer re-reads the entry, so
		// the frame itself is the proof the write landed — reloaded if it is
		// still holding the document from before the save.
		await expect
			.poll(
				async () => {
					const seen = await frame
						.getByText(value)
						.first()
						.isVisible()
						.catch(() => false);
					if (!seen) {
						await page.getByRole("button", { name: "Reload" }).click();
					}
					return seen;
				},
				{ timeout: 240_000, intervals: [5_000] },
			)
			.toBe(true);

		// A saved field is a commit, and a commit is an auto-publish. An idle ledger is
		// not the finish line: the pass that will carry this commit is armed seconds
		// after the save, so the honest condition is the *live* commit equaling HEAD
		// with nothing in flight.
		await expect
			.poll(
				async () => {
					const status = await requestStatus(request);
					return (
						!!status &&
						status.published &&
						!!status.head_sha &&
						status.published_sha === status.head_sha &&
						!status.active_deploy
					);
				},
				{ timeout: 420_000, intervals: [5_000] },
			)
			.toBe(true);

		const status = await requestStatus(request);
		const deploys = await listDeploys(request, projectId, current.id);
		expect(deploys.some((d) => d.status === "success")).toBe(true);

		// And the live address serves what was typed. The edited field lives on
		// the page the strip created, so that route is what has to answer: the
		// site's root belongs to whatever `src/pages/index.astro` the workspace
		// already had, and the kit deliberately does not displace an owner's file.
		const publicUrl = (status as E2EPublishStatus).public_url;
		expect(publicUrl).toBeTruthy();
		const root = await fetchPublic(request, publicUrl);
		expect(root.ok, `public address ${publicUrl}: ${root.attempts}`).toBe(true);
		const served = await fetchPublic(
			request,
			`${rootUrl(publicUrl)}/${created}`,
		);
		expect(
			served.ok,
			`public page ${rootUrl(publicUrl)}/${created}: ${served.attempts}`,
		).toBe(true);
		expect(served.text).toContain(value);
	});

	test("version history rolls the site back to an earlier publish", async ({
		page,
		request,
	}) => {
		const current = requireSite();
		const before = await listDeploys(request, projectId, current.id);
		const succeeded = before.filter((d) => d.status === "success");
		test.skip(
			succeeded.length < 2,
			`only ${succeeded.length} successful publish(es) on record — nothing to roll back to`,
		);
		const initial = await requestStatus(request);
		const headBefore = initial?.head_sha ?? "";
		const publishedBefore = initial?.published_sha ?? "";
		// The oldest shipped version the site does not serve right now. Rows can share
		// a commit — a retried pass ships the same tree twice — and rolling back to
		// the commit that is already live would move nothing to assert.
		const target = [...succeeded]
			.reverse()
			.find((d) => d.commit_sha && d.commit_sha !== publishedBefore);
		if (!target) {
			test.skip(
				true,
				`every shipped version carries the live commit ${publishedBefore} — nothing to roll back to`,
			);
			return;
		}

		await signIn(page);
		await page.goto(studioUrl());
		await page.getByRole("button", { name: "Version history" }).click();
		const sheet = page
			.getByRole("dialog")
			.filter({ hasText: "Version history" });
		await expect(sheet).toBeVisible();
		// The row is clicked by the commit it names rather than by its position: the
		// ledger holds several rows per commit once a pass has been retried.
		const row = sheet
			.getByRole("listitem")
			.filter({ hasText: target.commit_sha.slice(0, 7) })
			.first();
		await expect(row).toBeVisible();
		await row.getByRole("button", { name: "Roll back" }).click();
		// The confirmation is an alert dialog rather than a second sheet, and its
		// body names the commit the site moves to — which proves the row clicked
		// was the one the ledger says to return to.
		const confirm = page.getByRole("alertdialog");
		await expect(confirm.getByText("Roll back to this version?")).toBeVisible();
		await expect(confirm).toContainText(target.commit_sha.slice(0, 7));
		await confirm.getByRole("button", { name: "Roll back" }).click();

		// The rollback is itself a publish pass. Waiting for the ledger to *idle* is
		// not that wait: a click returns before the API has recorded the row, so an
		// idle ledger can simply be the one from a moment too early. The pass is
		// therefore awaited by the row it has to produce — and its commit is the one
		// the row named, so nothing here can land on a different version's pass.
		await expect
			.poll(
				async () =>
					(await listDeploys(request, projectId, current.id)).find(
						(d) => d.trigger === "rollback" && d.rollback_of === target.id,
					)?.status ?? "unrecorded",
				{ timeout: 300_000, intervals: [3_000] },
			)
			.toBe("success");

		const after = await listDeploys(request, projectId, current.id);
		const rolled = after.find(
			(d) => d.trigger === "rollback" && d.rollback_of === target.id,
		);
		expect(rolled, "the ledger recorded no rollback pass").toBeTruthy();
		expect(rolled?.commit_sha).toBe(target.commit_sha);
		expect(rolled?.status).toBe("success");

		// A rollback moves what the site *serves*, not what the owner has: the older
		// commit is checked out in a detached worktree beside the workspace, so HEAD
		// keeps the newer commits. The sheet's own copy says exactly this.
		const status = await requestStatus(request);
		expect(status?.published_sha).toBe(target.commit_sha);
		expect(status?.head_sha).toBe(headBefore);
		expect(status?.published).toBe(true);
		expect(after.some((d) => d.id === status?.last_deploy?.id)).toBe(true);

		// And the address still answers after the older tree went live.
		const live = await fetchPublic(request, status?.public_url ?? "");
		expect(live.ok, `public address after the rollback: ${live.attempts}`).toBe(
			true,
		);
	});

	test("the header reports the workspace against the live address", async ({
		page,
		request,
	}) => {
		requireSite();
		const status = await requestStatus(request);
		test.skip(!status, "publish-status is not readable on this stack");
		const label = status?.active_deploy
			? "Publishing"
			: status?.published && !status?.needs_publish
				? "Published"
				: status?.published
					? "Unpublished changes"
					: "Never published";
		await signIn(page);
		await page.goto(studioUrl());
		await expect(page.getByText(label).first()).toBeVisible({
			timeout: 60_000,
		});
	});

	test("the assistant pane starts a conversation for this site's workspace", async ({
		page,
		request,
	}) => {
		const current = requireSite();
		test.skip(
			!current.environment_id,
			"the site never received an environment to talk to",
		);
		// The composer needs someone to talk to: one agent in the project is what
		// the pane's "Auto" resolves to. The turn itself is not driven here — an
		// agent's reply needs a real provider, and conversations.spec.ts owns that
		// transport. What belongs to the studio is the hand-over it performs.
		await createProjectAgent(request, projectId, `${PREFIX}A${RUN_ID}`, "llm");

		await signIn(page);
		await page.goto(studioUrl());
		const instruction = `E2E studio turn ${RUN_ID}`;
		const box = page.getByRole("textbox", { name: "What to change" });
		await expect(box).toBeVisible({ timeout: 120_000 });
		await box.fill(instruction);
		await page.getByRole("button", { name: "Send to agent" }).click();

		// The conversation opens in place — the studio's own URL names it, because
		// leaving the preview to chat would undo the reason the pane exists.
		await expect(page).toHaveURL(/chat=[0-9a-f-]{36}/, { timeout: 120_000 });
		await expect(page.getByText(instruction).first()).toBeVisible();

		// And the session is bound to this site's environment, which is what keeps
		// two sites of one project from sharing one assistant.
		const chatId = new URL(page.url()).searchParams.get("chat") ?? "";
		expect(chatId).toBeTruthy();
		const response = await request.get(
			`${API_URL}/projects/${projectId}/conversations/${chatId}`,
		);
		expect(
			response.ok(),
			`conversation read: ${response.status()}`,
		).toBeTruthy();
		expect((await response.json()).data.environment_id).toBe(
			current.environment_id,
		);

		// And the way back to a fresh request. The pane now has history, which is
		// exactly where "start a new chat" used to fail: with no id in the URL it
		// falls back to the newest conversation, so the composer the button
		// promises never appears. A suite on a fresh project starts with no
		// history at all and cannot see that.
		await page.getByRole("button", { name: "New chat" }).click();
		await expect(box).toBeVisible();
		await expect(page).not.toHaveURL(/chat=[0-9a-f-]{36}/);
	});
});
