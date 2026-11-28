import { queryOptions } from "@tanstack/react-query";

import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";

// ── Document automation: forms ───────────────────────────────────────────────

/** One field of a form: what the extractor looks for and how it is checked. */
export interface DocautoField {
	key: string;
	label?: string;
	type?: string;
	hint?: string;
	placeholder?: string;
	required?: boolean;
}

export type DocautoFormStatus = "draft" | "published";
export type DocautoOutputFormat = "docx" | "xlsx" | "json";

/** A form as the builder's block config and the form editor see it. */
export interface DocautoForm {
	id: string;
	name: string;
	description: string;
	output_format: DocautoOutputFormat;
	status: DocautoFormStatus;
	parent_form_id?: string | null;
	template_file_id?: string | null;
	fields: DocautoField[];
	created_by: string | null;
	created_at: string;
	updated_at: string;
}

export async function getDocautoForms(
	projectId: string,
): Promise<DocautoForm[]> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<DocautoForm[]>>(
		`/projects/${projectId}/docauto/forms`,
	);
	return data.data;
}

export const docautoFormsQueryOptions = (projectId: string) =>
	queryOptions({
		queryKey: ["projects", projectId, "docauto", "forms"],
		queryFn: () => getDocautoForms(projectId),
	});

// ── Superadmin automation block registry ─────────────────────────────────────

/** One built-in block and whether the builder still offers it. A block with
 * no stored row is reported enabled and unstamped. */
export interface AutomationBlock {
	type: string;
	enabled: boolean;
	updated_by?: string | null;
	updated_at?: string | null;
}

export async function getAutomationBlocks(): Promise<AutomationBlock[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<AutomationBlock[]>
	>("/admin/automation-blocks");
	return data.data;
}

export const automationBlocksQueryOptions = queryOptions({
	queryKey: ["admin", "automation-blocks"],
	queryFn: getAutomationBlocks,
});

export async function updateAutomationBlock(
	type: string,
	enabled: boolean,
): Promise<AutomationBlock> {
	const { data } = await apiClient.instance.put<
		SuccessEnvelope<AutomationBlock>
	>(`/admin/automation-blocks/${encodeURIComponent(type)}`, { enabled });
	return data.data;
}
