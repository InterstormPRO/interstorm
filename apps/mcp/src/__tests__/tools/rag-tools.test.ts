import { describe, expect, it, vi } from "vitest";
import type { KnowledgeFragment } from "../../api/rag-client.js";
import {
	getRAGTools,
	handleRAGTool,
	RAG_TOOL_NAMES,
} from "../../tools/rag-tools.js";

const FRAGMENT: KnowledgeFragment = {
	chunk_id: "c1",
	document_id: "d1",
	kb_id: "kb-1",
	kb_name: "Engineering Handbook",
	source_name: "deploys.md",
	source_url: "https://example.test/deploys",
	heading: "Friday releases",
	chunk_index: 2,
	content: "Deploys run on Fridays.",
	score: 0.91,
};

function makeClient(fragments: KnowledgeFragment[] = [FRAGMENT]) {
	return {
		search: vi.fn().mockResolvedValue(fragments),
		listDocuments: vi.fn().mockResolvedValue([]),
	} as any;
}

function textOf(result: any): string {
	return result.content.map((block: any) => block.text).join("\n");
}

describe("getRAGTools", () => {
	it("exposes rag_search and rag_list_documents with snake_case inputs", () => {
		const tools = getRAGTools();
		expect(tools.map((t) => t.name)).toEqual([
			"rag_search",
			"rag_list_documents",
		]);

		const search = tools[0];
		expect(Object.keys(search.inputSchema.properties ?? {})).toEqual([
			"query",
			"kb_id",
			"top_k",
		]);
		expect(search.inputSchema.required).toEqual(["query"]);

		expect(RAG_TOOL_NAMES).toContain("rag_search");
		expect(RAG_TOOL_NAMES).toContain("rag_list_documents");
	});
});

describe("handleRAGTool rag_search", () => {
	it("defaults to five fragments and searches every bound base", async () => {
		const client = makeClient();
		await handleRAGTool("rag_search", { query: "deploys" }, client);
		expect(client.search).toHaveBeenCalledWith("deploys", undefined, 5);
	});

	it("renders numbered, citable passages with their source and score", async () => {
		const client = makeClient();
		const text = textOf(
			await handleRAGTool(
				"rag_search",
				{ query: "deploys", kb_id: "kb-1", top_k: 1 },
				client,
			),
		);

		expect(client.search).toHaveBeenCalledWith("deploys", "kb-1", 1);
		expect(text).toContain(
			"[1] Engineering Handbook / deploys.md · Friday releases — https://example.test/deploys (score 0.910)",
		);
		expect(text).toContain("Deploys run on Fridays.");
		expect(text).toContain("semantic search");
	});

	it("says so when the answer came from the text fallback", async () => {
		const client = makeClient([{ ...FRAGMENT, lexical: true, score: 0.12 }]);
		const text = textOf(
			await handleRAGTool("rag_search", { query: "deploys" }, client),
		);
		expect(text).toContain("text fallback");
	});

	it("tells the model what to do when nothing matched", async () => {
		const text = textOf(
			await handleRAGTool("rag_search", { query: "nothing" }, makeClient([])),
		);
		expect(text).toContain("rag_list_documents");
		expect(text).toContain("different wording");
	});

	it("rejects an empty query before calling the API", async () => {
		const client = makeClient();
		await expect(
			handleRAGTool("rag_search", { query: "" }, client),
		).rejects.toThrow();
		expect(client.search).not.toHaveBeenCalled();
	});
});

describe("handleRAGTool rag_list_documents", () => {
	it("reports an empty library without pretending it is an error", async () => {
		const text = textOf(
			await handleRAGTool("rag_list_documents", {}, makeClient()),
		);
		expect(text).toContain("No documents");
	});

	it("marks a document that is not searchable yet, and a failed one with its error", async () => {
		const client = {
			search: vi.fn(),
			listDocuments: vi.fn().mockResolvedValue([
				{
					id: "d1",
					kb_id: "kb-1",
					source_name: "handbook.pdf",
					source_type: "file",
					bytes: 2048,
					status: "ready",
					chunk_count: 12,
					added_at: "2026-01-01T00:00:00Z",
				},
				{
					id: "d2",
					kb_id: "kb-1",
					source_name: "notes.docx",
					source_type: "file",
					bytes: 512,
					status: "processing",
					chunk_count: 0,
					added_at: "2026-01-01T00:00:00Z",
				},
				{
					id: "d3",
					kb_id: "kb-2",
					source_name: "scan.pdf",
					source_type: "file",
					bytes: 0,
					status: "failed",
					error: "unsupported format",
					chunk_count: 0,
					added_at: "2026-01-01T00:00:00Z",
				},
			]),
		} as any;

		const text = textOf(await handleRAGTool("rag_list_documents", {}, client));

		expect(text).toContain(
			"handbook.pdf [ready] — 12 chunks, 2.0 KB — kb kb-1",
		);
		expect(text).toContain("notes.docx [processing] — not searchable yet");
		expect(text).toContain(
			"scan.pdf [failed] — ingestion failed — unsupported format",
		);
	});
});
