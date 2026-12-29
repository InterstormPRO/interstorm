import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { FileCode2, RefreshCw } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { notifyError } from "@/lib/notify";
import {
	type SitePage,
	saveSitePageSource,
	sitePageSourceQueryOptions,
	sitePagesQueryOptions,
	validateSitePageSource,
} from "@/lib/site-api";
import { cn } from "@/lib/utils";

// The code view of the studio's preview: the active page's own file — the
// 'pages' collection entry as JSON for a template page, the markup under
// src/pages for a custom one — edited in place. A save is a workspace commit,
// so the frame reloads and the publish state catches up through the studio's
// own onSaved callback; a read-only visitor sees the same file without the
// Save action.
export function SiteStudioCodeView({
	projectId,
	siteId,
	activeRoute,
	canWrite,
	onSaved,
}: {
	projectId: string;
	siteId: string;
	/** The route the preview currently shows; the file follows it. */
	activeRoute: string;
	canWrite: boolean;
	onSaved: () => void;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();

	const pagesQuery = useQuery(sitePagesQueryOptions(projectId, siteId));
	const pages = pagesQuery.data ?? [];
	const page: SitePage | null =
		pages.find((item) => item.route === activeRoute) ?? null;
	const file = page?.file ?? "";

	const sourceQuery = useQuery({
		...sitePageSourceQueryOptions(projectId, siteId, file),
		enabled: file !== "",
	});
	const serverContent = sourceQuery.data?.content ?? "";
	// The draft remembers the file and saved text it started from: a change to
	// either makes it stale without an effect, and null means "showing what the
	// workspace holds".
	const [draft, setDraft] = useState<{
		file: string;
		base: string;
		text: string;
	} | null>(null);
	const activeDraft =
		draft && draft.file === file && draft.base === serverContent ? draft : null;
	const value = activeDraft ? activeDraft.text : serverContent;
	const dirty = activeDraft !== null && activeDraft.text !== serverContent;
	const problem = dirty ? validateSitePageSource(file, value) : null;

	const saveMutation = useMutation({
		meta: { success: "updated", subject: "site", silent: true },
		mutationFn: (content: string) =>
			saveSitePageSource(projectId, siteId, { file, content }),
		onSuccess: (saved) => {
			// The saved text is what the workspace now holds; seed the cache so
			// the editor does not flash the previous text waiting for a refetch.
			queryClient.setQueryData(
				sitePageSourceQueryOptions(projectId, siteId, saved.file).queryKey,
				saved,
			);
			setDraft(null);
			// The write is a workspace commit: the page inventory's sizes are
			// stale and the studio reloads the frame and publish state itself.
			onSaved();
		},
		onError: (error) => notifyError(error),
	});

	if (pagesQuery.isPending) {
		return (
			<div className="flex-1 flex items-center justify-center">
				<Spinner aria-hidden="true" className="size-4 text-muted-foreground" />
			</div>
		);
	}

	if (!page) {
		return (
			<div className="flex-1 flex flex-col items-center justify-center gap-2 px-6 text-center">
				<p className="text-sm text-muted-foreground">
					{pagesQuery.isError
						? t("sites.studio.code.loadFailed")
						: t("sites.studio.code.noPage")}
				</p>
				{pagesQuery.isError && (
					<Button
						size="sm"
						variant="outline"
						onClick={() => void pagesQuery.refetch()}
					>
						{t("sites.studio.code.reload")}
					</Button>
				)}
			</div>
		);
	}

	const reload = () => {
		setDraft(null);
		void sourceQuery.refetch();
	};

	return (
		<div className="w-full h-full min-h-0 flex flex-col">
			<div className="flex items-center gap-2 border-b border-border/60 px-3 py-2 shrink-0">
				<FileCode2 className="size-3.5 shrink-0 text-muted-foreground" />
				<code className="text-[11px] font-mono truncate min-w-0">
					{page.file}
				</code>
				{dirty && (
					<span className="text-[11px] text-warning shrink-0">
						{t("sites.studio.code.unsaved")}
					</span>
				)}
				{!canWrite && (
					<span className="text-[11px] text-muted-foreground shrink-0">
						{t("sites.studio.code.readOnly")}
					</span>
				)}
				<div className="ml-auto flex items-center gap-1.5 shrink-0">
					<Button
						variant="ghost"
						size="icon"
						className="size-7 text-muted-foreground hover:text-foreground"
						title={t("sites.studio.code.reload")}
						aria-label={t("sites.studio.code.reload")}
						onClick={reload}
						disabled={sourceQuery.isFetching || saveMutation.isPending}
					>
						<RefreshCw
							className={cn(
								"size-3.5",
								sourceQuery.isFetching && "animate-spin",
							)}
						/>
					</Button>
					{canWrite && (
						<Button
							size="sm"
							className="h-7 text-xs"
							onClick={() => saveMutation.mutate(value)}
							disabled={!dirty || !!problem || saveMutation.isPending}
						>
							{saveMutation.isPending && (
								<Spinner aria-hidden="true" className="mr-1.5 size-3" />
							)}
							{saveMutation.isPending
								? t("sites.studio.code.saving")
								: t("sites.studio.code.save")}
						</Button>
					)}
				</div>
			</div>

			{sourceQuery.isPending ? (
				<div className="flex-1 flex flex-col items-center justify-center gap-2">
					<Spinner
						aria-hidden="true"
						className="size-4 text-muted-foreground"
					/>
					<p className="text-xs text-muted-foreground">
						{t("sites.studio.code.loading")}
					</p>
				</div>
			) : sourceQuery.isError ? (
				<div className="flex-1 flex flex-col items-center justify-center gap-2 px-6 text-center">
					<p className="text-sm text-destructive">
						{t("sites.studio.code.loadFailed")}
					</p>
					<Button size="sm" variant="outline" onClick={reload}>
						{t("sites.studio.code.reload")}
					</Button>
				</div>
			) : (
				<div className="flex-1 min-h-0 flex flex-col">
					<Textarea
						aria-label={t("sites.studio.code.editorLabel")}
						value={value}
						readOnly={!canWrite}
						spellCheck={false}
						onChange={(event) =>
							setDraft({
								file,
								base: serverContent,
								text: event.target.value,
							})
						}
						className="flex-1 min-h-0 resize-none field-sizing-fixed rounded-none border-0 bg-transparent font-mono text-xs leading-relaxed focus-visible:ring-0 dark:bg-transparent"
					/>
					{problem && (
						<p className="border-t border-border/60 px-3 py-2 text-xs text-destructive shrink-0">
							{t(`sites.studio.code.problems.${problem}`)}
						</p>
					)}
				</div>
			)}
		</div>
	);
}
