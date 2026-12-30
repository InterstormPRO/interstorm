import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	AlertTriangle,
	Check,
	ExternalLink,
	Play,
	RefreshCw,
	RotateCcw,
	X,
} from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { SiteFormPanel } from "@/components/projects/sites/studio/site-form-panel";
import { SiteInlineEditor } from "@/components/projects/sites/studio/site-inline-editor";
import { SiteStudioChat } from "@/components/projects/sites/studio/site-studio-chat";
import { SiteStudioCodeView } from "@/components/projects/sites/studio/site-studio-code-view";
import { SiteStudioPagesStrip } from "@/components/projects/sites/studio/site-studio-pages-strip";
import { useInlineField } from "@/components/projects/sites/studio/use-inline-field";
import { useSitePreview } from "@/components/projects/sites/studio/use-site-preview";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import {
	environmentQueryOptions,
	environmentsKey,
	startEnvironment,
} from "@/lib/environment-api";
import { notifyError } from "@/lib/notify";
import {
	kitManifestQueryOptions,
	retrySite,
	type Site,
	sitePublishStatusQueryOptions,
	sitesKey,
} from "@/lib/site-api";
import { cn } from "@/lib/utils";

// The studio itself (sites studio plan, stage 1): the site's live preview on
// the left, the agent chat on the right, and the page strip underneath the
// preview. Nothing else lives here — branding, domains, forms and every
// engineering panel moved to the two sibling tabs.
//
// The preview is the workspace's astro dev server, so it shows unsaved-to-git
// work instantly; the header's address shows what is actually published. A
// finished agent turn reloads the frame (the dev server recompiles on its own,
// but the injected runtime and the page state do not), and so does a publish
// that lands a new deploy row.
export function SiteStudio({
	projectId,
	site,
	canWrite,
	conversationId,
	seedInstruction,
	onConversationChange,
	onSeedConsumed,
}: {
	projectId: string;
	site: Site;
	canWrite: boolean;
	conversationId: string | null;
	seedInstruction?: string | null;
	onConversationChange: (id: string | null) => void;
	onSeedConsumed?: () => void;
}) {
	const { t, i18n } = useTranslation("projects");
	const queryClient = useQueryClient();
	const iframeRef = useRef<HTMLIFrameElement | null>(null);
	const previewBoxRef = useRef<HTMLDivElement | null>(null);
	const [activeRoute, setActiveRoute] = useState("/");
	const preview = useSitePreview({
		projectId,
		siteId: site.id,
		environmentId: site.environment_id,
	});
	const ready = site.status === "ready" && !!site.environment_id;
	const statusQuery = useQuery({
		...sitePublishStatusQueryOptions(projectId, site.id),
		enabled: ready,
	});

	// Asks the injected runtime to reload; a frame without it stays as it is,
	// which is why the header's reload button also reassigns the src.
	const reloadPreview = useCallback(() => {
		iframeRef.current?.contentWindow?.postMessage({ type: "paca:reload" }, "*");
	}, []);

	const hardReload = useCallback(() => {
		const frame = iframeRef.current;
		if (!frame) return;
		if (frame.contentWindow) {
			frame.contentWindow.postMessage({ type: "paca:reload" }, "*");
		}
		const src = frame.getAttribute("src");
		if (src) {
			frame.src = "about:blank";
			frame.src = src;
		}
	}, []);

	// Brings the preview up on first visit — the studio's whole point is to see
	// the site, not to hunt for a button. The start can take a while (port
	// forward + possible environment restart), so it runs once and never
	// retries on its own after a failure.
	const autoStartedRef = useRef(false);
	useEffect(() => {
		if (!ready || autoStartedRef.current || preview.previewUrl) return;
		autoStartedRef.current = true;
		preview.start();
	}, [ready, preview.previewUrl, preview.start]);

	// The injected runtime announces the path of every document it boots in, so the
	// strip follows a link clicked inside the preview instead of only the pills the
	// user pressed. Trailing slashes are dropped because the page list reports
	// routes as `/about` while astro answers `/about/`.
	const onPreviewNavigation = useCallback((pathname: string) => {
		setActiveRoute(pathname.length > 1 ? pathname.replace(/\/+$/, "") : "/");
	}, []);

	// Inline editing (stage 3): the frame reports the marker the owner clicked and
	// the popover opens over it. For a read-only visitor the frame stays a plain
	// page — a click navigates, it never opens an editor.
	const inline = useInlineField({
		previewUrl: preview.previewUrl,
		iframeRef,
		enabled: canWrite,
		onNavigation: onPreviewNavigation,
	});
	// The kit's field contract, read once per studio visit: it turns a marker's path
	// into a label and tells the popover whether the field is a list.
	const manifestQuery = useQuery({
		...kitManifestQueryOptions(projectId, site.id),
		enabled: ready && canWrite,
	});

	// A saved field is a workspace commit, so the frame has to repaint and the
	// header's publish state has a queue entry to catch up with.
	const onInlineSaved = useCallback(() => {
		void queryClient.invalidateQueries({
			queryKey: [...sitesKey(projectId), site.id, "publish-status"] as const,
		});
		void queryClient.invalidateQueries({
			queryKey: [...sitesKey(projectId), site.id, "pages"] as const,
		});
		reloadPreview();
	}, [projectId, site.id, queryClient, reloadPreview]);

	// A publish pass that reached a terminal status changed what the address
	// serves; the workspace files it reads from changed too.
	const lastDeployIdRef = useRef<string | null>(null);
	useEffect(() => {
		const last = statusQuery.data?.last_deploy;
		if (!last) return;
		const prev = lastDeployIdRef.current;
		lastDeployIdRef.current = last.id;
		if (prev && prev !== last.id && last.status !== "pending") {
			void queryClient.invalidateQueries({
				queryKey: [...sitesKey(projectId), site.id, "pages"] as const,
			});
			reloadPreview();
		}
	}, [
		statusQuery.data?.last_deploy,
		projectId,
		site.id,
		queryClient,
		reloadPreview,
	]);

	const onTurnSettled = useCallback(() => {
		void queryClient.invalidateQueries({
			queryKey: [...sitesKey(projectId), site.id, "pages"] as const,
		});
		void queryClient.invalidateQueries({
			queryKey: [...sitesKey(projectId), site.id, "publish-status"] as const,
		});
		reloadPreview();
	}, [projectId, site.id, queryClient, reloadPreview]);

	const retryMutation = useMutation({
		meta: { success: "updated", subject: "site", silent: true },
		mutationFn: () => retrySite(projectId, site.id),
		onSuccess: () => {
			void queryClient.invalidateQueries({
				queryKey: [...sitesKey(projectId), site.id],
			});
			void queryClient.invalidateQueries({ queryKey: sitesKey(projectId) });
		},
		onError: (error) => notifyError(error),
	});

	// Most provisioning failures are the site's environment being unreachable
	// rather than the scaffold being wrong, so the banner offers starting it.
	const restartEnvMutation = useMutation({
		meta: { success: "started", subject: "environment", silent: true },
		mutationFn: () => startEnvironment(projectId, site.environment_id ?? ""),
		onSuccess: () => {
			if (!site.environment_id) return;
			void queryClient.invalidateQueries({
				queryKey: [...environmentsKey(projectId), site.environment_id],
			});
			void queryClient.invalidateQueries({
				queryKey: [...sitesKey(projectId), site.id],
			});
		},
		onError: (error) => notifyError(error),
	});

	// Stage 5: what a turn did to the site, read off publish-status rather than off
	// the chat. The baseline is HEAD the moment a turn starts: a HEAD that moved
	// means the workspace carries the agent's commit, and a published_sha that
	// caught up with it means the live address serves it. Nothing is claimed while
	// the pass is still running, because the header's indicator already says so.
	const [turn, setTurn] = useState<{ headSha: string } | null>(null);
	const onTurnStart = useCallback(() => {
		setTurn({ headSha: statusQuery.data?.head_sha ?? "" });
	}, [statusQuery.data?.head_sha]);
	const headSha = statusQuery.data?.head_sha ?? "";
	const publishedSha = statusQuery.data?.published_sha ?? "";
	const turnChanged = !!turn && headSha !== turn.headSha;
	const turnPublished =
		turnChanged && !!publishedSha && publishedSha === headSha;

	// An environment that is not running answers no port, so the empty frame is not
	// a preview problem: say which it is and offer the action that resolves it.
	const envQuery = useQuery({
		...environmentQueryOptions(projectId, site.environment_id ?? ""),
		enabled: !!site.environment_id,
	});
	const envStopped = ready && envQuery.data?.status === "stopped";

	// Narrow screens cannot hold a preview and a chat side by side. Both stay
	// reachable through a switch instead of one very long scroll.
	const [mobileView, setMobileView] = useState<"preview" | "chat">("preview");

	// The preview column flips between the rendered page and its source file
	// (the code view), which follows the active route like the frame does.
	const [previewView, setPreviewView] = useState<"preview" | "code">("preview");

	const src = preview.previewUrl
		? activeRoute === "/"
			? preview.previewUrl
			: `${preview.previewUrl}${activeRoute}`
		: null;

	return (
		<div className="flex flex-col min-h-0">
			{(site.status === "creating" || site.status === "provisioning") && (
				<div className="mx-3 mt-3 rounded-xl border border-border/60 bg-card px-4 py-3 flex items-center gap-3">
					<Spinner aria-hidden="true" className="size-4 text-primary" />
					<p className="text-sm text-muted-foreground">
						{t("sites.detail.provisioning")}
					</p>
				</div>
			)}
			{site.status === "error" && (
				<div className="mx-3 mt-3 rounded-xl border border-destructive/30 bg-destructive/5 px-4 py-3 space-y-2">
					<div className="flex items-start gap-2">
						<AlertTriangle className="size-4 mt-0.5 shrink-0 text-destructive" />
						<div className="min-w-0 flex-1">
							<p className="text-sm font-medium text-destructive">
								{t("sites.detail.error.title")}
							</p>
							{site.error_message && (
								<p className="text-xs text-muted-foreground font-mono whitespace-pre-wrap break-words mt-1">
									{site.error_message}
								</p>
							)}
						</div>
						{canWrite && (
							<div className="flex items-center gap-2 shrink-0">
								<Button
									size="sm"
									variant="outline"
									onClick={() => retryMutation.mutate()}
									disabled={retryMutation.isPending}
								>
									<RotateCcw className="size-4 mr-1.5" />
									{t("sites.detail.error.retry")}
								</Button>
								{site.environment_id && (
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
					</div>
				</div>
			)}

			<div className="flex flex-col lg:flex-row gap-3 p-3 min-h-0 lg:h-[calc(100vh-11rem)]">
				{/* Below the breakpoint the halves stack and only one is shown: a
				    preview squeezed to a phone width is neither clickable nor
				    readable, and a chat under it is unreachable anyway. */}
				<div className="flex items-center gap-1 lg:hidden">
					<Button
						variant={mobileView === "preview" ? "secondary" : "ghost"}
						size="sm"
						className="text-xs"
						onClick={() => setMobileView("preview")}
					>
						{t("sites.studio.preview.label")}
					</Button>
					<Button
						variant={mobileView === "chat" ? "secondary" : "ghost"}
						size="sm"
						className="text-xs"
						onClick={() => setMobileView("chat")}
					>
						{t("sites.studio.chat.title")}
					</Button>
				</div>

				{/* Preview column */}
				<div
					className={cn(
						"flex-1 min-w-0 flex flex-col gap-2",
						mobileView === "chat" && "hidden lg:flex",
					)}
				>
					<div className="flex items-center gap-2 shrink-0">
						<div className="inline-flex items-center rounded-lg border border-border/60 p-0.5 shrink-0">
							<Button
								variant={previewView === "preview" ? "secondary" : "ghost"}
								size="sm"
								className="h-6 px-2 text-xs"
								onClick={() => setPreviewView("preview")}
							>
								{t("sites.studio.preview.label")}
							</Button>
							<Button
								variant={previewView === "code" ? "secondary" : "ghost"}
								size="sm"
								className="h-6 px-2 text-xs"
								onClick={() => {
									// The frame is about to unmount: its markers are gone.
									inline.clear();
									setPreviewView("code");
								}}
								disabled={!ready}
							>
								{t("sites.studio.code.tab")}
							</Button>
						</div>
						<code className="text-[11px] font-mono truncate flex-1 text-muted-foreground">
							{src ?? t("sites.studio.preview.starting")}
						</code>
						{src && (
							<>
								<Button
									variant="ghost"
									size="icon"
									className="size-7 shrink-0 text-muted-foreground hover:text-foreground"
									title={t("sites.detail.preview.reload")}
									onClick={hardReload}
								>
									<RefreshCw className="size-3.5" />
								</Button>
								<a
									href={src}
									target="_blank"
									rel="noopener noreferrer"
									className="inline-flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground transition-colors shrink-0"
								>
									<ExternalLink className="size-3.5" />
									{t("sites.detail.preview.openNew")}
								</a>
							</>
						)}
						<Button
							size="sm"
							variant="outline"
							className="shrink-0 text-xs"
							onClick={() => preview.start()}
							disabled={!ready || preview.starting || preview.applyingRestart}
						>
							{preview.starting ? (
								<Spinner aria-hidden="true" className="mr-1.5 size-3.5" />
							) : (
								<Play className="size-3.5 mr-1.5" />
							)}
							{src
								? t("sites.detail.preview.restart")
								: t("sites.detail.preview.start")}
						</Button>
					</div>

					{turnChanged && (
						// The turn's outcome in the studio's own terms: the workspace has
						// a commit, and the address either serves it or is about to.
						<div className="flex items-center gap-2 rounded-xl border border-border/60 bg-card px-3 py-2 shrink-0">
							<Check className="size-3.5 shrink-0 text-success" />
							<span className="text-xs min-w-0">
								{t("sites.studio.turn.changes")}
								{turnPublished && (
									<span className="text-muted-foreground">
										{" · "}
										<span className="text-success">
											{t("sites.studio.turn.published")}
										</span>
									</span>
								)}
							</span>
							{!turnPublished && (
								<span className="inline-flex items-center gap-1.5 text-[11px] text-muted-foreground shrink-0">
									{statusQuery.data?.active_deploy ? (
										<>
											<Spinner aria-hidden="true" className="size-3" />
											{t("sites.studio.turn.publishing")}
										</>
									) : (
										t("sites.studio.turn.waiting")
									)}
								</span>
							)}
							<Button
								variant="ghost"
								size="icon"
								className="ml-auto size-6 shrink-0 text-muted-foreground hover:text-foreground"
								title={t("sites.studio.turn.dismiss")}
								onClick={() => setTurn(null)}
							>
								<X className="size-3.5" />
							</Button>
						</div>
					)}

					<div
						ref={previewBoxRef}
						className={cn(
							"relative flex-1 min-h-[420px] rounded-xl border border-border/60 bg-card overflow-hidden",
							!src &&
								previewView !== "code" &&
								"flex items-center justify-center",
						)}
					>
						{previewView === "code" ? (
							<SiteStudioCodeView
								projectId={projectId}
								siteId={site.id}
								activeRoute={activeRoute}
								canWrite={canWrite}
								onSaved={onInlineSaved}
								onDeleted={() => {
									// The page has no file to edit any more, so the editor
									// falls back to the home page it must always answer.
									inline.clear();
									setActiveRoute("/");
								}}
							/>
						) : src ? (
							<iframe
								ref={iframeRef}
								src={src}
								title={t("sites.detail.preview.title")}
								className="w-full h-full bg-white"
							/>
						) : preview.pendingApply ? (
							<div className="px-6 py-6 space-y-3 text-center">
								<p className="text-sm text-warning">
									{t("sites.detail.preview.pendingRestart")}
								</p>
								{preview.restartPendingFailed && (
									<p className="text-xs text-destructive">
										{t("sites.detail.preview.applyRestartFailed")}
									</p>
								)}
								<Button
									size="sm"
									variant="outline"
									onClick={() => preview.applyPendingRestart()}
									disabled={preview.applyingRestart}
								>
									{t("sites.detail.preview.applyRestart")}
								</Button>
							</div>
						) : envStopped ? (
							// The frame has nothing to point at while the environment is
							// down; starting it is the whole fix.
							<div className="px-6 py-6 space-y-2 text-center">
								<p className="text-sm text-foreground">
									{t("sites.studio.preview.envStopped")}
								</p>
								<p className="text-xs text-muted-foreground">
									{t("sites.studio.preview.envStoppedHint")}
								</p>
								<Button
									size="sm"
									variant="outline"
									onClick={() => restartEnvMutation.mutate()}
									disabled={!canWrite || restartEnvMutation.isPending}
								>
									{restartEnvMutation.isPending ? (
										<Spinner aria-hidden="true" className="mr-1.5 size-3.5" />
									) : (
										<Play className="size-3.5 mr-1.5" />
									)}
									{t("sites.studio.preview.startEnv")}
								</Button>
							</div>
						) : preview.failed ? (
							<div className="px-6 py-6 space-y-2 text-center">
								<p className="text-sm text-destructive">
									{t("sites.detail.preview.failedTitle")}
								</p>
								<p className="text-xs text-muted-foreground">
									{t("sites.detail.preview.failedHint")}
								</p>
								<Button
									size="sm"
									variant="outline"
									onClick={() => preview.start()}
									disabled={preview.starting}
								>
									{preview.starting ? (
										<Spinner aria-hidden="true" className="mr-1.5 size-3.5" />
									) : (
										<RefreshCw className="size-3.5 mr-1.5" />
									)}
									{t("sites.studio.preview.retry")}
								</Button>
							</div>
						) : (
							<Skeleton className="absolute inset-0 rounded-none" />
						)}
						{src && canWrite && previewView === "preview" && (
							<SiteInlineEditor
								projectId={projectId}
								siteId={site.id}
								containerRef={previewBoxRef}
								active={inline.active}
								manifest={manifestQuery.data}
								locale={i18n.language}
								canWrite={canWrite}
								onSaved={onInlineSaved}
								onClose={inline.clear}
								onFocusField={inline.focus}
							/>
						)}
						{src && canWrite && previewView === "preview" && (
							// A clicked form opens its own panel instead of the field
							// editor: its rows live in the site's tables, not in the page's
							// content entry, so the two never show at once.
							<SiteFormPanel
								projectId={projectId}
								siteId={site.id}
								containerRef={previewBoxRef}
								active={inline.activeForm}
								canWrite={canWrite}
								onSaved={onInlineSaved}
								onClose={inline.clear}
							/>
						)}
					</div>

					{ready && (
						<SiteStudioPagesStrip
							projectId={projectId}
							siteId={site.id}
							activeRoute={activeRoute}
							canWrite={canWrite}
							onSelect={(page) => {
								// Another document is about to load: its markers are not
								// the field the popover is editing.
								inline.clear();
								setActiveRoute(page.route);
							}}
							onPageCreated={(page) => {
								inline.clear();
								setActiveRoute(page.route);
							}}
						/>
					)}
				</div>

				{/* Chat column */}
				<div
					className={cn(
						"w-full lg:w-[420px] xl:w-[480px] shrink-0 min-h-[480px] lg:min-h-0",
						mobileView === "preview" && "hidden lg:block",
					)}
				>
					<SiteStudioChat
						projectId={projectId}
						site={site}
						canWrite={canWrite}
						conversationId={conversationId}
						seedInstruction={seedInstruction}
						onConversationChange={onConversationChange}
						onSeedConsumed={onSeedConsumed}
						onTurnStart={onTurnStart}
						onTurnSettled={onTurnSettled}
					/>
				</div>
			</div>
		</div>
	);
}
