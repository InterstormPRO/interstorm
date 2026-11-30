/**
 * Spreadsheet content model shared by create_spreadsheet (xlsx) and its csv
 * flavour. Cells stay untyped strings/numbers/booleans: the model already
 * knows whether "1 200" is a number, and re-guessing it here would silently
 * mangle SKUs and phone numbers.
 */

export type CellValue = string | number | boolean | null;

export type SpreadsheetSheet = {
	name?: string;
	header?: CellValue[];
	rows: CellValue[][];
};

export const MAX_SHEETS = 20;
export const MAX_SHEET_ROWS = 5_000;
export const MAX_SHEET_COLUMNS = 60;

export function sheetColumnCount(sheet: SpreadsheetSheet): number {
	let columns = sheet.header?.length ?? 0;
	for (const row of sheet.rows) {
		if (row.length > columns) columns = row.length;
	}
	return columns;
}

/** Rejects sheets no renderer can write; messages address the model. */
export function assertSpreadsheetSheets(sheets: SpreadsheetSheet[]): void {
	if (sheets.length === 0) {
		throw new Error("sheets is empty: pass at least one sheet with rows");
	}
	if (sheets.length > MAX_SHEETS) {
		throw new Error(
			`sheets has ${sheets.length} entries, the limit is ${MAX_SHEETS}: split the workbook into several files`,
		);
	}
	const seen = new Set<string>();
	sheets.forEach((sheet, index) => {
		const at = `sheets[${index}]`;
		if (sheet.rows.length === 0) {
			throw new Error(`${at}.rows is empty: a sheet needs at least one row`);
		}
		if (sheet.rows.length > MAX_SHEET_ROWS) {
			throw new Error(
				`${at}.rows has ${sheet.rows.length} entries, the limit is ${MAX_SHEET_ROWS}`,
			);
		}
		const columns = sheetColumnCount(sheet);
		if (columns === 0) {
			throw new Error(`${at} has no cells`);
		}
		if (columns > MAX_SHEET_COLUMNS) {
			throw new Error(
				`${at} has ${columns} columns, the limit is ${MAX_SHEET_COLUMNS}`,
			);
		}
		if (sheet.header && sheet.header.length !== columns) {
			throw new Error(
				`${at}.header has ${sheet.header.length} cells but the sheet has ${columns} columns`,
			);
		}
		sheet.rows.forEach((row, rowIndex) => {
			if (row.length !== columns) {
				throw new Error(
					`${at}.rows[${rowIndex}] has ${row.length} cells but the sheet has ${columns} columns`,
				);
			}
		});
		const name = sheetName(sheet, index);
		if (seen.has(name.toLowerCase())) {
			throw new Error(
				`${at}.name duplicates an earlier sheet: sheet names must be unique`,
			);
		}
		seen.add(name.toLowerCase());
	});
}

/** Excel's own rules: <=31 chars, no []:*?/\ and no edge apostrophes. */
export function sheetName(sheet: SpreadsheetSheet, index: number): string {
	const cleaned = (sheet.name ?? "")
		.replace(/[[\]:*?/\\]/g, " ")
		.replace(/^'+|'+$/g, "")
		.trim()
		.slice(0, 31)
		.trim();
	return cleaned || `Sheet${index + 1}`;
}

/** Renders a cell for text formats (csv) the way Excel expects it. */
export function cellText(value: CellValue): string {
	if (value === null || value === undefined) return "";
	if (typeof value === "boolean") return value ? "TRUE" : "FALSE";
	return String(value);
}
