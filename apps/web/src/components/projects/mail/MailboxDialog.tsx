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
import { Switch } from "@/components/ui/switch";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import {
	type CreateMailboxInput,
	createMailbox,
	MAIL_DEFAULT_BODY_WINDOW,
	MAIL_DISPLAY_NAME_MAX,
	MAIL_MAX_BODY_WINDOW,
	MAIL_PROVIDERS,
	type MailAuthKind,
	type Mailbox,
	type MailProvider,
	mailboxesQueryOptions,
	updateMailbox,
} from "@/lib/mail-api";

interface MailboxDialogProps {
	/** The mailbox being edited; omit to connect a new address. */
	mailbox?: Mailbox;
	projectId: string;
	/** Which providers can offer a consent flow here, so an oauth mailbox is only
	 * offered when the round trip can complete. */
	oauthProviders: Record<string, boolean>;
	open: boolean;
	onOpenChange: (open: boolean) => void;
}

/** The generic profile has no built-in hosts, so it is the one case where the
 * advanced fields are not optional. */
const needsHosts = (provider: MailProvider) => provider === "generic";

/**
 * Connects a team mailbox or edits one. Two decisions shape the form: the
 * credential is write-only, so an edit leaves the field empty to keep what is
 * stored, and an oauth mailbox is connected by pasting the provider's access
 * token, because there is no callback route yet — the block says so rather than
 * offering a sign-in button that does nothing.
 */
