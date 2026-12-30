import { describe, expect, it, vi } from "vitest";

import {
	getSiteTools,
	handleSiteTool,
	SITE_TOOL_NAMES,
} from "../../tools/site-tools.js";

const site = {
	id: "s1",
	project_id: "p1",
	name: "Alpha Site",
	slug: "alpha-site",
	starter: "minimal",
	repository_id: null,
	environment_id: null,
	status: "creating",
	ingest_node_id: null,
	error_message: null,
	created_by: null,
	created_at: "2026-12-14T00:00:00Z",
	updated_at: "2026-12-14T00:00:00Z",
};

function makeClient(overrides: Record<string, any> = {}) {
	return {
		listSites: vi.fn().mockResolvedValue({
			items: [
				{ ...site, status: "ready", environment_id: "e1" },
				{ ...site, id: "s2", name: "Beta", slug: "beta" },
			],
			total: 2,
			nextCursor: null,
		}),
		getSite: vi.fn().mockResolvedValue({ ...site, status: "ready" }),
		createSite: vi.fn().mockResolvedValue(site),
		duplicateSite: vi.fn().mockResolvedValue({
			...site,
			id: "s2",
			name: "Alpha Copy",
			slug: "alpha-copy",
		}),
		commitSiteWorkspace: vi
			.fn()
			.mockResolvedValue({ committed: true, sha: "abc123", pushed: true }),
		applySiteKit: vi.fn().mockResolvedValue({
			site: { ...site, status: "ready" },
			applied: true,
			installed: false,
			reason: "",
			detail: "",
			files: 9,
			forms: 1,
			site_collection: "wired",
		}),
		generateSiteImage: vi.fn().mockResolvedValue({
			name: "hero.png",
			url: "/images/hero.png",
			size: 2048,
		}),
		listSiteCollections: vi.fn().mockResolvedValue({
			collections: [
				{
					name: "posts",
					schema: {
						type: "object",
						properties: {
							title: { type: "string" },
							draft: { type: "boolean" },
							kind: { type: "string", enum: ["article", "note"] },
						},
						required: ["title"],
					},
					entry_paths: ["src/content/posts/hello.md"],
				},
			],
			dumped_at: "2026-12-18T00:00:00Z",
		}),
		getSiteEntry: vi.fn().mockResolvedValue({
			collection: "posts",
			path: "hello.md",
			data: { title: "Hello" },
		}),
		saveSiteEntry: vi.fn().mockResolvedValue({
			collection: "posts",
			path: "hello.md",
			data: { title: "Hello again" },
		}),
		listSiteForms: vi
			.fn()
			.mockResolvedValue([
				form,
				{ ...form, id: "f2", slug: "demo", name: "Demo request" },
			]),
		createSiteForm: vi.fn().mockResolvedValue(form),
		updateSiteForm: vi.fn().mockResolvedValue({ ...form, name: "Contact" }),
		setSiteFormDestination: vi.fn().mockResolvedValue({
			...form,
			destination_kind: "lead_task",
			has_token: true,
			webhook_path: "/api/v1/webhooks/automations/n1",
		}),
		listSiteFormDestinations: vi.fn().mockResolvedValue([
			{
				automation_id: "a1",
				name: "Onboarding",
				status: "active",
				webhook_nodes: [{ node_id: "n1" }],
			},
		]),
		listSitePages: vi.fn().mockResolvedValue([page]),
		createSitePage: vi.fn().mockResolvedValue(page),
		...overrides,
	} as any;
}

function siteTool(name: string) {
	return getSiteTools().find((tool) => tool.name === name) as any;
}

// The site's primary form as the API answers it — token included on purpose,
// because the client is what has to strip it.
const form = {
	id: "f1",
	site_id: "s1",
	slug: "main",
	name: "Main form",
	fields: [
		{ key: "name", label: "Name", type: "text", required: true },
		{
			key: "budget",
			label: "Budget",
			type: "select",
			options: ["small", "large"],
		},
	],
	submit_label: "Send",
	success_text: "Thanks!",
	destination_kind: "lead_task",
	lead_project_id: null,
	lead_tags: ["lead"],
	lead_assignee_id: null,
	automation_id: null,
	node_id: null,
	has_token: true,
	token: "secret-token",
	webhook_path: "/api/v1/webhooks/automations/n1",
	inbox_task_id: "t1",
	target_project_id: "p1",
	created_at: "2026-12-14T00:00:00Z",
	updated_at: "2026-12-14T00:00:00Z",
};

// One inventoried page as the walk reports it (dto.SitePageResponse): a
// template page, so its entry is the address the studio's inline editor saves
// to, and one custom page, whose text lives in an .astro file.
const page = {
	route: "/",
	file: "src/content/pages/home.json",
	kind: "template",
	entry: "home",
	editable: true,
	in_menu: true,
	locale: "",
	title: "Home",
	description: "Welcome to the site",
	updated_at: "2026-12-18T00:00:00Z",
	size: 4200,
};

