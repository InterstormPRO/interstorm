"use client";

import { DownloadIcon } from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { SandboxedUrlFrame } from "@/components/chat/artifacts";
import { MarkdownText } from "@/components/chat/markdown-text";
import { buttonVariants } from "@/components/ui/button";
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
	attachmentInlineUrl,
	attachmentPreviewPdfUrl,
	chatAttachmentKind,
	chatAttachmentPreviewKind,
} from "@/lib/chat-attachments";

// One in-app preview surface for every file the app can show: the artifacts an
// agent leaves in a conversation and the files attached to a task both render
// through it. The API's content endpoints decide what "inline" means - images,
// PDF, text and sandboxed HTML are served as-is, an Office document is
// converted to PDF on demand - so this component only asks for the right form
// and lays it out.

/** The minimum a preview needs: a name, a type and a content path. */
export interface PreviewableFile {
	fileName: string;
	contentType: string;
	/** This deployment's content path, relative to the origin. */
	url: string;
}

/**
 * One body per media kind. Image/PDF/HTML are loaded straight from the content
 * endpoint (the browser renders them); the text kinds are fetched and rendered
 * by us, so the typography matches the rest of the app.
 */
function PreviewBody({ file }: { file: PreviewableFile }) {
	const { t } = useTranslation("projects");
	const kind = chatAttachmentKind(file);
	const { fileName, url } = file;
	const isTextKind = kind === "markdown" || kind === "text" || kind === "json";
	const [text, setText] = useState<string | null>(null);
	const [ready, setReady] = useState(false);
	const [failed, setFailed] = useState(false);

	useEffect(() => {
		if (!isTextKind) return;
		let cancelled = false;
		setText(null);
		setFailed(false);
		void fetch(attachmentInlineUrl({ url }), { credentials: "same-origin" })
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
	}, [url, isTextKind]);

	// An Office document is not something a browser renders, so the API hands
	// back a PDF rendering of it. The frame loads that URL itself; this request
	// only asks whether it exists, which is what turns a 415/503 into a sentence
	// instead of an error document shown inside the frame.
	useEffect(() => {
		if (kind !== "office") return;
		let cancelled = false;
		setReady(false);
		setFailed(false);
		void fetch(attachmentPreviewPdfUrl({ url }), {
			credentials: "same-origin",
		})
			.then((response) => {
				// The bytes belong to the frame, not to this request.
				response.body?.cancel().catch(() => {});
				if (!response.ok) throw new Error(`HTTP ${response.status}`);
				if (!cancelled) setReady(true);
			})
			.catch(() => {
				if (!cancelled) setFailed(true);
			});
		return () => {
			cancelled = true;
		};
	}, [url, kind]);

	if (kind === "image") {
		return (
			<img
				src={attachmentInlineUrl({ url })}
				alt={t("agents.artifacts.imageAlt", { name: fileName })}
				className="mx-auto max-h-[60dvh] w-auto max-w-full rounded-md object-contain sm:max-h-[70vh]"
			/>
		);
	}
	if (kind === "pdf") {
		return (
			<iframe
				title={fileName}
				src={attachmentInlineUrl({ url })}
				className="h-[60dvh] w-full rounded-md border border-border/40 sm:h-[70vh]"
			/>
		);
	}
	if (kind === "html") {
		return (
			<SandboxedUrlFrame
				url={attachmentInlineUrl({ url })}
				title={fileName}
				className="h-[60dvh] rounded-md border border-border/40 sm:h-[70vh]"
			/>
		);
	}
	if (kind === "office") {
		if (failed) {
			return (
				<p className="text-sm text-muted-foreground">
					{t("agents.artifacts.previewUnavailable")}
				</p>
			);
		}
		if (!ready) {
			return (
				<span className="inline-flex items-center gap-2 text-sm text-muted-foreground">
					<Spinner aria-hidden="true" className="size-3.5" />
					{t("agents.artifacts.preparingPreview")}
				</span>
			);
		}
		return (
			// The response carries its own CSP - `sandbox` keeps the PDF an opaque
			// origin with scripting off - so the frame needs no `sandbox` attribute
			// of its own. A blob: URL would have needed one, and a frame without a
			// same-origin cannot load a blob the app created.
			<iframe
				title={fileName}
				src={attachmentPreviewPdfUrl({ url })}
				className="h-[60dvh] w-full rounded-md border border-border/40 bg-white sm:h-[70vh]"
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

function DownloadLink({ file }: { file: PreviewableFile }) {
	const { t } = useTranslation("projects");
	return (
		<a
			href={attachmentDownloadUrl({ url: file.url })}
			download={file.fileName}
			className={buttonVariants({ variant: "outline" })}
		>
			<DownloadIcon />
			{t("agents.artifacts.download")}
		</a>
	);
}

/**
 * Preview surface: a centred dialog on desktop, a bottom sheet on phones that
 * is dismissed by swiping it down (or tapping the backdrop). `file` is null
 * when nothing should be shown.
 */
export function FilePreviewDialog({
	file,
	onClose,
}: {
	file: PreviewableFile | null;
	onClose: () => void;
}) {
	const isMobile = useIsMobile();
	const { t } = useTranslation("projects");
	const open = file !== null;
	const title = file?.fileName ?? "";
	const previewable = file !== null && chatAttachmentPreviewKind(file) !== null;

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
						{file && previewable && <PreviewBody file={file} />}
					</div>
					{file && (
						<DrawerFooter>
							<DownloadLink file={file} />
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
				{file && previewable && <PreviewBody file={file} />}
				{file && !previewable && (
					<p className="text-sm text-muted-foreground">
						{t("agents.artifacts.previewUnavailable")}
					</p>
				)}
				{file && (
					<DialogFooter showCloseButton>
						<DownloadLink file={file} />
					</DialogFooter>
				)}
			</DialogContent>
		</Dialog>
	);
}
