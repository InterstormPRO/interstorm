"use client";

import {
	AlertTriangleIcon,
	BotIcon,
	PaperclipIcon,
	RotateCcwIcon,
	XIcon,
} from "lucide-react";
import { type FC, useState } from "react";
import { useTranslation } from "react-i18next";
import { ATTACHMENT_KIND_ICONS } from "@/components/chat/attachment-cards";
import {
	Attachment,
	AttachmentActions,
	AttachmentContent,
	AttachmentDescription,
	AttachmentMedia,
	AttachmentTitle,
} from "@/components/ui/attachment";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import {
	chatAttachmentKind,
	formatAttachmentSize,
} from "@/lib/chat-attachments";
import {
	type StagedAttachment,
	type StagedAttachmentError,
	useChatAttachmentsStore,
} from "@/lib/chat-attachments-store";
import {
	type ConversationUploadScope,
	deleteConversationAttachment,
} from "@/lib/conversation-upload-api";
import { cn } from "@/lib/utils";

// The tray above the composer: files the person has picked for the message they
// have not sent yet. Each chip is one upload — its progress while the bytes go
// up, the server's verdict on reading its text once they are in, and a cross that
// takes the file back out of the dialog.

/** `extract_status` values worth a word on the chip. "none" and "ready" need
 *  none: the first is a file nobody expected to read, the second is the case
 *  where everything worked. Switches rather than a lookup table so the returned
 *  key keeps its literal type for `t`. */
function extractNoteKey(status: StagedAttachment["extractStatus"]) {
	switch (status) {
		case "failed":
			return "agents.thread.attach.extract.failed";
		case "skipped":
			return "agents.thread.attach.extract.skipped";
		case "too_large":
			return "agents.thread.attach.extract.tooLarge";
		default:
			return null;
	}
}

/** What the refusal means to the person who picked the file. */
function errorNoteKey(error: StagedAttachmentError) {
	switch (error) {
		case "blocked":
			return "agents.thread.attach.error.blocked";
		case "tooLarge":
			return "agents.thread.attach.error.tooLarge";
		case "tooMany":
			return "agents.thread.attach.error.tooMany";
		case "turnTooLarge":
			return "agents.thread.attach.error.turnTooLarge";
		case "uploadFailed":
			return "agents.thread.attach.error.uploadFailed";
		default:
			return null;
	}
}

