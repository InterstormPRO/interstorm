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
	type DocautoExtractSource,
	type DocautoProviderSettings,
	type DocautoProviderSettingsInput,
	type DocautoProviderTestResult,
	type DocautoRecognitionProbe,
	type DocautoTierSource,
	type DocautoTierState,
	docautoProviderSettingsQueryOptions,
	testDocautoProviderSettings,
	testDocautoRecognition,
	updateDocautoProviderSettings,
} from "@/lib/docauto-api";

/** The sources the server accepts for the extraction model, in reading order. */
const SOURCES: DocautoExtractSource[] = ["env", "meetings", "own"];

/**
 * One tier's fields as the form holds them. Everything is text, including the
 * numbers: a box the administrator has not typed in must not be mistaken for a
 * value they chose.
 */
interface TierForm {
	source: string;
	url: string;
	folderId: string;
	model: string;
	secret: string;
	clearSecret: boolean;
	timeout: string;
}

const BLANK_TIER: TierForm = {
	source: "env",
	url: "",
	folderId: "",
	model: "",
	secret: "",
	clearSecret: false,
	timeout: "",
};

interface GateForm {
	minAvg: string;
	maxShare: string;
	minWords: string;
}

const BLANK_GATE: GateForm = { minAvg: "", maxShare: "", minWords: "" };

type TierKey = "worker" | "ocr" | "vision";
/** Every source word the tiers use between them. Typed, because the radio labels are
 * built from it and a word no tier accepts would render as its own locale key. */
type TierSource = DocautoTierSource | "extraction";
/** A field is rendered only for a source that actually reads it. */
type FieldName = "url" | "folderId" | "model" | "secret";

interface TierSpec {
	/** The section in the API row and the locale path — both named for the tier. */
	key: TierKey;
	/** What the status list and the probe endpoint call the same tier. */
	probe: DocautoRecognitionProbe;
	sources: TierSource[];
	/**
	 * Fields one source reveals. A field a source does not read stays hidden: a box
	 * that looks filled in while being ignored is how a stale URL haunts a page for
	 * a year before anyone notices the runs go somewhere else.
	 */
	reveals: Record<string, FieldName[]>;
}

/** The three reading tiers, in the order a run tries them. */
const TIERS: TierSpec[] = [
	{
		key: "worker",
		probe: "doc_worker",
		sources: ["env", "own", "off"],
		reveals: { env: [], own: ["url", "secret"], off: [] },
	},
	{
		key: "ocr",
		probe: "ocr",
		sources: ["env", "own", "off"],
		reveals: { env: [], own: ["url", "folderId", "model", "secret"], off: [] },
	},
	{
		key: "vision",
		probe: "vision",
		sources: ["env", "extraction", "own", "off"],
		reveals: {
			env: [],
			extraction: ["model"],
			own: ["url", "model", "secret"],
			off: [],
		},
	},
];

/** Whether the row already holds this tier's secret. The secret itself never leaves
 * the server, so `*_set` is all the form has to work with. A row that has not loaded
 * stores nothing the form could keep. */
function secretStored(
	settings: DocautoProviderSettings | undefined,
	key: TierKey,
): boolean {
	if (!settings) return false;
	const rec = settings.recognition;
	if (key === "worker") return rec.worker.token_set;
	if (key === "ocr") return rec.ocr.api_key_set;
	return rec.vision.api_key_set;
}

/** The stored row as a tier's form. */
function tierForm(settings: DocautoProviderSettings, key: TierKey): TierForm {
	const rec = settings.recognition;
	if (key === "worker") {
		return {
			...BLANK_TIER,
			source: rec.worker.source,
			url: rec.worker.url,
			timeout: String(rec.worker.timeout_seconds),
		};
	}
	if (key === "ocr") {
		return {
			...BLANK_TIER,
			source: rec.ocr.source,
			url: rec.ocr.endpoint,
			folderId: rec.ocr.folder_id,
			model: rec.ocr.model,
			timeout: String(rec.ocr.timeout_seconds),
		};
	}
	return {
		...BLANK_TIER,
		source: rec.vision.source,
		url: rec.vision.base_url,
		model: rec.vision.model,
		timeout: String(rec.vision.timeout_seconds),
	};
}

