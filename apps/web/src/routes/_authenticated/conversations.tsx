import { createFileRoute } from "@tanstack/react-router";
import { ConversationsLayout } from "@/components/projects/agents/conversations-layout";
import { globalDialogsQueryOptions } from "@/lib/agent-api";

// Global sibling of routes/_authenticated/projects/$projectId/conversations —
// same UI (see components/projects/agents/conversations-layout.tsx), reused
// as-is, just with no projectId: lists the caller's own global-chat
// conversations (with global agents, from the home/admin pages) instead of
// one project's.
export const Route = createFileRoute("/_authenticated/conversations")({
	loader: async ({ context: { queryClient } }) => {
		// Dialogs are what this page opens on; the pre-dialog runs list is
		// fetched by the layout itself when it's selected.
		await queryClient.ensureInfiniteQueryData(globalDialogsQueryOptions());
	},
	component: () => <ConversationsLayout />,
});
