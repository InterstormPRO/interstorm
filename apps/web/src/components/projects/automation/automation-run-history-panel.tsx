import { useQuery } from "@tanstack/react-query";
import {
	CheckCircle2,
	ChevronDown,
	ChevronRight,
	Circle,
	XCircle,
} from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { LoadMoreSentinel } from "@/components/shared/load-more-sentinel";
import {
	type AutomationRun,
	type AutomationRunStep,
	automationRunStepsQueryOptions,
} from "@/lib/automation-api";
import { timeAgo } from "@/lib/time-ago";
import { cn } from "@/lib/utils";

interface AutomationRunHistoryPanelProps {
	projectId: string;
	automationId: string;
	runs: AutomationRun[];
	/** Paging state for the run list: older runs load on scroll or click. */
	pagination: {
		hasMore: boolean;
		isLoadingMore: boolean;
		isError?: boolean;
		onLoadMore: () => void;
	};
	nodeLabel: (nodeId: string) => string;
}

const RUN_STATUS_ICON = {
	running: Circle,
	completed: CheckCircle2,
	failed: XCircle,
};

const STEP_STATUS_ICON = {
	completed: CheckCircle2,
	failed: XCircle,
	skipped: Circle,
};

/** One degradation a step worked around, as the snapshot stored it. */
interface StepWarning {
	code: string;
	message: string;
}

/**
 * A block that succeeded with less than it wanted leaves its reasons in the
 * step's output snapshot as `{code, message}`; older runs wrote a bare string.
 * Both shapes end up here, and a missing code is not worth an empty bullet.
 */
function asStepWarning(entry: unknown): StepWarning | null {
	if (typeof entry === "string") return { code: entry, message: entry };
	if (!entry || typeof entry !== "object") return null;
	const record = entry as Record<string, unknown>;
	const code = typeof record.code === "string" ? record.code : "";
	const message = typeof record.message === "string" ? record.message : "";
	return code || message ? { code, message } : null;
}

function stepWarnings(step: AutomationRunStep): StepWarning[] {
	const raw = step.output_snapshot?.warnings;
	if (!Array.isArray(raw)) return [];
	const seen = new Set<string>();
	const out: StepWarning[] = [];
	for (const entry of raw) {
		const warning = asStepWarning(entry);
		if (!warning) continue;
		// A block can degrade the same way on several fields; one bullet per
		// distinct reason is what an admin has to read.
		const key = `${warning.code}|${warning.message}`;
		if (seen.has(key)) continue;
		seen.add(key);
		out.push(warning);
	}
	return out;
}

export function AutomationRunHistoryPanel({
	projectId,
	automationId,
	runs,
	pagination,
	nodeLabel,
}: AutomationRunHistoryPanelProps) {
	const { t } = useTranslation("projects");
	const { t: tCommon } = useTranslation("common");
	const [expandedRunId, setExpandedRunId] = useState<string | null>(null);

	if (runs.length === 0) {
		return (
			<div className="flex flex-1 items-center justify-center p-10 text-sm text-muted-foreground">
				{t("automation.runHistory.empty")}
			</div>
		);
	}

	return (
		<div className="flex-1 overflow-y-auto p-4 space-y-2">
			{runs.map((run) => {
				const Icon = RUN_STATUS_ICON[run.status];
				const expanded = expandedRunId === run.id;
				return (
					<div
						key={run.id}
						className="rounded-lg border border-border/60 bg-card overflow-hidden"
					>
						<button
							type="button"
							onClick={() => setExpandedRunId(expanded ? null : run.id)}
							className="flex w-full items-center gap-2 px-3 py-2.5 text-left hover:bg-muted/40"
						>
							{expanded ? (
								<ChevronDown className="size-3.5 shrink-0 text-muted-foreground" />
							) : (
								<ChevronRight className="size-3.5 shrink-0 text-muted-foreground" />
							)}
							<Icon
								className={cn(
									"size-3.5 shrink-0",
									run.status === "completed" && "text-success",
									run.status === "failed" && "text-destructive",
									run.status === "running" &&
										"text-muted-foreground animate-pulse",
								)}
							/>
							<span className="text-xs font-medium flex-1">
								{t(`automation.runHistory.status.${run.status}`)}
							</span>
							{/* The business key an external activation was deduplicated
							 * under: two deliveries of the same order id are the same run,
							 * and this is what makes that visible instead of looking like a
							 * missing row. */}
							{run.external_key && (
								<code
									title={t("automation.runHistory.externalKeyHint", {
										key: run.external_key,
									})}
									className="max-w-40 shrink-0 truncate rounded bg-muted px-1.5 py-0.5 text-[10px] text-muted-foreground"
								>
									{run.external_key}
								</code>
							)}
							<span className="text-xs text-muted-foreground">
								{t("automation.runHistory.startedAt", {
									time: timeAgo(run.started_at, tCommon),
								})}
							</span>
						</button>
						{expanded && (
							<RunSteps
								projectId={projectId}
								automationId={automationId}
								runId={run.id}
								nodeLabel={nodeLabel}
							/>
						)}
					</div>
				);
			})}
			<LoadMoreSentinel
				hasMore={pagination.hasMore}
				isLoadingMore={pagination.isLoadingMore}
				isError={pagination.isError}
				onLoadMore={pagination.onLoadMore}
			/>
		</div>
	);
}

function RunSteps({
	projectId,
	automationId,
	runId,
	nodeLabel,
}: {
	projectId: string;
	automationId: string;
	runId: string;
	nodeLabel: (nodeId: string) => string;
}) {
	const { t } = useTranslation("projects");
	const { data: steps = [], isLoading } = useQuery(
		automationRunStepsQueryOptions(projectId, automationId, runId),
	);

	if (isLoading) {
		return <div className="px-3 py-2 text-xs text-muted-foreground">…</div>;
	}

	return (
		<div className="border-t border-border/60 divide-y divide-border/40">
			{steps.map((step) => {
				const Icon = STEP_STATUS_ICON[step.status];
				const warnings = stepWarnings(step);
				return (
					<div key={step.id} className="px-3 py-2">
						<div className="flex items-center gap-2">
							<Icon
								className={cn(
									"size-3 shrink-0",
									step.status === "completed" && "text-success",
									step.status === "failed" && "text-destructive",
									step.status === "skipped" && "text-muted-foreground",
								)}
							/>
							<span className="text-xs flex-1 truncate">
								{nodeLabel(step.node_id)}
							</span>
							<span className="text-[10px] font-mono text-muted-foreground">
								{t(`automation.runHistory.stepStatus.${step.status}`)}
							</span>
						</div>
						{/* A step that succeeded with less than it wanted says so here:
							otherwise a rules-only parse looks like a silent gap in the
							document. Both texts are the server's own sentence, so they
							wrap instead of being truncated. */}
						{warnings.length > 0 ? (
							<ul className="mt-1 space-y-0.5 pl-5">
								{warnings.map((warning) => (
									<li
										key={`${warning.code}|${warning.message}`}
										className="text-[11px] break-words text-warning"
									>
										{t(`automation.runHistory.warning.${warning.code}`, {
											defaultValue: warning.message || warning.code,
										})}
									</li>
								))}
							</ul>
						) : null}
						{step.error ? (
							<p className="mt-1 text-[11px] break-words whitespace-pre-line text-destructive">
								{step.error}
							</p>
						) : null}
					</div>
				);
			})}
		</div>
	);
}
