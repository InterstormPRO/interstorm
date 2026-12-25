import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router";
import {
	Boxes,
	CopyPlus,
	FolderOpen,
	GitCommit,
	Link2,
	Play,
	Server,
	Sparkles,
	Trash2,
	Upload,
} from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { SiteAiFilesPanel } from "@/components/projects/sites/site-ai-files-panel";
import { SiteContentEditor } from "@/components/projects/sites/site-content-editor";
import { SiteDeployPanel } from "@/components/projects/sites/site-deploy-panel";
import { SiteDuplicateDialog } from "@/components/projects/sites/site-duplicate-dialog";
import { SiteImageScope } from "@/components/projects/sites/site-image-generate-dialog";
import { SiteImagesPanel } from "@/components/projects/sites/site-images-panel";
import { SiteImportPanel } from "@/components/projects/sites/site-import-panel";
import { SiteImportWizard } from "@/components/projects/sites/site-import-wizard";
import { SitePagesPanel } from "@/components/projects/sites/site-pages-panel";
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
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { useProjectPermissions } from "@/hooks/use-project-permissions";
import { environmentsKey, startEnvironment } from "@/lib/environment-api";
import { gitRepositoriesQueryOptions } from "@/lib/git-api";
import { notifyError } from "@/lib/notify";
import {
	applySiteKit,
	commitSiteWorkspace,
	deleteSite,
	siteQueryOptions,
	sitesKey,
} from "@/lib/site-api";
import { cn } from "@/lib/utils";

// «Для разработчика» (sites studio plan, stage 1): everything that used to be a
// panel on the site page, kept as-is and moved behind one tab. These are the
// tools that talk to the workspace rather than to the site — collections and
// schemas, files, imports, the deploy ledger, the Git link, the kit, deletion.
//
// Two actions hand a request back to the studio instead of doing the work here:
// «Translate with AI» and a page's «Edit with AI» both navigate to
// `?ask=<instruction>`, which the studio's composer takes as its text.
const DEV_TABS = [
	"content",
	"pages",
	"images",
	"import",
	"deploy",
	"repo",
	"ai",
	"kit",
	"danger",
] as const;
type DevTab = (typeof DEV_TABS)[number];

const DEV_ICONS: Record<DevTab, typeof Boxes> = {
	content: Boxes,
	pages: FolderOpen,
	images: Upload,
	import: Upload,
	deploy: Play,
	repo: Link2,
	ai: Sparkles,
	kit: Boxes,
	danger: Trash2,
};

export const Route = createFileRoute(
	"/_authenticated/projects/$projectId/sites/$siteId/dev",
)({
	validateSearch: (search: Record<string, unknown>): { tab?: DevTab } => ({
		tab: DEV_TABS.includes(search.tab as DevTab)
			? (search.tab as DevTab)
			: "content",
	}),
	component: SiteDevPage,
});

