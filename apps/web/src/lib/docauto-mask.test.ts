import { describe, expect, it } from "vitest";

import {
	maskFromSample,
	maskSlotCount,
	normalizeWithMask,
} from "./docauto-mask";

describe("maskFromSample", () => {
	it("turns a Russian plate into a plate mask, separators included", () => {
		expect(maskFromSample("А 123 АА 777")).toBe("@ ### @@ ###");
		expect(maskFromSample("А123АА777")).toBe("@###@@###");
	});

	it("separates digits, Cyrillic and Latin", () => {
		expect(maskFromSample("RU-123456")).toBe("&&-######");
		expect(maskFromSample("ИНН 7707083893")).toBe("@@@ ##########");
	});

	it("keeps the separators the value was written with", () => {
		expect(maskFromSample("12.03.2024")).toBe("##.##.####");
		expect(maskFromSample("1 200,50")).toBe("# ###,##");
	});

	it("collapses a ragged sample and trims it", () => {
		expect(maskFromSample("  123   456  ")).toBe("### ###");
	});

	it("counts only the value slots", () => {
		expect(maskSlotCount("@ ### @@ ###")).toBe(9);
		expect(maskSlotCount("")).toBe(0);
	});
});

describe("normalizeWithMask", () => {
	it("writes the skeleton's own separators back", () => {
		expect(normalizeWithMask("@ ### @@ ###", "А123АА777")).toEqual({
			value: "А 123 АА 777",
			ok: true,
			filled: 9,
			total: 9,
		});
	});

	it("drops noise and the value's own separators", () => {
		expect(
			normalizeWithMask("##.##.####", "дата: 12 / 03 / 2024 г.").value,
		).toBe("12.03.2024");
	});

	it("folds Latin letters OCR swapped for Cyrillic into the Cyrillic slot", () => {
		expect(normalizeWithMask("@@@", "AОП").value).toBe("АОП");
	});

	it("folds Cyrillic back into a Latin slot", () => {
		expect(normalizeWithMask("&&&", "ОТС").value).toBe("OTC");
	});

	it("reports the slots it could fill when the value is short", () => {
		expect(normalizeWithMask("@ ### @@ ###", "А 12")).toEqual({
			value: "",
			ok: false,
			filled: 3,
			total: 9,
		});
	});

	it("does nothing but trim without placeholders", () => {
		expect(normalizeWithMask("", "  любое значение  ")).toEqual({
			value: "любое значение",
			ok: true,
			filled: 0,
			total: 0,
		});
	});
});
