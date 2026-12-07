// One file an agent produced for a conversation (phase 4.8) - a chart, a
// generated .docx/.xlsx, an HTML page - as the transcript needs it. The
// agent-runner emits an "attachment" conversation event per file (see
// services/agent-runner/internal/handler/artifacts.go), and the thread keeps
// the parsed list on the assistant message as metadata.custom.attachments, the
// same way rag_sources carries a retrieval result into the transcript.

export interface ChatAttachment {
	attachmentId: string;
	fileId: string;
	fileName: string;
	contentType: string;
	fileSize: number;
	createdAt?: string;
	/**
	 * This deployment's content path, relative to the origin (e.g.
	 * /api/v1/projects/<p>/conversations/<c>/attachments/<a>/content). The
	 * browser's own cookies authorize the request: the object store is
	 * private, so there is no presigned URL here.
	 */
	url: string;
}

export type ChatAttachmentKind =
	| "image"
	| "pdf"
	| "html"
	| "markdown"
	| "text"
	| "json"
	| "office"
	| "file";

/**
 * The kinds the preview dialog can render. Office documents are included: the
 * API converts them to PDF on demand (?preview=pdf), so only a file the app
 * has no renderer for stays download-only.
 */
export type ChatAttachmentPreviewKind = Exclude<ChatAttachmentKind, "file">;

function str(value: unknown): string | null {
	return typeof value === "string" && value.length > 0 ? value : null;
}

/** The bare media type of a content type header ("text/html; charset=utf-8" -> "text/html"). */
export function baseContentType(contentType: string): string {
	return (contentType.split(";")[0] ?? "").trim().toLowerCase();
}

/** Everything a file name needs to be classified, without its path or query. */
export function attachmentExtension(fileName: string): string {
	const dot = fileName.lastIndexOf(".");
	if (dot < 0 || dot === fileName.length - 1) return "";
	return fileName.slice(dot + 1).toLowerCase();
}

/**
 * Classifies an attachment by its media type first and its extension second:
 * the API stores whatever the uploader declared, and a model/MCP client may
 * well have sent application/octet-stream for a file whose name says .csv.
 */
export function chatAttachmentKind(
	attachment: Pick<ChatAttachment, "contentType" | "fileName">,
): ChatAttachmentKind {
	const base = baseContentType(attachment.contentType);
	const ext = attachmentExtension(attachment.fileName);

	if (
		base.startsWith("image/") ||
		/^(png|jpe?g|gif|webp|avif|bmp|svg)$/.test(ext)
	) {
		return "image";
	}
	if (base === "text/html" || base === "application/xhtml+xml") return "html";
	if (base === "application/pdf" || ext === "pdf") return "pdf";
	if (base === "text/markdown" || /^(md|markdown|mdx)$/.test(ext)) {
		return "markdown";
	}
	if (base === "application/json" || ext === "json") return "json";
	if (base.startsWith("text/")) return "text";
	if (/^(docx?|xlsx?|pptx?|odt|ods|odp|rtf)$/.test(ext)) return "office";
	// html fallback for a .html upload that declared no/octet-stream type.
	if (/^(html?|xhtml)$/.test(ext)) return "html";
	if (/^(txt|log|csv|tsv|ya?ml|xml|ini|cfg|conf)$/.test(ext)) return "text";
	return "file";
}

/** How the preview dialog renders the attachment, or null when it cannot. */
export function chatAttachmentPreviewKind(
	attachment: Pick<ChatAttachment, "contentType" | "fileName">,
): ChatAttachmentPreviewKind | null {
	const kind = chatAttachmentKind(attachment);
	return kind === "file" ? null : kind;
}

/** Appends a query parameter to a content path that may already carry one. */
function withQuery(url: string, query: string): string {
	const separator = url.includes("?") ? "&" : "?";
	return `${url}${separator}${query}`;
}

/** The same content, but forced to download (the API's ?download=1 form). */
export function attachmentDownloadUrl(
	attachment: Pick<ChatAttachment, "url">,
): string {
	return withQuery(attachment.url, "download=1");
}

/**
 * The content in the API's inline form (?preview=1). Types a browser renders
 * safely come back inline; anything else still comes back as a download, so
 * asking for the inline form is always safe.
 */
export function attachmentInlineUrl(
	attachment: Pick<ChatAttachment, "url">,
): string {
	return withQuery(attachment.url, "preview=1");
}

/**
 * A PDF rendering of an Office document (?preview=pdf): the API converts the
 * docx/xlsx/pptx with LibreOffice, caches the result and serves it inline, so
 * the preview dialog can show the document itself.
 */
export function attachmentPreviewPdfUrl(
	attachment: Pick<ChatAttachment, "url">,
): string {
	return withQuery(attachment.url, "preview=pdf");
}

/**
 * Binary units with the unit left untranslated ("12.4 KB"), matching how
 * formatBytes renders environment vitals: a size is a number plus a symbol,
 * not a phrase, so it does not go through i18n.
 */
export function formatAttachmentSize(bytes: number): string {
	if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
	if (bytes < 1024) return `${Math.round(bytes)} B`;
	const kb = bytes / 1024;
	if (kb < 1024) return `${kb.toFixed(kb >= 10 ? 0 : 1)} KB`;
	const mb = kb / 1024;
	return `${mb.toFixed(mb >= 10 ? 0 : 1)} MB`;
}

/**
 * Names a clipboard image carries no usable name under: a pasted screenshot
 * arrives as `image.png` (or nothing at all), which is worthless once there is
 * a second one. Renaming happens client-side, so the dialog's file list reads
 * as what the person actually gave the agent.
 */