function SiteDevPage() {
	const { t } = useTranslation("projects");
	const { projectId, siteId } = Route.useParams();
	const { tab } = Route.useSearch();
	const navigate = useNavigate();
	const queryClient = useQueryClient();
	const { hasProjectPermission } = useProjectPermissions(projectId);
	const canWrite = hasProjectPermission("sites:write");
	const canManageTargets = hasProjectPermission("connections:write");
	const {
		data: site,
		isLoading,
		error: siteError,
	} = useQuery(siteQueryOptions(projectId, siteId));
	const { data: repositories } = useQuery(
		gitRepositoriesQueryOptions(projectId),
	);

	const [linkRepoOpen, setLinkRepoOpen] = useState(false);
	const [duplicateOpen, setDuplicateOpen] = useState(false);
	const [deleteOpen, setDeleteOpen] = useState(false);
	const [commitMessage, setCommitMessage] = useState("");

	const ready = site?.status === "ready";

	// Both hand-offs land on the studio's composer, which is where an agent
	// request belongs now that the site has one chat column.
	const askAgent = (instruction: string) =>
		void navigate({
			to: "/projects/$projectId/sites/$siteId",
			params: { projectId, siteId },
			search: { ask: instruction, chat: null },
		});

	const selectTab = (next: DevTab) =>
		void navigate({
			to: "/projects/$projectId/sites/$siteId/dev",
			params: { projectId, siteId },
			search: { tab: next },
			replace: true,
		});

	const invalidateSite = () => {
		void queryClient.invalidateQueries({
			queryKey: [...sitesKey(projectId), siteId],
		});
		void queryClient.invalidateQueries({
			queryKey: [...sitesKey(projectId), siteId, "publish-status"] as const,
		});
		void queryClient.invalidateQueries({
			queryKey: [...sitesKey(projectId), siteId, "pages"] as const,
		});
	};

	const commitMutation = useMutation({
		meta: { success: "created", subject: "site", silent: true },
		mutationFn: () =>
			commitSiteWorkspace(
				projectId,
				siteId,
				commitMessage.trim() || t("sites.dev.commitDefaultMessage"),
			),
		onSuccess: (result) => {
			setCommitMessage("");
			invalidateSite();
			if (!result.committed) {
				// The mutation's own toast already says "created"; a clean tree is
				// worth its quieter line instead.
				toast.add({
					type: "info",
					title: t("sites.dev.commitNothing"),
				});
			}
		},
		onError: (error) => notifyError(error),
	});

	const kitMutation = useMutation({
		meta: { success: "updated", subject: "site", silent: true },
		mutationFn: () => applySiteKit(projectId, siteId),
		onSuccess: () => {
			invalidateSite();
			void queryClient.invalidateQueries({ queryKey: sitesKey(projectId) });
		},
		onError: (error) => notifyError(error),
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
		onError: (error) => notifyError(error),
	});

	// Same shortcut the studio's error banner offers: most workspace failures
	// are an environment that stopped, and the retry walks back into it.
	const restartEnvMutation = useMutation({
		meta: { success: "started", subject: "environment", silent: true },
		mutationFn: () => startEnvironment(projectId, site?.environment_id ?? ""),
		onSuccess: () => {
			if (!site?.environment_id) return;
			void queryClient.invalidateQueries({
				queryKey: [...environmentsKey(projectId), site.environment_id],
			});
			invalidateSite();
		},
		onError: (error) => notifyError(error),
	});

	if (isLoading || !site) {
		return (
			<div className="p-6 space-y-4">
				<Skeleton className="h-10 rounded-xl" />
				<Skeleton className="h-64 rounded-xl" />
				{siteError && (
					<p className="text-sm text-destructive">
						{t("sites.detail.notFound.title")}
					</p>
				)}
			</div>
		);
	}

	const repository = site.repository_id
		? repositories?.find((r) => r.id === site.repository_id)
		: undefined;

	return (
		<div className="p-4 space-y-4 max-w-4xl">
			<div className="flex flex-wrap items-center gap-1.5">
				{DEV_TABS.map((value) => {
					const Icon = DEV_ICONS[value];
					return (
						<button
							key={value}
							type="button"
							onClick={() => selectTab(value)}
							className={cn(
								"inline-flex items-center gap-1.5 rounded-full border px-3 py-1.5 text-xs transition-colors",
								tab === value
									? "border-primary/50 bg-primary/10 text-foreground"
									: "border-border/60 text-muted-foreground hover:text-foreground hover:bg-muted/50",
							)}
						>
							<Icon className="size-3.5" />
							{t(`sites.dev.tab.${value}`)}
						</button>
					);
				})}
			</div>

			{!ready && (
				<div className="rounded-xl border border-border/60 bg-card px-4 py-3 flex items-center gap-3 flex-wrap">
					<p className="text-xs text-muted-foreground flex-1">
						{t("sites.dev.waitingForWorkspace")}
					</p>
					{site.status === "error" && canWrite && site.environment_id && (
						<Button
							size="sm"
							variant="outline"
							onClick={() => restartEnvMutation.mutate()}
							disabled={restartEnvMutation.isPending}
						>
							<Play className="size-4 mr-1.5" />
							{t("sites.detail.error.restartEnv")}
						</Button>
					)}
				</div>
			)}

			{tab === "content" && ready && (
				<SiteImageScope projectId={projectId} siteId={siteId}>
					<SiteContentEditor
						projectId={projectId}
						siteId={siteId}
						canWrite={canWrite}
						locales={site.locales}
						defaultLocale={site.default_locale}
						onTranslate={askAgent}
					/>
				</SiteImageScope>
			)}

			{tab === "pages" && ready && (
				<SitePagesPanel
					projectId={projectId}
					siteId={siteId}
					environmentId={site.environment_id ?? ""}
					canWrite={canWrite}
					onEditWithAi={askAgent}
				/>
			)}

			{tab === "images" && ready && (
				<SiteImagesPanel
					projectId={projectId}
					siteId={siteId}
					canWrite={canWrite}
				/>
			)}

			{tab === "import" && ready && (
				<SiteImportTab
					projectId={projectId}
					siteId={siteId}
					canWrite={canWrite}
				/>
			)}

			{tab === "deploy" && ready && (
				<SiteDeployPanel
					projectId={projectId}
					siteId={siteId}
					site={site}
					canWrite={canWrite}
					canManageTargets={canManageTargets}
				/>
			)}

			{tab === "repo" && (
				<div className="space-y-3">
					<div className="rounded-xl border border-border/60 bg-card divide-y divide-border/50">
						<div className="flex items-center justify-between gap-3 px-5 py-3.5">
							<span className="text-xs text-muted-foreground">
								{t("sites.detail.overview.repository")}
							</span>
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
								<span className="flex items-center gap-2">
									<Link
										to="/projects/$projectId/environments/$environmentId"
										params={{
											projectId,
											environmentId: site.environment_id,
										}}
										className="inline-flex items-center gap-1.5 text-xs hover:text-primary transition-colors"
									>
										<Server className="size-3.5" />
										{t("sites.detail.overview.environmentOpen")}
									</Link>
									{site.status === "error" && canWrite && (
										<Button
											variant="ghost"
											size="sm"
											className="h-7 px-2 text-xs"
											onClick={() => restartEnvMutation.mutate()}
											disabled={restartEnvMutation.isPending}
										>
											<Play className="size-3.5 mr-1" />
											{t("sites.dev.startEnvironment")}
										</Button>
									)}
								</span>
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

					{/* A manual commit is the escape hatch for work an agent left
					    unlanded; stage 2 makes it work without a repository. */}
					{canWrite && ready && (
						<div className="rounded-xl border border-border/60 bg-card px-5 py-4 space-y-2">
							<p className="text-xs text-muted-foreground">
								{t("sites.dev.commitHint")}
							</p>
							<div className="flex items-center gap-2">
								<Input
									value={commitMessage}
									placeholder={t("sites.dev.commitPlaceholder")}
									onChange={(e) => setCommitMessage(e.target.value)}
									className="text-xs font-mono"
								/>
								<Button
									size="sm"
									variant="outline"
									onClick={() => commitMutation.mutate()}
									disabled={commitMutation.isPending}
								>
									{commitMutation.isPending ? (
										<Spinner aria-hidden="true" className="mr-1.5" />
									) : (
										<GitCommit className="size-4 mr-1.5" />
									)}
									{t("sites.dev.commit")}
								</Button>
							</div>
						</div>
					)}
				</div>
			)}

			{tab === "ai" && (
				<div className="space-y-3">
					<SiteAiFilesPanel
						projectId={projectId}
						siteId={siteId}
						canWrite={canWrite}
					/>
					<Link
						to="/projects/$projectId/sites/$siteId/ai-files"
						params={{ projectId, siteId }}
						className="inline-flex items-center gap-1.5 text-xs text-muted-foreground hover:text-foreground transition-colors"
					>
						<FolderOpen className="size-3.5" />
						{t("sites.detail.aiFiles.title")}
					</Link>
				</div>
			)}

			{tab === "kit" && (
				<div className="rounded-xl border border-border/60 bg-card px-5 py-4 space-y-3">
					<p className="text-xs text-muted-foreground">
						{t("sites.dev.kitHint")}
					</p>
					{kitMutation.data && (
						<div className="flex items-center gap-2 text-xs">
							<Badge variant="secondary" className="text-[10px]">
								{kitMutation.data.applied
									? t("sites.dev.kitApplied")
									: t("sites.dev.kitSkipped")}
							</Badge>
							<span className="text-muted-foreground font-mono">
								{`${kitMutation.data.files} files · ${kitMutation.data.forms} forms`}
							</span>
						</div>
					)}
					<Button
						size="sm"
						variant="outline"
						onClick={() => kitMutation.mutate()}
						disabled={!canWrite || !ready || kitMutation.isPending}
					>
						{kitMutation.isPending ? (
							<Spinner aria-hidden="true" className="mr-1.5" />
						) : (
							<Boxes className="size-4 mr-1.5" />
						)}
						{t("sites.dev.kitApply")}
					</Button>
				</div>
			)}

			{tab === "danger" && (
				<div className="space-y-3">
					{canWrite && ready && (
						<div className="rounded-xl border border-border/60 bg-card px-5 py-4 flex items-center justify-between gap-3">
							<div>
								<p className="text-sm font-medium">
									{t("sites.duplicateDialog.duplicate")}
								</p>
								<p className="text-xs text-muted-foreground mt-0.5">
									{t("sites.dev.duplicateHint")}
								</p>
							</div>
							<Button
								variant="outline"
								size="sm"
								onClick={() => setDuplicateOpen(true)}
							>
								<CopyPlus className="size-4 mr-1.5" />
								{t("sites.duplicateDialog.duplicate")}
							</Button>
						</div>
					)}
					{canWrite && (
						<div className="rounded-xl border border-destructive/30 bg-destructive/5 px-5 py-4 flex items-center justify-between gap-3">
							<div>
								<p className="text-sm font-medium text-destructive">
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
			)}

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

// The import tab, in two layers (sites studio plan, stage 4): the wizard walks a
// first migration step by step, and the panel below stays the full editor — the
// tree, the manual list and the whole ledger of past passes. One API behind both.
function SiteImportTab({
	projectId,
	siteId,
	canWrite,
}: {
	projectId: string;
	siteId: string;
	canWrite: boolean;
}) {
	const { t } = useTranslation("projects");
	const [wizardOpen, setWizardOpen] = useState(false);
	return (
		<div className="space-y-3">
			<div className="flex flex-wrap items-center gap-3 rounded-xl border border-border/60 bg-card px-5 py-3">
				<div className="min-w-0 flex-1">
					<p className="text-sm font-medium">{t("sites.wizard.title")}</p>
					<p className="text-xs text-muted-foreground mt-0.5">
						{t("sites.wizard.sourceNote")}
					</p>
				</div>
				<Button
					size="sm"
					disabled={!canWrite}
					onClick={() => setWizardOpen(true)}
				>
					<Upload className="size-4 mr-1.5" />
					{t("sites.wizard.entry")}
				</Button>
			</div>
			<SiteImportWizard
				projectId={projectId}
				siteId={siteId}
				open={wizardOpen}
				onOpenChange={setWizardOpen}
				canWrite={canWrite}
			/>
			<SiteImportPanel
				projectId={projectId}
				siteId={siteId}
				canWrite={canWrite}
			/>
		</div>
	);
}
