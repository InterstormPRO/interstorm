import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import type { InterstormAPIConversationClient } from "../api/index.js";
import { formatFileSize } from "../utils/index.js";
import { resolveConversationId } from "./conversation-tools.js";

// ── Zod schema ────────────────────────────────────────────────────────────────

const GenerateImageSchema = z.object({
	conversationId: z.string().optional(),
	prompt: z.string().min(1),
	size: z.string().optional(),
	fileName: z.string().optional(),
});

/** Every tool routed through handleImageTool. */
export const IMAGE_TOOL_NAMES = ["generate_image"] as const;

// ── Tool definition ────────────────────────────────────────────────────────────

export function getImageTools(): Tool[] {
	return [
		{
			name: "generate_image",
			description:
				"Generate a picture with the image provider the workspace administrator configured, and attach it to the current conversation so the person you are chatting with sees it as an image card in the thread. " +
				"Use this whenever someone asks for a picture, photo, illustration, drawing, logo concept or similar — do not describe what you would generate instead of generating it. " +
				"The generator has no access to this conversation, so write a self-contained prompt: subject, style, composition, and any text that must appear. " +
				"One image per call; generation usually takes 10-60 seconds. " +
				"If it fails with IMAGE_PROVIDER_NOT_CONFIGURED, no provider has been set up on this instance — tell the user an administrator has to configure it in the image provider settings.",
			inputSchema: {
				type: "object",
				properties: {
					prompt: {
						type: "string",
						description:
							"What to draw, described concretely and self-contained (subject, style, composition, colors).",
					},
					size: {
						type: "string",
						description:
							"Optional WxH pixel size, e.g. 1024x1024, 1792x1024, 1024x1792. Defaults to the provider's configured size.",
					},
					fileName: {
						type: "string",
						description:
							"Optional file name for the attachment (an extension is added when missing). Defaults to a timestamped name.",
					},
					conversationId: {
						type: "string",
						description:
							"Optional conversation UUID. Defaults to the conversation this MCP server is running inside.",
					},
				},
				required: ["prompt"],
			},
		},
	];
}

// ── Tool handler ──────────────────────────────────────────────────────────────

export async function handleImageTool(
	toolName: string,
	args: unknown,
	client: InterstormAPIConversationClient,
): Promise<any> {
	switch (toolName) {
		case "generate_image": {
			const parsed = GenerateImageSchema.parse(args);
			const conversationId = resolveConversationId(parsed.conversationId);
			const result = await client.generateConversationImage(conversationId, {
				prompt: parsed.prompt,
				size: parsed.size,
				fileName: parsed.fileName,
			});
			const file = result.attachment.file;
			const name = file?.file_name ?? result.attachment.file_id;
			const size = file ? ` (${formatFileSize(file.file_size)})` : "";
			return {
				content: [
					{
						type: "text",
						text: `Generated ${name}${size} with ${result.model} and attached it to the conversation. The person you are chatting with will see it in the thread as an image card. [attachment_id: ${result.attachment.id}]`,
					},
				],
			};
		}

		default:
			throw new Error(`Unknown image tool: ${toolName}`);
	}
}
