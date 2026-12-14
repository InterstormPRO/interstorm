// Shared mermaid setup for every place a diagram is drawn in the app: the
// BlockNote "mermaid" block on docs/pages and the ```mermaid fence in a chat
// reply (components/chat/artifacts.tsx). Kept in one module so the security
// and sizing options cannot drift apart between the two.

let mermaidMod: Promise<typeof import("mermaid").default> | null = null;

/**
 * Dynamic import keeps mermaid (>1MB) out of the main bundle; the module load
 * happens once per session.
 */
export function loadMermaid(): Promise<typeof import("mermaid").default> {
	if (!mermaidMod) {
		mermaidMod = import("mermaid").then((m) => m.default);
	}
	return mermaidMod;
}

/**
 * Re-applied before every render: mermaid v11's render() has no per-render
 * theme override, so re-initializing is the only way a diagram follows the
 * app's light/dark toggle.
 *
 * securityLevel "strict" is a defense-in-depth XSS control (it sanitizes
 * labels and refuses embedded scripts/click-handlers); the mermaid range floor
 * in package.json (>= 11.15.0) is what actually excludes the classDef
 * injection CVEs, since strict alone did not cover them. startOnLoad is off
 * because rendering is driven per diagram; useMaxWidth is off per diagram type
 * so each renders at its natural pixel size (the default shrinks a diagram to
 * a few pixels inside a narrow container - the wrapper scrolls instead).
 */
export function initMermaid(
	mermaid: typeof import("mermaid").default,
	dark: boolean,
): void {
	mermaid.initialize({
		startOnLoad: false,
		securityLevel: "strict",
		theme: dark ? "dark" : "default",
		er: { useMaxWidth: false },
		flowchart: { useMaxWidth: false },
		sequence: { useMaxWidth: false },
		class: { useMaxWidth: false },
		state: { useMaxWidth: false },
		gantt: { useMaxWidth: false },
		journey: { useMaxWidth: false },
		pie: { useMaxWidth: false },
	});
}

/**
 * mermaid.render() needs a DOM-id-safe unique id per diagram (it mounts a
 * temporary element under that id). Callers pass a block id or a fence index,
 * which may contain characters invalid in an id, so those are stripped.
 */
export function mermaidRenderId(prefix: string, id: string): string {
	return `${prefix}-${id.replace(/[^a-zA-Z0-9_-]/g, "")}`;
}
