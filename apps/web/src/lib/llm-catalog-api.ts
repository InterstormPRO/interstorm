import { queryOptions } from "@tanstack/react-query";

import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";

/** One provider in the superadmin catalog, including its immutable defaults. */
export interface LLMCatalogProvider {
	key: string;
	base_url: string;
	enabled: boolean;
	models: string[];
	default_models: string[];
}

export interface LLMCatalog {
	providers: LLMCatalogProvider[];
	updated_at: string;
	updated_by: string | null;
}

/** Complete replacement for the catalog overrides stored by the API. */
export interface UpdateLLMCatalogInput {
	disabled_providers: string[];
	model_overrides: Record<string, string[]>;
}

export async function getLLMCatalog(): Promise<LLMCatalog> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<LLMCatalog>>(
		"/admin/settings/llm-catalog",
	);
	return data.data;
}

export const llmCatalogQueryOptions = queryOptions({
	queryKey: ["admin", "settings", "llm-catalog"],
	queryFn: getLLMCatalog,
});

export async function updateLLMCatalog(
	input: UpdateLLMCatalogInput,
): Promise<LLMCatalog> {
	const { data } = await apiClient.instance.put<SuccessEnvelope<LLMCatalog>>(
		"/admin/settings/llm-catalog",
		input,
	);
	return data.data;
}
