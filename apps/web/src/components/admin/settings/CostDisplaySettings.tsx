import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { ReportIssueButton } from "@/components/report-issue-button";
import { InlineNotice } from "@/components/shared/inline-notice";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import type { CostCurrency } from "@/lib/agent-api";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import { formatUsageCost } from "@/lib/format-usage";
import { costDisplayQueryOptions, updateCostDisplay } from "@/lib/settings-api";

// The same bounds the migration's CHECK and settingssvc.UpdateCostDisplay
// enforce. Stated here so the admin is told before sending, never after: the
// one figure every member's spend column is built from must not change because
// of a stray keystroke.
const MIN_FACTOR = 0.1;
const MAX_FACTOR = 10;
const MIN_RATE = 0.01;
const MAX_RATE = 100000;

/** The sum the preview line converts — a mid-sized dialog, large enough that
 *  neither currency rounds away and small enough to read at a glance. */
const PREVIEW_COST_USD = 0.85;

/** Rounds like the backend does (see settingsdom.WorkspaceSettings.DisplayCost),
 *  so the preview cannot disagree with what the lists then show. */
function displayAmount(
	costUSD: number,
	currency: CostCurrency,
	factor: number,
	rate: number | null,
): number | null {
	if (currency === "RUB") {
		return rate == null ? null : Math.round(costUSD * rate * 10000) / 10000;
	}
	if (!Number.isFinite(factor)) return null;
	return Math.round(costUSD * factor * 10000) / 10000;
}

/** Admin control over what money looks like for everyone: the one display
 *  currency, the dollar markup and the ₽ per dollar purchase rate. Writes go to
 *  their own gated endpoint under settings.cost:write, not to branding (which
 *  is public), and the lists recompute from the stored numbers on every read. */
