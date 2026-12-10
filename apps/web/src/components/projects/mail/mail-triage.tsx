import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Inbox, Mail, MailOpen, Plus, Search } from "lucide-react";
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";

import { LoadMoreSentinel } from "@/components/shared/load-more-sentinel";
import { NoPermissionState } from "@/components/shared/no-permission-state";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
	Select,
	SelectContent,
	SelectItem,
	SelectTrigger,
	SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { useDebouncedCallback } from "@/hooks/use-debounced-callback";
import { useProjectPermissions } from "@/hooks/use-project-permissions";
import { isForbiddenError } from "@/lib/api-error";
import { formatDate } from "@/lib/format-date";
import {
	MAIL_THREAD_PAGE_SIZE,
	MAIL_TRIAGE_STATUSES,
	type MailTriageStatus,
	mailboxesQueryOptions,
	mailThreadsInfiniteQueryOptions,
} from "@/lib/mail-api";
import { cn } from "@/lib/utils";
import { ComposeDialog } from "./compose-dialog";

/** The filter chips: every triage state plus the whole pile. */
const STATUS_FILTERS: (MailTriageStatus | "all")[] = [
	"all",
	...MAIL_TRIAGE_STATUSES,
];

const TRIAGE_TONES: Record<MailTriageStatus, string> = {
	new: "border-primary/40 bg-primary/10 text-primary",
	in_progress: "border-warning/40 bg-warning/10 text-warning",
	resolved: "border-success/40 bg-success/10 text-success",
	skipped: "border-border text-muted-foreground",
};

/**
 * The service desk's queue: this project's requests, newest activity first, narrowed
 * by triage state, mailbox and a subject search.
 *
 * The list is deliberately thin — subject, mailbox, counts, age — because the row's
 * only job is to decide whether to open it. Everything a person acts on lives in the
 * thread itself.
 */
