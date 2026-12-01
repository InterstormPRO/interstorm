import { describe, expect, it } from "vitest";
import {
	fieldKeyProblem,
	fieldPayload,
	fieldRowProblem,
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
