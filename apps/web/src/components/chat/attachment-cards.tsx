"use client";

import type { LucideIcon } from "lucide-react";
import {
	Code2Icon,
	DownloadIcon,
	EyeIcon,
	FileIcon,
	FileImageIcon,
	FileJsonIcon,
	FileTextIcon,
	PaperclipIcon,
	SheetIcon,
} from "lucide-react";
import { memo, useState } from "react";
import { useTranslation } from "react-i18next";
import { AttachmentTaskDialog } from "@/components/chat/attachment-task-dialog";
import { FilePreviewDialog } from "@/components/files/file-preview";
import {
	Attachment,
	AttachmentActions,
	AttachmentContent,
	AttachmentDescription,
	AttachmentMedia,
	AttachmentTitle,
} from "@/components/ui/attachment";
import { Button, buttonVariants } from "@/components/ui/button";
import {
	attachmentDownloadUrl,
	type ChatAttachment,
	type ChatAttachmentKind,
	chatAttachmentKind,
	chatAttachmentPreviewKind,
	formatAttachmentSize,
} from "@/lib/chat-attachments";

// Phase 4.8: the files an agent left in the conversation - a chart, a report,
// a generated page - shown as cards under its reply. Every card links to the
// API's own content endpoint (see services/api's conversation attachment
// handlers): the reader's cookies authorize it, and the response's CSP decides
// what the browser may do with the bytes.

// Exported because the composer's staged chips file the same shape with the
// same icon: a file looks like the same thing before it is sent as after.
export const ATTACHMENT_KIND_ICONS: Record<ChatAttachmentKind, LucideIcon> = {
	image: FileImageIcon,
	pdf: FileTextIcon,
	html: Code2Icon,
	markdown: FileTextIcon,
	text: FileTextIcon,
	json: FileJsonIcon,
	office: SheetIcon,
	file: FileIcon,
};

/**
 * Where a conversation's artifacts can go: its project and the conversation
 * itself. `taskId` is the task the conversation was started from — the server
 * links such a turn's artifacts to it automatically, so the cards say so.
 * Absent for a global chat (no project) or a reader without tasks:write, who
 * gets no attach action at all.
 */
export type ArtifactsTaskLink = {
	projectId: string;
	conversationId: string;
	taskId?: string | null | undefined;
};

function AttachmentCard({
	attachment,
	inTask,
	onPreview,
	onAttachToTask,
}: {
	attachment: ChatAttachment;
	/** The file is already on the conversation's own task. */
	inTask: boolean;
	onPreview: (attachment: ChatAttachment) => void;
	/** Null when this card offers no attach action. */
	onAttachToTask: ((attachment: ChatAttachment) => void) | null;
}) {
	const { t } = useTranslation("projects");
	const kind = chatAttachmentKind(attachment);
	const Icon = ATTACHMENT_KIND_ICONS[kind];
	const previewable = chatAttachmentPreviewKind(attachment) !== null;
	const description = [
		formatAttachmentSize(attachment.fileSize),
		t(`agents.artifacts.kind.${kind}`),
	]
		.filter(Boolean)
		.join(" \u00b7 ");

	return (
		<Attachment size="sm" className="min-w-56">
			<AttachmentMedia>
				<Icon />
			</AttachmentMedia>
			<AttachmentContent>
				<AttachmentTitle title={attachment.fileName}>
					{attachment.fileName}
				</AttachmentTitle>
				<AttachmentDescription>
					{description}
					{inTask && (
						<span className="text-emerald-600 dark:text-emerald-400">
							{" \u00b7 "}
							{t("agents.artifacts.inTask")}
						</span>
					)}
				</AttachmentDescription>
			</AttachmentContent>
			<AttachmentActions>
				{onAttachToTask && (
					<Button
						variant="ghost"
						size="icon-xs"
						aria-label={t("agents.artifacts.attachToTask")}
						title={t("agents.artifacts.attachToTask")}
						onClick={() => onAttachToTask(attachment)}
					>
						<PaperclipIcon />
					</Button>
				)}
				{previewable && (
					<Button
						variant="ghost"
						size="icon-xs"
						aria-label={t("agents.artifacts.preview")}
						onClick={() => onPreview(attachment)}
					>
						<EyeIcon />
					</Button>
				)}
				<a
					href={attachmentDownloadUrl(attachment)}
					download={attachment.fileName}
					aria-label={t("agents.artifacts.download")}
					className={buttonVariants({ variant: "ghost", size: "icon-xs" })}
				>
					<DownloadIcon />
				</a>
			</AttachmentActions>
		</Attachment>
	);
}

/** The cards under one assistant reply, plus the shared preview dialog.
 *  Also used for the files a person attached themselves, which are the same
 *  rows in the same dialog — only the heading differs, so the caller may say
 *  which one it wants. */
export const AttachmentCards = memo(function AttachmentCards({
	attachments,
	taskLink,
	titleKey = "agents.artifacts.attachmentsTitle",
}: {
	attachments: readonly ChatAttachment[];
	/** Set when this thread belongs to a project conversation. */
	taskLink?: ArtifactsTaskLink | undefined;
	/** Heading key, pluralized by count. The literal union (rather than string)
	 *  is what keeps `t` type-checked on the call below. */
	titleKey?:
		| "agents.artifacts.attachmentsTitle"
		| "agents.artifacts.user.attachmentsTitle";
}) {
	const { t } = useTranslation("projects");
	const [preview, setPreview] = useState<ChatAttachment | null>(null);
	const [linkTarget, setLinkTarget] = useState<ChatAttachment | null>(null);
	const [linkOpen, setLinkOpen] = useState(false);

	if (attachments.length === 0) return null;

	// An artifact the event carried without an id (an older transcript) has
	// nothing to link by, so only id-bearing cards offer the action.
	const canLink = (attachment: ChatAttachment) =>
		taskLink !== undefined && attachment.attachmentId !== "";

	const openLinkDialog = (attachment: ChatAttachment) => {
		setLinkTarget(attachment);
		setLinkOpen(true);
	};

	return (
		<div className="my-2 flex flex-col gap-1.5">
			<p className="text-xs font-medium text-muted-foreground">
				{t(titleKey, { count: attachments.length })}
			</p>
			<div className="flex flex-wrap gap-2">
				{attachments.map((attachment) => (
					<AttachmentCard
						key={attachment.attachmentId || attachment.url}
						attachment={attachment}
						inTask={taskLink?.taskId != null}
						onPreview={setPreview}
						onAttachToTask={canLink(attachment) ? openLinkDialog : null}
					/>
				))}
			</div>
			<FilePreviewDialog file={preview} onClose={() => setPreview(null)} />
			{/* Keyed by file: a different artifact starts a fresh picker. */}
			{taskLink && linkTarget && (
				<AttachmentTaskDialog
					key={linkTarget.attachmentId}
					projectId={taskLink.projectId}
					conversationId={taskLink.conversationId}
					attachment={linkTarget}
					open={linkOpen}
					onClose={() => setLinkOpen(false)}
				/>
			)}
		</div>
	);
});
