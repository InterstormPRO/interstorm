import { queryOptions } from "@tanstack/react-query";
import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";
import type { ChatAttachment } from "./chat-attachments";

// A person's own file in a dialog (migration 000119). Everything here talks to
// the conversation attachment routes: a project dialog is gated by
// conversations:write and a global one by nothing but ownership of the dialog,
// so every call takes a scope instead of assuming a project.
//
// Two transports, chosen by size against the workspace policy:
//   - up to `max_file_bytes`, a multipart POST the API buffers, writes and
//     extracts in one request;
//   - up to `presigned_max_file_bytes`, a presigned PUT (5 MiB parts) that sends
//     the bytes straight to the object store, so the API never holds them and
//     never extracts: the file is too big for the inline read that extraction
//     needs, which is exactly why it answers `extract_status: "too_large"`.

/** Which conversation routes to use: a project's, or the workspace's own. */
export type ConversationUploadScope =
	| { projectId: string }
	| { projectId: null };

/** The transport one file goes by. */
export type ConversationUploadTransport = "form" | "direct";

/** The upload's answer: one row of `conversation_attachments` with its file. */
export interface ConversationAttachmentDto {
	id: string;
	conversation_id: string;
	file_id: string;
	created_at: string;
	/** none | ready | failed | skipped | too_large — empty for an older server. */
	extract_status?: string;
	file?: {
		id: string;
		file_name: string;
		content_type: string;
		file_size: number;
		created_at: string;
	};
}

/** The workspace policy on what a person may bring into a dialog. */
export interface AttachmentLimitsDto {
	blocked_extensions: string[];
	max_file_bytes: number;
	max_files_per_turn: number;
	max_turn_bytes: number;
	/** Whether the browser may hand its bytes to the object store itself. Absent
	 *  on a server older than stage 2, which means "no" — the safe reading, since
	 *  the form path is the one that always exists. */
	presigned_enabled?: boolean;
	/** That path's per-file ceiling, reported whether or not the path is on so the
	 *  admin form can round-trip its own number. */
	presigned_max_file_bytes?: number;
	updated_at: string;
	updated_by_name?: string | null;
}

/**
 * What the server refuses before it even looks at the file: the multipart body
 * is capped at `attachmentdom.MaxAttachmentContentSize` (10 MiB) plus the
 * envelope the handler allows for the boundary and the part headers
 * (1 MiB), so a larger body is cut off in the parser. The configured policy may
 * be tighter — that is what `getAttachmentLimits` reports and what the composer
 * measures against — so this is only ever a ceiling, never a permission.
 */
export const ATTACHMENT_HARD_MAX_FILE_BYTES = 11 * 1024 * 1024;

/** Defaults mirroring the migration's seeded workspace_settings row, used when
 *  the policy request fails and the composer still has to say something. The
 *  direct path stays off: an unreachable policy is not a reason to push a file
 *  into a route that may not exist. */
export const ATTACHMENT_FALLBACK_LIMITS: AttachmentLimitsDto = {
	blocked_extensions: [],
	max_file_bytes: 10 * 1024 * 1024,
	max_files_per_turn: 10,
	max_turn_bytes: 40 * 1024 * 1024,
	presigned_enabled: false,
	presigned_max_file_bytes: 0,
	updated_at: "",
};

/** 5 MiB — the server's `storage.DefaultPartSize` and its `MultipartThreshold`. */
export const CONVERSATION_UPLOAD_PART_BYTES = 5 * 1024 * 1024;

/** One part's presigned PUT URL. */
export interface ConversationUploadPart {
	part_number: number;
	upload_url: string;
}

/**
 * A direct upload in flight. `completed` is what makes it resumable: each part
 * the store acknowledged is kept with its ETag, so a retry sends only what is
 * still missing instead of starting a 50 MiB transfer over again.
 */
export interface ConversationUploadSession {
	fileId: string;
	isMultipart: boolean;
	uploadUrl?: string;
	uploadId?: string;
	parts: ConversationUploadPart[];
	completed: Record<number, string>;
}

/** Which transport a file of `size` bytes goes by under this policy. */
export function conversationUploadTransport(
	size: number,
	limits: AttachmentLimitsDto,
): ConversationUploadTransport {
	return size > limits.max_file_bytes && limits.presigned_enabled
		? "direct"
		: "form";
}

/** The ceiling the composer should measure a file against, both paths taken
 *  together — what `rejectBeforeUpload` refuses on has to be what the server
 *  would refuse, or the user watches an upload fail instead of a chip. */
export function conversationUploadMaxFileBytes(
	limits: AttachmentLimitsDto,
): number {
	const direct = limits.presigned_enabled
		? (limits.presigned_max_file_bytes ?? 0)
		: 0;
	return Math.max(limits.max_file_bytes, direct);
}

