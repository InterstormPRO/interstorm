import { queryOptions } from "@tanstack/react-query";

import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";

// ── Superadmin web-search settings ──────────────────────────────────────────
//
// Which engine the agents' web tools ask. One row for the whole deployment: the
// provider decides where every query every agent types is sent, so the form and
// its live probe both run under settings.llm:write (the same privilege as the LLM
// catalog and the document-automation provider), and an agent can never choose an
// engine or an address of its own.
//
// Mirrors services/api's dto.WebSearchSettingsResponse /
// UpdateWebSearchSettingsRequest.

/** The closed list the server accepts. A new engine is a backend change. */
export type WebSearchProvider = "ddg" | "searxng" | "yandex";

/**
 * What a provider needs to be usable: nothing, the address of your own instance,
 * or an API key. The form renders its fields from this rather than from a
 * per-provider branch that would drift from the server's own validator.
 */
export interface WebSearchProviderInfo {
	name: WebSearchProvider;
	/** The server's own vocabulary: none | base_url | api_key. */
	requires: "none" | "base_url" | "api_key";
	/** Whether the provider takes a locale/language of its own. */
	needs_locales: boolean;
	/** Paid per query, so the form says so before an administrator sends traffic. */
	paid: boolean;
}

/** Budgets fixed in code, echoed so the UI states them instead of inventing them. */
export interface WebSearchLimits {
	default_results: number;
	max_results: number;
	max_fetch_top: number;
	max_page_runes: number;
	cache_ttl_seconds: number;
}

/**
 * The effective row — the stored values with the environment's filled in under
 * them, which is what a search will actually do. The key is write-only:
 * `has_api_key` is all the client ever learns about it.
 */
export interface WebSearchSettings {
	enabled: boolean;
	provider: WebSearchProvider;
	providers: WebSearchProviderInfo[];
	ddg_locale: string;
	searxng_base_url: string;
	searxng_languages: string;
	yandex_index: string;
	yandex_folder_id: string;
	has_api_key: boolean;
	search_per_minute: number;
	fetch_per_minute: number;
	save_per_day: number;
	fallback_to_ddg: boolean;
	limits: WebSearchLimits;
	updated_at?: string;
	updated_by?: string | null;
}

/**
 * The whole form. `api_key` follows the product-wide convention: omitted keeps the
 * stored key, `""` clears it, anything else replaces it (sealed, and refused when
 * the instance has no ENCRYPTION_KEY).
 */
export interface WebSearchSettingsInput {
	enabled: boolean;
	provider: WebSearchProvider;
	ddg_locale: string;
	searxng_base_url: string;
	searxng_languages: string;
	yandex_index: string;
	yandex_folder_id: string;
	api_key: string | null;
	search_per_minute: number;
	fetch_per_minute: number;
	save_per_day: number;
	fallback_to_ddg: boolean;
}

/**
 * Probe result: the engine is really asked, with the form's unsaved values.
 * `ok: false` carries the engine's own answer rather than an HTTP failure, so the
 * card shows it inline next to the field that caused it.
 */
export interface WebSearchTestResult {
	ok: boolean;
	status: string;
	detail: string;
	latency_ms: number;
}

export const webSearchSettingsQueryOptions = queryOptions({
	queryKey: ["admin", "web-search"],
	queryFn: async (): Promise<WebSearchSettings> => {
		const { data } = await apiClient.instance.get<
			SuccessEnvelope<WebSearchSettings>
		>("/admin/settings/web-search");
		return data.data;
	},
});

export async function updateWebSearchSettings(
	input: WebSearchSettingsInput,
): Promise<WebSearchSettings> {
	const { data } = await apiClient.instance.put<
		SuccessEnvelope<WebSearchSettings>
	>("/admin/settings/web-search", input);
	return data.data;
}

export async function testWebSearchSettings(
	input: WebSearchSettingsInput,
): Promise<WebSearchTestResult> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<WebSearchTestResult>
	>("/admin/settings/web-search/test", input);
	return data.data;
}

/** Turns a loaded row into a form value, with the key left empty (keep). */
export function webSearchSettingsToInput(
	settings: WebSearchSettings,
): WebSearchSettingsInput {
	return {
		enabled: settings.enabled,
		provider: settings.provider,
		ddg_locale: settings.ddg_locale ?? "",
		searxng_base_url: settings.searxng_base_url ?? "",
		searxng_languages: settings.searxng_languages ?? "",
		yandex_index: settings.yandex_index ?? "ru",
		yandex_folder_id: settings.yandex_folder_id ?? "",
		api_key: null,
		search_per_minute: settings.search_per_minute ?? 12,
		fetch_per_minute: settings.fetch_per_minute ?? 12,
		save_per_day: settings.save_per_day ?? 20,
		fallback_to_ddg: settings.fallback_to_ddg ?? false,
	};
}
