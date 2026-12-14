import {
	AlignmentType,
	BorderStyle,
	Document,
	HeadingLevel,
	NumberFormat,
	Packer,
	Paragraph,
	Table,
	TableCell,
	TableRow,
	TextRun,
	WidthType,
} from "docx";
import {
	type DocumentBlock,
	normaliseRow,
	tableColumnCount,
} from "./blocks.js";

const BORDER_COLOR = "D0D5DD";
const HEADER_FILL = "F2F4F7";
const QUOTE_COLOR = "475467";
const NUMBERING_REFERENCE = "interstorm-numbered-list";

/** Renders the shared block model into a .docx document. */
export async function renderDocx(input: {
	title?: string;
	blocks: DocumentBlock[];
}): Promise<Buffer> {
	const children: (Paragraph | Table)[] = [];
	if (input.title) {
		children.push(
			new Paragraph({
				heading: HeadingLevel.TITLE,
				children: [new TextRun({ text: input.title })],
			}),
		);
	}
	for (const block of input.blocks) {
		children.push(...renderBlock(block));
	}

	const document = new Document({
		creator: "Interstorm PRO",
		title: input.title ?? "Interstorm PRO document",
		styles: {
			default: {
				document: { run: { font: "Calibri", size: 22 } },
			},
		},
		numbering: {
			config: [
				{
					reference: NUMBERING_REFERENCE,
					levels: [
						{
							level: 0,
							format: NumberFormat.DECIMAL,
							text: "%1.",
							alignment: AlignmentType.START,
							style: {
								paragraph: { indent: { left: 720, hanging: 360 } },
							},
						},
					],
				},
			],
		},
		sections: [{ children }],
	});
	return Packer.toBuffer(document);
}

function renderBlock(block: DocumentBlock): (Paragraph | Table)[] {
	switch (block.type) {
		case "heading":
			return [
				new Paragraph({
					heading: headingLevel(block.level),
					spacing: { before: 240, after: 120 },
					children: [new TextRun({ text: block.text })],
				}),
			];
		case "paragraph":
			return [
				new Paragraph({
					spacing: { after: 120 },
					children: [new TextRun({ text: block.text })],
				}),
			];
		case "bullets":
			return block.items.map(
				(item) =>
					new Paragraph({
						bullet: { level: 0 },
						spacing: { after: 60 },
						children: [new TextRun({ text: item })],
					}),
			);
		case "numbered":
			return block.items.map(
				(item) =>
					new Paragraph({
						numbering: { reference: NUMBERING_REFERENCE, level: 0 },
						spacing: { after: 60 },
						children: [new TextRun({ text: item })],
					}),
			);
		case "quote":
			return [
				new Paragraph({
					indent: { left: 480 },
					spacing: { before: 120, after: 120 },
					children: [
						new TextRun({
							text: block.text,
							italics: true,
							color: QUOTE_COLOR,
						}),
					],
				}),
			];
		case "table":
			return [renderTable(block)];
		case "page_break":
			return [
				new Paragraph({
					pageBreakBefore: true,
					children: [new TextRun({ text: "" })],
				}),
			];
	}
}

function headingLevel(
	level: 1 | 2 | 3 | undefined,
): (typeof HeadingLevel)["HEADING_1" | "HEADING_2" | "HEADING_3"] {
	switch (level) {
		case 3:
			return HeadingLevel.HEADING_3;
		case 2:
			return HeadingLevel.HEADING_2;
		default:
			return HeadingLevel.HEADING_1;
	}
}

function renderTable(block: { header?: string[]; rows: string[][] }): Table {
	const columns = Math.max(tableColumnCount(block), 1);
	const cellWidth = Math.floor(100 / columns);
	const rows: TableRow[] = [];

	if (block.header) {
		rows.push(
			new TableRow({
				tableHeader: true,
				children: block.header.map(
					(cell) =>
						new TableCell({
							width: { size: cellWidth, type: WidthType.PERCENTAGE },
							shading: { fill: HEADER_FILL },
							borders: cellBorders(),
							children: [
								new Paragraph({
									children: [new TextRun({ text: cell, bold: true })],
								}),
							],
						}),
				),
			}),
		);
	}

	for (const row of block.rows) {
		const cells = normaliseRow(row, columns);
		rows.push(
			new TableRow({
				children: cells.map(
					(cell) =>
						new TableCell({
							width: { size: cellWidth, type: WidthType.PERCENTAGE },
							borders: cellBorders(),
							children: [
								new Paragraph({ children: [new TextRun({ text: cell })] }),
							],
						}),
				),
			}),
		);
	}

	return new Table({
		width: { size: 100, type: WidthType.PERCENTAGE },
		rows,
	});
}

function cellBorders() {
	const edge = { style: BorderStyle.SINGLE, size: 1, color: BORDER_COLOR };
	return { top: edge, bottom: edge, left: edge, right: edge };
}