/**
 * The stored fields that reach the form — the secrets themselves never do. Every
 * column the recognition section writes is compared, because the effect below uses
 * this to tell "the row I just saved came back" from "someone else changed it".
 */
function sameRow(
	a: DocautoProviderSettings,
	b: DocautoProviderSettings | null,
): boolean {
	if (b === null) return false;
	const x = a.recognition;
	const y = b.recognition;
	return (
		a.extract_source === b.extract_source &&
		a.extract_base_url === b.extract_base_url &&
		a.extract_model === b.extract_model &&
		a.has_api_key === b.has_api_key &&
		a.extract_timeout_seconds === b.extract_timeout_seconds &&
		x.worker.source === y.worker.source &&
		x.worker.url === y.worker.url &&
		x.worker.token_set === y.worker.token_set &&
		x.worker.timeout_seconds === y.worker.timeout_seconds &&
		x.ocr.source === y.ocr.source &&
		x.ocr.endpoint === y.ocr.endpoint &&
		x.ocr.folder_id === y.ocr.folder_id &&
		x.ocr.model === y.ocr.model &&
		x.ocr.api_key_set === y.ocr.api_key_set &&
		x.ocr.timeout_seconds === y.ocr.timeout_seconds &&
		x.vision.source === y.vision.source &&
		x.vision.base_url === y.vision.base_url &&
		x.vision.model === y.vision.model &&
		x.vision.api_key_set === y.vision.api_key_set &&
		x.vision.timeout_seconds === y.vision.timeout_seconds &&
		x.escalation.min_avg_confidence === y.escalation.min_avg_confidence &&
		x.escalation.max_low_confidence_share ===
			y.escalation.max_low_confidence_share &&
		x.escalation.min_word_count === y.escalation.min_word_count
	);
}

/** A blank box is 0, which is what the server reads as "the environment's value" for
 * a timeout and "this check is switched off" for a threshold. */
function numberOrZero(raw: string): number {
	const trimmed = raw.trim();
	if (trimmed === "") return 0;
	const parsed = Number(trimmed);
	return Number.isFinite(parsed) ? parsed : 0;
}

/** A secret follows the write-only rule: nothing typed keeps the stored one, "" (from
 * the clear checkbox) erases it. */
function secretPayload(secret: string, clear: boolean): string | null {
	if (clear) return "";
	const trimmed = secret.trim();
	return trimmed === "" ? null : trimmed;
}

/** The three text boxes a tier can show, named the way the form holds them. */
function fieldPatch(
	field: "url" | "folderId" | "model",
	value: string,
): Partial<TierForm> {
	if (field === "url") return { url: value };
	if (field === "folderId") return { folderId: value };
	return { model: value };
}

