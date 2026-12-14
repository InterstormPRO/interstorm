import { create } from "zustand";
import { ApiErrorCode, getApiErrorCode } from "./api-error";
import type {
	AttachmentLimitsDto,
	ConversationUploadScope,
	ConversationUploadSession,
	ConversationUploadTransport,
} from "./conversation-upload-api";
import {
	conversationUploadMaxFileBytes,
	conversationUploadTransport,
	findConversationAttachmentByFile,
	isBlockedUpload,
	uploadConversationAttachment,
	uploadConversationAttachmentDirect,
} from "./conversation-upload-api";

// Files a person is putting into the next message of a dialog — the composer's
// own staging area, the sibling of context-injection-store.ts. The upload runs
// when the file is picked, not when Enter is pressed: the API extracts the text
// synchronously in that same request, so by the time the message goes out the
// model can already be told what the file says.
//
// A single global (non-scoped) store is safe for the same reason the context
// store's is: exactly one Composer is mounted anywhere in the app at a time (see
// context-injection-store.ts's doc comment).

/** Where one staged file got to. */
export type StagedAttachmentStatus =
	/** The bytes are still going up. */
	| "uploading"
	/** Stored in the dialog, so its id can be named on the message. */
	| "ready"
	/** Refused or lost. `error` says which, and the chip repeats it. */
	| "failed";

/** Why a staged file is not going into the message. A key, not prose: the chip
 *  translates it, so the store needs no `t`. */
export type StagedAttachmentError =
	/** The extension is on the workspace's blocked list. */
	| "blocked"
	/** Larger than the per-file ceiling. */
	| "tooLarge"
	/** The staged set already holds `max_files_per_turn` files. */
	| "tooMany"
	/** Together they pass `max_turn_bytes`. */
	| "turnTooLarge"
	/** The request itself failed — the policy was not what refused it. */
	| "uploadFailed";

export interface StagedAttachment {
	/** Minted locally and stable across the upload: the server's id is only
	 *  known once the bytes have arrived, and a chip cannot change key
	 *  mid-flight. */
	key: string;
	fileName: string;
	contentType: string;
	fileSize: number;
	status: StagedAttachmentStatus;
	/** Bytes the server has accepted so far, for the progress bar. */
	loaded: number;
	error: StagedAttachmentError | null;
	/** The `conversation_attachments` row, "" until the upload answers. */
	attachmentId: string;
	/** none | ready | failed | skipped | too_large, straight from that row. */
	extractStatus: string;
	/** How the bytes are travelling, decided once from the policy: the form path
	 *  for anything the API may buffer, the direct path above its ceiling. */
	transport: ConversationUploadTransport;
	/** Parts the object store has acknowledged, of `partsTotal`. Only the direct
	 *  path has parts; the form path reports its progress in bytes. */
	partsDone: number;
	partsTotal: number;
	/** The picked file, held until the bytes have landed so a retry can resume.
	 *  Cleared on `ready`: after that the dialog holds the file and nothing here
	 *  needs its copy. */
	file: File | null;
	/** The newest direct session, kept so an interrupted 50 MiB upload resumes
	 *  from its acknowledged parts instead of starting over. */
	session: ConversationUploadSession | null;
}

/** What the composer hands the surface when a message goes out: the files that
 *  travelled with it, and the dialog it had to create to hold them. */
export type StagedSend = {
	/** Ready uploads, in the order they were picked — the ids to name on the
	 *  message. Nothing that failed or is still going up is in here. */
	attachmentIds: string[];
	/** The draft dialog created for these files, when the surface had none of
	 *  its own: the message must be sent into it, not into a fresh dialog. */
	conversationId: string | null;
};

