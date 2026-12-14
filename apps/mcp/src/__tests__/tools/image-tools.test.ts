import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
	getImageTools,
	handleImageTool,
	IMAGE_TOOL_NAMES,
} from "../../tools/image-tools.js";
import type { GeneratedConversationImage } from "../../types/index.js";

const RESULT: GeneratedConversationImage = {
	attachment: {
		id: "att-1",
		conversation_id: "conv-1",
		file_id: "file-1",
		created_at: "2026-01-01T00:00:00Z",
		file: {
			id: "file-1",
			file_name: "generated-image-20260101-000000.png",
			content_type: "image/png",
			file_size: 1536 * 1024,
			created_at: "2026-01-01T00:00:00Z",
		},
	},
	model: "gpt-image-1",
	size: "1024x1024",
};

function makeClient(overrides: Record<string, unknown> = {}) {
	return {
		generateConversationImage: vi.fn().mockResolvedValue(RESULT),
		...overrides,
	} as any;
}

function textOf(result: any): string {
	return result.content.map((block: any) => block.text).join("\n");
}

describe("getImageTools", () => {
	it("exposes generate_image with only the prompt required", () => {
		const tools = getImageTools();
		expect(tools.map((t) => t.name)).toEqual([...IMAGE_TOOL_NAMES]);

		const tool = tools[0];
		expect(tool.inputSchema.required).toEqual(["prompt"]);
		expect(Object.keys(tool.inputSchema.properties ?? {})).toEqual([
			"prompt",
			"size",
			"fileName",
			"conversationId",
		]);
	});

	it("tells the model to generate instead of describing the picture", () => {
		const description = getImageTools()[0].description ?? "";
		expect(description).toContain("do not describe what you would generate");
	});

	it("names the remedy for an instance without a configured provider", () => {
		const description = getImageTools()[0].description ?? "";
		expect(description).toContain("IMAGE_PROVIDER_NOT_CONFIGURED");
		expect(description).toContain("administrator");
	});
});

describe("handleImageTool generate_image", () => {
	const previous = process.env.INTERSTORM_CONVERSATION_ID;

	beforeEach(() => {
		process.env.INTERSTORM_CONVERSATION_ID = "conv-from-env";
	});

	afterEach(() => {
		if (previous === undefined) delete process.env.INTERSTORM_CONVERSATION_ID;
		else process.env.INTERSTORM_CONVERSATION_ID = previous;
	});

	it("generates in the conversation the MCP server runs in", async () => {
		const client = makeClient();
		await handleImageTool("generate_image", { prompt: "a red fox" }, client);

		expect(client.generateConversationImage).toHaveBeenCalledWith(
			"conv-from-env",
			{ prompt: "a red fox", size: undefined, fileName: undefined },
		);
	});

	it("prefers an explicit conversationId over the environment", async () => {
		const client = makeClient();
		await handleImageTool(
			"generate_image",
			{ conversationId: "conv-explicit", prompt: "a red fox" },
			client,
		);

		expect(client.generateConversationImage).toHaveBeenCalledWith(
			"conv-explicit",
			expect.objectContaining({ prompt: "a red fox" }),
		);
	});

	it("passes the size and file name through untouched", async () => {
		const client = makeClient();
		await handleImageTool(
			"generate_image",
			{ prompt: "a red fox", size: "1792x1024", fileName: "fox.png" },
			client,
		);

		expect(client.generateConversationImage).toHaveBeenCalledWith(
			"conv-from-env",
			{ prompt: "a red fox", size: "1792x1024", fileName: "fox.png" },
		);
	});

	it("reports the attachment so the model knows the picture is delivered", async () => {
		const text = textOf(
			await handleImageTool(
				"generate_image",
				{ prompt: "a red fox" },
				makeClient(),
			),
		);
		expect(text).toContain("generated-image-20260101-000000.png");
		expect(text).toContain("(1.5 MB)");
		expect(text).toContain("gpt-image-1");
		expect(text).toContain("image card");
		expect(text).toContain("attachment_id: att-1");
	});

	it("falls back to the file id when the file metadata is missing", async () => {
		const client = makeClient({
			generateConversationImage: vi.fn().mockResolvedValue({
				...RESULT,
				attachment: { ...RESULT.attachment, file: null },
			}),
		});
		const text = textOf(
			await handleImageTool("generate_image", { prompt: "a red fox" }, client),
		);
		expect(text).toContain("Generated file-1 with gpt-image-1");
		expect(text).not.toContain("(");
	});

	it("rejects an empty prompt before calling the API", async () => {
		const client = makeClient();
		await expect(
			handleImageTool("generate_image", { prompt: "" }, client),
		).rejects.toThrow();
		expect(client.generateConversationImage).not.toHaveBeenCalled();
	});

	it("refuses to guess a conversation outside a chat", async () => {
		delete process.env.INTERSTORM_CONVERSATION_ID;
		const client = makeClient();
		await expect(
			handleImageTool("generate_image", { prompt: "a red fox" }, client),
		).rejects.toThrow(/conversationId is required/);
		expect(client.generateConversationImage).not.toHaveBeenCalled();
	});
});
