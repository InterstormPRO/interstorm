import { queryOptions } from "@tanstack/react-query";

import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";

/** Ingestion state of one document. "pending" and "processing" are the two
 * states the screen has to poll through; "failed" carries an error. */
export type KnowledgeDocumentStatus =
	| "pending"
	| "processing"
	| "ready"
	| "failed";

/** One knowledge base — workspace-wide, not per project (see the API's
 * knowledge handler: bases are the workspace's library, bindings are what
 * makes one reachable by an agent). */
export interface KnowledgeBase {
	id: string;
	name: string;
	description: string;
	/** How new documents are chunked. Changing it does not re-chunk what is
	 * already ingested — that is the per-document "re-process" action. */
	chunk_size: number;
	chunk_overlap: number;
	/** The project this base mirrors, if any (task 4.6). */
	project_id: string | null;
	/** Whether the base keeps itself in step with project_id's documents. */
	sync_project_docs: boolean;
	document_count: number;
	chunk_count: number;
	created_at: string;
	updated_at: string;
}

/** One document in a base. */
export interface KnowledgeDocument {
	id: string;
	kb_id: string;
	source_name: string;
	source_type: string;
	source_url?: string;
	mime?: string;
	bytes: number;
	status: KnowledgeDocumentStatus;
	error?: string;
	chunk_count: number;
	added_at: string;
	/** Set once ingestion has finished, successfully or not. */
	processed_at?: string;
	/** Web sources only: when the page was last re-fetched and when it is next
	 * due (task 4.6). */
	last_refreshed_at?: string;
	next_refresh_at?: string;
}

/** Upload answer. queued=false means the base already held this content
 * (same sha256) and nothing was ingested twice. */
export interface KnowledgeUploadResult {
	document: KnowledgeDocument;
	queued: boolean;
}

/** One reconcile pass of the knowledge database against the main one
 * (task 4.6). The counts are what the admin screen shows; the server keeps
 * the id lists in its own log. */
export interface KnowledgeReconcileRun {
	id: string;
	started_at: string;
	finished_at?: string;
	status: "running" | "ok" | "failed";
	orphan_bindings: number;
	orphan_documents: number;
	stale_base_links: number;
	error?: string;
}

/** One agent → base grant. */
export interface KnowledgeBinding {
	agent_id: string;
	kb_id: string;
	kb_name: string;
	enabled: boolean;
	created_at: string;
}

export interface CreateKnowledgeBaseInput {
	name: string;
	description?: string;
	chunk_size?: number;
	chunk_overlap?: number;
}

export interface UpdateKnowledgeBaseInput {
	name?: string;
	description?: string;
	chunk_size?: number;
	chunk_overlap?: number;
}

// ── Knowledge bases ─────────────────────────────────────────────────────────

export async function listKnowledgeBases(): Promise<KnowledgeBase[]> {
	const { data } =
		await apiClient.instance.get<SuccessEnvelope<{ items: KnowledgeBase[] }>>(
			"/knowledge-bases",
		);
	return data.data.items;
}

export const knowledgeBasesQueryOptions = queryOptions({
	queryKey: ["knowledge-bases"],
	queryFn: listKnowledgeBases,
});

export async function getKnowledgeBase(kbId: string): Promise<KnowledgeBase> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<KnowledgeBase>>(
		`/knowledge-bases/${kbId}`,
	);
	return data.data;
}

export async function createKnowledgeBase(
	input: CreateKnowledgeBaseInput,
): Promise<KnowledgeBase> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<KnowledgeBase>
	>("/knowledge-bases", input);
	return data.data;
}

export async function updateKnowledgeBase(
	kbId: string,
	patch: UpdateKnowledgeBaseInput,
): Promise<KnowledgeBase> {
	const { data } = await apiClient.instance.patch<
		SuccessEnvelope<KnowledgeBase>
	>(`/knowledge-bases/${kbId}`, patch);
	return data.data;
}

export async function deleteKnowledgeBase(kbId: string): Promise<void> {
	await apiClient.instance.delete(`/knowledge-bases/${kbId}`);
}

// ── Documents ───────────────────────────────────────────────────────────────

export async function listKnowledgeDocuments(
	kbId: string,
): Promise<KnowledgeDocument[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: KnowledgeDocument[] }>
	>(`/knowledge-bases/${kbId}/documents`);
	return data.data.items;
}

