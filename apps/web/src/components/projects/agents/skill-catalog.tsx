import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Code2, Eye, RefreshCw, Trash2 } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import {
	type AgentSkill,
	type AgentType,
	deleteSkillPackage,
	refreshSkillPackage,
	type SkillPackage,
	type SkillPackageRefresh,
	skillPackageQueryOptions,
	skillPackagesQueryOptions,
} from "@/lib/agent-api";
import { formatDate } from "@/lib/format-date";
import { skillPackageErrorKey } from "@/lib/skill-package-error";

// SkillCatalog renders the workspace's multi-file skills. A checkbox attaches
// or detaches one (see catalogMutation in the parent), the eye opens the file
// tree and SKILL.md, the refresh button re-imports a Git skill and shows what
// changed upstream, and the trash can deletes the entry — first asking, since
// every agent that attached it loses the package's files.
export function SkillCatalog({
	packages,
	attachedByPackage,
	agentType,
	canWrite,
	onToggle,
	togglePending,
	onChanged,
}: {
	packages: SkillPackage[];
	attachedByPackage: Map<string, AgentSkill>;
	agentType: AgentType;
	canWrite: boolean;
	onToggle: (pkg: SkillPackage) => void;
	togglePending: boolean;
	onChanged: () => void;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const [previewId, setPreviewId] = useState<string | null>(null);
	const [removeId, setRemoveId] = useState<string | null>(null);
	// The refresh result belongs next to the preview: refreshing opens the
	// entry and the dialog explains what the repository now holds.
	const [refreshResult, setRefreshResult] =
		useState<SkillPackageRefresh | null>(null);

	const refreshMutation = useMutation({
		meta: { silent: true },
		mutationFn: (id: string) => refreshSkillPackage(id),
		onSuccess: (result) => {
			setRefreshResult(result);
			qc.invalidateQueries({ queryKey: skillPackagesQueryOptions().queryKey });
			qc.invalidateQueries({
				queryKey: skillPackageQueryOptions(result.package.id).queryKey,
			});
			onChanged();
		},
	});

	const previewPkg = packages.find((p) => p.id === previewId) ?? null;
	const removePkg = packages.find((p) => p.id === removeId) ?? null;

	const refresh = (pkg: SkillPackage) => {
		setRefreshResult(null);
		setPreviewId(pkg.id);
		refreshMutation.mutate(pkg.id);
	};

	return (
		<div className="space-y-2">
			<div>
				<p className="text-sm font-medium">
					{t("agents.detail.skills.catalog.title")}
				</p>
				<p className="text-xs text-muted-foreground">
					{t("agents.detail.skills.catalog.description")}
				</p>
			</div>
			{packages.length === 0 ? (
				<p className="text-xs text-muted-foreground py-2">
					{t("agents.detail.skills.catalog.empty")}
				</p>
			) : (
				packages.map((pkg) => {
					const attached = attachedByPackage.get(pkg.id);
					return (
						<div
							key={pkg.id}
							className="rounded-lg border border-border/60 bg-card px-4 py-3"
						>
							<div className="flex items-start gap-3">
								<Checkbox
									aria-label={pkg.name}
									checked={Boolean(attached)}
									className="mt-1"
									disabled={!canWrite || togglePending}
									onCheckedChange={() => canWrite && onToggle(pkg)}
								/>
								<div className="min-w-0 flex-1 space-y-1">
									<div className="flex flex-wrap items-center gap-2">
										<span className="text-sm font-medium truncate">
											{pkg.name}
										</span>
										<Badge variant="secondary" className="text-[10px]">
											v{pkg.version}
										</Badge>
										<Badge variant="outline" className="text-[10px]">
											{t(`agents.detail.skills.catalog.source.${pkg.source}`)}
										</Badge>
									</div>
									{pkg.description && (
										<p className="text-xs text-muted-foreground line-clamp-2">
											{pkg.description}
										</p>
									)}
									<p className="text-[11px] text-muted-foreground/80">
										{t("agents.detail.skills.catalog.meta", {
											count: pkg.file_count,
											date: formatDate(pkg.updated_at),
										})}
										{pkg.usage_count > 0 &&
											` · ${t("agents.detail.skills.catalog.usage", {
												count: pkg.usage_count,
											})}`}
									</p>
									{agentType === "chat" && pkg.file_count > 1 && (
										<p className="text-[11px] text-amber-600 dark:text-amber-500">
											{t("agents.detail.skills.catalog.chatLimit")}
										</p>
									)}
								</div>
								<div className="flex shrink-0 items-center gap-0.5">
									<Button
										variant="ghost"
										size="icon"
										className="size-7 text-muted-foreground"
										title={t("agents.detail.skills.catalog.preview")}
										aria-label={t("agents.detail.skills.catalog.preview")}
										onClick={() => {
											setRefreshResult(null);
											setPreviewId(pkg.id);
										}}
									>
										<Eye className="size-3.5" />
									</Button>
									{canWrite && pkg.source === "git" && (
										<Button
											variant="ghost"
											size="icon"
											className="size-7 text-muted-foreground"
											title={t("agents.detail.skills.catalog.refresh")}
											aria-label={t("agents.detail.skills.catalog.refresh")}
											disabled={refreshMutation.isPending}
											onClick={() => refresh(pkg)}
										>
											<RefreshCw className="size-3.5" />
										</Button>
									)}
									{canWrite && (
										<Button
											variant="ghost"
											size="icon"
											className="size-7 text-muted-foreground hover:text-destructive"
											title={t("agents.detail.skills.catalog.remove")}
											aria-label={t("agents.detail.skills.catalog.remove")}
											onClick={() => setRemoveId(pkg.id)}
										>
											<Trash2 className="size-3.5" />
										</Button>
									)}
								</div>
							</div>
						</div>
					);
				})
			)}

			{previewPkg && (
				<SkillDetailDialog
					pkg={previewPkg}
					canWrite={canWrite}
					refreshResult={refreshResult}
					refreshPending={refreshMutation.isPending}
					refreshError={refreshMutation.isError ? refreshMutation.error : null}
					onRefresh={() => refresh(previewPkg)}
					onOpenChange={(open) => {
						if (!open) {
							setPreviewId(null);
							setRefreshResult(null);
							refreshMutation.reset();
						}
					}}
				/>
			)}
			{removePkg && (
				<SkillDeleteDialog
					pkg={removePkg}
					onOpenChange={(open) => !open && setRemoveId(null)}
					onDeleted={() => {
						setRemoveId(null);
						qc.invalidateQueries({
							queryKey: skillPackagesQueryOptions().queryKey,
						});
						onChanged();
					}}
				/>
			)}
		</div>
	);
}

// SkillDetailDialog is the catalog entry opened: the files the package puts in
// the sandbox, SKILL.md verbatim, and — when the user just refreshed a Git
// skill — what the repository changed since the last import.
function SkillDetailDialog({
	pkg,
	canWrite,
	refreshResult,
	refreshPending,
	refreshError,
	onRefresh,
	onOpenChange,
}: {
	pkg: SkillPackage;
	canWrite: boolean;
	refreshResult: SkillPackageRefresh | null;
	refreshPending: boolean;
	refreshError: unknown;
	onRefresh: () => void;
	onOpenChange: (open: boolean) => void;
}) {
	const { t } = useTranslation("projects");
	const { data: detail, isLoading } = useQuery(
		skillPackageQueryOptions(pkg.id),
	);
	const files = detail?.files ?? [];

	return (
		<Dialog open onOpenChange={onOpenChange}>
			<DialogContent className="max-w-lg">
				<DialogHeader>
					<DialogTitle className="flex flex-wrap items-center gap-2">
						<Code2 className="size-4 text-primary" />
						{pkg.name}
						<Badge variant="secondary" className="text-[10px]">
							v{detail?.version ?? pkg.version}
						</Badge>
					</DialogTitle>
					<DialogDescription>
						{t("agents.detail.skills.catalog.detailDescription")}
					</DialogDescription>
				</DialogHeader>
				<div className="space-y-3 py-1">
					{refreshError != null && (
						<p className="text-sm text-destructive rounded-md bg-destructive/10 px-3 py-2">
							{t(
								`agents.detail.skills.importErrors.${skillPackageErrorKey(refreshError)}`,
							)}
						</p>
					)}
					{refreshResult && <RefreshSummary result={refreshResult} />}
					<div className="space-y-1">
						<p className="text-xs font-medium">
							{t("agents.detail.skills.catalog.detailFiles", {
								count: files.length,
							})}
						</p>
						{isLoading ? (
							<Skeleton className="h-16 w-full" />
						) : (
							<ul className="max-h-40 divide-y divide-border/40 overflow-auto rounded-md border border-border/60 bg-muted/30">
								{files.map((file) => (
									<li
										key={file.path}
										className="flex items-center justify-between gap-2 px-2.5 py-1 text-xs font-mono"
									>
										<span className="truncate">{file.path}</span>
										<span className="shrink-0 text-muted-foreground">
											{formatFileSize(file.size)}
										</span>
									</li>
								))}
							</ul>
						)}
					</div>
					<div className="space-y-1">
						<p className="text-xs font-medium">
							{t("agents.detail.skills.catalog.detailManifest")}
						</p>
						{isLoading ? (
							<Skeleton className="h-32 w-full" />
						) : (
							<pre className="max-h-56 overflow-auto whitespace-pre-wrap break-words rounded-md border border-border/60 bg-muted/30 p-2.5 font-mono text-[11px]">
								{detail?.manifest}
							</pre>
						)}
					</div>
				</div>
				<DialogFooter>
					{pkg.source === "git" && canWrite && (
						<Button
							variant="outline"
							onClick={onRefresh}
							disabled={refreshPending || isLoading}
						>
							{refreshPending ? (
								<Spinner aria-hidden="true" />
							) : (
								<>
									<RefreshCw className="size-3.5 mr-1.5" />
									{t("agents.detail.skills.catalog.refresh")}
								</>
							)}
						</Button>
					)}
					<Button variant="outline" onClick={() => onOpenChange(false)}>
						{t("agents.detail.skills.catalog.close")}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}

// RefreshSummary states what a refresh found: nothing, or the version it moved
// to and the paths that appeared, changed or vanished.
function RefreshSummary({ result }: { result: SkillPackageRefresh }) {
	const { t } = useTranslation("projects");

	if (result.up_to_date) {
		return (
			<p className="rounded-md bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
				{t("agents.detail.skills.catalog.refreshUpToDate")}
			</p>
		);
	}

	const groups = [
		{
			label: "refreshAdded",
			paths: result.added,
			prefix: "+",
			className: "text-emerald-600 dark:text-emerald-500",
		},
		{
			label: "refreshUpdated",
			paths: result.updated,
			prefix: "~",
			className: "text-amber-600 dark:text-amber-500",
		},
		{
			label: "refreshRemoved",
			paths: result.removed,
			prefix: "−",
			className: "text-destructive",
		},
	] as const;

	return (
		<div className="space-y-1.5 rounded-md border border-border/60 bg-muted/30 px-3 py-2">
			<p className="text-xs font-medium">
				{t("agents.detail.skills.catalog.refreshVersion", {
					before: result.version_before,
					after: result.version_after,
				})}
			</p>
			{groups
				.filter((group) => group.paths.length > 0)
				.map((group) => (
					<div key={group.label} className="space-y-0.5">
						<p className="text-[11px] font-medium text-muted-foreground">
							{t(`agents.detail.skills.catalog.${group.label}`)}
						</p>
						{group.paths.map((path) => (
							<p
								key={path}
								className={`font-mono text-[11px] ${group.className}`}
							>
								{group.prefix} {path}
							</p>
						))}
					</div>
				))}
		</div>
	);
}

// SkillDeleteDialog confirms a catalog delete. Deleting a package detaches the
// agents that attached it — they keep the manifest text they were configured
// with, but lose the package's files — so the confirm is always explicit and
// passes detach once the user has seen the consequence.
function SkillDeleteDialog({
	pkg,
	onOpenChange,
	onDeleted,
}: {
	pkg: SkillPackage;
	onOpenChange: (open: boolean) => void;
	onDeleted: () => void;
}) {
	const { t } = useTranslation("projects");
	const deleteMutation = useMutation({
		meta: { silent: true },
		mutationFn: () => deleteSkillPackage(pkg.id, pkg.usage_count > 0),
		onSuccess: onDeleted,
	});

	return (
		<Dialog open onOpenChange={onOpenChange}>
			<DialogContent className="max-w-md">
				<DialogHeader>
					<DialogTitle className="flex items-center gap-2">
						<Trash2 className="size-4 text-destructive" />
						{t("agents.detail.skills.catalog.deleteTitle", { name: pkg.name })}
					</DialogTitle>
					<DialogDescription>
						{t("agents.detail.skills.catalog.deleteDescription")}
					</DialogDescription>
				</DialogHeader>
				{deleteMutation.isError && (
					<p className="text-sm text-destructive rounded-md bg-destructive/10 px-3 py-2">
						{t(
							`agents.detail.skills.importErrors.${skillPackageErrorKey(deleteMutation.error)}`,
						)}
					</p>
				)}
				<DialogFooter>
					<Button variant="outline" onClick={() => onOpenChange(false)}>
						{t("agents.detail.skills.catalog.deleteCancel")}
					</Button>
					<Button
						variant="destructive"
						onClick={() => deleteMutation.mutate()}
						disabled={deleteMutation.isPending}
					>
						{deleteMutation.isPending ? (
							<Spinner aria-hidden="true" />
						) : (
							t("agents.detail.skills.catalog.deleteConfirm")
						)}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}

function formatFileSize(bytes: number): string {
	if (bytes < 1024) return `${bytes} B`;
	if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
	return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}
