import { describe, expect, it, vi } from "vitest";
import type { InterstormAPIWebClient } from "../../api/index.js";
import {
	getWebTools,
	handleWebTool,
	WEB_TOOL_NAMES,
} from "../../tools/web-tools.js";

/**
 * A stand-in for the API client. The handler's whole job is to turn the seven
 * statuses into seven different sentences, so every case below hands it one
 * status and reads the text a model would see.
 */
function client(
	overrides: Partial<
		Record<keyof InterstormAPIWebClient, () => Promise<any>>
	> = {},
): InterstormAPIWebClient {
	return {
		search: vi.fn(async () => ({ status: "ok", results: [] })),
		fetchPage: vi.fn(async () => ({
			status: "ok",
			url: "https://example.com",
		})),
		savePage: vi.fn(async () => ({ status: "ok" })),
		...overrides,
	} as unknown as InterstormAPIWebClient;
}

function text(result: any): string {
	return result.content[0].text;
}

describe("getWebTools", () => {
	it("lists the three web tools with a description and an input schema", () => {
		const tools = getWebTools();
		expect(tools.map((t) => t.name)).toEqual([...WEB_TOOL_NAMES]);
		for (const tool of tools) {
			expect(tool.description.length).toBeGreaterThan(80);
			expect(tool.inputSchema).toBeDefined();
		}
	});

	it("requires the query, the url and the kb_id", () => {
		const byName = Object.fromEntries(
			getWebTools().map((tool) => [tool.name, tool]),
		);
		expect(byName.web_search.inputSchema).toMatchObject({
			required: ["query"],
		});
		expect(byName.web_fetch.inputSchema).toMatchObject({ required: ["url"] });
		expect(byName.save_page_to_knowledge.inputSchema).toMatchObject({
			required: ["kb_id", "url"],
		});
	});
});

describe("handleWebTool – web_search", () => {
	it("numbers the results so a citation is possible, and shows the snippet", async () => {
		const api = client({
			search: async () => ({
				status: "ok",
				provider: "ddg",
				results: [
					{
						title: "Release notes",
						url: "https://example.com/releases",
						snippet: "Version 4 shipped in March.",
					},
					{
						title: "Changelog",
						url: "https://example.com/changelog",
						snippet: "Full history.",
					},
				],
			}),
		});

		const result = await handleWebTool("web_search", { query: "release" }, api);

		expect(result.isError).toBeUndefined();
		const answer = text(result);
		expect(answer).toContain(
			"[1] Release notes — https://example.com/releases",
		);
		expect(answer).toContain("[2] Changelog — https://example.com/changelog");
		expect(answer).toContain("Version 4 shipped in March.");
		expect(answer).toContain("from ddg");
		expect(answer).toContain("Cite as [N]");
	});

	it("passes top and fetch_top through and defaults them", async () => {
		const api = client();
		await handleWebTool("web_search", { query: "release" }, api);
		expect(api.search).toHaveBeenCalledWith("release", 5, 0);

		await handleWebTool(
			"web_search",
			{ query: "release", top: 8, fetch_top: 2 },
			api,
		);
		expect(api.search).toHaveBeenLastCalledWith("release", 8, 2);
	});

	it("prints fetched page text and says when the platform cut it", async () => {
		const api = client({
			search: async () => ({
				status: "ok",
				results: [
					{
						title: "Long page",
						url: "https://example.com/long",
						snippet: "s",
						page: {
							url: "https://example.com/long",
							title: "Long page",
							text: "first line\nsecond line",
							truncated: true,
						},
					},
				],
			}),
		});

		const answer = text(
			await handleWebTool("web_search", { query: "long" }, api),
		);
		expect(answer).toContain("cut short by the platform's limit");
		expect(answer).toContain("    first line");
	});

	it("keeps a search alive when one page could not be read", async () => {
		const api = client({
			search: async () => ({
				status: "ok",
				results: [
					{
						title: "Live",
						url: "https://example.com/live",
						snippet: "fine",
					},
					{
						title: "Dead",
						url: "https://example.com/dead",
						snippet: "fine",
						page_status: "failed",
						page_error: "the host did not answer",
					},
				],
				pages_failed: 1,
			}),
		});

		const answer = text(
			await handleWebTool("web_search", { query: "x", fetch_top: 2 }, api),
		);
		expect(answer).toContain("Page not read: the host did not answer");
		expect(answer).toContain("1 of the requested pages could not be read");
	});

	// The three "no results" cases must not collapse into one sentence: only the
	// first is fixed by trying again.
	it("tells an empty result from a refusal and from an unconfigured engine", async () => {
		for (const [status, phrase] of [
			["empty", "Rephrase"],
			["blocked", "Do not retry in a loop"],
			["not_configured", "administrator"],
			["disabled", "switched off"],
			["limited", "budget"],
			["failed", "could not be read"],
		] as const) {
			const api = client({ search: async () => ({ status, results: [] }) });
			const answer = text(
				await handleWebTool("web_search", { query: "x" }, api),
			);
			expect(answer).toContain(`"${status}"`);
			expect(answer).toContain(phrase);
		}
	});

	it("carries the server's own reason when it sent one", async () => {
		const api = client({
			search: async () => ({
				status: "blocked",
				results: [],
				error: "captcha page",
			}),
		});
		const answer = text(await handleWebTool("web_search", { query: "x" }, api));
		expect(answer).toContain("server said: captcha page");
	});

	it("refuses a top beyond the ceiling instead of sending it", async () => {
		const api = client();
		await expect(
			handleWebTool("web_search", { query: "x", top: 50 }, api),
		).rejects.toThrow();
		expect(api.search).not.toHaveBeenCalled();
	});

	it("refuses a fetch_top beyond the ceiling", async () => {
		const api = client();
		await expect(
			handleWebTool("web_search", { query: "x", fetch_top: 3 }, api),
		).rejects.toThrow();
		await expect(
			handleWebTool("web_search", { query: "" }, api),
		).rejects.toThrow();
		expect(api.search).not.toHaveBeenCalled();
	});
});

