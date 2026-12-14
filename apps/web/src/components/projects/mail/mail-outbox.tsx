import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { AlertCircle, Check, Clock, Mail, RefreshCw, Send } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { NoPermissionState } from "@/components/shared/no-permission-state";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
	Select,
	SelectContent,
	SelectItem,
	SelectTrigger,
	SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { isForbiddenError } from "@/lib/api-error";
import { formatDate } from "@/lib/format-date";
import { type MailOutboxStatus, mailOutboxQueryOptions } from "@/lib/mail-api";
import { cn } from "@/lib/utils";

const OUTBOX_TONES: Record<MailOutboxStatus, string> = {
	queued: "border-warning/40 bg-warning/10 text-warning",
	sent: "border-success/40 bg-success/10 text-success",
	failed: "border-destructive/40 bg-destructive/10 text-destructive",
};

function OutboxIcon(status: MailOutboxStatus) {
	if (status === "sent") return Check;
	if (status === "failed") return AlertCircle;
	return Clock;
}

/**
 * The send ledger of one mailbox: every letter this project tried to mail, with what
 * the provider answered.
 *
 * A thread already shows the letters it holds, so this screen exists for the two
 * things a thread cannot show — a send that never became a letter (rejected by the
 * provider, or still queued because the sender was unreachable) and the retry count
 * behind it.
 */
export function MailOutbox({
	projectId,
	mailboxes,
}: {
	projectId: string;
	mailboxes: { id: string; email: string; display_name: string }[];
}) {
	const { t } = useTranslation("projects");
	// The ledger is per mailbox, so one has to be picked: the first by default, and a
	// mailbox that disappears mid-view falls back to the list's new head instead of
	// leaving the screen asking for a row that is gone.
	const [picked, setPicked] = useState<string | undefined>(undefined);
	const mailboxId =
		picked && mailboxes.some((m) => m.id === picked)
			? picked
			: mailboxes[0]?.id;

	const query = useQuery({
		...mailOutboxQueryOptions(projectId, mailboxId ?? ""),
		enabled: !!mailboxId,
	});
	const entries = query.data ?? [];

	if (mailboxes.length === 0) {
		return (
			<div className="flex flex-col items-center justify-center gap-2 rounded-xl border border-dashed py-16 text-center">
				<Mail className="size-8 text-muted-foreground/50" />
				<p className="text-sm font-medium">
					{t("mail.triage.noMailbox.title")}
				</p>
				<p className="max-w-sm text-xs text-muted-foreground">
					{t("mail.triage.noMailbox.description")}
				</p>
			</div>
		);
	}

	const noPermission = query.isError && isForbiddenError(query.error);

	return (
		<div className="flex flex-col gap-4">
			<div className="flex flex-wrap items-center gap-2">
				<Select
					value={mailboxId ?? ""}
					onValueChange={(value) => {
						if (value) setPicked(value);
					}}
				>
					<SelectTrigger
						className="w-52"
						aria-label={t("mail.outbox.mailboxFilter")}
					>
						<SelectValue>
							{mailboxes.find((m) => m.id === mailboxId)?.display_name ||
								mailboxes.find((m) => m.id === mailboxId)?.email ||
								t("mail.outbox.mailboxFilter")}
						</SelectValue>
					</SelectTrigger>
					<SelectContent>
						{mailboxes.map((mailbox) => (
							<SelectItem key={mailbox.id} value={mailbox.id}>
								{mailbox.display_name || mailbox.email}
							</SelectItem>
						))}
					</SelectContent>
				</Select>
				<Button
					variant="outline"
					size="sm"
					className="gap-1.5"
					disabled={!mailboxId || query.isFetching}
					onClick={() => void query.refetch()}
				>
					<RefreshCw
						className={cn("size-3.5", query.isFetching && "animate-spin")}
					/>
					{t("mail.outbox.refresh")}
				</Button>
			</div>

			{noPermission ? (
				<NoPermissionState
					icon={Send}
					title={t("mail.triage.noPermission.title")}
					description={t("mail.triage.noPermission.description")}
				/>
			) : query.isPending ? (
				<div className="flex flex-col gap-2">
					{Array.from({ length: 3 }).map((_, i) => (
						// biome-ignore lint/suspicious/noArrayIndexKey: skeleton
						<Skeleton key={i} className="h-16 rounded-xl" />
					))}
				</div>
			) : query.isError ? (
				<p className="rounded-xl border border-dashed px-4 py-10 text-center text-sm text-muted-foreground">
					{t("mail.outbox.loadFailed")}
				</p>
			) : entries.length === 0 ? (
				<div className="flex flex-col items-center justify-center gap-2 rounded-xl border border-dashed py-16 text-center">
					<Send className="size-8 text-muted-foreground/50" />
					<p className="text-sm font-medium">{t("mail.outbox.empty.title")}</p>
					<p className="max-w-sm text-xs text-muted-foreground">
						{t("mail.outbox.empty.description")}
					</p>
				</div>
			) : (
				<ul className="flex flex-col gap-1.5">
					{entries.map((entry) => {
						const Icon = OutboxIcon(entry.status);
						const row = (
							<div className="flex flex-col gap-1 rounded-xl border border-border/60 bg-card px-4 py-3">
								<div className="flex items-start justify-between gap-3">
									<div className="flex min-w-0 items-center gap-2">
										<Icon
											className={cn(
												"size-4 shrink-0",
												entry.status === "failed"
													? "text-destructive"
													: "text-muted-foreground/60",
											)}
										/>
										<span className="truncate text-sm font-medium">
											{entry.subject || t("mail.triage.noSubject")}
										</span>
									</div>
									<span className="shrink-0 text-xs text-muted-foreground">
										{formatDate(entry.updated_at, {
											month: "short",
											day: "numeric",
											hour: "2-digit",
											minute: "2-digit",
										})}
									</span>
								</div>
								<div className="flex flex-wrap items-center gap-2 pl-6 text-xs text-muted-foreground">
									<Badge
										variant="outline"
										className={cn("text-xs", OUTBOX_TONES[entry.status])}
									>
										{t(`mail.outbox.statuses.${entry.status}`)}
									</Badge>
									<span className="truncate">
										{entry.to_addrs.join(", ") || "—"}
									</span>
									{entry.attempts > 1 ? (
										<span>
											{t("mail.outbox.attempts", { count: entry.attempts })}
										</span>
									) : null}
								</div>
								{entry.last_error ? (
									<p className="pl-6 text-xs break-words text-destructive/80">
										{entry.last_error}
									</p>
								) : null}
							</div>
						);
						return (
							<li key={entry.id}>
								{entry.thread_id ? (
									<Link
										to="/projects/$projectId/mail/$threadId"
										params={{ projectId, threadId: entry.thread_id }}
									>
										{row}
									</Link>
								) : (
									row
								)}
							</li>
						);
					})}
				</ul>
			)}
		</div>
	);
}
