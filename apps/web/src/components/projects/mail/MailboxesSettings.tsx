import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	Loader2,
	Mail,
	Pause,
	Pencil,
	Play,
	Plug,
	RefreshCw,
	ShieldAlert,
	Trash2,
} from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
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
import { Spinner } from "@/components/ui/spinner";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import {
	deleteMailbox,
	type Mailbox,
	type MailboxStatus,
	type MailSyncResult,
	type MailTestResult,
	mailboxesQueryOptions,
	mailOAuthStatusesQueryOptions,
	setMailboxStatus,
	syncMailbox,
	testMailbox,
} from "@/lib/mail-api";
import { notifyError } from "@/lib/notify";
import { MailboxDialog } from "./MailboxDialog";

/** What one "Check" or "Sync now" click left behind: the provider's
 * answer, or a request that never reached the server. */
type ProbeState =
	| { kind: "testing"; id: string }
	| { kind: "tested"; id: string; result: MailTestResult }
	| { kind: "syncing"; id: string }
	| { kind: "synced"; id: string; result: MailSyncResult }
	| { kind: "failed"; id: string };

/**
 * A project's team mailboxes. The rows are what the mail screens read and write
 * through, so this is where one is connected, checked, run once now, paused or
 * revoked.
 *
 * `canConnect` false renders the list without any of those controls: seeing which
 * addresses the project answers is mail:read, touching the connection is
 * mail:connect, and a member with only the first one still has to know where a
 * letter they are reading came from.
 */