const ANONYMOUS_PASTE_NAMES = new Set(["", "image.png", "blob", "image"]);

export function namePastedFile(file: File): File {
	if (!ANONYMOUS_PASTE_NAMES.has(file.name)) return file;
	const stamp = new Date().toISOString().slice(0, 19).replace(/[:T]/g, "-");
	const subtype = (file.type.split("/")[1] ?? "png").replace("jpeg", "jpg");
	return new File([file], `screenshot-${stamp}.${subtype}`, {
		type: file.type,
	});
}

/**
 * What a paste means to the composer: files go to the tray, anything else keeps
 * the meaning it already had (an annotation link). `canUpload` gates the whole
 * feature, so a dialog the person cannot write to never hijacks their clipboard.
 */
export function pastedFilesForTray(
	clipboardData: { files: ArrayLike<File> } | null,
	canUpload: boolean,
): File[] {
	if (!canUpload || !clipboardData) return [];
	return Array.from(clipboardData.files);
}

/**
 * The attachment ids one outgoing message named, as persisted on a
 * `user_message` event's payload (see services/agent-runner's handler.go).
 * Tolerates the two shapes a flat-appended field travels in — a real JSON array
 * and the same array encoded as a string — because the trigger payload runs
 * through AppendFlat while the event row does not.
 */
export function parseAttachmentIds(raw: unknown): string[] {
	let value = raw;
	if (typeof value === "string") {
		try {
			value = JSON.parse(value);
		} catch {
			return [];
		}
	}
	if (!Array.isArray(value)) return [];
	return value.filter((id): id is string => typeof id === "string" && !!id);
}

/**
 * Parses an arbitrary JSON value into ChatAttachment[], dropping malformed
 * entries rather than throwing. Accepts both the snake_case event payload
 * (straight from the persisted "attachment" event) and the camelCase shape
 * the thread stores on a message, so the round trip through
 * metadata.custom.attachments keeps working.
 */
export function parseChatAttachments(raw: unknown): ChatAttachment[] {
	if (!Array.isArray(raw)) return [];
	const attachments: ChatAttachment[] = [];
	for (const entry of raw) {
		if (!entry || typeof entry !== "object") continue;
		const rec = entry as Record<string, unknown>;
		const fileName = str(rec.fileName) ?? str(rec.file_name);
		const url = str(rec.url);
		const contentType =
			str(rec.contentType) ??
			str(rec.content_type) ??
			"application/octet-stream";
		if (!fileName || !url) continue;
		const fileSize =
			typeof rec.fileSize === "number"
				? rec.fileSize
				: typeof rec.file_size === "number"
					? rec.file_size
					: 0;
		const createdAt = str(rec.createdAt) ?? str(rec.created_at);
		attachments.push({
			attachmentId: str(rec.attachmentId) ?? str(rec.attachment_id) ?? "",
			fileId: str(rec.fileId) ?? str(rec.file_id) ?? "",
			fileName,
			contentType,
			fileSize,
			...(createdAt ? { createdAt } : {}),
			url,
		});
	}
	return attachments;
}

/**
 * Why a file the turn was expected to produce never reached the conversation, as
 * the agent-runner named it in its "artifacts_missing" event (see
 * services/agent-runner/internal/handler/artifacts.go). The banner is worded per
 * reason, because "too big to attach" and "the sandbox could not be read" ask
 * different things of the person reading it.
 */
export type ArtifactProblemReason =
	| "skipped_over_limit"
	| "skipped_too_large"
	| "collection_failed"
	| "claimed_no_file"
	| "turn_failed";

/** One file the turn produced and could not deliver. */
export interface ArtifactProblemFile {
	name: string;
	size: number;
	/** The collector's narrower cause, kept for the detail line under the banner. */
	why: string;
}

export interface ArtifactProblem {
	reason: ArtifactProblemReason;
	files: ArtifactProblemFile[];
	/** The start of the turn the missing file belongs to, as the runner stamped it. */
	turnStartedAt?: string;
}

const ARTIFACT_PROBLEM_REASONS: ReadonlySet<string> = new Set([
	"skipped_over_limit",
	"skipped_too_large",
	"collection_failed",
	"claimed_no_file",
	"turn_failed",
]);

/**
 * Reads an "artifacts_missing" payload into the banner's model, tolerating both
 * the snake_case event payload and the camelCase form the thread stores on
 * metadata.custom.artifactProblem — the same round trip parseChatAttachments
 * survives. An unknown reason returns null rather than a banner in words that do
 * not fit it: a future runner reason must fall silent here, not mislead.
 */
export function parseArtifactProblem(raw: unknown): ArtifactProblem | null {
	let value = raw;
	if (typeof value === "string") {
		try {
			value = JSON.parse(value);
		} catch {
			return null;
		}
	}
	if (!value || typeof value !== "object") return null;
	const rec = value as Record<string, unknown>;
	const reason = str(rec.reason);
	if (!reason || !ARTIFACT_PROBLEM_REASONS.has(reason)) return null;
	const files: ArtifactProblemFile[] = [];
	if (Array.isArray(rec.files)) {
		for (const entry of rec.files) {
			if (!entry || typeof entry !== "object") continue;
			const file = entry as Record<string, unknown>;
			const name = str(file.name);
			if (!name) continue;
			files.push({
				name,
				size: typeof file.size === "number" ? file.size : 0,
				why: str(file.why) ?? "",
			});
		}
	}
	const turnStartedAt = str(rec.turn_started_at) ?? str(rec.turnStartedAt);
	return {
		reason: reason as ArtifactProblemReason,
		files,
		...(turnStartedAt ? { turnStartedAt } : {}),
	};
}
