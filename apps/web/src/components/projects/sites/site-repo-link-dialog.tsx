import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { GitBranch } from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import {
	Select,
	SelectContent,
	SelectItem,
	SelectTrigger,
	SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { gitRepositoriesQueryOptions } from "@/lib/git-api";
import { type Site, sitesKey, updateSite } from "@/lib/site-api";

// Link-repository dialog for an existing site. The create and duplicate
// dialogs already pick repository_id, but a site made without one had no way
// to get it later (the deploy panel's auto-deploy switch stays disabled
// without it) — this writes the same field through PATCH /sites/:siteId,
// where the double pointer means null unlinks. The repository list is the
// project's connected set: the Git integration only links existing external
// repositories, so an empty list points the user at the project settings.
export function SiteRepoLinkDialog({
	projectId,
	site,
	open,
	onOpenChange,
}: {
	projectId: string;
	site: Site;
	open: boolean;
	onOpenChange: (open: boolean) => void;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const [repositoryId, setRepositoryId] = useState(site.repository_id ?? "");
	// Re-seed from the site every time the dialog opens, so reopening after
	// a link (or a cancel) shows the current state, not the last draft.
	useEffect(() => {
		if (open) setRepositoryId(site.repository_id ?? "");
	}, [open, site.repository_id]);
	const { data: repositories } = useQuery(
		gitRepositoriesQueryOptions(projectId),
	);

	const saveMutation = useMutation({
		meta: { success: "updated", subject: "site", silent: true },
		mutationFn: () =>
			updateSite(projectId, site.id, {
				repository_id:
					repositoryId === "" || repositoryId === "none" ? null : repositoryId,
			}),
		onSuccess: () => {
			// sitesKey is the prefix of the detail query too, so one
			// invalidation refreshes both the overview row and the list.
			qc.invalidateQueries({ queryKey: sitesKey(projectId) });
			onOpenChange(false);
		},
	});

	const current = repositories?.find((r) => r.id === repositoryId);

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="sm:max-w-md">
				<DialogHeader>
					<DialogTitle>{t("sites.detail.linkRepo.title")}</DialogTitle>
					<DialogDescription>
						{t("sites.detail.linkRepo.description")}
					</DialogDescription>
				</DialogHeader>

				{(repositories ?? []).length === 0 ? (
					<p className="text-sm text-muted-foreground rounded-md bg-muted/40 px-3 py-2">
						{t("sites.detail.linkRepo.empty")}
					</p>
				) : (
					<Select
						value={repositoryId}
						onValueChange={(v) => setRepositoryId(v ?? "none")}
					>
						<SelectTrigger className="w-full">
							<SelectValue
								placeholder={t("sites.detail.linkRepo.placeholder")}
							/>
						</SelectTrigger>
						<SelectContent>
							<SelectItem value="none">
								{t("sites.detail.linkRepo.none")}
							</SelectItem>
							{(repositories ?? []).map((repo) => (
								<SelectItem key={repo.id} value={repo.id}>
									{repo.full_path}
								</SelectItem>
							))}
						</SelectContent>
					</Select>
				)}
				<p className="text-xs text-muted-foreground">
					{current
						? t("sites.detail.linkRepo.hint")
						: t("sites.detail.linkRepo.emptySelectionHint")}
				</p>

				{saveMutation.isError && (
					<p className="text-sm text-destructive rounded-md bg-destructive/10 px-3 py-2">
						{t("sites.detail.linkRepo.failed")}
					</p>
				)}

				<DialogFooter>
					<Button
						variant="ghost"
						size="sm"
						onClick={() => onOpenChange(false)}
						disabled={saveMutation.isPending}
					>
						{t("sites.detail.linkRepo.cancel")}
					</Button>
					<Button
						size="sm"
						onClick={() => saveMutation.mutate()}
						disabled={saveMutation.isPending}
					>
						{saveMutation.isPending ? (
							<Spinner aria-hidden="true" className="mr-1.5" />
						) : (
							<GitBranch className="size-4 mr-1.5" />
						)}
						{saveMutation.isPending
							? t("sites.detail.linkRepo.saving")
							: t("sites.detail.linkRepo.save")}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}
