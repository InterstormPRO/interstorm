import { useCallback, useEffect, useRef, useState } from "react";

// The preview ↔ studio protocol for inline editing (sites studio plan, stage
// 3). The runtime the API injects into the site's dev server reports what the
// owner clicked inside the iframe; this hook is the only place that reads those
// messages, so the editor and the page strip never disagree about which field is
// open.
//
// Nothing here talks to the server: the hook owns the frame's state, and the
// editor component decides what a saved field means.

/** A field the preview reported: its address, the editor to open and where to
 * hang it. */
export interface ActiveField {
	/** "<collection>/<entry>/<dotted.path>" — the runtime's data-paca-field. */
	field: string;
	/** text | multiline | image, as the kit marked the node. */
	kind: string;
	/** What the node shows right now: text content, or the image url. */
	value: string;
	/** The node's box in the frame's viewport, for the popover's anchor. */
	rect: FieldRect | null;
	/** The route the field was clicked on, so a stale popover cannot outlive it. */
	page: string;
}

export interface FieldRect {
	x: number;
	y: number;
	width: number;
	height: number;
}

/** A lead form the owner clicked inside the preview (stage 4). It is addressed by
 * its slug, not by a collection path: the form's fields live in the site's rows,
 * and the panel edits them through the forms API. */
export interface ActiveForm {
	/** data-paca-form — the form's slug. */
	form: string;
	/** The form's box in the frame's viewport, for the panel's anchor. */
	rect: FieldRect | null;
	/** The route the form was clicked on. */
	page: string;
}

/** Where the page the owner is looking at changed (a click on a link). */
export type PreviewNavigation = (pathname: string) => void;

type FrameMessage = {
	type?: unknown;
	source?: unknown;
	field?: unknown;
	kind?: unknown;
	value?: unknown;
	rect?: unknown;
	pathname?: unknown;
	page?: unknown;
	form?: unknown;
};

function asRect(input: unknown): FieldRect | null {
	if (!input || typeof input !== "object") return null;
	const rect = input as Record<string, unknown>;
	const numbers = [rect.x, rect.y, rect.width, rect.height];
	if (numbers.some((n) => typeof n !== "number" || !Number.isFinite(n))) {
		return null;
	}
	return {
		x: numbers[0] as number,
		y: numbers[1] as number,
		width: numbers[2] as number,
		height: numbers[3] as number,
	};
}

export function useInlineField({
	previewUrl,
	iframeRef,
	enabled,
	onNavigation,
}: {
	previewUrl: string | null;
	iframeRef: React.RefObject<HTMLIFrameElement | null>;
	/** False for a read-only visitor: the frame stays clickable as a page. */
	enabled: boolean;
	onNavigation?: PreviewNavigation;
}) {
	const [active, setActive] = useState<ActiveField | null>(null);
	// A form is a second, exclusive slot: the preview shows either a text editor or
	// a form panel, never both, because one click can only land on one node.
	const [activeForm, setActiveForm] = useState<ActiveForm | null>(null);
	// The callbacks travel in a ref so one listener survives every render: an
	// effect that re-subscribed on each parent render would drop messages during
	// the frames a save takes.
	const navigationRef = useRef(onNavigation);
	navigationRef.current = onNavigation;

	useEffect(() => {
		if (!previewUrl) {
			setActive(null);
			setActiveForm(null);
			return;
		}
		let origin = "";
		try {
			origin = new URL(previewUrl).origin;
		} catch {
			return;
		}
		const onMessage = (event: MessageEvent) => {
			// The frame is the site's own dev server on a forwarded port, so its
			// origin is known; anything else (an extension, another embed) is
			// ignored rather than trusted.
			if (event.origin !== origin) return;
			if (event.source !== iframeRef.current?.contentWindow) return;
			const data = event.data as FrameMessage | null;
			if (!data || data.source !== "paca-preview") return;
			const page = typeof data.page === "string" ? data.page : "";
			if (data.type === "pageNavigation") {
				// A new document is a new page: the field the owner had open is
				// gone, and the strip follows the route.
				setActive(null);
				setActiveForm(null);
				if (typeof data.pathname === "string") {
					navigationRef.current?.(data.pathname);
				}
				return;
			}
			if (!enabled) return;
			if (data.type === "fieldFocus") {
				if (typeof data.field !== "string" || !data.field) return;
				setActiveForm(null);
				setActive({
					field: data.field,
					kind: typeof data.kind === "string" ? data.kind : "text",
					value: typeof data.value === "string" ? data.value : "",
					rect: asRect(data.rect),
					page,
				});
				return;
			}
			if (data.type === "formFocus") {
				if (typeof data.form !== "string" || !data.form) return;
				setActive(null);
				setActiveForm({ form: data.form, rect: asRect(data.rect), page });
				return;
			}
			if (data.type === "fieldRect") {
				// Only the open field's box matters, and only while it is the
				// field that is open (a save can move the editor to another one).
				setActive((current) =>
					current && current.field === data.field
						? { ...current, rect: asRect(data.rect) }
						: current,
				);
				return;
			}
			if (data.type === "formRect") {
				setActiveForm((current) =>
					current && current.form === data.form
						? { ...current, rect: asRect(data.rect) }
						: current,
				);
				return;
			}
			if (data.type === "fieldBlur") {
				setActive(null);
				setActiveForm(null);
			}
		};
		window.addEventListener("message", onMessage);
		return () => window.removeEventListener("message", onMessage);
	}, [previewUrl, enabled, iframeRef]);

	const post = useCallback(
		(message: Record<string, unknown>) => {
			iframeRef.current?.contentWindow?.postMessage(message, "*");
		},
		[iframeRef],
	);

	/** Closes the editor and tells the frame to drop its outline. */
	const clear = useCallback(() => {
		setActive(null);
		setActiveForm(null);
		post({ type: "clearField" });
	}, [post]);

	/** Opens a field from the outside — the "Заполнить" list, the strip's menu
	 * label — by asking the frame to scroll to it and report it back. The frame
	 * answers with fieldFocus, so the popover lands on the same box a click
	 * would have produced. */
	const focus = useCallback(
		(field: string) => {
			post({ type: "highlightField", field });
		},
		[post],
	);

	useEffect(() => {
		// A frame that reloads for another reason (the owner pressed the browser's
		// reload inside it) leaves the popover pointing at a node that no longer
		// exists.
		if (!previewUrl) {
			setActive(null);
			setActiveForm(null);
		}
	}, [previewUrl]);

	return { active, activeForm, clear, focus, post };
}

