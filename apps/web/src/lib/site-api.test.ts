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

import { collectionRelativeEntry } from "./site-api";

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
