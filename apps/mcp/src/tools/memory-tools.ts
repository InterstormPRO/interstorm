import { readFile } from "node:fs/promises";
import { basename } from "node:path";
import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import type { InterstormAPIMemoryClient } from "../api/index.js";
import { formatFileSize } from "../utils/index.js";
import {
	classifyAttachment,
	guessContentType,
	MAX_IMAGE_BYTES,
	MAX_TEXT_BYTES,
} from "./attachment-tools.js";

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

const SaveMemoryFileSchema = z.object({
	filePath: z.string().min(1),
	/** The memory's own text. Optional: a memory may hold a file and nothing else. */
	content: z.string().max(4000).optional(),
	projectId: z.string().optional(),
	fileName: z.string().optional(),
	contentType: z.string().optional(),
});

const GetMemoryFileSchema = z.object({
	memoryFileId: z.string().min(1),
	projectId: z.string().optional(),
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
		{
			name: "memory_save_file",
			description:
				"Store a file in your own memory so it is available in later conversations without being re-uploaded. " +
				"Reads the file at filePath from the machine this MCP server runs on (e.g. a template the agent just " +
				"produced, a logo, a reference document) and keeps its original bytes. " +
				"Use it for anything you would otherwise have to recreate from scratch every time: a brand template, " +
				"a house style reference, a data sample. " +
				"Pass content as a one-sentence description of what the file is and when to use it — that text is what " +
				"recall matches on, so 'Our slide deck template — use for every client presentation' is far more useful " +
				"than an empty caption. " +
				"Do NOT use it for secrets or for anything the user can re-read in this transcript.",
			inputSchema: {
				type: "object",
				properties: {
					filePath: {
						type: "string",
						description:
							"Absolute path to the file on this machine (e.g. '/workspace/brand-template.pptx'). The name and content type are inferred from it unless given explicitly.",
					},
					content: {
						type: "string",
						description:
							"One self-contained sentence saying what the file is and when to use it (max 4000 characters). Optional, but strongly recommended.",
					},
					fileName: {
						type: "string",
						description:
							"Override the stored file name. Defaults to the base name of filePath.",
					},
					contentType: {
						type: "string",
						description:
							"Override the media type. Defaults to one inferred from the extension.",
					},
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project this memory belongs to. Omit it when working in the project this agent is pinned to.",
					},
				},
				required: ["filePath"],
			},
		},
		{
			name: "get_memory_file",
			description:
				"Read one of the files your memories hold. Text files come back as plain text, images as a viewable " +
				"picture; anything larger or of another binary format comes back as a download address instead. " +
				"Get the id from memory_list, which lists every memory's files.",
			inputSchema: {
				type: "object",
				properties: {
					memoryFileId: {
						type: "string",
						description: "The memory file's id, as shown by memory_list.",
					},
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project the memory lives in. Only needed to look the file up yourself; reading it does not depend on it.",
					},
				},
				required: ["memoryFileId"],
			},
		},
	];
}

export const MEMORY_TOOL_NAMES = [
	"memory_save",
	"memory_list",
	"memory_delete",
	"memory_save_file",
	"get_memory_file",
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
			const lines = memories.map((m) => {
				const files = (m.files ?? [])
					.map(
						(f) =>
							`    file id: ${f.id} — ${f.file_name} (${formatFileSize(f.size)}, ${f.content_type || "unknown type"})`,
					)
					.join("\n");
				return `- id: ${m.id} — ${m.content || "(no text — this memory holds a file)"}${files ? `\n${files}` : ""}`;
			});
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

		case "memory_save_file": {
			const input = SaveMemoryFileSchema.parse(args);
			let data: Uint8Array;
			try {
				data = new Uint8Array(await readFile(input.filePath));
			} catch (err) {
				return {
					content: [
						{
							type: "text",
							text: `Could not read file at "${input.filePath}": ${(err as Error).message}`,
						},
					],
					isError: true,
				};
			}
			if (data.byteLength === 0) {
				return {
					content: [
						{
							type: "text",
							text: `File "${input.filePath}" is empty; nothing to remember.`,
						},
					],
					isError: true,
				};
			}

			const name = input.fileName || basename(input.filePath);
			const type = input.contentType || guessContentType(name);
			const memory = await client.saveFile({
				fileName: name,
				contentType: type,
				data,
				content: input.content,
				projectId: resolveProjectId(input.projectId, client),
			});
			const file = memory.files?.[0];
			return {
				content: [
					{
						type: "text",
						text:
							`Remembered "${name}" (${formatFileSize(data.byteLength)})` +
							(file
								? ` as memory file id ${file.id}, memory id ${memory.id}`
								: ` (memory id ${memory.id})`) +
							".\nIt is available in later conversations; read it back with get_memory_file.",
					},
				],
			};
		}

		case "get_memory_file": {
			const input = GetMemoryFileSchema.parse(args);
			// The metadata comes from the memory list rather than a dedicated
			// route: the id already authorizes the read, and the list is what tells
			// the model the file exists in the first place.
			const memories = await client.list(
				resolveProjectId(input.projectId, client),
			);
			const file = memories
				.flatMap((m) => m.files ?? [])
				.find((f) => f.id === input.memoryFileId);
			if (!file) {
				return {
					content: [
						{
							type: "text",
							text: `Memory file ${input.memoryFileId} not found. Use memory_list to see the files you keep.`,
						},
					],
					isError: true,
				};
			}

			const kind = classifyAttachment(file.file_name, file.content_type);
			const maxBytes = kind === "image" ? MAX_IMAGE_BYTES : MAX_TEXT_BYTES;
			if (kind === "binary" || file.size > maxBytes) {
				return {
					content: [
						{
							type: "text",
							text:
								`"${file.file_name}" (${file.content_type || "unknown type"}, ${formatFileSize(file.size)}) ` +
								`can't be read inline${kind === "binary" ? "" : ` — it is over the ${formatFileSize(maxBytes)} limit`}. ` +
								`Download it from ${client.getMemoryFileDownloadUrl(file.id)} with your own key.`,
						},
					],
					isError: true,
				};
			}

			const { buffer, contentType } = await client.downloadMemoryFileContent(
				file.id,
			);
			const effectiveType =
				contentType?.split(";")[0]?.trim() ||
				file.content_type ||
				"application/octet-stream";

			if (kind === "image") {
				return {
					content: [
						{
							type: "image",
							data: Buffer.from(buffer).toString("base64"),
							mimeType: effectiveType,
						},
					],
				};
			}

			return {
				content: [
					{
						type: "text",
						text: `File: ${file.file_name} (${formatFileSize(file.size)})\n\n${Buffer.from(buffer).toString("utf-8")}`,
					},
				],
			};
		}

		default:
			throw new Error(`Unknown memory tool: ${toolName}`);
	}
}
