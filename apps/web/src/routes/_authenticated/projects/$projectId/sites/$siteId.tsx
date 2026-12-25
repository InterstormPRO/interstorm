import { useQuery } from "@tanstack/react-query";
import { createFileRoute, Link, Outlet } from "@tanstack/react-router";
import { ArrowLeft, Globe } from "lucide-react";
import { useTranslation } from "react-i18next";

import { SiteStudioHeader } from "@/components/projects/sites/studio/site-studio-header";
import { Skeleton } from "@/components/ui/skeleton";
import { useProjectPermissions } from "@/hooks/use-project-permissions";
import { siteQueryOptions } from "@/lib/site-api";

// The site's shell (sites studio plan, stage 1): one header with the studio's
// three tabs, and the tab's content below. It replaces the old single detail
// page, which stacked twelve panels in one column and made the everyday path —
// look at the site, tell the agent what to change, publish — scroll for it.
//
// The site row is read here and then again inside each child route: same query
// key, so the cache answers the second read and each view stays independently
// mountable (and linkable) without a context type to thread through.
export const Route = createFileRoute(
	"/_authenticated/projects/$projectId/sites/$siteId",
)({
	component: SiteShell,
});

function SiteShell() {
	const { t } = useTranslation("projects");
	const { projectId, siteId } = Route.useParams();
	const { hasProjectPermission, isLoading: isPermissionsLoading } =
		useProjectPermissions(projectId);
	const canWrite = hasProjectPermission("sites:write");

	const {
		data: site,
		isLoading,
		isError,
	} = useQuery(siteQueryOptions(projectId, siteId));

	if (isPermissionsLoading || isLoading) {
		return (
			<div className="p-4 space-y-3">
				<Skeleton className="h-14 rounded-xl" />
				<Skeleton className="h-[60vh] rounded-xl" />
			</div>
		);
	}

	if (isError || !site) {
		return (
			<div className="flex flex-col items-center justify-center gap-4 py-20 text-center">
				<div className="flex size-16 items-center justify-center rounded-2xl bg-muted/50">
					<Globe className="size-8 text-muted-foreground/50" />
				</div>
				<p className="font-medium text-sm">
					{t("sites.detail.notFound.title")}
				</p>
				<Link
					to="/projects/$projectId/sites"
					params={{ projectId }}
					search={{ create: false }}
					className="inline-flex items-center gap-1.5 text-xs text-muted-foreground hover:text-foreground transition-colors"
				>
					<ArrowLeft className="size-3.5" />
					{t("sites.detail.notFound.back")}
				</Link>
			</div>
		);
	}

	return (
		<div className="flex flex-col min-h-0">
			<SiteStudioHeader projectId={projectId} site={site} canWrite={canWrite} />
			<div className="flex-1 min-h-0">
				<Outlet />
			</div>
		</div>
	);
}
