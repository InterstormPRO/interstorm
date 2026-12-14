import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import type {
	InterstormAPIWebClient,
	SavePageAnswer,
	WebFetchAnswer,
	WebSearchAnswer,
	WebSearchResult,
} from "../api/index.js";
import {
	DEFAULT_WEB_TOP,
	MAX_WEB_FETCH_TOP,
	MAX_WEB_TOP,
} from "../api/index.js";

const SearchSchema = z.object({
	query: z.string().min(1),
	top: z.number().int().min(1).max(MAX_WEB_TOP).optional(),
	fetch_top: z.number().int().min(0).max(MAX_WEB_FETCH_TOP).optional(),
});

const FetchSchema = z.object({
	url: z.string().min(1),
});

const SavePageSchema = z.object({
	kb_id: z.string().min(1),
	url: z.string().min(1),
});

/**
 * What each status means for the model that asked, written as the next action
 * rather than as a code. The three "no results" cases have to stay three
 * different sentences: rephrasing helps against `empty`, hurts against
 * `blocked` (which is how an engine starts refusing a stand that retries), and
 * is beside the point against `not_configured`.
 */
const STATUS_HELP: Record<string, string> = {
	empty:
		"The engine answered and found nothing for these words. Rephrase — shorter, in the language the page is " +
		"likely written in, or with the site named (site:example.com) — before concluding the topic is not on the web.",
	blocked:
		"The search engine refused this request (rate limit, captcha or an empty page where results belong). Do not " +
		"retry in a loop: say the web search is temporarily unavailable and answer from what you already have.",
	not_configured:
		"No search engine is set up on this deployment yet — an administrator picks one in admin settings under the " +
		"LLM section. Say that plainly; searching harder cannot fix it.",
	disabled:
		"Web access is switched off — for this agent in its settings, or for the whole deployment. Tell the user " +
		"which one it is if you know, and answer without live sources.",
	limited:
		"This agent's per-minute or per-day web budget is used up for the moment. Stop calling web tools for now; " +
		"a later turn will have budget again.",
	failed:
		"The page could not be read (unreachable, not HTML, too large or an address the platform refuses to open). " +
		"Try another source rather than the same one again.",
};

export function getWebTools(): Tool[] {
	return [
		{
			name: "web_search",
			description:
				"Search the web and get back titled, linked snippets. " +
				"Use it whenever the answer is outside this conversation and outside the agent's own data — anything " +
				"that changes (prices, releases, dates, versions, who holds a role), anything the user names a site for, " +
				"and anything you would otherwise answer from memory that is older than a season. " +
				"Set fetch_top to 1 or 2 when the snippets will not be enough: that reads those pages' text in the same call. " +
				`Returns at most ${MAX_WEB_TOP} results (default ${DEFAULT_WEB_TOP}). ` +
				"Always cite what you use as [N] with the URL from that result — a claim with no source reads as invention, " +
				"and a wrong URL is worse than no URL. " +
				"The result states which engine answered and whether the search came back empty, refused or unconfigured; " +
				"those are different problems and the answer says what to do about each.",
			inputSchema: {
				type: "object",
				properties: {
					query: {
						type: "string",
						description:
							"What to look for, in the words a page about it would use. One question per call; a date or a " +
							"version in the query is worth more than a longer sentence without it.",
					},
					top: {
						type: "number",
						description: `How many results to return (1-${MAX_WEB_TOP}, default ${DEFAULT_WEB_TOP}).`,
					},
					fetch_top: {
						type: "number",
						description:
							`Read the full text of the first ${MAX_WEB_FETCH_TOP} results too (0-${MAX_WEB_FETCH_TOP}, default 0). ` +
							"Use it when you need wording or a number from the page itself, not just its summary.",
					},
				},
				required: ["query"],
			},
		},
		{
			name: "web_fetch",
			description:
				"Read one specific page and get its text back. " +
				"Use it when the user handed you a URL, or when web_search found the right page but its snippet is not the " +
				"answer. The platform, not your sandbox, makes the request: private and internal addresses are refused, and " +
				"the text is cut at a fixed cap, which the result says so you do not quote a page you only read half of. " +
				"Cite the URL you read.",
			inputSchema: {
				type: "object",
				properties: {
					url: {
						type: "string",
						description:
							"The absolute http(s) URL, exactly as given or as web_search returned it — not a search-engine " +
							"redirect wrapper.",
					},
				},
				required: ["url"],
			},
		},
		{
			name: "save_page_to_knowledge",
			description:
				"Store one web page as a source of a knowledge base this agent is bound to, so it becomes searchable by " +
				"rag_search from then on. " +
				"Call it only when asked — by the user, or by a policy you were given — never because a search happened to " +
				"return something useful: saving is a write into the team's materials, and it costs the base a refresh job " +
				"every cycle afterwards. " +
				"Pass a kb_id from the bases bound to you; any other one is refused. The page is re-fetched by the platform, " +
				"so give the canonical URL rather than a cached copy, and tell the user the ingestion is queued rather than " +
				"immediately searchable.",
			inputSchema: {
				type: "object",
				properties: {
					kb_id: {
						type: "string",
						description:
							"The UUID of a knowledge base bound to this agent (rag_list_documents shows the bases and their documents).",
					},
					url: {
						type: "string",
						description: "The absolute http(s) URL of the page to store.",
					},
				},
				required: ["kb_id", "url"],
			},
		},
	];
}