const customPage = {
	...page,
	route: "/old",
	file: "src/pages/old.astro",
	kind: "custom",
	entry: "",
	editable: false,
	in_menu: false,
	title: "Old",
	description: "",
};

// ---------------------------------------------------------------------------
// getSiteTools
// ---------------------------------------------------------------------------

describe("getSiteTools", () => {
	it("returns exactly 17 tools", () => {
		expect(getSiteTools()).toHaveLength(17);
	});

	it("declares a tool for every name the router dispatches", () => {
		// A name in SITE_TOOL_NAMES without a tool here is invisible to an
		// agent; a tool missing from it throws "Unknown site tool" on call.
		expect(getSiteTools().map((tool) => tool.name)).toEqual([
			...SITE_TOOL_NAMES,
		]);
	});

	it("leads with list_sites, which is where every other tool's siteId comes from", () => {
		const tool = getSiteTools()[0];
		expect(tool.name).toBe("list_sites");
		const schema = tool.inputSchema as any;
		expect(schema.required).toEqual(["projectId"]);
		expect(Object.keys(schema.properties)).toEqual(
			expect.arrayContaining(["search", "statuses", "cursor", "pageSize"]),
		);
	});

	it("exposes get_site on the site coordinates alone", () => {
		expect(siteTool("get_site").inputSchema.required).toEqual([
			"projectId",
			"siteId",
		]);
	});

	it("includes create_site with required projectId, name and slug", () => {
		const tool = siteTool("create_site");
		expect(tool.name).toBe("create_site");
		const schema = tool.inputSchema as any;
		expect(schema.required).toEqual(["projectId", "name", "slug"]);
	});

	it("offers exactly the starters the site service supports", () => {
		const schema = siteTool("create_site").inputSchema as any;
		// Mirrors services/api/internal/service/site's supportedStarters:
		// anything else is refused with STARTER_UNSUPPORTED server-side.
		expect(schema.properties.starter.enum).toEqual([
			"minimal",
			"blog",
			"portfolio",
			"marks",
		]);
	});

	it("exposes commit_site needing only the site coordinates", () => {
		// The message is optional: the backend falls back to 'ai: update site'.
		expect(siteTool("commit_site").name).toBe("commit_site");
		expect(siteTool("commit_site").inputSchema.required).toEqual([
			"projectId",
			"siteId",
		]);
		// Stage 2: a commit needs no linked repository, and the agent is told so.
		expect(siteTool("commit_site").description).toContain("own git history");
		expect(siteTool("commit_site").description).not.toContain(
			"SITE_NO_REPOSITORY",
		);
	});

	it("exposes apply_site_kit on the site coordinates alone", () => {
		// No body at all: the kit's inputs are the workspace, not the caller.
		const tool = siteTool("apply_site_kit");
		expect(tool.name).toBe("apply_site_kit");
		expect(tool.inputSchema.required).toEqual(["projectId", "siteId"]);
	});

	it("tells the model a lead destination is bounded by the allow-list", () => {
		// The refusal codes are all an agent can act on: naming them is what stops
		// it retrying a routing nobody granted, and telling it the grant is not a
		// read keeps it from going looking in the receiver.
		const tool = siteTool("set_site_form_destination");
		expect(tool.description).toContain("cross-project allow-list");
		expect(tool.description).toContain("CROSS_PROJECT_ACCESS_DENIED");
		expect(tool.description).toContain("LEAD_ASSIGNEE_INVALID");
		expect(tool.description).toContain("LEAD_TASK_TYPE_INVALID");
		expect(tool.description).toContain("LEAD_DUE_DAYS_INVALID");
		expect(tool.description).toContain("LEAD_NOTIFY_EMAILS_INVALID");
		expect(tool.description).toContain("LEAD_NOTIFY_MAILBOX_MISSING");
		expect(
			(tool.inputSchema as any).properties.leadProjectId.description,
		).toContain("allow-list");
		expect(
			(tool.inputSchema as any).properties.taskTypeId.description,
		).toContain("LEAD_TASK_TYPE_INVALID");
		expect((tool.inputSchema as any).properties.dueDays.description).toContain(
			"LEAD_DUE_DAYS_INVALID",
		);
		expect(
			(tool.inputSchema as any).properties.notifyEmails.description,
		).toContain("LEAD_NOTIFY_MAILBOX_MISSING");
	});

	it("tells the model what a form's destination list holds and when it is empty", () => {
		const tool = siteTool("list_site_form_destinations");
		expect(tool.description).toContain("api_trigger");
		expect(tool.description).toContain("webhook");
		expect(tool.description).toContain("lead_task");
		expect(tool.description).toContain("never creates or changes anything");
		expect(tool.description).toContain("sites:read");
		expect(tool.description).toContain("SITE_MODULE_DISABLED");
	});

	it("names the module gate on the site reads an agent starts from", () => {
		for (const name of ["list_sites", "list_site_forms"]) {
			const description = siteTool(name).description;
			expect(description).toContain("sites:read");
			expect(description).toContain("SITE_MODULE_DISABLED");
		}
	});

	it("exposes generate_site_image with a required prompt", () => {
		expect(siteTool("generate_site_image").name).toBe("generate_site_image");
		expect(siteTool("generate_site_image").inputSchema.required).toEqual([
			"projectId",
			"siteId",
			"prompt",
		]);
	});

	it("exposes duplicate_site needing the source site and the copy's own slug", () => {
		expect(siteTool("duplicate_site").name).toBe("duplicate_site");
		// No starter: the copy always takes the source's.
		expect(
			siteTool("duplicate_site").inputSchema.properties.starter,
		).toBeUndefined();
		expect(siteTool("duplicate_site").inputSchema.required).toEqual([
			"projectId",
			"siteId",
			"name",
			"slug",
		]);
	});

	it("exposes the content trio on the collection and entry address", () => {
		expect(siteTool("list_site_collections").inputSchema.required).toEqual([
			"projectId",
			"siteId",
		]);
		expect(siteTool("read_site_entry").inputSchema.required).toEqual([
			"projectId",
			"siteId",
			"collection",
			"path",
		]);
		expect(siteTool("write_site_entry").inputSchema.required).toEqual([
			"projectId",
			"siteId",
			"collection",
			"path",
			"data",
		]);
	});
});

