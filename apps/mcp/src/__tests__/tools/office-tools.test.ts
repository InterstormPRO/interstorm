import { describe, expect, it } from "vitest";
import type { InterstormAPIConversationClient } from "../../api/index.js";
import { getOfficeTools, handleOfficeTool } from "../../tools/office-tools.js";

type Upload = {
	conversationId: string;
	fileName: string;
	contentType?: string;
	bytes: Buffer;
};

function makeClient(uploads: Upload[]): InterstormAPIConversationClient {
	return {
		attachConversationFile: async (
			conversationId: string,
			input: { fileName: string; contentType?: string; data: Uint8Array },
		) => {
			uploads.push({
				conversationId,
				fileName: input.fileName,
				contentType: input.contentType,
				bytes: Buffer.from(input.data),
			});
			return {
				id: "att-1",
				conversation_id: conversationId,
				file: {
					file_name: input.fileName,
					file_size: input.data.byteLength,
				},
			};
		},
	} as unknown as InterstormAPIConversationClient;
}

describe("office tools", () => {
	it("are advertised with the file-producing names", () => {
		expect(getOfficeTools().map((tool) => tool.name)).toEqual([
			"create_document",
			"create_spreadsheet",
			"create_presentation",
		]);
	});

	it("renders a docx and reports the attachment", async () => {
		const uploads: Upload[] = [];
		const result = await handleOfficeTool(
			"create_document",
			{
				conversationId: "conv-1",
				fileName: "Guides/Квартальный отчёт.docx",
				title: "Отчёт",
				blocks: [
					{ type: "heading", text: "Итоги" },
					{ type: "paragraph", text: "Всё хорошо" },
				],
			},
			makeClient(uploads),
		);

		expect(uploads).toHaveLength(1);
		expect(uploads[0]?.conversationId).toBe("conv-1");
		// The path is stripped and the extension always matches the renderer.
		expect(uploads[0]?.fileName).toBe("Квартальный отчёт.docx");
		expect(uploads[0]?.contentType).toContain("wordprocessingml");
		expect(uploads[0]?.bytes.subarray(0, 2).toString()).toBe("PK");
		const text = result.content[0].text as string;
		expect(text).toContain("Квартальный отчёт.docx");
		expect(text).toContain("attachment_id: att-1");
	});

	it("renders a pdf when format says so", async () => {
		const uploads: Upload[] = [];
		await handleOfficeTool(
			"create_document",
			{
				conversationId: "conv-1",
				format: "pdf",
				fileName: "Памятка",
				blocks: [{ type: "paragraph", text: "Кириллица в PDF" }],
			},
			makeClient(uploads),
		);
		expect(uploads[0]?.fileName).toBe("Памятка.pdf");
		expect(uploads[0]?.contentType).toBe("application/pdf");
		expect(uploads[0]?.bytes.subarray(0, 5).toString()).toBe("%PDF-");
	});

	it("renders a workbook with several sheets", async () => {
		const uploads: Upload[] = [];
		await handleOfficeTool(
			"create_spreadsheet",
			{
				conversationId: "conv-1",
				fileName: "Бюджет 2026",
				sheets: [
					{
						name: "План",
						header: ["Статья", "Сумма"],
						rows: [["Маркетинг", 100]],
					},
					{ name: "Факт", rows: [["Маркетинг", 90]] },
				],
			},
			makeClient(uploads),
		);
		expect(uploads[0]?.fileName).toBe("Бюджет 2026.xlsx");
		expect(uploads[0]?.contentType).toContain("spreadsheetml");
	});

	it("writes csv as UTF-8 text and refuses several sheets", async () => {
		const uploads: Upload[] = [];
		await handleOfficeTool(
			"create_spreadsheet",
			{
				conversationId: "conv-1",
				format: "csv",
				fileName: "Прайс",
				sheets: [{ header: ["Товар"], rows: [["Стол"]] }],
			},
			makeClient(uploads),
		);
		expect(uploads[0]?.fileName).toBe("Прайс.csv");
		expect(uploads[0]?.bytes.toString("utf8")).toBe("\uFEFFТовар\r\nСтол\r\n");

		await expect(
			handleOfficeTool(
				"create_spreadsheet",
				{
					conversationId: "conv-1",
					format: "csv",
					sheets: [{ rows: [["a"]] }, { rows: [["b"]] }],
				},
				makeClient([]),
			),
		).rejects.toThrow(/csv holds exactly one table/);
	});

	it("renders a deck with a cover and keeps a .pptx extension", async () => {
		const uploads: Upload[] = [];
		await handleOfficeTool(
			"create_presentation",
			{
				conversationId: "conv-1",
				fileName: "Питч.pptx",
				title: "Питч",
				slides: [{ title: "Проблема", bullets: ["Клиенты ждут"] }],
			},
			makeClient(uploads),
		);
		expect(uploads[0]?.fileName).toBe("Питч.pptx");
		expect(uploads[0]?.contentType).toContain("presentationml");
		expect(uploads[0]?.bytes.subarray(0, 2).toString()).toBe("PK");
	});

	it("surfaces a block problem instead of uploading a broken file", async () => {
		const uploads: Upload[] = [];
		await expect(
			handleOfficeTool(
				"create_document",
				{
					conversationId: "conv-1",
					blocks: [{ type: "table", header: ["A", "B"], rows: [["1"]] }],
				},
				makeClient(uploads),
			),
		).rejects.toThrow(/has 1 cells but the table has 2/);
		expect(uploads).toHaveLength(0);
	});

	it("falls back to the conversation the server runs inside", async () => {
		const previous = process.env.INTERSTORM_CONVERSATION_ID;
		process.env.INTERSTORM_CONVERSATION_ID = "conv-env";
		try {
			const uploads: Upload[] = [];
			await handleOfficeTool(
				"create_presentation",
				{ slides: [{ title: "Один слайд" }] },
				makeClient(uploads),
			);
			expect(uploads[0]?.conversationId).toBe("conv-env");
			expect(uploads[0]?.fileName).toMatch(/^document-\d{8}-\d{6}\.pptx$/);
		} finally {
			if (previous === undefined) {
				process.env.INTERSTORM_CONVERSATION_ID = undefined;
			} else {
				process.env.INTERSTORM_CONVERSATION_ID = previous;
			}
		}
	});
});
