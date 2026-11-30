import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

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
import {
	Select,
	SelectContent,
	SelectItem,
	SelectTrigger,
	SelectValue,
} from "@/components/ui/select";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import {
	createDriveConnection,
	DRIVE_NAME_MAX,
	DRIVE_PROVIDER,
	type DriveConnection,
	type DriveCredentialKind,
	driveConnectionsQueryOptions,
	followDriveOAuth,
	startDriveConnectionOAuth,
	updateDriveConnection,
} from "@/lib/drive-api";

interface DriveConnectionDialogProps {
	/** The connector being edited; omit to create one. */
	connection?: DriveConnection;
	/** Set on a project screen: creates and edits go through the project's
	 * own routes, so the new row belongs to that project. */
	projectId?: string;
	open: boolean;
	onOpenChange: (open: boolean) => void;
}

/**
 * Creates a drive connector or edits one. The two credential kinds are the two
 * ways Yandex hands out access: a member signs in once and this build keeps the
 * refresh token ("войти в аккаунт"), or the admin pastes an access token that
 * lives until the provider expires it. A new oauth connector has no credential
 * yet — the form finishes by sending the browser to the consent screen, since a
 * connector without one could not read anything.
 *
 * The credential field starts empty on purpose: the API never returns a stored
 * token, so an empty field means "keep what is stored".
 */
