import { strFromU8, unzipSync } from "fflate";
import { describe, expect, it } from "vitest";
import { assertDocumentBlocks, normaliseRow } from "../../office/blocks.js";
import { renderCsv } from "../../office/csv.js";
import { renderDocx } from "../../office/docx.js";
import {
	normaliseHexColor,
	officeFileName,
	safeBaseName,
} from "../../office/names.js";
import { pdfFontPaths, renderPdf } from "../../office/pdf.js";
import { assertPresentationSlides, renderPptx } from "../../office/pptx.js";
import { assertSpreadsheetSheets } from "../../office/sheets.js";
import { renderXlsx } from "../../office/xlsx.js";

function zipEntries(bytes: Buffer): Record<string, Uint8Array> {
	return unzipSync(new Uint8Array(bytes));
}

function slideParts(parts: Record<string, Uint8Array>): string[] {
	return Object.keys(parts).filter((name) =>
		/^ppt\/slides\/slide\d+\.xml$/.test(name),
	);
}

describe("document blocks", () => {
	it("accepts the block types the renderers know", () => {
		expect(() =>
			assertDocumentBlocks([
				{ type: "heading", text: "Заголовок", level: 2 },
				{ type: "paragraph", text: "Текст" },
				{ type: "bullets", items: ["раз", "два"] },
				{ type: "numbered", items: ["первый"] },
				{ type: "quote", text: "Цитата" },
				{ type: "table", header: ["A", "B"], rows: [["1", "2"]] },
				{ type: "page_break" },
			]),
		).not.toThrow();
	});

	it("rejects a ragged table with the row that broke the rule", () => {
		expect(() =>
			assertDocumentBlocks([
				{ type: "table", header: ["A", "B"], rows: [["1"]] },
			]),
		).toThrow(/blocks\[0\]\.rows\[0\] has 1 cells but the table has 2/);
	});

	it("rejects empty text and empty lists", () => {
		expect(() => assertDocumentBlocks([])).toThrow(/blocks is empty/);
		expect(() =>
			assertDocumentBlocks([{ type: "paragraph", text: "  " }]),
		).toThrow(/blocks\[0\]\.text is empty/);
		expect(() =>
			assertDocumentBlocks([{ type: "bullets", items: [] }]),
		).toThrow(/a list needs at least one item/);
	});

	it("pads ragged rows instead of shifting columns", () => {
		expect(normaliseRow(["a"], 3)).toEqual(["a", "", ""]);
		expect(normaliseRow(["a", "b", "c", "d"], 2)).toEqual(["a", "b"]);
	});
});

describe("file names", () => {
	it("strips paths, foreign extensions and control characters", () => {
		expect(safeBaseName("../../etc/Отчёт 2026.docx")).toBe("Отчёт 2026");
		expect(safeBaseName("a\\b\\План.pptx")).toBe("План");
		expect(safeBaseName("   ")).toBeNull();
		expect(safeBaseName(undefined)).toBeNull();
	});

	it("falls back to a timestamped name and always uses the rendered extension", () => {
		expect(officeFileName("Отчёт.docx", "pdf")).toBe("Отчёт.pdf");
		expect(officeFileName(undefined, "csv")).toMatch(
			/^document-\d{8}-\d{6}\.csv$/,
		);
	});

	it("normalises accent colours and drops unusable ones", () => {
		expect(normaliseHexColor("#2563eb")).toBe("2563EB");
		expect(normaliseHexColor(" red ")).toBeUndefined();
	});
});

describe("docx renderer", () => {
	it("writes a Word document with Russian text and a table", async () => {
		const bytes = await renderDocx({
			title: "Квартальный отчёт",
			blocks: [
				{ type: "heading", text: "Итоги квартала", level: 1 },
				{ type: "paragraph", text: "Выручка выросла на 12%." },
				{
					type: "bullets",
					items: ["Новый канал продаж", "Найм двух инженеров"],
				},
				{
					type: "table",
					header: ["Метрика", "Значение"],
					rows: [["Выручка", "1 200 000"]],
				},
				{ type: "page_break" },
				{ type: "paragraph", text: "Приложение" },
			],
		});
		expect(bytes.subarray(0, 2).toString()).toBe("PK");
		const parts = zipEntries(bytes);
		expect(Object.keys(parts)).toContain("word/document.xml");
		expect(Object.keys(parts)).toContain("word/numbering.xml");
		const xml = strFromU8(parts["word/document.xml"] as Uint8Array);
		expect(xml).toContain("Квартальный отчёт");
		expect(xml).toContain("Выручка выросла на 12%");
		expect(xml).toContain("1 200 000");
		expect(xml).toContain("Приложение");
	});
});

