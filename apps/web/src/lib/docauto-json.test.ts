import { describe, expect, it } from "vitest";

import {
	collectJsonPaths,
	jsonRepeatGroups,
	repeatPathOf,
	unboundJsonPaths,
} from "./docauto-json";

describe("collectJsonPaths", () => {
	it("lists the leaves of the uploaded structure in document order", () => {
		const paths = collectJsonPaths({
			invoice: { number: "", total: 0 },
			items: [{ name: "", price: 0 }],
			note: "нет",
		});
		expect(paths.map((leaf) => leaf.path)).toEqual([
			"invoice.number",
			"invoice.total",
			"items[].name",
			"items[].price",
			"note",
		]);
		expect(paths.map((leaf) => leaf.kind)).toEqual([
			"string",
			"number",
			"string",
			"number",
			"string",
		]);
	});

	it("names the array a nested path lives under", () => {
		const paths = collectJsonPaths({ lines: [{ totals: { net: 0 } }] });
		expect(paths.map((leaf) => [leaf.path, leaf.repeat])).toEqual([
			["lines[].totals.net", "lines"],
		]);
	});

	it("answers empty — not a crash — while the form is still loading", () => {
		expect(collectJsonPaths(undefined)).toEqual([]);
		expect(collectJsonPaths(null)).toEqual([]);
	});

	it("answers empty for a scalar template", () => {
		expect(collectJsonPaths(42)).toEqual([]);
		expect(collectJsonPaths("x")).toEqual([]);
	});
});

describe("repeatPathOf", () => {
	it("returns the array part of an element path", () => {
		expect(repeatPathOf("items[].price")).toBe("items");
		expect(repeatPathOf("lines[].totals[].net")).toBe("lines");
		expect(repeatPathOf("invoice.number")).toBeNull();
	});
});

describe("jsonRepeatGroups", () => {
	it("lists each array once, in the order the template walks them", () => {
		const paths = collectJsonPaths({
			items: [{ name: "" }, { name: "" }],
			lines: [{ net: 0 }],
		});
		expect(jsonRepeatGroups(paths)).toEqual(["items", "lines"]);
	});
});

describe("unboundJsonPaths", () => {
	it("keeps only the paths no field names yet", () => {
		const paths = collectJsonPaths({ a: "", b: "" });
		expect(unboundJsonPaths(paths, ["a"]).map((leaf) => leaf.path)).toEqual([
			"b",
		]);
	});
});
