import { describe, expect, it } from "vitest";
import listGroupSource from "./list-group.tsx?raw";

// ---------------------------------------------------------------------------
// List column-header row (upstream PR #896)
// ---------------------------------------------------------------------------
//
// A long translated label used to push into the neighbouring column header,
// because the cells are fixed-width and nothing clipped the text. The fix is
// presentational: `truncate` on the cell plus a `title` carrying the full
// label. ListGroup takes some forty props and nothing in this suite mounts it,
// and jsdom has no layout engine to observe an ellipsis with, so the contract
// is pinned against the component's own source instead - the same treatment as
// the mermaid layout fix.

function headerBlock(): string {
	const start = listGroupSource.indexOf("const columnHeaders = (");
	expect(
		start,
		"the list column-header row moved out of list-group.tsx",
	).toBeGreaterThan(-1);
	const end = listGroupSource.indexOf("Task row renderer", start);
	expect(
		end,
		"the column-header row no longer ends before the task row renderer",
	).toBeGreaterThan(start);
	return listGroupSource.slice(start, end);
}

/** The class list each dynamic header cell passes to cn() after col.className. */
function dynamicHeaderClassLists(block: string): Set<string>[] {
	const cells = [
		...block.matchAll(/className=\{cn\(\s*col\.className,\s*"([^"]*)"/g),
	];
	expect(
		cells.length,
		"no dynamic header cell renders a class list",
	).toBeGreaterThan(0);
	return cells.map((match) => new Set(match[1].split(/\s+/)));
}

describe("list header row - long labels", () => {
	it("offers the full label as a tooltip on every dynamic header cell", () => {
		const block = headerBlock();
		const dynamic = block.slice(block.indexOf("visibleFields.map("));
		expect(dynamic).toContain("title={col.headerLabel}");
	});

	it("clips the label instead of letting it run into the next column", () => {
		const lists = dynamicHeaderClassLists(headerBlock());
		expect(lists.some((tokens) => tokens.has("truncate"))).toBe(true);
	});
});
