import type {
	AgentConversation,
	ConversationAttachment,
	ConversationEventPage,
	ConversationEventWindow,
	GeneratedConversationImage,
	InterstormConfig,
	SuccessEnvelope,
} from "../types/index.js";
import { formatApiRequestError } from "../utils/index.js";

/**
 * Read-only API client for another conversation's transcript. Backs the
 * read_conversation MCP tool, which lets an agent pull in a Conversation
 * attached as chat context (or otherwise referenced by ID) the same way
 * get_task/read_doc already do for a Task/Document.
 *
 * Calls GET /agents/me/conversations/:id(/events) — an agent-authenticated
 * self-service path, deliberately distinct from the human-facing
 * GET /projects/:projectId/conversations/:id and GET /agents/conversations/:id
 * endpoints the frontend uses. Both of those require a human member/actor
 * identity (project_members.id or actor_account_id) to authorize against; a
 * bare agent calling with its own API key has neither (agents aren't
 * project members, and a plain project-scoped chat trigger never carries an
 * actor_account_id), so calling them here always failed — with "member not
 * found" (404) on the project-scoped path, or a mis-scoped lookup on the
 * global path, regardless of which one this tool guessed at based on
 * whether the caller happened to pass a projectId. The /agents/me path
 * sidesteps this entirely: the API gates it on the calling agent's own
 * conversations.read grant (judged from the API key alone; see
 * agentdom.Service.GetConversationForAgent's doc comment for the data rules),
 * so there's no project/global split — and no projectId parameter — for the
 * caller to get wrong.
 *
 * Only covers GET .../conversations/:id and GET .../conversations/:id/events
 * — every other conversation endpoint (send message, stop, pause,
 * heartbeat) belongs to the conversation the calling agent is actually
 * running inside, not one it's reading for context, so there's no need to
 * mirror those here.
 */
export class InterstormAPIConversationClient {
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

		// Fallback for responses not wrapped in SuccessEnvelope
		return jsonResponse;
	}

	private async get(path: string): Promise<any> {
		return this.request("GET", path);
	}

	/** Builds the shared after/before/limit query string for an events window. */
	private buildEventWindowQuery(window: ConversationEventWindow): string {
		const params: string[] = [];
		if (window.after) params.push(`after=${encodeURIComponent(window.after)}`);
		if (window.before)
			params.push(`before=${encodeURIComponent(window.before)}`);
		if (window.limit !== undefined) params.push(`limit=${window.limit}`);
		return params.length > 0 ? `?${params.join("&")}` : "";
	}

	/** Normalizes the {items, total, next_cursor, prev_cursor} envelope shared
	 * by both events endpoints (see writeConversationEventWindowResponse). */
	private toEventPage(response: any): ConversationEventPage {
		return {
			items: response?.items ?? [],
			total: response?.total ?? 0,
			next_cursor: response?.next_cursor ?? null,
			prev_cursor: response?.prev_cursor ?? null,
		};
	}

	async getConversation(conversationId: string): Promise<AgentConversation> {
		return this.get(`/api/v1/agents/me/conversations/${conversationId}`);
	}

	async listConversationEvents(
		conversationId: string,
		window: ConversationEventWindow = {},
	): Promise<ConversationEventPage> {
		const query = this.buildEventWindowQuery(window);
		const response = await this.get(
			`/api/v1/agents/me/conversations/${conversationId}/events${query}`,
		);
		return this.toEventPage(response);
	}

	/**
	 * Uploads one file to a conversation as an artifact тАФ the attach_conversation_file
	 * tool. Multipart, not JSON: the bytes go straight through, and the API
	 * writes the object itself (there is no presigned-PUT step here, unlike
	 * task attachments тАФ the caller already holds the data).
	 */
	async attachConversationFile(
		conversationId: string,
		input: { fileName: string; contentType?: string; data: Uint8Array },
	): Promise<ConversationAttachment> {
		const url = `${this.config.baseURL}/api/v1/agents/me/conversations/${conversationId}/attachments`;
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

		// No Content-Type header: fetch sets the multipart boundary itself.
		const response = await fetch(url, {
			method: "POST",
			headers: { "X-API-Key": this.config.apiKey },
			body: form,
		});

		if (!response.ok) {
			const errorText = await response.text();
			throw new Error(
				formatApiRequestError(response.status, response.statusText, errorText),
			);
		}

		const jsonResponse = await response.json();
		if (
			jsonResponse &&
			typeof jsonResponse === "object" &&
			"success" in jsonResponse
		) {
			const envelope = jsonResponse as SuccessEnvelope<ConversationAttachment>;
			if (envelope.success) return envelope.data;
		}
		return jsonResponse as ConversationAttachment;
	}

	/** Lists every file attached to a conversation, oldest first. */
	async listConversationAttachments(
		conversationId: string,
	): Promise<ConversationAttachment[]> {
		const data = await this.get(
			`/api/v1/agents/me/conversations/${conversationId}/attachments`,
		);
		return (data ?? []) as ConversationAttachment[];
	}

	/**
	 * Generates one image through the workspace's configured provider and
	 * stores it as a conversation attachment — the generate_image tool. The
	 * provider call runs on the API side, so no image bytes travel through
	 * this process and no provider key ever reaches the model.
	 */
	async generateConversationImage(
		conversationId: string,
		input: { prompt: string; size?: string; fileName?: string },
	): Promise<GeneratedConversationImage> {
		const payload: Record<string, string> = { prompt: input.prompt };
		if (input.size) payload.size = input.size;
		if (input.fileName) payload.file_name = input.fileName;
		return this.request(
			"POST",
			`/api/v1/agents/me/conversations/${conversationId}/images`,
			payload,
		);
	}
}
