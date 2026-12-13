import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import type { InterstormAPIConversationClient } from "../api/index.js";
import {
	assertDocumentBlocks,
	assertPresentationSlides,
	assertSpreadsheetSheets,
	type DocumentBlock,
	officeFileName,
	type PresentationSlide,
	renderCsv,
	renderDocx,
	renderPdf,
	renderPptx,
	renderXlsx,
	type SpreadsheetSheet,
} from "../office/index.js";
import { formatFileSize, formatToolError } from "../utils/index.js";
import {
	MAX_CONVERSATION_ATTACHMENT_BYTES,
	resolveConversationId,
} from "./conversation-tools.js";

// ── Zod schemas ───────────────────────────────────────────────────────────────

const BlockSchema = z.discriminatedUnion("type", [
	z.object({
		type: z.literal("heading"),
		text: z.string(),
		level: z.number().int().min(1).max(3).optional(),
	}),
	z.object({ type: z.literal("paragraph"), text: z.string() }),
	z.object({ type: z.literal("bullets"), items: z.array(z.string()) }),
	z.object({ type: z.literal("numbered"), items: z.array(z.string()) }),
	z.object({ type: z.literal("quote"), text: z.string() }),
	z.object({
		type: z.literal("table"),
		header: z.array(z.string()).optional(),
		rows: z.array(z.array(z.string())),
	}),
	z.object({ type: z.literal("page_break") }),
]);

const CreateDocumentSchema = z.object({
	conversationId: z.string().optional(),
	fileName: z.string().optional(),
	title: z.string().optional(),
	format: z.enum(["docx", "pdf"]).optional(),
	blocks: z.array(BlockSchema),
});

const CellValueSchema = z.union([
	z.string(),
	z.number(),
	z.boolean(),
	z.null(),
]);

const SheetSchema = z.object({
	name: z.string().optional(),
	header: z.array(CellValueSchema).optional(),
	rows: z.array(z.array(CellValueSchema)),
});

const CreateSpreadsheetSchema = z.object({
	conversationId: z.string().optional(),
	fileName: z.string().optional(),
	format: z.enum(["xlsx", "csv"]).optional(),
	sheets: z.array(SheetSchema),
});

const SlideSchema = z.object({
	title: z.string().optional(),
	bullets: z.array(z.string()).optional(),
	notes: z.string().optional(),
	layout: z.enum(["bullets", "section"]).optional(),
});

const CreatePresentationSchema = z.object({
	conversationId: z.string().optional(),
	fileName: z.string().optional(),
	title: z.string().optional(),
	subtitle: z.string().optional(),
	accentColor: z.string().optional(),
	slides: z.array(SlideSchema),
});

/** Every tool routed through handleOfficeTool. */
export const OFFICE_TOOL_NAMES = [
	"create_document",
	"create_spreadsheet",
	"create_presentation",
] as const;

type OfficeFormat = "docx" | "pdf" | "xlsx" | "csv" | "pptx";

const CONTENT_TYPES: Record<OfficeFormat, string> = {
	docx: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	pdf: "application/pdf",
	xlsx: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	csv: "text/csv; charset=utf-8",
	pptx: "application/vnd.openxmlformats-officedocument.presentationml.presentation",
};

// ── Tool definitions ──────────────────────────────────────────────────────────

const DOCUMENT_BLOCKS_HELP =
	"Blocks: {type:'heading', text, level?} with level 1-3, {type:'paragraph', text}, {type:'bullets', items:[...]}, {type:'numbered', items:[...]}, {type:'quote', text}, {type:'table', header?:[...], rows:[[...]]} and {type:'page_break'}. Every string is plain text — no Markdown, no HTML.";

