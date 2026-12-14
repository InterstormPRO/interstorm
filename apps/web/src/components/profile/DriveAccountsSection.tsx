import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Cloud, HardDrive, LogIn, Plus, Trash2 } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { InlineNotice } from "@/components/shared/inline-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Spinner } from "@/components/ui/spinner";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import {
	connectDriveAccount,
	DRIVE_NAME_MAX,
	type DriveAccount,
	deleteDriveAccount,
	driveAccountsQueryOptions,
	followDriveOAuth,
	startDriveAccountOAuth,
} from "@/lib/drive-api";

/**
 * The caller's own disk accounts. They are personal by design: an automation
 * node bound to "личный аккаунт" reads the folder as this member, so nobody
 * else — an admin included — can see or revoke the credential, and losing it
 * pauses that node instead of quietly falling back to somebody else's access.
 *
 * Connecting is the same two ways a connector has: sign in once and keep the
 * refresh token, or paste an access token that lives until it expires.
 */
export function DriveAccountsSection() {
	const { t } = useTranslation("profile");
	const queryClient = useQueryClient();
	const queryOptions = driveAccountsQueryOptions();
	const accountsQuery = useQuery(queryOptions);

	const [name, setName] = useState("");
	const [token, setToken] = useState("");
	const [error, setError] = useState<string | null>(null);
	const [oauthError, setOauthError] = useState<string | null>(null);

	const accounts = accountsQuery.data ?? [];

	const invalidate = () => {
		void queryClient.invalidateQueries(queryOptions);
	};

	const connectMutation = useMutation({
		mutationFn: () =>
			connectDriveAccount({
				name: name.trim() || undefined,
				token: token.trim(),
			}),
		onSuccess: () => {
			setToken("");
			setName("");
			invalidate();
		},
		onError: (err: unknown) => {
			const code = getApiErrorCode(err);
			setError(
				code === ApiErrorCode.DriveCredentialUnreadable ||
					code === ApiErrorCode.DriveAccessRevoked
					? t("drive.errors.tokenRefused")
					: code === ApiErrorCode.DriveConnectionInvalid ||
							code === ApiErrorCode.BadRequest
						? t("drive.errors.tokenRequired")
						: t("drive.errors.generic"),
			);
		},
	});

	const deleteMutation = useMutation({
		mutationFn: (account: DriveAccount) => deleteDriveAccount(account.id),
		onSuccess: invalidate,
		onError: () => setError(t("drive.errors.deleteFailed")),
	});

	async function signIn() {
		setOauthError(null);
		try {
			const start = await startDriveAccountOAuth(name.trim() || undefined);
			followDriveOAuth(start, window.location.pathname);
		} catch (err) {
			setOauthError(
				getApiErrorCode(err) === ApiErrorCode.DriveOAuthNotConfigured
					? t("drive.oauthNotConfigured")
					: t("drive.errors.generic"),
			);
		}
	}

	return (
		<div className="flex flex-col gap-6">
			<div>
				<h2 className="text-lg font-semibold">{t("drive.title")}</h2>
				<p className="mt-0.5 text-sm text-muted-foreground">
					{t("drive.subtitle")}
				</p>
			</div>

			{oauthError ? (
				<InlineNotice tone="error">{oauthError}</InlineNotice>
			) : null}

			{accountsQuery.isPending ? (
				<div className="flex items-center gap-2 py-6 text-sm text-muted-foreground">
					<Spinner />
					{t("drive.loading")}
				</div>
			) : accountsQuery.isError ? (
				<InlineNotice tone="error">{t("drive.loadFailed")}</InlineNotice>
			) : accounts.length === 0 ? (
				<div className="rounded-xl border border-dashed p-8 text-center">
					<HardDrive className="mx-auto size-6 text-muted-foreground" />
					<p className="mt-2 text-sm font-medium text-foreground">
						{t("drive.emptyTitle")}
					</p>
					<p className="mx-auto mt-1 max-w-md text-xs text-muted-foreground">
						{t("drive.emptyDescription")}
					</p>
				</div>
			) : (
				<ul className="flex flex-col gap-2">
					{accounts.map((account) => (
						<li
							key={account.id}
							className="flex flex-wrap items-start justify-between gap-3 rounded-xl border p-3"
						>
							<div className="min-w-0">
								<div className="flex flex-wrap items-center gap-2">
									<span className="truncate text-sm font-medium text-foreground">
										{account.name}
									</span>
									<Badge variant="secondary">
										{t(`drive.providers.${account.provider}`)}
									</Badge>
									<Badge variant="outline">
										{account.credential_kind === "oauth"
											? t("drive.kindOauth")
											: t("drive.kindToken")}
									</Badge>
								</div>
								<p className="mt-1 truncate text-xs text-muted-foreground">
									{account.account_login || t("drive.accountUnknown")}
								</p>
							</div>
							<Button
								variant="ghost"
								size="icon-sm"
								className="text-destructive hover:bg-destructive/10 hover:text-destructive"
								title={t("drive.delete")}
								aria-label={t("drive.delete")}
								disabled={deleteMutation.isPending}
								onClick={() => deleteMutation.mutate(account)}
							>
								<Trash2 className="size-4" />
							</Button>
						</li>
					))}
				</ul>
			)}

			<div className="rounded-xl border p-4">
				<p className="text-sm font-medium text-foreground">
					{t("drive.connectTitle")}
				</p>
				<p className="mt-0.5 text-xs text-muted-foreground">
					{t("drive.connectHint")}
				</p>

				<div className="mt-3 flex flex-col gap-3">
					<div className="flex flex-col gap-1.5">
						<Label htmlFor="drive-account-name">{t("drive.nameLabel")}</Label>
						<Input
							id="drive-account-name"
							value={name}
							maxLength={DRIVE_NAME_MAX}
							placeholder={t("drive.namePlaceholder")}
							onChange={(e) => setName(e.target.value)}
						/>
					</div>

					<Button
						variant="outline"
						className="w-fit"
						disabled={connectMutation.isPending}
						onClick={() => void signIn()}
					>
						<LogIn className="size-4" />
						{t("drive.signIn")}
					</Button>
				</div>

				<div className="mt-4 flex flex-col gap-3 border-t pt-4">
					<div className="flex flex-col gap-1.5">
						<Label htmlFor="drive-account-token">{t("drive.tokenLabel")}</Label>
						<Input
							id="drive-account-token"
							type="password"
							value={token}
							autoComplete="new-password"
							placeholder={t("drive.tokenPlaceholder")}
							onChange={(e) => setToken(e.target.value)}
						/>
						<p className="text-xs text-muted-foreground">
							{t("drive.tokenHint")}
						</p>
					</div>

					{error ? <p className="text-sm text-destructive">{error}</p> : null}

					<Button
						className="w-fit"
						disabled={connectMutation.isPending || token.trim() === ""}
						onClick={() => {
							setError(null);
							connectMutation.mutate();
						}}
					>
						<Plus className="size-4" />
						{connectMutation.isPending
							? t("drive.connecting")
							: t("drive.connectToken")}
					</Button>
				</div>
			</div>

			<p className="flex items-start gap-2 text-xs text-muted-foreground">
				<Cloud className="mt-0.5 size-3.5 shrink-0" />
				{t("drive.privacyNote")}
			</p>
		</div>
	);
}
