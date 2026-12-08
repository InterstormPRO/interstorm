import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { InlineNotice } from "@/components/shared/inline-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import type {
	WebSearchProvider,
	WebSearchSettingsInput,
	WebSearchTestResult,
} from "@/lib/web-search-api";
import {
	testWebSearchSettings,
	updateWebSearchSettings,
	webSearchSettingsQueryOptions,
	webSearchSettingsToInput,
} from "@/lib/web-search-api";

/** The indexes the Yandex Search API sells, in the order an admin reads them. */
const YANDEX_INDEXES = ["ru", "tr", "world"] as const;

/** The fields that decide the row, so a save can be told from a re-read. */
function sameRow(a: WebSearchSettingsInput, b: WebSearchSettingsInput | null) {
	return (
		b !== null &&
		a.enabled === b.enabled &&
		a.provider === b.provider &&
		a.ddg_locale === b.ddg_locale &&
		a.searxng_base_url === b.searxng_base_url &&
		a.searxng_languages === b.searxng_languages &&
		a.yandex_index === b.yandex_index &&
		a.yandex_folder_id === b.yandex_folder_id &&
		a.search_per_minute === b.search_per_minute &&
		a.fetch_per_minute === b.fetch_per_minute &&
		a.save_per_day === b.save_per_day &&
		a.fallback_to_ddg === b.fallback_to_ddg &&
		// The key itself never comes back, so the flag is the only thing to
		// compare — and a freshly typed key is not a re-read of the stored row.
		(a.api_key === null || a.api_key === "")
	);
}

/**
 * Admin settings for the agents' web tools: which search engine the platform asks,
 * what it costs, and what the guards allow.
 *
 * One provider for the whole deployment, on purpose. The row decides where every
 * query every agent types is sent, which is why the page and its live probe sit
 * behind the same `settings.llm:write` privilege as the LLM catalog and the
 * document-automation provider — and why a SearXNG address is configured here and
 * never on an agent or a project: an administrator-supplied endpoint is the only
 * thing standing between this form and an SSRF pivot out of the API process.
 *
 * Access is on by default for every agent. Both switches are kill switches: the
 * global one here is for an air-gapped stand, the per-agent one is for a single
 * agent that must not browse. A refused call still answers, with a status saying
 * why, rather than hiding the tool.
 */
