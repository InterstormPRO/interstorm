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
	/** Where the field lands in a JSON template ("invoice.number"). */
	path?: string;
	/** How to find a value that has no pattern of its own, by its label. */
	anchor?: DocautoFieldAnchor;
	/** The repeating group this field's value repeats in. */
	repeat?: string;
}

export type DocautoAnchorDirection = "right" | "below";

/**
 * Anchor metadata: the label printed next to a value, the side the value sits
 * on and how far away it may be. Written by the markup editor; resolving a
 * field through it is the parse block's job.
 */
export interface DocautoFieldAnchor {
	label: string;
	direction?: DocautoAnchorDirection;
	max_distance?: number;
	page?: number;
}

/**
 * A repeating group: one array of the output. In docx/xlsx it is the template
 * row the group's fields sit in; in JSON it is the array at `json_path`.
 */
export interface DocautoRepeat {
	name: string;
	label?: string;
	json_path?: string;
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
	/** The marked-up template the filler writes into. */
	template_file_id?: string | null;
	/** The file exactly as the user uploaded it: "reset markup" restores it. */
	source_file_id?: string | null;
	fields: DocautoField[];
	repeats: DocautoRepeat[];
	rules: DocautoRule[];
	/** The fill percentage that lets a document through (plan item, queue 2). */
	coverage_threshold: number;
	/** A json form's uploaded structure: key order, nesting and arrays. */
	json_template?: unknown;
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
	repeats?: DocautoRepeat[];
	rules: DocautoRule[];
	coverage_threshold?: number;
	json_template?: unknown;
}

/** A patch: omitted members stay untouched on the server. */
export interface UpdateDocautoFormInput {
	name?: string;
	description?: string;
	fields?: DocautoField[];
	repeats?: DocautoRepeat[];
	rules?: DocautoRule[];
	coverage_threshold?: number;
	json_template?: unknown;
	clear_json_template?: boolean;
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

export const docautoFormQueryOptions = (projectId: string, formId: string) =>
	queryOptions({
		queryKey: ["projects", projectId, "docauto", "forms", formId],
		queryFn: () => getDocautoForm(projectId, formId),
	});

/** A docx/xlsx form carries its template in the same multipart request — the
 * backend refuses to create one without it. The payload goes in as a plain
 * field rather than a Blob: a nameless Blob is serialized with
 * filename="blob", which makes the server read that part as a file and the
 * form never sees its own JSON. */
export function docautoFormBody(
	payload: unknown,
	template?: File | null,
): FormData | unknown {
	if (!template) return payload;
	const body = new FormData();
	body.append("payload", JSON.stringify(payload));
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

// ── Visual markup (Studio) ───────────────────────────────────────────────────
//
// The Studio reads a template as blocks and writes a field's placeholder into
// the block the user selected. Every edit returns the whole form, so the editor
// never has to guess what the server did.

/**
 * A block's box in PDF points, origin at the page's bottom-left — the text
 * layer's own coordinates. The canvas flips it against the page height pdf.js
 * measured.
 */
export interface DocautoMarkupRect {
	x: number;
	y: number;
	w: number;
	h: number;
}

/**
 * One addressable piece of a template. `id` is what the editor sends back:
 * "p:12" or "tbl:3/r:2/c:1/p:0" for docx, "Sheet1!B7" for xlsx. A block without
 * a rect could not be placed on the rendered page and is shown in the structure
 * tree instead.
 */
export interface DocautoMarkupBlock {
	id: string;
	kind: string;
	text: string;
	table?: string;
	row?: string;
	row_index?: number;
	sheet?: string;
	cell?: string;
	/** The repeating group whose markers this block's row carries. */
	repeat?: string;
	/** Placeholders already written into the block, repeat markers included. */
	tokens?: string[];
	page?: number;
	rect?: DocautoMarkupRect;
}

/** The editor's whole view of one template. */
export interface DocautoMarkupMap {
	output_format: DocautoOutputFormat;
	blocks: DocautoMarkupBlock[];
	fields: DocautoField[];
	repeats: DocautoRepeat[];
	/** A rendered PDF exists at the preview route; the canvas can draw it. */
	preview: boolean;
	/** The blocks carry rects, i.e. text was matched against the PDF layer. */
	aligned: boolean;
}

/** Writes a field's placeholder over a text selection of one block. */
export interface DocautoMarkFieldInput {
	field_key: string;
	block_id: string;
	/** Rune offset into the block's text — what the browser's selection gives. */
	offset: number;
	/** Runes to replace; 0 inserts at the caret. */
	length: number;
}

export async function getDocautoMarkup(
	projectId: string,
	formId: string,
): Promise<DocautoMarkupMap> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<DocautoMarkupMap>
	>(`/projects/${projectId}/docauto/forms/${formId}/markup`);
	return data.data;
}

export const docautoMarkupQueryOptions = (projectId: string, formId: string) =>
	queryOptions({
		queryKey: ["projects", projectId, "docauto", "forms", formId, "markup"],
		queryFn: () => getDocautoMarkup(projectId, formId),
	});

/** The rendered template, for pdf.js to draw. */
export async function getDocautoMarkupPreview(
	projectId: string,
	formId: string,
): Promise<ArrayBuffer> {
	const { data } = await apiClient.instance.get<ArrayBuffer>(
		`/projects/${projectId}/docauto/forms/${formId}/markup/preview`,
		{ responseType: "arraybuffer" },
	);
	return data;
}

/** Places, or moves, a field's placeholder. Returns the updated form. */
export async function markDocautoField(
	projectId: string,
	formId: string,
	input: DocautoMarkFieldInput,
): Promise<DocautoForm> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<DocautoForm>>(
		`/projects/${projectId}/docauto/forms/${formId}/markup/token`,
		input,
	);
	return data.data;
}

