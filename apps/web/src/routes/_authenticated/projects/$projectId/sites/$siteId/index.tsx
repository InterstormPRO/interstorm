import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router";
import {
	ArrowLeft,
	CopyPlus,
	FolderOpen,
	Globe,
	Play,
	RotateCcw,
	Server,
	Trash2,
} from "lucide-react";
import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { SiteAiPanel } from "@/components/projects/sites/site-ai-panel";
import { SiteBrandingPanel } from "@/components/projects/sites/site-branding-panel";
import { SiteContentEditor } from "@/components/projects/sites/site-content-editor";
import { SiteDeployPanel } from "@/components/projects/sites/site-deploy-panel";
import { SiteDuplicateDialog } from "@/components/projects/sites/site-duplicate-dialog";
import { SiteHostingPanel } from "@/components/projects/sites/site-hosting-panel";
import { SiteImageScope } from "@/components/projects/sites/site-image-generate-dialog";
import { SiteImagesPanel } from "@/components/projects/sites/site-images-panel";
import { SiteImportPanel } from "@/components/projects/sites/site-import-panel";
import { SiteLanguagesPanel } from "@/components/projects/sites/site-languages-panel";
import { SiteLeadsPanel } from "@/components/projects/sites/site-leads-panel";
import { SitePagesPanel } from "@/components/projects/sites/site-pages-panel";
import { SitePreviewPanel } from "@/components/projects/sites/site-preview-panel";
import { SiteRepoLinkDialog } from "@/components/projects/sites/site-repo-link-dialog";
import {
	AlertDialog,
	AlertDialogAction,
	AlertDialogCancel,
	AlertDialogContent,
	AlertDialogDescription,
	AlertDialogFooter,
	AlertDialogHeader,
	AlertDialogTitle,
	AlertDialogTrigger,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { useProjectPermissions } from "@/hooks/use-project-permissions";
import { environmentsKey, startEnvironment } from "@/lib/environment-api";
import { gitRepositoriesQueryOptions } from "@/lib/git-api";
import {
	deleteSite,
	retrySite,
	SITE_STATUS_COLORS,
	siteQueryOptions,
	sitesKey,
} from "@/lib/site-api";
import { cn } from "@/lib/utils";

export const Route = createFileRoute(
	"/_authenticated/projects/$projectId/sites/$siteId/",
)({
	component: SiteDetailPage,
});

function SiteDetailPage() {
	const { t } = useTranslation("projects");
	const { projectId, siteId } = Route.useParams();
	const navigate = useNavigate();
	const queryClient = useQueryClient();
	const { hasProjectPermission, isLoading: isPermissionsLoading } =
		useProjectPermissions(projectId);
	const canWrite = hasProjectPermission("sites:write");
	// Publish targets are credential-bearing integrations — they sit on the
	// connections permissions on the API side (decision 6 of the plan), so
	// the target-management affordances check that action, not sites:write.
	const canManageTargets = hasProjectPermission("connections:write");

	const {
		data: site,
		isLoading,
		isError,
	} = useQuery(siteQueryOptions(projectId, siteId));
	const { data: repositories } = useQuery(
		gitRepositoriesQueryOptions(projectId),
	);

	const retryMutation = useMutation({
		meta: { success: "updated", subject: "site", silent: true },
		mutationFn: () => retrySite(projectId, siteId),
		onSuccess: () => {
			// The retry moves the site back to "creating" — the list key
			// invalidation covers the card the user came from, and the
			// detail query refetches through the same mutation's cache write.
			void navigate({
				to: "/projects/$projectId/sites",
				params: { projectId },
				search: { create: false },
			});
		},
	});

	const deleteMutation = useMutation({
		meta: { success: "deleted", subject: "site", silent: true },
		mutationFn: () => deleteSite(projectId, siteId),
		onSuccess: () => {
			void navigate({
				to: "/projects/$projectId/sites",
				params: { projectId },
				search: { create: false },
			});
		},
	});

	// Most provisioning failures are the site's environment being unreachable
	// rather than the scaffold being wrong, and "Retry provisioning" alone walks
	// back into the same broken environment. Starting it is the step that unblocks
	// the retry, so the error banner offers it directly whenever the site has an
	// environment — the API's own waitEnvironmentRunning now does the same for a
	// retry, which is why the button is a shortcut and not the only way out.
	const restartEnvMutation = useMutation({
		meta: { success: "started", subject: "environment", silent: true },
		mutationFn: (environmentId: string) =>
			startEnvironment(projectId, environmentId),
		onSuccess: (_environment, environmentId) => {
			void queryClient.invalidateQueries({
				queryKey: [...environmentsKey(projectId), environmentId],
			});
			void queryClient.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId],
			});
		},
	});

	const [deleteOpen, setDeleteOpen] = useState(false);
	// Duplicate dialog (slice L, decision 12) — the copy is queued by the
	// same endpoint the agent's duplicate_site tool calls, so this page can
	// open it too and the new site's own page is where the user lands.
	const [duplicateOpen, setDuplicateOpen] = useState(false);
	// Post-creation repository linking (the create dialog was the only
	// entry before — the deploy panel needs repository_id for auto-deploy).
	const [linkRepoOpen, setLinkRepoOpen] = useState(false);
	// Click-to-edit (slice J): the field a preview click reported — shared
	// between the preview iframe (which highlights the element) and the
	// content editor (which focuses the matching control).
	const [focusedField, setFocusedField] = useState<string | undefined>(
		undefined,
	);
	// «Translate with AI» (slice L, decision 15): the entry list hands over a
	// phrased request, the site's AI panel takes it as the instruction and the
	// page scrolls to it — the translation itself is the agent's job, so this
	// is a hand-off, not a second write path.
	const aiSectionRef = useRef<HTMLDivElement | null>(null);
	const [aiSeed, setAiSeed] = useState<string | null>(null);
	const handOffToAgent = (instruction: string) => {
		setAiSeed(instruction);
		aiSectionRef.current?.scrollIntoView({
			behavior: "smooth",
			block: "start",
		});
	};

	if (isPermissionsLoading || isLoading) {
		return (
			<div className="p-6 space-y-4">
				<Skeleton className="h-24 rounded-xl" />
				<Skeleton className="h-48 rounded-xl" />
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
				<Button
					variant="outline"
					size="sm"
					onClick={() =>
						navigate({
							to: "/projects/$projectId/sites",
							params: { projectId },
							search: { create: false },
						})
					}
				>
					<ArrowLeft className="size-4 mr-1.5" />
					{t("sites.detail.notFound.back")}
				</Button>
			</div>
		);
	}

	const repository = site.repository_id
		? repositories?.find((r) => r.id === site.repository_id)
		: undefined;
	// A local copy, because the restart button's onClick closes over the id and a
	// property narrowing would not survive into that callback.
	const environmentId = site.environment_id;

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
				<div className="relative px-6 py-8">
					<Link
						to="/projects/$projectId/sites"
						params={{ projectId }}
						search={{ create: false }}
						className="inline-flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground transition-colors mb-3"
					>
						<ArrowLeft className="size-3.5" />
						{t("sites.page.title")}
					</Link>
					<div className="flex items-start justify-between gap-3">
						<div className="flex items-center gap-3 min-w-0">
							<div className="flex size-12 shrink-0 items-center justify-center rounded-xl bg-primary/10">
								<Globe className="size-6 text-primary" />
							</div>
							<div className="min-w-0">
								<h1 className="font-[Syne] text-xl font-bold tracking-tight truncate">
									{site.name}
								</h1>
								<p className="text-xs text-muted-foreground mt-0.5 font-mono truncate">
									{site.slug}
								</p>
							</div>
						</div>
						<div className="flex items-center gap-2 shrink-0">
							<Badge variant="secondary" className="text-xs font-medium">
								{t(`sites.starter.${site.starter}`)}
							</Badge>
							<Badge
								variant="outline"
								className={cn(
									"text-xs font-medium",
									SITE_STATUS_COLORS[site.status],
								)}
							>
								{t(`sites.status.${site.status}`)}
							</Badge>
							{/* The AI materials page (migration 000146) — a
							    sub-page of the site, linked from the header so
							    the library is one click from anywhere here. */}
							<Link
								to="/projects/$projectId/sites/$siteId/ai-files"
								params={{ projectId, siteId }}
								className="inline-flex items-center gap-1.5 rounded-md border border-border/60 px-2.5 py-1.5 text-xs font-medium text-muted-foreground hover:text-foreground hover:bg-muted/40 transition-colors"
							>
								<FolderOpen className="size-3.5" />
								{t("sites.detail.aiFiles.title")}
							</Link>
							{/* Only a ready site has a workspace to copy from, and
							    the copy is a write (growth-plan slice L). */}
							{canWrite && site.status === "ready" && (
								<Button
									variant="outline"
									size="sm"
									onClick={() => setDuplicateOpen(true)}
								>
									<CopyPlus className="size-4 mr-1.5" />
									{t("sites.duplicateDialog.duplicate")}
								</Button>
							)}
						</div>
					</div>
				</div>
			</div>

			{/* Content */}
			<div className="p-6 space-y-4 max-w-3xl">
				{/* Provisioning state */}
				{(site.status === "creating" || site.status === "provisioning") && (
					<div className="rounded-xl border border-border/60 bg-card px-5 py-4 space-y-1.5">
						<div className="flex items-center gap-3">
							<Spinner aria-hidden="true" className="size-4 text-primary" />
							<p className="text-sm text-muted-foreground">
								{t("sites.detail.provisioning")}
							</p>
						</div>
						{/* The worker stamps updated_at on every stage it writes, so the
						    time is what tells a slow provision apart from a stalled one —
						    without it the only signal is a spinner that never changes. */}
						<p className="text-xs text-muted-foreground">
							{t("sites.detail.provisioningStage", {
								status: t(`sites.status.${site.status}`),
								time: new Date(site.updated_at).toLocaleString(),
							})}
						</p>
					</div>
				)}
				{site.status === "error" && (
					<div className="rounded-xl border border-destructive/30 bg-destructive/5 px-5 py-4 space-y-3">
						<p className="text-sm font-medium text-destructive">
							{t("sites.detail.error.title")}
						</p>
						{site.error_message && (
							<p className="text-xs text-muted-foreground font-mono whitespace-pre-wrap break-words">
								{site.error_message}
							</p>
						)}
						{canWrite && (
							<div className="flex flex-wrap items-center gap-2">
								<Button
									size="sm"
									variant="outline"
									onClick={() => retryMutation.mutate()}
									disabled={retryMutation.isPending}
								>
									<RotateCcw className="size-4 mr-1.5" />
									{retryMutation.isPending
										? t("sites.detail.error.retrying")
										: t("sites.detail.error.retry")}
								</Button>
								{environmentId && (
									<Button
										size="sm"
										variant="outline"
										onClick={() => restartEnvMutation.mutate(environmentId)}
										disabled={restartEnvMutation.isPending}
									>
										<Play className="size-4 mr-1.5" />
										{restartEnvMutation.isPending
											? t("sites.detail.error.restartingEnv")
											: t("sites.detail.error.restartEnv")}
									</Button>
								)}
							</div>
						)}
						{restartEnvMutation.error && (
							<p className="text-xs text-destructive">
								{t("sites.detail.error.restartEnvFailed")}
							</p>
						)}
					</div>
				)}

				{/* Overview */}
				<div className="rounded-xl border border-border/60 bg-card divide-y divide-border/50">
					<div className="flex items-center justify-between gap-3 px-5 py-3.5">
						<span className="text-xs text-muted-foreground">
							{t("sites.detail.overview.repository")}
						</span>
						{/* Linking after creation (the create dialog's choice was
						    final until now): the same repository_id the deploy
						    panel's auto-deploy switch gates on. */}
						<span className="flex items-center gap-2 min-w-0">
							{repository ? (
								<span className="text-xs font-mono truncate">
									{repository.full_path}
								</span>
							) : (
								<span className="text-xs text-muted-foreground">
									{t("sites.detail.overview.repositoryNone")}
								</span>
							)}
							{canWrite && (
								<Button
									variant="ghost"
									size="sm"
									className="h-7 px-2 text-xs text-muted-foreground hover:text-foreground shrink-0"
									onClick={() => setLinkRepoOpen(true)}
								>
									{repository
										? t("sites.detail.overview.repositoryChange")
										: t("sites.detail.overview.repositoryLink")}
								</Button>
							)}
						</span>
					</div>
					<div className="flex items-center justify-between gap-3 px-5 py-3.5">
						<span className="text-xs text-muted-foreground">
							{t("sites.detail.overview.environment")}
						</span>
						{site.environment_id ? (
							<Link
								to="/projects/$projectId/environments/$environmentId"
								params={{ projectId, environmentId: site.environment_id }}
								className="inline-flex items-center gap-1.5 text-xs hover:text-primary transition-colors"
							>
								<Server className="size-3.5" />
								{t("sites.detail.overview.environmentOpen")}
							</Link>
						) : (
							<span className="text-xs text-muted-foreground">
								{t("sites.detail.overview.environmentPending")}
							</span>
						)}
					</div>
					<div className="flex items-center justify-between gap-3 px-5 py-3.5">
						<span className="text-xs text-muted-foreground">
							{t("sites.detail.overview.createdAt")}
						</span>
						<span className="text-xs">
							{new Date(site.created_at).toLocaleString()}
						</span>
					</div>
					<div className="flex items-center justify-between gap-3 px-5 py-3.5">
						<span className="text-xs text-muted-foreground">
							{t("sites.detail.overview.updatedAt")}
						</span>
						<span className="text-xs">
							{new Date(site.updated_at).toLocaleString()}
						</span>
					</div>
				</div>

				{/* Public address — the hosting mode, the URL and both
				    hosting paths' wizards (growth-plan slice F). The
				    wizard's status only reads for built-in hosted sites,
				    and the SSH master runs on the connections permission
				    like the publish targets. */}
				<div className="space-y-2">
					<h2 className="text-sm font-medium">
						{t("sites.detail.hosting.title")}
					</h2>
					<SiteHostingPanel
						projectId={projectId}
						siteId={siteId}
						site={site}
						canWrite={canWrite}
						canManageTargets={canManageTargets}
					/>
				</div>

				{/* Languages — the site's language set (growth-plan slice L,
				    decision 15): Astro routes the default at "/" and the rest
				    at /<tag>/, and the same set is what the CMS offers as a
				    entry's locale. It shows before the workspace exists,
				    because the choice is kept and provisioning applies it. */}
				<div className="space-y-2">
					<h2 className="text-sm font-medium">
						{t("sites.detail.languages.title")}
					</h2>
					<SiteLanguagesPanel
						projectId={projectId}
						siteId={siteId}
						site={site}
						canWrite={canWrite}
					/>
				</div>

				{/* Branding & themes (migration 000144): the identity colors,
				    the favicon and the auto/light/dark switch. Like the
				    languages it shows before the workspace exists — the
				    choice is kept and provisioning applies it. */}
				<div className="space-y-2">
					<h2 className="text-sm font-medium">
						{t("sites.detail.branding.title")}
					</h2>
					<SiteBrandingPanel
						projectId={projectId}
						siteId={siteId}
						site={site}
						canWrite={canWrite}
					/>
				</div>

				{/* Preview — the live astro dev server of the site's workspace
				    (growth-plan slice J): the panel starts it, exposes its port
				    through the environment's port forwarding and embeds the
				    iframe; clicking a marked element focuses the editor's field. */}
				{site.status === "ready" && site.environment_id && (
					<div className="space-y-2">
						<h2 className="text-sm font-medium">
							{t("sites.detail.preview.title")}
						</h2>
						<SitePreviewPanel
							projectId={projectId}
							siteId={siteId}
							environmentId={site.environment_id}
							canWrite={canWrite}
							focusedField={focusedField}
							onFieldFocus={(field) => setFocusedField(field)}
						/>
					</div>
				)}

				{/* Edit with AI — the agent entry over the site's own environment
				    (growth-plan slice K): the prompt is handed to a chat whose
				    workspace is this site, and the agent lands its edits through
				    commit_site, which auto-deploy then publishes. Shown before
				    the workspace exists too — the panel says what it's waiting
				    for instead of hiding the entry. */}
				<div className="space-y-2" ref={aiSectionRef}>
					<h2 className="text-sm font-medium">{t("sites.detail.ai.title")}</h2>
					<SiteAiPanel
						projectId={projectId}
						site={site}
						canWrite={canWrite}
						initialInstruction={aiSeed}
						onInstructionHandled={() => setAiSeed(null)}
					/>
				</div>

				{/* Content — the CMS editor over the site's Astro collections.
				    Only a ready site has a workspace to dump schemas from. */}
				{site.status === "ready" && (
					<div className="space-y-2">
						<h2 className="text-sm font-medium">
							{t("sites.detail.content.title")}
						</h2>
						{/* SiteImageScope is what lets a field's picture button
						    reach this site's generate route — the schema
						    renderer passes no per-site props down. */}
						<SiteImageScope projectId={projectId} siteId={siteId}>
							<SiteContentEditor
								projectId={projectId}
								siteId={siteId}
								canWrite={canWrite}
								focusedField={focusedField}
								locales={site.locales}
								defaultLocale={site.default_locale}
								onTranslate={handOffToAgent}
							/>
						</SiteImageScope>
					</div>
				)}

				{/* Pages — the site's route inventory (slice 3 of the sites
				    plan): every file under src/pages with the route it answers
				    at, and one new page's write over the kit's layout. The
				    walk runs inside the workspace, so the section lives on the
				    ready site; «Preview» needs the environment, which the
				    panel hides the action for when there is none. */}
				{site.status === "ready" && (
					<div className="space-y-2">
						<h2 className="text-sm font-medium">
							{t("sites.detail.pages.title")}
						</h2>
						<SitePagesPanel
							projectId={projectId}
							siteId={siteId}
							environmentId={site.environment_id ?? ""}
							canWrite={canWrite}
							onEditWithAi={handOffToAgent}
						/>
					</div>
				)}

				{/* Import — an existing site moved in by URL (growth-plan slice
				    L, decision 13): discovery reads the source's robots.txt and
				    sitemaps, the ticked tree becomes entries in one collection,
				    and the ledger row reports what the off-request pass wrote.
				    It needs the workspace, because the pass writes into it. */}
				{site.status === "ready" && (
					<div className="space-y-2">
						<h2 className="text-sm font-medium">
							{t("sites.detail.import.title")}
						</h2>
						<SiteImportPanel
							projectId={projectId}
							siteId={siteId}
							canWrite={canWrite}
						/>
					</div>
				)}

				{/* Images — the site's image library (growth-plan slice J):
				    the public/images files with their details (alt, focal
				    point, crop). Only a ready site has the workspace. */}
				{site.status === "ready" && (
					<div className="space-y-2">
						<h2 className="text-sm font-medium">
							{t("sites.detail.images.title")}
						</h2>
						<SiteImagesPanel
							projectId={projectId}
							siteId={siteId}
							canWrite={canWrite}
						/>
					</div>
				)}

				{/* Deploy — the build+ship panel and the deploy ledger.
				    Only a ready site has a workspace to build from. */}
				{site.status === "ready" && (
					<div className="space-y-2">
						<h2 className="text-sm font-medium">
							{t("sites.detail.deploy.title")}
						</h2>
						<SiteDeployPanel
							projectId={projectId}
							siteId={siteId}
							site={site}
							canWrite={canWrite}
							canManageTargets={canManageTargets}
						/>
					</div>
				)}

				{/* Forms and leads — the site's named forms (slice 2 of the
				    sites plan): each one owns its fields and its destination, a
				    lead task or a webhook node of a project automation. The
				    first read provisions the primary form's intake, so the
				    section lives on the ready site too — an intake posts to the
				    public webhook, not the workspace. */}
				{site.status === "ready" && (
					<div className="space-y-2">
						<h2 className="text-sm font-medium">
							{t("sites.detail.leads.title")}
						</h2>
						<SiteLeadsPanel
							projectId={projectId}
							siteId={siteId}
							canWrite={canWrite}
						/>
					</div>
				)}

				{/* Danger zone */}
				{canWrite && (
					<div className="rounded-xl border border-border/60 bg-card px-5 py-4 flex items-center justify-between gap-3">
						<div>
							<p className="text-sm font-medium">
								{t("sites.detail.delete.title")}
							</p>
							<p className="text-xs text-muted-foreground mt-0.5">
								{t("sites.detail.delete.description")}
							</p>
						</div>
						<AlertDialog open={deleteOpen} onOpenChange={setDeleteOpen}>
							<AlertDialogTrigger
								render={
									<Button
										variant="outline"
										size="sm"
										className="text-destructive"
									>
										<Trash2 className="size-4 mr-1.5" />
										{t("sites.detail.delete.action")}
									</Button>
								}
							/>
							<AlertDialogContent>
								<AlertDialogHeader>
									<AlertDialogTitle>
										{t("sites.detail.delete.confirmTitle")}
									</AlertDialogTitle>
									<AlertDialogDescription>
										{t("sites.detail.delete.confirmDescription", {
											name: site.name,
										})}
									</AlertDialogDescription>
								</AlertDialogHeader>
								<AlertDialogFooter>
									<AlertDialogCancel>
										{t("sites.detail.delete.cancel")}
									</AlertDialogCancel>
									<AlertDialogAction
										onClick={() => deleteMutation.mutate()}
										disabled={deleteMutation.isPending}
									>
										{deleteMutation.isPending
											? t("sites.detail.delete.deleting")
											: t("sites.detail.delete.confirm")}
									</AlertDialogAction>
								</AlertDialogFooter>
							</AlertDialogContent>
						</AlertDialog>
					</div>
				)}
			</div>

			<SiteDuplicateDialog
				projectId={projectId}
				site={site}
				open={duplicateOpen}
				onOpenChange={setDuplicateOpen}
				onDuplicated={(copy) =>
					void navigate({
						to: "/projects/$projectId/sites/$siteId",
						params: { projectId, siteId: copy.id },
					})
				}
			/>
			<SiteRepoLinkDialog
				projectId={projectId}
				site={site}
				open={linkRepoOpen}
				onOpenChange={setLinkRepoOpen}
			/>
		</div>
	);
}
