import { useQuery } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { MailOutbox } from "@/components/projects/mail/mail-outbox";
import { MailTriage } from "@/components/projects/mail/mail-triage";
import { Button } from "@/components/ui/button";
import { useProjectPermissions } from "@/hooks/use-project-permissions";
import { mailboxesQueryOptions } from "@/lib/mail-api";

/** What the page shows: the pile to work through, or the record of what went out. */
type MailView = "requests" | "sending";

const VIEWS: MailView[] = ["requests", "sending"];

export const Route = createFileRoute(
	"/_authenticated/projects/$projectId/mail/",
)({
	// In the URL rather than in component state, so a teammate's link to
	// `?view=sending` lands on the send ledger and the back button returns to the tab
	// the person came from.
	validateSearch: (search: Record<string, unknown>): { view: MailView } => ({
		view: search.view === "sending" ? "sending" : "requests",
	}),
	component: MailIndexPage,
});

function MailIndexPage() {
	const { t } = useTranslation("projects");
	const { projectId } = Route.useParams();
	const { view } = Route.useSearch();
	const navigate = Route.useNavigate();
	const { hasProjectPermission } = useProjectPermissions(projectId);
	const canRead = hasProjectPermission("mail:read");

	// Only the ledger needs the mailbox list here — the queue fetches the same cache
	// entry itself, for its own filter.
	const mailboxesQuery = useQuery({
		...mailboxesQueryOptions(projectId),
		enabled: canRead && view === "sending",
	});

	return (
		<div className="flex flex-col gap-4">
			<div className="flex items-center gap-1">
				{VIEWS.map((value) => (
					<Button
						key={value}
						size="sm"
						variant={value === view ? "secondary" : "ghost"}
						onClick={() =>
							navigate({
								search: (prev) => ({ ...prev, view: value }),
							})
						}
					>
						{t(`mail.tabs.${value}`)}
					</Button>
				))}
			</div>

			{view === "sending" ? (
				<MailOutbox
					projectId={projectId}
					mailboxes={mailboxesQuery.data ?? []}
				/>
			) : (
				<MailTriage projectId={projectId} />
			)}
		</div>
	);
}