// ── The field address ─────────────────────────────────────────────────────────

/** The pieces of a data-paca-field value: which collection's entry, and which
 * path inside it. A malformed address returns null — the editor then says the
 * field is not editable instead of writing somewhere unexpected. */
export function parseFieldAddress(field: string): {
	collection: string;
	entry: string;
	path: string;
} | null {
	const segments = field.split("/");
	if (segments.length < 3) return null;
	const [collection, entry, ...rest] = segments;
	if (!collection || !entry || rest.length === 0) return null;
	return { collection, entry, path: rest.join(".") };
}

/** Reads one dotted path out of an entry's data; array indices work as numeric
 * segments, which is how the kit marks a menu item or an FAQ row. */
export function readFieldPath(data: unknown, path: string): unknown {
	let current: unknown = data;
	for (const segment of path.split(".")) {
		if (current === null || typeof current !== "object") return undefined;
		current = (current as Record<string, unknown>)[segment];
	}
	return current;
}

/** Returns a copy of `data` with one dotted path set. Intermediate objects and
 * arrays are created when missing — the kit's schema allows a hero without an
 * image, never a path through a value that is not there. */
export function writeFieldPath(
	data: Record<string, unknown>,
	path: string,
	value: unknown,
): Record<string, unknown> {
	const segments = path.split(".");
	const root: Record<string, unknown> = { ...data };
	let cursor: Record<string, unknown> = root;
	for (let i = 0; i < segments.length - 1; i += 1) {
		const key = segments[i];
		const next = cursor[key];
		// The shape of the container the NEXT segment addresses: a number means
		// an element, so the container is an array. Anything already there is
		// copied, never mutated — the entry's other fields keep their identity and
		// the query cache cannot be edited behind the server's back.
		const wantsArray = !Number.isNaN(Number(segments[i + 1]));
		const previous = next as Record<string, unknown> | unknown[] | undefined;
		const clone: Record<string, unknown> = Array.isArray(previous)
			? ([...previous] as unknown as Record<string, unknown>)
			: previous && typeof previous === "object"
				? { ...previous }
				: wantsArray
					? ([] as unknown as Record<string, unknown>)
					: {};
		cursor[key] = clone;
		cursor = clone;
	}
	cursor[segments[segments.length - 1]] = value;
	return root;
}

/** An array's length at a dotted path — the array editors (FAQ, features, menu)
 * need it to add or remove an element without reading the whole entry. */
export function fieldPathLength(data: unknown, path: string): number {
	const value = readFieldPath(data, path);
	return Array.isArray(value) ? value.length : 0;
}

// ── The manifest key ──────────────────────────────────────────────────────────

// The kit writes its manifest once for the whole collection, so a field is keyed
// without the entry ("pages/hero.title", "site/menu.*.label") and an array index
// is a "*". A preview marker names the entry and the real index
// ("pages/home/sections.0.items.1.title"), which is what turns one address into
// the other: same path, numbers become stars.
const STARRED = /^\d+$/;

export function manifestKeyFor(address: {
	collection: string;
	path: string;
}): string {
	const path = address.path
		.split(".")
		.map((segment) => (STARRED.test(segment) ? "*" : segment))
		.join(".");
	return `${address.collection}/${path}`;
}

/** A field is blank when the site renders nothing for it: missing, empty
 * string, empty array. The "Заполнить" list is built from these. */
export function isBlankFieldValue(value: unknown): boolean {
	if (value === undefined || value === null) return true;
	if (typeof value === "string") return value.trim() === "";
	if (Array.isArray(value)) return value.length === 0;
	return false;
}

/** One item of a list field, in the shape the collection's schema expects: a
 * copy of the previous element with every scalar emptied, so "add" produces a
 * row the owner only has to type into. Nested values are dropped rather than
 * guessed at. */
export function blankListItem(previous: unknown): unknown {
	if (previous === null || typeof previous !== "object") return "";
	const source = Array.isArray(previous) ? previous[0] : previous;
	if (source === null || typeof source !== "object") return "";
	const next: Record<string, unknown> = {};
	for (const [key, value] of Object.entries(
		source as Record<string, unknown>,
	)) {
		if (value === null || typeof value === "object") continue;
		next[key] = typeof value === "string" ? "" : value;
	}
	return next;
}
