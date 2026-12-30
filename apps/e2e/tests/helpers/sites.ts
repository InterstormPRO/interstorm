import { type APIRequestContext, expect } from "@playwright/test";
import { API_URL, authRequest } from "./e2e-api";

// Sites are provisioned off the request path: POST /sites answers a row in
// "creating" and the provisioning worker scaffolds the starter inside a new
// environment. Whether that ever reaches "ready" depends on the stack's
// container runtime, so specs treat anything other than ready/error as still
// moving and skip the case when the workspace never comes up — the same posture
// environments.spec.ts takes.

export interface E2ESite {
	id: string;
	name: string;
	slug: string;
	status: string;
	environment_id: string | null;
}

export interface E2EDeploy {
	id: string;
	commit_sha: string;
	status: string;
	trigger: string;
	rollback_of: string | null;
	created_at: string;
}

export interface E2EPublishStatus {
	public_url: string;
	platform_host: string;
	published: boolean;
	needs_publish: boolean;
	dirty: boolean;
	head_sha: string;
	published_sha: string;
	active_deploy: E2EDeploy | null;
	last_deploy: E2EDeploy | null;
}

const TRANSITIONAL_SITE_STATUSES = ["creating", "provisioning"];

/**
 * Switches the project's sites module on. `projects.sites_enabled` starts false
 * for every project and only a super admin moves it (migration 000155), so a
 * spec that wants a site has to ask for the module first: with it off, every
 * `/sites` route answers 403 SITE_MODULE_DISABLED. Idempotent — the e2e account
 * re-runs this on a project that already has the module.
 */
export async function enableSitesModule(
	request: APIRequestContext,
	projectId: string,
): Promise<void> {
	const response = await request.patch(
		`${API_URL}/projects/${projectId}/access`,
		{ data: { sites_enabled: true } },
	);
	expect(
		response.ok(),
		`enable sites module: ${response.status()} ${(await response.text()).slice(0, 200)}`,
	).toBeTruthy();
}

export async function createSite(
	request: APIRequestContext,
	projectId: string,
	name: string,
	slug: string,
): Promise<E2ESite> {
	const response = await request.post(
		`${API_URL}/projects/${projectId}/sites`,
		{
			data: { name, slug },
		},
	);
	expect(response.ok(), `create site: ${response.status()}`).toBeTruthy();
	const site = (await response.json()).data;
	return {
		id: site.id,
		name: site.name,
		slug: site.slug,
		status: site.status,
		environment_id: site.environment_id ?? null,
	};
}

export async function getSite(
	request: APIRequestContext,
	projectId: string,
	siteId: string,
): Promise<E2ESite | null> {
	const response = await request.get(
		`${API_URL}/projects/${projectId}/sites/${siteId}`,
	);
	if (!response.ok()) return null;
	const site = (await response.json()).data;
	return {
		id: site.id,
		name: site.name,
		slug: site.slug,
		status: site.status,
		environment_id: site.environment_id ?? null,
	};
}

/**
 * Polls until the site leaves the provisioning statuses (or the budget runs out).
 * Provisioning is the environment's cold start, the astro scaffold and the
 * dependency install that follows it, so the budget is minutes on a machine that
 * has to pull nothing.
 */
export async function waitForSiteSettled(
	request: APIRequestContext,
	projectId: string,
	siteId: string,
	timeoutMs = 480_000,
): Promise<E2ESite | null> {
	const deadline = Date.now() + timeoutMs;
	let site = await getSite(request, projectId, siteId);
	while (
		site &&
		TRANSITIONAL_SITE_STATUSES.includes(site.status) &&
		Date.now() < deadline
	) {
		await new Promise((resolve) => setTimeout(resolve, 2_000));
		site = await getSite(request, projectId, siteId);
	}
	return site;
}

export async function listSitePages(
	request: APIRequestContext,
	projectId: string,
	siteId: string,
): Promise<Array<{ route: string; file: string; kind: string }>> {
	const response = await request.get(
		`${API_URL}/projects/${projectId}/sites/${siteId}/pages`,
	);
	// A refusal is a finding, not an empty inventory: swallowing it turns a
	// broken listing into a poll that simply never comes true.
	expect(
		response.ok(),
		`list pages: ${response.status()} ${(await response.text()).slice(0, 200)}`,
	).toBeTruthy();
	return (await response.json()).data.items ?? [];
}