// ---------------------------------------------------------------------------
// handleSiteTool – list_sites / get_site
// ---------------------------------------------------------------------------

describe("handleSiteTool – list_sites", () => {
	it("reads the project's sites with the filters it was given", async () => {
		const client = makeClient();
		await handleSiteTool(
			"list_sites",
			{ projectId: "p1", search: "alpha", statuses: ["ready"], pageSize: 10 },
			client,
		);
		expect(client.listSites).toHaveBeenCalledWith("p1", {
			cursor: undefined,
			pageSize: 10,
			search: "alpha",
			statuses: ["ready"],
		});
	});

	it("drops empty filters instead of sending them", async () => {
		const client = makeClient();
		await handleSiteTool("list_sites", { projectId: "p1" }, client);
		expect(client.listSites).toHaveBeenCalledWith("p1", {
			cursor: undefined,
			pageSize: undefined,
		});
	});

	it("prints one line per site with the id the other tools need", async () => {
		const result = await handleSiteTool(
			"list_sites",
			{ projectId: "p1" },
			makeClient(),
		);
		const text = result.content[0].text;
		expect(text).toContain("Sites:");
		expect(text).toContain("Alpha Site");
		expect(text).toContain("id: s1");
		expect(text).toContain("Beta");
	});

	it("names the cursor when the project holds more pages", async () => {
		const client = makeClient({
			listSites: vi.fn().mockResolvedValue({
				items: [site],
				total: 60,
				nextCursor: "2",
			}),
		});
		const result = await handleSiteTool(
			"list_sites",
			{ projectId: "p1" },
			client,
		);
		expect(result.content[0].text).toContain(
			'list_sites again with cursor="2"',
		);
	});

	it("throws when the project is not named", async () => {
		await expect(
			handleSiteTool("list_sites", {}, makeClient()),
		).rejects.toThrow();
	});
});

describe("handleSiteTool – get_site", () => {
	it("reads one site by id and states its provisioning state", async () => {
		const client = makeClient();
		const result = await handleSiteTool(
			"get_site",
			{ projectId: "p1", siteId: "s1" },
			client,
		);
		expect(client.getSite).toHaveBeenCalledWith("p1", "s1");
		expect(result.content[0].text).toContain("Site: Alpha Site");
		expect(result.content[0].text).toContain("The site is ready");
	});

	it("surfaces the error reason of a site that never came up", async () => {
		const client = makeClient({
			getSite: vi.fn().mockResolvedValue({
				...site,
				status: "error",
				error_message: "starter scaffold timed out",
			}),
		});
		const result = await handleSiteTool(
			"get_site",
			{ projectId: "p1", siteId: "s1" },
			client,
		);
		expect(result.content[0].text).toContain("starter scaffold timed out");
	});

	it("throws when the site is not named", async () => {
		await expect(
			handleSiteTool("get_site", { projectId: "p1" }, makeClient()),
		).rejects.toThrow();
	});

	it("carries the form slugs a page can render", async () => {
		const client = makeClient();
		const result = await handleSiteTool(
			"get_site",
			{ projectId: "p1", siteId: "s1" },
			client,
		);
		const text = result.content[0].text;
		expect(text).toContain("Forms on this site: main, demo");
		expect(text).toContain('<LeadForm form="slug" />');
	});

	it("still answers when the forms cannot be read yet", async () => {
		// A provisioning site has no intake to list: the enrichment degrades
		// to the plain summary instead of failing the one-stop site read.
		const client = makeClient({
			listSiteForms: vi.fn().mockRejectedValue(new Error("not ready")),
		});
		const result = await handleSiteTool(
			"get_site",
			{ projectId: "p1", siteId: "s1" },
			client,
		);
		expect(result.content[0].text).toContain("Site: Alpha Site");
		expect(result.content[0].text).not.toContain("Forms on this site");
	});
});

