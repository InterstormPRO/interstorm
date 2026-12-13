import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
	DEFAULT_RAG_TOP_K,
	InterstormAPIRAGClient,
} from "../../api/rag-client.js";

const CONFIG = { baseURL: "https://api.example.com", apiKey: "key123" };

function okEnvelope(data: any) {
	return {
		ok: true,
		status: 200,
		json: async () => ({ success: true, data }),
		text: async () => "",
	};
}

function errorResponse(status = 403, body = "Forbidden") {
	return {
		ok: false,
		status,
		statusText: body,
		text: async () => body,
		json: async () => ({}),
	};
}

describe("InterstormAPIRAGClient", () => {
	let fetchMock: ReturnType<typeof vi.fn>;

	beforeEach(() => {
		fetchMock = vi.fn().mockResolvedValue(okEnvelope({ items: [] }));
		vi.stubGlobal("fetch", fetchMock);
	});

	afterEach(() => {
		vi.unstubAllGlobals();
	});

	it("searches the agent's own endpoint with its API key", async () => {
		const client = new InterstormAPIRAGClient(CONFIG);
		await client.search("how do deploys work?");

		const [url, init] = fetchMock.mock.calls[0];
		expect(url).toBe("https://api.example.com/api/v1/agents/me/rag/search");
		expect(init.method).toBe("POST");
		expect(init.headers["X-API-Key"]).toBe("key123");
	});

	it("defaults top_k to the spec's five and omits kb_id when none is given", async () => {
		const client = new InterstormAPIRAGClient(CONFIG);
		await client.search("deploys");

		const body = JSON.parse(fetchMock.mock.calls[0][1].body);
		expect(body.query).toBe("deploys");
		expect(body.top_k).toBe(DEFAULT_RAG_TOP_K);
		expect(body.kb_id).toBeNull();
	});

	it("passes an explicit kb_id and top_k through", async () => {
		const client = new InterstormAPIRAGClient(CONFIG);
		await client.search("deploys", "kb-1", 3);

		const body = JSON.parse(fetchMock.mock.calls[0][1].body);
		expect(body.kb_id).toBe("kb-1");
		expect(body.top_k).toBe(3);
	});

	it("unwraps the fragment envelope", async () => {
		fetchMock.mockResolvedValue(
			okEnvelope({
				items: [
					{
						chunk_id: "c1",
						document_id: "d1",
						kb_id: "kb-1",
						kb_name: "Handbook",
						source_name: "deploys.md",
						heading: "Friday releases",
						chunk_index: 2,
						content: "Deploys run on Fridays.",
						score: 0.91,
					},
				],
				top_k: 5,
			}),
		);

		const client = new InterstormAPIRAGClient(CONFIG);
		const fragments = await client.search("deploys");

		expect(fragments).toHaveLength(1);
		expect(fragments[0].content).toBe("Deploys run on Fridays.");
		expect(fragments[0].score).toBeCloseTo(0.91);
	});

	it("returns an empty list rather than throwing when nothing matched", async () => {
		const client = new InterstormAPIRAGClient(CONFIG);
		await expect(client.search("unknown")).resolves.toEqual([]);
	});

	it("surfaces the API's 403 as an error — an unbound base is not silently empty", async () => {
		fetchMock.mockResolvedValue(errorResponse(403, "forbidden"));
		const client = new InterstormAPIRAGClient(CONFIG);
		await expect(client.search("deploys", "kb-other")).rejects.toThrow(/403/);
	});

	it("lists documents for every bound base, or one base when asked", async () => {
		const client = new InterstormAPIRAGClient(CONFIG);

		await client.listDocuments();
		expect(fetchMock.mock.calls[0][0]).toBe(
			"https://api.example.com/api/v1/agents/me/rag/documents",
		);

		await client.listDocuments("kb-1");
		expect(fetchMock.mock.calls[1][0]).toBe(
			"https://api.example.com/api/v1/agents/me/rag/documents?kb_id=kb-1",
		);
	});
});