export function knowledgeDocumentsQueryOptions(kbId: string) {
	return queryOptions({
		queryKey: ["knowledge-bases", kbId, "documents"],
		queryFn: () => listKnowledgeDocuments(kbId),
		// The worker flips a document to ready/failed seconds after an upload;
		// polling stops as soon as nothing is in flight.
		refetchInterval: (query) => {
			const docs = query.state.data;
			const inFlight = docs?.some(
				(d) => d.status === "pending" || d.status === "processing",
			);
			return inFlight ? 2000 : false;
		},
	});
}

export async function uploadKnowledgeDocument(
	kbId: string,
	file: File,
): Promise<KnowledgeUploadResult> {
	const form = new FormData();
	form.append("file", file);
	// The client defaults to JSON; axios would serialise the FormData into a
	// JSON body, so ask for multipart and let the browser add the boundary.
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<KnowledgeUploadResult>
	>(`/knowledge-bases/${kbId}/documents`, form, {
		headers: { "Content-Type": "multipart/form-data" },
	});
	return data.data;
}

export async function reprocessKnowledgeDocument(
	kbId: string,
	docId: string,
): Promise<KnowledgeDocument> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<KnowledgeDocument>
	>(`/knowledge-bases/${kbId}/documents/${docId}/reprocess`);
	return data.data;
}

export async function deleteKnowledgeDocument(
	kbId: string,
	docId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`/knowledge-bases/${kbId}/documents/${docId}`,
	);
}

// ── Synchronisation (task 4.6) ──────────────────────────────────────────────
//
// A base can mirror a project's documents and hold web pages; the passes that
// keep both in step run on the server, so these calls only store settings,
// add a link and read or trigger the reconcile report.

export interface KnowledgeSyncSettingsInput {
	project_id: string | null;
	sync_project_docs: boolean;
}

/** Stores the base's project mirror switch. The server validates the project
 * against the main database, so an unlinked project answers 400. */
export async function saveKnowledgeSyncSettings(
	kbId: string,
	input: KnowledgeSyncSettingsInput,
): Promise<KnowledgeBase> {
	const { data } = await apiClient.instance.put<SuccessEnvelope<KnowledgeBase>>(
		`/knowledge-bases/${kbId}/sync`,
		input,
	);
	return data.data;
}

/** Fetches a page and queues its text as a source of the base. The fetch is
 * synchronous: an unreadable link fails here rather than silently later. */
export async function addKnowledgeSource(
	kbId: string,
	url: string,
): Promise<KnowledgeUploadResult> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<KnowledgeUploadResult>
	>(`/knowledge-bases/${kbId}/sources`, { url });
	return data.data;
}

/** The last reconcile pass, or null when none has run yet. */
export async function getKnowledgeSyncReport(): Promise<KnowledgeReconcileRun | null> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ run: KnowledgeReconcileRun | null }>
	>("/knowledge-sync/report");
	return data.data.run;
}

export const knowledgeSyncReportQueryOptions = queryOptions({
	queryKey: ["knowledge-sync", "report"],
	queryFn: getKnowledgeSyncReport,
});

/** Runs one reconcile pass now and returns its report. */
export async function runKnowledgeReconcile(): Promise<KnowledgeReconcileRun | null> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<KnowledgeReconcileRun | null>
	>("/knowledge-sync/reconcile");
	return data.data;
}

// ── Agent bindings ──────────────────────────────────────────────────────────
//
// A project agent's bindings go through the project-scoped route so the
// server can apply that project's agents:write; a global agent's through the
// workspace route, which lives under /admin (as every global-agent route
// does).

function bindingsPath(agentId: string, projectId?: string): string {
	return projectId
		? `/projects/${projectId}/agents/${agentId}/kb-bindings`
		: `/admin/agents/${agentId}/kb-bindings`;
}

export async function listAgentKnowledgeBindings(
	agentId: string,
	projectId?: string,
): Promise<KnowledgeBinding[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: KnowledgeBinding[] }>
	>(bindingsPath(agentId, projectId));
	return data.data.items;
}

export function agentKnowledgeBindingsQueryOptions(
	agentId: string,
	projectId?: string,
) {
	return queryOptions({
		queryKey: ["agent-knowledge-bindings", projectId ?? "global", agentId],
		queryFn: () => listAgentKnowledgeBindings(agentId, projectId),
	});
}

/** Replaces the agent's binding set: every listed base is bound, every other
 * base is unbound. Returns the resulting set. */
export async function setAgentKnowledgeBindings(
	agentId: string,
	kbIds: string[],
	projectId?: string,
): Promise<KnowledgeBinding[]> {
	const { data } = await apiClient.instance.put<
		SuccessEnvelope<{ items: KnowledgeBinding[] }>
	>(bindingsPath(agentId, projectId), { kb_ids: kbIds });
	return data.data.items;
}
