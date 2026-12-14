import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

import { InlineNotice } from "@/components/shared/inline-notice";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Spinner } from "@/components/ui/spinner";
import {
	type ImageProviderSettingsInput,
	type ImageProviderTestResult,
	imageProviderSettingsQueryOptions,
	testImageProviderSettings,
	updateImageProviderSettings,
} from "@/lib/image-provider-api";

/**
 * Admin settings for the workspace-wide image generation provider. An
 * OpenAI-compatible endpoint is configured once here and every agent's
 * generate_image tool uses it, so a person who asks for a picture gets one
 * generated and attached to the conversation.
 *
 * The URL is administrator-supplied, so the section is gated by
 * settings:write on both the server and the route table. The key is
 * write-only: the form only learns whether one is stored, and can clear it.
 *
 * The test button really generates one image with the form's current values
 * without saving them — that is the only probe that proves key, URL and model
 * work together.
 */
export function ImageProviderSettings() {
	const { t } = useTranslation("admin");
	const queryClient = useQueryClient();
	const { data, isPending, isError, error } = useQuery(
		imageProviderSettingsQueryOptions,
	);
	const [baseUrl, setBaseUrl] = useState("");
	const [model, setModel] = useState("");
	const [defaultSize, setDefaultSize] = useState("");
	const [apiKey, setApiKey] = useState("");
	const [clearKey, setClearKey] = useState(false);
	const [probe, setProbe] = useState<ImageProviderTestResult | null>(null);
	const [saved, setSaved] = useState(false);

	useEffect(() => {
		if (!data) return;
		setBaseUrl(data.base_url);
		setModel(data.model);
		setDefaultSize(data.default_size);
		setApiKey("");
		setClearKey(false);
		setSaved(false);
	}, [data]);

	// null keeps the stored key, "" clears it.
	const input = (): ImageProviderSettingsInput => {
		const trimmed = apiKey.trim();
		return {
			base_url: baseUrl,
			model,
			default_size: defaultSize,
			api_key: clearKey ? "" : trimmed === "" ? null : trimmed,
		};
	};

	const saveMutation = useMutation({
		mutationFn: () => updateImageProviderSettings(input()),
		onSuccess: (next) => {
			queryClient.setQueryData(
				imageProviderSettingsQueryOptions.queryKey,
				next,
			);
			setSaved(true);
			setProbe(null);
		},
	});
	const testMutation = useMutation({
		mutationFn: () => testImageProviderSettings(input()),
		onSuccess: (result) => {
			setProbe(result);
			setSaved(false);
		},
	});

	function touch() {
		setProbe(null);
		setSaved(false);
	}

	return (
		<div className="space-y-6">
			<header>
				<h2 className="font-[Syne] text-base font-semibold">
					{t("settings.imageProvider.title")}
				</h2>
				<p className="mt-0.5 text-sm text-muted-foreground">
					{t("settings.imageProvider.description")}
				</p>
			</header>

			<section className="rounded-xl border border-border/60 bg-card p-6">
				{isPending ? (
					<div className="flex items-center gap-2 text-sm text-muted-foreground">
						<Spinner />
						{t("settings.imageProvider.loading")}
					</div>
				) : isError ? (
					<InlineNotice tone="error">
						{error instanceof Error
							? error.message
							: t("settings.imageProvider.loadFailed")}
					</InlineNotice>
				) : (
					<div className="flex max-w-xl flex-col gap-4">
						<div className="flex flex-col gap-1.5">
							<Label htmlFor="image-provider-base-url">
								{t("settings.imageProvider.baseUrl")}
							</Label>
							<Input
								id="image-provider-base-url"
								value={baseUrl}
								placeholder="https://api.openai.com/v1"
								onChange={(event) => {
									setBaseUrl(event.target.value);
									touch();
								}}
							/>
							<p className="text-xs text-muted-foreground">
								{t("settings.imageProvider.baseUrlHint")}
							</p>
						</div>
						<div className="flex flex-col gap-1.5">
							<Label htmlFor="image-provider-model">
								{t("settings.imageProvider.model")}
							</Label>
							<Input
								id="image-provider-model"
								value={model}
								placeholder="gpt-image-1"
								onChange={(event) => {
									setModel(event.target.value);
									touch();
								}}
							/>
							<p className="text-xs text-muted-foreground">
								{t("settings.imageProvider.modelHint")}
							</p>
						</div>
						<div className="flex flex-col gap-1.5">
							<Label htmlFor="image-provider-size">
								{t("settings.imageProvider.defaultSize")}
							</Label>
							<Input
								id="image-provider-size"
								value={defaultSize}
								placeholder="1024x1024"
								onChange={(event) => {
									setDefaultSize(event.target.value);
									touch();
								}}
							/>
							<p className="text-xs text-muted-foreground">
								{t("settings.imageProvider.defaultSizeHint")}
							</p>
						</div>
						<div className="flex flex-col gap-1.5">
							<Label htmlFor="image-provider-api-key">
								{t("settings.imageProvider.apiKey")}
							</Label>
							<Input
								id="image-provider-api-key"
								type="password"
								autoComplete="off"
								value={apiKey}
								disabled={clearKey}
								placeholder={
									data?.api_key_set
										? t("settings.imageProvider.apiKeySetPlaceholder")
										: t("settings.imageProvider.apiKeyPlaceholder")
								}
								onChange={(event) => {
									setApiKey(event.target.value);
									touch();
								}}
							/>
							{data?.api_key_set ? (
								<label
									htmlFor="image-provider-clear-key"
									className="flex items-center gap-2 text-xs text-muted-foreground"
								>
									<Checkbox
										id="image-provider-clear-key"
										checked={clearKey}
										onCheckedChange={(checked) => {
											setClearKey(checked === true);
											setApiKey("");
											touch();
										}}
									/>
									{t("settings.imageProvider.clearKey")}
								</label>
							) : null}
						</div>

						{probe?.ok ? (
							<InlineNotice tone="info">
								{t("settings.imageProvider.testOk", { ms: probe.latency_ms })}
							</InlineNotice>
						) : null}
						{probe && !probe.ok ? (
							<InlineNotice tone="error">
								{t("settings.imageProvider.testFailed")}: {probe.detail}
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
								{t("settings.imageProvider.saved")}
							</InlineNotice>
						) : null}

						<div className="flex flex-wrap items-center gap-2 pt-1">
							<Button
								size="sm"
								disabled={saveMutation.isPending}
								onClick={() => saveMutation.mutate()}
							>
								{saveMutation.isPending
									? t("settings.imageProvider.saving")
									: t("settings.imageProvider.save")}
							</Button>
							<Button
								size="sm"
								variant="outline"
								disabled={testMutation.isPending}
								onClick={() => testMutation.mutate()}
							>
								{testMutation.isPending ? <Spinner /> : null}
								{t("settings.imageProvider.test")}
							</Button>
						</div>
						<p className="text-xs text-muted-foreground">
							{t("settings.imageProvider.hint")}
						</p>
					</div>
				)}
			</section>
		</div>
	);
}
