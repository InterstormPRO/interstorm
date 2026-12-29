import { describe, expect, it } from "vitest";
import {
	apiHeaders,
	CONVERSATION_ID_HEADER,
	jsonApiHeaders,
} from "../../api/headers.js";
import type { InterstormConfig } from "../../types/index.js";

const CONFIG: InterstormConfig = {
	apiKey: "key123",
	baseURL: "https://api.example.com",
};

describe("apiHeaders", () => {
	it("sends X-API-Key without a conversation header when no conversation is configured", () => {
		expect(apiHeaders(CONFIG)).toEqual({ "X-API-Key": "key123" });
	});

	it("adds X-Interstorm-Conversation-Id when conversationId is set", () => {
		expect(apiHeaders({ ...CONFIG, conversationId: "conv-1" })).toEqual({
			"X-API-Key": "key123",
			[CONVERSATION_ID_HEADER]: "conv-1",
		});
	});

	it("preserves extra headers and does not add Content-Type by default", () => {
		expect(apiHeaders(CONFIG, { Accept: "application/pdf" })).toEqual({
			"X-API-Key": "key123",
			Accept: "application/pdf",
		});
	});
});

describe("jsonApiHeaders", () => {
	it("adds Content-Type and conversation header", () => {
		expect(jsonApiHeaders({ ...CONFIG, conversationId: "conv-1" })).toEqual({
			"X-API-Key": "key123",
			"Content-Type": "application/json",
			[CONVERSATION_ID_HEADER]: "conv-1",
		});
	});

	it("lets callers override extra headers", () => {
		expect(
			jsonApiHeaders(CONFIG, {
				"Content-Type": "application/merge-patch+json",
			}),
		).toEqual({
			"X-API-Key": "key123",
			"Content-Type": "application/merge-patch+json",
		});
	});
});
