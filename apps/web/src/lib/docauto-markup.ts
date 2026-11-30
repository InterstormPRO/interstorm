// The Studio's model of a template under markup.
//
// The server sends blocks with their text, the tokens already written into them
// and — when the template could be rendered and matched — the box each block
// occupies. Everything the editor decides from that is pure: which fields are
// placed, whether a repeating group is whole, which block a click landed on.
// Keeping it here rather than in components is what makes it testable.

import type {
	DocautoField,
	DocautoMarkupBlock,
	DocautoMarkupMap,
	DocautoRepeat,
} from "./docauto-api";

/** The placeholder a field's value is written as. */
export function fieldToken(field: DocautoField): string {
	const placeholder = field.placeholder?.trim();
	if (placeholder) return placeholder;
	return `{{${field.key}}}`;
}

/** The field key a token refers to, or null for a repeat marker or literal. */
export function tokenFieldKey(token: string): string | null {
	const match = /^\{\{\s*([^{}]+?)\s*\}\}$/.exec(token.trim());
	if (!match) return null;
	const name = match[1];
	if (name.startsWith("#") || name.startsWith("/")) return null;
	return name;
}

/** The group a repeat marker names: "{{#items}}" and "{{/items}}". */
export function tokenRepeatGroup(token: string): string | null {
	const match = /^\{\{\s*[#/]\s*([^{}]+?)\s*\}\}$/.exec(token.trim());
	return match ? match[1] : null;
}

/** Blocks by id, and every block that carries a given token. */
export interface MarkupIndex {
	byId: Map<string, DocautoMarkupBlock>;
	tokenBlocks: Map<string, string[]>;
}

export function indexMarkup(blocks: DocautoMarkupBlock[]): MarkupIndex {
	const byId = new Map<string, DocautoMarkupBlock>();
	const tokenBlocks = new Map<string, string[]>();
	for (const block of blocks) {
		byId.set(block.id, block);
		for (const token of block.tokens ?? []) {
			const holders = tokenBlocks.get(token);
			if (holders) holders.push(block.id);
			else tokenBlocks.set(token, [block.id]);
		}
	}
	return { byId, tokenBlocks };
}

/** The editing state of one open template. */
export type MarkupMode = "canvas" | "structure";

/** A selection inside one block: rune positions, as the server counts them. */
export interface DocautoTextSelection {
	blockId: string;
	offset: number;
	length: number;
	text: string;
}

export interface MarkupEditorState {
	/** Canvas when the blocks were placed on a rendered page, tree otherwise. */
	mode: MarkupMode;
	activeBlockId: string | null;
	selection: DocautoTextSelection | null;
	activeFieldKey: string | null;
	/** The row being turned into a repeating group, if the user asked for it. */
	repeatBlockId: string | null;
	repeatGroup: string;
	page: number;
	/** Whether placeholders are drawn over the page. */
	showTokens: boolean;
}

export type MarkupEditorAction =
	| { type: "mode"; mode: MarkupMode }
	| { type: "block"; blockId: string | null }
	| { type: "select"; selection: DocautoTextSelection | null }
	| { type: "field"; fieldKey: string | null }
	| { type: "repeat"; blockId: string | null; group?: string }
	| { type: "page"; page: number }
	| { type: "tokens"; show: boolean }
	| { type: "reset" };

/** The state an editor opens in for a template. */
export function initialMarkupState(map: DocautoMarkupMap): MarkupEditorState {
	return {
		// A template whose blocks were not placed on a page can only be edited
		// in the tree: there is nothing to draw them on.
		mode: map.preview && map.aligned ? "canvas" : "structure",
		activeBlockId: null,
		selection: null,
		activeFieldKey: null,
		repeatBlockId: null,
		repeatGroup: "",
		page: 1,
		showTokens: true,
	};
}

export function markupReducer(
	state: MarkupEditorState,
	action: MarkupEditorAction,
): MarkupEditorState {
	switch (action.type) {
		case "mode": {
			if (state.mode === action.mode) return state;
			// The tree can address blocks the canvas cannot place, so leaving the
			// canvas keeps the selection; entering it drops one that has no box.
			return { ...state, mode: action.mode };
		}
		case "block": {
			if (state.activeBlockId === action.blockId) return state;
			return {
				...state,
				activeBlockId: action.blockId,
				selection:
					action.blockId && state.selection?.blockId === action.blockId
						? state.selection
						: null,
			};
		}
		case "select": {
			if (!action.selection) {
				return { ...state, selection: null };
			}
			return {
				...state,
				selection: action.selection,
				activeBlockId: action.selection.blockId,
			};
		}
		case "field":
			return { ...state, activeFieldKey: action.fieldKey };
		case "repeat":
			return {
				...state,
				repeatBlockId: action.blockId,
				repeatGroup: action.group ?? state.repeatGroup,
			};
		case "page":
			return { ...state, page: Math.max(1, action.page) };
		case "tokens":
			return { ...state, showTokens: action.show };
		case "reset":
			return {
				...state,
				activeBlockId: null,
				selection: null,
				repeatBlockId: null,
				repeatGroup: "",
			};
		default:
			return state;
	}
}

/** How much of the draft is placed on the template. */
export interface MarkupCoverage {
	/** Field keys whose token the template carries, in form order. */
	placed: string[];
	/** Field keys with no token anywhere. */
	missing: string[];
	/** Field keys whose token appears more than once: two places to write. */
	duplicated: string[];
	/** Tokens of a json form bound to a path instead of a placeholder. */
	bound: string[];
	/** Placeholders whose key is not a field, e.g. left over from a hand-marked
	 * file. */
	orphanTokens: string[];
}

/**
 * Compares the draft's fields with the tokens the template actually contains.
 * A json form has no tokens: its fields are placed by path, so that is what is
 * checked instead.
 */
export function markupCoverage(
	fields: DocautoField[],
	blocks: DocautoMarkupBlock[],
	outputFormat: DocautoMarkupMap["output_format"],
): MarkupCoverage {
	const index = indexMarkup(blocks);
	const placed: string[] = [];
	const missing: string[] = [];
	const duplicated: string[] = [];
	const bound: string[] = [];
	const known = new Set<string>();

	for (const field of fields) {
		known.add(field.key);
		if (outputFormat === "json") {
			if (field.path?.trim()) bound.push(field.key);
			else missing.push(field.key);
			continue;
		}
		const holders = index.tokenBlocks.get(fieldToken(field)) ?? [];
		if (holders.length === 0) missing.push(field.key);
		else if (holders.length > 1) duplicated.push(field.key);
		else placed.push(field.key);
	}

	const orphanTokens: string[] = [];
	for (const block of blocks) {
		for (const token of block.tokens ?? []) {
			const key = tokenFieldKey(token);
			if (key && !known.has(key) && !orphanTokens.includes(key)) {
				orphanTokens.push(key);
			}
		}
	}
	return { placed, missing, duplicated, bound, orphanTokens };
}

/**
 * The reasons a template cannot be published, in the words the publish request
 * would come back with — the editor disables the button instead of letting the
 * user hit a server error.
 */
export function markupGaps(
	map: DocautoMarkupMap,
	fields: DocautoField[],
	repeats: DocautoRepeat[],
): string[] {
	const coverage = markupCoverage(fields, map.blocks, map.output_format);
	const gaps: string[] = [];
	if (coverage.missing.length > 0) {
		gaps.push(`not placed: ${coverage.missing.join(", ")}`);
	}
	if (coverage.duplicated.length > 0) {
		gaps.push(`placed twice: ${coverage.duplicated.join(", ")}`);
	}
	for (const group of repeatGroupGaps(map.blocks, fields, repeats)) {
		gaps.push(group);
	}
	return gaps;
}

/**
 * A repeating group's row may only carry its own fields: a row is duplicated
 * once per array element, so a field of another group (or no group) in it would
 * be repeated with the wrong values.
 */
export function repeatGroupGaps(
	blocks: DocautoMarkupBlock[],
	fields: DocautoField[],
	repeats: DocautoRepeat[],
): string[] {
	const byKey = new Map(fields.map((field) => [field.key, field]));
	const gaps: string[] = [];
	const known = new Set(repeats.map((repeat) => repeat.name));
	for (const block of blocks) {
		const group = block.repeat;
		if (!group) continue;
		if (!known.has(group)) {
			gaps.push(`row ${block.id} repeats unknown group "${group}"`);
			continue;
		}
		for (const token of block.tokens ?? []) {
			const key = tokenFieldKey(token);
			if (!key) continue;
			const field = byKey.get(key);
			if (!field) continue;
			if (field.repeat !== group) {
				gaps.push(
					`field "${key}" in row ${block.id} is not in group "${group}"`,
				);
			}
		}
	}
	return gaps;
}

/** The group names the template's rows already declare, in body order. */
export function markedRepeatGroups(blocks: DocautoMarkupBlock[]): string[] {
	const out: string[] = [];
	for (const block of blocks) {
		if (block.repeat && !out.includes(block.repeat)) out.push(block.repeat);
	}
	return out;
}

/**
 * The block a "repeat this row" click means: the row's first block, because the
 * repeat markers wrap the whole `<w:tr>` and the editor may have selected any
 * cell of it.
 */
export function rowAnchorId(
	blocks: DocautoMarkupBlock[],
	blockId: string,
): string | null {
	const block = blocks.find((candidate) => candidate.id === blockId);
	if (!block) return null;
	if (!block.row) return block.id;
	const first = blocks.find(
		(candidate) =>
			candidate.row === block.row && candidate.table === block.table,
	);
	return first?.id ?? block.id;
}

/**
 * Converts a UTF-16 offset — what a DOM selection reports — into a code point
 * offset, which is what the server counts. They differ only for characters
 * outside the BMP (an emoji in a template), and getting it wrong shifts the
 * token by one.
 */
export function codePointOffset(text: string, utf16Offset: number): number {
	let codePoints = 0;
	let units = 0;
	for (const character of text) {
		if (units >= utf16Offset) break;
		units += character.length;
		codePoints++;
	}
	return codePoints;
}

/** Pages the canvas has to draw: the highest page any placed block sits on. */
export function pageCount(blocks: DocautoMarkupBlock[]): number {
	let max = 0;
	for (const block of blocks) {
		if (block.rect && block.page && block.page > max) max = block.page;
	}
	return max;
}

/** The blocks the canvas draws on one page. */
export function blocksOnPage(
	blocks: DocautoMarkupBlock[],
	page: number,
): DocautoMarkupBlock[] {
	return blocks.filter((block) => block.rect && block.page === page);
}

/**
 * Blocks whose text contains a fragment, in body order — the tree's search. A
 * query of two or more characters matches case-insensitively anywhere, so
 * "получат" finds "Грузополучатель".
 */
export function findBlocks(
	blocks: DocautoMarkupBlock[],
	query: string,
): DocautoMarkupBlock[] {
	const needle = query.trim().toLocaleLowerCase("ru-RU");
	if (!needle) return blocks;
	return blocks.filter((block) =>
		block.text.toLocaleLowerCase("ru-RU").includes(needle),
	);
}