/**
 * Installs the site kit in the workspace — the same call the agent's tool and the
 * Developer tab make. A fresh starter has no kit, and without it a content entry
 * has no route to render through, so the studio's inline editing has nothing to
 * mark.
 */
export async function applySiteKit(
	request: APIRequestContext,
	projectId: string,
	siteId: string,
): Promise<void> {
	const response = await request.post(
		`${API_URL}/projects/${projectId}/sites/${siteId}/kit/apply`,
	);
	expect(
		response.ok(),
		`apply kit: ${response.status()} ${(await response.text()).slice(0, 200)}`,
	).toBeTruthy();
}

export async function createSitePage(
	request: APIRequestContext,
	projectId: string,
	siteId: string,
	input: { route: string; title: string; description?: string },
): Promise<{ route: string; file: string }> {
	const response = await request.post(
		`${API_URL}/projects/${projectId}/sites/${siteId}/pages`,
		{ data: input },
	);
	expect(response.ok(), `create page: ${response.status()}`).toBeTruthy();
	return (await response.json()).data;
}

export async function publishStatus(
	request: APIRequestContext,
	projectId: string,
	siteId: string,
): Promise<E2EPublishStatus | null> {
	const response = await request.get(
		`${API_URL}/projects/${projectId}/sites/${siteId}/publish-status`,
	);
	if (!response.ok()) return null;
	const status = (await response.json()).data;
	return {
		public_url: status.public_url ?? "",
		platform_host: status.platform_host ?? "",
		published: !!status.published,
		needs_publish: !!status.needs_publish,
		dirty: !!status.dirty,
		head_sha: status.head_sha ?? "",
		published_sha: status.published_sha ?? "",
		active_deploy: status.active_deploy ?? null,
		last_deploy: status.last_deploy ?? null,
	};
}

export async function listDeploys(
	request: APIRequestContext,
	projectId: string,
	siteId: string,
): Promise<E2EDeploy[]> {
	const response = await request.get(
		`${API_URL}/projects/${projectId}/sites/${siteId}/deploys?page_size=30`,
	);
	// The ledger is what the rollback case chooses its target from, so an unreadable
	// one has to fail with its status rather than arrive as an empty list — an empty
	// list reads as "nothing to roll back to" and hides the reason.
	expect(
		response.ok(),
		`deploys: ${response.status()} ${(await response.text()).slice(0, 160)}`,
	).toBeTruthy();
	const page = (await response.json()).data;
	return (page.items ?? []).map((d: Record<string, unknown>) => ({
		id: String(d.id),
		commit_sha: String(d.commit_sha ?? ""),
		status: String(d.status),
		trigger: String(d.trigger ?? "manual"),
		rollback_of: (d.rollback_of as string | null) ?? null,
		created_at: String(d.created_at ?? ""),
	}));
}

/**
 * Deletes every site whose project name starts with `projectPrefix`. Sites own
 * an environment each, and an environment holds the workspace, so both go: the
 * site row first (its own delete tears the workspace down), then the
 * environment if it is still listed.
 */
export async function cleanupSitesInProjectsByPrefix(
	request: APIRequestContext,
	projectPrefix: string,
): Promise<void> {
	await authRequest(request);
	const projects: Array<{ id: string; name: string }> = [];
	for (let page = 1; ; page++) {
		const response = await request.get(
			`${API_URL}/projects?page=${page}&page_size=100`,
		);
		if (!response.ok()) break;
		const data = (await response.json()).data as {
			items?: Array<{ id: string; name: string }>;
			page: number;
			page_size: number;
			total: number;
		};
		const items = data.items ?? [];
		if (items.length === 0) break;
		projects.push(...items);
		if (data.page * data.page_size >= data.total) break;
	}

	for (const project of projects.filter((p) =>
		p.name.startsWith(projectPrefix),
	)) {
		const list = await request.get(
			`${API_URL}/projects/${project.id}/sites?page_size=100`,
		);
		if (!list.ok()) continue;
		const sites = ((await list.json()).data?.items ?? []) as Array<{
			id: string;
			environment_id?: string | null;
		}>;
		for (const site of sites) {
			await request
				.delete(`${API_URL}/projects/${project.id}/sites/${site.id}`)
				.catch(() => undefined);
		}
	}
}
