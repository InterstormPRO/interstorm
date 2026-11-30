import { describe, expect, it } from "vitest";

import type {
	DocautoField,
	DocautoMarkupBlock,
	DocautoMarkupMap,
} from "./docauto-api";
import {
	blocksOnPage,
	codePointOffset,
	fieldToken,
	findBlocks,
	indexMarkup,
	initialMarkupState,
	markedRepeatGroups,
	markupCoverage,
	markupGaps,
	markupReducer,
	pageCount,
	repeatGroupGaps,
	rowAnchorId,
	tokenFieldKey,
	tokenRepeatGroup,
} from "./docauto-markup";

const field = (
	key: string,
	extra: Partial<DocautoField> = {},
): DocautoField => ({
	key,
	...extra,
});

const block = (
	id: string,
	extra: Partial<DocautoMarkupBlock> = {},
): DocautoMarkupBlock => ({ id, kind: "paragraph", text: "", ...extra });

const map = (extra: Partial<DocautoMarkupMap> = {}): DocautoMarkupMap => ({
	output_format: "docx",
	blocks: [],
	fields: [],
	repeats: [],
	preview: true,
	aligned: true,
	...extra,
});

describe("tokens", () => {
	it("uses the placeholder as the token when the field overrides it", () => {
		expect(fieldToken(field("number"))).toBe("{{number}}");
		expect(fieldToken(field("number", { placeholder: "{{ Номер }}" }))).toBe(
			"{{ Номер }}",
		);
	});

	it("reads the key a value token refers to", () => {
		expect(tokenFieldKey("{{number}}")).toBe("number");
		expect(tokenFieldKey("{{  грузоотправитель  }}")).toBe("грузоотправитель");
	});

	it("does not mistake a repeat marker for a field", () => {
		expect(tokenFieldKey("{{#items}}")).toBeNull();
		expect(tokenFieldKey("{{/items}}")).toBeNull();
		expect(tokenRepeatGroup("{{#items}}")).toBe("items");
		expect(tokenRepeatGroup("{{/items}}")).toBe("items");
		expect(tokenRepeatGroup("{{number}}")).toBeNull();
	});

	it("indexes the blocks every token lives in", () => {
		const index = indexMarkup([
			block("p:1", { tokens: ["{{a}}", "{{#items}}"] }),
			block("p:2", { tokens: ["{{a}}"] }),
		]);
		expect(index.byId.size).toBe(2);
		expect(index.tokenBlocks.get("{{a}}")).toEqual(["p:1", "p:2"]);
		expect(index.tokenBlocks.get("{{b}}")).toBeUndefined();
	});
});

describe("markupCoverage", () => {
	it("splits the draft into placed, missing and placed-twice fields", () => {
		const coverage = markupCoverage(
			[field("a"), field("b"), field("c")],
			[
				block("p:1", { tokens: ["{{a}}"] }),
				block("p:2", { tokens: ["{{b}}"] }),
				block("p:3", { tokens: ["{{b}}"] }),
			],
			"docx",
		);
		expect(coverage.placed).toEqual(["a"]);
		expect(coverage.duplicated).toEqual(["b"]);
		expect(coverage.missing).toEqual(["c"]);
	});

	it("reports placeholders left over from a hand-marked file", () => {
		const coverage = markupCoverage(
			[field("a")],
			[block("p:1", { tokens: ["{{a}}", "{{СтарыйНомер}}"] })],
			"docx",
		);
		expect(coverage.orphanTokens).toEqual(["СтарыйНомер"]);
	});

	it("uses JSON paths instead of tokens for a json form", () => {
		const coverage = markupCoverage(
			[field("a", { path: "invoice.number" }), field("b")],
			[],
			"json",
		);
		expect(coverage.bound).toEqual(["a"]);
		expect(coverage.missing).toEqual(["b"]);
	});
});

describe("markupGaps", () => {
	it("names every reason a template cannot be published", () => {
		const gaps = markupGaps(
			map({
				blocks: [block("p:1", { tokens: ["{{a}}"] })],
				fields: [field("a"), field("b")],
			}),
			[field("a"), field("b")],
			[],
		);
		expect(gaps).toEqual(["not placed: b"]);
	});

	it("is empty when every field is placed once", () => {
		expect(
			markupGaps(
				map({ blocks: [block("p:1", { tokens: ["{{a}}"] })] }),
				[field("a")],
				[],
			),
		).toEqual([]);
	});
});