describe("pdf renderer", () => {
	it("ships a Cyrillic-capable font next to the module", async () => {
		const fonts = pdfFontPaths();
		expect(fonts.regular).toMatch(/DejaVuSans\.ttf$/);
		expect(fonts.bold).toMatch(/DejaVuSans-Bold\.ttf$/);
		const bytes = await renderPdf({
			title: "Отчёт",
			blocks: [
				{ type: "heading", text: "Раздел первый", level: 2 },
				{ type: "paragraph", text: "Привет, мир. Это проверка кириллицы." },
				{ type: "table", header: ["A", "B"], rows: [["1", "2"]] },
			],
		});
		expect(bytes.subarray(0, 5).toString()).toBe("%PDF-");
		expect(bytes.byteLength).toBeGreaterThan(3000);
		// One page per rendered block flow — the table must not spill pages.
		const pageCount = bytes
			.toString("latin1")
			.match(/\/Type\s*\/Page[^s]/g)?.length;
		expect(pageCount).toBe(1);
	});
});

describe("xlsx renderer", () => {
	it("writes sheets, a frozen header and numeric cells", async () => {
		const bytes = await renderXlsx([
			{
				name: "Метрики",
				header: ["Канал", "Выручка"],
				rows: [
					["Сайт", 1200],
					["Партнёры", 300],
				],
			},
			{ name: "Сводка", rows: [["Итого", 1500]] },
		]);
		const parts = zipEntries(bytes);
		const workbook = strFromU8(parts["xl/workbook.xml"] as Uint8Array);
		expect(workbook).toContain("Метрики");
		expect(workbook).toContain("Сводка");
		const sheet = strFromU8(parts["xl/worksheets/sheet1.xml"] as Uint8Array);
		expect(sheet).toContain("<v>1200</v>");
		expect(sheet).toContain('state="frozen"');
		const shared = parts["xl/sharedStrings.xml"];
		expect(shared && strFromU8(shared)).toContain("Партнёры");
	});

	it("rejects a header that does not match the rows", () => {
		expect(() =>
			assertSpreadsheetSheets([{ header: ["A", "B"], rows: [["1"]] }]),
		).toThrow(/sheets\[0\]\.rows\[0\] has 1 cells but the sheet has 2/);
	});
});

describe("csv renderer", () => {
	it("writes a BOM, quotes separators and disarms formulas", () => {
		const csv = renderCsv({
			header: ["Товар", "Цена"],
			rows: [
				['Отчёт, "финал"', 1200],
				['=HYPERLINK("http://evil")', null],
			],
		});
		expect(csv.startsWith("\uFEFFТовар,Цена\r\n")).toBe(true);
		expect(csv).toContain('"Отчёт, ""финал"""');
		expect(csv).toContain(`"'=HYPERLINK(""http://evil"")"`);
	});

	it("keeps booleans readable for Excel", () => {
		const csv = renderCsv({ rows: [["да", true, false]] });
		expect(csv).toContain("да,TRUE,FALSE");
	});
});

describe("pptx renderer", () => {
	it("writes a 16:9 deck with a cover, sections and speaker notes", async () => {
		const bytes = await renderPptx({
			title: "Питч",
			subtitle: "2026",
			accentColor: "#00AA55",
			slides: [
				{ title: "Повестка", bullets: ["Рынок", "Продукт", "Команда"] },
				{ title: "Рынок", layout: "section" },
				{
					title: "Итог",
					bullets: ["Растём в 3 раза"],
					notes: "Не забыть про риски",
				},
			],
		});
		expect(bytes.subarray(0, 2).toString()).toBe("PK");
		const parts = zipEntries(bytes);
		// Cover + three slides.
		expect(slideParts(parts)).toHaveLength(4);
		expect(Object.keys(parts)).toContain("ppt/presentation.xml");
		const presentation = strFromU8(parts["ppt/presentation.xml"] as Uint8Array);
		// 10in x 5.625in at 914400 EMU per inch — the 16:9 frame.
		expect(presentation).toContain('cx="9144000" cy="5143500"');
		const notes = Object.keys(parts).filter((name) =>
			name.startsWith("ppt/notesSlides/notesSlide"),
		);
		expect(notes.length).toBeGreaterThan(0);
	});

	it("rejects an empty slide and too many bullets", () => {
		expect(() => assertPresentationSlides([{}])).toThrow(/is empty/);
		expect(() =>
			assertPresentationSlides([
				{
					title: "Слайд",
					bullets: Array.from({ length: 13 }, (_, i) => `пункт ${i}`),
				},
			]),
		).toThrow(/the limit is 12/);
	});
});