describe("handleWebTool – web_fetch", () => {
	it("returns the page under its title", async () => {
		const api = client({
			fetchPage: async () => ({
				status: "ok",
				url: "https://example.com/spec",
				title: "The spec",
				text: "Section one.",
				truncated: false,
			}),
		});

		const answer = text(
			await handleWebTool(
				"web_fetch",
				{ url: "https://example.com/spec" },
				api,
			),
		);
		expect(answer).toContain("The spec — https://example.com/spec");
		expect(answer).toContain("Section one.");
		expect(answer).not.toContain("page limit");
	});

	it("warns when only the beginning of the page arrived", async () => {
		const api = client({
			fetchPage: async () => ({
				status: "ok",
				url: "https://example.com/big",
				title: "Big",
				text: "half of it",
				truncated: true,
			}),
		});
		const answer = text(
			await handleWebTool("web_fetch", { url: "https://example.com/big" }, api),
		);
		expect(answer).toContain("cut this text at its page limit");
	});

	it("says what a refused address costs, without pretending it searched", async () => {
		const api = client({
			fetchPage: async () => ({
				status: "failed",
				error: "private addresses are not reachable from here",
			}),
		});
		const answer = text(
			await handleWebTool("web_fetch", { url: "http://169.254.169.254/" }, api),
		);
		expect(answer).toContain('"failed"');
		expect(answer).toContain("private addresses are not reachable");
	});

	it("needs a url", async () => {
		const api = client();
		await expect(handleWebTool("web_fetch", {}, api)).rejects.toThrow();
		expect(api.fetchPage).not.toHaveBeenCalled();
	});
});

describe("handleWebTool – save_page_to_knowledge", () => {
	it("reports the new document and the budget left", async () => {
		const api = client({
			savePage: async () => ({
				status: "ok",
				document_id: "8a1c",
				kb_id: "kb-9",
				source_name: "The spec",
				source_url: "https://example.com/spec",
				document_status: "queued",
				changed: true,
				remaining: 7,
			}),
		});

		const answer = text(
			await handleWebTool(
				"save_page_to_knowledge",
				{ kb_id: "kb-9", url: "https://example.com/spec" },
				api,
			),
		);
		expect(answer).toContain("document_id: 8a1c");
		expect(answer).toContain("ingestion queued");
		expect(answer).toContain("Saves left today: 7");
	});

	it("says so when the page was already a source", async () => {
		const api = client({
			savePage: async () => ({
				status: "ok",
				document_id: "8a1c",
				changed: false,
				document_status: "ready",
				remaining: 6,
			}),
		});
		const answer = text(
			await handleWebTool(
				"save_page_to_knowledge",
				{ kb_id: "kb-9", url: "https://example.com/spec" },
				api,
			),
		);
		expect(answer).toContain("already a source");
	});

	it("does not save without both arguments", async () => {
		const api = client();
		await expect(
			handleWebTool("save_page_to_knowledge", { kb_id: "kb-9" }, api),
		).rejects.toThrow();
		await expect(
			handleWebTool("save_page_to_knowledge", { url: "https://x.test" }, api),
		).rejects.toThrow();
		expect(api.savePage).not.toHaveBeenCalled();
	});
});

describe("handleWebTool – unknown name", () => {
	it("throws rather than answering with an empty block", async () => {
		await expect(handleWebTool("web_browse", {}, client())).rejects.toThrow(
			"Unknown web tool: web_browse",
		);
	});
});
