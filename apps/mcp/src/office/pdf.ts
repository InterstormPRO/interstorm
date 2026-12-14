import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import PDFDocument from "pdfkit";
import {
	type DocumentBlock,
	normaliseRow,
	tableColumnCount,
} from "./blocks.js";

// The npm package cannot ship a font with Cyrillic: PDF's fourteen standard
// fonts are Latin-1 only, and every non-Latin character would come out as a
// blank box. DejaVu Sans is bundled next to this module (see fonts/, SFD-free
// Bitstream Vera licence) and copied into build/ by the build script.
const CELL_PADDING = 4;
const CELL_FONT_SIZE = 9;
const BODY_FONT_SIZE = 11;
const HEADER_FILL = "#F2F4F7";
const BORDER_COLOR = "#D0D5DD";
const QUOTE_COLOR = "#475467";

const HEADING_SIZE: Record<1 | 2 | 3, number> = { 1: 18, 2: 14, 3: 12 };

/** Absolute paths of the bundled faces; overridable for packagers. */
export function pdfFontPaths(): { regular: string; bold: string } {
	const dir =
		process.env.INTERSTORM_PDF_FONT_DIR?.trim() ||
		join(dirname(fileURLToPath(import.meta.url)), "fonts");
	return {
		regular: join(dir, "DejaVuSans.ttf"),
		bold: join(dir, "DejaVuSans-Bold.ttf"),
	};
}

/** Renders the shared block model into a PDF file. */
export async function renderPdf(input: {
	title?: string;
	blocks: DocumentBlock[];
}): Promise<Buffer> {
	const fonts = pdfFontPaths();
	return new Promise<Buffer>((resolve, reject) => {
		const doc = new PDFDocument({
			size: "A4",
			margin: 56,
			info: {
				Title: input.title ?? "Interstorm PRO document",
				Creator: "Interstorm PRO",
				Producer: "Interstorm PRO",
			},
		});
		doc.registerFont("body", fonts.regular);
		doc.registerFont("bold", fonts.bold);
		doc.font("body").fontSize(BODY_FONT_SIZE);

		const chunks: Buffer[] = [];
		doc.on("data", (chunk: Buffer) => chunks.push(chunk));
		doc.on("end", () => resolve(Buffer.concat(chunks)));
		doc.on("error", reject);

		try {
			if (input.title) {
				doc.font("bold").fontSize(22).fillColor("#101828");
				doc.text(input.title, { paragraphGap: 12 });
				doc.moveDown(0.5);
			}
			for (const block of input.blocks) {
				renderBlock(doc, block);
			}
			doc.end();
		} catch (error) {
			reject(error);
		}
	});
}

function contentWidth(doc: PDFKit.PDFDocument): number {
	return doc.page.width - doc.page.margins.left - doc.page.margins.right;
}

function contentBottom(doc: PDFKit.PDFDocument): number {
	return doc.page.height - doc.page.margins.bottom;
}

/** Starts a new page when the next block would not fit on this one. */
function ensureSpace(doc: PDFKit.PDFDocument, needed: number): void {
	if (doc.y + needed > contentBottom(doc)) {
		doc.addPage();
	}
}

function renderBlock(doc: PDFKit.PDFDocument, block: DocumentBlock): void {
	switch (block.type) {
		case "heading": {
			const level = block.level ?? 1;
			const size = HEADING_SIZE[level];
			ensureSpace(doc, size * 2.6);
			doc.moveDown(level === 1 ? 0.4 : 0.3);
			doc
				.font("bold")
				.fontSize(size)
				.fillColor("#101828")
				.text(block.text, { paragraphGap: 6 });
			doc.moveDown(0.2);
			break;
		}
		case "paragraph":
			doc.font("body").fontSize(BODY_FONT_SIZE).fillColor("#1D2939");
			doc.text(block.text, { lineGap: 2, paragraphGap: 8 });
			doc.moveDown(0.4);
			break;
		case "bullets":
			doc.font("body").fontSize(BODY_FONT_SIZE).fillColor("#1D2939");
			for (const item of block.items) {
				doc.text(`•  ${item}`, { indent: 10, lineGap: 2, paragraphGap: 3 });
			}
			doc.moveDown(0.5);
			break;
		case "numbered":
			doc.font("body").fontSize(BODY_FONT_SIZE).fillColor("#1D2939");
			block.items.forEach((item, index) => {
				doc.text(`${index + 1}.  ${item}`, {
					indent: 10,
					lineGap: 2,
					paragraphGap: 3,
				});
			});
			doc.moveDown(0.5);
			break;
		case "quote":
			ensureSpace(doc, 40);
			doc.font("body").fontSize(BODY_FONT_SIZE).fillColor(QUOTE_COLOR);
			doc.text(block.text, {
				indent: 18,
				lineGap: 2,
				paragraphGap: 8,
			});
			doc.fillColor("#1D2939");
			doc.moveDown(0.4);
			break;
		case "table":
			renderTable(doc, block);
			doc.moveDown(0.6);
			break;
		case "page_break":
			doc.addPage();
			break;
	}
}

function renderTable(
	doc: PDFKit.PDFDocument,
	block: { header?: string[]; rows: string[][] },
): void {
	ensureSpace(doc, 60);
	const columns = Math.max(tableColumnCount(block), 1);
	const width = contentWidth(doc);
	const columnWidth = width / columns;
	const left = doc.page.margins.left;

	const drawRow = (cells: string[], options: { header?: boolean }) => {
		doc.font("body").fontSize(CELL_FONT_SIZE);
		const textWidth = columnWidth - CELL_PADDING * 2;
		const heights = cells.map((cell) =>
			options.header
				? doc.font("bold").heightOfString(cell, { width: textWidth })
				: doc.font("body").heightOfString(cell, { width: textWidth }),
		);
		const rowHeight = Math.max(...heights) + CELL_PADDING * 2;
		if (doc.y + rowHeight > contentBottom(doc)) {
			doc.addPage();
		}
		const top = doc.y;
		cells.forEach((cell, index) => {
			const x = left + columnWidth * index;
			if (options.header) {
				doc.rect(x, top, columnWidth, rowHeight).fill(HEADER_FILL);
			}
			doc
				.rect(x, top, columnWidth, rowHeight)
				.lineWidth(0.5)
				.stroke(BORDER_COLOR);
			doc
				.fillColor("#1D2939")
				.font(options.header ? "bold" : "body")
				.fontSize(CELL_FONT_SIZE)
				.text(cell, x + CELL_PADDING, top + CELL_PADDING, {
					width: textWidth,
					lineGap: 1,
				});
		});
		doc.y = top + rowHeight;
		doc.x = left;
	};

	if (block.header) {
		drawRow(block.header, { header: true });
	}
	for (const row of block.rows) {
		drawRow(normaliseRow(row, columns), {});
	}
}
