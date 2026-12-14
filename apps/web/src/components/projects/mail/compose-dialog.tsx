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
import { Textarea } from "@/components/ui/textarea";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import {
	MAIL_SUBJECT_MAX,
	type Mailbox,
	mailboxesQueryOptions,
	newMailIdempotencyKey,
	sendMail,
} from "@/lib/mail-api";

/** One address per line or comma, the way people paste a recipient list. */
function parseAddresses(raw: string): string[] {
	return raw
		.split(/[\s,;]+/)
		.map((addr) => addr.trim())
		.filter(Boolean);
}

/**
 * A letter that starts its own request: no thread, no reply, one mailbox chosen from
 * the ones the project answers from.
 *
 * The send is queued rather than delivered (the ledger says when the provider took
 * it), so a successful save means "принято к отправке" and not "доставлено" — the
 * dialog says so, because a person who pressed Отправить next to a dead SMTP port
 * has to know whether to try again.
 */
export function ComposeDialog({
	projectId,
	mailboxes,
	open,
	onOpenChange,
}: {
	projectId: string;
	mailboxes: Mailbox[];
	open: boolean;
	onOpenChange: (open: boolean) => void;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();

	const sendable = mailboxes.filter(
		(m) => m.allow_send && m.status !== "revoked",
	);
	const [mailboxId, setMailboxId] = useState("");
	const [to, setTo] = useState("");
	const [cc, setCc] = useState("");
	const [subject, setSubject] = useState("");
	const [text, setText] = useState("");
	const [error, setError] = useState<string | null>(null);
	// One key per dialog, kept through a failed attempt: the same click retried is
	// the same send, so a nervous second press cannot mail a client twice.
	const [idempotencyKey, setIdempotencyKey] = useState("");

	// The preset list only matters the moment the dialog opens; re-seeding on every
	// refetch of the mailboxes would wipe what a person is halfway through typing.
	// biome-ignore lint/correctness/useExhaustiveDependencies: reset on open
	useEffect(() => {
		if (!open) return;
		setMailboxId(sendable[0]?.id ?? "");
		setTo("");
		setCc("");
		setSubject("");
		setText("");
		setError(null);
		setIdempotencyKey(newMailIdempotencyKey());
	}, [open]);

	const toList = parseAddresses(to);
	const valid =
		mailboxId !== "" && toList.length > 0 && subject.trim().length > 0;

	const mutation = useMutation({
		mutationFn: () =>
			sendMail(projectId, {
				mailbox_id: mailboxId,
				to: toList,
				cc: parseAddresses(cc),
				subject: subject.trim(),
				text,
				idempotency_key: idempotencyKey,
			}),
		onSuccess: () => {
			void queryClient.invalidateQueries(mailboxesQueryOptions(projectId));
			onOpenChange(false);
		},
		onError: (err: unknown) => {
			switch (getApiErrorCode(err)) {
				case ApiErrorCode.MailSendRefused:
					setError(t("mail.compose.errors.sendRefused"));
					break;
				case ApiErrorCode.MailboxRevoked:
					setError(t("mail.compose.errors.revoked"));
					break;
				case ApiErrorCode.MailAuthFailed:
					setError(t("mail.compose.errors.authFailed"));
					break;
				case ApiErrorCode.MailUnreachable:
					setError(t("mail.compose.errors.unreachable"));
					break;
				case ApiErrorCode.MailInvalid:
					setError(t("mail.compose.errors.invalid"));
					break;
				default:
					setError(t("mail.compose.errors.generic"));
			}
		},
	});

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="sm:max-w-xl">
				<DialogHeader>
					<DialogTitle>{t("mail.compose.title")}</DialogTitle>
					<DialogDescription>{t("mail.compose.description")}</DialogDescription>
				</DialogHeader>

				{sendable.length === 0 ? (
					<p className="rounded-lg border border-dashed px-4 py-6 text-center text-sm text-muted-foreground">
						{t("mail.compose.noMailbox")}
					</p>
				) : (
					<form
						className="flex flex-col gap-4 py-2"
						onSubmit={(e) => {
							e.preventDefault();
							if (!valid || mutation.isPending) return;
							mutation.mutate();
						}}
					>
						<div className="flex flex-col gap-1.5">
							<Label>{t("mail.compose.from")}</Label>
							<Select
								value={mailboxId}
								onValueChange={(v) => {
									if (v) setMailboxId(v);
								}}
							>
								<SelectTrigger className="w-full">
									<SelectValue />
								</SelectTrigger>
								<SelectContent>
									{sendable.map((mailbox) => (
										<SelectItem key={mailbox.id} value={mailbox.id}>
											{mailbox.display_name
												? `${mailbox.display_name} — ${mailbox.email}`
												: mailbox.email}
										</SelectItem>
									))}
								</SelectContent>
							</Select>
						</div>

						<div className="flex flex-col gap-1.5">
							<Label htmlFor="compose-to">{t("mail.compose.to")}</Label>
							<Input
								id="compose-to"
								value={to}
								autoComplete="off"
								placeholder="client@example.com, partner@example.com"
								onChange={(e) => setTo(e.target.value)}
							/>
						</div>

						<div className="flex flex-col gap-1.5">
							<Label htmlFor="compose-cc">{t("mail.compose.cc")}</Label>
							<Input
								id="compose-cc"
								value={cc}
								autoComplete="off"
								onChange={(e) => setCc(e.target.value)}
							/>
						</div>

						<div className="flex flex-col gap-1.5">
							<Label htmlFor="compose-subject">
								{t("mail.compose.subject")}
							</Label>
							<Input
								id="compose-subject"
								value={subject}
								maxLength={MAIL_SUBJECT_MAX}
								onChange={(e) => setSubject(e.target.value)}
							/>
						</div>

						<div className="flex flex-col gap-1.5">
							<Label htmlFor="compose-text">{t("mail.compose.body")}</Label>
							<Textarea
								id="compose-text"
								value={text}
								rows={10}
								className="font-sans"
								onChange={(e) => setText(e.target.value)}
							/>
						</div>

						{error ? <p className="text-sm text-destructive">{error}</p> : null}

						<DialogFooter>
							<DialogClose
								render={
									<Button variant="outline" disabled={mutation.isPending} />
								}
							>
								{t("mail.compose.cancel")}
							</DialogClose>
							<Button type="submit" disabled={mutation.isPending || !valid}>
								{mutation.isPending
									? t("mail.compose.sending")
									: t("mail.compose.send")}
							</Button>
						</DialogFooter>
					</form>
				)}
			</DialogContent>
		</Dialog>
	);
}
