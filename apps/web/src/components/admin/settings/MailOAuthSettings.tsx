import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { KeyRound, Pencil, ShieldOff } from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { ReportIssueButton } from "@/components/report-issue-button";
import { InlineNotice } from "@/components/shared/inline-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogClose,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Spinner } from "@/components/ui/spinner";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import {
	deleteMailOAuthApplication,
	MAIL_OAUTH_PROVIDERS,
	type MailOAuthApplication,
	type MailOAuthProvider,
	type MailProvider,
	mailOAuthApplicationsQueryOptions,
	putMailOAuthApplication,
} from "@/lib/mail-api";
import { notifyError } from "@/lib/notify";

/**
 * The workspace's mail consent applications: one client id per provider, with the
 * secret the server exchanges a code for. Nothing else can register them — they
 * are where a member's browser is sent and what the token endpoint is called
 * with, so they are configuration, not content.
 *
 * The three hosted providers are listed even when unregistered: the screen has to
 * answer "what is still missing" rather than only show what someone already
 * typed in.
 */
export function MailOAuthSettings() {
	const { t } = useTranslation("admin");
	const queryClient = useQueryClient();
	const queryOptions = mailOAuthApplicationsQueryOptions(true);
	const query = useQuery(queryOptions);
	const [editing, setEditing] = useState<MailOAuthProvider | null>(null);
	const [removing, setRemoving] = useState<MailOAuthProvider | null>(null);

	const applications = query.data ?? [];
	const byProvider = new Map<MailProvider, MailOAuthApplication>(
		applications.map((a) => [a.provider, a] as const),
	);

	const removeMutation = useMutation({
		mutationFn: (provider: MailOAuthProvider) =>
			deleteMailOAuthApplication(provider),
		onSuccess: () => {
			setRemoving(null);
			void queryClient.invalidateQueries(queryOptions);
		},
		onError: (err: unknown) =>
			notifyError(err, t("settings.mail.deleteFailed")),
	});

	return (
		<div className="rounded-xl border border-border/60 bg-card p-6">
			<div className="mb-4">
				<h3 className="font-[Syne] text-base font-semibold">
					{t("settings.mail.title")}
				</h3>
				<p className="mt-0.5 text-sm text-muted-foreground">
					{t("settings.mail.description")}
				</p>
			</div>

			{query.isPending ? (
				<Spinner aria-hidden="true" className="text-muted-foreground" />
			) : query.isError ? (
				<div className="flex flex-col items-start gap-2">
					<InlineNotice tone="error">
						{t("settings.mail.loadFailed")}
					</InlineNotice>
					<ReportIssueButton error={query.error} />
				</div>
			) : (
				<ul className="divide-y divide-border/60 rounded-lg border border-border/60">
					{MAIL_OAUTH_PROVIDERS.map((provider) => {
						const application = byProvider.get(provider);
						return (
							<li
								key={provider}
								className="flex flex-wrap items-center gap-3 px-4 py-3"
							>
								<KeyRound className="size-4 shrink-0 text-muted-foreground" />
								<div className="min-w-0 flex-1">
									<div className="flex flex-wrap items-center gap-2">
										<span className="truncate text-sm font-medium">
											{t(`settings.mail.providers.${provider}`)}
										</span>
										{application ? (
											<Badge variant="secondary">
												{t("settings.mail.configured")}
											</Badge>
										) : (
											<Badge variant="outline">
												{t("settings.mail.notConfigured")}
											</Badge>
										)}
										{application && !application.has_credential ? (
											<Badge variant="destructive">
												{t("settings.mail.secretMissing")}
											</Badge>
										) : null}
									</div>
									<p className="truncate text-xs text-muted-foreground">
										{application
											? application.client_id
											: t("settings.mail.notConfiguredHint")}
									</p>
									{application?.updated_at ? (
										<p className="truncate text-xs text-muted-foreground">
											{t("settings.mail.lastUpdated", {
												at: new Date(application.updated_at).toLocaleString(),
											})}
										</p>
									) : null}
								</div>
								<Button
									variant="outline"
									size="sm"
									onClick={() => setEditing(provider)}
								>
									<Pencil className="size-3.5" />
									{application
										? t("settings.mail.edit")
										: t("settings.mail.add")}
								</Button>
								{application ? (
									<Button
										variant="ghost"
										size="icon-sm"
										className="text-destructive hover:bg-destructive/10 hover:text-destructive"
										aria-label={t("settings.mail.remove")}
										title={t("settings.mail.remove")}
										onClick={() => setRemoving(provider)}
									>
										<ShieldOff className="size-4" />
									</Button>
								) : null}
							</li>
						);
					})}
				</ul>
			)}

			<ApplicationDialog
				provider={editing}
				application={editing ? byProvider.get(editing) : undefined}
				queryKey={queryOptions.queryKey}
				onClose={() => setEditing(null)}
			/>
			<DeleteDialog
				provider={removing}
				pending={removeMutation.isPending}
				onConfirm={() => removing && removeMutation.mutate(removing)}
				onClose={() => setRemoving(null)}
			/>
		</div>
	);
}

