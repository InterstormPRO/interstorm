// Mapping a browser selection back to the offsets the server expects.
//
// A MarkupBlock addresses its text in code points ("runes"), because that is how
// Go counts, while a DOM selection reports UTF-16 offsets. The two differ only
// for characters outside the BMP — one emoji in a template is enough to shift a
// placeholder by one — so every selection goes through these helpers.

import { codePointOffset } from "@/lib/docauto-markup";

export interface ElementTextSelection {
	/** Code point offset into the block's text. */
	offset: number;
	/** Code points covered. */
	length: number;
	text: string;
}

/** UTF-16 offset of a DOM position, counted from the start of `root`. */
function utf16OffsetWithin(
	root: Node,
	node: Node,
	offsetInNode: number,
): number {
	const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
	let total = 0;
	let current = walker.nextNode();
	while (current) {
		if (current === node) return total + offsetInNode;
		total += current.textContent?.length ?? 0;
		current = walker.nextNode();
	}
	return total;
}

/** The text between two code point offsets. */
export function sliceCodePoints(
	text: string,
	offset: number,
	length: number,
): string {
	return [...text].slice(offset, offset + length).join("");
}

/**
 * The selection inside one block's rendered text, or null when the selection is
 * empty or lives outside that block. `root` has to contain the block's text and
 * nothing else of the template around it.
 */
export function selectionWithin(
	root: HTMLElement | null,
	text: string,
): ElementTextSelection | null {
	if (!root) return null;
	const selection = window.getSelection();
	if (!selection || selection.rangeCount === 0 || selection.isCollapsed) {
		return null;
	}
	const range = selection.getRangeAt(0);
	if (
		!root.contains(range.startContainer) ||
		!root.contains(range.endContainer)
	) {
		return null;
	}
	const startUtf16 = utf16OffsetWithin(
		root,
		range.startContainer,
		range.startOffset,
	);
	const endUtf16 = utf16OffsetWithin(root, range.endContainer, range.endOffset);
	if (startUtf16 === endUtf16) return null;
	const start = codePointOffset(text, Math.min(startUtf16, endUtf16));
	const end = codePointOffset(text, Math.max(startUtf16, endUtf16));
	return {
		offset: start,
		length: end - start,
		text: sliceCodePoints(text, start, end - start),
	};
}
