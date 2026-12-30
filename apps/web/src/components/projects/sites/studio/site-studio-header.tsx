import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useRouterState } from "@tanstack/react-router";
import {
	ArrowLeft,
	Check,
	ChevronsUp,
	CircleAlert,
	Copy,
	FolderOpen,
	Globe,
	History,
	Rocket,
	Sparkles,
	Wrench,
} from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { SiteVersionHistory } from "@/components/projects/sites/studio/site-version-history";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import { copyToClipboard } from "@/lib/clipboard";
import { notifyError } from "@/lib/notify";
import {
	publishSite,
	SITE_STATUS_COLORS,
	type Site,
	sitePublishStatusQueryOptions,
	sitesKey,
} from "@/lib/site-api";
import { cn } from "@/lib/utils";

// The studio's single header (sites studio plan, stage 1): what the site is,
// where it lives, whether the live address matches the workspace, and the one
// action that makes it so. It replaces the old detail page's hero — the tabs
// underneath are the only three views a site has now, everything else being a
// section inside them.
//
// Everything the header shows comes from one read, publish-status: the address
// half of it is computed from the hosting directory, the staleness half from
// the deploy ledger plus the workspace's local git. Polling it (3s while a pass
// runs, 10s otherwise) is what keeps the indicator honest when an agent or an
// MCP tool lands a change nobody clicked.
export type StudioTab = "studio" | "settings" | "dev";

// The header's states, as the literal union the i18n key check needs: every one of
// them has a `sites.studio.header.*` entry in each supported locale.
type HeaderIndicator =
	| "publishing"
	| "failed"
	| "published"
	| "changes"
	| "never";

// The literal `to` per tab: TanStack types the `to` prop as a route union, so
// the paths are written out rather than computed.
function TabLink({
	to,
	params,
	active,
	icon: Icon,
	label,
}: {
	to:
		| "/projects/$projectId/sites/$siteId"
		| "/projects/$projectId/sites/$siteId/settings"
		| "/projects/$projectId/sites/$siteId/dev";
	params: { projectId: string; siteId: string };
	active: boolean;
	icon: typeof Sparkles;
	label: string;
}) {
	return (
		<Link
			to={to}
			params={params}
			className={cn(
				"inline-flex items-center gap-1.5 px-3 py-2 text-xs font-medium border-b-2 transition-colors",
				active
					? "border-primary text-foreground"
					: "border-transparent text-muted-foreground hover:text-foreground",
			)}
		>
			<Icon className="size-3.5" />
			{label}
		</Link>
	);
}