export function WebSearchSettings() {
	const { t } = useTranslation("admin");
	const queryClient = useQueryClient();
	const { data, isPending, isError, error } = useQuery(
		webSearchSettingsQueryOptions,
	);

	const [form, setForm] = useState<WebSearchSettingsInput | null>(null);
	const [apiKey, setApiKey] = useState("");
	const [clearKey, setClearKey] = useState(false);
	const [probe, setProbe] = useState<WebSearchTestResult | null>(null);
	const [saved, setSaved] = useState(false);
	// The row this form last wrote back. Writing it into the cache counts as new
	// data, and re-reading it would wipe the "Saved." note the save earned.
	const savedRow = useRef<WebSearchSettingsInput | null>(null);

	useEffect(() => {
		if (!data || sameRow(webSearchSettingsToInput(data), savedRow.current))
			return;
		setForm(webSearchSettingsToInput(data));
		setApiKey("");
		setClearKey(false);
		setSaved(false);
	}, [data]);

	// The server's registry is what the form renders: a provider's requirements and
	// its price come from the same list the validator uses, so the two cannot
	// drift. The stored row still decides which one is selected.
	const providers = data?.providers.length
		? data.providers
		: (
				[
					["ddg", "none", true, false],
					["searxng", "base_url", true, false],
					["yandex", "api_key", false, true],
				] as const
			).map(([name, requires, needs_locales, paid]) => ({
				name: name as WebSearchProvider,
				requires,
				needs_locales,
				paid,
			}));

	const current: WebSearchSettingsInput = form ?? {
		enabled: true,
		provider: "ddg",
		ddg_locale: "",
		searxng_base_url: "",
		searxng_languages: "",
		yandex_index: "ru",
		yandex_folder_id: "",
		api_key: null,
		search_per_minute: 12,
		fetch_per_minute: 12,
		save_per_day: 20,
		fallback_to_ddg: false,
	};
	const chosen = providers.find((p) => p.name === current.provider);

	/** null keeps the stored key, "" clears it, text replaces it. */
	const input = (): WebSearchSettingsInput => {
		const trimmed = apiKey.trim();
		return {
			...current,
			api_key: clearKey ? "" : trimmed === "" ? null : trimmed,
		};
	};

	function patch(next: Partial<WebSearchSettingsInput>) {
		setForm({ ...current, ...next });
		setProbe(null);
		setSaved(false);
	}

	const saveMutation = useMutation({
		mutationFn: () => updateWebSearchSettings(input()),
		onSuccess: (next) => {
			savedRow.current = webSearchSettingsToInput(next);
			queryClient.setQueryData(webSearchSettingsQueryOptions.queryKey, next);
			setForm(webSearchSettingsToInput(next));
			setApiKey("");
			setClearKey(false);
			setSaved(true);
			setProbe(null);
		},
	});
	const testMutation = useMutation({
		mutationFn: () => testWebSearchSettings(input()),
		onSuccess: (result) => {
			setProbe(result);
			setSaved(false);
		},
	});

	const limits = data?.limits;

	return (
		<div className="space-y-6">
			<header>
				<h2 className="font-[Syne] text-base font-semibold">
					{t("settings.webSearch.title")}
				</h2>
				<p className="mt-0.5 text-sm text-muted-foreground">
					{t("settings.webSearch.description")}
				</p>
			</header>

			{isPending ? (
				<div className="flex items-center gap-2 text-sm text-muted-foreground">
					<Spinner />
					{t("settings.webSearch.loading")}
				</div>
			) : isError ? (
				<InlineNotice tone="error">
					{error instanceof Error
						? error.message
						: t("settings.webSearch.loadFailed")}
				</InlineNotice>
			) : (
				<>
					{/* The global switch: off means every agent's web tools answer
					    "disabled", which is what an air-gapped stand needs. */}
					<section className="flex items-start justify-between gap-3 rounded-xl border border-border/60 bg-card p-6">
						<div className="min-w-0">
							<h3 className="text-sm font-semibold">
								{t("settings.webSearch.accessLabel")}
							</h3>
							<p className="mt-0.5 text-xs text-muted-foreground">
								{t("settings.webSearch.accessHint")}
							</p>
							{data && !data.enabled ? (
								<p className="mt-2 text-xs text-destructive">
									{t("settings.webSearch.accessOffWarning")}
								</p>
							) : null}
						</div>
						<Switch
							aria-label={t("settings.webSearch.accessLabel")}
							checked={current.enabled}
							onCheckedChange={(checked) =>
								patch({ enabled: checked === true })
							}
						/>
					</section>

					<section className="space-y-4 rounded-xl border border-border/60 bg-card p-6">
						<div>
							<h3 className="text-sm font-semibold">
								{t("settings.webSearch.providerTitle")}
							</h3>
							<p className="mt-0.5 text-xs text-muted-foreground">
								{t("settings.webSearch.providerHint")}
							</p>
						</div>

						<RadioGroup
							value={current.provider}
							onValueChange={(next: WebSearchProvider) =>
								patch({ provider: next })
							}
							className="gap-2"
						>
							{providers.map((provider) => (
								// The radio's hidden input takes the label's `for`, so the whole
								// row activates the choice and the keyboard path stays the group's.
								<label
									key={provider.name}
									htmlFor={`web-provider-${provider.name}`}
									className="flex cursor-pointer items-start gap-2.5 rounded-lg border border-border/50 px-3 py-2.5 transition-colors hover:bg-muted/40"
								>
									<RadioGroupItem
										id={`web-provider-${provider.name}`}
										value={provider.name}
										className="mt-0.5"
									/>
									<span className="min-w-0">
										<span className="flex flex-wrap items-center gap-2">
											<span className="block text-sm font-medium">
												{t(`settings.webSearch.providers.${provider.name}`)}
											</span>
											{provider.paid ? (
												<Badge variant="secondary" className="font-normal">
													{t("settings.webSearch.paidBadge")}
												</Badge>
											) : null}
										</span>
										<span className="block text-xs text-muted-foreground">
											{t(`settings.webSearch.providerHints.${provider.name}`)}
										</span>
									</span>
								</label>
							))}
						</RadioGroup>

						{current.provider === "ddg" ? (
							<div className="flex max-w-xl flex-col gap-1.5">
								<Label htmlFor="web-ddg-locale">
									{t("settings.webSearch.ddgLocale")}
								</Label>
								<Input
									id="web-ddg-locale"
									value={current.ddg_locale}
									placeholder="ru-ru"
									onChange={(event) =>
										patch({ ddg_locale: event.target.value })
									}
								/>
								<p className="text-xs text-muted-foreground">
									{t("settings.webSearch.ddgLocaleHint")}
								</p>
							</div>
						) : null}

						{current.provider === "searxng" ? (
							<div className="flex max-w-xl flex-col gap-4">
								<div className="flex flex-col gap-1.5">
									<Label htmlFor="web-searxng-base-url">
										{t("settings.webSearch.searxngBaseUrl")}
									</Label>
									<div className="flex items-center gap-2">
										<Input
											id="web-searxng-base-url"
											value={current.searxng_base_url}
											placeholder="http://searxng.corp:8080"
											onChange={(event) =>
												patch({ searxng_base_url: event.target.value })
											}
										/>
										{/* The same live probe, reachable from the field that most
										    often causes a failure: an address typed and never saved
										    is still tested, because the server builds its own
										    guarded client for the probe. */}
										<Button
											type="button"
											size="sm"
											variant="outline"
											disabled={testMutation.isPending}
											onClick={() => testMutation.mutate()}
										>
											{testMutation.isPending ? <Spinner /> : null}
											{t("settings.webSearch.testAddress")}
										</Button>
									</div>
									<p className="text-xs text-muted-foreground">
										{t("settings.webSearch.searxngBaseUrlHint")}
									</p>
								</div>
								<div className="flex flex-col gap-1.5">
									<Label htmlFor="web-searxng-languages">
										{t("settings.webSearch.searxngLanguages")}
									</Label>
									<Input
										id="web-searxng-languages"
										value={current.searxng_languages}
										placeholder="ru,en"
										onChange={(event) =>
											patch({ searxng_languages: event.target.value })
										}
									/>
									<p className="text-xs text-muted-foreground">
										{t("settings.webSearch.searxngLanguagesHint")}
									</p>
								</div>
							</div>
						) : null}

						{current.provider === "yandex" ? (
							<div className="flex max-w-xl flex-col gap-4">
								<div className="flex flex-col gap-1.5">
									<Label htmlFor="web-yandex-api-key">
										{t("settings.webSearch.yandexApiKey")}
									</Label>
									<Input
										id="web-yandex-api-key"
										type="password"
										autoComplete="off"
										value={apiKey}
										disabled={clearKey}
										placeholder={
											data?.has_api_key
												? t("settings.webSearch.yandexApiKeySetPlaceholder")
												: t("settings.webSearch.yandexApiKeyPlaceholder")
										}
										onChange={(event) => {
											setApiKey(event.target.value);
											setProbe(null);
											setSaved(false);
										}}
									/>
									<p className="text-xs text-muted-foreground">
										{data?.has_api_key
											? t("settings.webSearch.yandexApiKeyStoredHint")
											: t("settings.webSearch.yandexApiKeyHint")}
									</p>
									{data?.has_api_key ? (
										<label
											htmlFor="web-clear-key"
											className="flex items-center gap-2 text-xs text-muted-foreground"
										>
											<Checkbox
												id="web-clear-key"
												checked={clearKey}
												onCheckedChange={(checked) => {
													setClearKey(checked === true);
													setApiKey("");
													setProbe(null);
													setSaved(false);
												}}
											/>
											{t("settings.webSearch.yandexClearKey")}
										</label>
									) : null}
								</div>
								<div className="flex flex-col gap-1.5">
									<Label htmlFor="web-yandex-index">
										{t("settings.webSearch.yandexIndex")}
									</Label>
									<RadioGroup
										id="web-yandex-index"
										value={current.yandex_index}
										onValueChange={(next) => patch({ yandex_index: next })}
										className="flex flex-wrap gap-3"
									>
										{YANDEX_INDEXES.map((index) => (
											<label
												key={index}
												htmlFor={`web-yandex-index-${index}`}
												className="flex cursor-pointer items-center gap-2 text-sm"
											>
												<RadioGroupItem
													id={`web-yandex-index-${index}`}
													value={index}
												/>
												{t(`settings.webSearch.yandexIndexes.${index}`)}
											</label>
										))}
									</RadioGroup>
									<p className="text-xs text-muted-foreground">
										{t("settings.webSearch.yandexIndexHint")}
									</p>
								</div>
								<div className="flex flex-col gap-1.5">
									<Label htmlFor="web-yandex-folder">
										{t("settings.webSearch.yandexFolder")}
									</Label>
									<Input
										id="web-yandex-folder"
										value={current.yandex_folder_id}
										placeholder="1234567"
										onChange={(event) =>
											patch({ yandex_folder_id: event.target.value })
										}
									/>
									<p className="text-xs text-muted-foreground">
										{t("settings.webSearch.yandexFolderHint")}
									</p>
								</div>
							</div>
						) : null}

						{chosen?.paid ? (
							<InlineNotice tone="warning">
								{t("settings.webSearch.paidWarning", {
									provider: t(`settings.webSearch.providers.${chosen.name}`),
								})}
							</InlineNotice>
						) : null}
					</section>

					<section className="space-y-4 rounded-xl border border-border/60 bg-card p-6">
						<div>
							<h3 className="text-sm font-semibold">
								{t("settings.webSearch.budgetTitle")}
							</h3>
							<p className="mt-0.5 text-xs text-muted-foreground">
								{t("settings.webSearch.budgetHint")}
							</p>
						</div>
						<div className="grid gap-4 sm:grid-cols-3">
							<div className="flex flex-col gap-1.5">
								<Label htmlFor="web-search-per-minute">
									{t("settings.webSearch.searchPerMinute")}
								</Label>
								<Input
									id="web-search-per-minute"
									type="number"
									min={1}
									max={120}
									value={current.search_per_minute}
									onChange={(event) =>
										patch({
											search_per_minute: Number(event.target.value) || 1,
										})
									}
								/>
							</div>
							<div className="flex flex-col gap-1.5">
								<Label htmlFor="web-fetch-per-minute">
									{t("settings.webSearch.fetchPerMinute")}
								</Label>
								<Input
									id="web-fetch-per-minute"
									type="number"
									min={1}
									max={120}
									value={current.fetch_per_minute}
									onChange={(event) =>
										patch({
											fetch_per_minute: Number(event.target.value) || 1,
										})
									}
								/>
							</div>
							<div className="flex flex-col gap-1.5">
								<Label htmlFor="web-save-per-day">
									{t("settings.webSearch.savePerDay")}
								</Label>
								<Input
									id="web-save-per-day"
									type="number"
									min={0}
									max={200}
									value={current.save_per_day}
									onChange={(event) =>
										patch({
											save_per_day: Math.max(
												0,
												Number(event.target.value) || 0,
											),
										})
									}
								/>
							</div>
						</div>

						<label
							htmlFor="web-fallback-ddg"
							className="flex cursor-pointer items-start gap-2.5 rounded-lg border border-border/50 px-3 py-2.5"
						>
							<Checkbox
								id="web-fallback-ddg"
								checked={current.fallback_to_ddg}
								onCheckedChange={(checked) =>
									patch({ fallback_to_ddg: checked === true })
								}
							/>
							<span className="min-w-0">
								<span className="block text-sm font-medium">
									{t("settings.webSearch.fallback")}
								</span>
								<span className="block text-xs text-muted-foreground">
									{t("settings.webSearch.fallbackHint")}
								</span>
							</span>
						</label>

						{limits ? (
							<p className="text-xs text-muted-foreground">
								{t("settings.webSearch.fixedLimits", {
									results: limits.max_results,
									default: limits.default_results,
									fetch: limits.max_fetch_top,
									runes: limits.max_page_runes,
									cache: Math.round(limits.cache_ttl_seconds / 60),
								})}
							</p>
						) : null}

						{probe?.ok ? (
							<InlineNotice tone="info">
								{t("settings.webSearch.testOk", { ms: probe.latency_ms })}
								{probe.detail ? ` — ${probe.detail}` : ""}
							</InlineNotice>
						) : null}
						{probe && !probe.ok ? (
							<InlineNotice tone="error">
								{t("settings.webSearch.testFailed")} ({probe.status}):{" "}
								{probe.detail}
							</InlineNotice>
						) : null}
						{testMutation.error instanceof Error ? (
							<InlineNotice tone="error">
								{testMutation.error.message}
							</InlineNotice>
						) : null}
						{saveMutation.error instanceof Error ? (
							<InlineNotice tone="error">
								{saveMutation.error.message}
							</InlineNotice>
						) : null}
						{saved ? (
							<InlineNotice tone="info">
								{t("settings.webSearch.saved")}
							</InlineNotice>
						) : null}

						<div className="flex flex-wrap items-center gap-2">
							<Button
								size="sm"
								disabled={saveMutation.isPending}
								onClick={() => saveMutation.mutate()}
							>
								{saveMutation.isPending
									? t("settings.webSearch.saving")
									: t("settings.webSearch.save")}
							</Button>
							<Button
								size="sm"
								variant="outline"
								disabled={testMutation.isPending}
								onClick={() => testMutation.mutate()}
							>
								{testMutation.isPending ? <Spinner /> : null}
								{t("settings.webSearch.test")}
							</Button>
						</div>
						<p className="text-xs text-muted-foreground">
							{t("settings.webSearch.testNote")}
						</p>
					</section>
				</>
			)}
		</div>
	);
}
