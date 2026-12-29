import type { InterstormConfig } from "../types/index.js";

/** Header naming the conversation an agent request is acting in. */
export const CONVERSATION_ID_HEADER = "X-Interstorm-Conversation-Id";

/**
 * Builds the headers every Interstorm API request carries: the API key and,
 * when the server runs inside a conversation, its id. Core binds an agent-key
 * request to the user the conversation belongs to instead of trusting the
 * agent's own project memberships.
 */
export function apiHeaders(
	config: InterstormConfig,
	extra?: Record<string, string>,
): Record<string, string> {
	const headers: Record<string, string> = {
		"X-API-Key": config.apiKey,
		...extra,
	};
	if (config.conversationId) {
		headers[CONVERSATION_ID_HEADER] = config.conversationId;
	}
	return headers;
}

/** apiHeaders plus the JSON content type. */
export function jsonApiHeaders(
	config: InterstormConfig,
	extra?: Record<string, string>,
): Record<string, string> {
	return apiHeaders(config, {
		"Content-Type": "application/json",
		...extra,
	});
}
