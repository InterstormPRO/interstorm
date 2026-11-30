import { queryOptions } from "@tanstack/react-query";

import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";

// ── Document automation: forms ───────────────────────────────────────────────

export type DocautoFieldType = "text" | "number" | "date" | "bool";

/**
 * One field of a form: what the parse block looks for and what the fill block
 * writes into the template.
 *
 * `mask` makes the field resolvable without a model: '#' is a digit, '@' a
 * Cyrillic letter, '&' a Latin letter, everything else is a literal, so
 * "@ ### @@ ###" both finds "А111АА777" in the text and rewrites it as
 * "А 111 АА 777". `search` is a regex of its own for values a mask cannot
 * express; its first capture group is the value.
 */
export interface DocautoField {
	key: string;
	label?: string;
	type?: DocautoFieldType;
	hint?: string;
	placeholder?: string;
	required?: boolean;
	mask?: string;
	search?: string;
}

export type DocautoRuleKind =
	| "required"
	| "regex"
	| "range"
	| "date"
	| "equals_field"
	| "in"
	| "sum"
	| "llm";

/** One check over the extracted values (see the Go domain's Rule). */
export interface DocautoRule {
	key?: string;
	field: string;
	kind: DocautoRuleKind;
	pattern?: string;
	min?: number | null;
	max?: number | null;
	other?: string;
	values?: string[];
	message?: string;
	prompt?: string;
	severity?: "blocking" | "warning";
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
	rules: DocautoRule[];
	created_by: string | null;
	created_at: string;
	updated_at: string;
}

/** One immutable published version. `missing_template_tokens` is set on the
 * publish response: the placeholders the template does not contain. */
export interface DocautoFormVersion {
	id: string;
	form_id: string;
	version: number;
	output_format: DocautoOutputFormat;
	template_file_id?: string | null;
	fields: DocautoField[];
	rules: DocautoRule[];
	published_at: string;
	missing_template_tokens?: string[];
}

export interface CreateDocautoFormInput {
	name: string;
	description: string;
	output_format: DocautoOutputFormat;
	parent_form_id?: string | null;
	fields: DocautoField[];
	rules: DocautoRule[];
}

/** A patch: omitted members stay untouched on the server. */
export interface UpdateDocautoFormInput {
	name?: string;
	description?: string;
	fields?: DocautoField[];
	rules?: DocautoRule[];
	clear_template?: boolean;
}

export async function getDocautoForms(
	projectId: string,
): Promise<DocautoForm[]> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<DocautoForm[]>>(
		`/projects/${projectId}/docauto/forms`,
	);
	return data.data;
}

export async function getDocautoForm(
	projectId: string,
	formId: string,
): Promise<DocautoForm> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<DocautoForm>>(
		`/projects/${projectId}/docauto/forms/${formId}`,
	);
	return data.data;
}

export const docautoFormsQueryOptions = (projectId: string) =>
	queryOptions({
		queryKey: ["projects", projectId, "docauto", "forms"],
		queryFn: () => getDocautoForms(projectId),
	});

/** A docx/xlsx form carries its template in the same multipart request — the
 * backend refuses to create one without it. */
function docautoFormBody(
	payload: unknown,
	template?: File | null,
): FormData | unknown {
	if (!template) return payload;
	const body = new FormData();
	body.append(
		"payload",
		new Blob([JSON.stringify(payload)], { type: "application/json" }),
	);
	body.append("template", template);
	return body;
}

export async function createDocautoForm(
	projectId: string,
	input: CreateDocautoFormInput,
	template?: File | null,
): Promise<DocautoForm> {
	const body = docautoFormBody(input, template);
	const { data } = await apiClient.instance.post<SuccessEnvelope<DocautoForm>>(
		`/projects/${projectId}/docauto/forms`,
		body,
		body instanceof FormData
			? { headers: { "Content-Type": "multipart/form-data" } }
			: undefined,
	);
	return data.data;
}

export async function updateDocautoForm(
	projectId: string,
	formId: string,
	input: UpdateDocautoFormInput,
	template?: File | null,
): Promise<DocautoForm> {
	const body = docautoFormBody(input, template);
	const { data } = await apiClient.instance.patch<SuccessEnvelope<DocautoForm>>(
		`/projects/${projectId}/docauto/forms/${formId}`,
		body,
		body instanceof FormData
			? { headers: { "Content-Type": "multipart/form-data" } }
			: undefined,
	);
	return data.data;
}

/** Freezes the draft as the next version, which is what blocks run. */
export async function publishDocautoForm(
	projectId: string,
	formId: string,
): Promise<DocautoFormVersion> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<DocautoFormVersion>
	>(`/projects/${projectId}/docauto/forms/${formId}/publish`);
	return data.data;
}

// ── Superadmin automation block registry ─────────────────────────────────────

/** One built-in block and whether the builder still offers it. A block with
 * no stored row is reported enabled and unstamped. */
export interface AutomationBlock {
	type: string;
	/** trigger / condition / action — empty for a stale stored switch. */
	kind?: string;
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
