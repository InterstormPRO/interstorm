import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Download, FileText, Trash2, Upload } from "lucide-react";
import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Spinner } from "@/components/ui/spinner";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import { formatAttachmentSize } from "@/lib/chat-attachments";
import {
	deleteSiteAIDocument,
	SITE_AI_DOCUMENT_MAX_BYTES,
	SITE_AI_DOCUMENTS_MAX,
	type SiteAIDocument,
	siteAIDocumentContentUrl,
	siteAIDocumentsQueryOptions,
	sitesKey,
	uploadSiteAIDocument,
} from "@/lib/site-api";

// The site's AI materials (migration 000146): the Word/PDF/text files the
// site's «Edit with AI» hands to the agent. Uploads land through the service
// (policy: office/text/image types, ≤ 25 MiB, ≤ SITE_AI_DOCUMENTS_MAX per
// site) and the extractor's verdict rides the row — a failed extraction is
// never a rejected upload, the bytes stay and the chip says why. This panel
// only manages the library; sending a material to an agent is the AI panel's
// draft-session flow (attach + first message with attachment_ids).
const STATUS_TONE: Record<
	SiteAIDocument["extract_status"],
	{ className: string }
> = {
	extracted: { className: "text-emerald-600" },
	skipped: { className: "text-muted-foreground" },
	failed: { className: "text-amber-600" },
};