// ---------------------------------------------------------------------------
// handleSiteTool – create_site
// ---------------------------------------------------------------------------

describe("handleSiteTool – create_site", () => {
	it("calls client.createSite with the wizard-shaped body", async () => {
		const client = makeClient();
		await handleSiteTool(
			"create_site",
			{ projectId: "p1", name: "Alpha Site", slug: "alpha-site" },
			client,
		);
		expect(client.createSite).toHaveBeenCalledWith({
			project_id: "p1",
			name: "Alpha Site",
			slug: "alpha-site",
			starter: undefined,
			repository_id: undefined,
		});
	});

	it("forwards starter and repositoryId when given", async () => {
		const client = makeClient();
		await handleSiteTool(
			"create_site",
			{
				projectId: "p1",
				name: "Alpha",
				slug: "alpha",
				starter: "blog",
				repositoryId: "r1",
			},
			client,
		);
		expect(client.createSite).toHaveBeenCalledWith({
			project_id: "p1",
			name: "Alpha",
			slug: "alpha",
			starter: "blog",
			repository_id: "r1",
		});
	});

	it("formats the site and says provisioning is in progress", async () => {
		const result = await handleSiteTool(
			"create_site",
			{ projectId: "p1", name: "Alpha Site", slug: "alpha-site" },
			makeClient(),
		);
		expect(result.content[0].text).toContain("Site created successfully");
		expect(result.content[0].text).toContain("Site: Alpha Site");
		expect(result.content[0].text).toContain("Provisioning is in progress");
	});

	it("reports a ready site as ready", async () => {
		const client = makeClient({
			createSite: vi
				.fn()
				.mockResolvedValue({ ...site, status: "ready", environment_id: "e1" }),
		});
		const result = await handleSiteTool(
			"create_site",
			{ projectId: "p1", name: "Alpha", slug: "alpha" },
			client,
		);
		expect(result.content[0].text).toContain("The site is ready");
	});

	it("surfaces the provisioning failure when the site ended in error", async () => {
		const client = makeClient({
			createSite: vi.fn().mockResolvedValue({
				...site,
				status: "error",
				error_message: "npm create astro failed",
			}),
		});
		const result = await handleSiteTool(
			"create_site",
			{ projectId: "p1", name: "Alpha", slug: "alpha" },
			client,
		);
		expect(result.content[0].text).toContain("npm create astro failed");
		expect(result.content[0].text).toContain("retried");
	});

	it("rejects a starter outside the supported set", async () => {
		await expect(
			handleSiteTool(
				"create_site",
				{
					projectId: "p1",
					name: "Alpha",
					slug: "alpha",
					starter: "docs",
				},
				makeClient(),
			),
		).rejects.toThrow();
	});

	it("throws ZodError when slug is missing", async () => {
		await expect(
			handleSiteTool(
				"create_site",
				{ projectId: "p1", name: "Alpha" },
				makeClient(),
			),
		).rejects.toThrow();
	});
});

// ---------------------------------------------------------------------------
// handleSiteTool – duplicate_site
// ---------------------------------------------------------------------------

describe("handleSiteTool – duplicate_site", () => {
	it("posts the copy to the source site's duplicate route", async () => {
		const client = makeClient();
		await handleSiteTool(
			"duplicate_site",
			{
				projectId: "p1",
				siteId: "s1",
				name: "Alpha Copy",
				slug: "alpha-copy",
				repositoryId: "r2",
			},
			client,
		);
		expect(client.duplicateSite).toHaveBeenCalledWith({
			project_id: "p1",
			site_id: "s1",
			name: "Alpha Copy",
			slug: "alpha-copy",
			repository_id: "r2",
		});
	});

	it("formats the copy as a new queued site", async () => {
		const result = await handleSiteTool(
			"duplicate_site",
			{ projectId: "p1", siteId: "s1", name: "Alpha Copy", slug: "alpha-copy" },
			makeClient(),
		);
		expect(result.content[0].text).toContain("Site duplicated successfully");
		expect(result.content[0].text).toContain("Site: Alpha Copy");
		expect(result.content[0].text).toContain("Provisioning is in progress");
	});

	it("says the copy shares nothing with the original's traffic", async () => {
		const result = await handleSiteTool(
			"duplicate_site",
			{ projectId: "p1", siteId: "s1", name: "Alpha Copy", slug: "alpha-copy" },
			makeClient(),
		);
		// Decision 12: a duplicate must never steal the original's domain or
		// lead intake, and the agent has to say so rather than imply a mirror.
		expect(result.content[0].text).toContain("own lead intake");
	});

	it("throws when the source site is not named", async () => {
		await expect(
			handleSiteTool(
				"duplicate_site",
				{ projectId: "p1", name: "Copy", slug: "copy" },
				makeClient(),
			),
		).rejects.toThrow();
	});
});

