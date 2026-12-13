import type { InterstormConfig, SuccessEnvelope } from "../types/index.js";
import { formatApiRequestError } from "../utils/index.js";

/**
 * One passage a knowledge-base search returned, as the API reports it (see
 * services/api's dto.KnowledgeFragmentResponse). `content` is the chunk text
 * itself, so it is what the model reads; the rest is what a citation needs.
 */
export interface KnowledgeFragment {
	chunk_id: string;
	document_id: string;
	kb_id: string;
	kb_name: string;
	/** The document's name: a file name, a page title, or a web URL's title. */
	source_name: string;
	source_url?: string;
	heading?: string;
	chunk_index: number;
	content: string;
	/** Relevance within this one response; higher is closer to the query. */
	score: number;
	/**
	 * True when the semantic search was unavailable and this came from the
	 * text fallback — the score is trigram similarity, not cosine distance.
	 */
	lexical?: boolean;
}

/** One document an agent's knowledge bases know about. */
export interface KnowledgeDocument {
	id: string;
	kb_id: string;
	source_name: string;
	source_type: string;
	source_url?: string;
	mime?: string;
	bytes: number;
	/** "queued", "processing", "ready" or "failed" — only "ready" is searchable. */
	status: string;
	error?: string;
	chunk_count: number;
	added_at: string;
	processed_at?: string;
}

/** The default number of fragments a search returns, per the spec. */
export const DEFAULT_RAG_TOP_K = 5;

/**
 * API client for an agent's own knowledge bases. Backs the rag_search /
 * rag_list_documents MCP tools.
 *
 * Every call goes to /agents/me/rag*, which is authorized by the agent's own
 * API key alone. The binding filter lives in the API: a search with no kb_id
 * covers exactly the bases bound to the calling agent, and naming a base the
 * agent is not bound to is a 403 — so there is no path by which one agent
 * reads another's knowledge, whatever the user's project permissions are.
 */
export class InterstormAPIRAGClient {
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
	 * Searches the knowledge bases bound to this agent. Omitting kbId searches
	 * all of them; naming one narrows the search (and is rejected by the API
	 * if the agent isn't bound to it).
	 */
	async search(
		query: string,
		kbId?: string,
		topK: number = DEFAULT_RAG_TOP_K,
	): Promise<KnowledgeFragment[]> {
		const data = await this.request("POST", "/api/v1/agents/me/rag/search", {
			query,
			kb_id: kbId ?? null,
			top_k: topK,
		});
		return data?.items ?? [];
	}

	/** Lists the documents behind the bound bases, optionally just one base's. */
	async listDocuments(kbId?: string): Promise<KnowledgeDocument[]> {
		const query = kbId ? `?kb_id=${encodeURIComponent(kbId)}` : "";
		const data = await this.request(
			"GET",
			`/api/v1/agents/me/rag/documents${query}`,
		);
		return data?.items ?? [];
	}
}
