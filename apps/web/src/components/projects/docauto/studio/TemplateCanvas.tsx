import {
	ChevronLeft,
	ChevronRight,
	Loader2,
	ZoomIn,
	ZoomOut,
} from "lucide-react";
import type { PDFDocumentLoadingTask, PDFDocumentProxy } from "pdfjs-dist";
import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import {
	type DocautoField,
	type DocautoMarkupBlock,
	getDocautoMarkupPreview,
} from "@/lib/docauto-api";
import {
	blocksOnPage,
	type DocautoTextSelection,
	pageCount,
	tokenFieldKey,
} from "@/lib/docauto-markup";
import { selectionWithin } from "./selection";

interface TemplateCanvasProps {
	projectId: string;
	formId: string;
	blocks: DocautoMarkupBlock[];
	fields: DocautoField[];
	activeBlockId: string | null;
	showTokens: boolean;
	page: number;
	onPage: (page: number) => void;
	onSelectBlock: (blockId: string | null) => void;
	onSelectText: (selection: DocautoTextSelection | null) => void;
	onUnavailable: (message: string) => void;
}

/**
 * The marked-up template as a page the user points at.
 *
 * pdf.js draws the rendered template; the text layer on top is not pdf.js's own
 * but the server's: every block comes with its text and, once the text layer was
 * matched, the box it occupies. That is deliberate — the offsets the editor sends
 * back are offsets into the block's text, and only the server's alignment knows
 * which block a spot on the page belongs to.
 */
