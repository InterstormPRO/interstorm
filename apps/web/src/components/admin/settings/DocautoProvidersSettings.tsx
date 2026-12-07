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
import {
	Table,
	TableBody,
	TableCell,
	TableHead,
	TableHeader,
	TableRow,
} from "@/components/ui/table";
import {
	type DocautoExtractSource,
	type DocautoProviderSettings,
	type DocautoProviderSettingsInput,
	type DocautoProviderTestResult,
	type DocautoRecognitionTier,
	docautoProviderSettingsQueryOptions,
	testDocautoProviderSettings,
	updateDocautoProviderSettings,
} from "@/lib/docauto-api";

/** The sources the server accepts, in the order an admin reads them. */
const SOURCES: DocautoExtractSource[] = ["env", "meetings", "own"];
/** Recognition tiers, listed even when the server stops reporting one. */
const TIERS: DocautoRecognitionTier["name"][] = [
	"doc_worker",
	"ocr",
	"vision",
	"digital",
];

/** The stored fields that reach the form — the key itself never does. */
function sameRow(
	a: DocautoProviderSettings,
	b: DocautoProviderSettings | null,
): boolean {
	return (
		b !== null &&
		a.extract_source === b.extract_source &&
		a.extract_base_url === b.extract_base_url &&
		a.extract_model === b.extract_model &&
		a.has_api_key === b.has_api_key
	);
}

/**
 * Admin settings for the document block's providers.
 *
 * Reading a document is two independent layers: recognition turns a scan into
 * text, extraction turns text into field values. Only the second one is
 * configurable here — the first stays deployment-supplied, so this tab reports
 * its state and says which variable switches each tier on.
 *
 * Nothing here is fatal: with no extraction model the parse step still runs on
 * masks and rules, leaves the remaining fields empty and warns. That is why the
 * default source is `env` (whatever the deployment already set) rather than a
 * required field.
 *
 * The key is write-only, like the image provider's: the form learns only that
 * one is stored, and can clear it.
 */
