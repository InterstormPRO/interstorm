import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Plus, Search, X } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";

import { InlineNotice } from "@/components/shared/inline-notice";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { llmModelsQueryOptions } from "@/lib/agent-api";
import {
	type LLMCatalogProvider,
	llmCatalogQueryOptions,
	type UpdateLLMCatalogInput,
	updateLLMCatalog,
} from "@/lib/llm-catalog-api";
import { cn } from "@/lib/utils";

const MAX_MODEL_ID_BYTES = 200;
const MAX_MODELS_PER_PROVIDER = 500;

function cloneProviders(providers: LLMCatalogProvider[]): LLMCatalogProvider[] {
	return providers.map((provider) => ({
		...provider,
		models: [...provider.models],
		default_models: [...provider.default_models],
	}));
}

/** Only changed model lists are overrides; omitting a provider restores its defaults. */
function buildInput(providers: LLMCatalogProvider[]): UpdateLLMCatalogInput {
	const modelOverrides: Record<string, string[]> = {};
	for (const provider of providers) {
		if (
			JSON.stringify(provider.models) !==
			JSON.stringify(provider.default_models)
		) {
			modelOverrides[provider.key] = [...provider.models];
		}
	}
	return {
		disabled_providers: providers
			.filter((provider) => !provider.enabled)
			.map((provider) => provider.key),
		model_overrides: modelOverrides,
	};
}

