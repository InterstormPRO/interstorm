/**
 * Content model shared by create_document and create_spreadsheet.
 *
 * The chat fast path has no filesystem and no code execution, so an Office
 * file is built here, in-process, from a small block list the model can write
 * reliably, and then uploaded as a conversation attachment. The docx and pdf
 * renderers both walk the same validated blocks, which keeps the two formats
 * identical in structure.
 */

export type HeadingLevel = 1 | 2 | 3;

export type DocumentBlock =
	| { type: "heading"; text: string; level?: HeadingLevel }
	| { type: "paragraph"; text: string }
	| { type: "bullets"; items: string[] }
	| { type: "numbered"; items: string[] }
	| { type: "quote"; text: string }
	| { type: "table"; header?: string[]; rows: string[][] }
	| { type: "page_break" };

// Mirrors the ceilings of the artifact-builder skill: a document that needs
// more than this is a data file, not a handout, and belongs in a spreadsheet
// or in the sandbox.
export const MAX_DOCUMENT_BLOCKS = 200;
export const MAX_TABLE_ROWS = 200;
export const MAX_TABLE_COLUMNS = 12;
export const MAX_LIST_ITEMS = 100;
export const MAX_DOCUMENT_CHARS = 60_000;

/** Total number of characters a document will carry. */
export function documentCharCount(blocks: DocumentBlock[]): number {
	let total = 0;
	for (const block of blocks) {
		switch (block.type) {
			case "heading":
			case "paragraph":
			case "quote":
				total += block.text.length;
				break;
			case "bullets":
			case "numbered":
				for (const item of block.items) total += item.length;
				break;
			case "table":
				for (const cell of block.header ?? []) total += cell.length;
				for (const row of block.rows) {
					for (const cell of row) total += cell.length;
				}
				break;
			case "page_break":
				break;
		}
	}
	return total;
}

/** Widest table in the document, header included. */
export function tableColumnCount(block: {
	header?: string[];
	rows: string[][];
}): number {
	let columns = block.header?.length ?? 0;
	for (const row of block.rows) {
		if (row.length > columns) columns = row.length;
	}
	return columns;
}

/**
 * Rejects a block list that no renderer can turn into a readable document.
 * Messages are written for the model: they say what to change, not just that
 * the input is wrong.
 */
export function assertDocumentBlocks(blocks: DocumentBlock[]): void {
	if (blocks.length === 0) {
		throw new Error(
			"blocks is empty: pass at least one heading or paragraph to put in the file",
		);
	}
	if (blocks.length > MAX_DOCUMENT_BLOCKS) {
		throw new Error(
			`blocks has ${blocks.length} entries, the limit is ${MAX_DOCUMENT_BLOCKS}: split the content into several files or move the data to create_spreadsheet`,
		);
	}
	if (documentCharCount(blocks) > MAX_DOCUMENT_CHARS) {
		throw new Error(
			`the document text is longer than ${MAX_DOCUMENT_CHARS} characters: shorten it or move the bulk into create_spreadsheet`,
		);
	}

	blocks.forEach((block, index) => {
		const at = `blocks[${index}]`;
		switch (block.type) {
			case "heading":
				requireText(block.text, `${at}.text`);
				if (
					block.level !== undefined &&
					block.level !== 1 &&
					block.level !== 2 &&
					block.level !== 3
				) {
					throw new Error(`${at}.level must be 1, 2 or 3`);
				}
				break;
			case "paragraph":
			case "quote":
				requireText(block.text, `${at}.text`);
				break;
			case "bullets":
			case "numbered":
				requireItems(block.items, `${at}.items`);
				break;
			case "table":
				requireTable(block.header, block.rows, at);
				break;
			case "page_break":
				break;
			default:
				throw new Error(
					`${at}.type is not a known block type: use heading, paragraph, bullets, numbered, quote, table or page_break`,
				);
		}
	});
}

function requireText(text: string, at: string): void {
	if (!text.trim()) {
		throw new Error(`${at} is empty: every text block needs some content`);
	}
}

function requireItems(items: string[], at: string): void {
	if (items.length === 0) {
		throw new Error(`${at} is empty: a list needs at least one item`);
	}
	if (items.length > MAX_LIST_ITEMS) {
		throw new Error(
			`${at} has ${items.length} items, the limit is ${MAX_LIST_ITEMS}`,
		);
	}
	for (const [itemIndex, item] of items.entries()) {
		requireText(item, `${at}[${itemIndex}]`);
	}
}

function requireTable(
	header: string[] | undefined,
	rows: string[][],
	at: string,
): void {
	if (rows.length === 0) {
		throw new Error(`${at}.rows is empty: a table needs at least one row`);
	}
	if (rows.length > MAX_TABLE_ROWS) {
		throw new Error(
			`${at}.rows has ${rows.length} entries, the limit is ${MAX_TABLE_ROWS}: use create_spreadsheet for large tables`,
		);
	}
	const columns = tableColumnCount({ header, rows });
	if (columns === 0) {
		throw new Error(`${at} has no cells`);
	}
	if (columns > MAX_TABLE_COLUMNS) {
		throw new Error(
			`${at} has ${columns} columns, the limit is ${MAX_TABLE_COLUMNS}: use create_spreadsheet for wide tables`,
		);
	}
	if (header && header.length !== columns) {
		throw new Error(
			`${at}.header has ${header.length} cells but the table has ${columns} columns`,
		);
	}
	rows.forEach((row, rowIndex) => {
		if (row.length !== columns) {
			throw new Error(
				`${at}.rows[${rowIndex}] has ${row.length} cells but the table has ${columns} columns`,
			);
		}
	});
}

/** Pads a row to the table width so a ragged last row cannot shift a column. */
export function normaliseRow(row: string[], columns: number): string[] {
	if (row.length >= columns) return row.slice(0, columns);
	return [...row, ...Array(columns - row.length).fill("")];
}
