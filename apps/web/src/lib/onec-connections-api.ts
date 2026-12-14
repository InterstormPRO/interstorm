import { queryOptions } from "@tanstack/react-query";

import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";

/** The 1C configuration families the connector recognises. */
export type OnecEntityKind =
	| "catalog"
	| "document"
	| "information_register"
	| "accumulation_register"
	| "constant";

/**
 * One 1C publication opened through OData: workspace-wide when `project_id` is
 * null, owned by that project otherwise. The password is never part of it:
 * `has_password` tells the edit form whether a stored one exists, and only a
 * new value replaces it.
 */
export interface OnecConnection {
	id: string;
	/** The owning project; null means every project sees it. */
	project_id: string | null;
	name: string;
	/** The publication's OData base URL — the folder $metadata answers in. */
	url: string;
	/** The infobase/publication label; may be empty. */
	database: string;
	username: string;
	has_password: boolean;
	/** Always true: the connector only issues OData GET requests. */
	read_only: boolean;
	created_at: string;
	updated_at: string;
}

/**
 * The answer to "проверить подключение": how many entity sets the publication's
 * $metadata listed and a short sample of their names. An unreachable
 * publication is ok=false with the diagnostic, not an HTTP error.
 */
export interface OnecConnectionTestResult {
	ok: boolean;
	latency_ms: number;
	entity_count: number;
	entities: string[];
	error?: string;
}

/** One agent → publication grant, carrying the name so the agent settings
 * tab can draw its list without a second call. */
export interface OnecBinding {
	agent_id: string;
	connection_id: string;
	name: string;
	database: string;
	enabled: boolean;
	created_at: string;
}

/** The infobase label is optional — it never reaches 1C. */
export interface CreateOnecConnectionInput {
	name: string;
	url: string;
	database?: string;
	username: string;
	/** Optional: a publication that accepts anonymous access needs none. */
	password?: string;
}

/** A partial update. Omit password to keep the stored one. */
export type UpdateOnecConnectionInput = Partial<CreateOnecConnectionInput>;

/** Limits mirrored from the API's domain so the form refuses early. */
export const ONEC_NAME_MAX = 100;
export const ONEC_URL_MAX = 2048;
export const ONEC_DATABASE_MAX = 128;
export const ONEC_USERNAME_MAX = 128;

/** True for an http(s) URL with a host — what the API's own check accepts. */
export function isOnecURL(value: string): boolean {
	if (value.length === 0 || value.length > ONEC_URL_MAX) return false;
	try {
		const parsed = new URL(value);
		return (
			(parsed.protocol === "http:" || parsed.protocol === "https:") &&
			parsed.hostname.length > 0
		);
	} catch {
		return false;
	}
}

// ── Connections ─────────────────────────────────────────────────────────────

/** The workspace list, or the project's combined workspace + own list. */
function connectionsBase(projectId?: string): string {
	return projectId
		? `/projects/${projectId}/onec-connections`
		: "/onec-connections";
}

export async function listOnecConnections(
	projectId?: string,
): Promise<OnecConnection[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: OnecConnection[] }>
	>(connectionsBase(projectId));
	return data.data.items;
}

export function onecConnectionsQueryOptions(projectId?: string) {
	return queryOptions({
		queryKey: ["onec-connections", projectId ?? "workspace"],
		queryFn: () => listOnecConnections(projectId),
	});
}

export async function createOnecConnection(
	input: CreateOnecConnectionInput,
	projectId?: string,
): Promise<OnecConnection> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<OnecConnection>
	>(connectionsBase(projectId), input);
	return data.data;
}

export async function updateOnecConnection(
	connectionId: string,
	patch: UpdateOnecConnectionInput,
	projectId?: string,
): Promise<OnecConnection> {
	const { data } = await apiClient.instance.patch<
		SuccessEnvelope<OnecConnection>
	>(`${connectionsBase(projectId)}/${connectionId}`, patch);
	return data.data;
}

export async function deleteOnecConnection(
	connectionId: string,
	projectId?: string,
): Promise<void> {
	await apiClient.instance.delete(
		`${connectionsBase(projectId)}/${connectionId}`,
	);
}

/** Reads the publication's $metadata. A server that refuses answers 200 with
 * ok=false and its own message, so the page can show why. */
export async function testOnecConnection(
	connectionId: string,
	projectId?: string,
): Promise<OnecConnectionTestResult> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<OnecConnectionTestResult>
	>(`${connectionsBase(projectId)}/${connectionId}/test`);
	return {
		ok: data.data.ok,
		latency_ms: data.data.latency_ms,
		entity_count: data.data.entity_count,
		entities: data.data.entities ?? [],
		error: data.data.error,
	};
}

// ── Agent bindings ──────────────────────────────────────────────────────────
//
// Same split as the SQL connectors: a project agent's bindings go through the
// project route (that project's agents:write), a global agent's through the
// workspace route under /admin. The publication belongs to the workspace.

function bindingsPath(agentId: string, projectId?: string): string {
	return projectId
		? `/projects/${projectId}/agents/${agentId}/onec-bindings`
		: `/admin/agents/${agentId}/onec-bindings`;
}

export async function listAgentOnecBindings(
	agentId: string,
	projectId?: string,
): Promise<OnecBinding[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: OnecBinding[] }>
	>(bindingsPath(agentId, projectId));
	return data.data.items;
}

export function agentOnecBindingsQueryOptions(
	agentId: string,
	projectId?: string,
) {
	return queryOptions({
		queryKey: ["agent-onec-bindings", projectId ?? "global", agentId],
		queryFn: () => listAgentOnecBindings(agentId, projectId),
	});
}

/** Replaces the agent's binding set: every listed publication is bound, every
 * other one is unbound. Returns the resulting set. */
export async function setAgentOnecBindings(
	agentId: string,
	connectionIds: string[],
	projectId?: string,
): Promise<OnecBinding[]> {
	const { data } = await apiClient.instance.put<
		SuccessEnvelope<{ items: OnecBinding[] }>
	>(bindingsPath(agentId, projectId), { connection_ids: connectionIds });
	return data.data.items;
}