function attachmentsPath(
	scope: ConversationUploadScope,
	conversationId: string,
): string {
	return scope.projectId === null
		? `/agents/conversations/${conversationId}/attachments`
		: `/projects/${scope.projectId}/conversations/${conversationId}/attachments`;
}

/**
 * The attachment's bytes as served by the API itself, so an `<img>`/`<iframe>`
 * can point at it and the browser's own cookies authorize the request. Same
 * shape the agent-authored artifact cards already use.
 */
export function conversationAttachmentContentUrl(
	scope: ConversationUploadScope,
	conversationId: string,
	attachmentId: string,
): string {
	return `/api/v1${attachmentsPath(scope, conversationId)}/${attachmentId}/content`;
}

/**
 * Turns an upload/list row into the card shape the thread renders, so a person's
 * own file shows up exactly like an artifact the agent produced.
 */
export function conversationAttachmentToChatAttachment(
	dto: ConversationAttachmentDto,
	scope: ConversationUploadScope,
): ChatAttachment {
	const file = dto.file;
	return {
		attachmentId: dto.id,
		fileId: dto.file_id,
		fileName: file?.file_name ?? dto.id,
		contentType: file?.content_type ?? "application/octet-stream",
		fileSize: file?.file_size ?? 0,
		createdAt: dto.created_at,
		url: conversationAttachmentContentUrl(scope, dto.conversation_id, dto.id),
	};
}

/**
 * Every file in a dialog, oldest first — the agent's artifacts and the person's
 * own uploads together, which is exactly what a transcript needs in order to turn
 * the ids a `user_message` names back into cards.
 */
export async function listConversationAttachments(
	scope: ConversationUploadScope,
	conversationId: string,
): Promise<ConversationAttachmentDto[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<ConversationAttachmentDto[]>
	>(attachmentsPath(scope, conversationId));
	return data.data;
}

/**
 * Uploads one file into a dialog. `onProgress` receives (loaded, total) so the
 * composer chip can show a bar; the request is not retried, because a second
 * successful POST would leave two copies of the same file in the dialog.
 */
export async function uploadConversationAttachment(
	scope: ConversationUploadScope,
	conversationId: string,
	file: File,
	onProgress?: (loaded: number, total: number) => void,
): Promise<ConversationAttachmentDto> {
	const form = new FormData();
	form.append("file", file, file.name);
	// The client defaults to JSON; axios would serialise the FormData into a
	// JSON body, so ask for multipart and let the browser add the boundary.
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<ConversationAttachmentDto>
	>(
		attachmentsPath(scope, conversationId),
		form,
		// A 10 MiB file on a slow link outruns the client's default timeout.
		{
			headers: { "Content-Type": "multipart/form-data" },
			timeout: 0,
			onUploadProgress: (event) => {
				if (event.total) onProgress?.(event.loaded, event.total);
			},
		},
	);
	return data.data;
}

/**
 * Removes a file from a dialog. Only its author may: the server answers
 * ATTACHMENT_NOT_AUTHOR (403) for anybody else's upload, which the chip surfaces
 * rather than silently dropping.
 */
export async function deleteConversationAttachment(
	scope: ConversationUploadScope,
	conversationId: string,
	attachmentId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`${attachmentsPath(scope, conversationId)}/${attachmentId}`,
	);
}

/**
 * The workspace's upload policy. Any signed-in session may read it — the
 * composer needs it to reject a blocked extension before the request goes out,
 * and the numbers are discoverable by trying anyway.
 */
export async function getAttachmentLimits(): Promise<AttachmentLimitsDto> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<AttachmentLimitsDto>
	>("/admin/settings/attachment-limits");
	return data.data;
}

// ── The direct path: presigned PUT, resumable ────────────────────────────────

interface InitiateResponse {
	file_id: string;
	is_multipart: boolean;
	upload_url?: string;
	multipart?: { upload_id: string; parts: ConversationUploadPart[] };
}

async function initiateConversationUpload(
	scope: ConversationUploadScope,
	conversationId: string,
	file: File,
): Promise<ConversationUploadSession> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<InitiateResponse>
	>(`${attachmentsPath(scope, conversationId)}/initiate-upload`, {
		file_name: file.name,
		content_type: file.type || "application/octet-stream",
		file_size: file.size,
	});
	return {
		fileId: data.data.file_id,
		isMultipart: data.data.is_multipart,
		uploadUrl: data.data.upload_url,
		uploadId: data.data.multipart?.upload_id,
		parts: data.data.multipart?.parts ?? [],
		completed: {},
	};
}

