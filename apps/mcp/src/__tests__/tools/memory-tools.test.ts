import { describe, expect, it, vi } from "vitest";

vi.mock("../../utils/index.js", () => ({
	formatFileSize: vi.fn((bytes: number) => `${bytes} bytes`),
}));

vi.mock("node:fs/promises", () => ({
	readFile: vi.fn(),
}));

import { readFile } from "node:fs/promises";
import type { AgentMemory, AgentMemoryFile } from "../../api/memory-client.js";
import { getMemoryTools, handleMemoryTool } from "../../tools/memory-tools.js";

// ── Shared fixtures ───────────────────────────────────────────────────────────

function memoryFile(overrides: Partial<AgentMemoryFile> = {}): AgentMemoryFile {
	return {
		id: "mf-1",
		file_id: "f-1",
		memory_id: "mem-1",
		file_name: "notes.md",
		content_type: "text/markdown",
		size: 100,
		extract_status: "ready",
		created_at: "2024-01-01T00:00:00Z",
		...overrides,
	};
}

function memory(overrides: Partial<AgentMemory> = {}): AgentMemory {
	return {
		id: "mem-1",
		agent_id: "agent-1",
		content: "A fact",
		created_at: "2024-01-01T00:00:00Z",
		files: [],
		...overrides,
	};
}

function makeClient(overrides: Record<string, any> = {}) {
	return {
		save: vi.fn().mockResolvedValue(memory()),
		list: vi.fn().mockResolvedValue([]),
		forget: vi.fn().mockResolvedValue(undefined),
		saveFile: vi.fn().mockResolvedValue(memory({ files: [memoryFile()] })),
		downloadMemoryFileContent: vi.fn().mockResolvedValue({
			buffer: new TextEncoder().encode("hello world").buffer,
			contentType: "text/markdown",
		}),
		getMemoryFileDownloadUrl: vi
			.fn()
			.mockReturnValue("https://api.example.com/download/mf-1"),
		defaultProjectId: undefined,
		...overrides,
	} as any;
}

// ── getMemoryTools ───────────────────────────────────────────────────────────

describe("getMemoryTools", () => {
	it("returns all 5 memory tools", () => {
		const tools = getMemoryTools();
		expect(tools).toHaveLength(5);
		expect(tools.map((t) => t.name)).toEqual([
			"memory_save",
			"memory_list",
			"memory_delete",
			"memory_save_file",
			"get_memory_file",
		]);
	});

	it("memory_save_file requires only filePath", () => {
		const tools = getMemoryTools();
		const saveFile = tools.find((t) => t.name === "memory_save_file");
		expect(saveFile?.inputSchema.required).toEqual(["filePath"]);
	});

	it("get_memory_file requires only memoryFileId", () => {
		const tools = getMemoryTools();
		const getFile = tools.find((t) => t.name === "get_memory_file");
		expect(getFile?.inputSchema.required).toEqual(["memoryFileId"]);
	});
});

// ── memory_save_file ─────────────────────────────────────────────────────────

describe("handleMemoryTool – memory_save_file", () => {
	it("reads the file and saves it, inferring name and content type", async () => {
		vi.mocked(readFile).mockResolvedValue(Buffer.from("PNGDATA") as any);
		const client = makeClient();

		const result = await handleMemoryTool(
			"memory_save_file",
			{ filePath: "/tmp/photo.png" },
			client,
		);

		expect(readFile).toHaveBeenCalledWith("/tmp/photo.png");
		expect(client.saveFile).toHaveBeenCalledWith({
			fileName: "photo.png",
			contentType: "image/png",
			data: expect.any(Uint8Array),
			content: undefined,
			projectId: undefined,
		});
		expect(result.isError).toBeFalsy();
		expect(result.content[0].text).toContain("Remembered");
		expect(result.content[0].text).toContain("photo.png");
	});

	it("honors explicit fileName, contentType, and content", async () => {
		vi.mocked(readFile).mockResolvedValue(Buffer.from("data") as any);
		const client = makeClient();

		await handleMemoryTool(
			"memory_save_file",
			{
				filePath: "/tmp/x.bin",
				fileName: "report.pdf",
				contentType: "application/pdf",
				content: "Brand template",
			},
			client,
		);

		expect(client.saveFile).toHaveBeenCalledWith(
			expect.objectContaining({
				fileName: "report.pdf",
				contentType: "application/pdf",
				content: "Brand template",
			}),
		);
	});

	it("passes the project id from the client config when not given explicitly", async () => {
		vi.mocked(readFile).mockResolvedValue(Buffer.from("x") as any);
		const client = makeClient({ defaultProjectId: "p-1" });

		await handleMemoryTool(
			"memory_save_file",
			{ filePath: "/tmp/a.txt" },
			client,
		);

		expect(client.saveFile).toHaveBeenCalledWith(
			expect.objectContaining({ projectId: "p-1" }),
		);
	});

	it("returns an error when the file cannot be read", async () => {
		vi.mocked(readFile).mockRejectedValue(new Error("ENOENT: no such file"));
		const client = makeClient();

		const result = await handleMemoryTool(
			"memory_save_file",
			{ filePath: "/tmp/missing.txt" },
			client,
		);

		expect(result.isError).toBe(true);
		expect(result.content[0].text).toContain("Could not read");
		expect(client.saveFile).not.toHaveBeenCalled();
	});

	it("returns an error when the file is empty", async () => {
		vi.mocked(readFile).mockResolvedValue(Buffer.from("") as any);
		const client = makeClient();

		const result = await handleMemoryTool(
			"memory_save_file",
			{ filePath: "/tmp/empty.txt" },
			client,
		);

		expect(result.isError).toBe(true);
		expect(result.content[0].text).toContain("empty");
		expect(client.saveFile).not.toHaveBeenCalled();
	});
});