export function MailboxesSettings({
	projectId,
	canConnect,
}: {
	projectId: string;
	canConnect: boolean;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const queryOptions = mailboxesQueryOptions(projectId);
	const mailboxesQuery = useQuery(queryOptions);

	const [formOpen, setFormOpen] = useState(false);
	const [editing, setEditing] = useState<Mailbox | null>(null);
	const [deleteTarget, setDeleteTarget] = useState<Mailbox | null>(null);
	const [deleteError, setDeleteError] = useState<string | null>(null);
	const [probe, setProbe] = useState<ProbeState | null>(null);

	// The connect dialog needs it to decide whether to offer the consent mode at
	// all, and it is a mail:connect question — so it is only asked by someone who
	// can open the dialog.
	const oauthStatuses = useQuery({
		...mailOAuthStatusesQueryOptions(projectId),
		enabled: canConnect && formOpen,
	});

	const mailboxes = mailboxesQuery.data ?? [];

	/** A workspace-wide row is read-only in a project: only its own scope edits it. */
	const editable = (mailbox: Mailbox) =>
		canConnect && mailbox.project_id === projectId;

	const invalidate = () => void queryClient.invalidateQueries(queryOptions);

	const statusMutation = useMutation({
		mutationFn: ({ id, status }: { id: string; status: MailboxStatus }) =>
			setMailboxStatus(projectId, id, status),
		onSuccess: invalidate,
		onError: (err: unknown) =>
			notifyError(
				err,
				getApiErrorCode(err) === ApiErrorCode.MailStatusInvalid
					? t("mail.errors.statusInvalid")
					: t("mail.errors.statusFailed"),
			),
	});

	const deleteMutation = useMutation({
		mutationFn: (id: string) => deleteMailbox(projectId, id),
		onSuccess: () => {
			setDeleteTarget(null);
			invalidate();
		},
		onError: () => setDeleteError(t("mail.errors.deleteFailed")),
	});

	async function runTest(mailbox: Mailbox) {
		setProbe({ kind: "testing", id: mailbox.id });
		try {
			const result = await testMailbox(projectId, mailbox.id);
			setProbe({ kind: "tested", id: mailbox.id, result });
			// A pass that reached the provider can clear the row's own error.
			invalidate();
		} catch {
			setProbe({ kind: "failed", id: mailbox.id });
		}
	}

	async function runSync(mailbox: Mailbox) {
		setProbe({ kind: "syncing", id: mailbox.id });
		try {
			const result = await syncMailbox(projectId, mailbox.id);
			setProbe({ kind: "synced", id: mailbox.id, result });
			invalidate();
		} catch {
			setProbe({ kind: "failed", id: mailbox.id });
		}
	}

	return (
		<div className="flex flex-col gap-4">
			<div className="flex flex-wrap items-start justify-between gap-3">
				<div>
					<h2 className="text-base font-semibold text-foreground">
						{t("mail.title")}
					</h2>
					<p className="mt-0.5 max-w-2xl text-sm text-muted-foreground">
						{t("mail.description")}
					</p>
				</div>
				{canConnect ? (
					<Button
						size="sm"
						onClick={() => {
							setEditing(null);
							setFormOpen(true);
						}}
					>
						<Mail className="size-4" />
						{t("mail.connect")}
					</Button>
				) : null}
			</div>

			{mailboxesQuery.isPending ? (
				<div className="flex items-center gap-2 py-6 text-sm text-muted-foreground">
					<Spinner />
					{t("mail.loading")}
				</div>
			) : mailboxesQuery.isError ? (
				<InlineNotice tone="error">{t("mail.loadFailed")}</InlineNotice>
			) : mailboxes.length === 0 ? (
				<div className="rounded-xl border border-dashed p-8 text-center">
					<Mail className="mx-auto size-6 text-muted-foreground" />
					<p className="mt-2 text-sm font-medium text-foreground">
						{t("mail.emptyTitle")}
					</p>
					<p className="mx-auto mt-1 max-w-md text-xs text-muted-foreground">
						{t("mail.emptyDescription")}
					</p>
				</div>
			) : (
				<ul className="flex flex-col gap-2">
					{mailboxes.map((mailbox) => {
						const busy = probe?.id === mailbox.id;
						const shown = busy ? probe : null;
						return (
							<li
								key={mailbox.id}
								className="flex flex-col gap-2 rounded-xl border p-3"
							>
								<div className="flex flex-wrap items-start justify-between gap-3">
									<div className="min-w-0">
										<div className="flex flex-wrap items-center gap-2">
											<span className="truncate text-sm font-medium text-foreground">
												{mailbox.display_name || mailbox.email}
											</span>
											<Badge variant="secondary">
												{t(`mail.providers.${mailbox.provider}`)}
											</Badge>
											<Badge variant="outline">
												{t(`mail.statuses.${mailbox.status}`)}
											</Badge>
											{mailbox.project_id === null ? (
												<Badge variant="outline">{t("mail.sharedBadge")}</Badge>
											) : null}
											{!mailbox.has_credential ? (
												<Badge variant="destructive">
													{t("mail.needsCredentialBadge")}
												</Badge>
											) : null}
											{!mailbox.allow_send ? (
												<Badge variant="outline">
													{t("mail.receiveOnlyBadge")}
												</Badge>
											) : null}
										</div>
										<p className="mt-1 text-xs text-muted-foreground">
											{mailbox.email} · {mailbox.imap_host}:{mailbox.imap_port}{" "}
											· {mailbox.smtp_host}:{mailbox.smtp_port}
										</p>
										<p className="mt-0.5 text-xs text-muted-foreground">
											{mailbox.last_sync_at
												? t("mail.lastSync", {
														at: new Date(mailbox.last_sync_at).toLocaleString(),
													})
												: t("mail.neverSynced")}
											{mailbox.consecutive_failures > 0
												? ` · ${t("mail.failures", { count: mailbox.consecutive_failures })}`
												: ""}
										</p>
										{mailbox.last_error ? (
											<p className="mt-0.5 max-w-xl text-xs break-words text-destructive/80">
												{mailbox.last_error}
											</p>
										) : null}
									</div>

									<div className="flex flex-wrap items-center gap-1">
										{canConnect ? (
											<>
												<Button
													variant="outline"
													size="sm"
													disabled={shown?.kind === "testing"}
													onClick={() => void runTest(mailbox)}
												>
													{shown?.kind === "testing" ? (
														<Loader2 className="size-3.5 animate-spin" />
													) : (
														<Plug className="size-3.5" />
													)}
													{t("mail.test")}
												</Button>
												<Button
													variant="outline"
													size="sm"
													disabled={shown?.kind === "syncing"}
													onClick={() => void runSync(mailbox)}
												>
													{shown?.kind === "syncing" ? (
														<Loader2 className="size-3.5 animate-spin" />
													) : (
														<RefreshCw className="size-3.5" />
													)}
													{t("mail.syncNow")}
												</Button>
											</>
										) : null}
										{editable(mailbox) ? (
											<>
												{mailbox.status === "active" ? (
													<Button
														variant="ghost"
														size="sm"
														onClick={() =>
															statusMutation.mutate({
																id: mailbox.id,
																status: "frozen",
															})
														}
													>
														<Pause className="size-3.5" />
														{t("mail.pause")}
													</Button>
												) : (
													<Button
														variant="ghost"
														size="sm"
														onClick={() =>
															statusMutation.mutate({
																id: mailbox.id,
																status: "active",
															})
														}
													>
														<Play className="size-3.5" />
														{t("mail.resume")}
													</Button>
												)}
												{mailbox.status !== "revoked" ? (
													<Button
														variant="ghost"
														size="sm"
														onClick={() =>
															statusMutation.mutate({
																id: mailbox.id,
																status: "revoked",
															})
														}
													>
														<ShieldAlert className="size-3.5" />
														{t("mail.revoke")}
													</Button>
												) : null}
												<Button
													variant="outline"
													size="sm"
													onClick={() => {
														setEditing(mailbox);
														setFormOpen(true);
													}}
												>
													<Pencil className="size-3.5" />
													{t("mail.edit")}
												</Button>
												<Button
													variant="ghost"
													size="icon-sm"
													className="text-destructive hover:bg-destructive/10 hover:text-destructive"
													title={t("mail.deleteTitle")}
													aria-label={t("mail.deleteTitle")}
													onClick={() => {
														setDeleteError(null);
														setDeleteTarget(mailbox);
													}}
												>
													<Trash2 className="size-4" />
												</Button>
											</>
										) : null}
									</div>
								</div>

								{shown?.kind === "tested" ? (
									shown.result.ok ? (
										<InlineNotice tone="info">
											{shown.result.send_ready
												? t("mail.testOk", {
														folders: shown.result.folders.join(", "),
													})
												: t("mail.testReadsOnly", {
														detail: shown.result.send_detail ?? "",
													})}
										</InlineNotice>
									) : (
										<InlineNotice tone="error">
											{t("mail.testFailed", {
												error: shown.result.error ?? "",
											})}
										</InlineNotice>
									)
								) : shown?.kind === "synced" ? (
									<InlineNotice tone={shown.result.frozen ? "error" : "info"}>
										{shown.result.frozen
											? t("mail.syncFrozen")
											: t("mail.syncDone", {
													letters: shown.result.letters,
													threads: shown.result.threads,
													reopened: shown.result.reopened,
													bodyless: shown.result.bodyless,
												})}
									</InlineNotice>
								) : shown?.kind === "failed" ? (
									<InlineNotice tone="error">
										{t("mail.testRequestFailed")}
									</InlineNotice>
								) : null}
							</li>
						);
					})}
				</ul>
			)}

			<MailboxDialog
				open={formOpen}
				mailbox={editing ?? undefined}
				projectId={projectId}
				oauthProviders={oauthStatuses.data ?? {}}
				onOpenChange={(open) => {
					setFormOpen(open);
					if (!open) setEditing(null);
				}}
			/>

			<Dialog
				open={deleteTarget !== null}
				onOpenChange={(open) => {
					if (!open && !deleteMutation.isPending) setDeleteTarget(null);
				}}
			>
				<DialogContent className="sm:max-w-sm">
					<DialogHeader>
						<DialogTitle>{t("mail.deleteTitle")}</DialogTitle>
						<DialogDescription>
							{deleteTarget
								? t("mail.deleteDescription", { email: deleteTarget.email })
								: null}
						</DialogDescription>
					</DialogHeader>
					{deleteError ? (
						<p className="text-sm text-destructive">{deleteError}</p>
					) : null}
					<DialogFooter>
						<DialogClose
							render={
								<Button variant="outline" disabled={deleteMutation.isPending} />
							}
						>
							{t("mail.cancel")}
						</DialogClose>
						<Button
							variant="destructive"
							disabled={deleteMutation.isPending}
							onClick={() => {
								if (deleteTarget) deleteMutation.mutate(deleteTarget.id);
							}}
						>
							<Trash2 className="size-4" />
							{deleteMutation.isPending
								? t("mail.deleting")
								: t("mail.confirmDelete")}
						</Button>
					</DialogFooter>
				</DialogContent>
			</Dialog>
		</div>
	);
}
