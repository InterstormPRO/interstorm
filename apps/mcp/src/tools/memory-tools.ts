import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import type { InterstormAPIMemoryClient } from "../api/index.js";

const SaveMemorySchema = z.object({
	content: z.string().min(1).max(4000),
	projectId: z.string().optional(),
});

const ListMemoriesSchema = z.object({
	projectId: z.string().optional(),
});

const DeleteMemorySchema = z.object({
	memoryId: z.string().min(1),
});

export function getMemoryTools(): Tool[] {
	return [
		{
			name: "memory_save",
			description:
				"Remember one durable fact so it is available in later conversations without being asked again. " +
				"Save what will still be true and useful next month: how a project is set up, a decision and why it was made, " +
				"a naming/formatting rule the user insists on, how the user likes to be answered. " +
				"Write it as a standalone sentence — it is pasted into a future conversation with no surrounding context, so never write " +
				"'as we discussed' or leave pronouns pointing at something outside the sentence. " +
				"One fact per call; do not use this to summarize a conversation. " +
				"Do NOT save: secrets, API keys, passwords or tokens; one-off task details; anything the user can re-read in this transcript; " +
				"your own guesses or provisional conclusions. " +
				"Calling this zero times in a conversation is a normal, correct outcome.",
			inputSchema: {
				type: "object",
				properties: {
					content: {
						type: "string",
						description:
							"The memory itself, as one self-contained sentence or short paragraph (max 4000 characters).",
					},
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project this memory belongs to. Omit it when working in the project this agent is pinned to, " +
							"and when the fact is not project-specific (a global chat).",
					},
				},
				required: ["content"],
			},
		},
		{
			name: "memory_list",
			description:
				"List the memories you currently keep, newest first, each with the id memory_delete needs. " +
				"Use it when the user asks what you remember, or before saving something that may already be stored.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project to list memories for. Omit it in the project this agent is pinned to, " +
							"or to list global (project-less) memories.",
					},
				},
			},
		},
		{
			name: "memory_delete",
			description:
				"Forget one memory by its id. Use it when the user says something you remembered is wrong, outdated, or was " +
				"never true — then save the corrected fact with memory_save if there is one. Get the id from memory_list.",
			inputSchema: {
				type: "object",
				properties: {
					memoryId: {
						type: "string",
						description: "The memory's id, as shown by memory_list.",
					},
				},
				required: ["memoryId"],
			},
		},
	];
}

export const MEMORY_TOOL_NAMES = [
	"memory_save",
	"memory_list",
	"memory_delete",
] as const;

/**
 * The scope a memory lands in. A pinned project agent gets its project from
 * INTERSTORM_PROJECT_ID (the client's own config), so the model never has to repeat
 * it; an unpinned agent must name the project explicitly — the system prompt
 * tells it to, and passing the wrong one is caught server-side by the
 * single-project check in server.ts.
 */
function resolveProjectId(
	explicit: string | undefined,
	client: InterstormAPIMemoryClient,
): string | undefined {
	return explicit ?? client.defaultProjectId;
}

export async function handleMemoryTool(
	toolName: string,
	args: unknown,
	client: InterstormAPIMemoryClient,
): Promise<any> {
	switch (toolName) {
		case "memory_save": {
			const input = SaveMemorySchema.parse(args);
			const memory = await client.save(
				input.content,
				resolveProjectId(input.projectId, client),
			);
			return {
				content: [
					{
						type: "text",
						text: `Remembered (id: ${memory.id}).`,
					},
				],
			};
		}

		case "memory_list": {
			const input = ListMemoriesSchema.parse(args ?? {});
			const memories = await client.list(
				resolveProjectId(input.projectId, client),
			);
			if (memories.length === 0) {
				return {
					content: [{ type: "text", text: "No memories stored yet." }],
				};
			}
			const lines = memories.map((m) => `- id: ${m.id} — ${m.content}`);
			return {
				content: [{ type: "text", text: lines.join("\n") }],
			};
		}

		case "memory_delete": {
			const input = DeleteMemorySchema.parse(args);
			await client.forget(input.memoryId);
			return {
				content: [{ type: "text", text: "Memory deleted." }],
			};
		}

		default:
			throw new Error(`Unknown memory tool: ${toolName}`);
	}
}