describe("repeat groups", () => {
	it("keeps the group a row belongs to and the fields inside it", () => {
		const blocks = [
			block("tbl:1/r:2/c:0/p:0", {
				row: "tbl:1/r:2",
				repeat: "items",
				tokens: ["{{name}}"],
			}),
			block("tbl:1/r:2/c:1/p:0", {
				row: "tbl:1/r:2",
				repeat: "items",
				tokens: ["{{price}}"],
			}),
		];
		expect(markedRepeatGroups(blocks)).toEqual(["items"]);
		expect(
			repeatGroupGaps(
				blocks,
				[field("name", { repeat: "items" }), field("price")],
				[{ name: "items" }],
			),
		).toEqual([
			'field "price" in row tbl:1/r:2/c:1/p:0 is not in group "items"',
		]);
	});

	it("reports a group the draft does not declare", () => {
		expect(
			repeatGroupGaps([block("p:1", { repeat: "ghost" })], [], []),
		).toEqual(['row p:1 repeats unknown group "ghost"']);
	});

	it("anchors a repeat edit on the row's first block", () => {
		const blocks = [
			block("tbl:1/r:2/c:0/p:0", { table: "tbl:1", row: "tbl:1/r:2" }),
			block("tbl:1/r:2/c:1/p:0", { table: "tbl:1", row: "tbl:1/r:2" }),
			block("p:9"),
		];
		expect(rowAnchorId(blocks, "tbl:1/r:2/c:1/p:0")).toBe("tbl:1/r:2/c:0/p:0");
		expect(rowAnchorId(blocks, "p:9")).toBe("p:9");
		expect(rowAnchorId(blocks, "p:404")).toBeNull();
	});
});

describe("markupReducer", () => {
	const base = initialMarkupState(map());

	it("starts on the canvas only when blocks were placed on a page", () => {
		expect(base.mode).toBe("canvas");
		expect(initialMarkupState(map({ aligned: false })).mode).toBe("structure");
		expect(initialMarkupState(map({ preview: false })).mode).toBe("structure");
	});

	it("keeps the selection when it selects a block", () => {
		const selected = markupReducer(base, {
			type: "select",
			selection: { blockId: "p:1", offset: 2, length: 4, text: "груз" },
		});
		expect(selected.activeBlockId).toBe("p:1");
		expect(selected.selection?.length).toBe(4);
	});

	it("drops the selection when another block becomes active", () => {
		const selected = markupReducer(base, {
			type: "select",
			selection: { blockId: "p:1", offset: 2, length: 4, text: "груз" },
		});
		expect(
			markupReducer(selected, { type: "block", blockId: "p:2" }).selection,
		).toBeNull();
		// Re-activating the same block is not a change, so the caret survives.
		expect(markupReducer(selected, { type: "block", blockId: "p:1" })).toBe(
			selected,
		);
	});

	it("keeps the group name while a row is being made repeatable", () => {
		const repeating = markupReducer(
			markupReducer(base, { type: "repeat", blockId: "p:1", group: "items" }),
			{
				type: "select",
				selection: { blockId: "p:1", offset: 0, length: 0, text: "" },
			},
		);
		expect(repeating.repeatBlockId).toBe("p:1");
		expect(repeating.repeatGroup).toBe("items");
	});

	it("clears the row and the selection on reset but keeps the mode", () => {
		const dirty = markupReducer(
			{
				...base,
				mode: "structure",
				activeBlockId: "p:1",
				repeatGroup: "items",
			},
			{ type: "reset" },
		);
		expect(dirty.mode).toBe("structure");
		expect(dirty.activeBlockId).toBeNull();
		expect(dirty.repeatGroup).toBe("");
	});
});

describe("selection offsets", () => {
	it("converts a DOM offset into a code point offset", () => {
		expect(codePointOffset("груз", 2)).toBe(2);
		// An emoji is one code point but two UTF-16 units: the server counts one.
		expect(codePointOffset("🚚груз", 3)).toBe(2);
		expect(codePointOffset("🚚груз", 2)).toBe(1);
		expect(codePointOffset("груз", 99)).toBe(4);
	});
});

describe("pages and search", () => {
	const blocks = [
		block("p:1", {
			page: 1,
			rect: { x: 0, y: 0, w: 10, h: 5 },
			text: "Грузоотправитель",
		}),
		block("p:2", {
			page: 2,
			rect: { x: 0, y: 0, w: 10, h: 5 },
			text: "Грузополучатель",
		}),
		block("p:3", { text: "Итого" }),
	];

	it("counts the pages that carry placed blocks", () => {
		expect(pageCount(blocks)).toBe(2);
		expect(blocksOnPage(blocks, 2).map((item) => item.id)).toEqual(["p:2"]);
	});

	it("finds blocks by a fragment, case-insensitively, skipping unplaced ones", () => {
		expect(findBlocks(blocks, "грузополуч").map((item) => item.id)).toEqual([
			"p:2",
		]);
		expect(findBlocks(blocks, "").length).toBe(3);
		expect(findBlocks(blocks, "нет такого").length).toBe(0);
	});
});
