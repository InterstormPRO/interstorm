import { queryOptions } from "@tanstack/react-query";

import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";

/** One model of the compiled-in embedding catalog. */
export interface EmbeddingModel {
	id: string;
	label: string;
	dimension: number;
}

/** One provider of the catalog, with the models it can serve. */
export interface EmbeddingProvider {
	id: string;
	label: string;
	base_url_required: boolean;
	api_key_required: boolean;
	default_base_url?: string;
	models: EmbeddingModel[];
}

/** The instance's active embedding configuration. The API key is represented
 * by `api_key_set` only — the server never returns it. */
export interface EmbeddingSettings {
	provider: string;
	base_url: string;
	model: string;
	dimension: number;
	api_key_set: boolean;
	updated_at: string;
	providers: EmbeddingProvider[];
	catalog_version: string;
}

/** Update body. `api_key: null` keeps the stored key, `""` clears it. */
export interface EmbeddingSettingsInput {
	provider: string;
	base_url: string;
	model: string;
	api_key: string | null;
}

/** Test body: every field is optional and falls back to the stored value, so
 * a half-edited form can be probed before saving. */
export interface EmbeddingTestInput {
	provider?: string;
	base_url?: string;
	model?: string;
	api_key?: string | null;
}

/** Probe result. `ok: false` carries a diagnostic, not an HTTP failure. */
export interface EmbeddingTestResult {
	ok: boolean;
	error?: string;
	provider?: string;
	model?: string;
	dimension?: number;
	expected_dimension?: number;
	latency_ms?: number;
	preview?: number[];
}

export async function getEmbeddingSettings(): Promise<EmbeddingSettings> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<EmbeddingSettings>
	>("/admin/settings/embedding");
	return data.data;
}

export const embeddingSettingsQueryOptions = queryOptions({
	queryKey: ["admin", "embedding-settings"],
	queryFn: getEmbeddingSettings,
});

export async function updateEmbeddingSettings(
	input: EmbeddingSettingsInput,
): Promise<EmbeddingSettings> {
	const { data } = await apiClient.instance.put<
		SuccessEnvelope<EmbeddingSettings>
	>("/admin/settings/embedding", input);
	return data.data;
}

export async function testEmbeddingSettings(
	input: EmbeddingTestInput,
): Promise<EmbeddingTestResult> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<EmbeddingTestResult>
	>("/admin/settings/embedding/test", input);
	return data.data;
}
