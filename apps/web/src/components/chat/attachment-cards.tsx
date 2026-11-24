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
	SheetIcon,
} from "lucide-react";
import { memo, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { SandboxedUrlFrame } from "@/components/chat/artifacts";
import { MarkdownText } from "@/components/chat/markdown-text";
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
	Dialog,
	DialogContent,
	DialogFooter,
	DialogTitle,
} from "@/components/ui/dialog";
import {
	Drawer,
	DrawerContent,
	DrawerFooter,
	DrawerHeader,
	DrawerTitle,
} from "@/components/ui/drawer";
import { Spinner } from "@/components/ui/spinner";
import { useIsMobile } from "@/hooks/use-mobile";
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

const KIND_ICONS: Record<ChatAttachmentKind, LucideIcon> = {
	image: FileImageIcon,
	pdf: FileTextIcon,
	html: Code2Icon,
	markdown: FileTextIcon,
	text: FileTextIcon,
	json: FileJsonIcon,
	office: SheetIcon,
	file: FileIcon,
};

function AttachmentCard({
	attachment,
	onPreview,
}: {
	attachment: ChatAttachment;
	onPreview: (attachment: ChatAttachment) => void;
}) {
	const { t } = useTranslation("projects");
	const kind = chatAttachmentKind(attachment);
	const Icon = KIND_ICONS[kind];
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
				<AttachmentDescription>{description}</AttachmentDescription>
			</AttachmentContent>
			<AttachmentActions>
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

/**
 * One preview per media kind. Image/PDF/HTML are loaded straight from the
 * content endpoint (the browser renders them); the text kinds are fetched and
 * rendered by us, so the highlight/typography matches the rest of the app.
 */
function PreviewBody({ attachment }: { attachment: ChatAttachment }) {
	const { t } = useTranslation("projects");
	const kind = chatAttachmentPreviewKind(attachment);
	const [text, setText] = useState<string | null>(null);
	const [failed, setFailed] = useState(false);
	const isTextKind = kind === "markdown" || kind === "text" || kind === "json";

	useEffect(() => {
		if (!isTextKind) return;
		let cancelled = false;
		setText(null);
		setFailed(false);
		void fetch(attachment.url, { credentials: "same-origin" })
			.then((response) => {
				if (!response.ok) throw new Error(`HTTP ${response.status}`);
				return response.text();
			})
			.then((body) => {
				if (!cancelled) setText(body);
			})
			.catch(() => {
				if (!cancelled) setFailed(true);
			});
		return () => {
			cancelled = true;
		};
	}, [attachment.url, isTextKind]);

	if (kind === "image") {
		return (
			<img
				src={attachment.url}
				alt={t("agents.artifacts.imageAlt", { name: attachment.fileName })}
				className="mx-auto max-h-[60dvh] w-auto max-w-full rounded-md object-contain sm:max-h-[70vh]"
			/>
		);
	}
	if (kind === "pdf") {
		return (
			<iframe
				title={attachment.fileName}
				src={attachment.url}
				className="h-[60dvh] w-full rounded-md border border-border/40 sm:h-[70vh]"
			/>
		);
	}
	if (kind === "html") {
		return (
			<SandboxedUrlFrame
				url={attachment.url}
				title={attachment.fileName}
				className="h-[60dvh] rounded-md border border-border/40 sm:h-[70vh]"
			/>
		);
	}

	if (failed) {
		return (
			<p className="text-sm text-muted-foreground">
				{t("agents.artifacts.loadError")}
			</p>
		);
	}
	if (text === null) {
		return (
			<span className="inline-flex items-center gap-2 text-sm text-muted-foreground">
				<Spinner aria-hidden="true" className="size-3.5" />
				{t("agents.artifacts.loading")}
			</span>
		);
	}
	if (kind === "markdown") {
		return (
			<div className="max-h-[60dvh] overflow-y-auto sm:max-h-[70vh]">
				<MarkdownText text={text} />
			</div>
		);
	}
	return (
		<pre className="max-h-[60dvh] overflow-auto rounded-md bg-muted/40 p-3 font-mono text-xs whitespace-pre-wrap sm:max-h-[70vh]">
			{text}
		</pre>
	);
}

function DownloadLink({ attachment }: { attachment: ChatAttachment }) {
	const { t } = useTranslation("projects");
	return (
		<a
			href={attachmentDownloadUrl(attachment)}
			download={attachment.fileName}
			className={buttonVariants({ variant: "outline" })}
		>
			<DownloadIcon />
			{t("agents.artifacts.download")}
		</a>
	);
}

/**
 * Preview surface: a centred dialog on desktop, a bottom sheet on phones that
 * is dismissed by swiping it down (or tapping the backdrop). The body inside
 * adapts through the `dvh`/`sm:` sizes in PreviewBody.
 */
function AttachmentPreviewDialog({
	attachment,
	onClose,
}: {
	attachment: ChatAttachment | null;
	onClose: () => void;
}) {
	const isMobile = useIsMobile();
	const open = attachment !== null;
	const title = attachment?.fileName ?? "";

	if (isMobile) {
		return (
			<Drawer
				open={open}
				onOpenChange={(next) => !next && onClose()}
				showSwipeHandle
				swipeDirection="down"
			>
				<DrawerContent>
					<DrawerHeader className="pb-2">
						<DrawerTitle className="truncate">{title}</DrawerTitle>
					</DrawerHeader>
					<div className="min-h-0 flex-1 overflow-y-auto px-4 pb-2">
						{attachment && <PreviewBody attachment={attachment} />}
					</div>
					{attachment && (
						<DrawerFooter>
							<DownloadLink attachment={attachment} />
						</DrawerFooter>
					)}
				</DrawerContent>
			</Drawer>
		);
	}

	return (
		<Dialog open={open} onOpenChange={(next) => !next && onClose()}>
			<DialogContent className="sm:max-w-[calc(100%-2rem)] md:max-w-4xl">
				<DialogTitle className="truncate pe-8">{title}</DialogTitle>
				{attachment && <PreviewBody attachment={attachment} />}
				{attachment && (
					<DialogFooter showCloseButton>
						<DownloadLink attachment={attachment} />
					</DialogFooter>
				)}
			</DialogContent>
		</Dialog>
	);
}

/** The cards under one assistant reply, plus the shared preview dialog. */
export const AttachmentCards = memo(function AttachmentCards({
	attachments,
}: {
	attachments: readonly ChatAttachment[];
}) {
	const { t } = useTranslation("projects");
	const [preview, setPreview] = useState<ChatAttachment | null>(null);

	if (attachments.length === 0) return null;

	return (
		<div className="my-2 flex flex-col gap-1.5">
			<p className="text-xs font-medium text-muted-foreground">
				{t("agents.artifacts.attachmentsTitle", { count: attachments.length })}
			</p>
			<div className="flex flex-wrap gap-2">
				{attachments.map((attachment) => (
					<AttachmentCard
						key={attachment.attachmentId || attachment.url}
						attachment={attachment}
						onPreview={setPreview}
					/>
				))}
			</div>
			<AttachmentPreviewDialog
				attachment={preview}
				onClose={() => setPreview(null)}
			/>
		</div>
	);
});
