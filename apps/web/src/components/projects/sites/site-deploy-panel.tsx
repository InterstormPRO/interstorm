import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Rocket, RotateCcw, Trash2, Upload } from "lucide-react";
import { useEffect, useState } from "react";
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
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
	Select,
	SelectContent,
	SelectItem,
	SelectTrigger,
	SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { notifyError } from "@/lib/notify";
import {
	createPublishTarget,
	deletePublishTarget,
	deploysQueryOptions,
	publishSite,
	publishTargetsQueryOptions,
	rollbackDeploy,
	type Site,
	type SiteDeploy,
	sitesKey,
	updateSite,
} from "@/lib/site-api";
import { cn } from "@/lib/utils";

// The Deploy section of a site (slice C of the Astro Sites plan): pick a
// publish target, trigger the build+ship pass and watch the deploy ledger.
// The ledger query refetches every 3s while a pass is in flight
// (deploysQueryOptions), so the row walks pending → running → success/failed
// without a manual refresh. Target management reuses the connections
// permissions on the API side — canManageTargets gates the affordances.
// Slice G adds the auto-deploy switch (every push rebuilds after the first
// successful deploy) and the per-row rollback button.
export function SiteDeployPanel({
	projectId,
	siteId,
	site,
	canWrite,
	canManageTargets,
}: {
	projectId: string;
	siteId: string;
	site: Site;
	canWrite: boolean;
	canManageTargets: boolean;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	// Built-in hosting ships to the instance's own volume, so Publish needs
	// no target; an external site still picks one from the target list.
	const isInterstorm = site.hosting_mode === "interstorm";
	const { data: targets, isLoading: targetsLoading } = useQuery(
		publishTargetsQueryOptions(projectId),
	);
	const { data: deploysPage, isLoading: deploysLoading } = useQuery(
		deploysQueryOptions(projectId, siteId),
	);

	const [targetId, setTargetId] = useState("");
	useEffect(() => {
		if (targets?.length && !targets.some((x) => x.id === targetId)) {
			setTargetId(targets[0].id);
		}
	}, [targets, targetId]);

	const [newTargetOpen, setNewTargetOpen] = useState(false);
	const [deleteTargetId, setDeleteTargetId] = useState<string | null>(null);

	const publishMutation = useMutation({
		meta: { success: "started", subject: "site" },
		mutationFn: () =>
			publishSite(projectId, siteId, isInterstorm ? null : targetId),
		onSuccess: () => {
			void qc.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "deploys"],
			});
			void qc.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "publish-status"],
			});
		},
	});

	// Slice G: the auto-deploy switch lives on the site row itself (PATCH
	// site), so the site query is the one to refresh.
	const autoDeployMutation = useMutation({
		meta: { success: "updated", subject: "site" },
		mutationFn: (auto_deploy: boolean) =>
			updateSite(projectId, siteId, { auto_deploy }),
		onSuccess: () => {
			void qc.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId],
			});
		},
		onError: (error) => notifyError(error),
	});

	// Slice G: rollback rebuilds from a successful deploy's commit and
	// ships it to that deploy's destination — the ledger refetch picks the
	// new row up right away.
	const rollbackMutation = useMutation({
		meta: { success: "started", subject: "site" },
		mutationFn: (deployId: string) =>
			rollbackDeploy(projectId, siteId, deployId),
		onSuccess: () => {
			void qc.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "deploys"],
			});
			void qc.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "publish-status"],
			});
		},
		onError: (error) => notifyError(error),
	});

	const deploys = deploysPage?.items ?? [];
	const targetName = (id: string | null) =>
		id ? (targets?.find((x) => x.id === id)?.name ?? "—") : "—";
	// The commit a rollback row was rebuilt from, for its badge — empty
	// when the source row sits off the current ledger page.
	const rollbackSourceSha = (d: SiteDeploy) => {
		const src = deploys.find((x) => x.id === d.rollback_of);
		return src?.commit_sha ? src.commit_sha.slice(0, 7) : "";
	};

	if (targetsLoading || deploysLoading) {
		return (
			<div className="space-y-3">
				<Skeleton className="h-10 w-64 rounded-lg" />
				<Skeleton className="h-48 rounded-xl" />
			</div>
		);
	}

	return (
		<div className="rounded-xl border border-border/60 bg-card divide-y divide-border/50">
			{/* Publish row */}
			<div className="flex flex-wrap items-center gap-2 px-5 py-3.5">
				{canWrite && (isInterstorm || targets?.length) ? (
					<>
						{!isInterstorm && (
							<Select
								value={targetId}
								onValueChange={(v) => setTargetId(v ?? "")}
							>
								<SelectTrigger
									className="w-56"
									aria-label={t("sites.detail.deploy.targetLabel")}
								>
									<SelectValue
										placeholder={t("sites.detail.deploy.targetNone")}
									/>
								</SelectTrigger>
								<SelectContent>
									{(targets ?? []).map((x) => (
										<SelectItem key={x.id} value={x.id}>
											{x.name} ({x.kind})
										</SelectItem>
									))}
								</SelectContent>
							</Select>
						)}
						<Button
							size="sm"
							onClick={() => publishMutation.mutate()}
							disabled={
								publishMutation.isPending || (!isInterstorm && !targetId)
							}
						>
							<Rocket className="size-4 mr-1.5" />
							{publishMutation.isPending
								? t("sites.detail.deploy.publishing")
								: t("sites.detail.deploy.publish")}
						</Button>
						{isInterstorm && (
							<p className="text-xs text-muted-foreground">
								{t("sites.detail.deploy.publishHint")}
							</p>
						)}
					</>
				) : (
					<p className="text-xs text-muted-foreground flex-1">
						{canWrite
							? t("sites.detail.deploy.noTargets")
							: t("sites.detail.deploy.readOnly")}
					</p>
				)}
				{canManageTargets && (
					<Button
						size="sm"
						variant="outline"
						className="ml-auto"
						onClick={() => setNewTargetOpen(true)}
					>
						<Upload className="size-4 mr-1.5" />
						{t("sites.detail.deploy.newTarget")}
					</Button>
				)}
			</div>

			{/* Auto-publish (stage 2). On built-in hosting the site's own git
			    history drives it: every committed change re-runs the publishing
			    pass a few seconds later, no repository needed. On external
			    hosting the trigger stays the push, so a repository is what the
			    switch waits for. */}
			{canWrite && (
				<div className="flex items-start justify-between gap-4 px-5 py-3.5">
					<div>
						<Label htmlFor="site-auto-deploy">
							{t(
								isInterstorm
									? "sites.detail.deploy.autoDeployHosting"
									: "sites.detail.deploy.autoDeploy",
							)}
						</Label>
						<p className="text-xs text-muted-foreground mt-0.5">
							{isInterstorm
								? t("sites.detail.deploy.autoDeployHostingHint")
								: site.repository_id
									? t("sites.detail.deploy.autoDeployHint")
									: t("sites.detail.deploy.autoDeployNoRepo")}
						</p>
					</div>
					<Switch
						id="site-auto-deploy"
						checked={site.auto_deploy}
						disabled={
							(!isInterstorm && !site.repository_id) ||
							autoDeployMutation.isPending
						}
						onCheckedChange={(checked) =>
							autoDeployMutation.mutate(checked === true)
						}
					/>
				</div>
			)}

			{/* Target management — the visible targets with their delete
			    affordance (creating lives in NewTargetDialog; editing the
			    non-secret config goes through the API for now). */}
			{canManageTargets && targets?.length ? (
				<ul className="divide-y divide-border/40">
					{targets.map((x) => (
						<li key={x.id} className="flex items-center gap-2 px-5 py-2.5">
							<span className="text-xs font-medium">{x.name}</span>
							<Badge variant="secondary" className="text-[10px]">
								{x.kind}
							</Badge>
							{!x.secret_set && (
								<span className="text-xs text-muted-foreground">
									{t("sites.detail.deploy.noSecret")}
								</span>
							)}
							<Button
								variant="ghost"
								size="icon"
								className="ml-auto size-6 text-muted-foreground hover:text-destructive"
								aria-label={t("sites.detail.deploy.deleteTarget")}
								onClick={() => setDeleteTargetId(x.id)}
							>
								<Trash2 className="size-3.5" />
							</Button>
						</li>
					))}
				</ul>
			) : null}

			{/* Ledger */}
			{deploys.length === 0 ? (
				<div className="px-5 py-4">
					<p className="text-sm text-muted-foreground">
						{t("sites.detail.deploy.noDeploys")}
					</p>
				</div>
			) : (
				<ul className="divide-y divide-border/40">
					{deploys.map((d) => (
						<li key={d.id} className="px-5 py-3">
							<div className="flex items-center gap-2 flex-wrap">
								<Badge
									variant="outline"
									className={cn(
										"text-xs font-medium",
										DEPLOY_STATUS_COLORS[d.status],
									)}
								>
									{t(`sites.detail.deploy.status.${d.status}`)}
								</Badge>
								{/* Stage 2: what asked for this build — the studio
								    publish queue, the button, a push or a rollback. */}
								<Badge
									variant="secondary"
									className="text-[10px] font-normal"
									title={t("sites.detail.deploy.sourceLabel")}
								>
									{t(`sites.detail.deploy.trigger.${d.trigger || "manual"}`)}
								</Badge>
								<span className="text-xs">{targetName(d.target_id)}</span>
								{d.commit_sha && (
									<span className="text-xs font-mono text-muted-foreground">
										{d.commit_sha.slice(0, 7)}
									</span>
								)}
								{d.rollback_of && (
									<Badge variant="secondary" className="text-[10px]">
										{rollbackSourceSha(d)
											? t("sites.detail.deploy.rollbackOf", {
													sha: rollbackSourceSha(d),
												})
											: t("sites.detail.deploy.rollbackBadge")}
									</Badge>
								)}
								{canWrite && d.status === "success" && d.commit_sha && (
									<Button
										variant="ghost"
										size="sm"
										className="h-6 px-2 text-xs text-muted-foreground hover:text-foreground"
										onClick={() => rollbackMutation.mutate(d.id)}
										disabled={
											rollbackMutation.isPending &&
											rollbackMutation.variables === d.id
										}
									>
										<RotateCcw className="size-3 mr-1" />
										{rollbackMutation.isPending &&
										rollbackMutation.variables === d.id
											? t("sites.detail.deploy.rollingBack")
											: t("sites.detail.deploy.rollback")}
									</Button>
								)}
								<span className="text-xs text-muted-foreground ml-auto">
									{new Date(d.created_at).toLocaleString()}
								</span>
							</div>
							{d.error_message && (
								<p className="text-xs text-destructive font-mono mt-1.5 break-all">
									{d.error_message}
								</p>
							)}
						</li>
					))}
				</ul>
			)}

			<NewTargetDialog
				projectId={projectId}
				open={newTargetOpen}
				onOpenChange={setNewTargetOpen}
			/>
			<DeleteTargetDialog
				projectId={projectId}
				targetId={deleteTargetId}
				onClose={() => setDeleteTargetId(null)}
			/>
		</div>
	);
}

