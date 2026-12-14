import { describe, expect, it } from "vitest";
import { buildDocumentTitle } from "./use-document-title";

describe("buildDocumentTitle", () => {
	it("returns the bare app title with no project and no unread", () => {
		expect(buildDocumentTitle(0, null, "Interstorm PRO")).toBe(
			"Interstorm PRO",
		);
	});

	it("returns the bare app title for a negative count", () => {
		expect(buildDocumentTitle(-1, null, "Interstorm PRO")).toBe(
			"Interstorm PRO",
		);
	});

	it("prefixes the title with the unread count", () => {
		expect(buildDocumentTitle(3, null, "Interstorm PRO")).toBe(
			"(3) Interstorm PRO",
		);
	});

	it("caps the displayed count at 9+, matching the bell badge", () => {
		expect(buildDocumentTitle(10, null, "Interstorm PRO")).toBe(
			"(9+) Interstorm PRO",
		);
	});

	it("does not cap exactly 9", () => {
		expect(buildDocumentTitle(9, null, "Interstorm PRO")).toBe(
			"(9) Interstorm PRO",
		);
	});

	it("inserts the project name before the app title", () => {
		expect(buildDocumentTitle(0, "Acme", "Interstorm PRO")).toBe(
			"Acme · Interstorm PRO",
		);
	});

	it("combines the unread prefix with the project name", () => {
		expect(buildDocumentTitle(3, "Acme", "Interstorm PRO")).toBe(
			"(3) Acme · Interstorm PRO",
		);
	});

	it("ignores an empty-string project name", () => {
		expect(buildDocumentTitle(0, "", "Interstorm PRO")).toBe("Interstorm PRO");
	});
});
