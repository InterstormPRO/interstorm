import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Mail, Unlink } from "lucide-react";
import { useTranslation } from "react-i18next";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useProjectPermissions } from "@/hooks/use-project-permissions";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import {
	type MailTriageStatus,
	taskMailThreadsQueryOptions,
	unlinkMailThreadTask,
} from "@/lib/mail-api";
import { notifyError } from "@/lib/notify";
import { cn } from "@/lib/utils";
import { SectionHeading } from "./primitives";

const TRIAGE_TONES: Record<MailTriageStatus, string> = {
	new: "border-primary/40 bg-primary/10 text-primary",
	in_progress: "border-warning/40 bg-warning/10 text-warning",
	resolved: "border-success/40 bg-success/10 text-success",
	skipped: "border-border text-muted-foreground",
};

/**
 * The requests this task came from.
 *
 * The link is a thread's, not the task's, so the rows are read from the mail list
 * filtered by task — the same route the triage screen uses, and a task card never needs
 * its own endpoint.
 *
 * Closing the task resolves these requests; nothing here ever closes the task. That
 * asymmetry is the feature: a letter that turned into work is finished when the work is,
 * and finishing the work must not be undoable by a reply arriving later.
 */
export function MailThreadsSection({
	projectId,
	taskId,
}: {
	projectId: string;
	taskId: string;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const { hasProjectPermission } = useProjectPermissions(projectId);
	const canRead = hasProjectPermission("mail:read");
	const canWrite = hasProjectPermission("mail:write");

	const query = useQuery(
		taskMailThreadsQueryOptions(projectId, taskId, canRead),
	);
	const threads = query.data?.items ?? [];

	const unlinkMutation = useMutation({
		mutationFn: (threadId: string) => unlinkMailThreadTask(projectId, threadId),
		onSuccess: () => {
			void queryClient.invalidateQueries(
				taskMailThreadsQueryOptions(projectId, taskId, true),
			);
			void queryClient.invalidateQueries({
				queryKey: ["projects", projectId, "mail", "threads"],
			});
		},
		onError: (err: unknown) => {
			notifyError(
				err,
				getApiErrorCode(err) === ApiErrorCode.MailThreadNotFound
					? t("mail.task.errors.threadGone")
					: t("mail.task.errors.unlinkFailed"),
			);
		},
	});

	// A task without requests shows nothing at all: the section is a detour into the
	// mail, and an empty detour is noise on a card that already carries six sections.
	if (!canRead || query.isError || threads.length === 0) {
		return null;
	}

	return (
		<div className="space-y-3">
			<SectionHeading>{t("mail.task.title")}</SectionHeading>

			<div className="rounded-xl border border-border/25 bg-card/50 divide-y divide-border/15 overflow-hidden">
				{threads.map((thread) => (
					<div
						key={thread.id}
						className="group flex items-center gap-3 px-4 py-2.5"
					>
						<Mail
							className={cn(
								"size-3.5 shrink-0",
								thread.unread_count > 0
									? "text-primary"
									: "text-muted-foreground/40",
							)}
						/>
						<Link
							to="/projects/$projectId/mail/$threadId"
							params={{ projectId, threadId: thread.id }}
							className="min-w-0 flex-1 truncate text-sm text-foreground hover:text-primary transition-colors"
						>
							{thread.subject || t("mail.triage.noSubject")}
						</Link>
						<Badge
							variant="outline"
							className={cn(
								"shrink-0 text-xs",
								TRIAGE_TONES[thread.triage_status],
							)}
						>
							{t(`mail.triage.statuses.${thread.triage_status}`)}
						</Badge>
						{canWrite ? (
							<Button
								variant="ghost"
								size="icon-sm"
								className="shrink-0 opacity-0 group-hover:opacity-100 transition-opacity"
								title={t("mail.task.unlink")}
								aria-label={t("mail.task.unlink")}
								disabled={unlinkMutation.isPending}
								onClick={() => unlinkMutation.mutate(thread.id)}
							>
								<Unlink className="size-3.5" />
							</Button>
						) : null}
					</div>
				))}
			</div>
		</div>
	);
}
