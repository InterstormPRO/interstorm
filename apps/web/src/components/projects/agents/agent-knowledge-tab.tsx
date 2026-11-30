import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { BookOpen, ExternalLink } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { InlineNotice } from "@/components/shared/inline-notice";
import { Checkbox } from "@/components/ui/checkbox";
import { Spinner } from "@/components/ui/spinner";
import { useEffectiveActions } from "@/hooks/use-effective-actions";
import {
	agentKnowledgeBindingsQueryOptions,
	knowledgeBasesQueryOptions,
	setAgentKnowledgeBindings,
} from "@/lib/knowledge-api";

import { AgentDatabasesSection } from "./agent-databases-section";
import { AgentOnecSection } from "./agent-onec-section";

interface KnowledgeTabProps {
	/** Absent for a global agent. */
	projectId?: string;
	agentId: string;
	/** Whether the viewer may change the agent (`agents:write`). */
	canWrite: boolean;
}

/**
 * Which workspace knowledge bases this agent may search. The binding lives on
 * the agent — a base does not know its agents — and it is the whole
 * authorization story for retrieval: an agent that is not bound to a base
 * cannot reach it, whether it searches automatically or via rag_search.
 */
export function KnowledgeTab({
	projectId,
	agentId,
	canWrite,
}: KnowledgeTabProps) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	// A project agent's bases live in that project's settings (connections:*);
	// a global agent's are workspace-wide (settings:*).
	const { has } = useEffectiveActions(projectId);
	const canManageBases = has(
		projectId ? "connections:write" : "settings:write",
	);
	const [error, setError] = useState<string | null>(null);

	const basesQuery = useQuery(knowledgeBasesQueryOptions(projectId));
	const bindingsQueryOptions = agentKnowledgeBindingsQueryOptions(
		agentId,
		projectId,
	);
	const bindingsQuery = useQuery(bindingsQueryOptions);

	const bound = new Set(
		(bindingsQuery.data ?? []).filter((b) => b.enabled).map((b) => b.kb_id),
	);
	const bases = basesQuery.data ?? [];

	const mutation = useMutation({
		mutationFn: (kbId: string) => {
			const next = new Set(bound);
			if (next.has(kbId)) {
				next.delete(kbId);
			} else {
				next.add(kbId);
			}
			return setAgentKnowledgeBindings(agentId, [...next], projectId);
		},
		onSuccess: (items) => {
			setError(null);
			queryClient.setQueryData(bindingsQueryOptions.queryKey, items);
		},
		onError: () => setError(t("agents.detail.knowledge.saveFailed")),
	});

	const loading = basesQuery.isPending || bindingsQuery.isPending;

	return (
		<div className="mx-auto flex w-full max-w-3xl flex-col gap-4">
			<header>
				<h3 className="text-sm font-semibold text-foreground">
					{t("agents.detail.knowledge.title")}
				</h3>
				<p className="mt-0.5 text-sm text-muted-foreground">
					{t("agents.detail.knowledge.description")}
				</p>
			</header>

			{canManageBases ? (
				projectId ? (
					<Link
						to="/projects/$projectId/settings"
						params={{ projectId }}
						hash="data"
						className="inline-flex w-fit items-center gap-1 text-sm text-primary hover:underline"
					>
						<ExternalLink className="size-3.5" />
						{t("agents.detail.knowledge.manage")}
					</Link>
				) : (
					<Link
						to="/admin/settings"
						search={{ section: "knowledge" }}
						className="inline-flex w-fit items-center gap-1 text-sm text-primary hover:underline"
					>
						<ExternalLink className="size-3.5" />
						{t("agents.detail.knowledge.manage")}
					</Link>
				)
			) : null}

			{loading ? (
				<div className="flex items-center gap-2 py-4 text-sm text-muted-foreground">
					<Spinner />
					{t("agents.detail.knowledge.loading")}
				</div>
			) : basesQuery.isError || bindingsQuery.isError ? (
				<InlineNotice tone="error">
					{t("agents.detail.knowledge.loadFailed")}
				</InlineNotice>
			) : bases.length === 0 ? (
				<div className="rounded-xl border border-dashed p-6 text-center">
					<BookOpen className="mx-auto size-6 text-muted-foreground" />
					<p className="mt-2 text-sm font-medium text-foreground">
						{t("agents.detail.knowledge.empty.title")}
					</p>
					<p className="mx-auto mt-1 max-w-md text-xs text-muted-foreground">
						{t("agents.detail.knowledge.empty.description")}
					</p>
				</div>
			) : (
				<div className="overflow-hidden rounded-xl border">
					{bases.map((kb) => {
						const checked = bound.has(kb.id);
						return (
							<label
								key={kb.id}
								className="flex cursor-pointer items-start gap-3 border-b border-border/60 p-3 last:border-b-0 hover:bg-muted/40 has-disabled:cursor-not-allowed"
							>
								<Checkbox
									className="mt-0.5"
									checked={checked}
									disabled={!canWrite || mutation.isPending}
									onCheckedChange={() => {
										if (!canWrite || mutation.isPending) return;
										mutation.mutate(kb.id);
									}}
								/>
								<span className="min-w-0 flex-1">
									<span className="block truncate text-sm font-medium text-foreground">
										{kb.name}
									</span>
									{kb.description ? (
										<span className="mt-0.5 block text-xs text-muted-foreground">
											{kb.description}
										</span>
									) : null}
									<span className="mt-0.5 block text-xs text-muted-foreground/80">
										{t("agents.detail.knowledge.counts", {
											count: kb.document_count,
											chunks: kb.chunk_count,
										})}
									</span>
								</span>
							</label>
						);
					})}
				</div>
			)}

			{error ? <InlineNotice tone="error">{error}</InlineNotice> : null}

			<p className="text-xs text-muted-foreground">
				{t("agents.detail.knowledge.bindingNote")}
			</p>

			<AgentDatabasesSection
				projectId={projectId}
				agentId={agentId}
				canWrite={canWrite}
			/>

			<AgentOnecSection
				projectId={projectId}
				agentId={agentId}
				canWrite={canWrite}
			/>
		</div>
	);
}