// ---------------------------------------------------------------------------
// handleSiteTool – commit_site
// ---------------------------------------------------------------------------

describe("handleSiteTool – commit_site", () => {
	it("posts the commit to the site's commit route", async () => {
		const client = makeClient();
		await handleSiteTool(
			"commit_site",
			{ projectId: "p1", siteId: "s1", message: "ai: new hero" },
			client,
		);
		expect(client.commitSiteWorkspace).toHaveBeenCalledWith(
			"p1",
			"s1",
			"ai: new hero",
		);
	});

	it("sends an empty message when none is given", async () => {
		const client = makeClient();
		await handleSiteTool(
			"commit_site",
			{ projectId: "p1", siteId: "s1" },
			client,
		);
		expect(client.commitSiteWorkspace).toHaveBeenCalledWith(
			"p1",
			"s1",
			undefined,
		);
	});

	it("reports the commit and whether it reached the mirror", async () => {
		const result = await handleSiteTool(
			"commit_site",
			{ projectId: "p1", siteId: "s1" },
			makeClient(),
		);
		expect(result.content[0].text).toContain("committed as abc123");
		expect(result.content[0].text).toContain("mirror");
	});

	it("says nothing was committed on a clean workspace", async () => {
		const client = makeClient({
			commitSiteWorkspace: vi
				.fn()
				.mockResolvedValue({ committed: false, sha: "", pushed: false }),
		});
		const result = await handleSiteTool(
			"commit_site",
			{ projectId: "p1", siteId: "s1" },
			client,
		);
		expect(result.content[0].text).toContain("Nothing to commit");
		expect(result.content[0].text).not.toContain("abc123");
	});

	it("throws when siteId is missing", async () => {
		await expect(
			handleSiteTool("commit_site", { projectId: "p1" }, makeClient()),
		).rejects.toThrow();
	});
});

// ---------------------------------------------------------------------------
// handleSiteTool – apply_site_kit
// ---------------------------------------------------------------------------

describe("handleSiteTool – apply_site_kit", () => {
	it("posts the kit apply to the site's kit route", async () => {
		const client = makeClient();
		await handleSiteTool(
			"apply_site_kit",
			{ projectId: "p1", siteId: "s1" },
			client,
		);
		expect(client.applySiteKit).toHaveBeenCalledWith("p1", "s1");
	});

	it("says the chrome was written and counts what it wrote", async () => {
		const result = await handleSiteTool(
			"apply_site_kit",
			{ projectId: "p1", siteId: "s1" },
			makeClient(),
		);
		const text = result.content[0].text;
		expect(text).toContain(
			"Site kit written into src/paca-kit: 9 file(s) changed by this pass",
		);
		expect(text).toContain("1 lead form(s)");
		expect(text).toContain("is now wired");
	});

	it("says the kit was already in the tree when nothing was rewritten", async () => {
		const client = makeClient({
			applySiteKit: vi.fn().mockResolvedValue({
				site: { ...site, status: "ready" },
				applied: true,
				installed: true,
				reason: "",
				detail: "",
				files: 0,
				forms: 1,
				site_collection: "already",
			}),
		});
		const result = await handleSiteTool(
			"apply_site_kit",
			{ projectId: "p1", siteId: "s1" },
			client,
		);
		expect(result.content[0].text).toContain(
			"Site kit already in the tree and verified: 0 file(s) changed by this pass",
		);
		expect(result.content[0].text).toContain("was already wired");
	});

	it("names the posture that refused the kit instead of throwing", async () => {
		const client = makeClient({
			applySiteKit: vi.fn().mockResolvedValue({
				site: { ...site, status: "creating" },
				applied: false,
				installed: false,
				reason: "not-ready",
				detail: "site is provisioning",
				files: 0,
				forms: 0,
				site_collection: "skipped:no-workspace",
			}),
		});
		const result = await handleSiteTool(
			"apply_site_kit",
			{ projectId: "p1", siteId: "s1" },
			client,
		);
		const text = result.content[0].text;
		expect(text).toContain(
			"Site kit not applied (not-ready): site is provisioning",
		);
		// A refused apply still reports the site, because that is what the
		// agent needs to decide whether to wait or to retry.
		expect(text).toContain("Alpha Site");
	});

	// The brand block is what makes a kit apply legible: the agent asked for
	// chrome and gets the palette the pages now build on.
	it("prints the site's brand block alongside the kit answer", async () => {
		const client = makeClient({
			applySiteKit: vi.fn().mockResolvedValue({
				site: {
					...site,
					status: "ready",
					branding: { brand: "#1d4ed8", fonts: { body: "Inter" } },
					themes_enabled: true,
					favicon_url: "/api/v1/sites/s1/favicon",
				},
				applied: true,
				installed: true,
				reason: "",
				detail: "",
				files: 0,
				forms: 1,
				site_collection: "wired",
			}),
		});
		const result = await handleSiteTool(
			"apply_site_kit",
			{ projectId: "p1", siteId: "s1" },
			client,
		);
		const text = result.content[0].text;
		expect(text).toContain("Brand: brand #1d4ed8 | fonts: body Inter");
		expect(text).toContain("theme switch: on");
		expect(text).toContain("favicon: /api/v1/sites/s1/favicon");
	});

	it("throws when siteId is missing", async () => {
		await expect(
			handleSiteTool("apply_site_kit", { projectId: "p1" }, makeClient()),
		).rejects.toThrow();
	});
});

