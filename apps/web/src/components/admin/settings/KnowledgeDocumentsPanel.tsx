import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	ExternalLink,
	FileUp,
	Link2,
	Loader2,
	RefreshCw,
	Trash2,
} from "lucide-react";
import { useRef, useState } from "react";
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
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Spinner } from "@/components/ui/spinner";
import {
	Table,
	TableBody,
	TableCell,
	TableHead,
	TableHeader,
	TableRow,
} from "@/components/ui/table";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import {
	addKnowledgeSource,
	deleteKnowledgeDocument,
	type KnowledgeBase,
	type KnowledgeDocument,
	knowledgeBasesQueryOptions,
	knowledgeDocumentsQueryOptions,
	reprocessKnowledgeDocument,
	uploadKnowledgeDocument,
} from "@/lib/knowledge-api";
import { cn } from "@/lib/utils";

/** What the API's ingestion pipeline can actually read (see internal/ingest). */
const ACCEPTED = ".pdf,.docx,.html,.htm,.txt,.md,.csv,.tsv,.json";

interface KnowledgeDocumentsPanelProps {
	kb: KnowledgeBase;
	/** Set on a project screen: document calls go through the project's own
	 * routes. A base the project does not own is shown read-only. */
	projectId?: string;
	/** False for a reader without connections:write: no upload or edits. */
	canWrite?: boolean;
}

/**
 * A base's documents: drag-and-drop or picker upload, live ingestion status,
 * re-process and delete. Statuses come from the worker through the documents
 * query, which polls only while something is queued or processing.
 */
