import { describe, expect, it } from "vitest";
import {
	blankListItem,
	fieldPathLength,
	isBlankFieldValue,
	manifestKeyFor,
	parseFieldAddress,
	readFieldPath,
	writeFieldPath,
} from "./use-inline-field";

// The inline editor's whole contract with the kit lives in these helpers: the
// preview's data-paca-field address, the manifest key it maps to, and the path
// patch that is sent back as the entry's new data. A mistake here writes into
// the wrong field of the owner's file, so the shapes are pinned.

describe("parseFieldAddress", () => {
	it("splits a marker into collection, entry and dotted path", () => {
		expect(parseFieldAddress("pages/home/hero.title")).toEqual({
			collection: "pages",
			entry: "home",
			path: "hero.title",
		});
	});

	it("keeps the whole tail as the path, indices included", () => {
		expect(parseFieldAddress("pages/home/sections.0.items.1.question")).toEqual(
			{
				collection: "pages",
				entry: "home",
				path: "sections.0.items.1.question",
			},
		);
	});

	it("refuses an address that names no path", () => {
		expect(parseFieldAddress("pages/home")).toBeNull();
		expect(parseFieldAddress("hero.title")).toBeNull();
		expect(parseFieldAddress("")).toBeNull();
	});
});

describe("readFieldPath", () => {
	it("walks objects and array indices", () => {
		const data = { hero: { cta: { label: "Write" } }, list: [{ q: "one" }] };
		expect(readFieldPath(data, "hero.cta.label")).toBe("Write");
		expect(readFieldPath(data, "list.0.q")).toBe("one");
	});

	it("comes back undefined instead of throwing through a hole", () => {
		expect(readFieldPath({ hero: null }, "hero.cta.label")).toBeUndefined();
		expect(readFieldPath({}, "hero.title")).toBeUndefined();
	});
});

describe("writeFieldPath", () => {
	it("replaces one leaf and leaves every other field alone", () => {
		const data = {
			title: "Home",
			hero: { title: "Old", text: "Keep me" },
			sections: [{ type: "faq", items: [{ q: "a", a: "b" }] }],
		};
		const next = writeFieldPath(data, "hero.title", "New");
		expect(readFieldPath(next, "hero.title")).toBe("New");
		expect(readFieldPath(next, "hero.text")).toBe("Keep me");
		expect(readFieldPath(next, "title")).toBe("Home");
		// The FAQ the owner never touched keeps its own identity, so the query
		// cache and the save payload stay comparable.
		expect(next.sections).toBe(data.sections);
	});

	it("never mutates the entry it was handed", () => {
		const data = { hero: { title: "Old" } };
		writeFieldPath(data, "hero.title", "New");
		expect(data.hero.title).toBe("Old");
	});

	it("builds the container the next segment addresses", () => {
		const sparse = writeFieldPath({}, "hero.cta.label", "Write");
		expect(readFieldPath(sparse, "hero.cta.label")).toBe("Write");
		const listed = writeFieldPath({}, "sections.0.heading", "FAQ");
		expect(Array.isArray(listed.sections)).toBe(true);
		expect(readFieldPath(listed, "sections.0.heading")).toBe("FAQ");
	});
});

describe("fieldPathLength", () => {
	it("counts only real arrays", () => {
		const data = { items: [1, 2], title: "x" };
		expect(fieldPathLength(data, "items")).toBe(2);
		expect(fieldPathLength(data, "title")).toBe(0);
		expect(fieldPathLength(data, "missing")).toBe(0);
	});
});

describe("manifestKeyFor", () => {
	it("drops the entry and stars every array index", () => {
		// The kit writes one manifest per collection, so the marker's entry and
		// its real indices have no counterpart in a key.
		expect(
			manifestKeyFor({
				collection: "pages",
				path: "sections.0.items.1.question",
			}),
		).toBe("pages/sections.*.items.*.question");
		expect(manifestKeyFor({ collection: "site", path: "name" })).toBe(
			"site/name",
		);
	});
});

describe("isBlankFieldValue", () => {
	it("calls nothing rendered blank", () => {
		for (const value of [undefined, null, "", "   ", []]) {
			expect(isBlankFieldValue(value)).toBe(true);
		}
	});

	it("leaves a value the page shows", () => {
		expect(isBlankFieldValue("Text")).toBe(false);
		expect(isBlankFieldValue([{ q: "a" }])).toBe(false);
		expect(isBlankFieldValue(0)).toBe(false);
	});
});

describe("blankListItem", () => {
	it("copies a row's shape with every text emptied", () => {
		expect(blankListItem({ label: "Main", href: "/", order: 3 })).toEqual({
			label: "",
			href: "",
			order: 3,
		});
	});

	it("takes the first element of an array and drops nested values", () => {
		expect(
			blankListItem([
				{ q: "One", a: "Answer", tags: ["x"], meta: { deep: 1 } },
				{ q: "Two", a: "Other" },
			]),
		).toEqual({ q: "", a: "" });
	});

	it("falls back to an empty string when there is no shape to copy", () => {
		expect(blankListItem(null)).toBe("");
		expect(blankListItem("x")).toBe("");
		expect(blankListItem([])).toBe("");
	});
});
