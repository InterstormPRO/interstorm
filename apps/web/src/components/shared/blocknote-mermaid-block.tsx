import { createReactBlockSpec } from "@blocknote/react";
import { Code2, Pencil } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useThemeMode } from "@/hooks/use-theme-mode";
import { initMermaid, loadMermaid, mermaidRenderId } from "@/lib/mermaid";

// The loader and render options live in lib/mermaid, shared with the chat
// thread's ```mermaid fence (components/chat/artifacts.tsx), so the security
// settings cannot drift apart between the two surfaces.

function MermaidDiagram({ code, blockId }: { code: string; blockId: string }) {
	const { resolvedMode } = useThemeMode();
	const [svg, setSvg] = useState<string>("");
	const [error, setError] = useState<string>("");

	useEffect(() => {
		let cancelled = false;
		const source = code.trim();
		if (!source) {
			setSvg("");
			setError("");
			return;
		}
		(async () => {
			try {
				const mermaid = await loadMermaid();
				// Re-apply config every render so the theme follows the app's
				// current light/dark mode (this effect re-runs on resolvedMode).
				initMermaid(mermaid, resolvedMode === "dark");
				// parse first so an invalid diagram surfaces a clean error
				// instead of mermaid injecting its own error graphic.
				await mermaid.parse(source);
				const { svg: out } = await mermaid.render(
					mermaidRenderId("mermaid", blockId),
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
		return () => {
			cancelled = true;
		};
	}, [code, blockId, resolvedMode]);

	if (error) {
		return (
			<div className="rounded-md border border-destructive/40 bg-destructive/5 px-3 py-2 text-xs text-destructive whitespace-pre-wrap font-mono">
				Mermaid error: {error}
			</div>
		);
	}
	if (!svg) {
		return (
			<div className="text-xs text-muted-foreground italic px-1 py-2">
				Empty Mermaid diagram — add diagram source.
			</div>
		);
	}
	// Plain block (not flex — a flex item with mermaid's width can collapse to
	// min-content) that scrolls horizontally; the SVG keeps its natural size,
	// with a min-width so a tiny diagram still reads and h-auto to keep aspect.
	return (
		<div
			className="overflow-x-auto py-1 [&_svg]:h-auto [&_svg]:max-w-none!"
			// svg is produced by mermaid under securityLevel "strict" (labels
			// sanitized, no script/click handlers), so injecting it is safe.
			// biome-ignore lint/security/noDangerouslySetInnerHtml: sanitized mermaid SVG
			dangerouslySetInnerHTML={{ __html: svg }}
		/>
	);
}

export const MermaidBlock = createReactBlockSpec(
	{
		type: "mermaid",
		propSchema: {
			code: { default: "" },
		},
		content: "none",
	},
	{
		render: ({ block, editor }) => {
			const code = (block.props as { code: string }).code;
			return (
				<MermaidBlockView
					code={code}
					editable={editor.isEditable}
					onChange={(next) =>
						editor.updateBlock(block, { props: { code: next } })
					}
					blockId={block.id}
				/>
			);
		},
		// Degrade to a fenced ```mermaid code block for markdown/HTML export and
		// for any client (older or upstream-before-this-feature) that doesn't
		// know the mermaid block type — the source is never trapped.
		toExternalHTML: ({ block }) => {
			const code = (block.props as { code: string }).code;
			return (
				<pre>
					<code className="language-mermaid">{code}</code>
				</pre>
			);
		},
	},
);

function MermaidBlockView({
	code,
	editable,
	onChange,
	blockId,
}: {
	code: string;
	editable: boolean;
	onChange: (next: string) => void;
	blockId: string;
}) {
	// Open the source editor automatically for a brand-new (empty) diagram.
	const [editing, setEditing] = useState(() => editable && code.trim() === "");
	const taRef = useRef<HTMLTextAreaElement | null>(null);

	useEffect(() => {
		if (editing) taRef.current?.focus();
	}, [editing]);

	// BlockNote renders this block as a flex item of .bn-block-content (a row
	// flex container). A flex item's min-width defaults to auto, so without
	// w-full min-w-0 the block grows to the diagram's natural width and the
	// editor clips it instead of MermaidDiagram's overflow-x-auto scrolling.
	return (
		<div className="my-1 w-full min-w-0 rounded-lg border border-border/40 bg-muted/20 p-2">
			<MermaidDiagram code={code} blockId={blockId} />
			{editable && (
				<>
					<div className="mt-1 flex justify-end">
						<button
							type="button"
							onClick={() => setEditing((v) => !v)}
							className="inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] text-muted-foreground hover:bg-muted hover:text-foreground transition-colors"
						>
							{editing ? (
								<>
									<Code2 width={12} height={12} /> Hide source
								</>
							) : (
								<>
									<Pencil width={12} height={12} /> Edit
								</>
							)}
						</button>
					</div>
					{editing && (
						<textarea
							ref={taRef}
							value={code}
							onChange={(e) => onChange(e.target.value)}
							// Stop BlockNote from hijacking editing keystrokes
							// (Enter/Backspace/arrows) while typing diagram source.
							onKeyDown={(e) => e.stopPropagation()}
							spellCheck={false}
							rows={Math.max(3, code.split("\n").length + 1)}
							placeholder={"graph TD\n  A --> B"}
							className="mt-1 w-full resize-y rounded-md border border-border/40 bg-background px-2 py-1.5 font-mono text-xs leading-relaxed outline-none focus:border-border"
						/>
					)}
				</>
			)}
		</div>
	);
}
