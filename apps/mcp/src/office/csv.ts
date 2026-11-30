import { cellText, type SpreadsheetSheet, sheetColumnCount } from "./sheets.js";

/**
 * Renders one sheet as csv: UTF-8 with a byte-order mark (Excel on Windows
 * reads Cyrillic correctly only with it) and CRLF rows, per RFC 4180.
 */
export function renderCsv(sheet: SpreadsheetSheet): string {
	const columns = sheetColumnCount(sheet);
	if (columns === 0) {
		throw new Error("the sheet has no cells");
	}
	const lines: string[] = [];
	if (sheet.header) {
		lines.push(csvLine(sheet.header.map(cellText)));
	}
	for (const row of sheet.rows) {
		lines.push(csvLine(row.map(cellText)));
	}
	return `\uFEFF${lines.join("\r\n")}\r\n`;
}

function csvLine(cells: string[]): string {
	return cells.map(escapeCell).join(",");
}

function escapeCell(value: string): string {
	// A leading =, +, - or @ makes Excel treat the cell as a formula, so a
	// cell like "=cmd|..." would execute on open. The apostrophe is invisible
	// in the sheet and keeps the text as text.
	const guarded = /^[=+\-@\t\r]/.test(value) ? `'${value}` : value;
	return /[",\r\n]/.test(guarded)
		? `"${guarded.replace(/"/g, '""')}"`
		: guarded;
}