async function completeConversationUpload(
	scope: ConversationUploadScope,
	conversationId: string,
	session: ConversationUploadSession,
): Promise<ConversationAttachmentDto> {
	const parts = Object.entries(session.completed).map(([partNumber, etag]) => ({
		part_number: Number(partNumber),
		etag,
	}));
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<ConversationAttachmentDto>
	>(`${attachmentsPath(scope, conversationId)}/complete-upload`, {
		file_id: session.fileId,
		...(session.isMultipart ? { upload_id: session.uploadId, parts } : null),
	});
	return data.data;
}

/**
 * A part whose presigned URL went stale, or whose PUT was refused for any other
 * reason: the whole session has to be thrown away and opened again, because an
 * object store will not accept new parts into an upload it has already rejected.
 */
class DirectPartError extends Error {
	readonly partNumber: number;
	readonly status: number;

	constructor(partNumber: number, status: number) {
		super(`part ${partNumber} rejected with ${status}`);
		this.name = "DirectPartError";
		this.partNumber = partNumber;
		this.status = status;
	}
}

/** PUTs one part with fetch, returning the ETag the store assigns it. */
async function putPart(
	part: ConversationUploadPart,
	chunk: Blob,
	contentType: string,
): Promise<string> {
	const resp = await fetch(part.upload_url, {
		method: "PUT",
		body: chunk,
		headers: { "Content-Type": contentType },
	});
	if (!resp.ok) {
		throw new DirectPartError(part.part_number, resp.status);
	}
	// The store reports the part's ETag in a header; without it the multipart
	// completion cannot be signed, which is a CORS configuration problem
	// (`Expose-Header`) rather than a user's.
	const etag = resp.headers.get("ETag") ?? resp.headers.get("etag");
	if (!etag) throw new DirectPartError(part.part_number, 0);
	return etag;
}

/** PUTs a whole small file with XHR, the one way to get upload progress events
 *  out of a cross-origin request the task-attachment uploader also uses. */
function putSingle(
	url: string,
	file: File,
	contentType: string,
	onProgress?: (loaded: number) => void,
): Promise<void> {
	return new Promise((resolve, reject) => {
		const xhr = new XMLHttpRequest();
		xhr.open("PUT", url);
		xhr.setRequestHeader("Content-Type", contentType);
		xhr.timeout = 0;
		xhr.upload.addEventListener("progress", (event) => {
			if (event.lengthComputable) onProgress?.(event.loaded);
		});
		xhr.addEventListener("load", () =>
			xhr.status >= 200 && xhr.status < 300
				? resolve()
				: reject(new Error(`upload failed: ${xhr.status}`)),
		);
		xhr.addEventListener("error", () => reject(new Error("upload error")));
		xhr.addEventListener("timeout", () => reject(new Error("upload timeout")));
		xhr.send(file);
	});
}

/**
 * Sends a file the form cannot carry straight to the object store, then tells
 * the API it landed.
 *
 * `resumeFrom` is the session a previous attempt left behind: the parts it
 * records are not sent again, so a 50 MiB upload interrupted at 40 MiB continues
 * from 40. `onSession` fires after every part so the caller can keep the newest
 * one even if the next PUT never finishes.
 */
export async function uploadConversationAttachmentDirect(
	scope: ConversationUploadScope,
	conversationId: string,
	file: File,
	options: {
		resumeFrom?: ConversationUploadSession | null;
		onProgress?: (loaded: number, total: number) => void;
		onSession?: (session: ConversationUploadSession) => void;
	} = {},
): Promise<ConversationAttachmentDto> {
	const contentType = file.type || "application/octet-stream";
	let session = options.resumeFrom ?? null;
	// A resumed session belongs to the file it was opened for; anything else
	// (a different pick, a cleared tray) starts from scratch.
	if (session && !session.fileId) session = null;
	let resumable = session !== null;
	if (!session) {
		session = await initiateConversationUpload(scope, conversationId, file);
		options.onSession?.(session);
	}

	for (let attempt = 0; ; attempt += 1) {
		try {
			if (!session.isMultipart) {
				if (!session.uploadUrl) {
					throw new Error("the server returned no upload url");
				}
				await putSingle(session.uploadUrl, file, contentType, (loaded) =>
					options.onProgress?.(loaded, file.size),
				);
				return await completeConversationUpload(scope, conversationId, session);
			}

			let loaded = 0;
			for (const part of session.parts) {
				const start = (part.part_number - 1) * CONVERSATION_UPLOAD_PART_BYTES;
				const end = Math.min(start + CONVERSATION_UPLOAD_PART_BYTES, file.size);
				const chunk = file.slice(start, end);
				const known = session.completed[part.part_number];
				if (known) {
					// Already in the store: counted for progress, never resent.
					loaded += chunk.size;
					options.onProgress?.(loaded, file.size);
					continue;
				}
				const etag = await putPart(part, chunk, contentType);
				session = {
					...session,
					completed: { ...session.completed, [part.part_number]: etag },
				};
				options.onSession?.(session);
				loaded += chunk.size;
				options.onProgress?.(loaded, file.size);
			}
			return await completeConversationUpload(scope, conversationId, session);
		} catch (err) {
			// A resumed session that gets refused has an upload id the store no
			// longer knows about, so its parts are worthless: open a fresh one and
			// send everything, once. A refusal on the first attempt is reported
			// instead — nothing had landed yet, so there is nothing to rescue, and the
			// chip's own retry starts from a clean session.
			if (resumable && attempt === 0 && err instanceof DirectPartError) {
				resumable = false;
				session = await initiateConversationUpload(scope, conversationId, file);
				options.onSession?.(session);
				continue;
			}
			throw err;
		}
	}
}

