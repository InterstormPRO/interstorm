import { createFileRoute, Link } from "@tanstack/react-router";
import { ArrowLeft, FolderOpen } from "lucide-react";
import { useTranslation } from "react-i18next";

import { SiteAiFilesPanel } from "@/components/projects/sites/site-ai-files-panel";
import { useProjectPermissions } from "@/hooks/use-project-permissions";

// The site's AI materials page (migration 000146): a sub-page of the site
// detail — the library of Word/PDF/text files the site's «Edit with AI»
// hands to the agent. Linked from the AI panel and the site header; the
// back link returns to the site.
export const Route = createFileRoute(
	"/_authenticated/projects/$projectId/sites/$siteId/ai-files",
)({
	component: SiteAiFilesPage,
});

function SiteAiFilesPage() {
	const { t } = useTranslation("projects");
	const { projectId, siteId } = Route.useParams();
	const { hasProjectPermission } = useProjectPermissions(projectId);
	const canWrite = hasProjectPermission("sites:write");

	return (
		<div className="flex flex-col">
			<div className="relative overflow-hidden border-b border-border/50">
				<div className="relative px-6 py-6">
					<Link
						to="/projects/$projectId/sites/$siteId"
						params={{ projectId, siteId }}
						className="inline-flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground transition-colors mb-3"
					>
						<ArrowLeft className="size-3.5" />
						{t("sites.detail.aiFiles.backToSite")}
					</Link>
					<div className="flex items-center gap-3">
						<div className="flex size-10 shrink-0 items-center justify-center rounded-xl bg-primary/10">
							<FolderOpen className="size-5 text-primary" />
						</div>
						<div className="min-w-0">
							<h1 className="font-[Syne] text-lg font-bold tracking-tight truncate">
								{t("sites.detail.aiFiles.title")}
							</h1>
						</div>
					</div>
				</div>
			</div>

			<div className="p-6 max-w-3xl">
				<SiteAiFilesPanel
					projectId={projectId}
					siteId={siteId}
					canWrite={canWrite}
				/>
			</div>
		</div>
	);
}