/** Superadmin editor for the providers and models offered to new agent configurations. */
export function LLMCatalogSettings() {
	const { t } = useTranslation("admin");
	const queryClient = useQueryClient();
	const { data, isPending, isError } = useQuery(llmCatalogQueryOptions);
	const [providers, setProviders] = useState<LLMCatalogProvider[]>([]);
	const [selectedKey, setSelectedKey] = useState("");
	const [search, setSearch] = useState("");
	const [newModel, setNewModel] = useState("");
	const [modelError, setModelError] = useState("");

	useEffect(() => {
		if (!data) return;
		setProviders(cloneProviders(data.providers));
		setSelectedKey((current) =>
			data.providers.some((provider) => provider.key === current)
				? current
				: (data.providers[0]?.key ?? ""),
		);
		setNewModel("");
		setModelError("");
	}, [data]);

	const input = useMemo(() => buildInput(providers), [providers]);
	const dirty = useMemo(
		() =>
			data !== undefined &&
			JSON.stringify(input) !== JSON.stringify(buildInput(data.providers)),
		[data, input],
	);
	const enabledProviders = providers.filter((provider) => provider.enabled);
	const providerWithoutModels = enabledProviders.find(
		(provider) => provider.models.length === 0,
	);
	const valid = enabledProviders.length > 0 && !providerWithoutModels;

	const saveMutation = useMutation({
		mutationFn: () => updateLLMCatalog(input),
		onSuccess: (saved) => {
			setProviders(cloneProviders(saved.providers));
			queryClient.setQueryData(llmCatalogQueryOptions.queryKey, saved);
			void queryClient.invalidateQueries({
				queryKey: llmCatalogQueryOptions.queryKey,
			});
			void queryClient.invalidateQueries({
				queryKey: llmModelsQueryOptions.queryKey,
			});
		},
	});

	function editProviders(
		update: (current: LLMCatalogProvider[]) => LLMCatalogProvider[],
	) {
		saveMutation.reset();
		setModelError("");
		setProviders(update);
	}

	function toggleProvider(key: string, enabled: boolean) {
		editProviders((current) =>
			current.map((provider) =>
				provider.key === key ? { ...provider, enabled } : provider,
			),
		);
	}

	function removeModel(key: string, model: string) {
		editProviders((current) =>
			current.map((provider) =>
				provider.key === key
					? {
							...provider,
							models: provider.models.filter((item) => item !== model),
						}
					: provider,
			),
		);
	}

	function addModel() {
		if (!selectedProvider) return;
		const model = newModel.trim();
		if (!model || new TextEncoder().encode(model).length > MAX_MODEL_ID_BYTES) {
			setModelError(t("settings.llm.invalidModel"));
			return;
		}
		if (selectedProvider.models.includes(model)) {
			setModelError(t("settings.llm.duplicateModel"));
			return;
		}
		if (selectedProvider.models.length >= MAX_MODELS_PER_PROVIDER) {
			setModelError(t("settings.llm.tooManyModels"));
			return;
		}
		editProviders((current) =>
			current.map((provider) =>
				provider.key === selectedProvider.key
					? { ...provider, models: [...provider.models, model] }
					: provider,
			),
		);
		setNewModel("");
	}

	function discard() {
		if (!data) return;
		saveMutation.reset();
		setProviders(cloneProviders(data.providers));
		setNewModel("");
		setModelError("");
	}

	function resetDefaults() {
		saveMutation.reset();
		setProviders((current) =>
			current.map((provider) => ({
				...provider,
				enabled: true,
				models: [...provider.default_models],
			})),
		);
		setNewModel("");
		setModelError("");
	}

	const normalizedSearch = search.trim().toLowerCase();
	const filteredProviders = providers.filter(
		(provider) =>
			provider.key.toLowerCase().includes(normalizedSearch) ||
			provider.base_url.toLowerCase().includes(normalizedSearch),
	);
	const selectedProvider = providers.find(
		(provider) => provider.key === selectedKey,
	);

	if (isPending) {
		return (
			<div className="flex items-center gap-2 rounded-xl border border-border/60 bg-card p-6 text-sm text-muted-foreground">
				<Spinner />
				{t("settings.llm.loading")}
			</div>
		);
	}

	if (isError || !data) {
		return (
			<div className="rounded-xl border border-border/60 bg-card p-6">
				<InlineNotice tone="error">{t("settings.llm.loadFailed")}</InlineNotice>
			</div>
		);
	}

	return (
		<div className="rounded-xl border border-border/60 bg-card p-4 sm:p-6">
			<div className="mb-4">
				<h3 className="font-[Syne] text-base font-semibold">
					{t("settings.llm.title")}
				</h3>
				<p className="mt-0.5 text-sm text-muted-foreground">
					{t("settings.llm.description")}
				</p>
			</div>

			<InlineNotice tone="info" className="mb-4">
				{t("settings.llm.existingAgentsNotice")}
			</InlineNotice>

			<div className="mb-4 flex flex-wrap items-center justify-between gap-2">
				<div className="relative min-w-60 flex-1 sm:max-w-sm">
					<Search
						aria-hidden="true"
						className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground"
					/>
					<Input
						aria-label={t("settings.llm.searchPlaceholder")}
						placeholder={t("settings.llm.searchPlaceholder")}
						value={search}
						onChange={(event) => setSearch(event.target.value)}
						className="pl-9"
					/>
				</div>
				<Button
					type="button"
					variant="outline"
					size="sm"
					disabled={saveMutation.isPending}
					onClick={resetDefaults}
				>
					{t("settings.llm.resetDefaults")}
				</Button>
			</div>

			{dirty && !valid ? (
				<InlineNotice tone="warning" className="mb-4">
					{enabledProviders.length === 0
						? t("settings.llm.needProvider")
						: t("settings.llm.needModel")}
				</InlineNotice>
			) : null}
			{saveMutation.isError ? (
				<InlineNotice tone="error" className="mb-4">
					{t("settings.llm.saveFailed")}
				</InlineNotice>
			) : null}
			{saveMutation.isSuccess && !dirty ? (
				<InlineNotice tone="info" className="mb-4">
					{t("settings.llm.saved")}
				</InlineNotice>
			) : null}

			<div className="grid gap-4 md:grid-cols-[minmax(13rem,18rem)_minmax(0,1fr)]">
				<section
					aria-label={t("settings.llm.providersLabel")}
					className="max-h-[32rem] overflow-y-auto rounded-lg border border-border/60"
				>
					{filteredProviders.length === 0 ? (
						<p className="px-4 py-6 text-center text-sm text-muted-foreground">
							{t("settings.llm.noProviders")}
						</p>
					) : (
						<ul className="divide-y divide-border/60">
							{filteredProviders.map((provider) => (
								<li key={provider.key}>
									<button
										type="button"
										aria-label={provider.key}
										aria-pressed={provider.key === selectedKey}
										onClick={() => {
											setSelectedKey(provider.key);
											setNewModel("");
											setModelError("");
										}}
										className={cn(
											"flex w-full flex-col gap-1 px-4 py-3 text-left transition-colors hover:bg-muted/40",
											provider.key === selectedKey && "bg-muted/50",
										)}
									>
										<span className="flex w-full items-center justify-between gap-2">
											<span className="truncate font-mono text-sm font-medium">
												{provider.key}
											</span>
											<span
												className={cn(
													"shrink-0 text-xs",
													provider.enabled
														? "text-success"
														: "text-muted-foreground",
												)}
											>
												{provider.enabled
													? t("settings.llm.enabled")
													: t("settings.llm.disabled")}
											</span>
										</span>
										<span className="text-xs text-muted-foreground">
											{t("settings.llm.modelCount", {
												count: provider.models.length,
											})}
										</span>
									</button>
								</li>
							))}
						</ul>
					)}
				</section>

				{selectedProvider ? (
					<section className="min-w-0 rounded-lg border border-border/60 p-4">
						<div className="mb-4 flex items-start justify-between gap-4">
							<div className="min-w-0">
								<h4 className="break-all font-mono text-sm font-semibold">
									{selectedProvider.key}
								</h4>
								<p className="mt-0.5 text-xs text-muted-foreground">
									{t("settings.llm.baseUrlHint")}
								</p>
							</div>
							<div className="flex shrink-0 items-center gap-2">
								<Label htmlFor={`llm-provider-${selectedProvider.key}`}>
									{t("settings.llm.availability")}
								</Label>
								<Switch
									id={`llm-provider-${selectedProvider.key}`}
									render={<button type="button" />}
									nativeButton
									checked={selectedProvider.enabled}
									aria-label={t(
										selectedProvider.enabled
											? "settings.llm.disableProvider"
											: "settings.llm.enableProvider",
										{ name: selectedProvider.key },
									)}
									onCheckedChange={(checked) =>
										toggleProvider(selectedProvider.key, checked)
									}
								/>
							</div>
						</div>

						<div className="mb-5 space-y-1.5">
							<Label htmlFor={`llm-base-url-${selectedProvider.key}`}>
								{t("settings.llm.baseUrl")}
							</Label>
							<Input
								id={`llm-base-url-${selectedProvider.key}`}
								readOnly
								value={selectedProvider.base_url}
								className="font-mono text-xs"
							/>
						</div>

						<div className="mb-2 flex items-center justify-between gap-2">
							<Label>{t("settings.llm.models")}</Label>
							<span className="text-xs text-muted-foreground">
								{t("settings.llm.modelCount", {
									count: selectedProvider.models.length,
								})}
							</span>
						</div>
						<p className="mb-3 text-xs text-muted-foreground">
							{t("settings.llm.modelsHint")}
						</p>

						<form
							className="mb-3 flex gap-2"
							onSubmit={(event) => {
								event.preventDefault();
								addModel();
							}}
						>
							<Input
								aria-label={t("settings.llm.modelPlaceholder")}
								placeholder={t("settings.llm.modelPlaceholder")}
								value={newModel}
								maxLength={MAX_MODEL_ID_BYTES}
								onChange={(event) => {
									setNewModel(event.target.value);
									setModelError("");
								}}
								className="font-mono text-xs"
							/>
							<Button type="submit" size="sm" className="shrink-0 gap-1.5">
								<Plus className="size-3.5" />
								{t("settings.llm.addModel")}
							</Button>
						</form>
						{modelError ? (
							<p role="alert" className="mb-3 text-xs text-destructive">
								{modelError}
							</p>
						) : null}

						{selectedProvider.models.length === 0 ? (
							<p className="rounded-lg border border-dashed border-border/60 px-4 py-6 text-center text-sm text-muted-foreground">
								{t("settings.llm.noModels")}
							</p>
						) : (
							<ul className="max-h-80 divide-y divide-border/60 overflow-y-auto rounded-lg border border-border/60">
								{selectedProvider.models.map((model) => (
									<li key={model} className="flex items-center gap-2 px-3 py-2">
										<code className="min-w-0 flex-1 break-all text-xs">
											{model}
										</code>
										<Button
											type="button"
											variant="ghost"
											size="icon"
											aria-label={t("settings.llm.removeModel", {
												name: model,
											})}
											onClick={() => removeModel(selectedProvider.key, model)}
										>
											<X className="size-3.5" />
										</Button>
									</li>
								))}
							</ul>
						)}
					</section>
				) : null}
			</div>

			<div className="mt-5 flex flex-wrap items-center justify-between gap-3 border-t border-border/60 pt-4">
				<p
					role="status"
					className={cn(
						"text-xs text-muted-foreground",
						dirty && "text-warning",
					)}
				>
					{dirty ? t("settings.llm.unsavedChanges") : "\u00a0"}
				</p>
				<div className="flex flex-wrap gap-2">
					<Button
						type="button"
						variant="outline"
						size="sm"
						disabled={!dirty || saveMutation.isPending}
						onClick={discard}
					>
						{t("settings.llm.discard")}
					</Button>
					<Button
						type="button"
						size="sm"
						disabled={!dirty || !valid || saveMutation.isPending}
						onClick={() => saveMutation.mutate()}
					>
						{saveMutation.isPending ? (
							<>
								<Spinner className="mr-1.5 size-3.5" />
								{t("settings.llm.saving")}
							</>
						) : (
							t("settings.llm.save")
						)}
					</Button>
				</div>
			</div>
		</div>
	);
}
