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
	type MeetingLLMSettingsInput,
	type MeetingProviderTestResult,
	type MeetingSTTSettingsInput,
	meetingLLMSettingsQueryOptions,
	meetingSTTSettingsQueryOptions,
	testMeetingLLMSettings,
	testMeetingSTTSettings,
	updateMeetingLLMSettings,
	updateMeetingSTTSettings,
} from "@/lib/meeting-providers-api";

/**
 * Admin settings for the two providers the meetings module talks to: the
 * transcription endpoint that turns a recording into a transcript, and the
 * chat endpoint that writes a protocol from it. Both are administrator-
 * supplied URLs, so this section is gated by settings:write in the router.
 *
 * The two blocks are separate forms with separate PUTs: saving the protocol
 * provider never blanks the transcription one. Keys are write-only — the form
 * only learns whether one is stored, and can clear it.
 *
 * The test button probes with the form's current values without saving them,
 * so a wrong address can be found before it is persisted.
 */
export function MeetingProvidersSettings() {
	const { t } = useTranslation("admin");

	return (
		<div className="space-y-6">
			<header>
				<h2 className="font-[Syne] text-base font-semibold">
					{t("settings.meetings.title")}
				</h2>
				<p className="mt-0.5 text-sm text-muted-foreground">
					{t("settings.meetings.description")}
				</p>
			</header>
			<STTProviderCard />
			<LLMProviderCard />
		</div>
	);
}

/** The key input convention of both cards: null keeps the stored key. */
function apiKeyInput(value: string, clear: boolean): string | null {
	if (clear) return "";
	const trimmed = value.trim();
	return trimmed === "" ? null : trimmed;
}

/** The shared probe / save feedback block of both cards. */
function ProviderFeedback({
	probe,
	testError,
	saveError,
	saved,
}: {
	probe: MeetingProviderTestResult | null;
	testError: unknown;
	saveError: unknown;
	saved: boolean;
}) {
	const { t } = useTranslation("admin");
	return (
		<>
			{probe?.ok ? (
				<InlineNotice tone="info">
					{t("settings.meetings.testOk", { ms: probe.latency_ms })}
				</InlineNotice>
			) : null}
			{probe && !probe.ok ? (
				<InlineNotice tone="error">
					{t("settings.meetings.testFailed")}: {probe.detail}
				</InlineNotice>
			) : null}
			{testError instanceof Error ? (
				<InlineNotice tone="error">{testError.message}</InlineNotice>
			) : null}
			{saveError instanceof Error ? (
				<InlineNotice tone="error">{saveError.message}</InlineNotice>
			) : null}
			{saved ? (
				<InlineNotice tone="info">{t("settings.meetings.saved")}</InlineNotice>
			) : null}
		</>
	);
}

