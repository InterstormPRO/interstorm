import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { InterstormAPIMemoryClient } from "../../api/memory-client.js";

const CONFIG = { baseURL: "https://api.example.com", apiKey: "key123" };

function okEnvelope(data: any) {
	return {
		ok: true,
		status: 200,
		json: async () => ({ success: true, data }),
		text: async () => "",
	};
}

function binaryOk(buffer: ArrayBuffer, contentType = "text/plain") {
	return {
		ok: true,
		status: 200,
		headers: {
			get: (name: string) => (name === "content-type" ? contentType : null),
		},
		arrayBuffer: async () => buffer,
	};
}

function errorResponse(status = 400, body = "Bad Request") {
	return {
		ok: false,
		status,
		statusText: body,
		text: async () => body,
		json: async () => ({}),
	};
}

describe("InterstormAPIMemoryClient", () => {
	let fetchMock: ReturnType<typeof vi.fn>;

	beforeEach(() => {
		fetchMock = vi.fn().mockResolvedValue(okEnvelope({}));
		vi.stubGlobal("fetch", fetchMock);
	});

	afterEach(() => {
		vi.unstubAllGlobals();
	});

	// ---------------------------------------------------------------------------
	// Basic request behaviour (shared by all methods)
	// ---------------------------------------------------------------------------

	it("includes X-API-Key header", async () => {
		const client = new InterstormAPIMemoryClient(CONFIG);
		await client.save("hello");
		expect(fetchMock.mock.calls[0][1].headers["X-API-Key"]).toBe("key123");
	});

	it("throws on non-OK response", async () => {
		fetchMock.mockResolvedValue(errorResponse(503, "Service Unavailable"));
		const client = new InterstormAPIMemoryClient(CONFIG);
		await expect(client.save("hello")).rejects.toThrow("503");
	});

	// ---------------------------------------------------------------------------
	// saveFile — multipart upload
	// ---------------------------------------------------------------------------

	describe("saveFile", () => {
		it("POSTs multipart FormData to /agents/me/memories/files", async () => {
			fetchMock.mockResolvedValue(
				okEnvelope({ id: "mem-1", content: "", files: [{ id: "mf-1" }] }),
			);
			const client = new InterstormAPIMemoryClient(CONFIG);
			const result = await client.saveFile({
				fileName: "template.pptx",
				contentType:
					"application/vnd.openxmlformats-officedocument.presentationml.presentation",
				data: new Uint8Array([1, 2, 3]),
				content: "Brand template",
				projectId: "p1",
			});

			const [url, opts] = fetchMock.mock.calls[0];
			expect(url).toBe(
				"https://api.example.com/api/v1/agents/me/memories/files",
			);
			expect(opts.method).toBe("POST");
			expect(opts.headers["X-API-Key"]).toBe("key123");
			// No Content-Type: fetch sets the multipart boundary itself
			expect(opts.headers["Content-Type"]).toBeUndefined();
			expect(opts.body).toBeInstanceOf(FormData);

			const form = opts.body as FormData;
			expect(form.get("content")).toBe("Brand template");
			expect(form.get("project_id")).toBe("p1");
			expect(result.id).toBe("mem-1");
		});

		it("omits content and project_id when not provided", async () => {
			fetchMock.mockResolvedValue(okEnvelope({ id: "mem-2" }));
			const client = new InterstormAPIMemoryClient(CONFIG);
			await client.saveFile({
				fileName: "logo.png",
				data: new Uint8Array([4, 5, 6]),
			});

			const form = fetchMock.mock.calls[0][1].body as FormData;
			expect(form.get("content")).toBeNull();
			expect(form.get("project_id")).toBeNull();
		});

		it("throws on non-OK response", async () => {
			fetchMock.mockResolvedValue(errorResponse(413, "File too large"));
			const client = new InterstormAPIMemoryClient(CONFIG);
			await expect(
				client.saveFile({
					fileName: "huge.bin",
					data: new Uint8Array(1),
				}),
			).rejects.toThrow("413");
		});
	});

	// ---------------------------------------------------------------------------
	// downloadMemoryFileContent
	// ---------------------------------------------------------------------------

	describe("downloadMemoryFileContent", () => {
		it("GETs the content route and returns buffer + contentType", async () => {
			const buf = new TextEncoder().encode("hello").buffer;
			fetchMock.mockResolvedValue(binaryOk(buf, "text/plain"));
			const client = new InterstormAPIMemoryClient(CONFIG);
			const result = await client.downloadMemoryFileContent("mf-1");

			const [url, opts] = fetchMock.mock.calls[0];
			expect(url).toBe(
				"https://api.example.com/api/v1/agents/me/memories/files/mf-1/content",
			);
			expect(opts.method).toBeUndefined(); // defaults to GET
			expect(opts.headers["X-API-Key"]).toBe("key123");
			expect(result.contentType).toBe("text/plain");
			expect(Buffer.from(result.buffer).toString()).toBe("hello");
		});

		it("throws on non-OK response", async () => {
			fetchMock.mockResolvedValue(errorResponse(404, "Not Found"));
			const client = new InterstormAPIMemoryClient(CONFIG);
			await expect(client.downloadMemoryFileContent("mf-x")).rejects.toThrow(
				"404",
			);
		});
	});

	// ---------------------------------------------------------------------------
	// getMemoryFileDownloadUrl
	// ---------------------------------------------------------------------------

	describe("getMemoryFileDownloadUrl", () => {
		it("returns the content URL with ?download=1", () => {
			const client = new InterstormAPIMemoryClient(CONFIG);
			expect(client.getMemoryFileDownloadUrl("mf-1")).toBe(
				"https://api.example.com/api/v1/agents/me/memories/files/mf-1/content?download=1",
			);
		});

		it("URL-encodes the file id", () => {
			const client = new InterstormAPIMemoryClient(CONFIG);
			expect(client.getMemoryFileDownloadUrl("a b&c")).toBe(
				"https://api.example.com/api/v1/agents/me/memories/files/a%20b%26c/content?download=1",
			);
		});
	});
});
