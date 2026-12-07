import { queryOptions } from "@tanstack/react-query";

import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";

/**
 * One named secret an outbound block references instead of embedding.
 *
 * There is no field carrying the value: the API never returns it, so the edit
 * form can only replace it. `reference` is the exact string a node config
 * stores, which is why the UI hands that back rather than assembling
 * `secret:${id}` itself.
 */
export interface HttpSecret {
	id: string;
	/** The owning project; null means every project may use it. */
	project_id: string | null;
	name: string;
	reference: string;
	created_at: string;
	updated_at: string;
}

/** A new secret. The value is written once and can never be read back. */
export interface CreateHttpSecretInput {
	name: string;
	value: string;
}

/** A partial update: an omitted name keeps the label, an omitted value keeps
 * the stored secret — so renaming a row never needs the token again. */
export interface UpdateHttpSecretInput {
	name?: string;
	value?: string;
}

/** Limits mirrored from the API's domain so the form refuses early. */
export const SECRET_NAME_MAX = 100;
export const SECRET_VALUE_MAX = 4096;

/** The prefix a config string carries when it points at a secret row. */
export const SECRET_REF_PREFIX = "secret:";

/** True when a config string points at a secret row instead of holding a value.
 * Trimmed, because the API trims before it checks. */
export function isSecretRef(value: string): boolean {
	return value.trim().startsWith(SECRET_REF_PREFIX);
}

/** The prefix plus a row id — the shape `reference` holds. */
export function secretRef(id: string): string {
	return SECRET_REF_PREFIX + id;
}

// ── Secrets ─────────────────────────────────────────────────────────────────

/** The workspace list, or the project's combined workspace + own list. */
function secretsBase(projectId?: string): string {
	return projectId ? `/projects/${projectId}/http-secrets` : "/http-secrets";
}

export async function listHttpSecrets(
	projectId?: string,
): Promise<HttpSecret[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: HttpSecret[] }>
	>(secretsBase(projectId));
	return data.data.items;
}

export function httpSecretsQueryOptions(projectId?: string) {
	return queryOptions({
		queryKey: ["http-secrets", projectId ?? "workspace"],
		queryFn: () => listHttpSecrets(projectId),
	});
}

export async function createHttpSecret(
	input: CreateHttpSecretInput,
	projectId?: string,
): Promise<HttpSecret> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<HttpSecret>>(
		secretsBase(projectId),
		input,
	);
	return data.data;
}

export async function updateHttpSecret(
	secretId: string,
	patch: UpdateHttpSecretInput,
	projectId?: string,
): Promise<HttpSecret> {
	const { data } = await apiClient.instance.patch<SuccessEnvelope<HttpSecret>>(
		`${secretsBase(projectId)}/${secretId}`,
		patch,
	);
	return data.data;
}

export async function deleteHttpSecret(
	secretId: string,
	projectId?: string,
): Promise<void> {
	await apiClient.instance.delete(`${secretsBase(projectId)}/${secretId}`);
}
