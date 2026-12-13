import ExcelJS from "exceljs";
import {
	type CellValue,
	cellText,
	type SpreadsheetSheet,
	sheetColumnCount,
	sheetName,
} from "./sheets.js";

const HEADER_FILL = "FFF2F4F7";
const MIN_COLUMN_WIDTH = 10;
const MAX_COLUMN_WIDTH = 50;

/** Renders the sheet model into a real .xlsx workbook. */
export async function renderXlsx(sheets: SpreadsheetSheet[]): Promise<Buffer> {
	const workbook = new ExcelJS.Workbook();
	workbook.creator = "Interstorm PRO";
	workbook.created = new Date();
	workbook.modified = new Date();

	sheets.forEach((sheet, index) => {
		const worksheet = workbook.addWorksheet(sheetName(sheet, index));
		const columns = Math.max(sheetColumnCount(sheet), 1);

		if (sheet.header) {
			worksheet.addRow(sheet.header.map(toCell));
			const headerRow = worksheet.getRow(1);
			headerRow.font = { bold: true };
			headerRow.fill = {
				type: "pattern",
				pattern: "solid",
				fgColor: { argb: HEADER_FILL },
			};
			worksheet.views = [{ state: "frozen", ySplit: 1 }];
		}

		for (const row of sheet.rows) {
			worksheet.addRow(row.map(toCell));
		}

		for (let column = 1; column <= columns; column += 1) {
			worksheet.getColumn(column).width = columnWidth(
				worksheet,
				column,
				columns,
			);
		}
	});

	const buffer = await workbook.xlsx.writeBuffer();
	return Buffer.from(buffer as ArrayBuffer);
}

function toCell(value: CellValue): string | number | boolean | null {
	if (value === undefined) return null;
	return value;
}

/** Fits a column to its longest value, bounded so one paragraph cannot
 * blow the sheet up; text still wraps inside the cell. */
function columnWidth(
	worksheet: ExcelJS.Worksheet,
	column: number,
	columns: number,
): number {
	let longest = MIN_COLUMN_WIDTH;
	for (let row = 1; row <= worksheet.rowCount; row += 1) {
		const value = worksheet.getRow(row).getCell(column).value;
		const text = cellText(
			typeof value === "object" && value !== null
				? String(value)
				: (value as CellValue),
		);
		if (text.length > longest) longest = text.length + 2;
	}
	// Many narrow columns read better than three wide ones.
	const cap = columns > 8 ? MAX_COLUMN_WIDTH / 2 : MAX_COLUMN_WIDTH;
	return Math.min(Math.max(longest, MIN_COLUMN_WIDTH), cap);
}
