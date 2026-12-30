import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Plus, X } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { useProjectsLookup } from "@/components/home/use-projects-lookup";
import { SearchableList } from "@/components/projects/interactions/task-detail/property-field/searchable-list";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import {
	Popover,
	PopoverContent,
	PopoverTrigger,
} from "@/components/ui/popover";
import {
	Select,
	SelectContent,
	SelectItem,
	SelectTrigger,
	SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import {
	grantProjectCrossAccess,
	isSitesModuleEnabled,
	PROJECT_TYPES,
	type Project,
	type ProjectCrossAccess,
	type ProjectType,
	projectCrossAccessQueryOptions,
	projectQueryOptions,
	projectType,
	revokeProjectCrossAccess,
	updateProjectAccess,
} from "@/lib/project-api";

/** Optimistically folds the super admin's two columns into the cached project,
 *  the same entry the sidebar reads: switching the module off hides the Sites
 *  nav row on the click rather than after a refetch. */
function mergeAccess(
	old: Project | undefined,
	payload: { type?: ProjectType; sites_enabled?: boolean },
): Project | undefined {
	if (!old) return old;
	return { ...old, ...payload };
}

/** Project settings «Доступ» — the super admin's own block (migration 000155).
 *  What a project is (its kind), whether its Sites module is on, and which
 *  other projects it may write tasks in. Nothing here is a permission: the
 *  routes keep checking the caller's own actions, and these settings can only
 *  refuse, never grant. */
export function ProjectAccessSettings({
	projectId,
	canEdit,
}: {
	projectId: string;
	canEdit: boolean;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const { data: project } = useQuery(projectQueryOptions(projectId));
	const { data: grants = [] } = useQuery(
		projectCrossAccessQueryOptions(projectId),
	);
	const { projects } = useProjectsLookup();
	const [error, setError] = useState<string | null>(null);
	const [picking, setPicking] = useState(false);

	const type = projectType(project);
	const sitesEnabled = isSitesModuleEnabled(project);

	const accessMutation = useMutation({
		mutationFn: (payload: { type?: ProjectType; sites_enabled?: boolean }) =>
			updateProjectAccess(projectId, payload),
		onMutate: async (payload) => {
			const key = projectQueryOptions(projectId).queryKey;
			await queryClient.cancelQueries({ queryKey: key });
			const prev = queryClient.getQueryData(key);
			queryClient.setQueryData(key, (old: Project | undefined) =>
				mergeAccess(old, payload),
			);
			return { prev };
		},
		onSuccess: async () => {
			await queryClient.invalidateQueries({
				queryKey: projectQueryOptions(projectId).queryKey,
			});
			setError(null);
		},
		onError: (_err, _payload, ctx) => {
			if (ctx?.prev !== undefined) {
				queryClient.setQueryData(
					projectQueryOptions(projectId).queryKey,
					ctx.prev,
				);
			}
			setError(t("settings.access.errors.updateFailed"));
		},
	});

	const crossKey = projectCrossAccessQueryOptions(projectId).queryKey;

	const grantMutation = useMutation({
		mutationFn: (targetProjectId: string) =>
			grantProjectCrossAccess(projectId, targetProjectId),
		onMutate: async (targetProjectId) => {
			await queryClient.cancelQueries({ queryKey: crossKey });
			const prev = queryClient.getQueryData<ProjectCrossAccess[]>(crossKey);
			const name = projects.find((p) => p.id === targetProjectId)?.name ?? "";
			queryClient.setQueryData<ProjectCrossAccess[]>(crossKey, (old) => [
				{
					target_project_id: targetProjectId,
					target_project_name: name,
					op: "tasks",
					created_at: new Date().toISOString(),
				},
				...(old ?? []),
			]);
			return { prev };
		},
		onSuccess: async () => {
			await queryClient.invalidateQueries({ queryKey: crossKey });
			setError(null);
		},
		onError: (_err, _id, ctx) => {
			if (ctx?.prev !== undefined) {
				queryClient.setQueryData(crossKey, ctx.prev);
			}
			setError(t("settings.access.errors.grantFailed"));
		},
	});

	const revokeMutation = useMutation({
		mutationFn: (targetProjectId: string) =>
			revokeProjectCrossAccess(projectId, targetProjectId),
		onMutate: async (targetProjectId) => {
			await queryClient.cancelQueries({ queryKey: crossKey });
			const prev = queryClient.getQueryData<ProjectCrossAccess[]>(crossKey);
			queryClient.setQueryData<ProjectCrossAccess[]>(crossKey, (old) =>
				(old ?? []).filter((g) => g.target_project_id !== targetProjectId),
			);
			return { prev };
		},
		onSuccess: async () => {
			await queryClient.invalidateQueries({ queryKey: crossKey });
			setError(null);
		},
		onError: (_err, _id, ctx) => {
			if (ctx?.prev !== undefined) {
				queryClient.setQueryData(crossKey, ctx.prev);
			}
			setError(t("settings.access.errors.revokeFailed"));
		},
	});

	// The project itself is refused by the server (400
	// PROJECT_CROSS_ACCESS_INVALID), so it is dropped here only to keep the
	// picker from offering a row that can never be added.
	const candidates = projects.filter(
		(p) =>
			p.id !== projectId && !grants.some((g) => g.target_project_id === p.id),
	);

	return (
		<div className="space-y-6">
			<div className="rounded-xl border border-border/60 bg-card p-6">
				<h3 className="font-[Syne] text-base font-semibold mb-1">
					{t("settings.access.kindTitle")}
				</h3>
				<p className="text-sm text-muted-foreground mb-6">
					{t("settings.access.kindDescription")}
				</p>

				<div className="space-y-5 max-w-lg">
					<div className="flex items-start justify-between gap-4">
						<div>
							<Label htmlFor="project-type">
								{t("settings.access.kindLabel")}
							</Label>
							<p className="text-xs text-muted-foreground mt-0.5">
								{t(`settings.access.kindHints.${type}`)}
							</p>
						</div>
						<Select
							value={type}
							disabled={!canEdit || accessMutation.isPending}
							onValueChange={(value) =>
								accessMutation.mutate({ type: value as ProjectType })
							}
						>
							<SelectTrigger id="project-type" className="w-40 shrink-0">
								<SelectValue>{t(`settings.access.types.${type}`)}</SelectValue>
							</SelectTrigger>
							<SelectContent>
								{PROJECT_TYPES.map((value) => (
									<SelectItem key={value} value={value}>
										{t(`settings.access.types.${value}`)}
									</SelectItem>
								))}
							</SelectContent>
						</Select>
					</div>

					<div className="flex items-start justify-between gap-4">
						<div>
							<Label htmlFor="project-sites-module">
								{t("settings.access.moduleLabel")}
							</Label>
							<p className="text-xs text-muted-foreground mt-0.5">
								{t("settings.access.moduleHint")}
							</p>
						</div>
						<Switch
							id="project-sites-module"
							checked={sitesEnabled}
							disabled={!canEdit || accessMutation.isPending}
							onCheckedChange={(checked) =>
								accessMutation.mutate({ sites_enabled: checked === true })
							}
						/>
					</div>
				</div>
			</div>

			<div className="rounded-xl border border-border/60 bg-card p-6">
				<h3 className="font-[Syne] text-base font-semibold mb-1">
					{t("settings.access.crossTitle")}
				</h3>
				<p className="text-sm text-muted-foreground mb-2">
					{t("settings.access.crossDescription")}
				</p>
				{/* The allow-list is read on a site project's cross write only, so
				    rows on an ordinary project are kept but do nothing yet. */}
				{type !== "site" ? (
					<p className="text-xs text-muted-foreground mb-4">
						{t("settings.access.crossNeedsSite")}
					</p>
				) : null}

				{grants.length === 0 ? (
					<p className="text-sm text-muted-foreground mb-4">
						{t("settings.access.crossEmpty")}
					</p>
				) : (
					<ul className="space-y-2 mb-4">
						{grants.map((grant) => (
							<li
								key={`${grant.target_project_id}:${grant.op}`}
								className="flex items-center justify-between gap-3 rounded-lg border border-border/60 px-3 py-2"
							>
								<div className="min-w-0">
									<p className="truncate text-sm">
										{grant.target_project_name ||
											projects.find((p) => p.id === grant.target_project_id)
												?.name ||
											grant.target_project_id}
									</p>
									<p className="text-xs text-muted-foreground">
										{grant.op === "tasks"
											? t("settings.access.ops.tasks")
											: grant.op}
										{!grant.target_project_name
											? ` · ${t("settings.access.targetGone")}`
											: null}
									</p>
								</div>
								<Button
									variant="ghost"
									size="icon-sm"
									aria-label={t("settings.access.removeTarget")}
									disabled={!canEdit || revokeMutation.isPending}
									onClick={() => revokeMutation.mutate(grant.target_project_id)}
								>
									<X className="size-3.5" />
								</Button>
							</li>
						))}
					</ul>
				)}

				{/* Nothing left to grant in a single-project workspace, and the list
				    would open as an empty panel, so the row is not offered at all. */}
				{candidates.length > 0 ? (
					<Popover open={picking} onOpenChange={setPicking}>
						<PopoverTrigger
							render={
								<Button
									variant="outline"
									size="sm"
									className="gap-1.5"
									disabled={!canEdit || grantMutation.isPending}
								/>
							}
						>
							<Plus className="size-3.5" />
							{t("settings.access.addTarget")}
						</PopoverTrigger>
						<PopoverContent
							align="start"
							className="w-72 p-1 rounded-xl border border-border/40 shadow-lg"
						>
							<SearchableList
								items={candidates.map((candidate) => ({
									key: candidate.id,
									label: candidate.name,
									onSelect: () => {
										grantMutation.mutate(candidate.id);
										setPicking(false);
									},
									content: (
										<span className="flex-1 truncate text-left">
											{candidate.name}
										</span>
									),
								}))}
								emptyLabel={t("settings.access.noCandidates")}
							/>
						</PopoverContent>
					</Popover>
				) : null}
			</div>

			{error ? (
				<p className="text-xs text-destructive bg-destructive/10 rounded-lg px-3 py-2">
					{error}
				</p>
			) : null}
			{!canEdit ? (
				<p className="text-xs text-muted-foreground">
					{t("settings.access.noPermission")}
				</p>
			) : null}
		</div>
	);
}
