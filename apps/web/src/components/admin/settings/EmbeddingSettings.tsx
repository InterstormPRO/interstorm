import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

import { InlineNotice } from "@/components/shared/inline-notice";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
	NativeSelect,
	NativeSelectOption,
} from "@/components/ui/native-select";
import { Spinner } from "@/components/ui/spinner";
import {
	type EmbeddingTestResult,
	embeddingSettingsQueryOptions,
	testEmbeddingSettings,
	updateEmbeddingSettings,
} from "@/lib/embedding-api";

/**
 * Admin settings for the embedding provider that vectorises the knowledge
 * base: provider/model pickers come from the catalog the API serves, the
 * dimension is derived server-side from the chosen model, and the key is
 * write-only (the form only ever learns whether one is stored).
 *
 * "Test connection" probes with the form's current values without saving them,
 * which is the point: an admin should be able to find out that the Ollama
 * address is wrong before persisting it.
 */
export function EmbeddingSettings() {
	const { t } = useTranslation("admin");
	const queryClient = useQueryClient();
	const { data, isPending, isError, error } = useQuery(
		embeddingSettingsQueryOptions,
	);

	const [provider, setProvider] = useState("");
	const [baseUrl, setBaseUrl] = useState("");
	const [model, setModel] = useState("");
	const [apiKey, setApiKey] = useState("");
	const [clearKey, setClearKey] = useState(false);
	const [probe, setProbe] = useState<EmbeddingTestResult | null>(null);
	const [saved, setSaved] = useState(false);

	// Re-seed the form whenever the server row changes (first load, save).
	useEffect(() => {
		if (!data) return;
		setProvider(data.provider);
		setBaseUrl(data.base_url);
		setModel(data.model);
		setApiKey("");
		setClearKey(false);
		setSaved(false);
	}, [data]);

	const providers = data?.providers ?? [];
	const selectedProvider = providers.find((p) => p.id === provider);
	const models = selectedProvider?.models ?? [];
	const selectedModel = models.find((m) => m.id === model);

	const keyInput = (): string | null => {
		if (clearKey) return "";
		const trimmed = apiKey.trim();
		return trimmed === "" ? null : trimmed;
	};

	const saveMutation = useMutation({
		mutationFn: () =>
			updateEmbeddingSettings({
				provider,
				base_url: baseUrl,
				model,
				api_key: keyInput(),
			}),
		onSuccess: (next) => {
			queryClient.setQueryData(embeddingSettingsQueryOptions.queryKey, next);
			setSaved(true);
			setProbe(null);
		},
	});

	const testMutation = useMutation({
		mutationFn: () =>
			testEmbeddingSettings({
				provider,
				base_url: baseUrl,
				model,
				api_key: keyInput(),
			}),
		onSuccess: (result) => {
			setProbe(result);
			setSaved(false);
		},
	});

	function onProviderChange(next: string) {
		setProvider(next);
		const nextProvider = providers.find((p) => p.id === next);
		if (!nextProvider) return;
		// Keep the model only if the new provider serves it; native has no
		// endpoint at all, hosted providers get their documented default.
		if (!nextProvider.models.some((m) => m.id === model)) {
			setModel(nextProvider.models[0]?.id ?? "");
		}
		setBaseUrl(nextProvider.default_base_url ?? "");
		setProbe(null);
		setSaved(false);
	}

	if (isPending) {
		return (
			<div className="flex items-center gap-2 rounded-xl border border-border/60 bg-card p-6 text-sm text-muted-foreground">
				<Spinner />
				{t("settings.embedding.loading")}
			</div>
		);
	}

	if (isError) {
		return (
			<div className="rounded-xl border border-border/60 bg-card p-6">
				<InlineNotice tone="error">
					{error instanceof Error
						? error.message
						: t("settings.embedding.loadFailed")}
				</InlineNotice>
			</div>
		);
	}

	return (
		<div className="rounded-xl border border-border/60 bg-card p-6">
			<div className="mb-4">
				<h3 className="font-[Syne] text-base font-semibold">
					{t("settings.embedding.title")}
				</h3>
				<p className="mt-0.5 text-sm text-muted-foreground">
					{t("settings.embedding.description")}
				</p>
			</div>

			<div className="flex max-w-xl flex-col gap-4">
				<div className="flex flex-col gap-1.5">
					<Label htmlFor="embedding-provider">
						{t("settings.embedding.provider")}
					</Label>
					<NativeSelect
						id="embedding-provider"
						value={provider}
						onChange={(e) => onProviderChange(e.target.value)}
					>
						{providers.map((p) => (
							<NativeSelectOption key={p.id} value={p.id}>
								{p.label}
							</NativeSelectOption>
						))}
					</NativeSelect>
				</div>

				<div className="flex flex-col gap-1.5">
					<Label htmlFor="embedding-model">
						{t("settings.embedding.model")}
					</Label>
					<NativeSelect
						id="embedding-model"
						value={model}
						onChange={(e) => {
							setModel(e.target.value);
							setProbe(null);
							setSaved(false);
						}}
					>
						{models.map((m) => (
							<NativeSelectOption key={m.id} value={m.id}>
								{m.label}
							</NativeSelectOption>
						))}
					</NativeSelect>
					{selectedModel ? (
						<p className="text-xs text-muted-foreground">
							{t("settings.embedding.dimension", {
								count: selectedModel.dimension,
							})}
						</p>
					) : null}
				</div>

				{selectedProvider?.base_url_required ? (
					<div className="flex flex-col gap-1.5">
						<Label htmlFor="embedding-base-url">
							{t("settings.embedding.baseUrl")}
						</Label>
						<Input
							id="embedding-base-url"
							value={baseUrl}
							placeholder={selectedProvider.default_base_url}
							onChange={(e) => {
								setBaseUrl(e.target.value);
								setProbe(null);
								setSaved(false);
							}}
						/>
						<p className="text-xs text-muted-foreground">
							{t("settings.embedding.baseUrlHint")}
						</p>
					</div>
				) : null}

				{selectedProvider?.api_key_required ? (
					<div className="flex flex-col gap-1.5">
						<Label htmlFor="embedding-api-key">
							{t("settings.embedding.apiKey")}
						</Label>
						<Input
							id="embedding-api-key"
							type="password"
							autoComplete="off"
							value={apiKey}
							disabled={clearKey}
							placeholder={
								data?.api_key_set
									? t("settings.embedding.apiKeySetPlaceholder")
									: t("settings.embedding.apiKeyPlaceholder")
							}
							onChange={(e) => {
								setApiKey(e.target.value);
								setProbe(null);
								setSaved(false);
							}}
						/>
						{data?.api_key_set ? (
							<label
								htmlFor="embedding-clear-key"
								className="flex items-center gap-2 text-xs text-muted-foreground"
							>
								<Checkbox
									id="embedding-clear-key"
									checked={clearKey}
									onCheckedChange={(checked) => {
										setClearKey(checked === true);
										setApiKey("");
										setProbe(null);
										setSaved(false);
									}}
								/>
								{t("settings.embedding.clearKey")}
							</label>
						) : null}
					</div>
				) : null}

				{provider === "native" ? (
					<InlineNotice tone="info">
						{t("settings.embedding.nativeNote")}
					</InlineNotice>
				) : null}

				{probe?.ok ? (
					<InlineNotice tone="info">
						{t("settings.embedding.testOk", {
							dimension: probe.dimension ?? 0,
							ms: probe.latency_ms ?? 0,
						})}
					</InlineNotice>
				) : null}
				{probe && !probe.ok ? (
					<InlineNotice tone="error">
						{t("settings.embedding.testFailed")}: {probe.error}
					</InlineNotice>
				) : null}
				{testMutation.isError ? (
					<InlineNotice tone="error">
						{testMutation.error instanceof Error
							? testMutation.error.message
							: t("settings.embedding.testFailed")}
					</InlineNotice>
				) : null}
				{saveMutation.isError ? (
					<InlineNotice tone="error">
						{saveMutation.error instanceof Error
							? saveMutation.error.message
							: t("settings.embedding.saveFailed")}
					</InlineNotice>
				) : null}
				{saved ? (
					<InlineNotice tone="info">
						{t("settings.embedding.saved")}
					</InlineNotice>
				) : null}

				<div className="flex flex-wrap items-center gap-2 pt-1">
					<Button
						size="sm"
						disabled={saveMutation.isPending}
						onClick={() => saveMutation.mutate()}
					>
						{saveMutation.isPending
							? t("settings.embedding.saving")
							: t("settings.embedding.save")}
					</Button>
					<Button
						size="sm"
						variant="outline"
						disabled={testMutation.isPending}
						onClick={() => testMutation.mutate()}
					>
						{testMutation.isPending ? <Spinner /> : null}
						{t("settings.embedding.test")}
					</Button>
				</div>
			</div>
		</div>
	);
}
