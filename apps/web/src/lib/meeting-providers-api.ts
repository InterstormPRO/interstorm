import { queryOptions } from "@tanstack/react-query";

import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";

/**
 * The transcription (STT) block of the admin meetings settings. The key is
 * represented by `api_key_set` only — the server never returns it.
 */
export interface MeetingSTTSettings {
	base_url: string;
	model: string;
	language: string;
	api_key_set: boolean;
}

/** The protocol (LLM) block. */
export interface MeetingLLMSettings {
	base_url: string;
	model: string;
	api_key_set: boolean;
}

export interface MeetingProviderSettings {
	stt: MeetingSTTSettings;
	llm: MeetingLLMSettings;
	updated_at?: string;
	updated_by?: string | null;
}

/** `api_key: null` keeps the stored key, `""` clears it. */
export interface MeetingSTTSettingsInput {
	base_url: string;
	model: string;
	language: string;
	api_key: string | null;
}

export interface MeetingLLMSettingsInput {
	base_url: string;
	model: string;
	api_key: string | null;
}

/**
 * Probe result. `ok: false` carries the provider's diagnostic, not an HTTP
 * failure, so the card can render it inline.
 */
export interface MeetingProviderTestResult {
	ok: boolean;
	detail: string;
	latency_ms: number;
}

// The two blocks are saved separately, and so are their query keys: editing
// the protocol provider must never blank the transcription one.
export const meetingSTTSettingsQueryOptions = queryOptions({
	queryKey: ["admin", "meeting-providers", "stt"],
	queryFn: async (): Promise<MeetingSTTSettings> => {
		const { data } = await apiClient.instance.get<
			SuccessEnvelope<MeetingProviderSettings>
		>("/admin/settings/meetings");
		return data.data.stt;
	},
});

export const meetingLLMSettingsQueryOptions = queryOptions({
	queryKey: ["admin", "meeting-providers", "llm"],
	queryFn: async (): Promise<MeetingLLMSettings> => {
		const { data } = await apiClient.instance.get<
			SuccessEnvelope<MeetingProviderSettings>
		>("/admin/settings/meetings");
		return data.data.llm;
	},
});

export async function updateMeetingSTTSettings(
	input: MeetingSTTSettingsInput,
): Promise<MeetingSTTSettings> {
	const { data } = await apiClient.instance.put<
		SuccessEnvelope<MeetingProviderSettings>
	>("/admin/settings/meetings/stt", input);
	return data.data.stt;
}

export async function updateMeetingLLMSettings(
	input: MeetingLLMSettingsInput,
): Promise<MeetingLLMSettings> {
	const { data } = await apiClient.instance.put<
		SuccessEnvelope<MeetingProviderSettings>
	>("/admin/settings/meetings/llm", input);
	return data.data.llm;
}

export async function testMeetingSTTSettings(
	input: MeetingSTTSettingsInput,
): Promise<MeetingProviderTestResult> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<MeetingProviderTestResult>
	>("/admin/settings/meetings/stt/test", input);
	return data.data;
}

export async function testMeetingLLMSettings(
	input: MeetingLLMSettingsInput,
): Promise<MeetingProviderTestResult> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<MeetingProviderTestResult>
	>("/admin/settings/meetings/llm/test", input);
	return data.data;
}