export function DriveConnectionDialog({
	connection,
	projectId,
	open,
	onOpenChange,
}: DriveConnectionDialogProps) {
	const { t } = useTranslation("admin");
	const queryClient = useQueryClient();
	const isEdit = !!connection;

	const [name, setName] = useState("");
	const [credentialKind, setCredentialKind] =
		useState<DriveCredentialKind>("oauth");
	const [token, setToken] = useState("");
	const [error, setError] = useState<string | null>(null);

	// Re-seed whenever the dialog opens (create) or opens on another row.
	useEffect(() => {
		if (!open) return;
		setName(connection?.name ?? "");
		setCredentialKind(connection?.credential_kind ?? "oauth");
		setToken("");
		setError(null);
	}, [open, connection]);

	const trimmedName = name.trim();
	const trimmedToken = token.trim();
	const needsToken = credentialKind === "token";
	const valid =
		trimmedName.length > 0 &&
		trimmedName.length <= DRIVE_NAME_MAX &&
		(!needsToken || trimmedToken.length > 0);

	const mutation = useMutation({
		mutationFn: async () => {
			if (connection) {
				return updateDriveConnection(
					connection.id,
					{
						name: trimmedName,
						...(trimmedToken ? { credential: trimmedToken } : {}),
					},
					projectId,
				);
			}
			const created = await createDriveConnection(
				{
					name: trimmedName,
					provider: DRIVE_PROVIDER,
					credential_kind: credentialKind,
					...(needsToken ? { credential: trimmedToken } : {}),
				},
				projectId,
			);
			// A new oauth connector is unusable until somebody signs in, so
			// the form continues straight into the consent screen instead of
			// leaving the admin with a row that says "не подключён".
			if (credentialKind === "oauth") {
				const start = await startDriveConnectionOAuth(created.id, projectId);
				followDriveOAuth(
					start,
					window.location.pathname + window.location.search,
				);
			}
			return created;
		},
		onSuccess: () => {
			void queryClient.invalidateQueries(
				driveConnectionsQueryOptions(projectId),
			);
			onOpenChange(false);
		},
		onError: (err: unknown) => {
			switch (getApiErrorCode(err)) {
				case ApiErrorCode.DriveConnectionNameTaken:
					setError(t("settings.connections.form.nameTaken"));
					break;
				case ApiErrorCode.DriveCredentialUnreadable:
					setError(t("settings.connections.form.passwordUnreadable"));
					break;
				case ApiErrorCode.DriveConnectionNotFound:
					setError(t("settings.connections.form.notFound"));
					break;
				case ApiErrorCode.DriveAccessRevoked:
					setError(t("settings.drive.form.accessRevoked"));
					break;
				case ApiErrorCode.DriveOAuthNotConfigured:
					setError(t("settings.drive.oauthNotConfigured"));
					break;
				case ApiErrorCode.DriveConnectionInvalid:
				case ApiErrorCode.BadRequest:
					setError(t("settings.drive.form.invalid"));
					break;
				default:
					setError(t("settings.connections.form.generic"));
			}
		},
	});

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="sm:max-w-lg">
				<DialogHeader>
					<DialogTitle>
						{isEdit
							? t("settings.connections.form.editTitle")
							: t("settings.connections.form.createTitle")}
					</DialogTitle>
					<DialogDescription>
						{isEdit
							? t("settings.drive.form.editDescription")
							: t("settings.drive.form.createDescription")}
					</DialogDescription>
				</DialogHeader>

				<form
					className="flex flex-col gap-4 py-2"
					onSubmit={(e) => {
						e.preventDefault();
						if (mutation.isPending) return;
						if (!valid) {
							setError(t("settings.drive.form.invalid"));
							return;
						}
						mutation.mutate();
					}}
				>
					<div className="flex flex-col gap-1.5">
						<Label htmlFor="drive-name">
							{t("settings.connections.form.nameLabel")}
						</Label>
						<Input
							id="drive-name"
							value={name}
							maxLength={DRIVE_NAME_MAX}
							placeholder={t("settings.drive.form.namePlaceholder")}
							onChange={(e) => setName(e.target.value)}
						/>
					</div>

					{/* The provider list has one entry so far; showing it as a
					    locked choice says which disk this is without pretending
					    there are others to pick. */}
					<div className="flex flex-col gap-1.5">
						<Label>{t("settings.drive.form.providerLabel")}</Label>
						<Select value={DRIVE_PROVIDER} disabled>
							<SelectTrigger className="w-full">
								<SelectValue>
									{t(`settings.drive.providers.${DRIVE_PROVIDER}`)}
								</SelectValue>
							</SelectTrigger>
							<SelectContent>
								<SelectItem value={DRIVE_PROVIDER}>
									{t(`settings.drive.providers.${DRIVE_PROVIDER}`)}
								</SelectItem>
							</SelectContent>
						</Select>
					</div>

					{isEdit ? null : (
						<div className="flex flex-col gap-1.5">
							<Label>{t("settings.drive.form.credentialLabel")}</Label>
							<Select
								value={credentialKind}
								onValueChange={(v) => {
									if (v) setCredentialKind(v as DriveCredentialKind);
								}}
							>
								<SelectTrigger className="w-full">
									<SelectValue>
										{t(`settings.drive.form.credentialKinds.${credentialKind}`)}
									</SelectValue>
								</SelectTrigger>
								<SelectContent>
									<SelectItem value="oauth">
										{t("settings.drive.form.credentialKinds.oauth")}
									</SelectItem>
									<SelectItem value="token">
										{t("settings.drive.form.credentialKinds.token")}
									</SelectItem>
								</SelectContent>
							</Select>
							<p className="text-xs text-muted-foreground">
								{t(`settings.drive.form.credentialHints.${credentialKind}`)}
							</p>
						</div>
					)}

					{needsToken ? (
						<div className="flex flex-col gap-1.5">
							<Label htmlFor="drive-token">
								{t("settings.drive.form.tokenLabel")}
							</Label>
							<Input
								id="drive-token"
								type="password"
								value={token}
								autoComplete="new-password"
								placeholder={
									isEdit
										? t("settings.drive.form.tokenPlaceholderEdit")
										: t("settings.drive.form.tokenPlaceholderNew")
								}
								onChange={(e) => setToken(e.target.value)}
							/>
							<p className="text-xs text-muted-foreground">
								{t("settings.drive.form.tokenHint")}
							</p>
						</div>
					) : null}

					{error ? <p className="text-sm text-destructive">{error}</p> : null}

					<DialogFooter>
						<DialogClose
							render={
								<Button variant="outline" disabled={mutation.isPending} />
							}
						>
							{t("settings.connections.form.cancel")}
						</DialogClose>
						<Button type="submit" disabled={mutation.isPending || !valid}>
							{mutation.isPending
								? t("settings.connections.form.saving")
								: isEdit
									? t("settings.connections.form.save")
									: needsToken
										? t("settings.connections.form.create")
										: t("settings.drive.form.createAndSignIn")}
						</Button>
					</DialogFooter>
				</form>
			</DialogContent>
		</Dialog>
	);
}
