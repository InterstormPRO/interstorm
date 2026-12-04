import { describe, expect, it } from "vitest";
import {
	type FieldRowProblem,
	fieldKeyProblem,
	fieldPayload,
	fieldRowProblem,
	formReadiness,
	isFieldRowBlank,
	isKeyedField,
} from "./docauto-form-rows";

const draft = (
	key: string,
	patch: Record<string, unknown> = {},
): Parameters<typeof fieldPayload>[0][number] => ({
	rowKey: crypto.randomUUID(),
	key,
	type: "text",
	required: true,
	...patch,
});

describe("fieldKeyProblem", () => {
	it("mirrors the server rule: 1-64 characters without spaces or braces", () => {
		expect(fieldKeyProblem("contract_number")).toBeNull();
		expect(fieldKeyProblem("  contract_number  ")).toBeNull();
		expect(fieldKeyProblem("")).toBe("missing");
		expect(fieldKeyProblem("   ")).toBe("missing");
		expect(fieldKeyProblem("contract number")).toBe("invalid");
		expect(fieldKeyProblem("{contract_number}")).toBe("invalid");
		expect(fieldKeyProblem("x".repeat(65))).toBe("invalid");
	});
});

describe("isFieldRowBlank", () => {
	it("recognizes the scaffold row a new draft starts with", () => {
		expect(isFieldRowBlank(draft(""))).toBe(true);
		expect(isFieldRowBlank(draft("", { label: "   " }))).toBe(true);
	});

	it("treats any filled input as content, even without a key", () => {
		expect(isFieldRowBlank(draft("", { label: "Contract number" }))).toBe(
			false,
		);
		expect(isFieldRowBlank(draft("", { mask: "@ ###" }))).toBe(false);
		expect(isFieldRowBlank(draft("", { path: "invoice.number" }))).toBe(false);
	});
});

describe("fieldRowProblem", () => {
	it("stays silent about an untouched row and reports a half-filled one", () => {
		expect(fieldRowProblem(draft(""))).toBeNull();
		expect(fieldRowProblem(draft("", { label: "Contract number" }))).toBe(
			"missing",
		);
		expect(fieldRowProblem(draft("a b"))).toBe("invalid");
	});
});

describe("isKeyedField", () => {
	it("is not the same question as having nothing to report", () => {
		const scaffold = draft("");
		expect(fieldRowProblem(scaffold)).toBeNull();
		expect(isKeyedField(scaffold)).toBe(false);
		expect(isKeyedField(draft("contract_number"))).toBe(true);
		expect(isKeyedField(draft("contract number"))).toBe(false);
	});
});

describe("fieldPayload", () => {
	it("drops the blank scaffold rows the author never filled in", () => {
		const payload = fieldPayload([
			draft(""),
			draft("contract_number", { label: "  Contract number  " }),
			draft(""),
		]);
		expect(payload).toHaveLength(1);
		expect(payload[0].key).toBe("contract_number");
		expect(payload[0].label).toBe("Contract number");
	});

	it("keeps a row that has content but no key so the server still rejects it", () => {
		const payload = fieldPayload([draft("", { hint: "for the model" })]);
		expect(payload).toHaveLength(1);
		expect(payload[0].key).toBe("");
	});

	it("sends nothing when every row is still scaffolding", () => {
		expect(fieldPayload([draft(""), draft("")])).toEqual([]);
	});
});

describe("formReadiness", () => {
	// The state right after a template is uploaded: the document is there, the
	// field list is not, and opening the markup is the only way forward.
	const uploaded = {
		name: "Договор",
		needsTemplate: true,
		hasTemplate: true,
		rowProblems: [null] as (FieldRowProblem | null)[],
		orphanRule: false,
		keyedFields: 0,
	};

	it("lets an empty draft save so the markup can be opened", () => {
		expect(formReadiness(uploaded)).toEqual({
			canSave: true,
			canPublish: false,
		});
	});

	it("still needs a name and the document it will fill", () => {
		expect(formReadiness({ ...uploaded, name: "  " }).canSave).toBe(false);
		expect(formReadiness({ ...uploaded, hasTemplate: false }).canSave).toBe(
			false,
		);
		// A json form carries a structure instead of a file.
		expect(
			formReadiness({ ...uploaded, needsTemplate: false, hasTemplate: false })
				.canSave,
		).toBe(true);
	});

	it("keeps the shape rules whichever way the draft goes", () => {
		expect(
			formReadiness({ ...uploaded, rowProblems: [null, "invalid"] }).canSave,
		).toBe(false);
		expect(
			formReadiness({ ...uploaded, keyedFields: 2, orphanRule: true })
				.canPublish,
		).toBe(false);
	});

	it("publishes only once a field exists", () => {
		expect(formReadiness({ ...uploaded, keyedFields: 1 }).canPublish).toBe(
			true,
		);
	});
});