export function SiteStudioHeader({
	projectId,
	site,
	canWrite,
}: {
	projectId: string;
	site: Site;
	canWrite: boolean;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const pathname = useRouterState({ select: (s) => s.location.pathname });
	const [copied, setCopied] = useState(false);
	const [historyOpen, setHistoryOpen] = useState(false);
	const siteId = site.id;

	const statusQuery = useQuery(
		sitePublishStatusQueryOptions(projectId, siteId),
	);
	const status = statusQuery.data;
	// The address the site is really served: the API keeps public_url in step
	// with whatever the hosting mode publishes, so it wins; the custom domain
	// and the platform subdomain are the fallbacks for a site whose URL was
	// never written (an import that has not been published yet).
	const shownAddress =
		status?.public_url ||
		(status?.custom_domain
			? `https://${status.custom_domain}`
			: status?.platform_host
				? `https://${status.platform_host}`
				: site.domain
					? `https://${site.domain}`
					: "");
	const basePath = `/projects/${projectId}/sites/${siteId}`;
	const settingsPath = `${basePath}/settings`;
	const devPath = `${basePath}/dev`;
	const studioActive =
		pathname === basePath ||
		pathname === `${basePath}/` ||
		(pathname.startsWith(basePath) &&
			!pathname.startsWith(settingsPath) &&
			!pathname.startsWith(devPath) &&
			!pathname.startsWith(`${basePath}/ai-files`));

	const publishMutation = useMutation({
		meta: { success: "created", subject: "deploy", silent: true },
		mutationFn: () => publishSite(projectId, siteId),
		onSuccess: () => {
			void queryClient.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "publish-status"] as const,
			});
			void queryClient.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "deploys"] as const,
			});
		},
		onError: (error) => notifyError(error),
	});

	// The header's one signal, in the order the user cares about: something is
	// happening → something broke → it is live → it is stale → nothing yet.
	const active = status?.active_deploy ?? null;
	const lastFailed = status?.last_deploy?.status === "failed";
	const indicator: {
		key: HeaderIndicator;
		className: string;
		spin: boolean;
	} = active
		? { key: "publishing", className: "text-primary", spin: true }
		: lastFailed
			? { key: "failed", className: "text-destructive", spin: false }
			: status?.published && !status?.needs_publish
				? { key: "published", className: "text-success", spin: false }
				: status?.published
					? { key: "changes", className: "text-warning", spin: false }
					: { key: "never", className: "text-muted-foreground", spin: false };

	const copyAddress = async () => {
		if (!shownAddress) return;
		if (await copyToClipboard(shownAddress)) {
			setCopied(true);
			setTimeout(() => setCopied(false), 1500);
		}
	};

	return (
		<>
			<div className="border-b border-border/50 bg-muted/20">
				<div className="flex flex-wrap items-center gap-x-3 gap-y-2 px-4 py-2.5">
					<Link
						to="/projects/$projectId/sites"
						params={{ projectId }}
						search={{ create: false }}
						className="inline-flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground transition-colors"
					>
						<ArrowLeft className="size-3.5" />
						{t("sites.page.title")}
					</Link>

					<div className="flex items-center gap-2 min-w-0">
						<div className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-primary/10">
							<Globe className="size-4 text-primary" />
						</div>
						<h1 className="font-[Syne] text-sm font-bold tracking-tight truncate">
							{site.name}
						</h1>
						<Badge
							variant="outline"
							className={cn(
								"text-[10px] font-medium shrink-0",
								SITE_STATUS_COLORS[site.status],
							)}
						>
							{t(`sites.status.${site.status}`)}
						</Badge>
					</div>

					{/* The live address and how it relates to the workspace. The row
				    wraps on its own: right-aligned content that cannot shrink
				    further overflows to the LEFT of a justify-end flex box, which
				    is how the indicator used to land on top of the site's name. */}
					<div className="flex flex-wrap items-center gap-x-1.5 gap-y-2 min-w-0 flex-1 justify-end">
						<span
							className={cn(
								"inline-flex items-center gap-1.5 text-xs shrink-0",
								indicator.className,
							)}
						>
							{indicator.spin ? (
								<Spinner aria-hidden="true" className="size-3" />
							) : indicator.key === "published" ? (
								<Check className="size-3.5" />
							) : indicator.key === "failed" || indicator.key === "changes" ? (
								<CircleAlert className="size-3.5" />
							) : (
								<ChevronsUp className="size-3.5" />
							)}
							{t(`sites.studio.header.${indicator.key}`)}
						</span>
						{shownAddress && (
							<>
								<a
									href={shownAddress}
									target="_blank"
									rel="noopener noreferrer"
									className="text-xs font-mono text-muted-foreground hover:text-foreground truncate max-w-56 transition-colors"
									title={shownAddress}
								>
									{shownAddress.replace(/^https?:\/\//, "")}
								</a>
								<Button
									variant="ghost"
									size="icon"
									className="size-7 shrink-0 text-muted-foreground hover:text-foreground"
									title={t("sites.studio.header.copy")}
									onClick={() => void copyAddress()}
								>
									{copied ? (
										<Check className="size-3.5 text-success" />
									) : (
										<Copy className="size-3.5" />
									)}
								</Button>
							</>
						)}
						{canWrite && site.status === "ready" && (
							<Button
								size="sm"
								variant={
									status?.published && !status?.needs_publish
										? "outline"
										: "default"
								}
								onClick={() => publishMutation.mutate()}
								disabled={publishMutation.isPending || !!active}
							>
								{publishMutation.isPending || active ? (
									<Spinner aria-hidden="true" className="mr-1.5 size-3.5" />
								) : (
									<Rocket className="size-3.5 mr-1.5" />
								)}
								{t("sites.studio.header.publish")}
							</Button>
						)}
						{/* Stage 5: the site's versions, and the one way back. Reading the
					    ledger costs nothing, so a visitor sees it too — the button
					    inside is what writes. */}
						<Button
							variant="ghost"
							size="sm"
							className="text-xs text-muted-foreground hover:text-foreground shrink-0"
							title={t("sites.studio.history.title")}
							onClick={() => setHistoryOpen(true)}
						>
							<History className="size-3.5 mr-1.5" />
							{t("sites.studio.history.title")}
						</Button>
						<Link
							to="/projects/$projectId/sites/$siteId/ai-files"
							params={{ projectId, siteId }}
							className={cn(
								buttonVariants({ variant: "ghost", size: "sm" }),
								"text-xs text-muted-foreground hover:text-foreground",
							)}
							title={t("sites.detail.aiFiles.title")}
						>
							<FolderOpen className="size-3.5 mr-1.5" />
							{t("sites.detail.aiFiles.title")}
						</Link>
					</div>
				</div>

				{/* Tabs */}
				<div className="flex items-center gap-1 px-3">
					<TabLink
						to="/projects/$projectId/sites/$siteId"
						params={{ projectId, siteId }}
						active={studioActive}
						icon={Sparkles}
						label={t("sites.studio.tab.studio")}
					/>
					<TabLink
						to="/projects/$projectId/sites/$siteId/settings"
						params={{ projectId, siteId }}
						active={
							pathname === settingsPath ||
							pathname.startsWith(`${settingsPath}/`)
						}
						icon={Globe}
						label={t("sites.studio.tab.settings")}
					/>
					<TabLink
						to="/projects/$projectId/sites/$siteId/dev"
						params={{ projectId, siteId }}
						active={pathname === devPath || pathname.startsWith(`${devPath}/`)}
						icon={Wrench}
						label={t("sites.studio.tab.dev")}
					/>
				</div>
			</div>

			{/* The site's versions: the ledger, and a rollback to any of them. */}
			<SiteVersionHistory
				projectId={projectId}
				siteId={siteId}
				canWrite={canWrite}
				publishedSha={status?.published_sha ?? ""}
				open={historyOpen}
				onOpenChange={setHistoryOpen}
			/>
		</>
	);
}
