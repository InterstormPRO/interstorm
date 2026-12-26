import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { ReportIssueButton } from "@/components/report-issue-button";
import { InlineNotice } from "@/components/shared/inline-notice";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { getApiErrorMessage } from "@/lib/api-error";
import {
	type FeedbackSettings as FeedbackSettingsData,
	type FeedbackSettingsInput,
	type FeedbackTestResult,
	feedbackSettingsQueryOptions,
	testFeedbackSettings,
	updateFeedbackSettings,
} from "@/lib/feedback-admin-api";
import { brandingQueryOptions } from "@/lib/settings-api";

const MIN_PORT = 1;
const MAX_PORT = 65535;

/** Splits the "send to" field: commas, semicolons and newlines all separate. */
function parseRecipients(text: string): string[] {
	return text
		.split(/[,;\n]/)
		.map((part) => part.trim())
		.filter((part) => part.length > 0);
}

function sameAddresses(a: string[], b: string[]): boolean {
	if (a.length !== b.length) return false;
	const left = a.map((item) => item.trim().toLowerCase()).sort();
	const right = b.map((item) => item.trim().toLowerCase()).sort();
	return left.every((value, index) => value === right[index]);
}

/** The same readiness rule feedbacksvc.Ready applies on the server: host,
 *  sender and at least one recipient stored, with a valid port. */
function isReady(data: FeedbackSettingsData | undefined): boolean {
	if (!data) return false;
	return (
		data.smtp_host.trim() !== "" &&
		data.smtp_port >= MIN_PORT &&
		data.smtp_port <= MAX_PORT &&
		data.from_address.trim() !== "" &&
		data.to_addresses.length > 0
	);
}

/** Admin control over where in-app error reports go: one workspace-wide SMTP
 *  server that mails the error, its logs and the server-side log slice to the
 *  listed recipients. The report button stays hidden for everyone until this
 *  form is saved and ready. */
