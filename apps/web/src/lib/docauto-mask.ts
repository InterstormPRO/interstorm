// Masks that describe a value by its shape.
//
// '#' is a digit, '@' a Cyrillic letter, '&' a Latin letter and everything else
// is a literal, so "@ ### @@ ###" reads like the plate it matches. This module
// is the client half of the server's mask.go: the studio derives a mask from a
// sample the user points at and previews the normalisation, and both have to
// agree with what the parse block will do, otherwise the preview lies.

export const MASK_DIGIT = "#";
export const MASK_CYRILLIC = "@";
export const MASK_LATIN = "&";

const DIGIT_RE = /[0-9]/;
// Cyrillic letters, including the ones outside the Russian block (Ukrainian,
// Kazakh) that appear in scanned documents.
const CYRILLIC_RE = /[\u0400-\u04FF\u0500-\u052F]/;
const LATIN_RE = /[A-Za-z]/;

/**
 * Derives a mask from a sample value: every digit becomes '#', every Cyrillic
 * letter '@', every Latin letter '&', and separators are kept as literals. The
 * result is a starting point the user edits, never a final answer.
 */
export function maskFromSample(sample: string): string {
	let out = "";
	for (const ch of sample.trim()) {
		if (DIGIT_RE.test(ch)) out += MASK_DIGIT;
		else if (CYRILLIC_RE.test(ch)) out += MASK_CYRILLIC;
		else if (LATIN_RE.test(ch)) out += MASK_LATIN;
		else out += ch;
	}
	return out.replace(/\s+/g, " ");
}

/** Number of value slots a mask expects. A mask without slots matches nothing. */
export function maskSlotCount(mask: string): number {
	let count = 0;
	for (const ch of mask) {
		if (ch === MASK_DIGIT || ch === MASK_CYRILLIC || ch === MASK_LATIN) {
			count++;
		}
	}
	return count;
}

/** The Latin letters Russian documents and OCR engines swap for Cyrillic. */
const LATIN_TO_CYRILLIC: Record<string, string> = {
	A: "А",
	B: "В",
	C: "С",
	E: "Е",
	H: "Н",
	K: "К",
	M: "М",
	O: "О",
	P: "Р",
	T: "Т",
	X: "Х",
	Y: "У",
};

const CYRILLIC_TO_LATIN: Record<string, string> = Object.fromEntries(
	Object.entries(LATIN_TO_CYRILLIC).map(([latin, cyrillic]) => [
		cyrillic,
		latin,
	]),
);

/**
 * Reports whether a character can fill a slot and returns it in the slot's own
 * alphabet — the same fold the server applies, so "A111AA777" typed with Latin
 * letters still fills an '@' plate slot.
 */
function foldSlot(slot: string, ch: string): string | null {
	const upper = ch.toLocaleUpperCase("ru-RU");
	switch (slot) {
		case MASK_DIGIT:
			return DIGIT_RE.test(ch) ? ch : null;
		case MASK_CYRILLIC:
			if (LATIN_TO_CYRILLIC[upper]) return LATIN_TO_CYRILLIC[upper];
			return CYRILLIC_RE.test(ch) ? upper : null;
		case MASK_LATIN:
			if (CYRILLIC_TO_LATIN[upper]) return CYRILLIC_TO_LATIN[upper];
			return LATIN_RE.test(ch) ? upper : null;
		default:
			return null;
	}
}

/** What a mask does to a value, as the editor shows it. */
export interface MaskNormalization {
	/** The value rewritten to the mask's skeleton, empty when it does not fit. */
	value: string;
	/** False when the value has no character for some slot. */
	ok: boolean;
	/** Slots the value filled, for "3 of 9" hints. */
	filled: number;
	/** Slots the mask has. */
	total: number;
}

/**
 * Re-formats a raw value to a mask's skeleton: every slot takes the next value
 * character that fits it, noise and the value's own separators are dropped and
 * the skeleton's separators are written back. This is a preview of the parse
 * block's normalisation, not a validation the template depends on.
 */
export function normalizeWithMask(
	mask: string,
	raw: string,
): MaskNormalization {
	const slots = [...mask].filter(
		(ch) => ch === MASK_DIGIT || ch === MASK_CYRILLIC || ch === MASK_LATIN,
	);
	const total = slots.length;
	if (total === 0) {
		return { value: raw.trim(), ok: true, filled: 0, total: 0 };
	}
	const picked: string[] = [];
	let slot = 0;
	for (const ch of raw) {
		if (slot >= total) break;
		const got = foldSlot(slots[slot], ch);
		if (got === null) continue;
		picked.push(got);
		slot++;
	}
	if (slot < total) {
		return { value: "", ok: false, filled: slot, total };
	}
	let out = "";
	let next = 0;
	for (const ch of mask) {
		if (ch === MASK_DIGIT || ch === MASK_CYRILLIC || ch === MASK_LATIN) {
			out += picked[next++];
		} else {
			out += ch;
		}
	}
	return { value: out, ok: true, filled: slot, total };
}
