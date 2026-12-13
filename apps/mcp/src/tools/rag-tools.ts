import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import {
	DEFAULT_RAG_TOP_K,
	type InterstormAPIRAGClient,
	type KnowledgeDocument,
	type KnowledgeFragment,
} from "../api/index.js";

const SearchKnowledgeSchema = z.object({
	query: z.string().min(1),
	kb_id: z.string().optional(),
	top_k: z.number().int().min(1).max(20).optional(),
});

const ListKnowledgeDocumentsSchema = z.object({
	kb_id: z.string().optional(),
});

export function getRAGTools(): Tool[] {
	return [
		{
			name: "rag_search",
			description:
				"Search the knowledge bases bound to you: documentation, uploaded files and web pages your team attached to this agent. " +
				"Use it whenever the answer may live in those materials rather than in this conversation or in Interstorm PRO's own data — how a system works, " +
				"what a policy says, what a PDF the user pointed at contains. " +
				"Returns the matching passages with their text, a relevance score, and the document they came from. " +
				"Cite what you use by its source name, and quote sparingly. " +
				"Search with the user's own vocabulary first; if nothing matches, try different wording before saying the knowledge base " +
				"doesn't cover it. Omitting kb_id searches every base bound to this agent.",
			inputSchema: {
				type: "object",
				properties: {
					query: {
						type: "string",
						description:
							"What to look for, phrased as the question or the topic — not as keywords only ('how do we release a hotfix?' rather than 'hotfix').",
					},
					kb_id: {
						type: "string",
						description:
							"The technical UUID of one knowledge base to search. Omit it to search every base bound to this agent.",
					},
					top_k: {
						type: "number",
						description: `How many passages to return (1-20, default ${DEFAULT_RAG_TOP_K}).`,
					},
				},
				required: ["query"],
			},
		},
		{
			name: "rag_list_documents",
			description:
				"List the documents behind the knowledge bases bound to you — their names, which base they belong to, how many chunks they were split " +
				"into, and whether they are searchable yet. " +
				"Use it to answer 'what do you know about' / 'which documents do you have', or when rag_search found nothing and you need to say " +
				"whether a document is still being ingested or was rejected.",
			inputSchema: {
				type: "object",
				properties: {
					kb_id: {
						type: "string",
						description:
							"The technical UUID of one knowledge base to list. Omit it to list the documents of every base bound to this agent.",
					},
				},
			},
		},
	];
}

export const RAG_TOOL_NAMES = ["rag_search", "rag_list_documents"] as const;

export async function handleRAGTool(
	toolName: string,
	args: unknown,
	client: InterstormAPIRAGClient,
): Promise<any> {
	switch (toolName) {
		case "rag_search": {
			const input = SearchKnowledgeSchema.parse(args);
			const fragments = await client.search(
				input.query,
				input.kb_id,
				input.top_k ?? DEFAULT_RAG_TOP_K,
			);
			return {
				content: [
					{
						type: "text",
						text:
							fragments.length === 0
								? emptySearchAnswer()
								: formatFragments(fragments),
					},
				],
			};
		}

		case "rag_list_documents": {
			const input = ListKnowledgeDocumentsSchema.parse(args ?? {});
			const documents = await client.listDocuments(input.kb_id);
			return {
				content: [
					{
						type: "text",
						text:
							documents.length === 0
								? "No documents: this agent has no knowledge bases bound, or the bound ones hold nothing yet."
								: documents.map(formatDocument).join("\n"),
					},
				],
			};
		}

		default:
			throw new Error(`Unknown knowledge tool: ${toolName}`);
	}
}

/**
 * The answer to a search that matched nothing. It says both things the model
 * must not guess between — the material may not cover this, or the agent may
 * have no bases at all — and points at the tool that tells them apart.
 */
function emptySearchAnswer(): string {
	return (
		"No passages matched. The bound knowledge bases may not cover this topic, or this agent may have no " +
		"knowledge bases bound at all — rag_list_documents shows what is available. Try different wording " +
		"before concluding the material doesn't answer it."
	);
}

/**
 * Renders the passages as numbered, citable blocks. The first fragment's
 * `lexical` flag stands for the whole response: the API either had the
 * embedding provider for this search or it didn't, so the scores are — or are
 * not — cosine similarities, and saying which keeps the model from comparing
 * a 0.03 textual hit against a 0.9 semantic one.
 */
function formatFragments(fragments: KnowledgeFragment[]): string {
	const lines = [
		`Found ${fragments.length} passage${fragments.length === 1 ? "" : "s"}` +
			(fragments[0]?.lexical
				? " (text fallback — the embedding provider was unavailable, so these scores are word-similarity, not meaning-similarity)."
				: " (semantic search; scores are comparable within this result only)."),
		"",
	];
	fragments.forEach((fragment, index) => {
		const source = [fragment.kb_name, fragment.source_name]
			.filter(Boolean)
			.join(" / ");
		const heading = fragment.heading ? ` · ${fragment.heading}` : "";
		const url = fragment.source_url ? ` — ${fragment.source_url}` : "";
		lines.push(
			`[${index + 1}] ${source}${heading}${url} (score ${fragment.score.toFixed(3)})`,
		);
		lines.push(fragment.content.trim());
		lines.push("");
	});
	return lines.join("\n").trimEnd();
}

/** One document line, with the base it belongs to so a follow-up search can narrow to it. */
function formatDocument(doc: KnowledgeDocument): string {
	const size = formatBytes(doc.bytes);
	const detail =
		doc.status === "ready"
			? `${doc.chunk_count} chunk${doc.chunk_count === 1 ? "" : "s"}, ${size}`
			: doc.status === "failed"
				? `ingestion failed${doc.error ? ` — ${doc.error}` : ""}, ${size}`
				: `not searchable yet (${doc.status}), ${size}`;
	return `- ${doc.source_name} [${doc.status}] — ${detail} — kb ${doc.kb_id}`;
}

function formatBytes(bytes: number): string {
	if (!Number.isFinite(bytes) || bytes <= 0) {
		return "0 B";
	}
	if (bytes < 1024) {
		return `${bytes} B`;
	}
	if (bytes < 1024 * 1024) {
		return `${(bytes / 1024).toFixed(1)} KB`;
	}
	return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}
