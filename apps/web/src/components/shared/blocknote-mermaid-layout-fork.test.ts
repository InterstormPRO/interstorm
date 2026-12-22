import { describe, expect, it } from "vitest";
import blockSource from "./blocknote-mermaid-block.tsx?raw";

/**
 * The mermaid block only scrolls when two halves agree: the block's own box
 * must be allowed to shrink (BlockNote renders every block as a flex item of
 * .bn-block-content, and a flex item's min-width defaults to auto, so without
 * `w-full min-w-0` the box grows to the diagram's natural width), and the
 * diagram must be the element that scrolls. Neither half helps on its own.
 *
 * jsdom has no layout engine, so a rendered assertion could not tell the
 * clipped case from the scrolling one; the contract is checked on the source
 * text instead, class by class.
 */
function bodyOf(fnName: string): string {
	const start = blockSource.indexOf(`function ${fnName}(`);
	expect(start, `${fnName} is no longer in the mermaid block`).toBeGreaterThan(
		-1,
	);
	const end = blockSource.indexOf("\n}\n", start);
	expect(end, `${fnName} is no longer closed at column zero`).toBeGreaterThan(
		start,
	);
	return blockSource.slice(start, end);
}

/** Whole class tokens, because a variant class can hold a size as substring. */
function classTokens(body: string): Set<string> {
	const matches = [...body.matchAll(/className="([^"]*)"/g)];
	expect(matches.length, "no element with a class list").toBeGreaterThan(0);
	return new Set(matches[0][1].split(/\s+/));
}

describe("mermaid block layout contract", () => {
	it("lets the block box shrink to the editor column", () => {
		const tokens = classTokens(bodyOf("MermaidBlockView"));
		expect(tokens.has("w-full")).toBe(true);
		expect(tokens.has("min-w-0")).toBe(true);
	});

	it("renders the diagram inside that box", () => {
		const view = bodyOf("MermaidBlockView");
		const opening = view.indexOf('className="');
		expect(opening, "the view renders no wrapper").toBeGreaterThan(-1);
		expect(
			view.indexOf("<MermaidDiagram"),
			"the diagram is no longer a child of the shrinking box",
		).toBeGreaterThan(opening);
	});

	it("keeps the diagram itself as the scroller", () => {
		const diagram = bodyOf("MermaidDiagram");
		const scrollable = [...diagram.matchAll(/className="([^"]*)"/g)].some(
			(match) => new Set(match[1].split(/\s+/)).has("overflow-x-auto"),
		);
		expect(scrollable, "nothing inside the diagram scrolls horizontally").toBe(
			true,
		);
	});
});