export function SiteAiFilesPanel({
	projectId,
	siteId,
	canWrite,
}: {
	projectId: string;
	siteId: string;
	canWrite: boolean;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const fileInputRef = useRef<HTMLInputElement | null>(null);
	const [dragOver, setDragOver] = useState(false);
	const [uploadError, setUploadError] = useState<string | null>(null);
	// The text-preview dialog's document (null closes it).
	const [previewDoc, setPreviewDoc] = useState<SiteAIDocument | null>(null);
	// Two-step delete: the row id awaiting confirmation.
	const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);

	const docsQuery = useQuery(siteAIDocumentsQueryOptions(projectId, siteId));
	const docs = docsQuery.data?.items ?? [];
	const atLimit = docs.length >= SITE_AI_DOCUMENTS_MAX;

	const invalidateDocs = () => {
		void qc.invalidateQueries({
			queryKey: [...sitesKey(projectId), siteId, "ai-documents"],
		});
	};

	const uploadMutation = useMutation({
		meta: { silent: true },
		mutationFn: async (files: File[]) => {
			// The policy refusals are the server's; the client only stops the
			// obvious misses (a size past the cap never travels).
			const oversized = files.find((f) => f.size > SITE_AI_DOCUMENT_MAX_BYTES);
			if (oversized) {
				throw new Error(`too-large:${oversized.name}`);
			}
			for (const file of files) {
				await uploadSiteAIDocument(projectId, siteId, file);
			}
		},
		onSuccess: () => {
			setUploadError(null);
			invalidateDocs();
			if (fileInputRef.current) fileInputRef.current.value = "";
		},
		onError: (error) => {
			if (error instanceof Error && error.message.startsWith("too-large:")) {
				setUploadError(t("sites.detail.aiFiles.errorTooLarge"));
				return;
			}
			switch (getApiErrorCode(error)) {
				case ApiErrorCode.SiteAIDocumentLimitReached:
					setUploadError(
						t("sites.detail.aiFiles.errorLimit", {
							max: SITE_AI_DOCUMENTS_MAX,
						}),
					);
					break;
				case ApiErrorCode.SiteAIDocumentStoreUnavailable:
					setUploadError(t("sites.detail.aiFiles.errorStore"));
					break;
				default:
					setUploadError(t("sites.detail.aiFiles.errorInvalid"));
			}
		},
	});

	const deleteMutation = useMutation({
		meta: { silent: true },
		mutationFn: (documentId: string) =>
			deleteSiteAIDocument(projectId, siteId, documentId),
		onSuccess: () => {
			setConfirmDeleteId(null);
			invalidateDocs();
		},
	});

	const pickFiles = (files: FileList | null) => {
		if (!files || files.length === 0) return;
		uploadMutation.mutate(Array.from(files));
	};

	return (
		<div className="rounded-xl border border-border/60 bg-card px-5 py-4 space-y-3">
			<p className="text-xs text-muted-foreground">
				{t("sites.detail.aiFiles.description")}
			</p>

			{canWrite && (
				// biome-ignore lint/a11y/noStaticElementInteractions: drag-and-drop upload zone
				<div
					onDragOver={(e) => {
						e.preventDefault();
						setDragOver(true);
					}}
					onDragLeave={() => setDragOver(false)}
					onDrop={(e) => {
						e.preventDefault();
						setDragOver(false);
						pickFiles(e.dataTransfer.files);
					}}
					className={
						dragOver
							? "rounded-lg border-2 border-dashed border-primary bg-primary/5 px-4 py-6 text-center"
							: "rounded-lg border-2 border-dashed border-border/60 px-4 py-6 text-center"
					}
				>
					<input
						ref={fileInputRef}
						type="file"
						multiple
						accept=".pdf,.doc,.docx,.xls,.xlsx,.ppt,.pptx,.txt,.md,.csv,.json,.png,.jpg,.jpeg,.webp"
						className="hidden"
						onChange={(e) => pickFiles(e.target.files)}
					/>
					<Button
						size="sm"
						variant="outline"
						onClick={() => fileInputRef.current?.click()}
						disabled={uploadMutation.isPending || atLimit}
					>
						{uploadMutation.isPending ? (
							<>
								<Spinner aria-hidden="true" className="mr-1.5" />
								{t("sites.detail.aiFiles.uploading")}
							</>
						) : (
							<>
								<Upload className="size-4 mr-1.5" />
								{t("sites.detail.aiFiles.upload")}
							</>
						)}
					</Button>
					<p className="text-xs text-muted-foreground mt-2">
						{atLimit
							? t("sites.detail.aiFiles.limitReached", {
									max: SITE_AI_DOCUMENTS_MAX,
								})
							: t("sites.detail.aiFiles.dropHint")}
					</p>
				</div>
			)}

			{uploadError && (
				<p className="text-sm text-destructive rounded-md bg-destructive/10 px-3 py-2">
					{uploadError}
				</p>
			)}

			{docsQuery.isLoading && (
				<p className="text-sm text-muted-foreground">…</p>
			)}
			{docsQuery.isError && (
				<p className="text-sm text-destructive">
					{t("sites.detail.aiFiles.loadFailed")}
				</p>
			)}
			{!docsQuery.isLoading && docs.length === 0 && (
				<p className="text-sm text-muted-foreground">
					{t("sites.detail.aiFiles.empty")}
				</p>
			)}

			{docs.length > 0 && (
				<ul className="divide-y divide-border/40 rounded-md border border-border/60">
					{docs.map((doc) => {
						const tone = STATUS_TONE[doc.extract_status];
						return (
							<li
								key={doc.id}
								className="flex flex-wrap items-center gap-2 px-3 py-2 text-sm"
							>
								<FileText className="size-4 shrink-0 text-muted-foreground" />
								<span className="truncate font-medium">{doc.name}</span>
								<span className="text-xs text-muted-foreground shrink-0">
									{formatAttachmentSize(doc.size_bytes)}
								</span>
								<span className="text-xs text-muted-foreground truncate max-w-40 shrink-0">
									{doc.content_type}
								</span>
								<span className={`text-xs shrink-0 ${tone.className}`}>
									{doc.extract_status === "extracted"
										? t("sites.detail.aiFiles.statusExtracted")
										: doc.extract_status === "skipped"
											? t("sites.detail.aiFiles.statusSkipped")
											: t("sites.detail.aiFiles.statusFailed")}
								</span>
								{doc.extract_status === "failed" && doc.extract_error && (
									<span className="text-xs text-muted-foreground truncate max-w-48">
										{doc.extract_error}
									</span>
								)}
								<span className="ml-auto flex items-center gap-1 shrink-0">
									{doc.extracted_text && (
										<Button
											size="sm"
											variant="ghost"
											className="h-7 px-2 text-xs text-muted-foreground hover:text-foreground"
											onClick={() => setPreviewDoc(doc)}
										>
											{t("sites.detail.aiFiles.viewText")}
										</Button>
									)}
									<a
										href={siteAIDocumentContentUrl(projectId, siteId, doc.id)}
										download={doc.name}
										className="rounded-md p-1.5 text-muted-foreground hover:text-foreground"
										title={t("sites.detail.aiFiles.download")}
										aria-label={t("sites.detail.aiFiles.download")}
									>
										<Download className="size-3.5" />
									</a>
									{canWrite &&
										(confirmDeleteId === doc.id ? (
											<Button
												size="sm"
												variant="destructive"
												className="h-7 px-2 text-xs"
												onClick={() => deleteMutation.mutate(doc.id)}
												disabled={deleteMutation.isPending}
											>
												{t("sites.detail.aiFiles.deleteConfirm")}
											</Button>
										) : (
											<Button
												size="sm"
												variant="ghost"
												className="h-7 px-2 text-xs text-muted-foreground hover:text-destructive"
												onClick={() => setConfirmDeleteId(doc.id)}
											>
												<Trash2 className="size-3.5 mr-1" />
												{t("sites.detail.aiFiles.delete")}
											</Button>
										))}
								</span>
							</li>
						);
					})}
				</ul>
			)}

			{/* The extracted text — what the agent reads prompt-side */}
			<Dialog
				open={previewDoc !== null}
				onOpenChange={(open) => {
					if (!open) setPreviewDoc(null);
				}}
			>
				<DialogContent className="sm:max-w-2xl">
					<DialogHeader>
						<DialogTitle className="text-sm">{previewDoc?.name}</DialogTitle>
						<DialogDescription className="text-xs">
							{previewDoc ? (
								<Badge variant="outline" className="text-xs">
									{previewDoc.content_type} ·{" "}
									{formatAttachmentSize(previewDoc.size_bytes)}
								</Badge>
							) : null}
						</DialogDescription>
					</DialogHeader>
					<pre className="max-h-[60vh] overflow-y-auto rounded-md border border-border/50 bg-muted/30 p-3 text-xs font-mono whitespace-pre-wrap break-words">
						{previewDoc?.extracted_text ?? ""}
					</pre>
				</DialogContent>
			</Dialog>
		</div>
	);
}