/**
 * Admin settings for the document block's providers.
 *
 * Reading a document is two layers: recognition turns a scan into text, extraction
 * turns text into field values. Both are configured here, because both decide where
 * a customer's document goes: the three reading tiers each get a source, their own
 * fields, a sealed secret and a probe, and the quality gate says when a cheap read
 * is bad enough to be worth paying for a better one.
 *
 * Nothing here is fatal: with no extraction model the parse step still runs on masks
 * and rules, leaves the remaining fields empty and warns; with every tier off, only a
 * file that carries its own text is readable, and the step says which tiers it
 * declined. That is why every tier defaults to `env` — an installation that never
 * opened this page keeps behaving exactly as it did.
 *
 * The secrets are write-only, like the image provider's: the form learns only that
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
	const [tiers, setTiers] = useState<Record<TierKey, TierForm>>({
		worker: BLANK_TIER,
		ocr: BLANK_TIER,
		vision: BLANK_TIER,
	});
	const [gate, setGate] = useState<GateForm>(BLANK_GATE);
	const [tierProbes, setTierProbes] = useState<
		Record<TierKey, DocautoProviderTestResult | null>
	>({ worker: null, ocr: null, vision: null });
	const [saved, setSaved] = useState(false);
	// The row this form last wrote back. Writing it into the cache counts as new
	// data, and re-reading it would wipe the "Saved." note the save had every right
	// to leave behind. The cache hands back a structurally shared copy, so the
	// comparison is by value, not by reference.
	const savedRow = useRef<DocautoProviderSettings | null>(null);

	useEffect(() => {
		if (!data || sameRow(data, savedRow.current)) return;
		setSource(data.extract_source);
		setBaseUrl(data.extract_base_url);
		setModel(data.extract_model);
		setApiKey("");
		setClearKey(false);
		setTiers({
			worker: tierForm(data, "worker"),
			ocr: tierForm(data, "ocr"),
			vision: tierForm(data, "vision"),
		});
		setGate({
			minAvg: String(data.recognition.escalation.min_avg_confidence),
			maxShare: String(data.recognition.escalation.max_low_confidence_share),
			minWords: String(data.recognition.escalation.min_word_count),
		});
		setTierProbes({ worker: null, ocr: null, vision: null });
		setSaved(false);
	}, [data]);

	// One PUT writes the one row, so both layers travel together: saving the worker
	// URL cannot undo the extraction model, and a field left out of a tier's form
	// keeps the stored value rather than erasing it.
	const input = (): DocautoProviderSettingsInput => {
		const trimmed = apiKey.trim();
		return {
			extract_source: source,
			extract_base_url: baseUrl,
			extract_model: model,
			api_key: clearKey ? "" : trimmed === "" ? null : trimmed,
			recognition: {
				worker: {
					source: tiers.worker.source as "env" | "own" | "off",
					url: tiers.worker.url,
					token: secretPayload(tiers.worker.secret, tiers.worker.clearSecret),
					timeout_seconds: numberOrZero(tiers.worker.timeout),
				},
				ocr: {
					source: tiers.ocr.source as "env" | "own" | "off",
					endpoint: tiers.ocr.url,
					folder_id: tiers.ocr.folderId,
					model: tiers.ocr.model,
					api_key: secretPayload(tiers.ocr.secret, tiers.ocr.clearSecret),
					timeout_seconds: numberOrZero(tiers.ocr.timeout),
				},
				vision: {
					source: tiers.vision.source as "env" | "own" | "off" | "extraction",
					base_url: tiers.vision.url,
					model: tiers.vision.model,
					api_key: secretPayload(tiers.vision.secret, tiers.vision.clearSecret),
					timeout_seconds: numberOrZero(tiers.vision.timeout),
				},
				escalation: {
					min_avg_confidence: numberOrZero(gate.minAvg),
					max_low_confidence_share: numberOrZero(gate.maxShare),
					min_word_count: numberOrZero(gate.minWords),
				},
			},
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
			// The server never returns a key, so the fields are emptied on purpose:
			// what is stored now shows only through the *_set flags.
			setApiKey("");
			setClearKey(false);
			setTiers((prev) => ({
				worker: { ...prev.worker, secret: "", clearSecret: false },
				ocr: { ...prev.ocr, secret: "", clearSecret: false },
				vision: { ...prev.vision, secret: "", clearSecret: false },
			}));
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
	// The tier probes answer about the screen, not about the row: an administrator
	// presses "Test" while typing, and a probe of the previously saved URL would
	// approve the address they are trying to replace.
	const probeTierMutation = useMutation({
		mutationFn: (key: TierKey) =>
			testDocautoRecognition(
				TIERS.find((spec) => spec.key === key)?.probe ?? "ocr",
				input(),
			),
		onSuccess: (result, key) => {
			setTierProbes((prev) => ({ ...prev, [key]: result }));
			setSaved(false);
		},
	});

	function touch() {
		setProbe(null);
		setSaved(false);
	}

	/** Any edit to a tier retires its last probe answer: a green result next to an
	 * endpoint that has changed since is worse than no result. */
	function patchTier(key: TierKey, patch: Partial<TierForm>) {
		setTiers((prev) => ({ ...prev, [key]: { ...prev[key], ...patch } }));
		setTierProbes((prev) => ({ ...prev, [key]: null }));
		setSaved(false);
	}

	function patchGate(patch: Partial<GateForm>) {
		setGate((prev) => ({ ...prev, ...patch }));
		setSaved(false);
	}

	/** One box of a tier's own-provider block. The labels are per tier because an
	 * "Endpoint" and a "Base URL" are different fields, and one word for both would
	 * leave an administrator guessing which box a run actually reads. */
	function tierField(
		spec: TierSpec,
		field: FieldName,
		form: TierForm,
		stored: boolean,
	) {
		const id = `docauto-${spec.key}-${field}`;
		if (field === "secret") {
			return (
				<div key={field} className="flex flex-col gap-1.5">
					<Label htmlFor={id}>
						{t(`settings.docauto.recognition.${spec.key}.secret`)}
					</Label>
					<Input
						id={id}
						type="password"
						autoComplete="off"
						value={form.secret}
						disabled={form.clearSecret}
						placeholder={
							stored
								? t("settings.docauto.recognition.secretSetPlaceholder")
								: t("settings.docauto.recognition.secretPlaceholder")
						}
						onChange={(event) =>
							patchTier(spec.key, { secret: event.target.value })
						}
					/>
					{stored ? (
						<label
							htmlFor={`${id}-clear`}
							className="flex items-center gap-2 text-xs text-muted-foreground"
						>
							<Checkbox
								id={`${id}-clear`}
								checked={form.clearSecret}
								onCheckedChange={(checked) =>
									patchTier(spec.key, {
										secret: "",
										clearSecret: checked === true,
									})
								}
							/>
							{t(`settings.docauto.recognition.${spec.key}.clearSecret`)}
						</label>
					) : null}
				</div>
			);
		}
		// The words of a box are the one place the key is built from two variables,
		// because a tier does not own every box (the worker has no model, the vision
		// tier no folder). Which pairs exist is spelled out by `reveals` above and
		// pinned by the component's tests, which read these labels by name.
		return (
			<div key={field} className="flex flex-col gap-1.5">
				<Label htmlFor={id}>
					{t(`settings.docauto.recognition.${spec.key}.${field}` as never)}
				</Label>
				<Input
					id={id}
					value={form[field]}
					onChange={(event) =>
						patchTier(spec.key, fieldPatch(field, event.target.value))
					}
				/>
				<p className="text-xs text-muted-foreground">
					{t(`settings.docauto.recognition.${spec.key}.${field}Hint` as never)}
				</p>
			</div>
		);
	}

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
						<p className="text-xs text-muted-foreground">
							{t("settings.docauto.degradeNote")}
						</p>
						<div className="flex flex-wrap items-center gap-2">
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

						{TIERS.map((spec) => {
							const form = tiers[spec.key];
							// A tier the server stopped reporting reads as "needs a value" rather
							// than ready: hiding a row would hide the one problem an
							// administrator came here to fix.
							const status = (data?.recognition.tiers ?? []).find(
								(row) => row.name === spec.probe,
							);
							const state: DocautoTierState = status?.state ?? "incomplete";
							const result = tierProbes[spec.key];
							const revealed = spec.reveals[form.source] ?? [];
							return (
								// A named group, so it is clear which tier a URL, a key or a probe
								// answer belongs to — for a screen reader and for the test alike.
								<fieldset
									key={spec.key}
									className="space-y-4 rounded-xl border border-border/50 p-4"
								>
									<legend className="sr-only">
										{t(`settings.docauto.recognition.${spec.key}.title`)}
									</legend>
									<div className="flex flex-wrap items-start justify-between gap-2">
										<div>
											<h4 className="text-sm font-medium">
												{t(`settings.docauto.recognition.${spec.key}.title`)}
											</h4>
											<p className="mt-0.5 text-xs text-muted-foreground">
												{t(`settings.docauto.recognition.${spec.key}.hint`)}
											</p>
										</div>
										{/* The badge describes the saved row, not the typing in progress:
										    what the next run will do is what the row says. */}
										<span className="flex shrink-0 flex-wrap items-center gap-2">
											<Badge
												variant={
													state === "ready" ? "secondary" : "destructive"
												}
												className="font-normal"
											>
												{t(`settings.docauto.recognition.state.${state}`)}
											</Badge>
											{status?.note ? (
												<span className="font-mono text-[11px] text-muted-foreground">
													{status.note}
												</span>
											) : null}
										</span>
									</div>

									<RadioGroup
										value={form.source}
										onValueChange={(next: string) =>
											patchTier(spec.key, { source: next })
										}
										className="gap-2"
									>
										{spec.sources.map((value) => (
											<label
												key={value}
												htmlFor={`docauto-${spec.key}-source-${value}`}
												className="flex cursor-pointer items-start gap-2.5 rounded-lg border border-border/50 px-3 py-2.5 transition-colors hover:bg-muted/40"
											>
												<RadioGroupItem
													id={`docauto-${spec.key}-source-${value}`}
													value={value}
													className="mt-0.5"
												/>
												<span className="min-w-0">
													<span className="block text-sm font-medium">
														{t(`settings.docauto.recognition.sources.${value}`)}
													</span>
													<span className="block text-xs text-muted-foreground">
														{t(
															`settings.docauto.recognition.sourceHints.${value}`,
														)}
													</span>
												</span>
											</label>
										))}
									</RadioGroup>

									{form.source === "off" ? (
										<InlineNotice tone="info">
											{t("settings.docauto.recognition.offNote")}
										</InlineNotice>
									) : null}

									{form.source !== "off" ? (
										<div className="flex max-w-xl flex-col gap-4">
											{revealed.map((field) =>
												tierField(
													spec,
													field,
													form,
													secretStored(data, spec.key),
												),
											)}
											{spec.key === "vision" && form.source === "extraction" ? (
												<p className="text-xs text-muted-foreground">
													{t(
														"settings.docauto.recognition.vision.borrowedNote",
													)}
												</p>
											) : null}
											<div className="flex flex-col gap-1.5">
												<Label htmlFor={`docauto-${spec.key}-timeout`}>
													{t("settings.docauto.recognition.timeout")}
												</Label>
												<Input
													id={`docauto-${spec.key}-timeout`}
													type="number"
													inputMode="numeric"
													min={0}
													max={3600}
													step={1}
													className="w-32"
													value={form.timeout}
													onChange={(event) =>
														patchTier(spec.key, {
															timeout: event.target.value,
														})
													}
												/>
												<p className="text-xs text-muted-foreground">
													{t("settings.docauto.recognition.timeoutHint")}
												</p>
											</div>
										</div>
									) : null}

									{result?.ok ? (
										<InlineNotice tone="info">
											{t("settings.docauto.recognition.probeOk", {
												ms: result.latency_ms,
											})}{" "}
											{result.detail}
										</InlineNotice>
									) : null}
									{result && !result.ok ? (
										<InlineNotice tone="error">
											{t("settings.docauto.recognition.probeFailed")}{" "}
											{result.detail}
										</InlineNotice>
									) : null}
									{probeTierMutation.error instanceof Error &&
									probeTierMutation.variables === spec.key ? (
										<InlineNotice tone="error">
											{probeTierMutation.error.message}
										</InlineNotice>
									) : null}

									<div className="flex flex-wrap items-center gap-2">
										{/* Only a tier that is switched off has nothing to answer: pinging a
										    container the administrator just declined would say "works" about a
										    tier no run is allowed to use. */}
										<Button
											size="sm"
											variant="outline"
											disabled={
												probeTierMutation.isPending || form.source === "off"
											}
											onClick={() => probeTierMutation.mutate(spec.key)}
										>
											{probeTierMutation.isPending &&
											probeTierMutation.variables === spec.key ? (
												<Spinner />
											) : null}
											{t(`settings.docauto.recognition.${spec.key}.test`)}
										</Button>
									</div>
								</fieldset>
							);
						})}

						<div className="rounded-xl border border-dashed border-border/60 p-4">
							<h4 className="text-sm font-medium">
								{t("settings.docauto.recognition.digital.title")}
							</h4>
							<p className="mt-0.5 text-xs text-muted-foreground">
								{t("settings.docauto.recognition.digital.hint")}
							</p>
						</div>
					</section>

					<section className="space-y-4 rounded-xl border border-border/60 bg-card p-6">
						<div>
							<h3 className="text-sm font-semibold">
								{t("settings.docauto.recognition.escalation.title")}
							</h3>
							<p className="mt-0.5 text-xs text-muted-foreground">
								{t("settings.docauto.recognition.escalation.hint")}
							</p>
						</div>
						<div className="grid max-w-3xl gap-4 sm:grid-cols-3">
							<div className="flex flex-col gap-1.5">
								<Label htmlFor="docauto-min-avg">
									{t("settings.docauto.recognition.escalation.minAvg")}
								</Label>
								<Input
									id="docauto-min-avg"
									type="number"
									min={0}
									max={1}
									step="0.01"
									value={gate.minAvg}
									onChange={(event) =>
										patchGate({ minAvg: event.target.value })
									}
								/>
								<p className="text-xs text-muted-foreground">
									{t("settings.docauto.recognition.escalation.minAvgHint")}
								</p>
							</div>
							<div className="flex flex-col gap-1.5">
								<Label htmlFor="docauto-max-share">
									{t("settings.docauto.recognition.escalation.maxShare")}
								</Label>
								<Input
									id="docauto-max-share"
									type="number"
									min={0}
									max={1}
									step="0.01"
									value={gate.maxShare}
									onChange={(event) =>
										patchGate({ maxShare: event.target.value })
									}
								/>
								<p className="text-xs text-muted-foreground">
									{t("settings.docauto.recognition.escalation.maxShareHint")}
								</p>
							</div>
							<div className="flex flex-col gap-1.5">
								<Label htmlFor="docauto-min-words">
									{t("settings.docauto.recognition.escalation.minWords")}
								</Label>
								<Input
									id="docauto-min-words"
									type="number"
									inputMode="numeric"
									min={0}
									max={1000}
									step={1}
									value={gate.minWords}
									onChange={(event) =>
										patchGate({ minWords: event.target.value })
									}
								/>
								<p className="text-xs text-muted-foreground">
									{t("settings.docauto.recognition.escalation.minWordsHint")}
								</p>
							</div>
						</div>
						<p className="text-xs text-muted-foreground">
							{t("settings.docauto.recognition.escalation.budget")}
						</p>
						<p className="text-xs text-muted-foreground">
							{t("settings.docauto.recognition.escalation.coverageNote")}
						</p>
					</section>

					{/* One row, one write: the button sits after both layers so it cannot be read
					    as saving only the section it follows. */}
					<section className="flex flex-wrap items-center gap-3">
						<Button
							size="sm"
							disabled={saveMutation.isPending}
							onClick={() => saveMutation.mutate()}
						>
							{saveMutation.isPending
								? t("settings.docauto.saving")
								: t("settings.docauto.save")}
						</Button>
						{saved ? (
							<InlineNotice tone="info">
								{t("settings.docauto.saved")}
							</InlineNotice>
						) : null}
						{saveMutation.error instanceof Error ? (
							<InlineNotice tone="error">
								{saveMutation.error.message}
							</InlineNotice>
						) : null}
					</section>
				</>
			)}
		</div>
	);
}