export const WEB_TOOL_NAMES = [
	"web_search",
	"web_fetch",
	"save_page_to_knowledge",
] as const;

export async function handleWebTool(
	toolName: string,
	args: unknown,
	client: InterstormAPIWebClient,
): Promise<any> {
	switch (toolName) {
		case "web_search": {
			const input = SearchSchema.parse(args);
			const answer = await client.search(
				input.query,
				input.top ?? DEFAULT_WEB_TOP,
				input.fetch_top ?? 0,
			);
			return textAnswer(formatSearch(answer));
		}

		case "web_fetch": {
			const input = FetchSchema.parse(args);
			const answer = await client.fetchPage(input.url);
			return textAnswer(formatFetch(answer));
		}

		case "save_page_to_knowledge": {
			const input = SavePageSchema.parse(args);
			const answer = await client.savePage(input.kb_id, input.url);
			return textAnswer(formatSave(answer));
		}

		default:
			throw new Error(`Unknown web tool: ${toolName}`);
	}
}

/** Wraps an answer in the single text content block MCP tools return. */
function textAnswer(text: string): any {
	return { content: [{ type: "text", text }] };
}

/**
 * The search answer as numbered, citable blocks. Anything but `ok` gets the
 * status line first, because that is the part that decides the model's next
 * move; the results, if any, follow it.
 */
function formatSearch(answer: WebSearchAnswer): string {
	if (answer.results.length === 0) {
		// An engine that answered "ok" and sent nothing is the empty case,
		// whatever the server called it: the model's next move is the same.
		const status = answer.status === "ok" ? "empty" : answer.status;
		return statusLine(status, answer.error);
	}

	const lines = [
		`${answer.results.length} result${answer.results.length === 1 ? "" : "s"}` +
			(answer.provider ? ` from ${answer.provider}` : "") +
			(answer.status === "empty" ? " — none of them matched." : ".") +
			" Cite as [N] with the URL.",
		"",
	];
	if (answer.status !== "ok") {
		lines.push(statusLine(answer.status, answer.error), "");
	}
	answer.results.forEach((result, index) => {
		lines.push(...formatResult(index + 1, result));
	});
	if (answer.pages_failed && answer.pages_failed > 0) {
		lines.push(
			`${answer.pages_failed} of the requested pages could not be read; the snippets above still stand.`,
		);
	}
	return lines.join("\n").trimEnd();
}

/** One hit: the citable heading, the snippet, and the page text if it arrived. */
function formatResult(index: number, result: WebSearchResult): string[] {
	const lines = [`[${index}] ${result.title || "(untitled)"} — ${result.url}`];
	if (result.snippet) {
		lines.push(`    ${result.snippet}`);
	}
	if (result.page?.text) {
		lines.push(
			`    Page text${result.page.truncated ? " (cut short by the platform's limit — the page continues)" : ""}:`,
		);
		lines.push(indent(result.page.text.trim()));
	} else if (result.page_status && result.page_status !== "ok") {
		lines.push(
			`    Page not read: ${result.page_error || statusHint(result.page_status)}`,
		);
	}
	lines.push("");
	return lines;
}

/** A page read, flattened: one page, its title, its text. */
function formatFetch(answer: WebFetchAnswer): string {
	if (answer.status !== "ok") {
		return statusLine(answer.status, answer.error);
	}
	const lines = [`${answer.title || "(no title)"} — ${answer.url}`, ""];
	if (answer.truncated) {
		lines.push(
			"(The platform cut this text at its page limit — what follows is the beginning of the page, not all of it.)",
			"",
		);
	}
	lines.push(answer.text?.trim() || "The page carried no readable text.");
	return lines.join("\n").trimEnd();
}

/** What a save did, in the terms the next turn needs: id, state, budget. */
function formatSave(answer: SavePageAnswer): string {
	if (answer.status !== "ok") {
		return statusLine(answer.status, answer.error);
	}
	const lines = [
		`Saved as a knowledge base source${answer.source_name ? `: ${answer.source_name}` : ""}.`,
	];
	if (answer.document_id) {
		lines.push(`document_id: ${answer.document_id}`);
	}
	if (answer.kb_id) {
		lines.push(`kb_id: ${answer.kb_id}`);
	}
	if (answer.source_url) {
		lines.push(`url: ${answer.source_url}`);
	}
	lines.push(
		answer.changed
			? `Added now${answer.document_status ? ` — ingestion ${answer.document_status}` : ""}; it becomes searchable by rag_search once ready.`
			: `This URL was already a source of the base${answer.document_status ? ` (currently ${answer.document_status})` : ""}; nothing new was added.`,
	);
	if (typeof answer.remaining === "number") {
		lines.push(`Saves left today: ${answer.remaining}.`);
	}
	return lines.join("\n");
}

/** A refusal, stated as what to do next rather than as an error code. */
function statusLine(status: string, error?: string): string {
	const hint = statusHint(status);
	const reason = error ? ` (server said: ${error})` : "";
	return `Web tool returned "${status}"${reason}.\n${hint}`;
}

function statusHint(status: string): string {
	return (
		STATUS_HELP[status] ??
		"The web tool could not complete the call. Say what failed instead of inventing an answer."
	);
}

function indent(text: string): string {
	return text
		.split("\n")
		.map((line) => `    ${line}`)
		.join("\n");
}