export function MailTriage({ projectId }: { projectId: string }) {
	const { t } = useTranslation("projects");
	const { hasProjectPermission, isLoading: isPermissionsLoading } =
		useProjectPermissions(projectId);
	const canRead = hasProjectPermission("mail:read");
	const canWrite = hasProjectPermission("mail:write");

	const [status, setStatus] = useState<MailTriageStatus | "all">("all");
	const [mailboxId, setMailboxId] = useState<string>("all");
	const [query, setQuery] = useState("");
	const [debouncedQuery, setDebouncedQuery] = useState("");
	const applyQuery = useDebouncedCallback(setDebouncedQuery, 250);
	const [composeOpen, setComposeOpen] = useState(false);

	const mailboxesQuery = useQuery({
		...mailboxesQueryOptions(projectId),
		enabled: canRead,
	});
	const mailboxes = mailboxesQuery.data ?? [];
	const mailboxName = useMemo(() => {
		const map = new Map(
			mailboxes.map((m) => [m.id, m.display_name || m.email]),
		);
		return (id: string) => map.get(id) ?? "";
	}, [mailboxes]);

	const filter = useMemo(
		() => ({
			status: status === "all" ? undefined : status,
			mailbox: mailboxId === "all" ? undefined : mailboxId,
			q: debouncedQuery.trim() || undefined,
			limit: MAIL_THREAD_PAGE_SIZE,
		}),
		[status, mailboxId, debouncedQuery],
	);

	const threadsQuery = useInfiniteQuery({
		...mailThreadsInfiniteQueryOptions(projectId, filter),
		enabled: canRead,
	});
	const threads = threadsQuery.data?.pages.flatMap((p) => p.items) ?? [];

	const noPermission =
		!isPermissionsLoading &&
		(!canRead ||
			(threadsQuery.isError && isForbiddenError(threadsQuery.error)));

	return (
		<div className="flex flex-col gap-4">
			<div className="flex flex-wrap items-center gap-2">
				<div className="flex flex-wrap items-center gap-1">
					{STATUS_FILTERS.map((value) => (
						<Button
							key={value}
							variant={value === status ? "secondary" : "ghost"}
							size="sm"
							onClick={() => setStatus(value)}
						>
							{value === "all"
								? t("mail.triage.filterAll")
								: t(`mail.triage.statuses.${value}`)}
						</Button>
					))}
				</div>

				<div className="ml-auto flex flex-wrap items-center gap-2">
					<Select
						value={mailboxId}
						onValueChange={(value) => {
							if (value) setMailboxId(value);
						}}
					>
						<SelectTrigger
							className="w-52"
							aria-label={t("mail.triage.mailboxFilter")}
						>
							<SelectValue>
								{mailboxId === "all"
									? t("mail.triage.allMailboxes")
									: mailboxName(mailboxId) || t("mail.triage.allMailboxes")}
							</SelectValue>
						</SelectTrigger>
						<SelectContent>
							<SelectItem value="all">
								{t("mail.triage.allMailboxes")}
							</SelectItem>
							{mailboxes.map((mailbox) => (
								<SelectItem key={mailbox.id} value={mailbox.id}>
									{mailbox.display_name || mailbox.email}
								</SelectItem>
							))}
						</SelectContent>
					</Select>

					<div className="relative">
						<Search className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
						<Input
							value={query}
							placeholder={t("mail.triage.searchPlaceholder")}
							aria-label={t("mail.triage.searchPlaceholder")}
							className="w-64 pl-8"
							onChange={(e) => {
								setQuery(e.target.value);
								applyQuery(e.target.value);
							}}
						/>
					</div>

					{canWrite ? (
						<Button
							size="sm"
							className="gap-1.5"
							onClick={() => setComposeOpen(true)}
						>
							<Plus className="size-3.5" />
							{t("mail.triage.compose")}
						</Button>
					) : null}
				</div>
			</div>

			{noPermission ? (
				<NoPermissionState
					icon={Mail}
					title={t("mail.triage.noPermission.title")}
					description={t("mail.triage.noPermission.description")}
				/>
			) : threadsQuery.isPending ? (
				<div className="flex flex-col gap-2">
					{Array.from({ length: 4 }).map((_, i) => (
						// biome-ignore lint/suspicious/noArrayIndexKey: skeleton
						<Skeleton key={i} className="h-20 rounded-xl" />
					))}
				</div>
			) : threadsQuery.isError ? (
				<p className="rounded-xl border border-dashed px-4 py-10 text-center text-sm text-muted-foreground">
					{t("mail.triage.loadFailed")}
				</p>
			) : mailboxes.length === 0 ? (
				<div className="flex flex-col items-center justify-center gap-3 rounded-xl border border-dashed py-16 text-center">
					<Mail className="size-8 text-muted-foreground/50" />
					<p className="text-sm font-medium">
						{t("mail.triage.noMailbox.title")}
					</p>
					<p className="max-w-sm text-xs text-muted-foreground">
						{t("mail.triage.noMailbox.description")}
					</p>
					<Link
						to="/projects/$projectId/settings"
						params={{ projectId }}
						hash="data"
						className={buttonVariants({ variant: "outline", size: "sm" })}
					>
						{t("mail.triage.noMailbox.openSettings")}
					</Link>
				</div>
			) : threads.length === 0 ? (
				<div className="flex flex-col items-center justify-center gap-2 rounded-xl border border-dashed py-16 text-center">
					<Inbox className="size-8 text-muted-foreground/50" />
					<p className="text-sm font-medium">{t("mail.triage.empty.title")}</p>
					<p className="max-w-sm text-xs text-muted-foreground">
						{t("mail.triage.empty.description")}
					</p>
				</div>
			) : (
				<ul className="flex flex-col gap-1.5">
					{threads.map((thread) => (
						<li key={thread.id}>
							<Link
								to="/projects/$projectId/mail/$threadId"
								params={{ projectId, threadId: thread.id }}
								className="flex flex-col gap-1 rounded-xl border border-border/60 bg-card px-4 py-3 transition-colors hover:border-border hover:bg-accent/40"
							>
								<div className="flex items-start justify-between gap-3">
									<div className="flex min-w-0 items-center gap-2">
										{thread.unread_count > 0 ? (
											<MailOpen className="size-4 shrink-0 text-primary" />
										) : (
											<Mail className="size-4 shrink-0 text-muted-foreground/50" />
										)}
										<span className="truncate text-sm font-medium">
											{thread.subject || t("mail.triage.noSubject")}
										</span>
									</div>
									<span className="shrink-0 text-xs text-muted-foreground">
										{formatDate(thread.last_message_at, {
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
										className={cn(
											"text-xs",
											TRIAGE_TONES[thread.triage_status],
										)}
									>
										{t(`mail.triage.statuses.${thread.triage_status}`)}
									</Badge>
									<span>{mailboxName(thread.mailbox_id)}</span>
									<span>·</span>
									<span>
										{t("mail.triage.messages", { count: thread.message_count })}
									</span>
									{thread.task_id ? (
										<span
											className={cn(
												"flex items-center gap-1",
												thread.triage_status === "resolved" && "text-success",
											)}
										>
											·{t("mail.triage.hasTask")}
										</span>
									) : null}
								</div>
							</Link>
						</li>
					))}
				</ul>
			)}

			<LoadMoreSentinel
				hasMore={!!threadsQuery.hasNextPage}
				isLoadingMore={threadsQuery.isFetchingNextPage}
				isError={threadsQuery.isFetchNextPageError}
				onLoadMore={() => void threadsQuery.fetchNextPage()}
			/>

			<ComposeDialog
				projectId={projectId}
				mailboxes={mailboxes}
				open={composeOpen}
				onOpenChange={setComposeOpen}
			/>
		</div>
	);
}
