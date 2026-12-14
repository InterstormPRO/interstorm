// One passage a reply cited, as the transcript needs it: enough to name and
// score the source, plus the text the model actually saw. Numbered exactly
// like the `[n]` markers the prompt told the model to use (see
// services/agent-runner's chatloop.SourceFragment and its rag_sources event),
// so a marker in a reply points at the same passage here without a second
// lookup — the content is what the model read, not the whole chunk.

export interface ChatSource {
	/** The `[n]` the reply cites — 1-based, same numbering as the prompt. */
	index: number;
	chunkId: string;
	documentId: string;
	kbId: string;
	kbName: string;
	sourceName: string;
	sourceUrl?: string;
	heading?: string;
	chunkIndex: number;
	/** Cosine (or trigram) similarity: 1 is identical, 0 is unrelated. */
	score: number;
	content: string;
}

/**
 * Citations in a reply are `[n]` markers. Markdown has no way to say "this
 * refers to something in the same message", so linkCitations turns each marker
 * into a link to this in-app path and markdown-text renders that link as a
 * button that opens the passage. A relative URL on purpose: react-markdown's
 * default URL transform strips unknown schemes like `interstorm-source:`.
 */
export const CITATION_HREF_PREFIX = "/interstorm-source/";

const CITATION = /\[(\d{1,3})\]/g;
// Fenced and inline code, kept verbatim: a `[1]` in a code sample is code,
// not a citation.
const CODE_SPAN = /(```[\s\S]*?```|`[^`\n]*`)/;

/** The source index a rendered link points at, or null for a normal link. */
export function citationIndexFromHref(href: string | undefined): number | null {
	if (!href?.startsWith(CITATION_HREF_PREFIX)) return null;
	const index = Number(href.slice(CITATION_HREF_PREFIX.length));
	return Number.isInteger(index) && index > 0 ? index : null;
}

/**
 * Rewrites the `[n]` markers a reply uses to cite its sources into links, but
 * only the ones that actually have a passage behind them — a bracketed number
 * with no match stays plain text rather than becoming a dead link. Code is
 * left untouched, so a `[1]` inside a sample is not turned into a citation.
 */
export function linkCitations(
	text: string,
	indices: ReadonlySet<number>,
): string {
	if (indices.size === 0) return text;
	return text
		.split(CODE_SPAN)
		.map((part, i) =>
			i % 2 === 1
				? part
				: part.replace(CITATION, (match, digits: string) => {
						const index = Number(digits);
						return indices.has(index)
							? `[${digits}](${CITATION_HREF_PREFIX}${index})`
							: match;
					}),
		)
		.join("");
}

function str(value: unknown): string | null {
	return typeof value === "string" && value.length > 0 ? value : null;
}

/**
 * Parses an arbitrary JSON value into ChatSource[], dropping malformed entries
 * defensively rather than throwing. Accepts both the snake_case event payload
 * (`chunk_id`, `kb_name`, straight from the persisted rag_sources event) and
 * the camelCase shape we store on a message's `metadata.custom.sources`, the
 * same way parseContextItems covers both sides of the context-item round trip.
 */
export function parseChatSources(raw: unknown): ChatSource[] {
	if (!Array.isArray(raw)) return [];
	const sources: ChatSource[] = [];
	for (const entry of raw) {
		if (!entry || typeof entry !== "object") continue;
		const rec = entry as Record<string, unknown>;
		const index = typeof rec.index === "number" ? rec.index : NaN;
		const chunkId = str(rec.chunkId) ?? str(rec.chunk_id);
		const kbName = str(rec.kbName) ?? str(rec.kb_name);
		const sourceName = str(rec.sourceName) ?? str(rec.source_name);
		const sourceUrl = str(rec.sourceUrl) ?? str(rec.source_url);
		const heading = str(rec.heading);
		if (
			!Number.isInteger(index) ||
			index < 1 ||
			chunkId === null ||
			kbName === null ||
			sourceName === null
		) {
			continue;
		}
		sources.push({
			index,
			chunkId,
			documentId: str(rec.documentId) ?? str(rec.document_id) ?? "",
			kbId: str(rec.kbId) ?? str(rec.kb_id) ?? "",
			kbName,
			sourceName,
			...(sourceUrl ? { sourceUrl } : {}),
			...(heading ? { heading } : {}),
			chunkIndex:
				typeof rec.chunkIndex === "number"
					? rec.chunkIndex
					: typeof rec.chunk_index === "number"
						? rec.chunk_index
						: 0,
			score: typeof rec.score === "number" ? rec.score : 0,
			content: str(rec.content) ?? "",
		});
	}
	// The block's markers must read in the order the model cited them, whatever
	// order the payload or a re-serialization left them in.
	return sources.sort((a, b) => a.index - b.index);
}