// ---------------------------------------------------------------------------
// handleSiteTool – generate_site_image
// ---------------------------------------------------------------------------

describe("handleSiteTool – generate_site_image", () => {
	it("forwards prompt, name and size", async () => {
		const client = makeClient();
		await handleSiteTool(
			"generate_site_image",
			{
				projectId: "p1",
				siteId: "s1",
				prompt: "a lighthouse at dusk",
				name: "hero.png",
				size: "1024x1024",
			},
			client,
		);
		expect(client.generateSiteImage).toHaveBeenCalledWith("p1", "s1", {
			prompt: "a lighthouse at dusk",
			name: "hero.png",
			size: "1024x1024",
		});
	});

	it("formats the returned url so the agent cites the real filename", async () => {
		const result = await handleSiteTool(
			"generate_site_image",
			{ projectId: "p1", siteId: "s1", prompt: "a lighthouse at dusk" },
			makeClient(),
		);
		expect(result.content[0].text).toContain(
			"Image generated into the site library",
		);
		expect(result.content[0].text).toContain("URL: /images/hero.png");
	});

	it("throws when the prompt is missing", async () => {
		await expect(
			handleSiteTool(
				"generate_site_image",
				{ projectId: "p1", siteId: "s1" },
				makeClient(),
			),
		).rejects.toThrow();
	});
});

// ---------------------------------------------------------------------------
// handleSiteTool – the CMS content trio
// ---------------------------------------------------------------------------

describe("handleSiteTool – list_site_collections", () => {
	it("prints each collection with the fields its schema enforces", async () => {
		const client = makeClient();
		const result = await handleSiteTool(
			"list_site_collections",
			{ projectId: "p1", siteId: "s1" },
			client,
		);
		expect(client.listSiteCollections).toHaveBeenCalledWith("p1", "s1");
		const text = result.content[0].text;
		expect(text).toContain("Collection: posts");
		// required first, optional prefixed, enum values spelled out
		expect(text).toContain("title: string");
		expect(text).toContain("?draft: boolean");
		expect(text).toContain("kind: article|note");
		expect(text).toContain("src/content/posts/hello.md");
	});

	it("says there is nothing to edit rather than leaving an empty answer", async () => {
		const client = makeClient({
			listSiteCollections: vi.fn().mockResolvedValue({ collections: [] }),
		});
		const result = await handleSiteTool(
			"list_site_collections",
			{ projectId: "p1", siteId: "s1" },
			client,
		);
		expect(result.content[0].text).toContain("no content collections yet");
	});
});

describe("handleSiteTool – read_site_entry", () => {
	it("reads the entry and says the markdown body is not in the payload", async () => {
		const client = makeClient();
		const result = await handleSiteTool(
			"read_site_entry",
			{ projectId: "p1", siteId: "s1", collection: "posts", path: "hello.md" },
			client,
		);
		expect(client.getSiteEntry).toHaveBeenCalledWith(
			"p1",
			"s1",
			"posts",
			"hello.md",
		);
		expect(result.content[0].text).toContain('"title": "Hello"');
		expect(result.content[0].text).toContain("read it from the site workspace");
	});

	it("throws when the entry path is missing", async () => {
		await expect(
			handleSiteTool(
				"read_site_entry",
				{ projectId: "p1", siteId: "s1", collection: "posts" },
				makeClient(),
			),
		).rejects.toThrow();
	});
});

describe("handleSiteTool – write_site_entry", () => {
	it("saves the data the agent composed", async () => {
		const client = makeClient();
		const result = await handleSiteTool(
			"write_site_entry",
			{
				projectId: "p1",
				siteId: "s1",
				collection: "posts",
				path: "hello.md",
				data: { title: "Hello again" },
			},
			client,
		);
		expect(client.saveSiteEntry).toHaveBeenCalledWith(
			"p1",
			"s1",
			"posts",
			"hello.md",
			{ title: "Hello again" },
		);
		expect(result.content[0].text).toContain("Entry saved");
		expect(result.content[0].text).toContain('"title": "Hello again"');
	});

	it("refuses a payload that is not an object", async () => {
		await expect(
			handleSiteTool(
				"write_site_entry",
				{
					projectId: "p1",
					siteId: "s1",
					collection: "posts",
					path: "hello.md",
					data: "Hello again",
				},
				makeClient(),
			),
		).rejects.toThrow();
	});
});

