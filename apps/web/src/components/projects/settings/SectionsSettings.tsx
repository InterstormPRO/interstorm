import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import {
	isSectionEnabled,
	PROJECT_SECTION_KEYS,
	type Project,
	type ProjectSectionKey,
	projectQueryOptions,
	updateProjectSections,
} from "@/lib/project-api";

/** Optimistically folds a toggle into the cached project's settings so the
 *  switch doesn't wait on the round trip — the sidebar reads the same cache
 *  entry, so the nav row flips the moment the user clicks. */
function mergeSections(
	old: Project | undefined,
	payload: Partial<Record<ProjectSectionKey, boolean>>,
): Project | undefined {
	if (!old) return old;
	const current =
		typeof old.settings?.sections === "object" && old.settings.sections !== null
			? (old.settings.sections as Record<string, unknown>)
			: {};
	return {
		...old,
		settings: { ...old.settings, sections: { ...current, ...payload } },
	};
}

/** Project settings «Разделы»: soft toggles for the sidebar segments.
 *  Hiding a section here only removes its nav entry — routes, data, live
 *  deploys and lead webhooks keep working, and a direct URL still opens the
 *  page (growth-plan slice E). */
export function SectionsSettings({
	projectId,
	canEdit,
}: {
	projectId: string;
	canEdit: boolean;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const { data: project } = useQuery(projectQueryOptions(projectId));
	const [error, setError] = useState<string | null>(null);

	const mutation = useMutation({
		mutationFn: (payload: Partial<Record<ProjectSectionKey, boolean>>) =>
			updateProjectSections(projectId, payload),
		onMutate: async (payload) => {
			const key = projectQueryOptions(projectId).queryKey;
			await queryClient.cancelQueries({ queryKey: key });
			const prev = queryClient.getQueryData(key);
			queryClient.setQueryData(key, (old: Project | undefined) =>
				mergeSections(old, payload),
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
			setError(t("settings.sections.errors.updateFailed"));
		},
	});

	return (
		<div className="rounded-xl border border-border/60 bg-card p-6">
			<h3 className="font-[Syne] text-base font-semibold mb-1">
				{t("settings.sections.title")}
			</h3>
			<p className="text-sm text-muted-foreground mb-6">
				{t("settings.sections.description")}
			</p>

			<div className="space-y-5 max-w-lg">
				{PROJECT_SECTION_KEYS.map((key) => {
					const enabled = isSectionEnabled(project, key);
					return (
						<div key={key} className="flex items-start justify-between gap-4">
							<div>
								<Label htmlFor={`project-section-${key}`}>
									{t(`settings.sections.items.${key}`)}
								</Label>
								<p className="text-xs text-muted-foreground mt-0.5">
									{t(`settings.sections.descriptions.${key}`)}
								</p>
							</div>
							<Switch
								id={`project-section-${key}`}
								checked={enabled}
								disabled={!canEdit || mutation.isPending}
								onCheckedChange={(checked) =>
									mutation.mutate({ [key]: checked === true })
								}
							/>
						</div>
					);
				})}
			</div>

			{error ? (
				<p className="text-xs text-destructive bg-destructive/10 rounded-lg px-3 py-2 mt-4">
					{error}
				</p>
			) : null}
			{!canEdit ? (
				<p className="text-xs text-muted-foreground mt-4">
					{t("settings.sections.noPermission")}
				</p>
			) : null}
		</div>
	);
}