export function KnowledgeDocumentsPanel({
	kb,
	projectId,
	canWrite = true,
}: KnowledgeDocumentsPanelProps) {
	const { t } = useTranslation("admin");
	const queryClient = useQueryClient();
	const inputRef = useRef<HTMLInputElement>(null);
	const [dragging, setDragging] = useState(false);
	const [notice, setNotice] = useState<string | null>(null);
	const [duplicates, setDuplicates] = useState<string[]>([]);
	const [deleteTarget, setDeleteTarget] = useState<KnowledgeDocument | null>(
		null,
	);
	const [deleteError, setDeleteError] = useState<string | null>(null);
	// The URL dialog (task 4.6). The fetch happens on the server while the
	// request is in flight, so the dialog stays open until the answer says the
	// link was readable and queued.
	const [linkOpen, setLinkOpen] = useState(false);
	const [linkUrl, setLinkUrl] = useState("");
	const [linkError, setLinkError] = useState<string | null>(null);

	const documentsQuery = useQuery(
		knowledgeDocumentsQueryOptions(kb.id, projectId),
	);
	const documents = documentsQuery.data ?? [];

	/** A workspace base is read-only in a project: only its owner may write. */
	const readOnly =
		!canWrite || (projectId !== undefined && kb.owner_project_id !== projectId);

	const invalidate = () => {
		void queryClient.invalidateQueries({
			queryKey: knowledgeDocumentsQueryOptions(kb.id, projectId).queryKey,
		});
		// The base's document/chunk counters live on the list query.
		void queryClient.invalidateQueries(knowledgeBasesQueryOptions(projectId));
	};

	function uploadReason(err: unknown): string {
		switch (getApiErrorCode(err)) {
			case ApiErrorCode.KnowledgeFileTooLarge:
				return t("settings.knowledge.documents.uploadTooLarge");
			case ApiErrorCode.KnowledgeFileUnsupported:
				return t("settings.knowledge.documents.uploadUnsupported");
			case ApiErrorCode.KnowledgeFileEmpty:
				return t("settings.knowledge.documents.uploadEmpty");
			default:
				return t("settings.knowledge.documents.uploadFailedGeneric");
		}
	}

	const uploadMutation = useMutation({
		mutationFn: async (files: File[]) => {
			const dupes: string[] = [];
			const failures: string[] = [];
			for (const file of files) {
				try {
					const result = await uploadKnowledgeDocument(kb.id, file, projectId);
					if (!result.queued) dupes.push(file.name);
				} catch (err) {
					failures.push(
						t("settings.knowledge.documents.uploadFailed", {
							name: file.name,
							reason: uploadReason(err),
						}),
					);
				}
			}
			return { dupes, failures };
		},
		onSuccess: ({ dupes, failures }) => {
			setDuplicates(dupes);
			setNotice(failures.length > 0 ? failures.join(" ") : null);
			invalidate();
		},
	});

	function uploadFiles(files: FileList | null) {
		if (readOnly) return;
		if (!files || files.length === 0) return;
		setNotice(null);
		setDuplicates([]);
		uploadMutation.mutate(Array.from(files));
	}

	const reprocessMutation = useMutation({
		mutationFn: (doc: KnowledgeDocument) =>
			reprocessKnowledgeDocument(kb.id, doc.id, projectId),
		onSuccess: invalidate,
		onError: () => setNotice(t("settings.knowledge.documents.reprocessError")),
	});

	const addLinkMutation = useMutation({
		mutationFn: (url: string) => addKnowledgeSource(kb.id, url, projectId),
		onSuccess: (result) => {
			setLinkOpen(false);
			setLinkUrl("");
			setLinkError(null);
			// An unchanged page is not a failure — it is the same "already
			// here" answer an upload gives.
			setDuplicates(result.queued ? [] : [result.document.source_name]);
			setNotice(null);
			invalidate();
		},
		onError: (err: unknown) => {
			switch (getApiErrorCode(err)) {
				case ApiErrorCode.KnowledgeSourceUnreachable:
					setLinkError(t("settings.knowledge.sources.unreachable"));
					break;
				case ApiErrorCode.KnowledgeSourceTooLarge:
					setLinkError(t("settings.knowledge.sources.tooLarge"));
					break;
				case ApiErrorCode.BadRequest:
					setLinkError(t("settings.knowledge.sources.invalid"));
					break;
				default:
					setLinkError(t("settings.knowledge.sources.error"));
			}
		},
	});

	const deleteMutation = useMutation({
		mutationFn: (doc: KnowledgeDocument) =>
			deleteKnowledgeDocument(kb.id, doc.id, projectId),
		onSuccess: () => {
			setDeleteTarget(null);
			invalidate();
		},
		onError: () =>
			setDeleteError(t("settings.knowledge.documents.deleteDialog.error")),
	});

	return (
		<div className="flex flex-col gap-3">
			<div className="flex flex-wrap items-end justify-between gap-2">
				<div>
					<h4 className="text-sm font-semibold text-foreground">
						{t("settings.knowledge.documents.title")}
					</h4>
					<p className="text-xs text-muted-foreground">
						{t("settings.knowledge.documents.description")}
					</p>
				</div>
				<div className="flex items-center gap-2">
					<Button
						size="sm"
						variant="outline"
						disabled={readOnly}
						onClick={() => {
							setLinkError(null);
							setLinkOpen(true);
						}}
					>
						<Link2 className="size-4" />
						{t("settings.knowledge.sources.add")}
					</Button>
					<Button
						size="sm"
						variant="outline"
						disabled={readOnly || uploadMutation.isPending}
						onClick={() => inputRef.current?.click()}
					>
						<FileUp className="size-4" />
						{t("settings.knowledge.documents.upload")}
					</Button>
				</div>
			</div>

			<input
				ref={inputRef}
				type="file"
				multiple
				accept={ACCEPTED}
				className="sr-only"
				aria-label={t("settings.knowledge.documents.upload")}
				onChange={(e) => {
					uploadFiles(e.target.files);
					e.target.value = "";
				}}
			/>

			<button
				type="button"
				disabled={readOnly || uploadMutation.isPending}
				onClick={() => inputRef.current?.click()}
				onDragOver={(e) => {
					e.preventDefault();
					setDragging(true);
				}}
				onDragLeave={() => setDragging(false)}
				onDrop={(e) => {
					e.preventDefault();
					setDragging(false);
					uploadFiles(e.dataTransfer.files);
				}}
				className={cn(
					"flex flex-col items-center justify-center gap-1 rounded-xl border border-dashed p-6 text-sm transition-colors",
					dragging
						? "border-primary bg-primary/5 text-foreground"
						: "border-border text-muted-foreground hover:border-primary/40 hover:bg-muted/40",
					uploadMutation.isPending && "cursor-progress opacity-70",
				)}
			>
				{uploadMutation.isPending ? (
					<>
						<Loader2 className="size-5 animate-spin" />
						{t("settings.knowledge.documents.uploading")}
					</>
				) : (
					<>
						<FileUp className="size-5" />
						{t("settings.knowledge.documents.dropHint")}
					</>
				)}
			</button>

			{notice ? <InlineNotice tone="error">{notice}</InlineNotice> : null}
			{duplicates.map((name) => (
				<InlineNotice key={name} tone="info">
					{t("settings.knowledge.documents.duplicate", { name })}
				</InlineNotice>
			))}

			{documentsQuery.isPending ? (
				<div className="flex items-center gap-2 py-4 text-sm text-muted-foreground">
					<Spinner />
					{t("settings.knowledge.documents.loading")}
				</div>
			) : documentsQuery.isError ? (
				<InlineNotice tone="error">
					{t("settings.knowledge.documents.loadFailed")}
				</InlineNotice>
			) : documents.length === 0 ? (
				<div className="rounded-xl border border-dashed p-6 text-center">
					<p className="text-sm font-medium text-foreground">
						{t("settings.knowledge.documents.empty.title")}
					</p>
					<p className="mt-1 text-xs text-muted-foreground">
						{t("settings.knowledge.documents.empty.description")}
					</p>
				</div>
			) : (
				<div className="overflow-x-auto rounded-xl border">
					<Table>
						<TableHeader>
							<TableRow className="bg-muted/40 hover:bg-muted/40">
								<TableHead className="px-4 text-xs font-semibold uppercase tracking-wide">
									{t("settings.knowledge.documents.columns.name")}
								</TableHead>
								<TableHead className="px-4 text-xs font-semibold uppercase tracking-wide">
									{t("settings.knowledge.documents.columns.status")}
								</TableHead>
								<TableHead className="px-4 text-right text-xs font-semibold uppercase tracking-wide">
									{t("settings.knowledge.documents.columns.chunks")}
								</TableHead>
								<TableHead className="w-24 px-4">
									<span className="sr-only">
										{t("settings.knowledge.documents.columns.actions")}
									</span>
								</TableHead>
							</TableRow>
						</TableHeader>
						<TableBody>
							{documents.map((doc) => {
								// A project-document mirror is owned by the sync pass; the
								// UI only refuses the action it would undo.
								const mirrored =
									kb.sync_project_docs && doc.source_type === "project_doc";
								return (
									<TableRow key={doc.id} className="group">
										<TableCell className="px-4">
											<span className="flex items-center gap-1.5">
												<span className="truncate text-sm font-medium">
													{doc.source_name}
												</span>
												{doc.source_type !== "upload" ? (
													<Badge
														variant="outline"
														className="shrink-0 text-[10px]"
													>
														{t(
															`settings.knowledge.sourceTypes.${doc.source_type}` as never,
														)}
													</Badge>
												) : null}
											</span>
											{doc.source_url ? (
												<a
													href={doc.source_url}
													target="_blank"
													rel="noreferrer"
													className="mt-0.5 inline-flex max-w-full items-center gap-1 text-xs text-muted-foreground hover:text-foreground"
												>
													<ExternalLink className="size-3 shrink-0" />
													<span className="truncate">{doc.source_url}</span>
												</a>
											) : null}
											{doc.status === "failed" && doc.error ? (
												<p className="mt-0.5 line-clamp-2 text-xs text-destructive">
													{doc.error}
												</p>
											) : null}
										</TableCell>
										<TableCell className="px-4">
											<DocumentStatusBadge status={doc.status} />
										</TableCell>
										<TableCell className="px-4 text-right text-sm tabular-nums text-muted-foreground">
											{doc.chunk_count > 0 ? doc.chunk_count : "—"}
										</TableCell>
										<TableCell className="px-4">
											<div className="flex items-center justify-end gap-0.5">
												<Button
													variant="ghost"
													size="icon-sm"
													title={t("settings.knowledge.documents.reprocess")}
													aria-label={t(
														"settings.knowledge.documents.reprocess",
													)}
													disabled={
														readOnly ||
														reprocessMutation.isPending ||
														doc.status === "pending" ||
														doc.status === "processing"
													}
													onClick={() => reprocessMutation.mutate(doc)}
												>
													<RefreshCw className="size-3.5" />
												</Button>
												<Button
													variant="ghost"
													size="icon-sm"
													className="text-destructive hover:bg-destructive/10 hover:text-destructive"
													title={
														// A mirrored project document would be queued again by the
														// next sync pass, so deleting it here would only look
														// like it worked. Turn the mirror off first.
														mirrored
															? t("settings.knowledge.documents.mirrored")
															: t("settings.knowledge.documents.delete")
													}
													aria-label={t("settings.knowledge.documents.delete")}
													disabled={mirrored || readOnly}
													onClick={() => {
														setDeleteError(null);
														setDeleteTarget(doc);
													}}
												>
													<Trash2 className="size-3.5" />
												</Button>
											</div>
										</TableCell>
									</TableRow>
								);
							})}
						</TableBody>
					</Table>
				</div>
			)}

			{linkOpen ? (
				<Dialog
					open
					onOpenChange={(next) => {
						if (!next && !addLinkMutation.isPending) setLinkOpen(false);
					}}
				>
					<DialogContent className="sm:max-w-lg">
						<DialogHeader>
							<DialogTitle>
								{t("settings.knowledge.sources.dialogTitle")}
							</DialogTitle>
							<DialogDescription>
								{t("settings.knowledge.sources.dialogDescription")}
							</DialogDescription>
						</DialogHeader>
						<form
							className="flex flex-col gap-3"
							onSubmit={(e) => {
								e.preventDefault();
								const url = linkUrl.trim();
								if (!url) return;
								setLinkError(null);
								addLinkMutation.mutate(url);
							}}
						>
							<div className="flex flex-col gap-1.5">
								<Label htmlFor="kb-source-url">
									{t("settings.knowledge.sources.urlLabel")}
								</Label>
								<Input
									id="kb-source-url"
									type="url"
									inputMode="url"
									placeholder="https://example.com/docs"
									value={linkUrl}
									disabled={addLinkMutation.isPending}
									onChange={(e) => setLinkUrl(e.target.value)}
								/>
								<p className="text-xs text-muted-foreground">
									{t("settings.knowledge.sources.urlHint")}
								</p>
							</div>
							{linkError ? (
								<InlineNotice tone="error">{linkError}</InlineNotice>
							) : null}
							<DialogFooter>
								<DialogClose
									render={
										<Button
											type="button"
											variant="outline"
											disabled={addLinkMutation.isPending}
										/>
									}
								>
									{t("settings.knowledge.sources.cancel")}
								</DialogClose>
								<Button
									type="submit"
									disabled={!linkUrl.trim() || addLinkMutation.isPending}
								>
									{addLinkMutation.isPending ? (
										<Loader2 className="size-4 animate-spin" />
									) : (
										<Link2 className="size-4" />
									)}
									{addLinkMutation.isPending
										? t("settings.knowledge.sources.adding")
										: t("settings.knowledge.sources.add")}
								</Button>
							</DialogFooter>
						</form>
					</DialogContent>
				</Dialog>
			) : null}

			{deleteTarget ? (
				<Dialog
					open
					onOpenChange={(next) => {
						if (!next && !deleteMutation.isPending) setDeleteTarget(null);
					}}
				>
					<DialogContent className="sm:max-w-sm">
						<DialogHeader>
							<DialogTitle>
								{t("settings.knowledge.documents.deleteDialog.title")}
							</DialogTitle>
							<DialogDescription>
								{t("settings.knowledge.documents.deleteDialog.description", {
									name: deleteTarget.source_name,
									count: deleteTarget.chunk_count,
								})}
							</DialogDescription>
						</DialogHeader>
						{deleteError ? (
							<p className="text-sm text-destructive">{deleteError}</p>
						) : null}
						<DialogFooter>
							<DialogClose
								render={
									<Button
										variant="outline"
										disabled={deleteMutation.isPending}
									/>
								}
							>
								{t("settings.knowledge.documents.deleteDialog.cancel")}
							</DialogClose>
							<Button
								variant="destructive"
								disabled={deleteMutation.isPending}
								onClick={() => deleteMutation.mutate(deleteTarget)}
							>
								<Trash2 className="size-4" />
								{deleteMutation.isPending
									? t("settings.knowledge.documents.deleteDialog.deleting")
									: t("settings.knowledge.documents.deleteDialog.confirm")}
							</Button>
						</DialogFooter>
					</DialogContent>
				</Dialog>
			) : null}
		</div>
	);
}

function DocumentStatusBadge({
	status,
}: {
	status: KnowledgeDocument["status"];
}) {
	const { t } = useTranslation("admin");
	const inFlight = status === "pending" || status === "processing";

	return (
		<Badge variant={status === "failed" ? "destructive" : "outline"}>
			{inFlight ? <Loader2 className="size-3 animate-spin" /> : null}
			{t(`settings.knowledge.documents.status.${status}`)}
		</Badge>
	);
}