interface ApplicationDialogProps {
	provider: MailOAuthProvider | null;
	application?: MailOAuthApplication;
	queryKey: readonly unknown[];
	onClose: () => void;
}

/** One provider's registration. The secret is write-only, like every other
 * credential in this product: the row says whether it holds one and never reads it
 * back, so an edit that leaves the field alone keeps what is stored. */
function ApplicationDialog({
	provider,
	application,
	queryKey,
	onClose,
}: ApplicationDialogProps) {
	const { t } = useTranslation("admin");
	const queryClient = useQueryClient();
	const open = provider !== null;
	const isEdit = !!application;

	const [clientId, setClientId] = useState("");
	const [clientSecret, setClientSecret] = useState("");
	const [redirectUrl, setRedirectUrl] = useState("");
	const [authorizeUrl, setAuthorizeUrl] = useState("");
	const [tokenUrl, setTokenUrl] = useState("");
	const [scopes, setScopes] = useState("");
	const [error, setError] = useState<string | null>(null);

	useEffect(() => {
		if (!open) return;
		setClientId(application?.client_id ?? "");
		setClientSecret("");
		setRedirectUrl(application?.redirect_url ?? "");
		setAuthorizeUrl(application?.authorize_url ?? "");
		setTokenUrl(application?.token_url ?? "");
		setScopes((application?.scopes ?? []).join(" "));
		setError(null);
	}, [open, application]);

	const mutation = useMutation({
		mutationFn: async () => {
			// The state is `| null` although this closure only ever runs from an open
			// row, so the guard is what narrows the provider for the request.
			if (!provider) throw new Error("no provider is being edited");
			return putMailOAuthApplication({
				provider,
				client_id: clientId.trim(),
				// An empty field is sent as nothing, which the API reads as "keep the
				// stored secret". Erasing one without losing the client id is not offered:
				// a registration without a secret cannot exchange anything, so the row
				// should be removed instead of left to look configured.
				...(clientSecret ? { client_secret: clientSecret } : {}),
				redirect_url: redirectUrl.trim(),
				authorize_url: authorizeUrl.trim(),
				token_url: tokenUrl.trim(),
				scopes: scopes.split(/[\s,]+/).filter(Boolean),
			});
		},
		onSuccess: async () => {
			await queryClient.invalidateQueries({ queryKey });
			onClose();
		},
		onError: (err: unknown) => {
			setError(
				getApiErrorCode(err) === ApiErrorCode.MailInvalid
					? t("settings.mail.dialog.errors.invalid")
					: t("settings.mail.dialog.errors.generic"),
			);
		},
	});

	const valid = clientId.trim().length > 0;

	return (
		<Dialog
			open={open}
			onOpenChange={(next) => {
				if (!next && !mutation.isPending) onClose();
			}}
		>
			<DialogContent className="sm:max-w-lg">
				<DialogHeader>
					<DialogTitle className="text-base">
						{provider
							? t(
									isEdit
										? "settings.mail.dialog.editTitle"
										: "settings.mail.dialog.title",
									{
										provider: t(`settings.mail.providers.${provider}`),
									},
								)
							: null}
					</DialogTitle>
					<DialogDescription>
						{t("settings.mail.dialog.description")}
					</DialogDescription>
				</DialogHeader>

				<form
					className="flex flex-col gap-4 py-2"
					onSubmit={(e) => {
						e.preventDefault();
						if (!valid || mutation.isPending) return;
						mutation.mutate();
					}}
				>
					<div className="flex flex-col gap-1.5">
						<Label htmlFor="oauth-client-id">
							{t("settings.mail.dialog.clientId")}
						</Label>
						<Input
							id="oauth-client-id"
							value={clientId}
							maxLength={500}
							autoComplete="off"
							onChange={(e) => setClientId(e.target.value)}
						/>
						<p className="text-xs text-muted-foreground">
							{t("settings.mail.dialog.clientIdHint")}
						</p>
					</div>

					<div className="flex flex-col gap-1.5">
						<Label htmlFor="oauth-client-secret">
							{t("settings.mail.dialog.clientSecret")}
						</Label>
						<Input
							id="oauth-client-secret"
							type="password"
							value={clientSecret}
							autoComplete="new-password"
							placeholder={
								isEdit ? t("settings.mail.dialog.clientSecretKept") : undefined
							}
							onChange={(e) => setClientSecret(e.target.value)}
						/>
						<p className="text-xs text-muted-foreground">
							{isEdit
								? t("settings.mail.dialog.clientSecretEditHint")
								: t("settings.mail.dialog.clientSecretHint")}
						</p>
					</div>

					<div className="flex flex-col gap-1.5">
						<Label htmlFor="oauth-redirect-url">
							{t("settings.mail.dialog.redirectUrl")}
						</Label>
						<Input
							id="oauth-redirect-url"
							value={redirectUrl}
							placeholder="https://interstorm.example.com/api/v1/mail/oauth/callback"
							autoComplete="off"
							onChange={(e) => setRedirectUrl(e.target.value)}
						/>
						<p className="text-xs text-muted-foreground">
							{t("settings.mail.dialog.redirectUrlHint")}
						</p>
					</div>

					<div className="flex flex-col gap-1.5">
						<Label htmlFor="oauth-scopes">
							{t("settings.mail.dialog.scopes")}
						</Label>
						<Input
							id="oauth-scopes"
							value={scopes}
							placeholder="Mail.Read Mail.Send offline_access"
							autoComplete="off"
							onChange={(e) => setScopes(e.target.value)}
						/>
						<p className="text-xs text-muted-foreground">
							{t("settings.mail.dialog.scopesHint")}
						</p>
					</div>

					{/* The hosted providers' endpoints are already known to the build, so
					    an override is the rare case: a tenant behind its own gateway. */}
					<div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
						<div className="flex flex-col gap-1.5">
							<Label htmlFor="oauth-authorize-url">
								{t("settings.mail.dialog.authorizeUrl")}
							</Label>
							<Input
								id="oauth-authorize-url"
								value={authorizeUrl}
								autoComplete="off"
								onChange={(e) => setAuthorizeUrl(e.target.value)}
							/>
						</div>
						<div className="flex flex-col gap-1.5">
							<Label htmlFor="oauth-token-url">
								{t("settings.mail.dialog.tokenUrl")}
							</Label>
							<Input
								id="oauth-token-url"
								value={tokenUrl}
								autoComplete="off"
								onChange={(e) => setTokenUrl(e.target.value)}
							/>
						</div>
					</div>
					<p className="-mt-2 text-xs text-muted-foreground">
						{t("settings.mail.dialog.endpointsHint")}
					</p>

					{error ? <p className="text-sm text-destructive">{error}</p> : null}

					<DialogFooter>
						<DialogClose
							render={
								<Button variant="outline" disabled={mutation.isPending} />
							}
						>
							{t("settings.mail.dialog.cancel")}
						</DialogClose>
						<Button type="submit" disabled={mutation.isPending || !valid}>
							{mutation.isPending
								? t("settings.mail.dialog.saving")
								: t("settings.mail.dialog.save")}
						</Button>
					</DialogFooter>
				</form>
			</DialogContent>
		</Dialog>
	);
}

function DeleteDialog({
	provider,
	pending,
	onConfirm,
	onClose,
}: {
	provider: MailOAuthProvider | null;
	pending: boolean;
	onConfirm: () => void;
	onClose: () => void;
}) {
	const { t } = useTranslation("admin");
	return (
		<Dialog
			open={provider !== null}
			onOpenChange={(next) => {
				if (!next && !pending) onClose();
			}}
		>
			<DialogContent className="sm:max-w-md">
				<DialogHeader>
					<DialogTitle className="text-base">
						{t("settings.mail.delete.title")}
					</DialogTitle>
					<DialogDescription>
						{provider
							? t("settings.mail.delete.description", {
									provider: t(`settings.mail.providers.${provider}`),
								})
							: null}
					</DialogDescription>
				</DialogHeader>
				<DialogFooter>
					<DialogClose render={<Button variant="outline" disabled={pending} />}>
						{t("settings.mail.dialog.cancel")}
					</DialogClose>
					<Button variant="destructive" disabled={pending} onClick={onConfirm}>
						{t("settings.mail.delete.confirm")}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}