// ── get_memory_file ──────────────────────────────────────────────────────────

describe("handleMemoryTool – get_memory_file", () => {
	it("returns a text content block for a text file", async () => {
		const file = memoryFile({
			file_name: "notes.md",
			content_type: "text/markdown",
			size: 100,
		});
		const client = makeClient({
			list: vi.fn().mockResolvedValue([memory({ files: [file] })]),
			downloadMemoryFileContent: vi.fn().mockResolvedValue({
				buffer: new TextEncoder().encode("# Hello").buffer,
				contentType: "text/markdown",
			}),
		});

		const result = await handleMemoryTool(
			"get_memory_file",
			{ memoryFileId: "mf-1" },
			client,
		);

		expect(result.content[0].type).toBe("text");
		expect(result.content[0].text).toContain("notes.md");
		expect(result.content[0].text).toContain("# Hello");
	});

	it("returns an image content block for an image file", async () => {
		const file = memoryFile({
			file_name: "photo.png",
			content_type: "image/png",
			size: 1024,
		});
		const client = makeClient({
			list: vi.fn().mockResolvedValue([memory({ files: [file] })]),
			downloadMemoryFileContent: vi.fn().mockResolvedValue({
				buffer: new TextEncoder().encode("pngdata").buffer,
				contentType: "image/png",
			}),
		});

		const result = await handleMemoryTool(
			"get_memory_file",
			{ memoryFileId: "mf-1" },
			client,
		);

		expect(result.content[0].type).toBe("image");
		expect(result.content[0].mimeType).toBe("image/png");
		expect(result.content[0].data).toBe(
			Buffer.from("pngdata").toString("base64"),
		);
	});

	it("classifies a generic content-type by file extension", async () => {
		const file = memoryFile({
			file_name: "script.py",
			content_type: "application/octet-stream",
			size: 50,
		});
		const client = makeClient({
			list: vi.fn().mockResolvedValue([memory({ files: [file] })]),
			downloadMemoryFileContent: vi.fn().mockResolvedValue({
				buffer: new TextEncoder().encode("print('hi')").buffer,
				contentType: "application/octet-stream",
			}),
		});

		const result = await handleMemoryTool(
			"get_memory_file",
			{ memoryFileId: "mf-1" },
			client,
		);

		expect(result.content[0].type).toBe("text");
		expect(result.content[0].text).toContain("print('hi')");
	});

	it("returns an error for a binary file it can't read inline", async () => {
		const file = memoryFile({
			file_name: "report.pdf",
			content_type: "application/pdf",
			size: 1024,
		});
		const client = makeClient({
			list: vi.fn().mockResolvedValue([memory({ files: [file] })]),
		});

		const result = await handleMemoryTool(
			"get_memory_file",
			{ memoryFileId: "mf-1" },
			client,
		);

		expect(result.isError).toBe(true);
		expect(result.content[0].text).toContain("can't be read inline");
		expect(result.content[0].text).toContain("Download it from");
		expect(client.downloadMemoryFileContent).not.toHaveBeenCalled();
	});

	it("returns an error when the file exceeds the size limit", async () => {
		const file = memoryFile({
			file_name: "huge.txt",
			content_type: "text/plain",
			size: 3 * 1024 * 1024, // 3 MB > MAX_TEXT_BYTES (2 MB)
		});
		const client = makeClient({
			list: vi.fn().mockResolvedValue([memory({ files: [file] })]),
		});

		const result = await handleMemoryTool(
			"get_memory_file",
			{ memoryFileId: "mf-1" },
			client,
		);

		expect(result.isError).toBe(true);
		expect(result.content[0].text).toContain("over the");
		expect(client.downloadMemoryFileContent).not.toHaveBeenCalled();
	});

	it("returns an error when the file is not found", async () => {
		const client = makeClient({
			list: vi.fn().mockResolvedValue([memory({ files: [] })]),
		});

		const result = await handleMemoryTool(
			"get_memory_file",
			{ memoryFileId: "does-not-exist" },
			client,
		);

		expect(result.isError).toBe(true);
		expect(result.content[0].text).toContain("not found");
	});
});

// ── memory_list with files ───────────────────────────────────────────────────

describe("handleMemoryTool – memory_list", () => {
	it("includes file metadata in the output when a memory has files", async () => {
		const file = memoryFile({
			file_name: "template.pptx",
			content_type:
				"application/vnd.openxmlformats-officedocument.presentationml.presentation",
			size: 5000,
		});
		const client = makeClient({
			list: vi
				.fn()
				.mockResolvedValue([
					memory({ content: "Brand template", files: [file] }),
				]),
		});

		const result = await handleMemoryTool("memory_list", {}, client);

		expect(result.content[0].text).toContain("Brand template");
		expect(result.content[0].text).toContain("template.pptx");
		expect(result.content[0].text).toContain("mf-1");
	});

	it("shows a placeholder when a memory has no text", async () => {
		const file = memoryFile({ file_name: "logo.png", size: 200 });
		const client = makeClient({
			list: vi.fn().mockResolvedValue([memory({ content: "", files: [file] })]),
		});

		const result = await handleMemoryTool("memory_list", {}, client);

		expect(result.content[0].text).toContain("no text");
		expect(result.content[0].text).toContain("logo.png");
	});
});

// ── unknown tool ─────────────────────────────────────────────────────────────

describe("handleMemoryTool – unknown", () => {
	it("throws on an unknown tool name", async () => {
		const client = makeClient();
		await expect(handleMemoryTool("unknown_tool", {}, client)).rejects.toThrow(
			"Unknown memory tool",
		);
	});
});