export function getOfficeTools(): Tool[] {
	return [
		{
			name: "create_document",
			description:
				"Create a document file — Word (.docx) or PDF — and attach it to the current conversation, so the person gets it as a real, previewable and downloadable file in the thread. " +
				"Works on the fast path: no sandbox, no filesystem, no code execution needed. " +
				"Use it whenever someone asks for a Word file, .docx, PDF, report, instruction, letter, contract draft, one-pager or similar deliverable. Requests like 'сделай презентацию/документ/отчёт' mean a FILE: never substitute a Markdown page in Interstorm PRO docs (write_doc) for it. " +
				`${DOCUMENT_BLOCKS_HELP} ` +
				"One file per call. If the person asks for changes, call it again with a new fileName — the earlier attachment stays in the thread.",
			inputSchema: {
				type: "object",
				properties: {
					fileName: {
						type: "string",
						description:
							"File name without a path, e.g. 'Коммерческое предложение'. The extension is added from format.",
					},
					title: {
						type: "string",
						description:
							"Optional document title, rendered as the cover heading.",
					},
					format: {
						type: "string",
						enum: ["docx", "pdf"],
						description: "docx (default) or pdf.",
					},
					blocks: {
						type: "array",
						description: DOCUMENT_BLOCKS_HELP,
						items: { type: "object" },
					},
					conversationId: {
						type: "string",
						description:
							"Optional conversation UUID. Defaults to the conversation this MCP server is running inside.",
					},
				},
				required: ["blocks"],
			},
		},
		{
			name: "create_spreadsheet",
			description:
				"Create a spreadsheet — Excel (.xlsx) or CSV — and attach it to the current conversation, so the person gets a real, previewable and downloadable file in the thread. " +
				"Works on the fast path: no sandbox, no filesystem, no code execution needed. " +
				"Use it whenever someone asks for a table, Excel file, .xlsx, csv, export, budget, price list or any tabular deliverable; also use it instead of a Markdown table when the table is the answer. " +
				"Pass numbers as JSON numbers so they stay numeric in Excel; put the column names in header and the data in rows (every row must have the same number of cells as header). " +
				"format: 'xlsx' (default, several sheets allowed) or 'csv' (exactly one sheet, UTF-8 with BOM for Excel).",
			inputSchema: {
				type: "object",
				properties: {
					fileName: {
						type: "string",
						description:
							"File name without a path, e.g. 'Бюджет 2026'. The extension is added from format.",
					},
					format: {
						type: "string",
						enum: ["xlsx", "csv"],
						description: "xlsx (default) or csv.",
					},
					sheets: {
						type: "array",
						description:
							"One entry per sheet: {name?, header?:[cells], rows:[[cells]]}.",
						items: { type: "object" },
					},
					conversationId: {
						type: "string",
						description:
							"Optional conversation UUID. Defaults to the conversation this MCP server is running inside.",
					},
				},
				required: ["sheets"],
			},
		},
		{
			name: "create_presentation",
			description:
				"Create a PowerPoint presentation (.pptx, 16:9) and attach it to the current conversation, so the person gets a real, previewable and downloadable deck in the thread. " +
				"Works on the fast path: no sandbox, no filesystem, no code execution needed. " +
				"Use it whenever someone asks for slides, a deck, a presentation, .pptx or PowerPoint. Never substitute a Markdown page in Interstorm PRO docs (write_doc) for it. " +
				"Slides: {title, bullets?:[strings], notes?:'speaker notes', layout?:'bullets'|'section'}; at most 12 bullets per slide — split long content across slides. " +
				"The optional title/subtitle become the cover slide, and accentColor ('#2563EB' or '2563EB') themes the deck.",
			inputSchema: {
				type: "object",
				properties: {
					fileName: {
						type: "string",
						description:
							"File name without a path, e.g. 'Питч для инвестора'. A .pptx extension is added.",
					},
					title: {
						type: "string",
						description: "Cover-slide title.",
					},
					subtitle: {
						type: "string",
						description: "Optional cover-slide subtitle.",
					},
					accentColor: {
						type: "string",
						description:
							"Optional accent colour as six hex digits, e.g. 2563EB. Defaults to Interstorm PRO blue.",
					},
					slides: {
						type: "array",
						description: "Slides in order: {title, bullets?, notes?, layout?}.",
						items: { type: "object" },
					},
					conversationId: {
						type: "string",
						description:
							"Optional conversation UUID. Defaults to the conversation this MCP server is running inside.",
					},
				},
				required: ["slides"],
			},
		},
	];
}