export function MailboxDialog({
	mailbox,
	projectId,
	oauthProviders,
	open,
	onOpenChange,
}: MailboxDialogProps) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const isEdit = !!mailbox;

	const [provider, setProvider] = useState<MailProvider>("o365");
	const [email, setEmail] = useState("");
	const [displayName, setDisplayName] = useState("");
	const [authKind, setAuthKind] = useState<MailAuthKind>("app_password");
	const [credential, setCredential] = useState("");
	const [username, setUsername] = useState("");
	const [folders, setFolders] = useState("INBOX");
	const [bodyWindow, setBodyWindow] = useState(
		String(MAIL_DEFAULT_BODY_WINDOW),
	);
	const [allowSend, setAllowSend] = useState(true);
	const [imapHost, setImapHost] = useState("");
	const [imapPort, setImapPort] = useState("");
	const [smtpHost, setSmtpHost] = useState("");
	const [smtpPort, setSmtpPort] = useState("");
	const [showHosts, setShowHosts] = useState(false);
	const [error, setError] = useState<string | null>(null);

	// Re-seeded whenever the dialog opens, on a row or on nothing: the credential is
	// never readable back, so it always starts empty.
	useEffect(() => {
		if (!open) return;
		setProvider(mailbox?.provider ?? "o365");
		setEmail(mailbox?.email ?? "");
		setDisplayName(mailbox?.display_name ?? "");
		setAuthKind(mailbox?.auth_kind ?? "app_password");
		setCredential("");
		setUsername(mailbox?.username ?? "");
		setFolders((mailbox?.folders ?? ["INBOX"]).join(", "));
		setBodyWindow(
			mailbox
				? String(mailbox.body_window_days)
				: String(MAIL_DEFAULT_BODY_WINDOW),
		);
		setAllowSend(mailbox?.allow_send ?? true);
		setImapHost(mailbox?.imap_host ?? "");
		setImapPort(mailbox ? String(mailbox.imap_port) : "");
		setSmtpHost(mailbox?.smtp_host ?? "");
		setSmtpPort(mailbox ? String(mailbox.smtp_port) : "");
		setShowHosts(false);
		setError(null);
	}, [open, mailbox]);

	const trimmedEmail = email.trim();
	const trimmedBodyWindow = Number(bodyWindow);
	const oauthOffered = oauthProviders[provider] === true;
	const hostFields = needsHosts(provider) || showHosts;
	const valid =
		trimmedEmail.length > 0 &&
		displayName.trim().length <= MAIL_DISPLAY_NAME_MAX &&
		// A new app-password mailbox is nothing without its password; an oauth row may
		// arrive first and take its token afterwards, and an edit that leaves the field
		// empty means "keep the stored one", never "erase it".
		(isEdit || authKind === "oauth" || credential.trim().length > 0) &&
		Number.isInteger(trimmedBodyWindow) &&
		trimmedBodyWindow >= 0 &&
		trimmedBodyWindow <= MAIL_MAX_BODY_WINDOW &&
		(!needsHosts(provider) ||
			(imapHost.trim().length > 0 && smtpHost.trim().length > 0));

	const mutation = useMutation({
		mutationFn: () => {
			const list = folders
				.split(",")
				.map((f) => f.trim())
				.filter(Boolean);
			const hosts = hostFields
				? {
						imap_host: imapHost.trim(),
						imap_port: Number(imapPort) || 0,
						smtp_host: smtpHost.trim(),
						smtp_port: Number(smtpPort) || 0,
					}
				: {};
			const token = credential.trim();
			if (mailbox) {
				return updateMailbox(projectId, mailbox.id, {
					email: trimmedEmail,
					display_name: displayName.trim(),
					username: username.trim(),
					auth_kind: authKind,
					folders: list,
					body_window_days: trimmedBodyWindow,
					allow_send: allowSend,
					// An untouched field keeps the stored credential: a blank value is
					// refused by the API rather than read as "erase it".
					...(token ? { credential: token } : {}),
					...hosts,
				});
			}
			const input: CreateMailboxInput = {
				provider,
				email: trimmedEmail,
				display_name: displayName.trim(),
				auth_kind: authKind,
				username: username.trim(),
				credential: token,
				folders: list,
				body_window_days: trimmedBodyWindow,
				allow_send: allowSend,
				...hosts,
			};
			return createMailbox(projectId, input);
		},
		onSuccess: () => {
			void queryClient.invalidateQueries(mailboxesQueryOptions(projectId));
			onOpenChange(false);
		},
		onError: (err: unknown) => {
			switch (getApiErrorCode(err)) {
				case ApiErrorCode.MailAddressTaken:
					setError(t("mail.dialog.errors.addressTaken"));
					break;
				case ApiErrorCode.MailStatusInvalid:
					setError(t("mail.dialog.errors.invalid"));
					break;
				case ApiErrorCode.MailEncryptionRequired:
					setError(t("mail.dialog.errors.encryption"));
					break;
				case ApiErrorCode.MailNotFound:
					setError(t("mail.dialog.errors.notFound"));
					break;
				case ApiErrorCode.BadRequest:
					setError(t("mail.dialog.errors.invalid"));
					break;
				default:
					setError(t("mail.dialog.errors.generic"));
			}
		},
	});

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="sm:max-w-lg">
				<DialogHeader>
					<DialogTitle>
						{isEdit ? t("mail.dialog.editTitle") : t("mail.dialog.createTitle")}
					</DialogTitle>
					<DialogDescription>
						{isEdit
							? t("mail.dialog.editDescription")
							: t("mail.dialog.createDescription")}
					</DialogDescription>
				</DialogHeader>

				<form
					className="flex flex-col gap-4 py-2"
					onSubmit={(e) => {
						e.preventDefault();
						if (mutation.isPending) return;
						if (!valid) {
							setError(t("mail.dialog.errors.invalid"));
							return;
						}
						mutation.mutate();
					}}
				>
					<div className="flex flex-col gap-1.5">
						<Label>{t("mail.dialog.provider")}</Label>
						{/* The preset decides the hosts and which login modes that
						    tenant supports, so it is chosen first. */}
						<Select
							value={provider}
							disabled={isEdit}
							onValueChange={(v) => {
								if (!v) return;
								setProvider(v as MailProvider);
								if (!oauthProviders[v] && authKind === "oauth") {
									setAuthKind("app_password");
								}
							}}
						>
							<SelectTrigger className="w-full">
								<SelectValue>{t(`mail.providers.${provider}`)}</SelectValue>
							</SelectTrigger>
							<SelectContent>
								{MAIL_PROVIDERS.map((p) => (
									<SelectItem key={p} value={p}>
										{t(`mail.providers.${p}`)}
									</SelectItem>
								))}
							</SelectContent>
						</Select>
					</div>

					<div className="flex flex-col gap-1.5">
						<Label htmlFor="mail-email">{t("mail.dialog.email")}</Label>
						<Input
							id="mail-email"
							type="email"
							value={email}
							autoComplete="off"
							placeholder="support@example.com"
							onChange={(e) => setEmail(e.target.value)}
						/>
					</div>

					<div className="flex flex-col gap-1.5">
						<Label htmlFor="mail-display">{t("mail.dialog.displayName")}</Label>
						<Input
							id="mail-display"
							value={displayName}
							maxLength={MAIL_DISPLAY_NAME_MAX}
							placeholder={trimmedEmail || undefined}
							onChange={(e) => setDisplayName(e.target.value)}
						/>
					</div>

					<div className="flex flex-col gap-1.5">
						<Label>{t("mail.dialog.authKind")}</Label>
						<Select
							value={authKind}
							onValueChange={(v) => {
								if (v) setAuthKind(v as MailAuthKind);
							}}
						>
							<SelectTrigger className="w-full">
								<SelectValue>{t(`mail.authKinds.${authKind}`)}</SelectValue>
							</SelectTrigger>
							<SelectContent>
								<SelectItem value="app_password">
									{t("mail.authKinds.app_password")}
								</SelectItem>
								{/* A consent flow the administrator has not registered cannot
								    complete, so the mode is hidden rather than offered dead. */}
								{oauthOffered ? (
									<SelectItem value="oauth">
										{t("mail.authKinds.oauth")}
									</SelectItem>
								) : null}
							</SelectContent>
						</Select>
						<p className="text-xs text-muted-foreground">
							{t(`mail.dialog.authHints.${authKind}`)}
						</p>
					</div>

					<div className="flex flex-col gap-1.5">
						<Label htmlFor="mail-credential">
							{t(
								authKind === "oauth"
									? "mail.dialog.accessTokenLabel"
									: "mail.dialog.appPasswordLabel",
							)}
						</Label>
						<Input
							id="mail-credential"
							type="password"
							value={credential}
							autoComplete="new-password"
							placeholder={
								isEdit
									? t("mail.dialog.credentialPlaceholderEdit")
									: t("mail.dialog.credentialPlaceholderNew")
							}
							onChange={(e) => setCredential(e.target.value)}
						/>
						<p className="text-xs text-muted-foreground">
							{isEdit
								? t("mail.dialog.credentialKept")
								: t("mail.dialog.credentialSealed")}
						</p>
					</div>

					<div className="flex flex-col gap-1.5">
						<Label htmlFor="mail-username">{t("mail.dialog.username")}</Label>
						<Input
							id="mail-username"
							value={username}
							placeholder={trimmedEmail || undefined}
							onChange={(e) => setUsername(e.target.value)}
						/>
					</div>

					<div className="flex flex-col gap-1.5">
						<Label htmlFor="mail-folders">{t("mail.dialog.folders")}</Label>
						<Input
							id="mail-folders"
							value={folders}
							placeholder="INBOX"
							onChange={(e) => setFolders(e.target.value)}
						/>
						<p className="text-xs text-muted-foreground">
							{t("mail.dialog.foldersHint")}
						</p>
					</div>

					<div className="flex flex-col gap-1.5">
						<Label htmlFor="mail-body-window">
							{t("mail.dialog.bodyWindow")}
						</Label>
						<Input
							id="mail-body-window"
							type="number"
							min={0}
							max={MAIL_MAX_BODY_WINDOW}
							value={bodyWindow}
							onChange={(e) => setBodyWindow(e.target.value)}
						/>
						<p className="text-xs text-muted-foreground">
							{t("mail.dialog.bodyWindowHint")}
						</p>
					</div>

					<div className="flex items-center justify-between gap-3">
						<Label htmlFor="mail-allow-send" className="text-sm">
							{t("mail.dialog.allowSend")}
						</Label>
						<Switch
							id="mail-allow-send"
							checked={allowSend}
							onCheckedChange={setAllowSend}
						/>
					</div>

					{/* The preset already knows the hosts; this is where an
					    installation says otherwise — and the only place a generic
					    profile can be filled in at all. */}
					{hostFields ? (
						<div className="flex flex-col gap-3 rounded-xl border border-dashed p-3">
							<div className="grid grid-cols-2 gap-3">
								<Input
									aria-label={t("mail.dialog.imapHost")}
									value={imapHost}
									placeholder={t("mail.dialog.imapHost")}
									onChange={(e) => setImapHost(e.target.value)}
								/>
								<Input
									aria-label={t("mail.dialog.imapPort")}
									value={imapPort}
									placeholder="993"
									onChange={(e) => setImapPort(e.target.value)}
								/>
								<Input
									aria-label={t("mail.dialog.smtpHost")}
									value={smtpHost}
									placeholder={t("mail.dialog.smtpHost")}
									onChange={(e) => setSmtpHost(e.target.value)}
								/>
								<Input
									aria-label={t("mail.dialog.smtpPort")}
									value={smtpPort}
									placeholder="587"
									onChange={(e) => setSmtpPort(e.target.value)}
								/>
							</div>
						</div>
					) : (
						<button
							type="button"
							className="self-start text-xs font-medium text-muted-foreground underline underline-offset-4 hover:text-foreground"
							onClick={() => setShowHosts(true)}
						>
							{t("mail.dialog.editHosts")}
						</button>
					)}

					{error ? <p className="text-sm text-destructive">{error}</p> : null}

					<DialogFooter>
						<DialogClose
							render={
								<Button variant="outline" disabled={mutation.isPending} />
							}
						>
							{t("mail.dialog.cancel")}
						</DialogClose>
						<Button type="submit" disabled={mutation.isPending || !valid}>
							{mutation.isPending
								? t("mail.dialog.saving")
								: isEdit
									? t("mail.dialog.save")
									: t("mail.dialog.create")}
						</Button>
					</DialogFooter>
				</form>
			</DialogContent>
		</Dialog>
	);
}
