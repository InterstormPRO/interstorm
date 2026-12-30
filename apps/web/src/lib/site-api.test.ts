import { beforeEach, describe, expect, it, vi } from "vitest";

const { mockGet, mockPost, mockPut, mockDelete } = vi.hoisted(() => ({
	mockGet: vi.fn(),
	mockPost: vi.fn(),
	mockPut: vi.fn(),
	mockDelete: vi.fn(),
}));

vi.mock("./api-client", () => ({
	apiClient: {
		instance: {
			get: mockGet,
			post: mockPost,
			put: mockPut,
			patch: vi.fn(),
			delete: mockDelete,
		},
	},
}));

import type { Site, SitePage } from "./site-api";
import {
	collectionRelativeEntry,
	contentCollectionsQueryOptions,
	contentEntryQueryOptions,
	deleteSitePage,
	duplicateSlug,
	EMPTY_SITE_BRANDING,
	ensureSiteWorkspaceFolder,
	filterSiteImagesByPage,
	getSitePageSource,
	imagePageForEntry,
	imagePageForSitePage,
	isReservedSiteSlug,
	isSiteHomePageFile,
	isValidSiteSlug,
	listSiteImages,
	SITE_PAGE_SOURCE_MAX_BYTES,
	SITE_SLUG_MAX_LENGTH,
	SITE_WORKSPACE_DIR,
	saveSitePageSource,
	siteImagePageFromRoute,
	siteImagesQueryOptions,
	sitePageSourceExtension,
	siteWorkspaceDir,
	slugifySiteName,
	uploadSiteImage,
	validateSitePageSource,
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

// Slice C: a page's own pictures live in public/images/pages/<slug>/, so the
// folder name the UI shows and the slug the API accepts are one mapping, and the
// library stays a single listing the panels filter rather than a fetch per page.
describe("image library page folders", () => {
	const pageFixture = (over: Partial<SitePage>): SitePage =>
		({
			route: "/about",
			file: "src/content/pages/about.json",
			kind: "entry",
			entry: "about",
			editable: true,
			in_menu: false,
			locale: "",
			title: "About",
			description: "",
			updated_at: "2026-01-01T00:00:00.000Z",
			size: 10,
			hide_header: false,
			hide_footer: false,
			toggleable: true,
			...over,
		}) as SitePage;

	it("spells a route the way its folder is named", () => {
		expect(siteImagePageFromRoute("/")).toBe("home");
		expect(siteImagePageFromRoute("")).toBe("home");
		expect(siteImagePageFromRoute("/About/")).toBe("about");
		expect(siteImagePageFromRoute("/pricing/team")).toBe("pricing-team");
		expect(siteImagePageFromRoute("/Blog_Post/")).toBe("blog-post");
		// The API's own cap: a longer route names a folder nobody can ask for.
		expect(siteImagePageFromRoute(`/${"a".repeat(90)}`)).toHaveLength(80);
	});

	it("maps a record onto its folder by the file's stem", () => {
		expect(imagePageForEntry("index.json")).toBe("home");
		expect(imagePageForEntry("home.json")).toBe("home");
		expect(imagePageForEntry("about.json")).toBe("about");
		expect(imagePageForEntry("src/content/pages/ru/team.json")).toBe("team");
		// Nothing open is not a folder: the caller works on the library's root.
		expect(imagePageForEntry("")).toBe("");

		expect(imagePageForSitePage(pageFixture({ entry: "", file: "" }))).toBe(
			"about",
		);
		expect(
			imagePageForSitePage(
				pageFixture({
					route: "/",
					entry: "",
					file: "src/pages/index.astro",
				}),
			),
		).toBe("home");
		// A route the walk cannot name a folder for still answers for the home
		// page rather than for the library's root.
		expect(
			imagePageForSitePage(pageFixture({ route: "/", entry: "", file: "" })),
		).toBe("home");
	});

	it("filters the whole listing without asking the server again", () => {
		const images = [
			{ name: "hero.jpg", url: "/images/hero.jpg", size: 5 },
			{
				name: "one.png",
				page: "about",
				url: "/images/pages/about/one.png",
				size: 7,
			},
			{
				name: "hero.jpg",
				page: "home",
				url: "/images/pages/home/hero.jpg",
				size: 9,
			},
		];
		expect(filterSiteImagesByPage(images, "")).toHaveLength(3);
		expect(filterSiteImagesByPage(images, "about")).toEqual([images[1]]);
		// The root's picture is not "some page's": only an empty page selects it.
		expect(filterSiteImagesByPage(images, "home")).toEqual([images[2]]);
		expect(filterSiteImagesByPage(images, "missing")).toEqual([]);
	});

	// The page rides as a query parameter on reads and inside the body on the
	// upload; an empty page is left out entirely, which is what keeps the old
	// root-only calls byte-identical.
	it("carries the page to the API only when one is named", async () => {
		mockGet.mockReset();
		mockPost.mockReset();
		mockGet.mockResolvedValue({ data: { data: { images: [] } } });
		mockPost.mockResolvedValue({ data: { data: { name: "hero.png" } } });

		await listSiteImages("proj-1", "site-1");
		expect(mockGet).toHaveBeenCalledWith(
			"/projects/proj-1/sites/site-1/images",
			{ params: undefined },
		);
		await listSiteImages("proj-1", "site-1", "about");
		expect(mockGet).toHaveBeenLastCalledWith(
			"/projects/proj-1/sites/site-1/images",
			{ params: { page: "about" } },
		);

		await uploadSiteImage("proj-1", "site-1", "hero.png", "YWJj");
		expect(mockPost).toHaveBeenLastCalledWith(
			"/projects/proj-1/sites/site-1/images",
			{ name: "hero.png", content_base64: "YWJj" },
		);
		await uploadSiteImage("proj-1", "site-1", "hero.png", "YWJj", "about");
		expect(mockPost).toHaveBeenLastCalledWith(
			"/projects/proj-1/sites/site-1/images",
			{ name: "hero.png", content_base64: "YWJj", page: "about" },
		);
	});
});

// The code view and the create dialog share the service's caps and shapes:
// checking them client-side keeps the refusal inline instead of a round trip.
describe("page source validation", () => {
	it("accepts the page markup formats by extension", () => {
		expect(sitePageSourceExtension("promo.astro")).toBe(".astro");
		expect(sitePageSourceExtension("docs/README.MDX")).toBe(".mdx");
		expect(sitePageSourceExtension("index.html")).toBe(".html");
		expect(sitePageSourceExtension("notes.md")).toBe(".md");
		expect(sitePageSourceExtension("script.js")).toBeNull();
		expect(sitePageSourceExtension("noextension")).toBeNull();
	});

	it("checks markup sources for emptiness and the byte ceiling", () => {
		expect(
			validateSitePageSource("src/pages/old.astro", "<h1>x</h1>\n"),
		).toBeNull();
		expect(validateSitePageSource("src/pages/old.astro", " \n\t")).toBe(
			"empty",
		);
		expect(
			validateSitePageSource(
				"src/pages/old.astro",
				"a".repeat(SITE_PAGE_SOURCE_MAX_BYTES + 1),
			),
		).toBe("tooLarge");
		// Markup is arbitrary text: only collection entries are JSON documents.
		expect(
			validateSitePageSource("src/pages/old.astro", "not json"),
		).toBeNull();
	});

	it("requires a JSON object for a pages collection entry", () => {
		expect(
			validateSitePageSource(
				"src/content/pages/about.json",
				'{"title":"About"}',
			),
		).toBeNull();
		expect(
			validateSitePageSource("src/content/pages/about.json", "{not json"),
		).toBe("badJson");
		expect(
			validateSitePageSource("src/content/pages/about.json", "[1,2]"),
		).toBe("badJson");
		expect(validateSitePageSource("src/content/pages/about.json", "null")).toBe(
			"badJson",
		);
	});
});

describe("page source api", () => {
	beforeEach(() => {
		mockGet.mockReset();
		mockPut.mockReset();
		mockDelete.mockReset();
	});

	it("reads the source by file query parameter", async () => {
		const source = {
			file: "src/pages/old.astro",
			content: "<h1>Old</h1>\n",
			kind: "custom",
			size: 14,
			updated_at: "2026-01-01T00:00:00.000Z",
		};
		mockGet.mockResolvedValue({ data: { data: source } });

		await expect(
			getSitePageSource("proj-1", "site-1", "src/pages/old.astro"),
		).resolves.toEqual(source);
		expect(mockGet).toHaveBeenCalledWith(
			"/projects/proj-1/sites/site-1/pages/source",
			{ params: { file: "src/pages/old.astro" } },
		);
	});

	it("writes the source through the put body", async () => {
		const saved = {
			file: "src/content/pages/about.json",
			content: '{"title":"About us"}\n',
			kind: "template",
			size: 23,
			updated_at: "2026-01-01T00:00:00.000Z",
		};
		mockPut.mockResolvedValue({ data: { data: saved } });
		const input = {
			file: "src/content/pages/about.json",
			content: '{"title":"About us"}\n',
		};

		await expect(
			saveSitePageSource("proj-1", "site-1", input),
		).resolves.toEqual(saved);
		expect(mockPut).toHaveBeenCalledWith(
			"/projects/proj-1/sites/site-1/pages/source",
			input,
		);
	});

	// The removal rides the collection route rather than the source one: what it
	// takes is the page, not a version of its text.
	it("removes the page's own file by query parameter", async () => {
		const gone = {
			file: "src/pages/old.astro",
			kind: "custom",
			route: "/old",
		};
		mockDelete.mockResolvedValue({ data: { data: gone } });

		await expect(
			deleteSitePage("proj-1", "site-1", "src/pages/old.astro"),
		).resolves.toEqual(gone);
		expect(mockDelete).toHaveBeenCalledWith(
			"/projects/proj-1/sites/site-1/pages",
			{ params: { file: "src/pages/old.astro" } },
		);
	});
});

// The service refuses to unlink the page that answers the root
// (409 SITE_PAGE_HOME_PROTECTED), so the studio explains it instead of offering
// the call. The mirror of that rule has to agree on which file answers "/": the
// kit's own home/index entry, or a top-level index markup file — while an index
// inside a folder belongs to that folder and stays deletable.
describe("isSiteHomePageFile", () => {
	it("names the root entry of the pages collection", () => {
		expect(isSiteHomePageFile("src/content/pages/home.json")).toBe(true);
		expect(isSiteHomePageFile("src/content/pages/index.json")).toBe(true);
		expect(isSiteHomePageFile(" src/content/pages/home.json ")).toBe(true);
		expect(isSiteHomePageFile("src/content/pages/about.json")).toBe(false);
		// A localized home is a folder's entry, not the root the kit answers.
		expect(isSiteHomePageFile("src/content/pages/ru/home.json")).toBe(false);
	});

	it("names a top-level index markup file", () => {
		expect(isSiteHomePageFile("src/pages/index.astro")).toBe(true);
		expect(isSiteHomePageFile("src/pages/Index.astro")).toBe(true);
		expect(isSiteHomePageFile("src/pages/index.html")).toBe(true);
		expect(isSiteHomePageFile("src/pages/about.astro")).toBe(false);
		expect(isSiteHomePageFile("src/pages/blog/index.astro")).toBe(false);
		// No source extension means no page the inventory would list.
		expect(isSiteHomePageFile("src/pages/index")).toBe(false);
		expect(isSiteHomePageFile("")).toBe(false);
	});
});