export function CostDisplaySettings() {
	const { t } = useTranslation("admin");
	const queryClient = useQueryClient();
	const query = useQuery(costDisplayQueryOptions);

	const [currency, setCurrency] = useState<CostCurrency>("USD");
	const [factor, setFactor] = useState("1");
	const [rate, setRate] = useState("");
	const [error, setError] = useState<string | null>(null);

	useEffect(() => {
		const d = query.data;
		if (!d) return;
		setCurrency(d.cost_currency);
		setFactor(String(d.cost_usd_factor));
		setRate(d.cost_rub_per_usd == null ? "" : String(d.cost_rub_per_usd));
	}, [query.data]);

	const saved = query.data;
	const factorNum = Number(factor);
	const rateNum = rate.trim() === "" ? null : Number(rate);

	// Local mirror of the server's rules, so the reason is on screen while the
	// admin is still typing rather than after a round trip.
	const factorProblem =
		factor.trim() === "" ||
		!Number.isFinite(factorNum) ||
		factorNum < MIN_FACTOR ||
		factorNum > MAX_FACTOR
			? t("settings.cost.errors.factorRange", {
					min: MIN_FACTOR,
					max: MAX_FACTOR,
				})
			: null;
	const rateProblem =
		rateNum != null &&
		(!Number.isFinite(rateNum) || rateNum < MIN_RATE || rateNum > MAX_RATE)
			? t("settings.cost.errors.rateRange", { min: MIN_RATE, max: MAX_RATE })
			: null;
	// Rubles without a rate would leave every member's spend column empty, so
	// the server refuses the pair and the form refuses to offer it.
	const rateMissing =
		currency === "RUB" && rateNum == null
			? t("settings.cost.errors.rateRequired")
			: null;
	const blocked = factorProblem ?? rateProblem ?? rateMissing;

	const dirty =
		saved != null &&
		(currency !== saved.cost_currency ||
			factorNum !== saved.cost_usd_factor ||
			rateNum !== (saved.cost_rub_per_usd ?? null));

	const mutation = useMutation({
		meta: { success: "updated", subject: "costDisplay" },
		mutationFn: () =>
			updateCostDisplay({
				cost_currency: currency,
				cost_usd_factor: factorNum,
				cost_rub_per_usd: rateNum,
			}),
		onSuccess: (next) => {
			queryClient.setQueryData(costDisplayQueryOptions.queryKey, next);
			setError(null);
		},
		onError: (err) =>
			setError(
				getApiErrorCode(err) === ApiErrorCode.BadRequest
					? t("settings.cost.errors.rejected")
					: t("settings.cost.errors.saveFailed"),
			),
	});

	if (query.isPending) {
		return <Skeleton className="h-64 w-full rounded-xl" />;
	}
	if (query.isError) {
		return (
			<div className="flex flex-col items-start gap-2">
				<InlineNotice tone="error">
					{t("settings.cost.errors.loadFailed")}
				</InlineNotice>
				<ReportIssueButton error={query.error} />
			</div>
		);
	}

	const preview = displayAmount(PREVIEW_COST_USD, currency, factorNum, rateNum);

	return (
		<div className="flex flex-col gap-6">
			<section className="rounded-xl border border-border/60 bg-card p-6">
				<h3 className="font-[Syne] text-base font-semibold">
					{t("settings.cost.title")}
				</h3>
				<p className="mt-0.5 mb-4 text-sm text-muted-foreground">
					{t("settings.cost.description")}
				</p>

				<p className="mb-2 text-sm font-medium">
					{t("settings.cost.currencyLabel")}
				</p>
				{/* Labelled by the line above it, the way the branding presets are:
				    a group role here would want a <fieldset>, which fights the card. */}
				<div className="flex gap-2">
					{(
						[
							["USD", t("settings.cost.usd")],
							["RUB", t("settings.cost.rub")],
						] as [CostCurrency, string][]
					).map(([value, label]) => (
						<Button
							key={value}
							size="sm"
							variant={currency === value ? "default" : "outline"}
							aria-pressed={currency === value}
							onClick={() => setCurrency(value)}
						>
							{label}
						</Button>
					))}
				</div>
			</section>

			<section className="flex flex-col gap-5 rounded-xl border border-border/60 bg-card p-6">
				<div>
					<Label htmlFor="cost-usd-factor" className="text-sm font-medium">
						{t("settings.cost.factorLabel")}
					</Label>
					<Input
						id="cost-usd-factor"
						type="number"
						className="mt-1.5 max-w-48"
						step="0.0001"
						min={MIN_FACTOR}
						max={MAX_FACTOR}
						value={factor}
						onChange={(e) => setFactor(e.target.value)}
					/>
					<p className="mt-1.5 text-xs text-muted-foreground">
						{t("settings.cost.factorHint")}
					</p>
				</div>
				<div>
					<Label htmlFor="cost-rub-per-usd" className="text-sm font-medium">
						{t("settings.cost.rateLabel")}
					</Label>
					<Input
						id="cost-rub-per-usd"
						type="number"
						className="mt-1.5 max-w-48"
						step="0.0001"
						min={MIN_RATE}
						max={MAX_RATE}
						placeholder="—"
						value={rate}
						onChange={(e) => setRate(e.target.value)}
					/>
					<p className="mt-1.5 text-xs text-muted-foreground">
						{t("settings.cost.rateHint")}
					</p>
				</div>

				<p className="text-sm">
					{t("settings.cost.preview", {
						usd: formatUsageCost(PREVIEW_COST_USD, "USD"),
						amount: preview != null ? formatUsageCost(preview, currency) : "—",
					})}
				</p>

				{saved?.updated_at ? (
					<p className="text-xs text-muted-foreground">
						{saved.updated_by_name
							? t("settings.cost.updated", {
									name: saved.updated_by_name,
									date: new Date(saved.updated_at).toLocaleString(),
								})
							: t("settings.cost.updatedNoName", {
									date: new Date(saved.updated_at).toLocaleString(),
								})}
					</p>
				) : null}
			</section>

			{blocked ? <InlineNotice tone="warning">{blocked}</InlineNotice> : null}
			{error ? <InlineNotice tone="error">{error}</InlineNotice> : null}

			<div className="flex items-center gap-2">
				<Button
					size="sm"
					disabled={!dirty || !!blocked || mutation.isPending}
					onClick={() => mutation.mutate()}
					className="gap-1.5"
				>
					{mutation.isPending ? (
						<Spinner aria-hidden="true" className="size-3.5" />
					) : null}
					{t("settings.general.save")}
				</Button>
			</div>
		</div>
	);
}