// ---------------------------------------------------------------------------
// handleSiteTool – named forms
// ---------------------------------------------------------------------------

describe("handleSiteTool – named forms", () => {
	it("lists the site's forms with the slug a page renders them under", async () => {
		const client = makeClient();
		const result = await handleSiteTool(
			"list_site_forms",
			{ projectId: "p1", siteId: "s1" },
			client,
		);
		expect(client.listSiteForms).toHaveBeenCalledWith("p1", "s1");
		const text = result.content[0].text;
		expect(text).toContain("main");
		expect(text).toContain("Demo request");
		// The primary form is called out, since /leads is served from it.
		expect(text).toContain("primary");
	});

	it("says so when a site has no forms instead of an empty list", async () => {
		const client = makeClient({
			listSiteForms: vi.fn().mockResolvedValue([]),
		});
		const result = await handleSiteTool(
			"list_site_forms",
			{ projectId: "p1", siteId: "s1" },
			client,
		);
		expect(result.content[0].text).toContain("no forms yet");
	});

	it("never repeats the webhook credential in an answer", async () => {
		const client = makeClient({
			listSiteForms: vi.fn().mockResolvedValue([form]),
		});
		const result = await handleSiteTool(
			"list_site_forms",
			{ projectId: "p1", siteId: "s1" },
			client,
		);
		// The tool's own mock hands the API's shape over, token included: what
		// matters is that no formatter prints it.
		expect(result.content[0].text).not.toContain("secret-token");
		expect(result.content[0].text).toContain("Every form has its intake");
	});

	it("creates a form and points at the destination write that follows", async () => {
		const client = makeClient();
		const result = await handleSiteTool(
			"create_site_form",
			{
				projectId: "p1",
				siteId: "s1",
				slug: "demo",
				name: "Demo request",
				fields: [
					{ key: "email", label: "Email", type: "email", required: true },
				],
				submitLabel: "Request",
			},
			client,
		);
		expect(client.createSiteForm).toHaveBeenCalledWith("p1", "s1", {
			slug: "demo",
			name: "Demo request",
			fields: [{ key: "email", label: "Email", type: "email", required: true }],
			submitLabel: "Request",
			successText: undefined,
		});
		const text = result.content[0].text;
		expect(text).toContain("Form created");
		expect(text).toContain('<LeadForm form="main" />');
		expect(text).toContain("set_site_form_destination");
	});

	it("refuses a slug that is not URL-safe", async () => {
		await expect(
			handleSiteTool(
				"create_site_form",
				{ projectId: "p1", siteId: "s1", slug: "Demo Request", name: "Demo" },
				makeClient(),
			),
		).rejects.toThrow();
	});

	it("refuses a field type the domain does not know", async () => {
		await expect(
			handleSiteTool(
				"create_site_form",
				{
					projectId: "p1",
					siteId: "s1",
					slug: "demo",
					name: "Demo",
					fields: [{ key: "photo", label: "Photo", type: "file" }],
				},
				makeClient(),
			),
		).rejects.toThrow();
	});

	it("updates a form and warns that the field list is replaced whole", async () => {
		const client = makeClient();
		const result = await handleSiteTool(
			"update_site_form",
			{
				projectId: "p1",
				siteId: "s1",
				formId: "f1",
				slug: "main",
				name: "Contact",
				fields: [{ key: "email", label: "Email", type: "email" }],
			},
			client,
		);
		expect(client.updateSiteForm).toHaveBeenCalledWith(
			"p1",
			"s1",
			"f1",
			expect.objectContaining({ slug: "main", name: "Contact" }),
		);
		expect(result.content[0].text).toContain("fields left out are gone");
	});

	it("lists the automations a form can feed with their webhook nodes", async () => {
		const client = makeClient();
		const result = await handleSiteTool(
			"list_site_form_destinations",
			{ projectId: "p1", siteId: "s1" },
			client,
		);
		expect(client.listSiteFormDestinations).toHaveBeenCalledWith("p1", "s1");
		const text = result.content[0].text;
		expect(text).toContain("Onboarding");
		expect(text).toContain("a1");
		expect(text).toContain("n1");
	});

	it("says what to do when the project has no automations", async () => {
		const client = makeClient({
			listSiteFormDestinations: vi.fn().mockResolvedValue([]),
		});
		const result = await handleSiteTool(
			"list_site_form_destinations",
			{ projectId: "p1", siteId: "s1" },
			client,
		);
		expect(result.content[0].text).toContain("lead_task");
	});

	it("routes a submission to a lead task with its routing", async () => {
		const client = makeClient();
		const result = await handleSiteTool(
			"set_site_form_destination",
			{
				projectId: "p1",
				siteId: "s1",
				formId: "f1",
				kind: "lead_task",
				leadProjectId: "p2",
				tags: ["sales"],
			},
			client,
		);
		expect(client.setSiteFormDestination).toHaveBeenCalledWith(
			"p1",
			"s1",
			"f1",
			{
				kind: "lead_task",
				projectId: "p2",
				tags: ["sales"],
				assigneeId: null,
				taskTypeId: null,
				dueDays: null,
				notifyEmails: [],
			},
		);
		expect(result.content[0].text).toContain("Destination set");
	});

	it("carries the task type, arrival-relative due date and e-mail list", async () => {
		const client = makeClient();
		await handleSiteTool(
			"set_site_form_destination",
			{
				projectId: "p1",
				siteId: "s1",
				formId: "f1",
				kind: "lead_task",
				taskTypeId: "tt1",
				dueDays: 0,
				notifyEmails: ["sales@example.com"],
			},
			client,
		);
		expect(client.setSiteFormDestination).toHaveBeenCalledWith(
			"p1",
			"s1",
			"f1",
			{
				kind: "lead_task",
				projectId: null,
				tags: [],
				assigneeId: null,
				taskTypeId: "tt1",
				dueDays: 0,
				notifyEmails: ["sales@example.com"],
			},
		);
	});

	it("points an automation destination at an existing webhook node", async () => {
		const client = makeClient();
		await handleSiteTool(
			"set_site_form_destination",
			{
				projectId: "p1",
				siteId: "s1",
				formId: "f1",
				kind: "automation",
				automationId: "a1",
				nodeId: "n1",
			},
			client,
		);
		expect(client.setSiteFormDestination).toHaveBeenCalledWith(
			"p1",
			"s1",
			"f1",
			{
				kind: "automation",
				automationId: "a1",
				nodeId: "n1",
			},
		);
	});

	it("refuses a destination kind outside the two the service knows", async () => {
		await expect(
			handleSiteTool(
				"set_site_form_destination",
				{
					projectId: "p1",
					siteId: "s1",
					formId: "f1",
					kind: "email",
				},
				makeClient(),
			),
		).rejects.toThrow();
	});
});