/** Removes a field's placeholder from the template. */
export async function unmarkDocautoField(
	projectId: string,
	formId: string,
	fieldKey: string,
): Promise<DocautoForm> {
	const { data } = await apiClient.instance.delete<
		SuccessEnvelope<DocautoForm>
	>(`/projects/${projectId}/docauto/forms/${formId}/markup/token`, {
		params: { field_key: fieldKey },
	});
	return data.data;
}

/** Moves a field's placeholder to a new block without a separate delete. */
export async function rebindDocautoField(
	projectId: string,
	formId: string,
	input: DocautoMarkFieldInput,
): Promise<DocautoForm> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<DocautoForm>>(
		`/projects/${projectId}/docauto/forms/${formId}/markup/rebind`,
		input,
	);
	return data.data;
}

/**
 * Marks a template row as a repeating group. The group is created in the draft
 * when it does not exist yet, so this is one request.
 */
export async function markDocautoRepeat(
	projectId: string,
	formId: string,
	group: string,
	blockId: string,
): Promise<DocautoForm> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<DocautoForm>>(
		`/projects/${projectId}/docauto/forms/${formId}/markup/repeat`,
		{ group, block_id: blockId },
	);
	return data.data;
}

/** Drops a group's repeat markers; the group itself stays in the draft. */
export async function unmarkDocautoRepeat(
	projectId: string,
	formId: string,
	group: string,
): Promise<DocautoForm> {
	const { data } = await apiClient.instance.delete<
		SuccessEnvelope<DocautoForm>
	>(`/projects/${projectId}/docauto/forms/${formId}/markup/repeat`, {
		params: { group },
	});
	return data.data;
}

/** Points a json form's field at a path of its JSON template. */
export async function bindDocautoFieldPath(
	projectId: string,
	formId: string,
	fieldKey: string,
	path: string,
): Promise<DocautoForm> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<DocautoForm>>(
		`/projects/${projectId}/docauto/forms/${formId}/markup/json`,
		{ field_key: fieldKey, path },
	);
	return data.data;
}

/** Puts the template back to the bytes the user uploaded. */
export async function resetDocautoMarkup(
	projectId: string,
	formId: string,
): Promise<DocautoForm> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<DocautoForm>>(
		`/projects/${projectId}/docauto/forms/${formId}/markup/reset`,
	);
	return data.data;
}

/** Which rule found the place. The UI translates these; they are wire values. */
export type DocautoMarkupReason =
	| "mask"
	| "blank"
	| "label"
	| "column"
	| "shape"
	| "path";

/** One field the system found a place for in the template. `offset` and
 * `length` are rune positions in the block's text, exactly like a selection
 * the user made by hand, so applying one is the ordinary mark. */
