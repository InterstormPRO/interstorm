"use client";

import { CheckIcon, CopyIcon, Maximize2Icon } from "lucide-react";
import { memo, useEffect, useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogTitle } from "@/components/ui/dialog";
import { useThemeMode } from "@/hooks/use-theme-mode";
import { copyToClipboard } from "@/lib/clipboard";
import { initMermaid, loadMermaid, mermaidRenderId } from "@/lib/mermaid";
import { cn } from "@/lib/utils";

// Phase 4.8, quick mode: a chat reply's ```mermaid fence becomes a diagram and
// its ```html fence becomes a live, isolated page instead of a wall of code.
// Both are read-only renderings - unlike the BlockNote mermaid block, a
// transcript has no source editor.

/** Copy button shared by both artifacts (same affordance as a code fence). */
function ArtifactCopyButton({ value }: { value: string }) {
	const { t } = useTranslation("projects");
	const [copied, setCopied] = useState(false);
	return (
		<Button
			type="button"
			variant="ghost"
			size="icon-xs"
			aria-label={t("agents.thread.copy")}
			onClick={() => {
				if (!value || copied) return;
				void copyToClipboard(value).then((ok) => {
					if (!ok) return;
					setCopied(true);
					setTimeout(() => setCopied(false), 3000);
				});
			}}
		>
			{copied ? <CheckIcon /> : <CopyIcon />}
		</Button>
	);
}

function ArtifactHeader({
	label,
	children,
}: {
	label: string;
	children?: React.ReactNode;
}) {
	return (
		<div className="flex items-center justify-between gap-2 border-b border-border/40 px-2 py-1">
			<span className="font-mono text-xs lowercase text-muted-foreground">
				{label}
			</span>
			<div className="flex items-center gap-0.5">{children}</div>
		</div>
	);
}

/**
 * Renders untrusted HTML in an opaque-origin iframe. Deliberately
 * sandbox="allow-scripts" and nothing else:
 *   - no allow-same-origin: the document cannot read our cookies, storage or
 *     the parent page (which is the whole point - this markup came from a
 *     model, not from us);
 *   - no allow-top-navigation/allow-popups: it cannot navigate the app away.
 * Inline styles/scripts still run, so a chart or an interactive mockup works.
 * referrerPolicy keeps the deployment's URL out of whatever the page fetches.
 */
export const SandboxedHtmlFrame = memo(function SandboxedHtmlFrame({
	html,
	title,
	className,
}: {
	html: string;
	title: string;
	className?: string;
}) {
	return (
		<iframe
			title={title}
			sandbox="allow-scripts"
			referrerPolicy="no-referrer"
			srcDoc={html}
			className={cn("block w-full border-0 bg-white", className)}
		/>
	);
});

/**
 * Same isolation as SandboxedHtmlFrame, but for HTML the browser loads from a
 * URL (a conversation attachment's content endpoint, which already serves the
 * bytes with its own `sandbox` CSP). srcDoc is not involved: the API response
 * is the document.
 */
export const SandboxedUrlFrame = memo(function SandboxedUrlFrame({
	url,
	title,
	className,
}: {
	url: string;
	title: string;
	className?: string;
}) {
	return (
		<iframe
			title={title}
			src={url}
			sandbox="allow-scripts"
			referrerPolicy="no-referrer"
			className={cn("block w-full border-0 bg-white", className)}
		/>
	);
});

/**
 * A ```mermaid fence as a diagram. Rendering is debounced because a reply
 * streams a fence in pieces: without it every chunk would re-parse a
 * half-written diagram and flash an error.
 */