// ---------------------------------------------------------------------------
// handleSiteTool – pages
// ---------------------------------------------------------------------------

describe("handleSiteTool – pages", () => {
	it("lists the route inventory with the linking rule", async () => {
		const client = makeClient({
			listSitePages: vi.fn().mockResolvedValue([page, customPage]),
		});
		const result = await handleSiteTool(
			"list_site_pages",
			{ projectId: "p1", siteId: "s1" },
			client,
		);
		expect(client.listSitePages).toHaveBeenCalledWith("p1", "s1");
		const text = result.content[0].text;
		expect(text).toContain("Site pages (2)");
		expect(text).toContain("entry: pages/home");
		expect(text).toContain("in menu");
		expect(text).toContain("file: src/pages/old.astro");
		expect(text).toContain("Link to these routes only");
		expect(text).toContain("write_site_entry");
	});

	it("says what to do when the workspace has no pages yet", async () => {
		const client = makeClient({
			listSitePages: vi.fn().mockResolvedValue([]),
		});
		const result = await handleSiteTool(
			"list_site_pages",
			{ projectId: "p1", siteId: "s1" },
			client,
		);
		expect(result.content[0].text).toContain("create_site_page");
	});

	it("creates a page entry and points the follow-up edit at the collection", async () => {
		const client = makeClient();
		const result = await handleSiteTool(
			"create_site_page",
			{
				projectId: "p1",
				siteId: "s1",
				route: "about",
				title: "About us",
				template: "landing",
				addToMenu: true,
			},
			client,
		);
		expect(client.createSitePage).toHaveBeenCalledWith("p1", "s1", {
			route: "about",
			title: "About us",
			description: undefined,
			template: "landing",
			addToMenu: true,
		});
		const text = result.content[0].text;
		expect(text).toContain("Page created");
		expect(text).toContain("entry of the kit's 'pages' collection");
		expect(text).toContain("in the site's menu");
	});

	it("refuses a route the domain would reject", async () => {
		for (const route of ["About", "../secret", "a//b", ""]) {
			await expect(
				handleSiteTool(
					"create_site_page",
					{ projectId: "p1", siteId: "s1", route, title: "X" },
					makeClient(),
				),
			).rejects.toThrow();
		}
	});

	it("accepts a nested lowercase route", async () => {
		const client = makeClient();
		await handleSiteTool(
			"create_site_page",
			{ projectId: "p1", siteId: "s1", route: "blog/post", title: "Post" },
			client,
		);
		expect(client.createSitePage).toHaveBeenCalled();
	});
});

// ---------------------------------------------------------------------------
// handleSiteTool – unknown tool
// ---------------------------------------------------------------------------

describe("handleSiteTool – unknown tool", () => {
	it("throws for an unknown tool name", async () => {
		await expect(
			handleSiteTool("unknown_site_tool", {}, makeClient()),
		).rejects.toThrow("Unknown site tool");
	});
});
