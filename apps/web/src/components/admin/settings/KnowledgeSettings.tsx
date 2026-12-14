import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { BookOpen, Pencil, Plus, Trash2 } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { InlineNotice } from "@/components/shared/inline-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogClose,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Spinner } from "@/components/ui/spinner";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import {
	deleteKnowledgeBase,
	type KnowledgeBase,
	knowledgeBasesQueryOptions,
} from "@/lib/knowledge-api";
import { cn } from "@/lib/utils";

import { KnowledgeBaseDialog } from "./KnowledgeBaseDialog";
import { KnowledgeDocumentsPanel } from "./KnowledgeDocumentsPanel";
import { KnowledgeReconcileReport } from "./KnowledgeReconcileReport";
import { KnowledgeSyncSettings } from "./KnowledgeSyncSettings";

/**
 * The knowledge bases: workspace-wide ones every project can use, plus — when
 * a projectId is given — the ones that project owns. Binding happens on the
 * agent (see the agent settings' "Knowledge" tab), not here — a base does not
 * know which agents use it.
 *
 * `canWrite` false renders the list without any create/edit/delete controls,
 * for a project member who only holds connections:read.
 */
export function KnowledgeSettings({
	projectId,
	canWrite = true,
}: {
	projectId?: string;
	canWrite?: boolean;
}) {
	const { t } = useTranslation("admin");
	const queryClient = useQueryClient();
	const queryOptions = knowledgeBasesQueryOptions(projectId);
	const basesQuery = useQuery(queryOptions);

	const [selectedId, setSelectedId] = useState<string | null>(null);
	const [formOpen, setFormOpen] = useState(false);
	const [editing, setEditing] = useState<KnowledgeBase | null>(null);
	const [deleteTarget, setDeleteTarget] = useState<KnowledgeBase | null>(null);
	const [deleteError, setDeleteError] = useState<string | null>(null);

	const bases = basesQuery.data ?? [];
	// The selection follows the list: a deleted base falls back to the first.
	const active = bases.find((b) => b.id === selectedId) ?? bases[0] ?? null;
	const disabled =
		getApiErrorCode(basesQuery.error) === ApiErrorCode.KnowledgeDisabled;

	/** A workspace base is read-only in a project: only its owner may edit. */
	const ownedByScope = (kb: KnowledgeBase) =>
		projectId === undefined || kb.owner_project_id === projectId;

	/** The base is editable only for a writer, and only by its owning scope. */
	const editable = (kb: KnowledgeBase) => canWrite && ownedByScope(kb);

	const deleteMutation = useMutation({
		mutationFn: (kb: KnowledgeBase) => deleteKnowledgeBase(kb.id, projectId),
		onSuccess: () => {
			setDeleteTarget(null);
			void queryClient.invalidateQueries(queryOptions);
		},
		onError: () => setDeleteError(t("settings.knowledge.deleteDialog.error")),
	});

	return (
		<div className="flex flex-col gap-4">
			<div className="flex flex-wrap items-start justify-between gap-3">
				<div>
					<h2 className="text-base font-semibold text-foreground">
						{t("settings.knowledge.title")}
					</h2>
					<p className="mt-0.5 max-w-2xl text-sm text-muted-foreground">
						{t("settings.knowledge.description")}
					</p>
				</div>
				{canWrite ? (
					<Button
						size="sm"
						disabled={disabled}
						onClick={() => {
							setEditing(null);
							setFormOpen(true);
						}}
					>
						<Plus className="size-4" />
						{t("settings.knowledge.newBase")}
					</Button>
				) : null}
			</div>

			{disabled ? (
				<InlineNotice tone="info">
					{t("settings.knowledge.disabled")}
				</InlineNotice>
			) : null}

			{basesQuery.isPending ? (
				<div className="flex items-center gap-2 py-6 text-sm text-muted-foreground">
					<Spinner />
					{t("settings.knowledge.loading")}
				</div>
			) : basesQuery.isError && !disabled ? (
				<InlineNotice tone="error">
					{t("settings.knowledge.loadFailed")}
				</InlineNotice>
			) : bases.length === 0 ? (
				<div className="rounded-xl border border-dashed p-8 text-center">
					<BookOpen className="mx-auto size-6 text-muted-foreground" />
					<p className="mt-2 text-sm font-medium text-foreground">
						{t("settings.knowledge.empty.title")}
					</p>
					<p className="mx-auto mt-1 max-w-md text-xs text-muted-foreground">
						{t("settings.knowledge.empty.description")}
					</p>
				</div>
			) : (
				<div className="grid gap-4 lg:grid-cols-[17rem_1fr] lg:items-start">
					<nav
						aria-label={t("settings.knowledge.title")}
						className="flex gap-2 overflow-x-auto lg:flex-col lg:overflow-visible"
					>
						{bases.map((kb) => (
							<button
								key={kb.id}
								type="button"
								onClick={() => setSelectedId(kb.id)}
								aria-current={kb.id === active?.id ? "true" : undefined}
								className={cn(
									"flex w-full min-w-52 flex-col items-start gap-0.5 rounded-lg border px-3 py-2 text-left transition-colors lg:min-w-0",
									kb.id === active?.id
										? "border-primary/40 bg-primary/5"
										: "border-border hover:bg-muted/50",
								)}
							>
								<span className="flex w-full items-center gap-1.5">
									<span className="min-w-0 truncate text-sm font-medium text-foreground">
										{kb.name}
									</span>
									{projectId && kb.owner_project_id === null ? (
										<Badge variant="outline" className="shrink-0">
											{t("settings.connections.sharedBadge")}
										</Badge>
									) : null}
								</span>
								<span className="text-xs text-muted-foreground">
									{t("settings.knowledge.counts", {
										count: kb.document_count,
										chunks: kb.chunk_count,
									})}
								</span>
							</button>
						))}
					</nav>

					{active ? (
						<section className="flex min-w-0 flex-col gap-4 rounded-xl border p-4">
							<header className="flex flex-wrap items-start justify-between gap-3">
								<div className="min-w-0">
									<h3 className="truncate text-sm font-semibold text-foreground">
										{active.name}
									</h3>
									{active.description ? (
										<p className="mt-0.5 text-xs text-muted-foreground">
											{active.description}
										</p>
									) : null}
									<p className="mt-1 text-xs text-muted-foreground">
										{t("settings.knowledge.chunking", {
											size: active.chunk_size,
											overlap: active.chunk_overlap,
										})}
									</p>
									<p className="mt-0.5 text-xs text-muted-foreground/80">
										{t("settings.knowledge.chunkingNote")}
									</p>
								</div>
								<div className="flex items-center gap-1">
									<Button
										variant="outline"
										size="sm"
										disabled={!editable(active)}
										onClick={() => {
											setEditing(active);
											setFormOpen(true);
										}}
									>
										<Pencil className="size-3.5" />
										{t("settings.knowledge.edit")}
									</Button>
									<Button
										variant="ghost"
										size="icon-sm"
										className="text-destructive hover:bg-destructive/10 hover:text-destructive"
										title={t("settings.knowledge.delete")}
										aria-label={t("settings.knowledge.delete")}
										disabled={!editable(active)}
										onClick={() => {
											setDeleteError(null);
											setDeleteTarget(active);
										}}
									>
										<Trash2 className="size-4" />
									</Button>
								</div>
							</header>

							<KnowledgeDocumentsPanel
								kb={active}
								projectId={projectId}
								canWrite={canWrite}
							/>
							{projectId === undefined ? (
								<KnowledgeSyncSettings kb={active} />
							) : null}
						</section>
					) : null}
				</div>
			)}

			{projectId === undefined ? (
				<KnowledgeReconcileReport disabled={disabled} />
			) : null}

			<KnowledgeBaseDialog
				open={formOpen}
				base={editing ?? undefined}
				projectId={projectId}
				onOpenChange={(open) => {
					setFormOpen(open);
					if (!open) setEditing(null);
				}}
			/>

			<Dialog
				open={deleteTarget !== null}
				onOpenChange={(open) => {
					if (!open && !deleteMutation.isPending) setDeleteTarget(null);
				}}
			>
				<DialogContent className="sm:max-w-sm">
					<DialogHeader>
						<DialogTitle>
							{t("settings.knowledge.deleteDialog.title")}
						</DialogTitle>
						<DialogDescription>
							{deleteTarget
								? t("settings.knowledge.deleteDialog.description", {
										name: deleteTarget.name,
										count: deleteTarget.document_count,
									})
								: null}
						</DialogDescription>
					</DialogHeader>
					{deleteError ? (
						<p className="text-sm text-destructive">{deleteError}</p>
					) : null}
					<DialogFooter>
						<DialogClose
							render={
								<Button variant="outline" disabled={deleteMutation.isPending} />
							}
						>
							{t("settings.knowledge.deleteDialog.cancel")}
						</DialogClose>
						<Button
							variant="destructive"
							disabled={deleteMutation.isPending}
							onClick={() => {
								if (deleteTarget) deleteMutation.mutate(deleteTarget);
							}}
						>
							<Trash2 className="size-4" />
							{deleteMutation.isPending
								? t("settings.knowledge.deleteDialog.deleting")
								: t("settings.knowledge.deleteDialog.confirm")}
						</Button>
					</DialogFooter>
				</DialogContent>
			</Dialog>
		</div>
	);
}