function STTProviderCard() {
	const { t } = useTranslation("admin");
	const queryClient = useQueryClient();
	const { data, isPending, isError, error } = useQuery(
		meetingSTTSettingsQueryOptions,
	);
	const [baseUrl, setBaseUrl] = useState("");
	const [model, setModel] = useState("");
	const [language, setLanguage] = useState("");
	const [apiKey, setApiKey] = useState("");
	const [clearKey, setClearKey] = useState(false);
	const [probe, setProbe] = useState<MeetingProviderTestResult | null>(null);
	const [saved, setSaved] = useState(false);

	useEffect(() => {
		if (!data) return;
		setBaseUrl(data.base_url);
		setModel(data.model);
		setLanguage(data.language);
		setApiKey("");
		setClearKey(false);
		setSaved(false);
	}, [data]);

	const input = (): MeetingSTTSettingsInput => ({
		base_url: baseUrl,
		model,
		language,
		api_key: apiKeyInput(apiKey, clearKey),
	});

	const saveMutation = useMutation({
		mutationFn: () => updateMeetingSTTSettings(input()),
		onSuccess: (next) => {
			queryClient.setQueryData(meetingSTTSettingsQueryOptions.queryKey, next);
			setSaved(true);
			setProbe(null);
		},
	});
	const testMutation = useMutation({
		mutationFn: () => testMeetingSTTSettings(input()),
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
		<section className="rounded-xl border border-border/60 bg-card p-6">
			<div className="mb-4">
				<h3 className="text-base font-semibold">
					{t("settings.meetings.stt.title")}
				</h3>
				<p className="mt-0.5 text-sm text-muted-foreground">
					{t("settings.meetings.stt.description")}
				</p>
			</div>
			{isPending ? (
				<div className="flex items-center gap-2 text-sm text-muted-foreground">
					<Spinner />
					{t("settings.meetings.loading")}
				</div>
			) : isError ? (
				<InlineNotice tone="error">
					{error instanceof Error
						? error.message
						: t("settings.meetings.loadFailed")}
				</InlineNotice>
			) : (
				<div className="flex max-w-xl flex-col gap-4">
					<div className="flex flex-col gap-1.5">
						<Label htmlFor="meeting-stt-base-url">
							{t("settings.meetings.baseUrl")}
						</Label>
						<Input
							id="meeting-stt-base-url"
							value={baseUrl}
							placeholder="https://api.openai.com/v1"
							onChange={(event) => {
								setBaseUrl(event.target.value);
								touch();
							}}
						/>
						<p className="text-xs text-muted-foreground">
							{t("settings.meetings.stt.baseUrlHint")}
						</p>
					</div>
					<div className="flex flex-col gap-1.5">
						<Label htmlFor="meeting-stt-model">
							{t("settings.meetings.model")}
						</Label>
						<Input
							id="meeting-stt-model"
							value={model}
							placeholder="whisper-1"
							onChange={(event) => {
								setModel(event.target.value);
								touch();
							}}
						/>
					</div>
					<div className="flex flex-col gap-1.5">
						<Label htmlFor="meeting-stt-language">
							{t("settings.meetings.stt.language")}
						</Label>
						<Input
							id="meeting-stt-language"
							value={language}
							placeholder="ru"
							onChange={(event) => {
								setLanguage(event.target.value);
								touch();
							}}
						/>
						<p className="text-xs text-muted-foreground">
							{t("settings.meetings.stt.languageHint")}
						</p>
					</div>
					<div className="flex flex-col gap-1.5">
						<Label htmlFor="meeting-stt-api-key">
							{t("settings.meetings.apiKey")}
						</Label>
						<Input
							id="meeting-stt-api-key"
							type="password"
							autoComplete="off"
							value={apiKey}
							disabled={clearKey}
							placeholder={
								data?.api_key_set
									? t("settings.meetings.apiKeySetPlaceholder")
									: t("settings.meetings.apiKeyPlaceholder")
							}
							onChange={(event) => {
								setApiKey(event.target.value);
								touch();
							}}
						/>
						{data?.api_key_set ? (
							<label
								htmlFor="meeting-stt-clear-key"
								className="flex items-center gap-2 text-xs text-muted-foreground"
							>
								<Checkbox
									id="meeting-stt-clear-key"
									checked={clearKey}
									onCheckedChange={(checked) => {
										setClearKey(checked === true);
										setApiKey("");
										touch();
									}}
								/>
								{t("settings.meetings.clearKey")}
							</label>
						) : null}
					</div>

					<ProviderFeedback
						probe={probe}
						testError={testMutation.error}
						saveError={saveMutation.error}
						saved={saved}
					/>

					<div className="flex flex-wrap items-center gap-2 pt-1">
						<Button
							size="sm"
							disabled={saveMutation.isPending}
							onClick={() => saveMutation.mutate()}
						>
							{saveMutation.isPending
								? t("settings.meetings.saving")
								: t("settings.meetings.save")}
						</Button>
						<Button
							size="sm"
							variant="outline"
							disabled={testMutation.isPending}
							onClick={() => testMutation.mutate()}
						>
							{testMutation.isPending ? <Spinner /> : null}
							{t("settings.meetings.test")}
						</Button>
					</div>
				</div>
			)}
		</section>
	);
}

function LLMProviderCard() {
	const { t } = useTranslation("admin");
	const queryClient = useQueryClient();
	const { data, isPending, isError, error } = useQuery(
		meetingLLMSettingsQueryOptions,
	);
	const [baseUrl, setBaseUrl] = useState("");
	const [model, setModel] = useState("");
	const [apiKey, setApiKey] = useState("");
	const [clearKey, setClearKey] = useState(false);
	const [probe, setProbe] = useState<MeetingProviderTestResult | null>(null);
	const [saved, setSaved] = useState(false);

	useEffect(() => {
		if (!data) return;
		setBaseUrl(data.base_url);
		setModel(data.model);
		setApiKey("");
		setClearKey(false);
		setSaved(false);
	}, [data]);

	const input = (): MeetingLLMSettingsInput => ({
		base_url: baseUrl,
		model,
		api_key: apiKeyInput(apiKey, clearKey),
	});

	const saveMutation = useMutation({
		mutationFn: () => updateMeetingLLMSettings(input()),
		onSuccess: (next) => {
			queryClient.setQueryData(meetingLLMSettingsQueryOptions.queryKey, next);
			setSaved(true);
			setProbe(null);
		},
	});
	const testMutation = useMutation({
		mutationFn: () => testMeetingLLMSettings(input()),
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
		<section className="rounded-xl border border-border/60 bg-card p-6">
			<div className="mb-4">
				<h3 className="text-base font-semibold">
					{t("settings.meetings.llm.title")}
				</h3>
				<p className="mt-0.5 text-sm text-muted-foreground">
					{t("settings.meetings.llm.description")}
				</p>
			</div>
			{isPending ? (
				<div className="flex items-center gap-2 text-sm text-muted-foreground">
					<Spinner />
					{t("settings.meetings.loading")}
				</div>
			) : isError ? (
				<InlineNotice tone="error">
					{error instanceof Error
						? error.message
						: t("settings.meetings.loadFailed")}
				</InlineNotice>
			) : (
				<div className="flex max-w-xl flex-col gap-4">
					<div className="flex flex-col gap-1.5">
						<Label htmlFor="meeting-llm-base-url">
							{t("settings.meetings.baseUrl")}
						</Label>
						<Input
							id="meeting-llm-base-url"
							value={baseUrl}
							placeholder="https://api.openai.com/v1"
							onChange={(event) => {
								setBaseUrl(event.target.value);
								touch();
							}}
						/>
						<p className="text-xs text-muted-foreground">
							{t("settings.meetings.llm.baseUrlHint")}
						</p>
					</div>
					<div className="flex flex-col gap-1.5">
						<Label htmlFor="meeting-llm-model">
							{t("settings.meetings.model")}
						</Label>
						<Input
							id="meeting-llm-model"
							value={model}
							placeholder="gpt-4o-mini"
							onChange={(event) => {
								setModel(event.target.value);
								touch();
							}}
						/>
					</div>
					<div className="flex flex-col gap-1.5">
						<Label htmlFor="meeting-llm-api-key">
							{t("settings.meetings.apiKey")}
						</Label>
						<Input
							id="meeting-llm-api-key"
							type="password"
							autoComplete="off"
							value={apiKey}
							disabled={clearKey}
							placeholder={
								data?.api_key_set
									? t("settings.meetings.apiKeySetPlaceholder")
									: t("settings.meetings.apiKeyPlaceholder")
							}
							onChange={(event) => {
								setApiKey(event.target.value);
								touch();
							}}
						/>
						{data?.api_key_set ? (
							<label
								htmlFor="meeting-llm-clear-key"
								className="flex items-center gap-2 text-xs text-muted-foreground"
							>
								<Checkbox
									id="meeting-llm-clear-key"
									checked={clearKey}
									onCheckedChange={(checked) => {
										setClearKey(checked === true);
										setApiKey("");
										touch();
									}}
								/>
								{t("settings.meetings.clearKey")}
							</label>
						) : null}
					</div>

					<ProviderFeedback
						probe={probe}
						testError={testMutation.error}
						saveError={saveMutation.error}
						saved={saved}
					/>

					<div className="flex flex-wrap items-center gap-2 pt-1">
						<Button
							size="sm"
							disabled={saveMutation.isPending}
							onClick={() => saveMutation.mutate()}
						>
							{saveMutation.isPending
								? t("settings.meetings.saving")
								: t("settings.meetings.save")}
						</Button>
						<Button
							size="sm"
							variant="outline"
							disabled={testMutation.isPending}
							onClick={() => testMutation.mutate()}
						>
							{testMutation.isPending ? <Spinner /> : null}
							{t("settings.meetings.test")}
						</Button>
					</div>
				</div>
			)}
		</section>
	);
}