/** What a caller supplies so the staging can do its job. */
export interface StageFilesInput {
	limits: AttachmentLimitsDto;
	/** The dialog the files go into, or null when it does not exist yet. */
	conversationId: string | null;
	/** Makes the dialog to upload into, only called when `conversationId` is
	 *  null: a brand-new dialog has no id, and a file has to live somewhere
	 *  before its message does (see dto.CreateChatDialogRequest.Draft). Called
	 *  at most once per staged batch, however many files are dropped. */
	createConversation: () => Promise<string>;
}

interface ChatAttachmentsState {
	items: StagedAttachment[];
	/** Where the staging belongs. The composer owns the wording of this key —
	 *  a conversation id, or a marker for a dialog that does not exist yet —
	 *  and re-binds whenever it changes, which is what empties the tray. */
	targetKey: string | null;
	/** Whose conversation routes the uploads use: null is the workspace's own. */
	projectId: string | null;
	/** The dialog the staged files live in, null while nothing has gone up.
	 *  Read after a send to learn the draft the composer had to create. */
	conversationId: string | null;
	/** True when that dialog did not exist before these uploads, so the caller
	 *  must send into it instead of starting a dialog of its own. */
	isDraft: boolean;
	/** Set while the draft dialog is being created, so a second drop joins the
	 *  one already in flight instead of asking for another. Cleared either way. */
	draft: Promise<string> | null;
	/** Bind the tray to a target, emptying it when the target changed. */
	bind: (targetKey: string, projectId: string | null) => void;
	/** Uploads every file, concurrently, after validating each one locally.
	 *  Resolves when they have all settled; never rejects. */
	addFiles: (files: File[], input: StageFilesInput) => Promise<void>;
	/** Sends a refused chip again, from where it stopped: the direct path reuses
	 *  the parts the store already has, so a retry costs the missing tail only.
	 *  Settles when that one upload has. */
	retry: (key: string, input: StageFilesInput) => Promise<void>;
	/** The ids to name on the next message, in the order they were picked. */
	readyIds: () => string[];
	/** True while a file is still going up: sending now would drop it. */
	isUploading: () => boolean;
	/** Forgets rows by server id or by local key: a send names the ids it
	 *  carried, while a chip the user removes before its upload landed has no id
	 *  to name yet. */
	discard: (idsOrKeys: readonly string[]) => void;
	/** Forgets everything, including a draft that was never sent into. */
	reset: () => void;
}

let stagedKeyCounter = 0;

function nextStagedKey(): string {
	stagedKeyCounter += 1;
	return `staged-${stagedKeyCounter}`;
}

/** The refusal this file would get, or null when it may go up. Mirrors what the
 *  service enforces, so the user is not made to watch an upload fail. */
function rejectBeforeUpload(
	file: File,
	items: readonly StagedAttachment[],
	limits: AttachmentLimitsDto,
): StagedAttachmentError | null {
	if (isBlockedUpload(file.name, limits.blocked_extensions)) return "blocked";
	// Both transports counted: a file the form cannot carry still goes up the
	// direct way, so refusing it here would hide a route the server offers.
	const maxFile = conversationUploadMaxFileBytes(limits);
	if (maxFile > 0 && file.size > maxFile) return "tooLarge";
	// Only the files that can still go into the message count against the caps:
	// a refused one takes no slot, so it cannot push a good file out.
	const staged = items.filter((i) => i.status !== "failed");
	if (
		limits.max_files_per_turn > 0 &&
		staged.length >= limits.max_files_per_turn
	) {
		return "tooMany";
	}
	const maxTurn = limits.max_turn_bytes;
	const total = staged.reduce((sum, i) => sum + i.fileSize, 0) + file.size;
	if (maxTurn > 0 && total > maxTurn) return "turnTooLarge";
	return null;
}

/** The message a failed upload deserves: the policy refusing a file reads
 *  differently from a lost connection, and the chip has to tell them apart. */
export function stagedUploadError(err: unknown): StagedAttachmentError {
	switch (getApiErrorCode(err)) {
		case ApiErrorCode.AttachmentTypeBlocked:
			return "blocked";
		case ApiErrorCode.AttachmentTooLarge:
			return "tooLarge";
		case ApiErrorCode.AttachmentQuotaExceeded:
			return "tooMany";
		default:
			return "uploadFailed";
	}
}

