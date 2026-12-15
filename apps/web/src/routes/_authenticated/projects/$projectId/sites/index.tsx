import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router";
import { CopyPlus, Globe, Plus } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { SiteCreateDialog } from "@/components/projects/sites/site-create-dialog";
import { SiteDuplicateDialog } from "@/components/projects/sites/site-duplicate-dialog";
import { LoadMoreSentinel } from "@/components/shared/load-more-sentinel";
import { NoPermissionState } from "@/components/shared/no-permission-state";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { useProjectPermissions } from "@/hooks/use-project-permissions";
import { isForbiddenError } from "@/lib/api-error";
import { projectQueryOptions } from "@/lib/project-api";
import { listSites, SITE_STATUS_COLORS, sitesKey } from "@/lib/site-api";
import { cn } from "@/lib/utils";

export const Route = createFileRoute(
	"/_authenticated/projects/$projectId/sites/",
)({
	validateSearch: (search: Record<string, unknown>) => ({
		create: search.create === true || search.create === "true",
	}),
	// Not prefetched here — same posture as the environments list: gating
	// in the loader would crash this entire page over a missing permission
	// instead of showing NoPermissionState in place of just the grid below.
	component: SitesPage,
});

function SitesPage() {
	const { t } = useTranslation("projects");
	const { projectId } = Route.useParams();
	const { create } = Route.useSearch();
	const navigate = useNavigate();
	const { hasProjectPermission, isLoading: isPermissionsLoading } =
		useProjectPermissions(projectId);
	const canWrite = hasProjectPermission("sites:write");
	const canRead = hasProjectPermission("sites:read");

	const { data: project } = useQuery(projectQueryOptions(projectId));
	const {
		data: sitePages,
		isLoading: isDataLoading,
		isError,
		error,
		hasNextPage,
		isFetchingNextPage,
		isFetchNextPageError,
		fetchNextPage,
	} = useInfiniteQuery({
		queryKey: [...sitesKey(projectId), "list"] as const,
		queryFn: ({ pageParam }: { pageParam: number }) =>
			listSites(projectId, { page: pageParam }),
		initialPageParam: 1,
		// The list is page-based (page/page_size/total_count) rather than
		// cursor-based like environments' — the next page exists while the
		// rows fetched so far are fewer than the total.
		getNextPageParam: (lastPage, _pages, lastPageParam) =>
			lastPage.page * lastPage.page_size < lastPage.total_count
				? lastPageParam + 1
				: undefined,
		enabled: canRead,
	});
	const sites = sitePages?.pages.flatMap((p) => p.items) ?? [];
	// While permissions are still loading, canRead defaults to false same as
	// a confirmed denial — guard on isPermissionsLoading (and fold it into
	// isLoading) so the page shows the skeleton instead of flashing
	// NoPermissionState first.
	const isLoading = isPermissionsLoading || isDataLoading;
	const noPermission =
		!isPermissionsLoading && (!canRead || (isError && isForbiddenError(error)));
	const [createOpen, setCreateOpen] = useState(create);
	// The card whose duplicate button was clicked (growth-plan slice L,
	// decision 12): the dialog seeds its default name/slug from the source
	// site, so it needs the row, not just the id.
	const [duplicateId, setDuplicateId] = useState<string | null>(null);
	const duplicateSource = sites.find((s) => s.id === duplicateId) ?? null;

	function handleCreateOpenChange(nextOpen: boolean) {
		setCreateOpen(nextOpen);
		if (!nextOpen && create) {
			navigate({
				to: "/projects/$projectId/sites",
				params: { projectId },
				search: (prev) => ({ ...prev, create: false }),
				replace: true,
			});
		}
	}

	return (
		<div className="flex flex-col">
			{/* Header */}
			<div className="relative overflow-hidden border-b border-border/50">
				<div
					className="pointer-events-none absolute inset-0 opacity-50"
					style={{
						backgroundImage:
							"radial-gradient(circle, color-mix(in oklch, var(--color-primary) 12%, transparent) 1px, transparent 1px)",
						backgroundSize: "20px 20px",
						maskImage:
							"radial-gradient(ellipse 70% 100% at 0% 0%, black 20%, transparent 70%)",
					}}
				/>
				<div className="relative flex items-end justify-between px-6 py-8">
					<div>
						<h1 className="font-[Syne] text-2xl font-bold tracking-tight">
							{t("sites.page.title")}
						</h1>
						<p className="mt-1 text-sm text-muted-foreground">
							{project?.name} · {t("sites.page.subtitle")}
						</p>
					</div>
					{canWrite ? (
						<Button
							size="sm"
							className="gap-1.5 shadow-sm shadow-primary/20"
							onClick={() => setCreateOpen(true)}
						>
							<Plus className="size-3.5" />
							{t("sites.page.newSite")}
						</Button>
					) : null}
				</div>
			</div>

			{/* Content */}
			<div className="p-6">
				{noPermission ? (
					<NoPermissionState
						icon={Globe}
						title={t("sites.page.noPermission.title")}
						description={t("sites.page.noPermission.description")}
					/>
				) : isLoading ? (
					<div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-4">
						{Array.from({ length: 3 }).map((_, i) => (
							// biome-ignore lint/suspicious/noArrayIndexKey: skeleton
							<Skeleton key={i} className="h-32 rounded-xl" />
						))}
					</div>
				) : sites.length === 0 ? (
					<div className="flex flex-col items-center justify-center gap-4 py-20 text-center">
						<div className="flex size-16 items-center justify-center rounded-2xl bg-muted/50">
							<Globe className="size-8 text-muted-foreground/50" />
						</div>
						<div>
							<p className="font-medium text-sm">
								{t("sites.page.empty.title")}
							</p>
							<p className="text-xs text-muted-foreground mt-1 max-w-xs">
								{t("sites.page.empty.description")}
							</p>
						</div>
						{canWrite && (
							<Button size="sm" onClick={() => setCreateOpen(true)}>
								<Plus className="size-4 mr-1.5" />
								{t("sites.page.empty.createFirstSite")}
							</Button>
						)}
					</div>
				) : (
					<div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-4">
						{sites.map((site) => (
							// The card is a plain container with the detail link as an
							// overlay: nesting a button inside an anchor is invalid
							// markup, and the duplicate affordance has to stay clickable.
							<div
								key={site.id}
								className="group relative flex flex-col gap-3 rounded-xl border border-border/60 bg-card p-5 transition-all hover:border-border hover:shadow-sm"
							>
								<Link
									to="/projects/$projectId/sites/$siteId"
									params={{ projectId, siteId: site.id }}
									className="absolute inset-0 rounded-xl"
									aria-label={site.name}
								/>
								<div className="flex items-start justify-between gap-3">
									<div className="flex items-center gap-3 min-w-0">
										<div className="flex size-10 shrink-0 items-center justify-center rounded-lg bg-primary/10">
											<Globe className="size-4.5 text-primary" />
										</div>
										<div className="min-w-0">
											<p className="font-semibold text-sm leading-tight truncate">
												{site.name}
											</p>
											<p className="text-xs text-muted-foreground mt-0.5 font-mono truncate">
												{site.slug}
											</p>
										</div>
									</div>
									<div className="flex items-center gap-1.5 shrink-0">
										<Badge variant="secondary" className="text-xs font-medium">
											{t(`sites.starter.${site.starter}`)}
										</Badge>
										{/* Only a ready site has a workspace to copy
											from, and the copy is a write (slice L). */}
										{canWrite && site.status === "ready" ? (
											<Button
												variant="ghost"
												size="icon"
												className="relative z-10 size-7 text-muted-foreground hover:text-foreground"
												title={t("sites.duplicateDialog.title")}
												aria-label={t("sites.page.duplicate", {
													name: site.name,
												})}
												onClick={() => setDuplicateId(site.id)}
											>
												<CopyPlus className="size-4" />
											</Button>
										) : null}
									</div>
								</div>
								<div className="flex items-center gap-1.5 text-xs text-muted-foreground">
									<span
										className={cn(
											"size-1.5 rounded-full",
											SITE_STATUS_COLORS[site.status].replace("text-", "bg-"),
										)}
									/>
									<span className={SITE_STATUS_COLORS[site.status]}>
										{t(`sites.status.${site.status}`)}
									</span>
								</div>
							</div>
						))}
					</div>
				)}
				<LoadMoreSentinel
					hasMore={hasNextPage}
					isLoadingMore={isFetchingNextPage}
					isError={isFetchNextPageError}
					onLoadMore={() => void fetchNextPage()}
				/>
			</div>

			<SiteCreateDialog
				projectId={projectId}
				open={createOpen}
				onOpenChange={handleCreateOpenChange}
				onCreated={(site) =>
					void navigate({
						to: "/projects/$projectId/sites/$siteId",
						params: { projectId, siteId: site.id },
					})
				}
			/>
			{duplicateSource ? (
				<SiteDuplicateDialog
					projectId={projectId}
					site={duplicateSource}
					open
					onOpenChange={(next) => {
						if (!next) setDuplicateId(null);
					}}
					onDuplicated={(copy) =>
						void navigate({
							to: "/projects/$projectId/sites/$siteId",
							params: { projectId, siteId: copy.id },
						})
					}
				/>
			) : null}
		</div>
	);
}
