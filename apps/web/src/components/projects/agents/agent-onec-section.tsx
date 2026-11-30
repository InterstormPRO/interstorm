import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Boxes, ExternalLink } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { InlineNotice } from "@/components/shared/inline-notice";
import { Badge } from "@/components/ui/badge";
import { Checkbox } from "@/components/ui/checkbox";
import { Spinner } from "@/components/ui/spinner";
import { useEffectiveActions } from "@/hooks/use-effective-actions";
import {
	agentOnecBindingsQueryOptions,
	onecConnectionsQueryOptions,
	setAgentOnecBindings,
} from "@/lib/onec-connections-api";

interface AgentOnecSectionProps {
	/** Absent for a global agent. */
	projectId?: string;
	agentId: string;
	/** Whether the viewer may change the agent (`agents:write`). */
	canWrite: boolean;
}

/**
 * Which workspace 1C publications this agent may read. The binding lives on
 * the agent — a publication does not know its agents — and it is the whole
 * authorization story for the onec_* tools: an agent that is not bound to a
 * publication gets a 404 from it, so it cannot even learn that it exists.
 *
 * The read-only guarantee is not a setting here either: the connector has no
 * write method at all and only issues OData GET requests.
 */
export function AgentOnecSection({
	projectId,
	agentId,
	canWrite,
}: AgentOnecSectionProps) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	// A project agent's publications live in that project's settings
	// (connections:*); a global agent's are workspace-wide (settings:*).
	const { has } = useEffectiveActions(projectId);
	const canManage = has(projectId ? "connections:write" : "settings:write");
	const [error, setError] = useState<string | null>(null);

	const connectionsQuery = useQuery(onecConnectionsQueryOptions(projectId));
	const bindingsQueryOptions = agentOnecBindingsQueryOptions(
		agentId,
		projectId,
	);
	const bindingsQuery = useQuery(bindingsQueryOptions);

	const bound = new Set(
		(bindingsQuery.data ?? [])
			.filter((b) => b.enabled)
			.map((b) => b.connection_id),
	);
	const connections = connectionsQuery.data ?? [];

	const mutation = useMutation({
		mutationFn: (connectionId: string) => {
			const next = new Set(bound);
			if (next.has(connectionId)) {
				next.delete(connectionId);
			} else {
				next.add(connectionId);
			}
			return setAgentOnecBindings(agentId, [...next], projectId);
		},
		onSuccess: (items) => {
			setError(null);
			queryClient.setQueryData(bindingsQueryOptions.queryKey, items);
		},
		onError: () => setError(t("agents.detail.onec.saveFailed")),
	});

	const loading = connectionsQuery.isPending || bindingsQuery.isPending;

	return (
		<section className="mx-auto flex w-full max-w-3xl flex-col gap-3 border-t pt-4">
			<header>
				<h3 className="text-sm font-semibold text-foreground">
					{t("agents.detail.onec.title")}
				</h3>
				<p className="mt-0.5 text-sm text-muted-foreground">
					{t("agents.detail.onec.description")}
				</p>
			</header>

			{canManage ? (
				projectId ? (
					<Link
						to="/projects/$projectId/settings"
						params={{ projectId }}
						hash="data"
						className="inline-flex w-fit items-center gap-1 text-sm text-primary hover:underline"
					>
						<ExternalLink className="size-3.5" />
						{t("agents.detail.onec.manage")}
					</Link>
				) : (
					<Link
						to="/admin/settings"
						search={{ section: "connections" }}
						className="inline-flex w-fit items-center gap-1 text-sm text-primary hover:underline"
					>
						<ExternalLink className="size-3.5" />
						{t("agents.detail.onec.manage")}
					</Link>
				)
			) : null}

			{loading ? (
				<div className="flex items-center gap-2 py-4 text-sm text-muted-foreground">
					<Spinner />
					{t("agents.detail.onec.loading")}
				</div>
			) : connectionsQuery.isError || bindingsQuery.isError ? (
				<InlineNotice tone="error">
					{t("agents.detail.onec.loadFailed")}
				</InlineNotice>
			) : connections.length === 0 ? (
				<div className="rounded-xl border border-dashed p-6 text-center">
					<Boxes className="mx-auto size-6 text-muted-foreground" />
					<p className="mt-2 text-sm font-medium text-foreground">
						{t("agents.detail.onec.empty.title")}
					</p>
					<p className="mx-auto mt-1 max-w-md text-xs text-muted-foreground">
						{t("agents.detail.onec.empty.description")}
					</p>
				</div>
			) : (
				<div className="overflow-hidden rounded-xl border">
					{connections.map((connection) => {
						const checked = bound.has(connection.id);
						return (
							<label
								key={connection.id}
								className="flex cursor-pointer items-start gap-3 border-b border-border/60 p-3 last:border-b-0 hover:bg-muted/40 has-disabled:cursor-not-allowed"
							>
								<Checkbox
									className="mt-0.5"
									checked={checked}
									disabled={!canWrite || mutation.isPending}
									onCheckedChange={() => {
										if (!canWrite || mutation.isPending) return;
										mutation.mutate(connection.id);
									}}
								/>
								<span className="min-w-0 flex-1">
									<span className="flex flex-wrap items-center gap-2">
										<span className="truncate text-sm font-medium text-foreground">
											{connection.name}
										</span>
										<Badge variant="secondary">OData</Badge>
									</span>
									<span className="mt-0.5 block text-xs text-muted-foreground">
										{connection.url}
									</span>
									{connection.database ? (
										<span className="block text-xs text-muted-foreground">
											{connection.database}
										</span>
									) : null}
								</span>
							</label>
						);
					})}
				</div>
			)}

			{error ? <InlineNotice tone="error">{error}</InlineNotice> : null}

			<p className="text-xs text-muted-foreground">
				{t("agents.detail.onec.bindingNote")}
			</p>
		</section>
	);
}
