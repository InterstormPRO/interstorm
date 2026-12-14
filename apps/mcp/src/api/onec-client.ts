import type { InterstormConfig, SuccessEnvelope } from "../types/index.js";
import { formatApiRequestError } from "../utils/index.js";

/** One 1C publication the agent may read, as the API lists it. */
export interface OnecConnection {
	id: string;
	name: string;
	/** The infobase/publication label; may be empty. */
	database: string;
}

/** One entity set of a publication, e.g. Catalog_Номенклатура. */
export interface OnecEntity {
	name: string;
	/**
	 * catalog, document, information_register, accumulation_register or
	 * constant — the 1C configuration family the set belongs to.
	 */
	kind: string;
}

/**
 * One page of one entity set. A cell is `null` for JSON null; a nested 1C
 * reference arrives as compact JSON carrying its Ref_Key and Description.
 */
export interface OnecData {
	columns: string[];
	rows: (string | null)[][];
	top: number;
	skip: number;
	/** Whether another page is worth asking for. */
	has_more: boolean;
	/** True when the API answered from its 60-second cache. */
	cached: boolean;
}

/** Optional window of one entity-set read. */
export interface OnecDataOptions {
	filter?: string;
	top?: number;
	skip?: number;
}

/**
 * API client for the read-only 1C connectors bound to an agent. Backs the
 * onec_list_connections / onec_list_entities / onec_entity_data MCP tools.
 *
 * Every call goes to /agents/me/onec/*, authorized by the agent's own API key
 * alone, and every one of them is a GET: there is no write path in this client
 * or in the API behind it. The connection must be bound to this agent and
 * enabled (anything else is a 404), and an entity set must appear in the
 * publication's $metadata before it can be read.
 */
export class InterstormAPIOnecClient {
	private config: InterstormConfig;

	constructor(config: InterstormConfig) {
		this.config = config;
	}

	private async request(method: string, path: string): Promise<any> {
		const url = `${this.config.baseURL}${path}`;
		const headers: Record<string, string> = {
			"Content-Type": "application/json",
			"X-API-Key": this.config.apiKey,
		};

		const response = await fetch(url, { method, headers });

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

	/** The 1C publications bound to this agent and enabled. */
	async listConnections(): Promise<OnecConnection[]> {
		const data = await this.request(
			"GET",
			"/api/v1/agents/me/onec/connections",
		);
		return data?.items ?? [];
	}

	/** The entity sets of one publication, from the 24-hour metadata cache. */
	async listEntities(connectionId: string): Promise<OnecEntity[]> {
		const data = await this.request(
			"GET",
			`/api/v1/agents/me/onec/${encodeURIComponent(connectionId)}/entities`,
		);
		return data?.items ?? [];
	}

	/** One page of one entity set, with an optional $filter and window. */
	async entityData(
		connectionId: string,
		entity: string,
		options: OnecDataOptions = {},
	): Promise<OnecData> {
		const params = new URLSearchParams();
		if (options.filter) params.set("filter", options.filter);
		if (options.top !== undefined) params.set("top", String(options.top));
		if (options.skip !== undefined) params.set("skip", String(options.skip));
		const query = params.size > 0 ? `?${params.toString()}` : "";

		const data = await this.request(
			"GET",
			`/api/v1/agents/me/onec/${encodeURIComponent(connectionId)}/entities/${encodeURIComponent(entity)}/data${query}`,
		);
		return {
			columns: data?.columns ?? [],
			rows: data?.rows ?? [],
			top: Number(data?.top ?? 0),
			skip: Number(data?.skip ?? 0),
			has_more: Boolean(data?.has_more),
			cached: Boolean(data?.cached),
		};
	}
}
