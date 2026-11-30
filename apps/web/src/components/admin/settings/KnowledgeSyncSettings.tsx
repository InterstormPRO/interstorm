import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Loader2, Save } from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

import { InlineNotice } from "@/components/shared/inline-notice";
import { Button } from "@/components/ui/button";
import {
	NativeSelect,
	NativeSelectOption,
} from "@/components/ui/native-select";
import { Switch } from "@/components/ui/switch";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import {
	type KnowledgeBase,
	knowledgeBasesQueryOptions,
	saveKnowledgeSyncSettings,
} from "@/lib/knowledge-api";
import { projectsQueryOptions } from "@/lib/project-api";

/** How many projects the selector offers. The mirror is configured per base
 * from the admin screen, not from a project page, so there is no "current
 * project" to narrow by; a workspace with more than this many projects is
 * better served by a search field than by a page of options. */
const PROJECT_PAGE_SIZE = 100;

interface KnowledgeSyncSettingsProps {
	kb: KnowledgeBase;
}

/**
 * The base's project mirror (task 4.6): which project's documents it keeps in
 * step with, and whether the mirror is on.
 *
 * Saving is explicit rather than on change: switching the toggle on for the
 * wrong project would otherwise mirror a whole project's documents into the
 * base before anyone noticed.
 */
export function KnowledgeSyncSettings({ kb }: KnowledgeSyncSettingsProps) {
	const { t } = useTranslation("admin");
	const queryClient = useQueryClient();

	const projectsQuery = useQuery(projectsQueryOptions(1, PROJECT_PAGE_SIZE));
	const projects = projectsQuery.data?.items ?? [];

	const [projectId, setProjectId] = useState(kb.project_id ?? "");
	const [sync, setSync] = useState(kb.sync_project_docs);
	const [error, setError] = useState<string | null>(null);

	// Re-seed when a saved answer arrives with the server's own view of the
	// settings (and when the selection switches to a base with other values).
	useEffect(() => {
		setProjectId(kb.project_id ?? "");
		setSync(kb.sync_project_docs);
		setError(null);
	}, [kb.project_id, kb.sync_project_docs]);

	const dirty =
		(projectId || null) !== kb.project_id || sync !== kb.sync_project_docs;
	const needsProject = sync && !projectId;

	const mutation = useMutation({
		mutationFn: () =>
			saveKnowledgeSyncSettings(kb.id, {
				project_id: projectId || null,
				sync_project_docs: sync,
			}),
		onSuccess: () => {
			setError(null);
			void queryClient.invalidateQueries(knowledgeBasesQueryOptions());
		},
		onError: (err: unknown) => {
			switch (getApiErrorCode(err)) {
				case ApiErrorCode.BadRequest:
					setError(
						needsProject
							? t("settings.knowledge.sync.needsProject")
							: t("settings.knowledge.sync.unknownProject"),
					);
					break;
				case ApiErrorCode.KnowledgeDisabled:
					setError(t("settings.knowledge.disabled"));
					break;
				default:
					setError(t("settings.knowledge.sync.error"));
			}
		},
	});

	return (
		<div className="flex flex-col gap-3 rounded-xl border p-4">
			<div>
				<h4 className="text-sm font-semibold text-foreground">
					{t("settings.knowledge.sync.title")}
				</h4>
				<p className="mt-0.5 text-xs text-muted-foreground">
					{t("settings.knowledge.sync.description")}
				</p>
			</div>

			<div className="flex flex-col gap-1.5">
				<label
					htmlFor="kb-sync-project"
					className="text-xs font-medium text-foreground"
				>
					{t("settings.knowledge.sync.projectLabel")}
				</label>
				<NativeSelect
					id="kb-sync-project"
					className="w-full max-w-sm"
					value={projectId}
					disabled={projectsQuery.isPending}
					onChange={(e) => setProjectId(e.target.value)}
				>
					<NativeSelectOption value="">
						{t("settings.knowledge.sync.projectPlaceholder")}
					</NativeSelectOption>
					{projects.map((project) => (
						<NativeSelectOption key={project.id} value={project.id}>
							{project.name}
						</NativeSelectOption>
					))}
				</NativeSelect>
			</div>

			<div className="flex items-start gap-2">
				<Switch
					id="kb-sync-enabled"
					checked={sync}
					onCheckedChange={setSync}
					aria-label={t("settings.knowledge.sync.toggleLabel")}
				/>
				<div className="flex flex-col gap-0.5">
					<label
						htmlFor="kb-sync-enabled"
						className="text-xs font-medium text-foreground"
					>
						{t("settings.knowledge.sync.toggleLabel")}
					</label>
					<p className="text-xs text-muted-foreground">
						{t("settings.knowledge.sync.toggleHint")}
					</p>
				</div>
			</div>

			{error ? <InlineNotice tone="error">{error}</InlineNotice> : null}

			<div>
				<Button
					size="sm"
					disabled={!dirty || needsProject || mutation.isPending}
					onClick={() => {
						if (needsProject) {
							setError(t("settings.knowledge.sync.needsProject"));
							return;
						}
						mutation.mutate();
					}}
				>
					{mutation.isPending ? (
						<Loader2 className="size-4 animate-spin" />
					) : (
						<Save className="size-4" />
					)}
					{mutation.isPending
						? t("settings.knowledge.sync.saving")
						: t("settings.knowledge.sync.save")}
				</Button>
			</div>
		</div>
	);
}
