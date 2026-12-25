import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ExternalLink, Plus, RefreshCw, Sparkles } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { CreateSitePageDialog } from "@/components/projects/sites/studio/create-site-page-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import {
	addPortForward,
	environmentConfigQueryOptions,
	environmentQueryOptions,
	getEnvironment,
	listPortForwards,
	portForwardUrl,
	restartEnvironment,
} from "@/lib/environment-api";
import { notifyError } from "@/lib/notify";
import {
	ensureSitePreview,
	type SitePage,
	sitePagesQueryOptions,
	sitesKey,
} from "@/lib/site-api";

// The «Pages» section of a site (slice 3 of the sites plan): the live route
// inventory of the workspace's src/pages — every file with the route it
// answers at — and one new page's write over the site kit's layout. The walk
// runs inside the site's environment, so pages an agent or a hand landed
// appear here without a sync step; a route the workspace already answers is
// refused rather than overwritten.
//
// «Preview» reuses the environment's port forwarding for the astro dev
// server (the compact twin of site-preview-panel.tsx) and opens the route on
// it; «Edit with AI» hands a phrased request over to the site's AI panel —
// the same hand-off the content editor's translate button uses.
const DEV_PORT = 4321;

export function SitePagesPanel({
	projectId,
	siteId,
	environmentId,
	canWrite = true,
	onEditWithAi,
}: {
	projectId: string;
	siteId: string;
	/** Empty when the site has no environment yet — the preview action hides. */
	environmentId: string;
	canWrite?: boolean;
	/** Hands a phrased request to the site's AI section (index.tsx scrolls to it). */
	onEditWithAi?: (instruction: string) => void;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const {
		data: pages,
		isLoading,
		isFetching,
		refetch,
	} = useQuery(sitePagesQueryOptions(projectId, siteId));

	const [createOpen, setCreateOpen] = useState(false);
	const [editPage, setEditPage] = useState<SitePage | null>(null);
	const [wish, setWish] = useState("");
	// Which route the preview is currently bringing up, so its row shows the
	// spinner instead of the link.
	const [previewing, setPreviewing] = useState<string | null>(null);

	const items = pages ?? [];

	const invalidatePages = () =>
		void queryClient.invalidateQueries({
			queryKey: [...sitesKey(projectId), siteId, "pages"] as const,
		});

	// The dev server answers on 4321 inside the environment — bring it up
	// through the environment's port forwarding (the same flow the preview
	// panel runs, minus the iframe) and open the route on the forwarded host.
	// The blank tab is opened synchronously with the click so the browser
	// does not treat the redirect as a popup.
	const openPreview = async (route: string) => {
		const win = window.open("about:blank", "_blank");
		setPreviewing(route);
		try {
			await queryClient.invalidateQueries({
				queryKey: ["environments", "config"],
			});
			const config = await queryClient.fetchQuery(
				environmentConfigQueryOptions(),
			);
			const forwards = await listPortForwards(projectId, environmentId, {
				pageSize: 100,
			});
			let forward = forwards.items.find((pf) => pf.container_port === DEV_PORT);
			if (!forward) {
				forward = await addPortForward(projectId, environmentId, {
					label: "Site preview",
					container_port: DEV_PORT,
				});
			}
			let env = await getEnvironment(projectId, environmentId);
			if (env.status === "running" && env.ports_pending_restart) {
				// The binding only goes live on the recreation — apply it
				// before the dev server starts, since the restart would kill it.
				env = await restartEnvironment(projectId, environmentId);
				queryClient.setQueryData(
					environmentQueryOptions(projectId, environmentId).queryKey,
					env,
				);
				for (
					let attempt = 0;
					attempt < 20 && env.status !== "running";
					attempt++
				) {
					await new Promise((resolve) => setTimeout(resolve, 1500));
					env = await getEnvironment(projectId, environmentId);
				}
			}
			await ensureSitePreview(projectId, siteId);
			const forwardId = forward.id;
			let latest = forward;
			for (
				let attempt = 0;
				attempt < 20 && latest.host_port === null;
				attempt++
			) {
				await new Promise((resolve) => setTimeout(resolve, 1500));
				const fresh = await listPortForwards(projectId, environmentId, {
					pageSize: 100,
				});
				const match = fresh.items.find((pf) => pf.id === forwardId);
				if (match) latest = match;
			}
			const host = config.port_forward_host;
			if (latest.host_port === null || !host) {
				throw new Error(t("sites.detail.pages.previewUnavailable"));
			}
			const base = portForwardUrl(host, latest.host_port);
			if (win) win.location.href = route === "/" ? base : base + route;
			else window.open(base + (route === "/" ? "" : route), "_blank");
		} catch (error) {
			win?.close();
			notifyError(error);
		} finally {
			setPreviewing(null);
		}
	};

	if (isLoading) {
		return (
			<div className="space-y-3">
				<Skeleton className="h-10 rounded-xl" />
				<Skeleton className="h-40 rounded-xl" />
			</div>
		);
	}

	return (
		<div className="rounded-xl border border-border/60 bg-card divide-y divide-border/50">
			{/* Header: what the list is, and the two entries */}
			<div className="px-5 py-3.5 flex items-center gap-2">
				<p className="text-xs text-muted-foreground flex-1">
					{t("sites.detail.pages.description")}
				</p>
				<Button
					variant="ghost"
					size="icon"
					className="size-7 shrink-0 text-muted-foreground hover:text-foreground"
					aria-label={t("sites.detail.pages.refresh")}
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
						size="sm"
						variant="outline"
						onClick={() => setCreateOpen(true)}
					>
						<Plus className="size-4 mr-1.5" />
						{t("sites.detail.pages.create")}
					</Button>
				)}
			</div>

			{items.length === 0 ? (
				<div className="px-5 py-6 text-center space-y-3">
					<p className="text-sm text-muted-foreground">
						{t("sites.detail.pages.empty")}
					</p>
					{canWrite && (
						<Button
							size="sm"
							variant="outline"
							onClick={() => setCreateOpen(true)}
						>
							{t("sites.detail.pages.emptyCreate")}
						</Button>
					)}
				</div>
			) : (
				items.map((page) => (
					<div
						key={`${page.file}:${page.route}`}
						className="px-5 py-3 flex items-center gap-3 flex-wrap"
					>
						<code className="text-xs font-mono shrink-0">{page.route}</code>
						<Badge
							variant="secondary"
							className="text-[10px] uppercase tracking-wide"
						>
							{t(`sites.detail.pages.kind.${page.kind}`)}
						</Badge>
						{/* Stage 3: a page can live in the header menu without being
						    hand-edited, and only a template page takes inline edits. */}
						{page.in_menu && (
							<Badge variant="outline" className="text-[10px]">
								{t("sites.detail.pages.inMenu")}
							</Badge>
						)}
						{page.locale && (
							<Badge variant="outline" className="text-[10px] font-mono">
								{page.locale}
							</Badge>
						)}
						<div className="flex-1 min-w-40">
							<p className="text-sm truncate">{page.title || page.route}</p>
							<p className="text-xs text-muted-foreground truncate">
								{page.file}
								{" · "}
								{t("sites.detail.pages.updated", {
									when: new Date(page.updated_at).toLocaleString(undefined, {
										dateStyle: "medium",
										timeStyle: "short",
									}),
								})}
							</p>
						</div>
						{environmentId && (
							<Button
								variant="ghost"
								size="icon"
								className="size-7 text-muted-foreground hover:text-foreground"
								title={t("sites.detail.pages.preview")}
								aria-label={t("sites.detail.pages.preview")}
								disabled={previewing !== null}
								onClick={() => void openPreview(page.route)}
							>
								{previewing === page.route ? (
									<Spinner aria-hidden="true" className="size-3.5" />
								) : (
									<ExternalLink className="size-3.5" />
								)}
							</Button>
						)}
						{canWrite && onEditWithAi && (
							<Button
								variant="ghost"
								size="icon"
								className="size-7 text-muted-foreground hover:text-foreground"
								title={t("sites.detail.pages.editWithAi")}
								aria-label={t("sites.detail.pages.editWithAi")}
								onClick={() => {
									setWish("");
									setEditPage(page);
								}}
							>
								<Sparkles className="size-3.5" />
							</Button>
						)}
					</div>
				))
			)}

			<CreateSitePageDialog
				projectId={projectId}
				siteId={siteId}
				open={createOpen}
				onOpenChange={setCreateOpen}
				onCreated={() => invalidatePages()}
			/>

			{/* The AI hand-off: a phrased request over the page's file, the
			    same posture as the content editor's translate button. */}
			<Dialog
				open={editPage !== null}
				onOpenChange={(open) => !open && setEditPage(null)}
			>
				<DialogContent className="sm:max-w-md">
					<DialogHeader>
						<DialogTitle>
							{t("sites.detail.pages.editTitle", {
								route: editPage?.route ?? "",
							})}
						</DialogTitle>
						<DialogDescription>
							{t("sites.detail.pages.editDescription")}
						</DialogDescription>
					</DialogHeader>
					<div className="space-y-2">
						<Label htmlFor="pages-edit-wish">
							{t("sites.detail.pages.editWish")}
						</Label>
						<Input
							id="pages-edit-wish"
							value={wish}
							placeholder={t("sites.detail.pages.editWishPlaceholder")}
							onChange={(event) => setWish(event.target.value)}
						/>
					</div>
					<DialogFooter>
						<Button
							size="sm"
							disabled={!wish.trim()}
							onClick={() => {
								if (!editPage || !onEditWithAi) return;
								onEditWithAi(
									t("sites.detail.pages.aiInstruction", {
										route: editPage.route,
										file: editPage.file,
										wish: wish.trim(),
									}),
								);
								setEditPage(null);
							}}
						>
							<Sparkles className="size-4 mr-1.5" />
							{t("sites.detail.pages.editSubmit")}
						</Button>
					</DialogFooter>
				</DialogContent>
			</Dialog>
		</div>
	);
}