export function FeedbackSettings() {
	const { t } = useTranslation("admin");
	const queryClient = useQueryClient();
	const query = useQuery(feedbackSettingsQueryOptions);

	const [host, setHost] = useState("");
	const [port, setPort] = useState("587");
	const [username, setUsername] = useState("");
	const [password, setPassword] = useState("");
	const [clearPassword, setClearPassword] = useState(false);
	const [fromAddress, setFromAddress] = useState("");
	const [fromName, setFromName] = useState("");
	const [toAddresses, setToAddresses] = useState("");
	const [testResult, setTestResult] = useState<FeedbackTestResult | null>(null);
	const [saved, setSaved] = useState(false);

	// Re-seed the form whenever the server row changes (first load, save).
	useEffect(() => {
		const d = query.data;
		if (!d) return;
		setHost(d.smtp_host);
		setPort(String(d.smtp_port || 587));
		setUsername(d.smtp_username);
		setPassword("");
		setClearPassword(false);
		setFromAddress(d.from_address);
		setFromName(d.from_name);
		setToAddresses(d.to_addresses.join(", "));
	}, [query.data]);

	const touch = () => {
		setSaved(false);
		setTestResult(null);
	};

	const savedData = query.data;
	const portNum = Number(port);
	const portProblem =
		port.trim() === "" ||
		!Number.isInteger(portNum) ||
		portNum < MIN_PORT ||
		portNum > MAX_PORT
			? t("settings.feedback.portInvalid")
			: null;
	const recipients = parseRecipients(toAddresses);
	const incomplete =
		host.trim() === "" || fromAddress.trim() === "" || recipients.length === 0;
	const blocked = portProblem !== null || incomplete;

	const passwordInput = (): string | null => {
		if (clearPassword) return "";
		const trimmed = password.trim();
		return trimmed === "" ? null : password;
	};
	const payload = (): FeedbackSettingsInput => ({
		smtp_host: host.trim(),
		smtp_port: Number.isInteger(portNum) ? portNum : 0,
		smtp_username: username.trim(),
		password: passwordInput(),
		from_address: fromAddress.trim(),
		from_name: fromName.trim(),
		to_addresses: recipients,
	});

	const dirty =
		savedData != null &&
		(host.trim() !== savedData.smtp_host ||
			portNum !== savedData.smtp_port ||
			username.trim() !== savedData.smtp_username ||
			fromAddress.trim() !== savedData.from_address ||
			fromName.trim() !== savedData.from_name ||
			password.trim() !== "" ||
			clearPassword ||
			!sameAddresses(recipients, savedData.to_addresses));

	const saveMutation = useMutation({
		mutationFn: () => updateFeedbackSettings(payload()),
		onSuccess: (next) => {
			queryClient.setQueryData(feedbackSettingsQueryOptions.queryKey, next);
			setSaved(true);
			setTestResult(null);
			// The report button is gated by the public branding flag, so a first
			// save (or clearing the form) flips it without a page reload.
			void queryClient.invalidateQueries({
				queryKey: brandingQueryOptions.queryKey,
			});
		},
	});

	const testMutation = useMutation({
		mutationFn: () => testFeedbackSettings(payload()),
		onSuccess: (result) => {
			setTestResult(result);
			setSaved(false);
		},
	});

	if (query.isPending) {
		return <Skeleton className="h-64 w-full rounded-xl" />;
	}
	if (query.isError) {
		return (
			<div className="flex flex-col items-start gap-2">
				<InlineNotice tone="error">
					{t("settings.feedback.loadFailed")}
				</InlineNotice>
				<ReportIssueButton error={query.error} />
			</div>
		);
	}

	const updatedAt =
		savedData?.updated_at && !savedData.updated_at.startsWith("0001-")
			? new Date(savedData.updated_at).toLocaleString()
			: null;

	return (
		<div className="rounded-xl border border-border/60 bg-card p-6">
			<div className="mb-4">
				<h3 className="font-[Syne] text-base font-semibold">
					{t("settings.feedback.title")}
				</h3>
				<p className="mt-0.5 text-sm text-muted-foreground">
					{t("settings.feedback.description")}
				</p>
			</div>

			<div className="flex max-w-xl flex-col gap-4">
				{!isReady(savedData) ? (
					<InlineNotice tone="info">
						{t("settings.feedback.disabledNote")}
					</InlineNotice>
				) : null}

				<div className="flex flex-col gap-4 sm:flex-row">
					<div className="flex flex-1 flex-col gap-1.5">
						<Label htmlFor="feedback-smtp-host">
							{t("settings.feedback.fields.host")}
						</Label>
						<Input
							id="feedback-smtp-host"
							value={host}
							autoComplete="off"
							placeholder="smtp.example.com"
							onChange={(e) => {
								setHost(e.target.value);
								touch();
							}}
						/>
						<p className="text-xs text-muted-foreground">
							{t("settings.feedback.fields.hostHint")}
						</p>
					</div>
					<div className="flex flex-col gap-1.5 sm:w-36">
						<Label htmlFor="feedback-smtp-port">
							{t("settings.feedback.fields.port")}
						</Label>
						<Input
							id="feedback-smtp-port"
							type="number"
							min={MIN_PORT}
							max={MAX_PORT}
							value={port}
							onChange={(e) => {
								setPort(e.target.value);
								touch();
							}}
						/>
						<p className="text-xs text-muted-foreground">
							{t("settings.feedback.fields.portHint")}
						</p>
					</div>
				</div>

				<div className="flex flex-col gap-1.5">
					<Label htmlFor="feedback-smtp-username">
						{t("settings.feedback.fields.username")}
					</Label>
					<Input
						id="feedback-smtp-username"
						value={username}
						autoComplete="off"
						onChange={(e) => {
							setUsername(e.target.value);
							touch();
						}}
					/>
				</div>

				<div className="flex flex-col gap-1.5">
					<Label htmlFor="feedback-smtp-password">
						{t("settings.feedback.fields.password")}
					</Label>
					<Input
						id="feedback-smtp-password"
						type="password"
						autoComplete="off"
						value={password}
						disabled={clearPassword}
						placeholder={
							savedData?.password_set
								? t("settings.feedback.fields.passwordSetPlaceholder")
								: t("settings.feedback.fields.passwordPlaceholder")
						}
						onChange={(e) => {
							setPassword(e.target.value);
							touch();
						}}
					/>
					{savedData?.password_set ? (
						<label
							htmlFor="feedback-clear-password"
							className="flex items-center gap-2 text-xs text-muted-foreground"
						>
							<Checkbox
								id="feedback-clear-password"
								checked={clearPassword}
								onCheckedChange={(checked) => {
									setClearPassword(checked === true);
									setPassword("");
									touch();
								}}
							/>
							{t("settings.feedback.fields.clearPassword")}
						</label>
					) : null}
				</div>

				<div className="flex flex-col gap-1.5">
					<Label htmlFor="feedback-from-address">
						{t("settings.feedback.fields.fromAddress")}
					</Label>
					<Input
						id="feedback-from-address"
						type="email"
						value={fromAddress}
						autoComplete="off"
						placeholder="noreply@example.com"
						onChange={(e) => {
							setFromAddress(e.target.value);
							touch();
						}}
					/>
					<p className="text-xs text-muted-foreground">
						{t("settings.feedback.fields.fromAddressHint")}
					</p>
				</div>

				<div className="flex flex-col gap-1.5">
					<Label htmlFor="feedback-from-name">
						{t("settings.feedback.fields.fromName")}
					</Label>
					<Input
						id="feedback-from-name"
						value={fromName}
						autoComplete="off"
						onChange={(e) => {
							setFromName(e.target.value);
							touch();
						}}
					/>
				</div>

				<div className="flex flex-col gap-1.5">
					<Label htmlFor="feedback-to-addresses">
						{t("settings.feedback.fields.to")}
					</Label>
					<Input
						id="feedback-to-addresses"
						value={toAddresses}
						autoComplete="off"
						placeholder="admin@example.com"
						onChange={(e) => {
							setToAddresses(e.target.value);
							touch();
						}}
					/>
					<p className="text-xs text-muted-foreground">
						{t("settings.feedback.fields.toHint")}
					</p>
				</div>

				{portProblem ? (
					<InlineNotice tone="warning">{portProblem}</InlineNotice>
				) : null}
				{incomplete ? (
					<InlineNotice tone="info">
						{t("settings.feedback.requiredNote")}
					</InlineNotice>
				) : null}
				{saved ? (
					<InlineNotice tone="info">
						{t("settings.feedback.saved")}
					</InlineNotice>
				) : null}
				{testResult?.ok ? (
					<InlineNotice tone="info">
						{t("settings.feedback.testOk", { ms: testResult.latency_ms })}
					</InlineNotice>
				) : null}
				{testResult && !testResult.ok ? (
					<InlineNotice tone="error">
						{t("settings.feedback.testFailed")}: {testResult.detail}
					</InlineNotice>
				) : null}
				{testMutation.isError ? (
					<InlineNotice tone="error">
						{getApiErrorMessage(testMutation.error) ??
							t("settings.feedback.testError")}
					</InlineNotice>
				) : null}
				{saveMutation.isError ? (
					<InlineNotice tone="error">
						{getApiErrorMessage(saveMutation.error) ??
							t("settings.feedback.saveFailed")}
					</InlineNotice>
				) : null}

				{updatedAt ? (
					<p className="text-xs text-muted-foreground">
						{t("settings.feedback.updated", { date: updatedAt })}
					</p>
				) : null}

				<div className="flex flex-wrap items-center gap-2 pt-1">
					<Button
						size="sm"
						disabled={!dirty || blocked || saveMutation.isPending}
						onClick={() => saveMutation.mutate()}
						className="gap-1.5"
					>
						{saveMutation.isPending ? (
							<Spinner aria-hidden="true" className="size-3.5" />
						) : null}
						{saveMutation.isPending
							? t("settings.feedback.saving")
							: t("settings.feedback.save")}
					</Button>
					<Button
						size="sm"
						variant="outline"
						disabled={
							blocked || testMutation.isPending || saveMutation.isPending
						}
						onClick={() => testMutation.mutate()}
					>
						{testMutation.isPending ? (
							<Spinner aria-hidden="true" className="size-3.5" />
						) : null}
						{testMutation.isPending
							? t("settings.feedback.testing")
							: t("settings.feedback.test")}
					</Button>
				</div>
			</div>
		</div>
	);
}