/**
 * Finds the attachment a completed direct upload produced, by the file id the
 * session was opened with. Used when a completion comes back as already done —
 * the row exists on the server, and the message still has to name its id.
 */
export async function findConversationAttachmentByFile(
	scope: ConversationUploadScope,
	conversationId: string,
	fileId: string,
): Promise<ConversationAttachmentDto | null> {
	const rows = await listConversationAttachments(scope, conversationId);
	return rows.find((row) => row.file_id === fileId) ?? null;
}

/** Writes the whole policy at once (PUT, not PATCH): clearing the blacklist
 *  means sending an empty list, and a half-updated ceiling would leave the
 *  composer refusing files the server then accepts. */
export async function saveAttachmentLimits(
	limits: Pick<
		AttachmentLimitsDto,
		| "blocked_extensions"
		| "max_file_bytes"
		| "max_files_per_turn"
		| "max_turn_bytes"
		| "presigned_enabled"
		| "presigned_max_file_bytes"
	>,
): Promise<AttachmentLimitsDto> {
	const { data } = await apiClient.instance.put<
		SuccessEnvelope<AttachmentLimitsDto>
	>("/admin/settings/attachment-limits", {
		blocked_extensions: limits.blocked_extensions,
		max_file_bytes: limits.max_file_bytes,
		max_files_per_turn: limits.max_files_per_turn,
		max_turn_bytes: limits.max_turn_bytes,
		// Required by the API: the body is the whole section, so leaving these out
		// would answer 400 rather than quietly keep the old values.
		presigned_enabled: limits.presigned_enabled ?? false,
		presigned_max_file_bytes: limits.presigned_max_file_bytes ?? 0,
	});
	return data.data;
}

export const attachmentLimitsQueryOptions = queryOptions({
	queryKey: ["attachment-limits"],
	queryFn: getAttachmentLimits,
	// The policy changes when a superadmin edits the security section, not on
	// its own; one fetch per composer mount is enough.
	staleTime: 5 * 60_000,
});

/** One key per dialog, so uploading a file invalidates exactly the transcript
 *  that can now show it. `null` conversation id means there is nothing to read. */
export const conversationAttachmentsQueryKey = (
	scope: ConversationUploadScope,
	conversationId: string | null,
) =>
	[
		"conversation-attachments",
		scope.projectId ?? null,
		conversationId,
	] as const;

/**
 * The dialog's files. `enabled` lets a caller skip the request outright when it
 * knows nothing references it (no turn of the transcript carries a file), so a
 * plain chat never pays for a list it will not show.
 */
export const conversationAttachmentsQueryOptions = (
	scope: ConversationUploadScope,
	conversationId: string | null,
	enabled = true,
) =>
	queryOptions({
		queryKey: conversationAttachmentsQueryKey(scope, conversationId),
		queryFn: () => listConversationAttachments(scope, conversationId as string),
		enabled: enabled && conversationId !== null,
		// A new upload and each turn's artifacts both change this list, and both
		// invalidate it explicitly, so no polling is needed on top.
		staleTime: 30_000,
	});

/** The lower-cased extension of a file name, without the dot ("" when absent). */
export function uploadExtension(fileName: string): string {
	const dot = fileName.lastIndexOf(".");
	if (dot < 0 || dot === fileName.length - 1) return "";
	return fileName.slice(dot + 1).toLowerCase();
}

/**
 * Client-side pre-check against the policy. The server stays the authority —
 * this only saves the user a round trip on a file that was never going to be
 * accepted. A bare name such as `exe` blocks `report.exe`, not `exe`.
 */
export function isBlockedUpload(
	fileName: string,
	blockedExtensions: readonly string[],
): boolean {
	const ext = uploadExtension(fileName);
	if (!ext) return false;
	return blockedExtensions.some((entry) => entry.trim().toLowerCase() === ext);
}