export interface DocautoMarkupSuggestion {
	field_key: string;
	block_id?: string;
	/** Set instead of block_id for a json form: the field is bound to a path. */
	path?: string;
	offset: number;
	length: number;
	/** The template text the guess points at — what makes it checkable. */
	snippet?: string;
	reason: DocautoMarkupReason;
	confidence: number;
	/** The group the field belongs to, and the row that has to become it. */
	repeat?: string;
	repeat_row?: string;
}

/** The preview of an automatic markup: found, already marked, left over. */
export interface DocautoMarkupSuggestions {
	suggestions: DocautoMarkupSuggestion[];
	placed: string[];
	unresolved: string[];
}

/** Asks the server what it can work out by itself. Writes nothing. */
export async function suggestDocautoMarkup(
	projectId: string,
	formId: string,
): Promise<DocautoMarkupSuggestions> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<DocautoMarkupSuggestions>
	>(`/projects/${projectId}/docauto/forms/${formId}/markup/suggest`, {});
	return data.data;
}

/** Writes the accepted guesses into the template in one pass. An empty list
 * accepts everything the server still finds. */
export async function applyDocautoMarkupSuggestions(
	projectId: string,
	formId: string,
	fieldKeys: string[],
): Promise<DocautoForm> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<DocautoForm>>(
		`/projects/${projectId}/docauto/forms/${formId}/markup/suggest/apply`,
		{ field_keys: fieldKeys },
	);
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

// —— Superadmin document-block providers ——————————————————————————————————————

/**
 * Where the parse block gets its extraction model. `own` is the block's own
 * endpoint, `meetings` reuses the protocol provider from the meetings settings,
 * and `env` keeps the deployment on its DOCAUTO_LLM_* variables — which is also
 * what a never-edited installation reports, so nothing changes until someone
 * says so here.
 */
export type DocautoExtractSource = "env" | "meetings" | "own";

/**
 * Where a reading tier gets its endpoint. `off` is a decision rather than an empty
 * field: the tier leaves the chain, and a run that needed it says so instead of
 * quietly spending on the next one.
 */
export type DocautoTierSource = "env" | "own" | "off";

/** A vision tier has one more choice: read through the extraction provider's
 * endpoint, with a model name of its own. */
export type DocautoVisionSource = DocautoTierSource | "extraction";

/** Whether the chosen source is usable. `incomplete` means it was picked on this
 * page and is missing something; `off` means it was declined here. */
export type DocautoTierState = "ready" | "off" | "incomplete";

/** The tiers the row reports. `digital` is not a provider: a file that carries its
 * own text needs nothing switched on. */
export type DocautoRecognitionTierName =
	| "doc_worker"
	| "ocr"
	| "vision"
	| "digital";

/** The tiers a probe button can press — everything above except `digital`. */
export type DocautoRecognitionProbe = Exclude<
	DocautoRecognitionTierName,
	"digital"
>;

/**
 * One recognition tier's resolved state — what the next run will do, not what the
 * form holds. `source` is the administrator's choice, `state` says whether that
 * choice is usable, and the two are reported apart on purpose: `own` with an empty
 * URL was chosen and does not work, which is a different sentence than `off`.
 *
 * `note` names the environment variables behind an `env` tier. It is technical
 * text, not prose, so the page renders it as-is and localises around it.
 */
export interface DocautoRecognitionTier {
	name: DocautoRecognitionTierName;
	source: string;
	state: DocautoTierState;
	configured: boolean;
	note?: string;
}

/** What the row stores for the worker tier. `token_set` is all the client learns
 * about the secret; the container's address is not a secret on its own. */
export interface DocautoWorkerTierSettings {
	source: DocautoTierSource;
	url: string;
	token_set: boolean;
	timeout_seconds: number;
}

export interface DocautoOCRTierSettings {
	source: DocautoTierSource;
	endpoint: string;
	api_key_set: boolean;
	folder_id: string;
	model: string;
	timeout_seconds: number;
}

export interface DocautoVisionTierSettings {
	source: DocautoVisionSource;
	/** Empty for `extraction`, which borrows the extraction provider's URL and key
	 * and differs only in the model name. */
	base_url: string;
	api_key_set: boolean;
	model: string;
	timeout_seconds: number;
}

/** The quality gate. Each number is also the switch for its own check: 0 was typed
 * on purpose by someone who wants that gate off, so it never refuses a scan. */
