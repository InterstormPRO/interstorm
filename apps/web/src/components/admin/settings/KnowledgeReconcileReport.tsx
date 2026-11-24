import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Loader2, RefreshCw } from "lucide-react";
import { useTranslation } from "react-i18next";

import { InlineNotice } from "@/components/shared/inline-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import { formatDate } from "@/lib/format-date";
import {
	knowledgeSyncReportQueryOptions,
	runKnowledgeReconcile,
} from "@/lib/knowledge-api";

/**
 * The reconcile report (task 4.6). The knowledge database has no foreign key
 * to the main one, so a deleted agent's bindings and a deleted project's
 * mirrors have to be found by a pass over both; this block is where an
 * administrator sees what the last pass removed, and where they can run one
 * without waiting for the periodic schedule.
 */
export function KnowledgeReconcileReport({ disabled }: { disabled: boolean }) {
	const { t } = useTranslation("admin");
	const queryClient = useQueryClient();
	const reportQuery = useQuery({
		...knowledgeSyncReportQueryOptions,
		enabled: !disabled,
	});
	const run = reportQuery.data ?? null;

	const runMutation = useMutation({
		mutationFn: runKnowledgeReconcile,
		onSuccess: (next) => {
			queryClient.setQueryData(knowledgeSyncReportQueryOptions.queryKey, next);
			void queryClient.invalidateQueries(knowledgeSyncReportQueryOptions);
		},
	});

	const failed = reportQuery.isError || runMutation.isError;

	return (
		<div className="flex flex-col gap-3 rounded-xl border p-4">
			<div className="flex flex-wrap items-start justify-between gap-2">
				<div className="min-w-0">
					<h4 className="text-sm font-semibold text-foreground">
						{t("settings.knowledge.report.title")}
					</h4>
					<p className="mt-0.5 max-w-2xl text-xs text-muted-foreground">
						{t("settings.knowledge.report.description")}
					</p>
				</div>
				<Button
					size="sm"
					variant="outline"
					disabled={disabled || runMutation.isPending}
					onClick={() => runMutation.mutate()}
				>
					{runMutation.isPending ? (
						<Loader2 className="size-4 animate-spin" />
					) : (
						<RefreshCw className="size-4" />
					)}
					{runMutation.isPending
						? t("settings.knowledge.report.running")
						: t("settings.knowledge.report.runNow")}
				</Button>
			</div>

			{failed ? (
				<InlineNotice tone="error">
					{getApiErrorCode(runMutation.error) === ApiErrorCode.KnowledgeDisabled
						? t("settings.knowledge.disabled")
						: t("settings.knowledge.report.loadFailed")}
				</InlineNotice>
			) : reportQuery.isPending ? (
				<div className="flex items-center gap-2 text-xs text-muted-foreground">
					<Spinner />
					{t("settings.knowledge.loading")}
				</div>
			) : run === null ? (
				<p className="text-xs text-muted-foreground">
					{t("settings.knowledge.report.never")}
				</p>
			) : (
				<div className="flex flex-col gap-2">
					<div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
						<Badge
							variant={run.status === "failed" ? "destructive" : "outline"}
						>
							{t(`settings.knowledge.report.statuses.${run.status}`)}
						</Badge>
						<span>
							{t("settings.knowledge.report.lastRun", {
								when: formatDate(run.started_at, {
									dateStyle: "medium",
									timeStyle: "short",
								}),
							})}
						</span>
					</div>

					{run.error ? (
						<InlineNotice tone="error">
							{t("settings.knowledge.report.failed", { error: run.error })}
						</InlineNotice>
					) : null}

					<dl className="grid grid-cols-1 gap-2 text-xs sm:grid-cols-3">
						<Count
							label={t("settings.knowledge.report.bindings")}
							value={run.orphan_bindings}
						/>
						<Count
							label={t("settings.knowledge.report.documents")}
							value={run.orphan_documents}
						/>
						<Count
							label={t("settings.knowledge.report.bases")}
							value={run.stale_base_links}
						/>
					</dl>

					<p className="text-xs text-muted-foreground">
						{run.orphan_bindings + run.orphan_documents + run.stale_base_links >
						0
							? t("settings.knowledge.report.findings", {
									bindings: run.orphan_bindings,
									documents: run.orphan_documents,
									bases: run.stale_base_links,
								})
							: t("settings.knowledge.report.clean")}
					</p>
				</div>
			)}
		</div>
	);
}

/** One count with its label; a zero is still shown, because "removed nothing"
 * is a useful answer for every one of the three. */
function Count({ label, value }: { label: string; value: number }) {
	return (
		<div className="rounded-lg border px-3 py-2">
			<dt className="text-muted-foreground">{label}</dt>
			<dd className="mt-0.5 text-sm font-semibold tabular-nums text-foreground">
				{value}
			</dd>
		</div>
	);
}
