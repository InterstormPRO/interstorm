import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { History, RotateCcw } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import {
	AlertDialog,
	AlertDialogAction,
	AlertDialogCancel,
	AlertDialogContent,
	AlertDialogDescription,
	AlertDialogFooter,
	AlertDialogHeader,
	AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
	Sheet,
	SheetContent,
	SheetDescription,
	SheetHeader,
	SheetTitle,
} from "@/components/ui/sheet";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { notifyError } from "@/lib/notify";
import {
	deploysQueryOptions,
	rollbackDeploy,
	type SiteDeploy,
	sitesKey,
} from "@/lib/site-api";
import { cn } from "@/lib/utils";

// The site's version history (sites studio plan, stage 5). Every publish — the
// studio's queue, a button, a push — is one row of the deploy ledger, and the
// workspace's local git is what makes those rows returnable: a rollback rebuilds
// the site from that commit and ships it, so the address and the files behind it
// both step back.
//
// The ledger is already presented in Настройки → Публикация, together with the
// targets. This sheet is the same read with one job: pick a version and go back
// to it, without leaving the studio.

const DEPLOY_STATUS_COLORS: Record<string, string> = {
	pending: "border-border text-muted-foreground",
	running: "border-primary/40 text-primary",
	success: "border-success/40 text-success",
	failed: "border-destructive/40 text-destructive",
};

/** The short sha the row is identified by; the full one goes into the title. */
function shaLabel(sha: string): string {
	return sha.slice(0, 7);
}

