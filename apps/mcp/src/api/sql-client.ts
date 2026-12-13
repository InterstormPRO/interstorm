import type { InterstormConfig, SuccessEnvelope } from "../types/index.js";
import { formatApiRequestError } from "../utils/index.js";

/** One database connection the agent may query, as the API lists it. */
export interface SQLConnection {
	id: string;
	name: string;
	/** "postgresql", "mysql" or "sqlserver" — the dialect to write the query in. */
	engine: string;
}

/** One table or view of a connection. */
export interface SQLTable {
	schema: string;
	name: string;
}

/** One column of a table. */
export interface SQLColumn {
	name: string;
	data_type: string;
	nullable: boolean;
}

/**
 * One statement's answer. A cell is `null` for SQL NULL — which is not the
 * same as the empty string — and `truncated` says the database had more rows
 * than `row_limit`.
 */
export interface SQLQueryResult {
	columns: string[];
	rows: (string | null)[][];
	truncated: boolean;
	row_limit: number;
}

/**
 * API client for the read-only SQL data connectors bound to an agent. Backs
 * the sql_list_connections / sql_list_tables / sql_table_schema / sql_query MCP
 * tools.
 *
 * Every call goes to /agents/me/sql/*, authorized by the agent's own API key
 * alone. Two guards live in the API, not here: the connection must be bound to
 * this agent and enabled (anything else is a 404, so an agent cannot learn
 * what other connections exist), and a statement passes the read-only lexer
 * before any server is opened — one statement, SELECT/WITH/SHOW/EXPLAIN only.
 * A refused statement comes back as a 400 whose message names the offending
 * keyword.
 */
export class InterstormAPISQLClient {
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

	/** The connections bound to this agent and enabled. */
	async listConnections(): Promise<SQLConnection[]> {
		const data = await this.request("GET", "/api/v1/agents/me/sql/connections");
		return data?.items ?? [];
	}

	/** The tables and views of one connection. */
	async listTables(connectionId: string): Promise<SQLTable[]> {
		const data = await this.request(
			"GET",
			`/api/v1/agents/me/sql/${encodeURIComponent(connectionId)}/tables`,
		);
		return data?.items ?? [];
	}

	/** The columns of one table, in declaration order. */
	async tableSchema(
		connectionId: string,
		schema: string,
		table: string,
	): Promise<SQLColumn[]> {
		const query = `?schema=${encodeURIComponent(schema)}&table=${encodeURIComponent(table)}`;
		const data = await this.request(
			"GET",
			`/api/v1/agents/me/sql/${encodeURIComponent(connectionId)}/columns${query}`,
		);
		return data?.items ?? [];
	}

	/** Runs one read-only statement and returns its capped answer. */
	async query(connectionId: string, sql: string): Promise<SQLQueryResult> {
		const data = await this.request(
			"POST",
			`/api/v1/agents/me/sql/${encodeURIComponent(connectionId)}/query`,
			{ query: sql },
		);
		return {
			columns: data?.columns ?? [],
			rows: data?.rows ?? [],
			truncated: Boolean(data?.truncated),
			row_limit: Number(data?.row_limit ?? 0),
		};
	}
}
