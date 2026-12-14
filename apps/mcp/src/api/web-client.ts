import type { InterstormConfig, SuccessEnvelope } from "../types/index.js";
import { formatApiRequestError } from "../utils/index.js";

/**
 * How many results a search returns when the caller does not say, and the two
 * ceilings the API clamps to. They mirror websearchdom's constants
 * (services/api/internal/domain/websearch/entity.go) so a tool that asks for
 * more gets the cap rather than an error, and the wording here never promises
 * more than the server will send.
 */
export const DEFAULT_WEB_TOP = 5;
export const MAX_WEB_TOP = 10;
export const MAX_WEB_FETCH_TOP = 2;

/**
 * The seven answers a web tool can carry. They are the whole point of the
 * envelope: a model has to tell "the engine found nothing" (rephrase and
 * search again) from "the engine refused us" (stop retrying) from "nobody set a
 * provider up" (tell the human) — a bare 200 with an empty list would collapse
 * all three into one sentence.
 */
export type WebStatus =
	| "ok"
	| "empty"
	| "blocked"
	| "not_configured"
	| "disabled"
	| "limited"
	| "failed";

/** One page reduced to readable text, as the API returns it. */
export interface WebPage {
	url: string;
	title: string;
	text: string;
	/** True when the server cut the text at its own cap, not when the page ends. */
	truncated: boolean;
}

/** One search hit. `page` is present only when fetch_top covered this result. */
export interface WebSearchResult {
	title: string;
	url: string;
	snippet: string;
	page?: WebPage;
	/** Why `page` is absent when one was asked for; empty when it arrived. */
	page_status?: string;
	page_error?: string;
}

export interface WebSearchAnswer {
	status: string;
	/** The engine that answered, so a fallback is visible rather than guessed. */
	provider?: string;
	results: WebSearchResult[];
	/** How many fetch_top pages did not arrive; the rest of the search stands. */
	pages_failed?: number;
	error?: string;
}

export interface WebFetchAnswer {
	status: string;
	url?: string;
	title?: string;
	text?: string;
	truncated?: boolean;
	error?: string;
}

export interface SavePageAnswer {
	status: string;
	document_id?: string;
	kb_id?: string;
	source_name?: string;
	source_url?: string;
	/** Ingestion state of the new document: only "ready" is searchable. */
	document_status?: string;
	chunk_count?: number;
	/** False when the base already held this URL and was simply refreshed. */
	changed?: boolean;
	/** Saves left in the agent's daily budget, after this call. */
	remaining?: number;
	error?: string;
}

/**
 * API client for the agent's web tools. Backs the web_search / web_fetch /
 * save_page_to_knowledge MCP tools.
 *
 * Every call goes to /agents/me/*, authorized by the agent's own API key alone.
 * The API process makes the actual outbound request, so the guards are the
 * platform's rather than this client's: the address is checked against
 * private/internal ranges before anything is fetched, results are cached and
 * rate-limited per agent, and the agent's own `web_enabled` switch plus the
 * deployment's decide whether a call is answered at all. A knowledge base the
 * agent is not bound to is a 403 on save_page_to_knowledge — one agent can
 * never write into another's materials.
 */
export class InterstormAPIWebClient {
	private config: InterstormConfig;

	constructor(config: InterstormConfig) {
		this.config = config;
	}

	private async request(
		method: string,
		path: string,
		body?: unknown,
	): Promise<any> {
		const url = `${this.config.baseURL}${path}`;
		const headers: Record<string, string> = {
			"Content-Type": "application/json",
			"X-API-Key": this.config.apiKey,
		};

		const response = await fetch(url, {
			method,
			headers,
			body: body === undefined ? undefined : JSON.stringify(body),
		});

		if (!response.ok) {
			const errorText = await response.text();
			throw new Error(
				formatApiRequestError(response.status, response.statusText, errorText),
			);
		}

		if (response.status === 204) {
			return undefined;
		}

		const jsonResponse = await response.json();

		// Handle SuccessEnvelope wrapper
		if (
			jsonResponse &&
			typeof jsonResponse === "object" &&
			"success" in jsonResponse
		) {
			const envelope = jsonResponse as SuccessEnvelope<any>;
			if (envelope.success) {
				return envelope.data;
			}
		}

		return jsonResponse;
	}

	/**
	 * Searches the configured engine. `fetchTop` expands that many of the
	 * leading hits into full page text in the same call, so a model that needs
	 * more than a snippet does not have to spend a second round trip.
	 */
	async search(
		query: string,
		top?: number,
		fetchTop?: number,
	): Promise<WebSearchAnswer> {
		const data = await this.request("POST", "/api/v1/agents/me/web/search", {
			query,
			top: top ?? 0,
			fetch_top: fetchTop ?? 0,
		});
		return {
			status: data?.status ?? "failed",
			provider: data?.provider,
			results: Array.isArray(data?.results) ? data.results : [],
			pages_failed: data?.pages_failed,
			error: data?.error,
		};
	}

	/** Reads one page and returns its text. */
	async fetchPage(url: string): Promise<WebFetchAnswer> {
		const data = await this.request("POST", "/api/v1/agents/me/web/fetch", {
			url,
		});
		return {
			status: data?.status ?? "failed",
			url: data?.url,
			title: data?.title,
			text: data?.text,
			truncated: data?.truncated === true,
			error: data?.error,
		};
	}

	/**
	 * Stores a page as a web source of one of the agent's own knowledge bases.
	 * Never called on the API's initiative: a search result only becomes a
	 * document when the model (or the user behind it) asks for it.
	 */
	async savePage(kbId: string, url: string): Promise<SavePageAnswer> {
		const data = await this.request("POST", "/api/v1/agents/me/rag/sources", {
			kb_id: kbId,
			url,
		});
		return {
			status: data?.status ?? "failed",
			document_id: data?.document_id,
			kb_id: data?.kb_id,
			source_name: data?.source_name,
			source_url: data?.source_url,
			document_status: data?.document_status,
			chunk_count: data?.chunk_count,
			changed: data?.changed,
			remaining: data?.remaining,
			error: data?.error,
		};
	}
}
