import { ConnectionsSettings } from "@/components/admin/settings/ConnectionsSettings";
import { KnowledgeSettings } from "@/components/admin/settings/KnowledgeSettings";
import { MailboxesSettings } from "@/components/projects/mail/MailboxesSettings";

/**
 * A project's data sources: knowledge bases, SQL databases, 1C publications and
 * team mailboxes. The workspace-wide rows are listed read-only, so a member sees
 * everything an agent can be bound to; the rows this project owns are created
 * and edited here by whoever holds connections:write.
 *
 * Mail has its own grant: connecting a shared mailbox hands the project an
 * address the whole team answers from, which is not what connections:write was
 * ever meant to cover.
 */
export function DataSourcesSettings({
	projectId,
	canWrite,
	canConnectMail,
}: {
	projectId: string;
	canWrite: boolean;
	canConnectMail: boolean;
}) {
	return (
		<div className="flex flex-col gap-8">
			<ConnectionsSettings projectId={projectId} canWrite={canWrite} />
			<KnowledgeSettings projectId={projectId} canWrite={canWrite} />
			<MailboxesSettings projectId={projectId} canConnect={canConnectMail} />
		</div>
	);
}
