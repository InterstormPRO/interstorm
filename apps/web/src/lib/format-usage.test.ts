import { beforeAll, describe, expect, it } from "vitest";
import i18n from "@/i18n";
import { formatUsageCost } from "./format-usage";

// The strings below are the en shapes; pinning the locale keeps the test about
// the function's rules rather than about which language the suite happened to
// boot in.
beforeAll(async () => {
	await i18n.changeLanguage("en");
});

describe("formatUsageCost", () => {
	it("renders dollars with two decimals", () => {
		expect(formatUsageCost(0.85)).toBe("$0.85");
	});

	// A short chat turn costs a fraction of the minor unit. Two decimals would
	// print "$0.00" — money was spent, so the figure stays visible instead.
	it("keeps a sub-cent cost readable at four decimals", () => {
		expect(formatUsageCost(0.0041)).toBe("$0.0041");
	});

	it("applies the same sub-unit rule to rubles", () => {
		const out = formatUsageCost(0.0041, "RUB");
		expect(out).toMatch(/0\.0041/);
		expect(out).toMatch(/RUB|₽/);
	});

	it("formats a ruble amount in its own currency", () => {
		const out = formatUsageCost(102, "RUB");
		expect(out).toContain("102");
		expect(out).toMatch(/RUB|₽/);
		// Distinct from the dollar rendering of the same number, which is the
		// whole point of the workspace choosing a display currency.
		expect(out).not.toBe(formatUsageCost(102, "USD"));
	});

	it("prints a zero without the four-decimal fallback", () => {
		expect(formatUsageCost(0)).toBe("$0.00");
	});
});