export function SiteVersionHistory({
	projectId,
	siteId,
	canWrite,
	publishedSha,
	open,
	onOpenChange,
	onRolledBack,
}: {
	projectId: string;
	siteId: string;
	canWrite: boolean;
	/** What the live address serves right now, so the row can say so. */
	publishedSha: string;
	open: boolean;
	onOpenChange: (next: boolean) => void;
	/** A rollback is a workspace change: the studio reloads its preview. */
	onRolledBack?: () => void;
}) {
	const { t, i18n } = useTranslation("projects");
	const queryClient = useQueryClient();
	// The confirm dialog names the row it was opened for, so a second click while
	// one is pending cannot aim the rollback at another commit.
	const [confirmId, setConfirmId] = useState<string | null>(null);

	const deploysQuery = useQuery({
		...deploysQueryOptions(projectId, siteId),
		enabled: open,
	});
	const deploys = deploysQuery.data?.items ?? [];
	// Only a pass that really shipped has a commit to go back to; the API refuses
	// anything else with DEPLOY_NOT_ROLLBACKABLE, so the button follows the rule.
	const rollbackable = (deploy: SiteDeploy) =>
		canWrite && deploy.status === "success" && !!deploy.commit_sha;
	// The commit a rollback row was rebuilt from. The sheet lists the whole ledger
	// page, so the source is usually above it; when an old rollback points at a
	// row off the page, the label says only what the pass was.
	const rollbackSourceSha = (deploy: SiteDeploy) => {
		const src = deploys.find((x) => x.id === deploy.rollback_of);
		return src?.commit_sha ? shaLabel(src.commit_sha) : "";
	};

	const rollbackMutation = useMutation({
		meta: { success: "started", subject: "deploy", silent: true },
		mutationFn: (deployId: string) =>
			rollbackDeploy(projectId, siteId, deployId),
		onSuccess: () => {
			setConfirmId(null);
			// The ledger gained a row, the workspace moved to another commit and
			// the address is about to change with the pass.
			void queryClient.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "deploys"] as const,
			});
			void queryClient.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "publish-status"] as const,
			});
			void queryClient.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "pages"] as const,
			});
			onRolledBack?.();
		},
		onError: (error) => notifyError(error),
	});

	return (
		<Sheet open={open} onOpenChange={onOpenChange}>
			<SheetContent side="right" className="sm:max-w-md gap-0 p-0">
				<SheetHeader className="border-b border-border/25 bg-muted/20 px-5 py-4 gap-1">
					<SheetTitle className="flex items-center gap-2 font-[Syne] text-base font-bold tracking-tight">
						<History className="size-4 text-muted-foreground" />
						{t("sites.studio.history.title")}
					</SheetTitle>
					<SheetDescription className="text-xs leading-relaxed">
						{t("sites.studio.history.hint")}
					</SheetDescription>
				</SheetHeader>

				<div className="flex-1 overflow-y-auto">
					{deploysQuery.isPending ? (
						<div className="space-y-2 px-5 py-4">
							<Skeleton className="h-14 w-full rounded-xl" />
							<Skeleton className="h-14 w-full rounded-xl" />
							<Skeleton className="h-14 w-full rounded-xl" />
						</div>
					) : deploysQuery.isError ? (
						<div className="px-5 py-4 space-y-2">
							<p className="text-sm text-destructive">
								{t("sites.studio.history.loadFailed")}
							</p>
							<Button
								size="sm"
								variant="outline"
								onClick={() => void deploysQuery.refetch()}
							>
								{t("sites.studio.history.retry")}
							</Button>
						</div>
					) : deploys.length === 0 ? (
						<p className="px-5 py-4 text-sm text-muted-foreground">
							{t("sites.detail.deploy.noDeploys")}
						</p>
					) : (
						<ul className="divide-y divide-border/40">
							{deploys.map((deploy) => {
								const isCurrent =
									!!publishedSha && deploy.commit_sha === publishedSha;
								return (
									<li key={deploy.id} className="space-y-1.5 px-5 py-3">
										<div className="flex items-center gap-2 flex-wrap">
											<Badge
												variant="outline"
												className={cn(
													"text-xs font-medium",
													DEPLOY_STATUS_COLORS[deploy.status],
												)}
											>
												{t(`sites.detail.deploy.status.${deploy.status}`)}
											</Badge>
											<Badge
												variant="secondary"
												className="text-[10px] font-normal"
												title={t("sites.detail.deploy.sourceLabel")}
											>
												{t(
													`sites.detail.deploy.trigger.${deploy.trigger || "manual"}`,
												)}
											</Badge>
											{isCurrent && (
												<Badge className="text-[10px] font-normal">
													{t("sites.studio.history.publishedNow")}
												</Badge>
											)}
											{deploy.rollback_of && (
												<span className="text-[11px] text-muted-foreground">
													{rollbackSourceSha(deploy)
														? t("sites.detail.deploy.rollbackOf", {
																sha: rollbackSourceSha(deploy),
															})
														: t("sites.detail.deploy.rollbackBadge")}
												</span>
											)}
											<span className="ml-auto text-xs text-muted-foreground">
												{new Date(deploy.created_at).toLocaleString(
													i18n.language,
													{ dateStyle: "medium", timeStyle: "short" },
												)}
											</span>
										</div>
										<div className="flex items-center gap-2">
											<code
												className="text-[11px] font-mono text-muted-foreground"
												title={deploy.commit_sha}
											>
												{deploy.commit_sha ? shaLabel(deploy.commit_sha) : "—"}
											</code>
											{rollbackable(deploy) && (
												<Button
													size="sm"
													variant="ghost"
													className="ml-auto h-7 text-xs text-muted-foreground hover:text-foreground"
													disabled={rollbackMutation.isPending}
													onClick={() => setConfirmId(deploy.id)}
												>
													<RotateCcw className="size-3.5 mr-1.5" />
													{t("sites.detail.deploy.rollback")}
												</Button>
											)}
										</div>
										{deploy.status === "failed" && deploy.error_message && (
											// A build log is long and the sheet is narrow: the row keeps
											// the whole text, but inside its own scroll box so one
											// failed pass cannot push the rest of the history away.
											<p className="text-[11px] font-mono text-destructive/80 whitespace-pre-wrap break-words max-h-28 overflow-y-auto rounded-md bg-destructive/5 px-2 py-1.5">
												{deploy.error_message}
											</p>
										)}
									</li>
								);
							})}
						</ul>
					)}
				</div>
			</SheetContent>

			<AlertDialog
				open={!!confirmId}
				onOpenChange={(next) => {
					if (!next) setConfirmId(null);
				}}
			>
				<AlertDialogContent>
					<AlertDialogHeader>
						<AlertDialogTitle>
							{t("sites.studio.history.confirmTitle")}
						</AlertDialogTitle>
						<AlertDialogDescription>
							{t("sites.studio.history.confirmBody", {
								sha: confirmId
									? shaLabel(
											deploys.find((d) => d.id === confirmId)?.commit_sha ?? "",
										)
									: "",
							})}
						</AlertDialogDescription>
					</AlertDialogHeader>
					<AlertDialogFooter>
						<AlertDialogCancel>
							{t("sites.createDialog.cancel")}
						</AlertDialogCancel>
						<AlertDialogAction
							onClick={() => {
								if (confirmId) rollbackMutation.mutate(confirmId);
							}}
							disabled={rollbackMutation.isPending}
						>
							{rollbackMutation.isPending ? (
								<Spinner aria-hidden="true" className="mr-1.5 size-3.5" />
							) : (
								<RotateCcw className="size-3.5 mr-1.5" />
							)}
							{t("sites.detail.deploy.rollback")}
						</AlertDialogAction>
					</AlertDialogFooter>
				</AlertDialogContent>
			</AlertDialog>
		</Sheet>
	);
}
