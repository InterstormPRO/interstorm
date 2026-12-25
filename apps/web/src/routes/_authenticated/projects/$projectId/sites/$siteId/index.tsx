import { useQuery } from "@tanstack/react-query";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { useCallback, useState } from "react";
import { useTranslation } from "react-i18next";

import { SiteStudio } from "@/components/projects/sites/studio/site-studio";
import { Skeleton } from "@/components/ui/skeleton";
import { useProjectPermissions } from "@/hooks/use-project-permissions";
import { siteQueryOptions } from "@/lib/site-api";

// The studio tab (sites studio plan, stage 1): preview + chat + page strip.
//
// Two pieces of state live in the URL rather than in the component: `?chat=`
// is the conversation on screen, so a reload or a pasted link keeps the thread
// the user was working in, and `?ask=` is a request handed over from another
// tab — «Translate with AI» from the content editor or «Edit with AI» from the
// page panel. A hand-off that navigates is more useful than one that scrolls a
// panel the user then has to find again.
export const Route = createFileRoute(
	"/_authenticated/projects/$projectId/sites/$siteId/",
)({
	validateSearch: (
		search: Record<string, unknown>,
	): { chat?: string | null; ask?: string | null } => ({
		chat: typeof search.chat === "string" ? search.chat : null,
		ask: typeof search.ask === "string" ? search.ask : null,
	}),
	component: SiteStudioPage,
});

function SiteStudioPage() {
	const { t } = useTranslation("projects");
	const { projectId, siteId } = Route.useParams();
	const { chat, ask } = Route.useSearch();
	const navigate = useNavigate();
	const { hasProjectPermission, isLoading: isPermissionsLoading } =
		useProjectPermissions(projectId);
	const canWrite = hasProjectPermission("sites:write");
	const {
		data: site,
		isLoading,
		isError,
	} = useQuery(siteQueryOptions(projectId, siteId));
	const [seed, setSeed] = useState<string | null>(ask ?? null);
	const conversation = chat ?? null;

	// The seed is mirrored into local state so a hand-off survives the URL
	// being cleaned right after the composer takes it.
	const seedConsumed = useCallback(() => {
		setSeed(null);
		if (ask) {
			void navigate({
				to: "/projects/$projectId/sites/$siteId",
				params: { projectId, siteId },
				search: { chat: conversation, ask: null },
				replace: true,
			});
		}
	}, [ask, conversation, navigate, projectId, siteId]);

	const setConversation = useCallback(
		(id: string | null) => {
			void navigate({
				to: "/projects/$projectId/sites/$siteId",
				params: { projectId, siteId },
				search: { chat: id, ask },
				// A chat switch is not a page the user wants to step back into.
				replace: true,
			});
		},
		[ask, navigate, projectId, siteId],
	);

	if (isPermissionsLoading || isLoading) {
		return (
			<div className="p-4 space-y-3">
				<Skeleton className="h-[70vh] rounded-xl" />
			</div>
		);
	}

	if (isError || !site) {
		return (
			<p className="p-6 text-sm text-muted-foreground">
				{t("sites.detail.notFound.title")}
			</p>
		);
	}

	return (
		<SiteStudio
			projectId={projectId}
			site={site}
			canWrite={canWrite}
			conversationId={conversation}
			seedInstruction={seed}
			onConversationChange={setConversation}
			onSeedConsumed={seedConsumed}
		/>
	);
}
