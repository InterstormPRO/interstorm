import { queryOptions } from "@tanstack/react-query";

import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";

/**
 * The workspace-wide image generation provider (an OpenAI-compatible
 * /images/generations endpoint). One row for the whole instance: an
 * administrator fills it in once and every agent's generate_image tool uses
 * it. The key is represented by `api_key_set` only — the server never returns
 * it.
 */
export interface ImageProviderSettings {
	base_url: string;
	model: string;
	default_size: string;
	api_key_set: boolean;
	updated_at?: string;
	updated_by?: string | null;
}

/** `api_key: null` keeps the stored key, `""` clears it. */
export interface ImageProviderSettingsInput {
	base_url: string;
	model: string;
	default_size: string;
	api_key: string | null;
}

/**
 * Probe result. `ok: false` carries the provider's diagnostic, not an HTTP
 * failure, so the card can render it inline.
 */
export interface ImageProviderTestResult {
	ok: boolean;
	detail: string;
	latency_ms: number;
}

export const imageProviderSettingsQueryOptions = queryOptions({
	queryKey: ["admin", "image-provider"],
	queryFn: async (): Promise<ImageProviderSettings> => {
		const { data } = await apiClient.instance.get<
			SuccessEnvelope<ImageProviderSettings>
		>("/admin/settings/image-provider");
		return data.data;
	},
});

export async function updateImageProviderSettings(
	input: ImageProviderSettingsInput,
): Promise<ImageProviderSettings> {
	const { data } = await apiClient.instance.put<
		SuccessEnvelope<ImageProviderSettings>
	>("/admin/settings/image-provider", input);
	return data.data;
}

export async function testImageProviderSettings(
	input: ImageProviderSettingsInput,
): Promise<ImageProviderTestResult> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<ImageProviderTestResult>
	>("/admin/settings/image-provider/test", input);
	return data.data;
}
