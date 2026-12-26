import { queryOptions } from "@tanstack/react-query";
import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";

/** The stored feedback SMTP form. The password is represented by
 * `password_set` only — the server never returns it. */
export interface FeedbackSettings {
	smtp_host: string;
	smtp_port: number;
	smtp_username: string;
	password_set: boolean;
	from_address: string;
	from_name: string;
	to_addresses: string[];
	updated_at: string;
}

/** Update body. `password: null` keeps the stored one, `""` clears it. */
export interface FeedbackSettingsInput {
	smtp_host: string;
	smtp_port: number;
	smtp_username: string;
	password: string | null;
	from_address: string;
	from_name: string;
	to_addresses: string[];
}

/** Test-letter outcome. `ok: false` carries a diagnostic, not an HTTP failure. */
export interface FeedbackTestResult {
	ok: boolean;
	detail: string;
	latency_ms: number;
}

export async function getFeedbackSettings(): Promise<FeedbackSettings> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<FeedbackSettings>
	>("/admin/settings/feedback");
	return data.data;
}

export const feedbackSettingsQueryOptions = queryOptions({
	queryKey: ["admin", "settings", "feedback"],
	queryFn: getFeedbackSettings,
});

export async function updateFeedbackSettings(
	input: FeedbackSettingsInput,
): Promise<FeedbackSettings> {
	const { data } = await apiClient.instance.put<
		SuccessEnvelope<FeedbackSettings>
	>("/admin/settings/feedback", input);
	return data.data;
}

export async function testFeedbackSettings(
	input: FeedbackSettingsInput,
): Promise<FeedbackTestResult> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<FeedbackTestResult>
	>("/admin/settings/feedback/test", input);
	return data.data;
}
