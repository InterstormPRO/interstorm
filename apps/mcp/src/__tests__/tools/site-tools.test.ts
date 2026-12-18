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
		commitSiteWorkspace: vi.fn().mockResolvedValue({ committed: true }),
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
		...overrides,
	} as any;
}

function siteTool(name: string) {
	return getSiteTools().find((tool) => tool.name === name) as any;
}

// ---------------------------------------------------------------------------
// getSiteTools
// ---------------------------------------------------------------------------

describe("getSiteTools", () => {
	it("returns exactly 9 tools", () => {
		expect(getSiteTools()).toHaveLength(9);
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

	it("says the push happened when the workspace had changes", async () => {
		const result = await handleSiteTool(
			"commit_site",
			{ projectId: "p1", siteId: "s1" },
			makeClient(),
		);
		expect(result.content[0].text).toContain("committed and pushed");
	});

	it("says nothing was committed on a clean workspace", async () => {
		const client = makeClient({
			commitSiteWorkspace: vi.fn().mockResolvedValue({ committed: false }),
		});
		const result = await handleSiteTool(
			"commit_site",
			{ projectId: "p1", siteId: "s1" },
			client,
		);
		expect(result.content[0].text).toContain("Nothing to commit");
	});

	it("throws when siteId is missing", async () => {
		await expect(
			handleSiteTool("commit_site", { projectId: "p1" }, makeClient()),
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
// handleSiteTool – unknown tool
// ---------------------------------------------------------------------------

describe("handleSiteTool – unknown tool", () => {
	it("throws for an unknown tool name", async () => {
		await expect(
			handleSiteTool("unknown_site_tool", {}, makeClient()),
		).rejects.toThrow("Unknown site tool");
	});
});