export const MermaidArtifact = memo(function MermaidArtifact({
	code,
}: {
	code: string;
}) {
	const { t } = useTranslation("projects");
	const reactId = useId();
	const { resolvedMode } = useThemeMode();
	const [svg, setSvg] = useState("");
	const [error, setError] = useState("");

	useEffect(() => {
		let cancelled = false;
		const source = code.trim();
		if (!source) {
			setSvg("");
			setError("");
			return;
		}
		const timer = setTimeout(() => {
			void (async () => {
				try {
					const mermaid = await loadMermaid();
					// Re-applied per render so the diagram follows the app's
					// current light/dark mode (this effect re-runs on it).
					initMermaid(mermaid, resolvedMode === "dark");
					// parse() first so an invalid diagram surfaces a clean error
					// instead of mermaid injecting its own error graphic.
					await mermaid.parse(source);
					const { svg: out } = await mermaid.render(
						mermaidRenderId("chat-mermaid", reactId),
						source,
					);
					if (!cancelled) {
						setSvg(out);
						setError("");
					}
				} catch (e) {
					if (!cancelled) {
						setSvg("");
						setError(e instanceof Error ? e.message : String(e));
					}
				}
			})();
		}, 150);
		return () => {
			cancelled = true;
			clearTimeout(timer);
		};
	}, [code, reactId, resolvedMode]);

	return (
		<div className="my-3 overflow-hidden rounded-lg border border-border/40 bg-muted/20">
			<ArtifactHeader label={t("agents.artifacts.diagramLabel")}>
				<ArtifactCopyButton value={code} />
			</ArtifactHeader>
			{error ? (
				<div className="p-2">
					<p className="mb-1 text-xs text-muted-foreground">
						{t("agents.artifacts.diagramError")}
					</p>
					<pre className="overflow-x-auto font-mono text-xs whitespace-pre">
						{code}
					</pre>
				</div>
			) : svg ? (
				<div
					className="overflow-x-auto p-2 [&_svg]:h-auto [&_svg]:max-w-none!"
					// svg is produced by mermaid under securityLevel "strict"
					// (labels sanitized, no script/click handlers), so injecting it
					// is safe - see lib/mermaid.
					// biome-ignore lint/security/noDangerouslySetInnerHtml: sanitized mermaid SVG
					dangerouslySetInnerHTML={{ __html: svg }}
				/>
			) : (
				<p className="px-2 py-3 text-xs text-muted-foreground italic">
					{t("agents.artifacts.rendering")}
				</p>
			)}
		</div>
	);
});

/**
 * An ```html fence as a live page: inline in a compact frame, with a dialog
 * for reading it at full size. The markup is re-applied on a short debounce,
 * so a streaming fence does not reload the frame on every chunk.
 */
export const HtmlArtifact = memo(function HtmlArtifact({
	code,
}: {
	code: string;
}) {
	const { t } = useTranslation("projects");
	const [html, setHtml] = useState(code);
	const [previewOpen, setPreviewOpen] = useState(false);

	useEffect(() => {
		const timer = setTimeout(() => setHtml(code), 200);
		return () => clearTimeout(timer);
	}, [code]);

	const title = t("agents.artifacts.htmlPreviewTitle");

	return (
		<div className="my-3 overflow-hidden rounded-lg border border-border/40">
			<ArtifactHeader label={t("agents.artifacts.htmlLabel")}>
				<ArtifactCopyButton value={code} />
				<Button
					type="button"
					variant="ghost"
					size="icon-xs"
					aria-label={t("agents.artifacts.preview")}
					onClick={() => setPreviewOpen(true)}
				>
					<Maximize2Icon />
				</Button>
			</ArtifactHeader>
			<SandboxedHtmlFrame html={html} title={title} className="h-64" />
			<Dialog open={previewOpen} onOpenChange={setPreviewOpen}>
				<DialogContent className="sm:max-w-[calc(100%-2rem)] md:max-w-4xl">
					<DialogTitle>{title}</DialogTitle>
					<SandboxedHtmlFrame
						html={html}
						title={title}
						className="h-[70vh] rounded-md border border-border/40"
					/>
				</DialogContent>
			</Dialog>
		</div>
	);
});