const DEPLOY_STATUS_COLORS: Record<string, string> = {
	pending: "text-amber-500",
	running: "text-amber-500",
	success: "text-emerald-500",
	failed: "text-destructive",
};

// -------------------------------------------------------------------------
// Target management
// -------------------------------------------------------------------------

function NewTargetDialog({
	projectId,
	open,
	onOpenChange,
}: {
	projectId: string;
	open: boolean;
	onOpenChange: (open: boolean) => void;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const [name, setName] = useState("");
	const [kind, setKind] = useState<"ssh" | "http">("http");
	const [host, setHost] = useState("");
	const [port, setPort] = useState("22");
	const [user, setUser] = useState("");
	const [path, setPath] = useState("");
	const [method, setMethod] = useState("POST");
	const [url, setUrl] = useState("");
	const [secret, setSecret] = useState("");

	const createMutation = useMutation({
		meta: { success: "created", subject: "site" },
		mutationFn: () =>
			createPublishTarget(projectId, {
				name: name.trim(),
				kind,
				config:
					kind === "ssh"
						? {
								host: host.trim(),
								port: Number(port) || 22,
								user: user.trim(),
								path: path.trim(),
							}
						: { method, url: url.trim() },
				secret: secret.trim() || undefined,
			}),
		onSuccess: () => {
			void qc.invalidateQueries({
				queryKey: [...sitesKey(projectId), "publish-targets"],
			});
			setName("");
			setHost("");
			setPort("22");
			setUser("");
			setPath("");
			setUrl("");
			setSecret("");
			onOpenChange(false);
		},
	});

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="sm:max-w-md">
				<DialogHeader>
					<DialogTitle>{t("sites.detail.deploy.newTargetTitle")}</DialogTitle>
					<DialogDescription>
						{t("sites.detail.deploy.newTargetDescription")}
					</DialogDescription>
				</DialogHeader>
				<div className="space-y-3">
					<div className="space-y-1.5">
						<Label htmlFor="target-name">
							{t("sites.detail.deploy.targetName")}
						</Label>
						<Input
							id="target-name"
							value={name}
							onChange={(e) => setName(e.target.value)}
						/>
					</div>
					<div className="space-y-1.5">
						<Label>{t("sites.detail.deploy.kind")}</Label>
						<Select
							value={kind}
							onValueChange={(v) => setKind(v === "ssh" ? "ssh" : "http")}
						>
							<SelectTrigger>
								<SelectValue />
							</SelectTrigger>
							<SelectContent>
								<SelectItem value="http">
									{t("sites.detail.deploy.kindHttp")}
								</SelectItem>
								<SelectItem value="ssh">
									{t("sites.detail.deploy.kindSsh")}
								</SelectItem>
							</SelectContent>
						</Select>
					</div>
					{kind === "http" ? (
						<>
							<div className="space-y-1.5">
								<Label htmlFor="target-url">
									{t("sites.detail.deploy.httpUrl")}
								</Label>
								<Input
									id="target-url"
									value={url}
									onChange={(e) => setUrl(e.target.value)}
									placeholder="https://example.com/deploy"
								/>
							</div>
							<div className="space-y-1.5">
								<Label>{t("sites.detail.deploy.httpMethod")}</Label>
								<Select
									value={method}
									onValueChange={(v) => setMethod(v ?? "POST")}
								>
									<SelectTrigger>
										<SelectValue />
									</SelectTrigger>
									<SelectContent>
										<SelectItem value="POST">POST</SelectItem>
										<SelectItem value="PUT">PUT</SelectItem>
									</SelectContent>
								</Select>
							</div>
						</>
					) : (
						<div className="grid grid-cols-2 gap-3">
							<div className="space-y-1.5">
								<Label htmlFor="target-host">
									{t("sites.detail.deploy.sshHost")}
								</Label>
								<Input
									id="target-host"
									value={host}
									onChange={(e) => setHost(e.target.value)}
								/>
							</div>
							<div className="space-y-1.5">
								<Label htmlFor="target-port">
									{t("sites.detail.deploy.sshPort")}
								</Label>
								<Input
									id="target-port"
									value={port}
									onChange={(e) => setPort(e.target.value)}
								/>
							</div>
							<div className="space-y-1.5">
								<Label htmlFor="target-user">
									{t("sites.detail.deploy.sshUser")}
								</Label>
								<Input
									id="target-user"
									value={user}
									onChange={(e) => setUser(e.target.value)}
								/>
							</div>
							<div className="space-y-1.5">
								<Label htmlFor="target-path">
									{t("sites.detail.deploy.sshPath")}
								</Label>
								<Input
									id="target-path"
									value={path}
									onChange={(e) => setPath(e.target.value)}
								/>
							</div>
						</div>
					)}
					<div className="space-y-1.5">
						<Label htmlFor="target-secret">
							{t("sites.detail.deploy.secret")}
						</Label>
						<Input
							id="target-secret"
							type="password"
							value={secret}
							onChange={(e) => setSecret(e.target.value)}
							placeholder={t("sites.detail.deploy.secretPlaceholder")}
						/>
						<p className="text-xs text-muted-foreground">
							{t("sites.detail.deploy.secretHint")}
						</p>
					</div>
				</div>
				<DialogFooter>
					<Button variant="outline" onClick={() => onOpenChange(false)}>
						{t("sites.detail.deploy.cancel")}
					</Button>
					<Button
						onClick={() => createMutation.mutate()}
						disabled={
							createMutation.isPending ||
							!name.trim() ||
							(kind === "ssh"
								? !host.trim() || !user.trim() || !path.trim()
								: !url.trim())
						}
					>
						{createMutation.isPending
							? t("sites.detail.deploy.creating")
							: t("sites.detail.deploy.create")}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}

function DeleteTargetDialog({
	projectId,
	targetId,
	onClose,
}: {
	projectId: string;
	targetId: string | null;
	onClose: () => void;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();

	const deleteMutation = useMutation({
		meta: { success: "deleted", subject: "site" },
		mutationFn: () => deletePublishTarget(projectId, targetId as string),
		onSuccess: () => {
			void qc.invalidateQueries({
				queryKey: [...sitesKey(projectId), "publish-targets"],
			});
			onClose();
		},
	});

	return (
		<AlertDialog
			open={targetId !== null}
			onOpenChange={(open) => {
				if (!open) onClose();
			}}
		>
			<AlertDialogContent>
				<AlertDialogHeader>
					<AlertDialogTitle>
						{t("sites.detail.deploy.deleteTargetTitle")}
					</AlertDialogTitle>
					<AlertDialogDescription>
						{t("sites.detail.deploy.deleteTargetDescription")}
					</AlertDialogDescription>
				</AlertDialogHeader>
				<AlertDialogFooter>
					<AlertDialogCancel>
						{t("sites.detail.deploy.cancel")}
					</AlertDialogCancel>
					<AlertDialogAction
						onClick={() => deleteMutation.mutate()}
						disabled={deleteMutation.isPending}
					>
						{deleteMutation.isPending
							? t("sites.detail.deploy.deleting")
							: t("sites.detail.deploy.deleteTarget")}
					</AlertDialogAction>
				</AlertDialogFooter>
			</AlertDialogContent>
		</AlertDialog>
	);
}
