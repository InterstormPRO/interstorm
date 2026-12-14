import type { InterstormConfig, SuccessEnvelope } from "../types/index.js";
import { formatApiRequestError } from "../utils/index.js";

/**
 * One fact an agent chose to remember across conversations, as the API returns
 * it (see services/api migration 000095_agent_memories.sql).
 */
export interface AgentMemory {
	id: string;
	agent_id: string;
	/** The project the memory belongs to; absent for a global (project-less) memory. */
	project_id?: string;
	/** Who taught it, when a human did. */
	account_id?: string;
	content: string;
	created_at: string;
	/** Last time the memory was recalled into a prompt. */
	last_used_at?: string;
}

/**
 * API client for an agent's own long-term memory. Backs the memory_save /
 * memory_list / memory_delete MCP tools.
 *
 * Every call goes to /agents/me/memories*, which is authorized by the agent's
 * own API key alone: a memory belongs to the agent, and an agent can only ever
 * reach its own rows. There is no project permission involved — the project id
 * is not a permission claim here, it is the memory's *scope*, so one project's
 * notes never surface in another.
 */
export class InterstormAPIMemoryClient {
	private config: InterstormConfig;

	constructor(config: InterstormConfig) {
		this.config = config;
	}

	/**
	 * The scope a memory defaults to when the model does not name one: the
	 * project this agent is pinned to (INTERSTORM_PROJECT_ID), if any. Undefined for
	 * a global agent, where the scope is the project-less one unless the model
	 * passes an explicit projectId.
	 */
	get defaultProjectId(): string | undefined {
		return this.config.projectId;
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
	 * Lists the agent's memories in one scope, newest first. Omitting
	 * projectId reads the global (project-less) scope.
	 */
	async list(projectId?: string): Promise<AgentMemory[]> {
		const query = projectId
			? `?project_id=${encodeURIComponent(projectId)}`
			: "";
		const data = await this.request(
			"GET",
			`/api/v1/agents/me/memories${query}`,
		);
		return data?.items ?? [];
	}

	/** Stores one memory in the given scope. */
	async save(content: string, projectId?: string): Promise<AgentMemory> {
		return this.request("POST", "/api/v1/agents/me/memories", {
			content,
			project_id: projectId,
		});
	}

	/** Forgets one memory by id. */
	async forget(memoryId: string): Promise<void> {
		await this.request("DELETE", `/api/v1/agents/me/memories/${memoryId}`);
	}
}
