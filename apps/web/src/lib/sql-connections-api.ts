import { queryOptions } from "@tanstack/react-query";

import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";

/** The dialects this build speaks. The order is the form's order. */
export type SqlEngine = "postgresql" | "mysql" | "sqlserver";

/** Only two modes exist: the build has no CA bundle, so it cannot promise
 * certificate verification — "require" encrypts without verifying. */
export type SqlTLSMode = "disable" | "require";

/**
 * One connection to an external database: workspace-wide when `project_id` is
 * null, owned by that project otherwise. The password is never part of it:
 * `has_password` tells the edit form whether a stored one exists, and only a
 * new value replaces it.
 */
export interface SqlConnection {
	id: string;
	/** The owning project; null means every project sees it. */
	project_id: string | null;
	name: string;
	engine: SqlEngine;
	host: string;
	port: number;
	database: string;
	username: string;
	has_password: boolean;
	tls_mode: SqlTLSMode;
	/** Always true: the agent tools are read-only, so the UI says so instead
	 * of offering a switch that could not be honoured. */
	read_only: boolean;
	created_at: string;
	updated_at: string;
}

/** The answer to "проверить подключение". A refused server is ok=false with
 * the driver's diagnostic, not an HTTP error. */
export interface SqlConnectionTestResult {
	ok: boolean;
	latency_ms: number;
	server_version: string;
	error?: string;
}

/** One agent → connection grant, carrying the name and engine so the agent
 * settings tab can draw its list without a second call. */
export interface SqlBinding {
	agent_id: string;
	connection_id: string;
	name: string;
	engine: SqlEngine;
	enabled: boolean;
	created_at: string;
}

/** An empty port takes the engine's default; an empty tls_mode means "disable". */
export interface CreateSqlConnectionInput {
	name: string;
	engine: SqlEngine;
	host: string;
	port?: number;
	database: string;
	username: string;
	/** Optional: a server that accepts password-less access needs none. */
	password?: string;
	tls_mode?: SqlTLSMode;
}

/** A partial update. Omit password to keep the stored one. */
export type UpdateSqlConnectionInput = Partial<CreateSqlConnectionInput>;

/** The engine's conventional port, shown as the form's placeholder. */
export const SQL_DEFAULT_PORTS: Record<SqlEngine, number> = {
	postgresql: 5432,
	mysql: 3306,
	sqlserver: 1433,
};

/** Limits mirrored from the API's domain so the form refuses early. */
export const SQL_NAME_MAX = 100;
export const SQL_HOST_MAX = 255;
export const SQL_DATABASE_MAX = 128;

// ── Connections ─────────────────────────────────────────────────────────────

/** The workspace list, or the project's combined workspace + own list. */
function connectionsBase(projectId?: string): string {
	return projectId
		? `/projects/${projectId}/sql-connections`
		: "/sql-connections";
}

export async function listSqlConnections(
	projectId?: string,
): Promise<SqlConnection[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: SqlConnection[] }>
	>(connectionsBase(projectId));
	return data.data.items;
}

export function sqlConnectionsQueryOptions(projectId?: string) {
	return queryOptions({
		queryKey: ["sql-connections", projectId ?? "workspace"],
		queryFn: () => listSqlConnections(projectId),
	});
}

export async function createSqlConnection(
	input: CreateSqlConnectionInput,
	projectId?: string,
): Promise<SqlConnection> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<SqlConnection>
	>(connectionsBase(projectId), input);
	return data.data;
}

export async function updateSqlConnection(
	connectionId: string,
	patch: UpdateSqlConnectionInput,
	projectId?: string,
): Promise<SqlConnection> {
	const { data } = await apiClient.instance.patch<
		SuccessEnvelope<SqlConnection>
	>(`${connectionsBase(projectId)}/${connectionId}`, patch);
	return data.data;
}

export async function deleteSqlConnection(
	connectionId: string,
	projectId?: string,
): Promise<void> {
	await apiClient.instance.delete(
		`${connectionsBase(projectId)}/${connectionId}`,
	);
}

/** Opens the connection and runs SELECT 1. A server that refuses answers
 * 200 with ok=false and its own message, so the page can show why. */
export async function testSqlConnection(
	connectionId: string,
	projectId?: string,
): Promise<SqlConnectionTestResult> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<SqlConnectionTestResult>
	>(`${connectionsBase(projectId)}/${connectionId}/test`);
	return data.data;
}

// ── Agent bindings ──────────────────────────────────────────────────────────
//
// A project agent's bindings go through the project-scoped route so the server
// can apply that project's agents:write; a global agent's through the
// workspace route, which lives under /admin (as every global-agent route
// does). A connection belongs to the workspace, not to the project the agent
// happens to live in.

function bindingsPath(agentId: string, projectId?: string): string {
	return projectId
		? `/projects/${projectId}/agents/${agentId}/sql-bindings`
		: `/admin/agents/${agentId}/sql-bindings`;
}

export async function listAgentSqlBindings(
	agentId: string,
	projectId?: string,
): Promise<SqlBinding[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: SqlBinding[] }>
	>(bindingsPath(agentId, projectId));
	return data.data.items;
}

export function agentSqlBindingsQueryOptions(
	agentId: string,
	projectId?: string,
) {
	return queryOptions({
		queryKey: ["agent-sql-bindings", projectId ?? "global", agentId],
		queryFn: () => listAgentSqlBindings(agentId, projectId),
	});
}

/** Replaces the agent's binding set: every listed connection is bound, every
 * other connection is unbound. Returns the resulting set. */
export async function setAgentSqlBindings(
	agentId: string,
	connectionIds: string[],
	projectId?: string,
): Promise<SqlBinding[]> {
	const { data } = await apiClient.instance.put<
		SuccessEnvelope<{ items: SqlBinding[] }>
	>(bindingsPath(agentId, projectId), { connection_ids: connectionIds });
	return data.data.items;
}
