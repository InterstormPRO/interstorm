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
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import {
	createHttpSecret,
	type HttpSecret,
	httpSecretsQueryOptions,
	SECRET_NAME_MAX,
	SECRET_VALUE_MAX,
	updateHttpSecret,
} from "@/lib/http-secrets-api";

interface HttpSecretDialogProps {
	/** The secret being edited; omit to create one. */
	secret?: HttpSecret;
	/** Set on a project screen: the new row belongs to that project, so other
	 * projects cannot reference it. */
	projectId?: string;
	/** A suggested label — the header name a literal token was found under. */
	suggestedName?: string;
	/** Called with the created/updated row so the automation builder can put
	 * its `secret:<uuid>` reference straight into the field being edited. */
	onStored?: (secret: HttpSecret) => void;
	open: boolean;
	onOpenChange: (open: boolean) => void;
}

/**
 * Stores one outbound credential. The value field starts empty on an edit and
 * means "keep what is stored" — the API never returns a saved secret, so the
 * only way to change it is to write a new one.
 *
 * `onStored` is what makes the "перенести в секрет" action in a node panel
 * possible: the panel holds a literal token it is about to lose, and the row it
 * just created is identified only by the reference the response carries.
 */
export function HttpSecretDialog({
	secret,
	projectId,
	suggestedName,
	onStored,
	open,
	onOpenChange,
}: HttpSecretDialogProps) {
	const { t } = useTranslation("admin");
	const queryClient = useQueryClient();
	const isEdit = !!secret;

	const [name, setName] = useState("");
	const [value, setValue] = useState("");
	const [error, setError] = useState<string | null>(null);

	// Re-seeded every time the dialog opens, so a second "перенести" click on a
	// different field never inherits the previous field's half-typed value.
	useEffect(() => {
		if (!open) return;
		setName(secret?.name ?? suggestedName ?? "");
		setValue("");
		setError(null);
	}, [open, secret, suggestedName]);

	const trimmedName = name.trim();
	const trimmedValue = value.trim();
	const valid =
		trimmedName.length > 0 &&
		trimmedName.length <= SECRET_NAME_MAX &&
		(isEdit ? true : trimmedValue.length > 0) &&
		trimmedValue.length <= SECRET_VALUE_MAX;

	const mutation = useMutation({
		mutationFn: async () => {
			if (secret) {
				return updateHttpSecret(
					secret.id,
					{
						name: trimmedName,
						...(trimmedValue ? { value: trimmedValue } : {}),
					},
					projectId,
				);
			}
			return createHttpSecret(
				{ name: trimmedName, value: trimmedValue },
				projectId,
			);
		},
		onSuccess: (saved) => {
			void queryClient.invalidateQueries(httpSecretsQueryOptions(projectId));
			onStored?.(saved);
			onOpenChange(false);
		},
		onError: (err: unknown) => {
			switch (getApiErrorCode(err)) {
				case ApiErrorCode.HTTPSecretNameTaken:
					setError(t("settings.secrets.form.nameTaken"));
					break;
				case ApiErrorCode.HTTPSecretValueUnreadable:
					setError(t("settings.secrets.form.valueUnreadable"));
					break;
				case ApiErrorCode.HTTPSecretNotFound:
					setError(t("settings.secrets.form.notFound"));
					break;
				case ApiErrorCode.HTTPSecretInvalid:
				case ApiErrorCode.BadRequest:
					setError(t("settings.secrets.form.invalid"));
					break;
				default:
					setError(t("settings.secrets.form.generic"));
			}
		},
	});

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="sm:max-w-lg">
				<DialogHeader>
					<DialogTitle>
						{isEdit
							? t("settings.secrets.form.editTitle")
							: t("settings.secrets.form.createTitle")}
					</DialogTitle>
					<DialogDescription>
						{t("settings.secrets.form.description")}
					</DialogDescription>
				</DialogHeader>

				<form
					className="flex flex-col gap-4 py-2"
					onSubmit={(e) => {
						e.preventDefault();
						if (mutation.isPending || !valid) return;
						mutation.mutate();
					}}
				>
					<div className="flex flex-col gap-1.5">
						<Label htmlFor="secret-name">
							{t("settings.secrets.form.nameLabel")}
						</Label>
						<Input
							id="secret-name"
							value={name}
							maxLength={SECRET_NAME_MAX}
							placeholder={t("settings.secrets.form.namePlaceholder")}
							onChange={(e) => setName(e.target.value)}
						/>
					</div>

					<div className="flex flex-col gap-1.5">
						<Label htmlFor="secret-value">
							{t("settings.secrets.form.valueLabel")}
						</Label>
						{/* Deliberately not type="password": a mistyped token is
						    worth more than the shoulder-surfing risk in a screen
						    only an admin opens, and the value cannot be read back
						    later anyway. */}
						<textarea
							id="secret-value"
							className="flex w-full rounded-md border border-input bg-transparent px-3 py-2 text-sm shadow-xs outline-none focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px] dark:bg-input/30"
							rows={3}
							value={value}
							autoComplete="off"
							spellCheck={false}
							placeholder={
								isEdit
									? t("settings.secrets.form.valuePlaceholderEdit")
									: t("settings.secrets.form.valuePlaceholderNew")
							}
							onChange={(e) => setValue(e.target.value)}
						/>
						<p className="text-xs text-muted-foreground">
							{isEdit
								? t("settings.secrets.form.valueHintEdit")
								: t("settings.secrets.form.valueHintNew")}
						</p>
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
									: t("settings.secrets.form.create")}
						</Button>
					</DialogFooter>
				</form>
			</DialogContent>
		</Dialog>
	);
}