function Chip({
	item,
	scope,
	conversationId,
	onRetry,
}: {
	item: StagedAttachment;
	scope: ConversationUploadScope;
	conversationId: string | null;
	onRetry: (key: string) => void;
}) {
	const { t } = useTranslation("projects");
	const [removing, setRemoving] = useState(false);
	const [removeFailed, setRemoveFailed] = useState(false);
	const Icon =
		ATTACHMENT_KIND_ICONS[
			chatAttachmentKind({
				fileName: item.fileName,
				contentType: item.contentType,
			})
		];

	const remove = () => {
		setRemoving(true);
		// The upload already stored the file, so taking the chip away means
		// deleting it — otherwise it would sit in the dialog unnamed forever.
		// Only its author may, which is the person looking at this chip.
		const row =
			item.attachmentId && conversationId
				? deleteConversationAttachment(scope, conversationId, item.attachmentId)
				: Promise.resolve();
		void row
			.then(() => {
				useChatAttachmentsStore
					.getState()
					.discard([item.attachmentId, item.key]);
			})
			.catch(() => {
				setRemoving(false);
				setRemoveFailed(true);
			});
	};

	// One guarded lookup: `t` only ever sees a key it knows, and an unknown
	// server verdict simply renders no note instead of a raw key.
	const uploading = item.status === "uploading";
	const noteKey =
		item.status === "failed" && item.error
			? errorNoteKey(item.error)
			: uploading
				? null
				: extractNoteKey(item.extractStatus);
	const percent =
		item.fileSize > 0
			? Math.min(99, Math.round((item.loaded / item.fileSize) * 100))
			: 0;
	// A file going up the direct path is split into 5 MiB parts, and naming the
	// part is the honest progress: the bytes already in the store stay there, so
	// a resumed upload starts at part 7 rather than at 0%.
	const note = uploading
		? item.partsTotal > 1
			? t("agents.thread.attach.uploadingParts", {
					percent,
					done: item.partsDone,
					total: item.partsTotal,
				})
			: t("agents.thread.attach.uploading", { percent })
		: noteKey
			? t(noteKey)
			: null;
	// Retryable means the bytes are still in this tab's memory: a chip the store
	// has already handed over has nothing left to send.
	const retryable = item.status === "failed" && item.file !== null;

	return (
		<Attachment
			size="xs"
			state={
				item.status === "failed"
					? "error"
					: item.status === "uploading"
						? "uploading"
						: "done"
			}
			className={cn(
				"min-w-44",
				// A file that is not going into the message stays readable but
				// visibly set apart, so the cross is not its only tell.
				item.status === "failed" && "opacity-80",
			)}
		>
			<AttachmentMedia>
				{item.status === "uploading" && !removeFailed ? (
					<Spinner aria-hidden="true" />
				) : item.status === "failed" ? (
					<AlertTriangleIcon />
				) : (
					<Icon />
				)}
			</AttachmentMedia>
			<AttachmentContent>
				<AttachmentTitle title={item.fileName}>{item.fileName}</AttachmentTitle>
				<AttachmentDescription>
					{formatAttachmentSize(item.fileSize)}
					{note ? (
						<span
							className={
								item.status === "failed" ? "text-destructive" : undefined
							}
						>
							{" · "}
							{note}
						</span>
					) : null}
					{removeFailed ? (
						<span className="text-destructive">
							{" · "}
							{t("agents.thread.attach.removeFailed")}
						</span>
					) : null}
				</AttachmentDescription>
			</AttachmentContent>
			<AttachmentActions>
				{retryable ? (
					<Button
						type="button"
						variant="ghost"
						size="icon-xs"
						aria-label={t("agents.thread.attach.retry", {
							name: item.fileName,
						})}
						onClick={() => onRetry(item.key)}
					>
						<RotateCcwIcon />
					</Button>
				) : null}
				<Button
					type="button"
					variant="ghost"
					size="icon-xs"
					disabled={removing}
					aria-label={t("agents.thread.attach.remove", { name: item.fileName })}
					onClick={remove}
				>
					<XIcon />
				</Button>
			</AttachmentActions>
		</Attachment>
	);
}

/**
 * The staged tray. Renders nothing while the composer holds no files, so the
 * caller can mount it unconditionally.
 *
 * `shared` is the project case: a project dialog is readable by everyone with
 * conversations:read, so say it before the file goes up rather than after.
 *
 * `onRetry` sends one refused chip again; the store resumes whatever parts the
 * object store already took, so it is cheap even for a 50 MiB file.
 *
 * `agentAutoPicked` marks the case where these uploads have to create the dialog
 * and the picker has chosen its default agent for it: the agent cannot be changed
 * after the conversation exists, so the tray says it while there is still time.
 */
export const StagedAttachmentRow: FC<{
	scope: ConversationUploadScope;
	shared: boolean;
	agentAutoPicked?: boolean;
	onRetry: (key: string) => void;
}> = ({ scope, shared, agentAutoPicked, onRetry }) => {
	const { t } = useTranslation("projects");
	const items = useChatAttachmentsStore((state) => state.items);
	const conversationId = useChatAttachmentsStore(
		(state) => state.conversationId,
	);

	if (items.length === 0) return null;

	return (
		<div className="flex flex-col gap-1.5" data-slot="staged-attachments">
			{shared ? (
				<p className="text-xs text-muted-foreground">
					<PaperclipIcon className="mr-1 inline size-3" aria-hidden="true" />
					{t("agents.thread.attach.sharedWarning")}
				</p>
			) : null}
			{agentAutoPicked ? (
				<p className="text-xs text-muted-foreground">
					<BotIcon className="mr-1 inline size-3" aria-hidden="true" />
					{t("agents.thread.attach.defaultAgentNotice")}
				</p>
			) : null}
			<div className="flex flex-wrap gap-2">
				{items.map((item) => (
					<Chip
						key={item.key}
						item={item}
						scope={scope}
						conversationId={conversationId}
						onRetry={onRetry}
					/>
				))}
			</div>
		</div>
	);
};
