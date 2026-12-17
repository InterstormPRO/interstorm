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
	/**
	 * The objects this memory keeps next to its text — a template, a logo.
	 * Always an array from the API, empty for a text-only memory.
	 */
	files?: AgentMemoryFile[];
}

/**
 * One file an agent's memory holds, as of migration
 * 000141_agent_memory_files.sql. The API returns metadata only: the text it
 * extracted at upload time is deliberately absent from the payload, so a
 * consumer that needs it reads the bytes itself.
 */
export interface AgentMemoryFile {
	/** The link row — what the download and delete routes take. */
	id: string;
	/** The shared files registry row. */
	file_id: string;
	memory_id: string;
	file_name: string;
	content_type: string;
	size: number;
	/** none | ready | failed | skipped | too_large. */
	extract_status: string;
	created_at: string;
}

/**
 * API client for an agent's own long-term memory. Backs the memory_save /
 * memory_list / memory_delete / memory_save_file / get_memory_file MCP tools.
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

	/**
	 * Stores one file in the agent's memory, as a new memory of its own (the
	 * optional `content` is that memory's text, which may be empty — a memory
	 * may hold a file and nothing else).
	 *
	 * Multipart rather than JSON because the bytes are the payload. No
	 * Content-Type header is set: fetch writes the multipart boundary itself,
	 * and a hand-set one would be missing it.
	 */
	async saveFile(input: {
		fileName: string;
		contentType?: string;
		data: Uint8Array;
		content?: string;
		projectId?: string;
	}): Promise<AgentMemory> {
		const url = `${this.config.baseURL}/api/v1/agents/me/memories/files`;
		// Copy into a fresh ArrayBuffer-backed view: readFile() hands back a
		// Buffer whose backing store is typed ArrayBufferLike, which Blob's
		// BlobPart does not accept without narrowing it first.
		const bytes = new Uint8Array(input.data.byteLength);
		bytes.set(input.data);
		const form = new FormData();
		form.append(
			"file",
			new Blob([bytes], {
				type: input.contentType || "application/octet-stream",
			}),
			input.fileName,
		);
		if (input.content) form.append("content", input.content);
		if (input.projectId) form.append("project_id", input.projectId);

		const response = await fetch(url, {
			method: "POST",
			headers: { "X-API-Key": this.config.apiKey },
			body: form,
		});
		return this.unwrap<AgentMemory>(response);
	}

	/**
	 * Reads one memory file's bytes through the agent's own content route.
	 *
	 * Through the API rather than a presigned URL for the same reason
	 * views-client's downloadAttachmentContent does: an MCP server confined to
	 * an internal Docker network may resolve `api` but not the storage host.
	 */
	async downloadMemoryFileContent(
		memoryFileId: string,
	): Promise<{ buffer: ArrayBuffer; contentType?: string }> {
		const response = await fetch(this.memoryFileUrl(memoryFileId), {
			headers: { "X-API-Key": this.config.apiKey },
		});
		if (!response.ok) {
			const errorText = await response.text().catch(() => "");
			throw new Error(
				formatApiRequestError(response.status, response.statusText, errorText),
			);
		}
		return {
			buffer: await response.arrayBuffer(),
			contentType: response.headers.get("content-type") ?? undefined,
		};
	}

	/**
	 * The address a human (or another tool) can fetch the original from. There
	 * is no presigned variant: the route is authorized by the agent's own API
	 * key, so the link is only useful to a caller already holding that key —
	 * which is what makes it a pointer rather than a share.
	 */
	getMemoryFileDownloadUrl(memoryFileId: string): string {
		return `${this.memoryFileUrl(memoryFileId)}?download=1`;
	}

	private memoryFileUrl(memoryFileId: string): string {
		return `${this.config.baseURL}/api/v1/agents/me/memories/files/${encodeURIComponent(memoryFileId)}/content`;
	}

	/** Unwraps one response's success envelope, the same shape request() does. */
	private async unwrap<T>(response: Response): Promise<T> {
		if (!response.ok) {
			const errorText = await response.text().catch(() => "");
			throw new Error(
				formatApiRequestError(response.status, response.statusText, errorText),
			);
		}
		if (response.status === 204) return undefined as T;
		const jsonResponse = await response.json();
		if (
			jsonResponse &&
			typeof jsonResponse === "object" &&
			"success" in jsonResponse
		) {
			const envelope = jsonResponse as SuccessEnvelope<T>;
			if (envelope.success) return envelope.data;
		}
		return jsonResponse as T;
	}
}
