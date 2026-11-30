import { ConnectionsSettings } from "@/components/admin/settings/ConnectionsSettings";
import { KnowledgeSettings } from "@/components/admin/settings/KnowledgeSettings";

/**
 * A project's data sources: knowledge bases, SQL databases and 1C
 * publications. The workspace-wide rows are listed read-only, so a member sees
 * everything an agent can be bound to; the rows this project owns are created
 * and edited here by whoever holds connections:write.
 */
export function DataSourcesSettings({
	projectId,
	canWrite,
}: {
	projectId: string;
	canWrite: boolean;
}) {
	return (
		<div className="flex flex-col gap-8">
			<ConnectionsSettings projectId={projectId} canWrite={canWrite} />
			<KnowledgeSettings projectId={projectId} canWrite={canWrite} />
		</div>
	);
}