export interface DocautoEscalationSettings {
	min_avg_confidence: number;
	max_low_confidence_share: number;
	min_word_count: number;
}

export interface DocautoRecognitionSettings {
	/** Resolved states, the picture a run acts on. */
	tiers: DocautoRecognitionTier[];
	worker: DocautoWorkerTierSettings;
	ocr: DocautoOCRTierSettings;
	vision: DocautoVisionTierSettings;
	escalation: DocautoEscalationSettings;
}

/** The stored provider row: both layers. No secret is ever returned — each section
 * carries a `*_set` flag instead, which is what makes "leave the key alone" (omit
 * the field) and "erase it" (send "") distinguishable on the way back in. */
export interface DocautoProviderSettings {
	extract_source: DocautoExtractSource;
	extract_base_url: string;
	extract_model: string;
	has_api_key: boolean;
	extract_timeout_seconds: number;
	recognition: DocautoRecognitionSettings;
	updated_at?: string;
	updated_by?: string | null;
}

/**
 * One tier's writable fields. A secret follows the extraction rule — `null` keeps
 * the stored one, `""` clears it. A timeout left out keeps the stored number;
 * carrying 0 is an answer, not a blank: it means "fall back to the environment".
 */
export interface DocautoWorkerTierInput {
	source: DocautoTierSource;
	url?: string;
	token?: string | null;
	timeout_seconds?: number | null;
}

export interface DocautoOCRTierInput {
	source: DocautoTierSource;
	endpoint?: string;
	api_key?: string | null;
	folder_id?: string;
	model?: string;
	timeout_seconds?: number | null;
}

export interface DocautoVisionTierInput {
	source: DocautoVisionSource;
	base_url?: string;
	api_key?: string | null;
	model?: string;
	timeout_seconds?: number | null;
}

export interface DocautoEscalationInput {
	min_avg_confidence?: number | null;
	max_low_confidence_share?: number | null;
	min_word_count?: number | null;
}

export interface DocautoRecognitionInput {
	worker: DocautoWorkerTierInput;
	ocr: DocautoOCRTierInput;
	vision: DocautoVisionTierInput;
	escalation: DocautoEscalationInput;
}

/** One PUT writes the whole row, so both layers travel together. */
export interface DocautoProviderSettingsInput {
	extract_source: DocautoExtractSource;
	extract_base_url: string;
	extract_model: string;
	api_key: string | null;
	extract_timeout_seconds?: number | null;
	recognition: DocautoRecognitionInput;
}

/** Probe result: `ok: false` carries the provider's own diagnostic rather than
 * an HTTP failure, so the card shows it inline. */
export interface DocautoProviderTestResult {
	ok: boolean;
	detail: string;
	latency_ms: number;
}

export const docautoProviderSettingsQueryOptions = queryOptions({
	queryKey: ["admin", "docauto-providers"],
	queryFn: async (): Promise<DocautoProviderSettings> => {
		const { data } = await apiClient.instance.get<
			SuccessEnvelope<DocautoProviderSettings>
		>("/admin/settings/docauto-providers");
		return data.data;
	},
});

export async function updateDocautoProviderSettings(
	input: DocautoProviderSettingsInput,
): Promise<DocautoProviderSettings> {
	const { data } = await apiClient.instance.put<
		SuccessEnvelope<DocautoProviderSettings>
	>("/admin/settings/docauto-providers", input);
	return data.data;
}

export async function testDocautoProviderSettings(
	input: DocautoProviderSettingsInput,
): Promise<DocautoProviderTestResult> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<DocautoProviderTestResult>
	>("/admin/settings/docauto-providers/test", input);
	return data.data;
}

/**
 * Probes one reading tier about the values on the screen rather than the saved row,
 * because "Test" is pressed while typing. The server answers the worker's health
 * endpoint or feeds the two paid tiers an image it drew itself, so no button on this
 * page can put a real document in front of an endpoint somebody just typed in.
 */
export async function testDocautoRecognition(
	tier: DocautoRecognitionProbe,
	input: DocautoProviderSettingsInput,
): Promise<DocautoProviderTestResult> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<DocautoProviderTestResult>
	>("/admin/settings/docauto-providers/recognition-test", {
		tier,
		...input,
	});
	return data.data;
}
