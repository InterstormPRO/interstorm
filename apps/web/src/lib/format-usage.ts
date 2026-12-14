import i18n from "@/i18n";
import type { CostCurrency } from "@/lib/agent-api";

export function formatCompactTokens(count: number): string {
	return new Intl.NumberFormat(i18n.language, {
		notation: "compact",
		maximumFractionDigits: 1,
	}).format(count);
}

/**
 * Most per-conversation costs round cleanly to the minor unit, but a short chat
 * turn can cost a fraction of one — the default 2-decimal formatter would render
 * that as a misleading "$0.00" / "0,00 ₽" (money was spent, but shows as free),
 * so fall back to 4 decimals below one hundredth in either currency.
 *
 * The currency defaults to USD so the token counters that have no configured
 * display currency can keep calling this unchanged.
 */
export function formatUsageCost(
	amount: number,
	currency: CostCurrency = "USD",
): string {
	if (amount > 0 && amount < 0.01) {
		return new Intl.NumberFormat(i18n.language, {
			style: "currency",
			currency,
			minimumFractionDigits: 4,
			maximumFractionDigits: 4,
		}).format(amount);
	}
	return new Intl.NumberFormat(i18n.language, {
		style: "currency",
		currency,
	}).format(amount);
}