export const useChatAttachmentsStore = create<ChatAttachmentsState>(
	(set, get) => {
		/** One chip's fields, changed without touching the others. */
		const patchItem = (key: string, changes: Partial<StagedAttachment>) =>
			set((state) => ({
				items: state.items.map((i) =>
					i.key === key ? { ...i, ...changes } : i,
				),
			}));

		/** The dialog the batch goes into, making a draft when the caller had none.
		 *  A dialog the caller already has needs no creation, so it also leaves
		 *  `isDraft` alone: the message goes where the caller says, not into a dialog
		 *  the composer invented. Only a batch that had nowhere to go makes a draft,
		 *  and one draft covers everything — `createConversation` may create a dialog,
		 *  and two drops in a row must not create two: the second joins the promise
		 *  the first one is still holding. Null when there is nowhere to put the files.
		 */
		const resolveTarget = async (
			input: StageFilesInput,
		): Promise<string | null> => {
			const held = get().conversationId ?? input.conversationId;
			if (held) {
				if (!get().conversationId) set({ conversationId: held });
				return held;
			}
			const pending =
				get().draft ??
				(() => {
					const created = input
						.createConversation()
						.then((id) => {
							set({ conversationId: id, isDraft: true, draft: null });
							return id;
						})
						.catch((err: unknown) => {
							set({ draft: null });
							throw err;
						});
					set({ draft: created });
					return created;
				})();
			try {
				return await pending;
			} catch {
				return null;
			}
		};

		/** Sends one staged file into the dialog by the transport its size gets
		 *  under the policy, and writes the chip's verdict. Never rejects — a file
		 *  that failed must not take the rest of the batch down with it.
		 *
		 *  The direct path is resumable: the chip holds the session the last attempt
		 *  left behind, whose `completed` parts the object store already has, and
		 *  `onSession` keeps storing the newest one, so an attempt interrupted at 40
		 *  of 50 MiB sends 10 rather than the whole file again.
		 */
		const runUpload = async (
			key: string,
			file: File,
			scope: ConversationUploadScope,
			conversationId: string,
		) => {
			const item = get().items.find((i) => i.key === key);
			// The chip was removed while this was queued: nothing to report to.
			if (!item) return;
			let session = item.session;
			const finish = (attachmentId: string, extractStatus: string) =>
				patchItem(key, {
					status: "ready",
					loaded: file.size,
					attachmentId,
					extractStatus,
					// The dialog holds the bytes now; the tray no longer needs them.
					file: null,
					session: null,
				});
			try {
				if (item.transport === "direct") {
					const created = await uploadConversationAttachmentDirect(
						scope,
						conversationId,
						file,
						{
							resumeFrom: session,
							onProgress: (loaded) => patchItem(key, { loaded }),
							onSession: (next) => {
								session = next;
								patchItem(key, {
									session: next,
									partsDone: Object.keys(next.completed).length,
									partsTotal: next.parts.length,
								});
							},
						},
					);
					finish(created.id, created.extract_status ?? "");
					return;
				}
				const created = await uploadConversationAttachment(
					scope,
					conversationId,
					file,
					(loaded) => patchItem(key, { loaded }),
				);
				finish(created.id, created.extract_status ?? "");
			} catch (err) {
				// A completion the server says is no longer pending is not a failure:
				// the bytes landed on an earlier attempt whose response was lost in
				// transit. Reading the row back lets the chip finish green and the
				// message still name the file, instead of asking for a third upload.
				if (
					getApiErrorCode(err) === ApiErrorCode.AttachmentUploadNotPending &&
					session?.fileId
				) {
					const row = await findConversationAttachmentByFile(
						scope,
						conversationId,
						session.fileId,
					).catch(() => null);
					if (row) {
						finish(row.id, row.extract_status ?? "");
						return;
					}
				}
				patchItem(key, { status: "failed", error: stagedUploadError(err) });
			}
		};

		return {
			items: [],
			targetKey: null,
			projectId: null,
			conversationId: null,
			isDraft: false,
			draft: null,

			bind: (targetKey, projectId) => {
				const state = get();
				if (state.targetKey === targetKey) return;
				// Landing on the id of the draft this very tray created is not a change
				// of target: the files already live in that dialog, and the surface has
				// only just learnt its id. Emptying the tray here would drop chips out
				// from under an upload still in flight.
				if (state.isDraft && state.conversationId === targetKey) {
					set({ targetKey, projectId });
					return;
				}
				// Staged files already live in the dialog they were uploaded into, and
				// no route moves a file between dialogs, so changing target empties the
				// tray — including the draft that was made for it.
				set({
					items: [],
					targetKey,
					projectId,
					conversationId: null,
					isDraft: false,
					draft: null,
				});
			},

			addFiles: async (files, input) => {
				const accepted: { key: string; file: File }[] = [];
				set((state) => {
					const items = [...state.items];
					for (const file of files) {
						const key = nextStagedKey();
						const refusal = rejectBeforeUpload(file, items, input.limits);
						items.push({
							key,
							fileName: file.name,
							contentType: file.type || "application/octet-stream",
							fileSize: file.size,
							// A local refusal is final: the chip explains it and the
							// bytes never leave the machine.
							status: refusal ? "failed" : "uploading",
							loaded: 0,
							error: refusal,
							attachmentId: "",
							extractStatus: "",
							transport: conversationUploadTransport(file.size, input.limits),
							partsDone: 0,
							partsTotal: 0,
							// Even a locally refused file is kept: "too many" stops being
							// true once the user drops another chip, and the retry should
							// then be one click, not another trip to the picker.
							file,
							session: null,
						});
						if (!refusal) accepted.push({ key, file });
					}
					return { items };
				});
				if (accepted.length === 0) return;

				const failAccepted = () =>
					set((state) => ({
						items: state.items.map((i) =>
							i.status === "uploading" && accepted.some((a) => a.key === i.key)
								? { ...i, status: "failed", error: "uploadFailed" }
								: i,
						),
					}));

				const conversationId = await resolveTarget(input);
				if (!conversationId) {
					failAccepted();
					return;
				}
				const scope: ConversationUploadScope = { projectId: get().projectId };

				await Promise.all(
					accepted.map(({ key, file }) =>
						runUpload(key, file, scope, conversationId),
					),
				);
			},

			retry: async (key, input) => {
				const item = get().items.find((i) => i.key === key);
				// Only a refused or lost upload has anything to redo, and the bytes have to
				// still be held locally — a chip that already landed has no file to send.
				if (!item || item.status === "ready" || !item.file) return;
				const conversationId = await resolveTarget(input);
				if (!conversationId) return;
				patchItem(key, {
					status: "uploading",
					error: null,
					loaded: 0,
					partsDone: 0,
				});
				await runUpload(
					key,
					item.file,
					{ projectId: get().projectId },
					conversationId,
				);
			},

			readyIds: () =>
				get()
					.items.filter((i) => i.status === "ready")
					.map((i) => i.attachmentId),

			isUploading: () => get().items.some((i) => i.status === "uploading"),

			discard: (idsOrKeys) => {
				const gone = new Set(idsOrKeys);
				set((state) => {
					const items = state.items.filter(
						(i) =>
							!gone.has(i.key) && !(i.attachmentId && gone.has(i.attachmentId)),
					);
					// Nothing left means the dialog was either sent into or abandoned;
					// either way the next batch starts from scratch.
					return items.length === 0
						? { items, conversationId: null, isDraft: false }
						: { items };
				});
			},

			reset: () =>
				set({
					items: [],
					conversationId: null,
					isDraft: false,
					draft: null,
				}),
		};
	},
);
