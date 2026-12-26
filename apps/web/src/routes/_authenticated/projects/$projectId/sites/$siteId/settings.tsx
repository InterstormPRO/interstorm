import { useQuery } from "@tanstack/react-query";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { SiteBrandingPanel } from "@/components/projects/sites/site-branding-panel";
import { SiteChromePanel } from "@/components/projects/sites/site-chrome-panel";
import { SiteHostingPanel } from "@/components/projects/sites/site-hosting-panel";
import { SiteLanguagesPanel } from "@/components/projects/sites/site-languages-panel";
import { SiteLeadsPanel } from "@/components/projects/sites/site-leads-panel";
import { CreateSitePageDialog } from "@/components/projects/sites/studio/create-site-page-dialog";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { useProjectPermissions } from "@/hooks/use-project-permissions";
import { siteQueryOptions } from "@/lib/site-api";
import { cn } from "@/lib/utils";

// The site's settings (sites studio plan, stage 1): the decisions that shape what
// visitors get rather than how the workspace is built — the look, the chrome every
// page carries, the address, the languages and the forms. Every panel is the one the
// old detail page already had; only the entry changed.
//
// A new page can also be started from here, because «which languages exist» and
// «which pages exist» are the same conversation, and the studio's page strip is
// the other way in.
const SETTINGS_TABS = [
	"design",
	"chrome",
	"domain",
	"languages",
	"forms",
] as const;
type SettingsTab = (typeof SETTINGS_TABS)[number];

// Each tab's heading is the title of the panel it opens, so the section says the
// same thing the old detail-page card did.
const SETTINGS_TITLES = {
	design: "sites.detail.branding.title",
	chrome: "sites.detail.chrome.title",
	domain: "sites.detail.hosting.title",
	languages: "sites.detail.languages.title",
	forms: "sites.detail.leads.title",
} as const;

export const Route = createFileRoute(
	"/_authenticated/projects/$projectId/sites/$siteId/settings",
)({
	validateSearch: (search: Record<string, unknown>): { tab?: SettingsTab } => ({
		tab: SETTINGS_TABS.includes(search.tab as SettingsTab)
			? (search.tab as SettingsTab)
			: "design",
	}),
	component: SiteSettingsPage,
});

function SiteSettingsPage() {
	const { t } = useTranslation("projects");
	const { projectId, siteId } = Route.useParams();
	const { tab: tabParam } = Route.useSearch();
	// `tab` is optional in the search type because the links here may omit it, not
	// because the page can render without one: validateSearch answers every absent
	// value with the first tab.
	const tab: SettingsTab = tabParam ?? "design";
	// The tab lives in the URL, so switching it is a navigation rather than
	// local state — a reload (or a pasted link) lands back on the same section.
	const navigate = useNavigate();
	const selectTab = (next: SettingsTab) =>
		void navigate({
			to: "/projects/$projectId/sites/$siteId/settings",
			params: { projectId, siteId },
			search: { tab: next },
			replace: true,
		});
	const { hasProjectPermission } = useProjectPermissions(projectId);
	const canWrite = hasProjectPermission("sites:write");
	// Publish targets are credential-bearing integrations, so the target
	// management inside the hosting panel checks connections:write.
	const canManageTargets = hasProjectPermission("connections:write");
	const { data: site, isLoading } = useQuery(
		siteQueryOptions(projectId, siteId),
	);
	const [pageDialogOpen, setPageDialogOpen] = useState(false);

	if (isLoading || !site) {
		return (
			<div className="p-6 space-y-4">
				<Skeleton className="h-10 rounded-xl" />
				<Skeleton className="h-64 rounded-xl" />
			</div>
		);
	}

	return (
		<div className="p-4 space-y-4 max-w-4xl">
			<div className="flex flex-wrap items-center gap-1.5">
				{SETTINGS_TABS.map((value) => (
					<button
						key={value}
						type="button"
						onClick={() => selectTab(value)}
						className={cn(
							"rounded-full border px-3 py-1.5 text-xs transition-colors",
							tab === value
								? "border-primary/50 bg-primary/10 text-foreground"
								: "border-border/60 text-muted-foreground hover:text-foreground hover:bg-muted/50",
						)}
					>
						{t(`sites.settings.tab.${value}`)}
					</button>
				))}
				<div className="flex-1" />
				{canWrite && site.status === "ready" && (
					<Button
						size="sm"
						variant="outline"
						className="text-xs"
						onClick={() => setPageDialogOpen(true)}
					>
						{t("sites.settings.newPage")}
					</Button>
				)}
			</div>

			<section className="space-y-2">
				<h2 className="text-sm font-medium">{t(SETTINGS_TITLES[tab])}</h2>
				{tab === "design" && (
					<SiteBrandingPanel
						projectId={projectId}
						siteId={siteId}
						site={site}
						canWrite={canWrite}
					/>
				)}
				{tab === "chrome" && site.status === "ready" && (
					<SiteChromePanel
						projectId={projectId}
						siteId={siteId}
						canWrite={canWrite}
					/>
				)}
				{tab === "domain" && (
					<SiteHostingPanel
						projectId={projectId}
						siteId={siteId}
						site={site}
						canWrite={canWrite}
						canManageTargets={canManageTargets}
					/>
				)}
				{tab === "languages" && (
					<SiteLanguagesPanel
						projectId={projectId}
						siteId={siteId}
						site={site}
						canWrite={canWrite}
					/>
				)}
				{tab === "forms" && site.status === "ready" && (
					<SiteLeadsPanel
						projectId={projectId}
						siteId={siteId}
						canWrite={canWrite}
					/>
				)}
				{/* Both of these panels read the workspace itself — the chrome lives in
				    a content entry, the leads in the form rows the kit writes — so until
				    the site is ready they have nothing to show but the wait. */}
				{(tab === "forms" || tab === "chrome") && site.status !== "ready" && (
					<p className="text-xs text-muted-foreground">
						{t("sites.settings.waitingForWorkspace")}
					</p>
				)}
			</section>

			<CreateSitePageDialog
				projectId={projectId}
				siteId={siteId}
				open={pageDialogOpen}
				onOpenChange={setPageDialogOpen}
			/>
		</div>
	);
}
