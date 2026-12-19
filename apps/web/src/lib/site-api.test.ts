import { beforeEach, describe, expect, it, vi } from "vitest";

const { mockGet, mockPost } = vi.hoisted(() => ({
	mockGet: vi.fn(),
	mockPost: vi.fn(),
}));

vi.mock("./api-client", () => ({
	apiClient: {
		instance: {
			get: mockGet,
			post: mockPost,
			put: vi.fn(),
			patch: vi.fn(),
			delete: vi.fn(),
		},
	},
}));

import type { Site } from "./site-api";
import {
	collectionRelativeEntry,
	contentCollectionsQueryOptions,
	contentEntryQueryOptions,
	duplicateSlug,
	EMPTY_SITE_BRANDING,
	ensureSiteWorkspaceFolder,
	isReservedSiteSlug,
	isValidSiteSlug,
	SITE_SLUG_MAX_LENGTH,
	SITE_WORKSPACE_DIR,
	siteImagesQueryOptions,
	siteWorkspaceDir,
	slugifySiteName,
} from "./site-api";

// The dump hands back project-relative entry paths and the entry endpoints
// prepend src/content/<collection> themselves — an untrimmed pick is what made
// a save write src/content/posts/src/content/posts/<file>.
describe("collectionRelativeEntry", () => {
	it("trims the collection prefix", () => {
		expect(
			collectionRelativeEntry("src/content/posts/hello.json", "posts"),
		).toBe("hello.json");
		expect(
			collectionRelativeEntry("src/content/posts/2026/intro.md", "posts"),
		).toBe("2026/intro.md");
	});

	it("leaves an already relative path untouched", () => {
		expect(collectionRelativeEntry("hello.json", "posts")).toBe("hello.json");
		expect(collectionRelativeEntry("ru/intro.mdx", "posts")).toBe(
			"ru/intro.mdx",
		);
	});

	it("only trims the matching collection", () => {
		expect(
			collectionRelativeEntry("src/content/pages/about.json", "posts"),
		).toBe("src/content/pages/about.json");
		expect(
			collectionRelativeEntry("src/content/postsx/posts/y.json", "posts"),
		).toBe("src/content/postsx/posts/y.json");
	});
});

// The slug becomes the leftmost label of the address the instance serves the
// site on, so the wizard's own folding has to produce a hostname: latin only,
// DNS-length, and never a label the deployment answers on itself.
describe("slugifySiteName", () => {
	it("keeps the latin path as before", () => {
		expect(slugifySiteName("Landing Page")).toBe("landing-page");
		expect(slugifySiteName("  Big -- Sale!  ")).toBe("big-sale");
	});

	it("transliterates cyrillic instead of emptying the field", () => {
		expect(slugifySiteName("Маркетинг")).toBe("marketing");
		expect(slugifySiteName("Баня")).toBe("banya");
		expect(slugifySiteName("Ёлка")).toBe("yolka");
		// Silent signs carry no sound, so they drop out of the label.
		expect(slugifySiteName("Съезд")).toBe("sezd");
	});

	it("yields nothing for text outside both alphabets", () => {
		expect(slugifySiteName("!!!")).toBe("");
		expect(slugifySiteName("   ")).toBe("");
	});

	it("stays within the DNS label ceiling", () => {
		const slug = slugifySiteName("a".repeat(200));
		expect(slug.length).toBeLessThanOrEqual(SITE_SLUG_MAX_LENGTH);
		expect(slug.endsWith("-")).toBe(false);
	});
});

describe("isValidSiteSlug", () => {
	it("accepts a well shaped label", () => {
		expect(isValidSiteSlug("a")).toBe(true);
		expect(isValidSiteSlug("landing-2026")).toBe(true);
		expect(isValidSiteSlug("b".repeat(SITE_SLUG_MAX_LENGTH))).toBe(true);
	});

	it("rejects the shapes the service rejects", () => {
		expect(isValidSiteSlug("")).toBe(false);
		expect(isValidSiteSlug("-lead")).toBe(false);
		expect(isValidSiteSlug("trail-")).toBe(false);
		expect(isValidSiteSlug("double--dash")).toBe(false);
		expect(isValidSiteSlug("Upper")).toBe(false);
		expect(isValidSiteSlug("кириллица")).toBe(false);
		expect(isValidSiteSlug("b".repeat(SITE_SLUG_MAX_LENGTH + 1))).toBe(false);
	});
});

describe("isReservedSiteSlug", () => {
	it("flags the instance's own host labels", () => {
		expect(isReservedSiteSlug("www")).toBe(true);
		expect(isReservedSiteSlug("agent-bridge")).toBe(true);
		expect(isReservedSiteSlug("landing")).toBe(false);
	});
});

describe("duplicateSlug", () => {
	it("appends the copy suffix", () => {
		expect(duplicateSlug("landing")).toBe("landing-copy");
	});

	it("trims trailing dashes off the base", () => {
		expect(duplicateSlug("landing-")).toBe("landing-copy");
	});

	it("gives up the suffix's room, never the label ceiling", () => {
		const copy = duplicateSlug("c".repeat(SITE_SLUG_MAX_LENGTH));
		expect(copy.length).toBe(SITE_SLUG_MAX_LENGTH);
		expect(copy.endsWith("-copy")).toBe(true);
	});
});