export function DocautoProvidersSettings() {
	const { t } = useTranslation("admin");
	const queryClient = useQueryClient();
	const { data, isPending, isError, error } = useQuery(
		docautoProviderSettingsQueryOptions,
	);
	const [source, setSource] = useState<DocautoExtractSource>("env");
	const [baseUrl, setBaseUrl] = useState("");
	const [model, setModel] = useState("");
	const [apiKey, setApiKey] = useState("");
	const [clearKey, setClearKey] = useState(false);
	const [probe, setProbe] = useState<DocautoProviderTestResult | null>(null);
	const [saved, setSaved] = useState(false);
	// The row this form last wrote back. Writing it into the cache counts as new
	// data, and re-reading it would wipe the "Saved." note the save had every
	// right to leave behind. The cache hands back a structurally shared copy, so
	// the comparison is by value, not by reference.
	const savedRow = useRef<DocautoProviderSettings | null>(null);

	useEffect(() => {
		if (!data || sameRow(data, savedRow.current)) return;
		setSource(data.extract_source);
		setBaseUrl(data.extract_base_url);
		setModel(data.extract_model);
		setApiKey("");
		setClearKey(false);
		setSaved(false);
	}, [data]);

	// null keeps the stored key, "" clears it.
	const input = (): DocautoProviderSettingsInput => {
		const trimmed = apiKey.trim();
		return {
			extract_source: source,
			extract_base_url: baseUrl,
			extract_model: model,
			api_key: clearKey ? "" : trimmed === "" ? null : trimmed,
		};
	};

	const saveMutation = useMutation({
		mutationFn: () => updateDocautoProviderSettings(input()),
		onSuccess: (next) => {
			savedRow.current = next;
			queryClient.setQueryData(
				docautoProviderSettingsQueryOptions.queryKey,
				next,
			);
			// The server never returns a key, so the field is emptied on purpose:
			// what is stored now shows only through has_api_key.
			setApiKey("");
			setClearKey(false);
			setSaved(true);
			setProbe(null);
		},
	});
	const testMutation = useMutation({
		mutationFn: () => testDocautoProviderSettings(input()),
		onSuccess: (result) => {
			setProbe(result);
			setSaved(false);
		},
	});

	function touch() {
		setProbe(null);
		setSaved(false);
	}

	// A tier the server does not report yet is rendered as unconfigured rather
	// than dropped, so a new backend tier can never hide a row from the admin.
	const tiers = TIERS.map((name) => ({
		name,
		tier: data?.recognition.find((row) => row.name === name),
	}));

	return (
		<div className="space-y-6">
			<header>
				<h2 className="font-[Syne] text-base font-semibold">
					{t("settings.docauto.title")}
				</h2>
				<p className="mt-0.5 text-sm text-muted-foreground">
					{t("settings.docauto.description")}
				</p>
			</header>

			{isPending ? (
				<div className="flex items-center gap-2 text-sm text-muted-foreground">
					<Spinner />
					{t("settings.docauto.loading")}
				</div>
			) : isError ? (
				<InlineNotice tone="error">
					{error instanceof Error
						? error.message
						: t("settings.docauto.loadFailed")}
				</InlineNotice>
			) : (
				<>
					<section className="space-y-4 rounded-xl border border-border/60 bg-card p-6">
						<div>
							<h3 className="text-sm font-semibold">
								{t("settings.docauto.extraction.title")}
							</h3>
							<p className="mt-0.5 text-xs text-muted-foreground">
								{t("settings.docauto.extraction.hint")}
							</p>
						</div>

						<RadioGroup
							value={source}
							onValueChange={(next: DocautoExtractSource) => {
								setSource(next);
								touch();
							}}
							className="gap-2"
						>
							{SOURCES.map((value) => (
								// The radio's own hidden input takes the label's `for`, so the
								// whole row activates the choice without a click handler of our
								// own — and the keyboard path stays the group's.
								<label
									key={value}
									htmlFor={`docauto-source-${value}`}
									className="flex cursor-pointer items-start gap-2.5 rounded-lg border border-border/50 px-3 py-2.5 transition-colors hover:bg-muted/40"
								>
									<RadioGroupItem
										id={`docauto-source-${value}`}
										value={value}
										className="mt-0.5"
									/>
									<span className="min-w-0">
										<span className="block text-sm font-medium">
											{t(`settings.docauto.extraction.sources.${value}`)}
										</span>
										<span className="block text-xs text-muted-foreground">
											{t(`settings.docauto.extraction.sourceHints.${value}`)}
										</span>
									</span>
								</label>
							))}
						</RadioGroup>

						{source === "own" ? (
							<div className="flex max-w-xl flex-col gap-4">
								<div className="flex flex-col gap-1.5">
									<Label htmlFor="docauto-base-url">
										{t("settings.docauto.extraction.baseUrl")}
									</Label>
									<Input
										id="docauto-base-url"
										value={baseUrl}
										placeholder="https://api.openai.com/v1"
										onChange={(event) => {
											setBaseUrl(event.target.value);
											touch();
										}}
									/>
									<p className="text-xs text-muted-foreground">
										{t("settings.docauto.extraction.baseUrlHint")}
									</p>
								</div>
								<div className="flex flex-col gap-1.5">
									<Label htmlFor="docauto-model">
										{t("settings.docauto.extraction.model")}
									</Label>
									<Input
										id="docauto-model"
										value={model}
										placeholder="gpt-4o-mini"
										onChange={(event) => {
											setModel(event.target.value);
											touch();
										}}
									/>
									<p className="text-xs text-muted-foreground">
										{t("settings.docauto.extraction.modelHint")}
									</p>
								</div>
								<div className="flex flex-col gap-1.5">
									<Label htmlFor="docauto-api-key">
										{t("settings.docauto.extraction.apiKey")}
									</Label>
									<Input
										id="docauto-api-key"
										type="password"
										autoComplete="off"
										value={apiKey}
										disabled={clearKey}
										placeholder={
											data?.has_api_key
												? t("settings.docauto.extraction.apiKeySetPlaceholder")
												: t("settings.docauto.extraction.apiKeyPlaceholder")
										}
										onChange={(event) => {
											setApiKey(event.target.value);
											touch();
										}}
									/>
									{data?.has_api_key ? (
										<label
											htmlFor="docauto-clear-key"
											className="flex items-center gap-2 text-xs text-muted-foreground"
										>
											<Checkbox
												id="docauto-clear-key"
												checked={clearKey}
												onCheckedChange={(checked) => {
													setClearKey(checked === true);
													setApiKey("");
													touch();
												}}
											/>
											{t("settings.docauto.extraction.clearKey")}
										</label>
									) : null}
								</div>
							</div>
						) : null}

						{probe?.ok ? (
							<InlineNotice tone="info">
								{t("settings.docauto.testOk", { ms: probe.latency_ms })}
							</InlineNotice>
						) : null}
						{probe && !probe.ok ? (
							<InlineNotice tone="error">
								{t("settings.docauto.testFailed")}: {probe.detail}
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
								{t("settings.docauto.saved")}
							</InlineNotice>
						) : null}

						<div className="flex flex-wrap items-center gap-2">
							<Button
								size="sm"
								disabled={saveMutation.isPending}
								onClick={() => saveMutation.mutate()}
							>
								{saveMutation.isPending
									? t("settings.docauto.saving")
									: t("settings.docauto.save")}
							</Button>
							<Button
								size="sm"
								variant="outline"
								disabled={testMutation.isPending}
								onClick={() => testMutation.mutate()}
							>
								{testMutation.isPending ? <Spinner /> : null}
								{t("settings.docauto.test")}
							</Button>
						</div>
						<p className="text-xs text-muted-foreground">
							{t("settings.docauto.degradeNote")}
						</p>
					</section>

					<section className="space-y-4 rounded-xl border border-border/60 bg-card p-6">
						<div>
							<h3 className="text-sm font-semibold">
								{t("settings.docauto.recognition.title")}
							</h3>
							<p className="mt-0.5 text-xs text-muted-foreground">
								{t("settings.docauto.recognition.hint")}
							</p>
						</div>
						<div className="overflow-x-auto">
							<Table>
								<TableHeader>
									<TableRow>
										<TableHead>
											{t("settings.docauto.recognition.colTier")}
										</TableHead>
										<TableHead>
											{t("settings.docauto.recognition.colState")}
										</TableHead>
										<TableHead>
											{t("settings.docauto.recognition.colHow")}
										</TableHead>
									</TableRow>
								</TableHeader>
								<TableBody>
									{tiers.map(({ name, tier }) => {
										const configured = tier?.configured ?? false;
										return (
											<TableRow key={name}>
												<TableCell className="font-medium">
													{t(`settings.docauto.recognition.tiers.${name}`)}
												</TableCell>
												<TableCell>
													<Badge
														variant={configured ? "secondary" : "destructive"}
														className="font-normal"
													>
														{configured
															? t("settings.docauto.recognition.configured")
															: t("settings.docauto.recognition.notConfigured")}
													</Badge>
												</TableCell>
												<TableCell className="text-xs text-muted-foreground">
													<p>
														{t(`settings.docauto.recognition.notes.${name}`)}
													</p>
													{tier?.note ? (
														<p className="mt-0.5 font-mono text-[11px]">
															{tier.note}
														</p>
													) : null}
												</TableCell>
											</TableRow>
										);
									})}
								</TableBody>
							</Table>
						</div>
						<InlineNotice tone="info">
							{t("settings.docauto.recognition.digitalNote")}
						</InlineNotice>
					</section>
				</>
			)}
		</div>
	);
}
