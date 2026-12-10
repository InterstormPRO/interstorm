import { createFileRoute } from "@tanstack/react-router";

import { MailThreadView } from "@/components/projects/mail/mail-thread-view";

export const Route = createFileRoute(
	"/_authenticated/projects/$projectId/mail/$threadId",
)({
	// Opening a request is the read that clears its unread badge, and that happens in
	// the API's handler — so this route must not prefetch the thread in a loader, which
	// would mark it read for a person who only hovered the link and never saw it.
	component: MailThreadPage,
});

function MailThreadPage() {
	const { projectId, threadId } = Route.useParams();
	return <MailThreadView projectId={projectId} threadId={threadId} />;
}
