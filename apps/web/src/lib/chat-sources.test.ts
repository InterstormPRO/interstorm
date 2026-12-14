import { describe, expect, it } from "vitest";
import {
	CITATION_HREF_PREFIX,
	citationIndexFromHref,
	linkCitations,
	parseChatSources,
} from "./chat-sources";

function wireFragment(overrides: Record<string, unknown> = {}) {
	return {
		index: 1,
		chunk_id: "chunk-1",
		document_id: "doc-1",
		kb_id: "kb-1",
		kb_name: "Engineering Handbook",
		source_name: "deploys.md",
		source_url: "https://example.test/deploys",
		heading: "Friday releases",
		chunk_index: 4,
		score: 0.82,
		content: "Deploys run on Fridays.",
		...overrides,
	};
}

describe("parseChatSources", () => {
	it("reads the snake_case rag_sources payload into the thread's shape", () => {
		const [source] = parseChatSources([wireFragment()]);

		expect(source).toEqual({
			index: 1,
			chunkId: "chunk-1",
			documentId: "doc-1",
			kbId: "kb-1",
			kbName: "Engineering Handbook",
			sourceName: "deploys.md",
			sourceUrl: "https://example.test/deploys",
			heading: "Friday releases",
			chunkIndex: 4,
			score: 0.82,
			content: "Deploys run on Fridays.",
		});
	});

	it("reads back the camelCase shape it stored on metadata.custom", () => {
		const stored = parseChatSources([wireFragment()]);

		expect(parseChatSources(stored)).toEqual(stored);
	});

	it("orders passages by their citation number, not by payload order", () => {
		const sources = parseChatSources([
			wireFragment({ index: 2, chunk_id: "chunk-2" }),
			wireFragment({ index: 1, chunk_id: "chunk-1" }),
		]);

		expect(sources.map((s) => s.index)).toEqual([1, 2]);
	});

	it("drops entries without the fields a citation needs", () => {
		const sources = parseChatSources([
			wireFragment({ index: 0 }),
			wireFragment({ chunk_id: undefined }),
			wireFragment({ index: 3, kb_name: undefined }),
			"not a source",
			null,
			wireFragment({ index: 2 }),
		]);

		expect(sources.map((s) => s.index)).toEqual([2]);
	});

	it("omits an absent url or heading instead of storing empty strings", () => {
		const [source] = parseChatSources([
			wireFragment({ source_url: undefined, heading: undefined }),
		]);

		expect(source).not.toHaveProperty("sourceUrl");
		expect(source).not.toHaveProperty("heading");
	});

	it("treats a non-array payload as no sources", () => {
		expect(parseChatSources(undefined)).toEqual([]);
		expect(parseChatSources({ fragments: [] })).toEqual([]);
	});
});

describe("linkCitations", () => {
	it("turns a cited marker into an in-app link", () => {
		expect(linkCitations("Deploys run on Fridays [1].", new Set([1]))).toBe(
			`Deploys run on Fridays [1](${CITATION_HREF_PREFIX}1).`,
		);
	});

	it("leaves a marker without a passage as plain text", () => {
		const text = "Deploys run on Fridays [7].";

		expect(linkCitations(text, new Set([1, 2]))).toBe(text);
	});

	it("leaves text alone when the reply had no sources", () => {
		expect(linkCitations("Nothing [1] here.", new Set())).toBe(
			"Nothing [1] here.",
		);
	});

	it("never rewrites a marker inside inline or fenced code", () => {
		const text = [
			"Inline `[1]` stays.",
			"```",
			"const cite = [1];",
			"```",
			"And this [1] is a citation.",
		].join("\n");

		const linked = linkCitations(text, new Set([1]));

		expect(linked).toContain("`[1]` stays");
		expect(linked).toContain("const cite = [1];");
		expect(linked).toContain(`[1](${CITATION_HREF_PREFIX}1) is a citation`);
	});

	it("does not treat the brackets of a real link as a citation", () => {
		const text = "See [the runbook](https://example.test/runbook).";

		expect(linkCitations(text, new Set([1]))).toBe(text);
	});
});

describe("citationIndexFromHref", () => {
	it("reads the index a citation link points at", () => {
		expect(citationIndexFromHref(`${CITATION_HREF_PREFIX}3`)).toBe(3);
	});

	it("returns null for ordinary links and junk", () => {
		expect(citationIndexFromHref("https://example.test")).toBeNull();
		expect(citationIndexFromHref(undefined)).toBeNull();
		expect(citationIndexFromHref(`${CITATION_HREF_PREFIX}abc`)).toBeNull();
		expect(citationIndexFromHref(`${CITATION_HREF_PREFIX}0`)).toBeNull();
	});
});