export function TemplateCanvas({
	projectId,
	formId,
	blocks,
	fields,
	activeBlockId,
	showTokens,
	page,
	onPage,
	onSelectBlock,
	onSelectText,
	onUnavailable,
}: TemplateCanvasProps) {
	const { t } = useTranslation("projects");
	const containerRef = useRef<HTMLDivElement>(null);
	const canvasRef = useRef<HTMLCanvasElement>(null);
	const [doc, setDoc] = useState<PDFDocumentProxy | null>(null);
	const [numPages, setNumPages] = useState(0);
	const [zoom, setZoom] = useState(1);
	const [width, setWidth] = useState(0);
	const [pageSize, setPageSize] = useState({ width: 0, height: 0, scale: 1 });
	const [loading, setLoading] = useState(true);

	useEffect(() => {
		const element = containerRef.current;
		if (!element) return;
		setWidth(element.clientWidth);
		const observer = new ResizeObserver((entries) => {
			const next = entries[0]?.contentRect.width ?? 0;
			if (next > 0) setWidth(next);
		});
		observer.observe(element);
		return () => observer.disconnect();
	}, []);

	useEffect(() => {
		let alive = true;
		let task: PDFDocumentLoadingTask | null = null;
		setLoading(true);
		(async () => {
			try {
				const [pdfjs, worker] = await Promise.all([
					import("pdfjs-dist"),
					import("pdfjs-dist/build/pdf.worker.mjs?url"),
				]);
				pdfjs.GlobalWorkerOptions.workerSrc = worker.default;
				if (!alive) return;
				const buffer = await getDocautoMarkupPreview(projectId, formId);
				if (!alive) return;
				// pdf.js detaches the buffer it is given, and the query cache
				// may hand the same one out again: always pass a copy.
				task = pdfjs.getDocument({ data: new Uint8Array(buffer.slice(0)) });
				const loaded = await task.promise;
				if (!alive) return;
				setDoc(loaded);
				setNumPages(loaded.numPages);
				setLoading(false);
			} catch (error) {
				if (!alive) return;
				setLoading(false);
				onUnavailable(error instanceof Error ? error.message : String(error));
			}
		})();
		return () => {
			alive = false;
			// Aborts loading and releases the worker for this template.
			void task?.destroy().catch(() => {});
			setDoc(null);
		};
	}, [projectId, formId, onUnavailable]);

	useEffect(() => {
		if (!doc || width === 0) return;
		let alive = true;
		let cancel: (() => void) | null = null;
		(async () => {
			const pageNumber = Math.min(Math.max(1, page), doc.numPages);
			const pdfPage = await doc.getPage(pageNumber);
			const base = pdfPage.getViewport({ scale: 1 });
			const scale = ((width - 24) / base.width) * zoom;
			const viewport = pdfPage.getViewport({ scale });
			if (!alive) return;
			const canvas = canvasRef.current;
			if (!canvas) return;
			const ratio = Math.min(window.devicePixelRatio || 1, 2);
			canvas.width = Math.floor(viewport.width * ratio);
			canvas.height = Math.floor(viewport.height * ratio);
			canvas.style.width = `${viewport.width}px`;
			canvas.style.height = `${viewport.height}px`;
			setPageSize({ width: viewport.width, height: viewport.height, scale });
			const task = pdfPage.render({
				canvas,
				viewport,
				transform: ratio === 1 ? undefined : [ratio, 0, 0, ratio, 0, 0],
			});
			cancel = () => task.cancel();
			await task.promise;
		})().catch((error: unknown) => {
			// A cancelled render rejects on purpose when the page changes.
			if (!alive) return;
			onUnavailable(error instanceof Error ? error.message : String(error));
		});
		return () => {
			alive = false;
			cancel?.();
		};
	}, [doc, page, zoom, width, onUnavailable]);

	const onMouseUp = useCallback(
		(block: DocautoMarkupBlock, element: HTMLElement) => {
			const selected = selectionWithin(element, block.text);
			if (selected) onSelectText({ blockId: block.id, ...selected });
		},
		[onSelectText],
	);

	const resolvedPage = Math.min(Math.max(1, page), Math.max(1, numPages));
	const visible = blocksOnPage(blocks, resolvedPage);
	const fieldByKey = new Map(fields.map((field) => [field.key, field]));
	const pages = Math.max(pageCount(blocks), numPages);

	return (
		<div className="flex h-full min-h-0 flex-col">
			<div className="flex items-center justify-between gap-2 border-b px-3 py-1.5">
				<div className="flex items-center gap-1">
					<Button
						variant="ghost"
						size="icon-sm"
						disabled={resolvedPage <= 1}
						onClick={() => onPage(resolvedPage - 1)}
						aria-label={t("settings.docauto.studio.canvas.previousPage")}
					>
						<ChevronLeft className="size-4" />
					</Button>
					<span className="min-w-16 text-center text-xs text-muted-foreground tabular-nums">
						{resolvedPage} / {pages || 1}
					</span>
					<Button
						variant="ghost"
						size="icon-sm"
						disabled={resolvedPage >= pages}
						onClick={() => onPage(resolvedPage + 1)}
						aria-label={t("settings.docauto.studio.canvas.nextPage")}
					>
						<ChevronRight className="size-4" />
					</Button>
				</div>
				<div className="flex items-center gap-1">
					<Button
						variant="ghost"
						size="icon-sm"
						onClick={() => setZoom((value) => Math.max(0.5, value - 0.15))}
						aria-label={t("settings.docauto.studio.canvas.zoomOut")}
					>
						<ZoomOut className="size-4" />
					</Button>
					<span className="min-w-10 text-center text-xs text-muted-foreground tabular-nums">
						{Math.round(zoom * 100)}%
					</span>
					<Button
						variant="ghost"
						size="icon-sm"
						onClick={() => setZoom((value) => Math.min(3, value + 0.15))}
						aria-label={t("settings.docauto.studio.canvas.zoomIn")}
					>
						<ZoomIn className="size-4" />
					</Button>
				</div>
			</div>

			<div
				ref={containerRef}
				className="min-h-0 flex-1 overflow-auto bg-muted/40 p-3"
			>
				{loading ? (
					<div className="flex h-40 items-center justify-center text-muted-foreground">
						<Loader2 className="size-5 animate-spin" />
					</div>
				) : null}
				<div
					className="relative mx-auto shadow-sm"
					style={{ width: pageSize.width || undefined }}
				>
					<canvas ref={canvasRef} className="block rounded-sm bg-white" />
					<div className="absolute inset-0">
						{visible.map((block) => {
							const rect = block.rect;
							if (!rect) return null;
							const scale = pageSize.scale;
							const keys = showTokens
								? (block.tokens ?? [])
										.map(tokenFieldKey)
										.filter((key): key is string => Boolean(key))
								: [];
							const active = block.id === activeBlockId;
							const tint = keys.length
								? "bg-amber-400/15 ring-1 ring-amber-500/50"
								: "bg-primary/5 ring-1 ring-primary/20";
							return (
								<div
									key={block.id}
									className="absolute"
									style={{
										left: rect.x * scale,
										top: pageSize.height - (rect.y + rect.h) * scale,
										width: Math.max(rect.w * scale, 6),
										height: Math.max(rect.h * scale, 8),
									}}
								>
									<div
										className={`pointer-events-none absolute inset-0 rounded-[2px] transition-colors ${tint} ${
											active ? "ring-2 ring-primary" : ""
										}`}
									/>
									{keys.length > 0 ? (
										<div className="pointer-events-none absolute -top-4 left-0 z-10 max-w-full truncate rounded-sm bg-amber-500/90 px-1 text-[10px] font-medium leading-4 text-white">
											{keys
												.map((key) => fieldByKey.get(key)?.label || key)
												.join(" · ")}
										</div>
									) : null}
									{/* biome-ignore lint/a11y/noStaticElementInteractions: this is the template's text layer; mouse up only reads the text range the browser selected */}
									<div
										className="absolute inset-0 select-text overflow-hidden text-transparent"
										style={{
											fontSize: Math.max(
												7,
												Math.min(16, rect.h * scale * 0.85),
											),
											lineHeight: 1,
											whiteSpace: "pre-wrap",
											wordBreak: "break-all",
											cursor: "text",
										}}
										onMouseDown={() => onSelectBlock(block.id)}
										onMouseUp={(event) => onMouseUp(block, event.currentTarget)}
									>
										{block.text}
									</div>
								</div>
							);
						})}
					</div>
				</div>
			</div>
		</div>
	);
}
