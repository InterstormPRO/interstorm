import { describe, expect, it, vi } from "vitest";

import { getSiteTools, handleSiteTool } from "../../tools/site-tools.js";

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
		createSite: vi.fn().mockResolvedValue(site),
		...overrides,
	} as any;
}

// ---------------------------------------------------------------------------
// getSiteTools
// ---------------------------------------------------------------------------

describe("getSiteTools", () => {
	it("returns exactly 1 tool", () => {
		expect(getSiteTools()).toHaveLength(1);
	});

	it("includes create_site with required projectId, name and slug", () => {
		const tool = getSiteTools()[0];
		expect(tool.name).toBe("create_site");
		const schema = tool.inputSchema as any;
		expect(schema.required).toEqual(["projectId", "name", "slug"]);
	});

	it("offers exactly the starters the site service supports", () => {
		const schema = getSiteTools()[0].inputSchema as any;
		// Mirrors services/api/internal/service/site's supportedStarters:
		// anything else is refused with STARTER_UNSUPPORTED server-side.
		expect(schema.properties.starter.enum).toEqual([
			"minimal",
			"blog",
			"portfolio",
			"marks",
		]);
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
// handleSiteTool – unknown tool
// ---------------------------------------------------------------------------

describe("handleSiteTool – unknown tool", () => {
	it("throws for an unknown tool name", async () => {
		await expect(
			handleSiteTool("unknown_site_tool", {}, makeClient()),
		).rejects.toThrow("Unknown site tool");
	});
});