// ── Tool handler ──────────────────────────────────────────────────────────────

export async function handleOfficeTool(
	toolName: string,
	args: unknown,
	client: InterstormAPIConversationClient,
): Promise<any> {
	switch (toolName) {
		case "create_document": {
			const parsed = CreateDocumentSchema.parse(args);
			const format = parsed.format ?? "docx";
			const blocks = parsed.blocks as DocumentBlock[];
			assertDocumentBlocks(blocks);
			const bytes =
				format === "pdf"
					? await renderPdf({ title: parsed.title, blocks })
					: await renderDocx({ title: parsed.title, blocks });
			return attachBuiltFile({
				client,
				conversationId: parsed.conversationId,
				bytes,
				format,
				fileName: parsed.fileName,
			});
		}

		case "create_spreadsheet": {
			const parsed = CreateSpreadsheetSchema.parse(args);
			const format = parsed.format ?? "xlsx";
			const sheets = parsed.sheets as SpreadsheetSheet[];
			assertSpreadsheetSheets(sheets);
			if (format === "csv" && sheets.length !== 1) {
				throw new Error(
					"csv holds exactly one table: pass a single sheet, or use format 'xlsx' for a workbook",
				);
			}
			const bytes =
				format === "csv"
					? Buffer.from(renderCsv(sheets[0] as SpreadsheetSheet), "utf8")
					: await renderXlsx(sheets);
			return attachBuiltFile({
				client,
				conversationId: parsed.conversationId,
				bytes,
				format,
				fileName: parsed.fileName,
			});
		}

		case "create_presentation": {
			const parsed = CreatePresentationSchema.parse(args);
			const slides = parsed.slides as PresentationSlide[];
			assertPresentationSlides(slides);
			const bytes = await renderPptx({
				title: parsed.title,
				subtitle: parsed.subtitle,
				accentColor: parsed.accentColor,
				slides,
			});
			return attachBuiltFile({
				client,
				conversationId: parsed.conversationId,
				bytes,
				format: "pptx",
				fileName: parsed.fileName,
			});
		}

		default:
			throw new Error(`Unknown office tool: ${toolName}`);
	}
}

/** Uploads rendered bytes as a conversation attachment and reports it back. */
async function attachBuiltFile(input: {
	client: InterstormAPIConversationClient;
	conversationId: string | undefined;
	bytes: Buffer;
	format: OfficeFormat;
	fileName: string | undefined;
}): Promise<any> {
	if (input.bytes.byteLength > MAX_CONVERSATION_ATTACHMENT_BYTES) {
		throw new Error(
			`the rendered file is ${formatFileSize(input.bytes.byteLength)}, over the ${formatFileSize(MAX_CONVERSATION_ATTACHMENT_BYTES)} conversation attachment limit: shorten the content or split it into several files`,
		);
	}
	const conversationId = resolveConversationId(input.conversationId);
	const fileName = officeFileName(input.fileName, input.format);
	let attachment: Awaited<
		ReturnType<InterstormAPIConversationClient["attachConversationFile"]>
	>;
	try {
		attachment = await input.client.attachConversationFile(conversationId, {
			fileName,
			contentType: CONTENT_TYPES[input.format],
			data: input.bytes,
		});
	} catch (error) {
		throw new Error(
			`the ${input.format} file was built but the upload failed: ${formatToolError(error)}`,
		);
	}
	const stored = attachment.file?.file_name ?? fileName;
	const size = formatFileSize(
		attachment.file?.file_size ?? input.bytes.byteLength,
	);
	return {
		content: [
			{
				type: "text",
				text:
					`Created ${stored} (${size}) and attached it to this conversation: the person sees it in the thread as a file card they can open, preview or download. ` +
					`To revise it, call this tool again with a different fileName — the earlier file stays attached. [attachment_id: ${attachment.id}]`,
			},
		],
	};
}
