import { useQuery } from "@tanstack/react-query";
import { FilePlus2, Pencil, RefreshCw } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { CreateSitePageDialog } from "@/components/projects/sites/studio/create-site-page-dialog";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import { type SitePage, sitePagesQueryOptions } from "@/lib/site-api";
import { cn } from "@/lib/utils";

// The page strip under the studio's preview (sites studio plan, stage 1): one
// pill per route the site answers, the active one being what the iframe shows.
// It is the cheap half of page management — switch and create — while the
// developer view keeps the full panel (file names, kinds, per-page actions).
//
// The list reads the workspace itself (the endpoint walks src/pages), so a page
// an agent landed appears without a sync step; the refresh pill is there for
// the moment the user expects it before the next poll.
export function SiteStudioPagesStrip({
	projectId,
	siteId,
	activeRoute,
	canWrite,
	onSelect,
	onPageCreated,
}: {
	projectId: string;
	siteId: string;
	/** The route the preview currently shows. */
	activeRoute: string;
	canWrite: boolean;
	onSelect: (page: SitePage) => void;
	onPageCreated?: (page: SitePage) => void;
}) {
	const { t } = useTranslation("projects");
	const [createOpen, setCreateOpen] = useState(false);
	const {
		data: pages,
		isFetching,
		refetch,
	} = useQuery(sitePagesQueryOptions(projectId, siteId));

	const items = pages ?? [];

	return (
		<div className="flex items-center gap-1.5 min-w-0">
			<div className="flex items-center gap-1.5 overflow-x-auto min-w-0 pb-1 [scrollbar-width:none]">
				{items.length === 0 && (
					<span className="text-xs text-muted-foreground px-1">
						{t("sites.studio.pages.empty")}
					</span>
				)}
				{items.map((page) => (
					<button
						key={`${page.file}:${page.route}`}
						type="button"
						onClick={() => onSelect(page)}
						title={
							page.editable
								? t("sites.studio.pages.editableHint", { route: page.route })
								: t("sites.studio.pages.customHint", { route: page.route })
						}
						className={cn(
							"shrink-0 inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs transition-colors",
							page.route === activeRoute
								? "border-primary/50 bg-primary/10 text-foreground"
								: "border-border/60 text-muted-foreground hover:text-foreground hover:bg-muted/50",
						)}
					>
						{/* A template page carries content markers, so its pill is where
						    inline editing is possible at all; a hand-written one is only
						    a route the agent can change. */}
						{page.editable && <Pencil className="size-3 shrink-0 opacity-70" />}
						<span className="max-w-40 truncate">
							{page.title || page.route}
						</span>
						<code className="text-[10px] font-mono opacity-70">
							{page.route}
						</code>
					</button>
				))}
			</div>
			<Button
				variant="ghost"
				size="icon"
				className="size-7 shrink-0 text-muted-foreground hover:text-foreground"
				title={t("sites.studio.pages.refresh")}
				onClick={() => refetch()}
			>
				{isFetching ? (
					<Spinner aria-hidden="true" className="size-3.5" />
				) : (
					<RefreshCw className="size-3.5" />
				)}
			</Button>
			{canWrite && (
				<Button
					variant="outline"
					size="sm"
					className="shrink-0 text-xs"
					onClick={() => setCreateOpen(true)}
				>
					<FilePlus2 className="size-3.5 mr-1.5" />
					{t("sites.studio.pages.create")}
				</Button>
			)}
			<CreateSitePageDialog
				projectId={projectId}
				siteId={siteId}
				open={createOpen}
				onOpenChange={setCreateOpen}
				onCreated={onPageCreated}
			/>
		</div>
	);
}
