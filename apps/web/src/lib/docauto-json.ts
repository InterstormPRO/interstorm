// The JSON template's paths, as the server names them.
//
// A json form's output repeats the structure the user uploaded, so a field is
// placed by a path into it: "invoice.number", "items[].price" for a value of
// every element, "lines[].totals.net" for nesting inside an element. This module
// mirrors the server's collectJSONPaths so the editor offers exactly the paths
// that will bind.

import type { DocautoMarkupMap } from "./docauto-api";

export type JsonPathKind =
	| "string"
	| "number"
	| "bool"
	| "null"
	| "object"
	| "array";

/** One bindable path of a JSON template. */
export interface JsonPathLeaf {
	path: string;
	kind: JsonPathKind;
	/** The template's own value, shown as the path's sample. */
	value?: unknown;
	/** Nesting depth, for indentation. */
	depth: number;
	/** The array the path belongs to ("items" for "items[].price"), if any. */
	repeat?: string;
}

function kindOf(value: unknown): JsonPathKind {
	if (value === null || value === undefined) return "null";
	if (Array.isArray(value)) return "array";
	switch (typeof value) {
		case "string":
			return "string";
		case "number":
			return "number";
		case "boolean":
			return "bool";
		default:
			return "object";
	}
}

function isScalar(value: unknown): boolean {
	const kind = kindOf(value);
	return kind !== "object" && kind !== "array";
}

function joinPath(prefix: string, key: string): string {
	return prefix === "" ? key : `${prefix}.${key}`;
}

/** The array a path reads through, or null when it names no element. */
export function repeatPathOf(path: string): string | null {
	const index = path.indexOf("[]");
	if (index < 0) return null;
	return path.slice(0, index);
}

/**
 * Every leaf path of a JSON template in document order. Array elements are
 * reported with the "[]" marker; an array of scalars yields the path once.
 */
export function collectJsonPaths(root: unknown, maxDepth = 24): JsonPathLeaf[] {
	const out: JsonPathLeaf[] = [];
	collect(root, "", out, 0, maxDepth);
	return out;
}

function collect(
	node: unknown,
	path: string,
	out: JsonPathLeaf[],
	depth: number,
	maxDepth: number,
): void {
	if (out.length > 2000 || depth > maxDepth) return;
	// A form that is still loading, or a json form whose template was cleared,
	// reaches this with no structure at all: the tree is empty, not a crash.
	if (node === null || node === undefined) return;
	const kind = kindOf(node);
	if (kind === "object") {
		for (const [key, value] of Object.entries(
			node as Record<string, unknown>,
		)) {
			const child = joinPath(path, key);
			if (isScalar(value)) {
				out.push({
					path: child,
					kind: kindOf(value),
					value,
					depth: depth + 1,
					repeat: repeatPathOf(child) ?? undefined,
				});
				continue;
			}
			collect(value, child, out, depth + 1, maxDepth);
		}
		return;
	}
	if (kind === "array") {
		const element = `${path}[]`;
		for (const item of (node as unknown[]) ?? []) {
			if (isScalar(item)) {
				out.push({
					path: element,
					kind: kindOf(item),
					value: item,
					depth: depth + 1,
					repeat: repeatPathOf(element) ?? undefined,
				});
				continue;
			}
			collect(item, element, out, depth + 1, maxDepth);
		}
		return;
	}
	if (path !== "") {
		out.push({
			path,
			kind,
			value: node,
			depth,
			repeat: repeatPathOf(path) ?? undefined,
		});
	}
}

/** Paths no field is bound to yet. */
export function unboundJsonPaths(
	paths: JsonPathLeaf[],
	boundPaths: string[],
): JsonPathLeaf[] {
	const bound = new Set(boundPaths);
	return paths.filter((leaf) => !bound.has(leaf.path));
}

/** The repeat groups a JSON template implies, in document order. */
export function jsonRepeatGroups(paths: JsonPathLeaf[]): string[] {
	const out: string[] = [];
	for (const leaf of paths) {
		if (leaf.repeat && !out.includes(leaf.repeat)) out.push(leaf.repeat);
	}
	return out;
}

/** Whether the map's format is marked up by paths rather than by tokens. */
export function isJsonMarkup(map: DocautoMarkupMap): boolean {
	return map.output_format === "json";
}
