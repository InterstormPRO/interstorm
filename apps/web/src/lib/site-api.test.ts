import { describe, expect, it, vi } from "vitest";

vi.mock("./api-client", () => ({
	apiClient: {
		instance: {
			get: vi.fn(),
			post: vi.fn(),
			put: vi.fn(),
			patch: vi.fn(),
			delete: vi.fn(),
		},
	},
}));

import {
	collectionRelativeEntry,
	duplicateSlug,
	isReservedSiteSlug,
	isValidSiteSlug,
	SITE_SLUG_MAX_LENGTH,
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