// ── The site's workspace folder (what "edit with AI" attaches to) ─────────────

function siteFixture(overrides: Partial<Site> = {}): Site {
	return {
		id: "site-1",
		project_id: "proj-1",
		name: "Landing",
		slug: "landing",
		starter: "minimal",
		repository_id: null,
		environment_id: "env-1",
		status: "ready",
		hosting_mode: "interstorm",
		domain: null,
		public_url: null,
		locales: [],
		default_locale: "en",
		branding: EMPTY_SITE_BRANDING,
		themes_enabled: false,
		favicon_url: null,
		auto_deploy: false,
		ingest_node_id: null,
		error_message: null,
		created_by: null,
		created_at: "2026-12-01T00:00:00Z",
		updated_at: "2026-12-01T00:00:00Z",
		...overrides,
	};
}

function folderFixture(id: string, path: string) {
	return { id, path, created_at: "2026-12-01T00:00:00Z" };
}

function folderPage(
	items: ReturnType<typeof folderFixture>[],
	nextCursor: string | null = null,
) {
	return {
		data: {
			success: true,
			data: { items, page_size: 100, next_cursor: nextCursor },
		},
	};
}

describe("siteWorkspaceDir", () => {
	it("names the slug directory the provisioner scaffolded the site into", () => {
		expect(siteWorkspaceDir({ slug: "landing" })).toBe(
			`${SITE_WORKSPACE_DIR}/landing`,
		);
	});
});

describe("ensureSiteWorkspaceFolder", () => {
	beforeEach(() => {
		mockGet.mockReset();
		mockPost.mockReset();
	});

	// A site provisioned before the workspace registration existed carries no
	// folder row, and an environment the user added a folder to carries two —
	// both make the server's own folder pick ambiguous, which is the
	// "environment folder not found" the entry used to die on.
	it("returns the folder that already points at the site's directory", async () => {
		mockGet.mockResolvedValue(
			folderPage([
				folderFixture("fold-other", "/home/interstorm/other"),
				folderFixture("fold-site", `${SITE_WORKSPACE_DIR}/landing`),
			]),
		);

		await expect(
			ensureSiteWorkspaceFolder("proj-1", siteFixture()),
		).resolves.toBe("fold-site");
		expect(mockPost).not.toHaveBeenCalled();
	});

	it("creates the missing folder row on the site's directory", async () => {
		mockGet.mockResolvedValue(folderPage([]));
		mockPost.mockResolvedValue({
			data: {
				success: true,
				data: folderFixture("fold-new", `${SITE_WORKSPACE_DIR}/landing`),
			},
		});

		await expect(
			ensureSiteWorkspaceFolder("proj-1", siteFixture()),
		).resolves.toBe("fold-new");
		expect(mockPost).toHaveBeenCalledWith(
			"/projects/proj-1/environments/env-1/folders",
			{ path: `${SITE_WORKSPACE_DIR}/landing` },
		);
	});

	it("walks the cursor before deciding the folder is absent", async () => {
		mockGet
			.mockResolvedValueOnce(
				folderPage([folderFixture("fold-1", "/home/interstorm/first")], "c2"),
			)
			.mockResolvedValueOnce(
				folderPage([folderFixture("fold-2", `${SITE_WORKSPACE_DIR}/landing`)]),
			);

		await expect(
			ensureSiteWorkspaceFolder("proj-1", siteFixture()),
		).resolves.toBe("fold-2");
		expect(mockGet).toHaveBeenCalledTimes(2);
		expect(mockPost).not.toHaveBeenCalled();
	});

	// No environment means nothing to attach: the session starts the way it did
	// for a site that is still being provisioned.
	it("does nothing for a site without an environment", async () => {
		await expect(
			ensureSiteWorkspaceFolder(
				"proj-1",
				siteFixture({ environment_id: null }),
			),
		).resolves.toBeNull();
		expect(mockGet).not.toHaveBeenCalled();
		expect(mockPost).not.toHaveBeenCalled();
	});
});

// Both reads walk the site's environment on the server, so a panel that remounts
// them must not pay for a fresh one: the cache window is the fix, and the
// placeholder is what keeps the old list on screen while a new one arrives.
describe("site content and image query options", () => {
	it("serves the collection list and the image library from cache for 30s", () => {
		const collections = contentCollectionsQueryOptions("proj-1", "site-1");
		const images = siteImagesQueryOptions("proj-1", "site-1");

		expect(collections.staleTime).toBe(30_000);
		expect(images.staleTime).toBe(30_000);
		expect(typeof collections.placeholderData).toBe("function");
		expect(typeof images.placeholderData).toBe("function");

		const keep = collections.placeholderData as (data: unknown) => unknown;
		expect(keep(["posts"])).toEqual(["posts"]);
		expect(keep(undefined)).toBeUndefined();
	});

	// An entry's body is what a person edits, so it is never held long enough to
	// risk showing someone else's save.
	it("caches an entry body only briefly", () => {
		const entry = contentEntryQueryOptions(
			"proj-1",
			"site-1",
			"posts",
			"hello.md",
		);
		expect(entry.staleTime).toBe(5_000);
		expect(entry.enabled).toBe(true);
		expect(
			contentEntryQueryOptions("proj-1", "site-1", "posts", "").enabled,
		).toBe(false);
	});
});
