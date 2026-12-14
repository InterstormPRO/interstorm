import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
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
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import {
	createOnecConnection,
	isOnecURL,
	ONEC_DATABASE_MAX,
	ONEC_NAME_MAX,
	ONEC_URL_MAX,
	ONEC_USERNAME_MAX,
	type OnecConnection,
	onecConnectionsQueryOptions,
	updateOnecConnection,
} from "@/lib/onec-connections-api";

interface OnecConnectionDialogProps {
	/** The publication being edited; omit to create one. */
	connection?: OnecConnection;
	/** Set on a project screen: creates and edits go through the project's
	 * own routes, so the new row belongs to that project. */
	projectId?: string;
	open: boolean;
	onOpenChange: (open: boolean) => void;
}

/**
 * Creates a 1C connection or edits one. The password field starts empty on
 * purpose: the API never returns a stored password, so an empty field means
 * "keep what is stored" and only a typed value replaces it.
 *
 * Read-only is not a choice — the connector only ever issues OData GET
 * requests and has no write method at all — so it is shown ticked and
 * disabled rather than offered as a switch that could never be turned off.
 */
export function OnecConnectionDialog({
	connection,
	projectId,
	open,
	onOpenChange,
}: OnecConnectionDialogProps) {
	const { t } = useTranslation("admin");
	const queryClient = useQueryClient();
	const isEdit = !!connection;

	const [name, setName] = useState("");
	const [url, setUrl] = useState("");
	const [database, setDatabase] = useState("");
	const [username, setUsername] = useState("");
	const [password, setPassword] = useState("");
	const [error, setError] = useState<string | null>(null);

	// Re-seed whenever the dialog opens (create) or opens on another row.
	useEffect(() => {
		if (!open) return;
		setName(connection?.name ?? "");
		setUrl(connection?.url ?? "");
		setDatabase(connection?.database ?? "");
		setUsername(connection?.username ?? "");
		setPassword("");
		setError(null);
	}, [open, connection]);

	const trimmedName = name.trim();
	const trimmedURL = url.trim();
	const trimmedDatabase = database.trim();
	const trimmedUsername = username.trim();
	const urlValid = isOnecURL(trimmedURL);
	const valid =
		trimmedName.length > 0 &&
		trimmedName.length <= ONEC_NAME_MAX &&
		urlValid &&
		trimmedDatabase.length <= ONEC_DATABASE_MAX &&
		trimmedUsername.length > 0 &&
		trimmedUsername.length <= ONEC_USERNAME_MAX;

	const mutation = useMutation({
		mutationFn: () => {
			const base = {
				name: trimmedName,
				url: trimmedURL,
				database: trimmedDatabase,
				username: trimmedUsername,
			};
			if (connection) {
				// An untouched password field keeps the stored password, so only
				// a typed one is part of the patch.
				return updateOnecConnection(
					connection.id,
					password === "" ? base : { ...base, password },
					projectId,
				);
			}
			return createOnecConnection({ ...base, password }, projectId);
		},
		onSuccess: () => {
			void queryClient.invalidateQueries(
				onecConnectionsQueryOptions(projectId),
			);
			onOpenChange(false);
		},
		onError: (err: unknown) => {
			switch (getApiErrorCode(err)) {
				case ApiErrorCode.OnecConnectionNameTaken:
					setError(t("settings.connections.form.nameTaken"));
					break;
				case ApiErrorCode.OnecConnectionPasswordUnreadable:
					setError(t("settings.connections.form.passwordUnreadable"));
					break;
				case ApiErrorCode.OnecConnectionNotFound:
					setError(t("settings.connections.form.notFound"));
					break;
				case ApiErrorCode.OnecConnectionInvalid:
				case ApiErrorCode.BadRequest:
					setError(t("settings.connections.onecForm.invalid"));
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
							? t("settings.connections.onecForm.editTitle")
							: t("settings.connections.onecForm.createTitle")}
					</DialogTitle>
					<DialogDescription>
						{isEdit
							? t("settings.connections.onecForm.editDescription")
							: t("settings.connections.onecForm.createDescription")}
					</DialogDescription>
				</DialogHeader>

				<form
					className="flex flex-col gap-4 py-2"
					onSubmit={(e) => {
						e.preventDefault();
						if (mutation.isPending) return;
						if (!valid) {
							setError(t("settings.connections.onecForm.invalid"));
							return;
						}
						mutation.mutate();
					}}
				>
					<div className="flex flex-col gap-1.5">
						<Label htmlFor="onec-name">
							{t("settings.connections.form.nameLabel")}
						</Label>
						<Input
							id="onec-name"
							value={name}
							maxLength={ONEC_NAME_MAX}
							placeholder={t("settings.connections.onecForm.namePlaceholder")}
							onChange={(e) => setName(e.target.value)}
						/>
					</div>

					<div className="flex flex-col gap-1.5">
						<Label htmlFor="onec-url">
							{t("settings.connections.onecForm.urlLabel")}
						</Label>
						<Input
							id="onec-url"
							value={url}
							maxLength={ONEC_URL_MAX}
							placeholder={t("settings.connections.onecForm.urlPlaceholder")}
							onChange={(e) => setUrl(e.target.value)}
						/>
						{trimmedURL !== "" && !urlValid ? (
							<p className="text-xs text-destructive">
								{t("settings.connections.onecForm.urlInvalid")}
							</p>
						) : (
							<p className="text-xs text-muted-foreground">
								{t("settings.connections.onecForm.urlHint")}
							</p>
						)}
					</div>

					<div className="flex flex-col gap-1.5">
						<Label htmlFor="onec-database">
							{t("settings.connections.onecForm.databaseLabel")}
						</Label>
						<Input
							id="onec-database"
							value={database}
							maxLength={ONEC_DATABASE_MAX}
							placeholder={t(
								"settings.connections.onecForm.databasePlaceholder",
							)}
							onChange={(e) => setDatabase(e.target.value)}
						/>
						<p className="text-xs text-muted-foreground">
							{t("settings.connections.onecForm.databaseHint")}
						</p>
					</div>

					<div className="grid grid-cols-2 gap-3">
						<div className="flex flex-col gap-1.5">
							<Label htmlFor="onec-username">
								{t("settings.connections.form.usernameLabel")}
							</Label>
							<Input
								id="onec-username"
								value={username}
								maxLength={ONEC_USERNAME_MAX}
								autoComplete="off"
								onChange={(e) => setUsername(e.target.value)}
							/>
						</div>
						<div className="flex flex-col gap-1.5">
							<Label htmlFor="onec-password">
								{t("settings.connections.form.passwordLabel")}
							</Label>
							<Input
								id="onec-password"
								type="password"
								value={password}
								autoComplete="new-password"
								placeholder={
									isEdit
										? t("settings.connections.form.passwordPlaceholderEdit")
										: t("settings.connections.form.passwordPlaceholderNew")
								}
								onChange={(e) => setPassword(e.target.value)}
							/>
						</div>
					</div>

					<div className="flex items-start gap-2 rounded-lg border border-border/60 p-3">
						<Checkbox id="onec-read-only" className="mt-0.5" checked disabled />
						<div className="flex flex-col gap-0.5">
							<label
								htmlFor="onec-read-only"
								className="text-xs font-medium text-foreground"
							>
								{t("settings.connections.onecForm.readOnlyLabel")}
							</label>
							<p className="text-xs text-muted-foreground">
								{t("settings.connections.onecForm.readOnlyNote")}
							</p>
						</div>
					</div>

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
									: t("settings.connections.onecForm.create")}
						</Button>
					</DialogFooter>
				</form>
			</DialogContent>
		</Dialog>
	);
}
