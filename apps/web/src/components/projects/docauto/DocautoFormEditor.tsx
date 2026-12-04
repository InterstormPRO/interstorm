import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { FileUp, Plus, ScanLine, Trash2 } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
	Select,
	SelectContent,
	SelectItem,
	SelectTrigger,
	SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import {
	createDocautoForm,
	type DocautoField,
	type DocautoFieldType,
	type DocautoForm,
	type DocautoFormVersion,
	type DocautoOutputFormat,
	type DocautoRule,
	type DocautoRuleKind,
	docautoFormsQueryOptions,
	publishDocautoForm,
	type UpdateDocautoFormInput,
	updateDocautoForm,
} from "@/lib/docauto-api";
import {
	type FieldDraft,
	fieldPayload,
	fieldRowProblem,
	formReadiness,
	isKeyedField,
} from "@/lib/docauto-form-rows";

const FIELD_TYPES: DocautoFieldType[] = ["text", "number", "date", "bool"];
const RULE_KINDS: DocautoRuleKind[] = [
	"required",
	"regex",
	"range",
	"date",
	"equals_field",
	"in",
	"sum",
	"llm",
];

/** A row keeps a local key so React state follows it while rows move. */
type RuleDraft = DocautoRule & { rowKey: string };

function newField(): FieldDraft {
	return {
		rowKey: crypto.randomUUID(),
		key: "",
		label: "",
		type: "text",
		required: true,
	};
}

function newRule(field: string): RuleDraft {
	return { rowKey: crypto.randomUUID(), field, kind: "required" };
}

function toFieldDrafts(fields: DocautoField[]): FieldDraft[] {
	return fields.map((field) => ({ ...field, rowKey: crypto.randomUUID() }));
}

function toRuleDrafts(rules: DocautoRule[]): RuleDraft[] {
	return rules.map((rule) => ({ ...rule, rowKey: crypto.randomUUID() }));
}

function rulePayload(rows: RuleDraft[]): DocautoRule[] {
	return rows.map(({ rowKey: _rowKey, ...rule }) => ({
		...rule,
		message: rule.message?.trim() || undefined,
		pattern: rule.pattern?.trim() || undefined,
		prompt: rule.prompt?.trim() || undefined,
		other: rule.other?.trim() || undefined,
		values: rule.values?.filter((value) => value.trim() !== ""),
	}));
}

/**
 * jsonTemplatePayload carries a json form's structure in a patch only when there
 * is something to say: a document picked in this session, or an explicit clear.
 * Omitting both keeps the stored structure untouched.
 */
function jsonTemplatePayload(
	format: DocautoOutputFormat,
	template: unknown | null,
	clear: boolean,
): Pick<UpdateDocautoFormInput, "json_template" | "clear_json_template"> {
	if (format !== "json") return {};
	if (clear) return { clear_json_template: true };
	if (template === null) return {};
	return { json_template: template };
}

/**
 * The form editor: the template a scan is filled into, the fields the parse
 * block pulls out of it, the masks that make a field resolvable without a
 * model, and the rules a filled document must satisfy before it is accepted.
 *
 * The draft can be saved and edited freely; blocks only ever run a published
 * version, so publishing is what actually makes the changes live.
 */
export function DocautoFormEditor({
	projectId,
	form,
	open,
	onOpenChange,
}: {
	projectId: string;
	form: DocautoForm | null;
	open: boolean;
	onOpenChange: (open: boolean) => void;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const navigate = useNavigate();

	const [formId, setFormId] = useState<string | null>(form?.id ?? null);
	const [name, setName] = useState(form?.name ?? "");
	const [description, setDescription] = useState(form?.description ?? "");
	const [format, setFormat] = useState<DocautoOutputFormat>(
		form?.output_format ?? "docx",
	);
	const [fields, setFields] = useState<FieldDraft[]>(
		form ? toFieldDrafts(form.fields) : [newField()],
	);
	const [rules, setRules] = useState<RuleDraft[]>(
		toRuleDrafts(form?.rules ?? []),
	);
	const [template, setTemplate] = useState<File | null>(null);
	const [templateName, setTemplateName] = useState<string | null>(
		form?.template_file_id
			? t("settings.docauto.editor.templateCurrent")
			: null,
	);
	// A json form's template is a structure, not a file: the uploaded document is
	// kept as is so the output repeats its key order, nesting and arrays.
	const [jsonTemplate, setJsonTemplate] = useState<unknown | null>(
		form?.json_template ?? null,
	);
	const [jsonTemplateName, setJsonTemplateName] = useState<string | null>(null);
	const [clearJsonTemplate, setClearJsonTemplate] = useState(false);
	const [published, setPublished] = useState<DocautoFormVersion | null>(null);
	const [error, setError] = useState<string | null>(null);

	const needsTemplate = format !== "json";
	const hasTemplate = template !== null || templateName !== null;
	/*
	 * A row only becomes a field once it carries a key the server will take, so
	 * the scaffold row a new draft starts with neither counts toward the form nor
	 * blocks the save — but a row the author filled in without a key does, and
	 * says why right on the row instead of waiting for a rejected request.
	 */
	const fieldProblems = fields.map(fieldRowProblem);
	const keyedRows = fields.filter(isKeyedField);
	const keyedFields = keyedRows.map((row) => row.key.trim());
	const orphanRule = rules.some(
		(rule) => !keyedFields.includes(rule.field.trim()),
	);
	/*
	 * Saving and marking up need a name and a template, not a finished field list:
	 * the list is what the markup pass produces out of the document, and demanding a
	 * key before the document could be opened meant inventing one without ever
	 * seeing the blocks the template offers. Only publishing needs completeness.
	 */
	const { canSave, canPublish } = formReadiness({
		name,
		needsTemplate,
		hasTemplate,
		rowProblems: fieldProblems,
		orphanRule,
		keyedFields: keyedRows.length,
	});

	const saveMutation = useMutation({
		mutationFn: async (): Promise<DocautoForm> => {
			const payload = {
				name: name.trim(),
				description: description.trim(),
				fields: fieldPayload(fields),
				rules: rulePayload(rules),
				...jsonTemplatePayload(format, jsonTemplate, clearJsonTemplate),
			};
			if (formId) {
				return updateDocautoForm(projectId, formId, payload, template);
			}
			return createDocautoForm(
				projectId,
				{ ...payload, output_format: format },
				template,
			);
		},
	});

	const publishMutation = useMutation({
		mutationFn: (id: string) => publishDocautoForm(projectId, id),
	});

	const isPending = saveMutation.isPending || publishMutation.isPending;

	async function handleSave(): Promise<string | null> {
		setError(null);
		try {
			const saved = await saveMutation.mutateAsync();
			setFormId(saved.id);
			if (saved.template_file_id) {
				setTemplateName(t("settings.docauto.editor.templateCurrent"));
			}
			// The server echoed the stored structure back: keep local state in step
			// so a second save does not resend it.
			setJsonTemplate(saved.json_template ?? null);
			setJsonTemplateName(null);
			setClearJsonTemplate(false);
			await queryClient.invalidateQueries({
				queryKey: docautoFormsQueryOptions(projectId).queryKey,
			});
			return saved.id;
		} catch {
			setError(t("settings.docauto.editor.error"));
			return null;
		}
	}

	async function handlePublish() {
		setPublished(null);
		const id = (await handleSave()) ?? formId;
		if (!id) return;
		try {
			const version = await publishMutation.mutateAsync(id);
			setPublished(version);
			await queryClient.invalidateQueries({
				queryKey: docautoFormsQueryOptions(projectId).queryKey,
			});
		} catch {
			setError(t("settings.docauto.editor.publishError"));
		}
	}

	/** Markup needs a stored form, so the way into the Studio saves first. */
	async function handleMarkTemplate() {
		const id = (await handleSave()) ?? formId;
		if (!id) return;
		onOpenChange(false);
		await navigate({
			to: "/projects/$projectId/settings/forms/$formId",
			params: { projectId, formId: id },
		});
	}

	function patchField(index: number, patch: Partial<FieldDraft>) {
		setFields((current) =>
			current.map((row, position) =>
				position === index ? { ...row, ...patch } : row,
			),
		);
	}

	function patchRule(index: number, patch: Partial<RuleDraft>) {
		setRules((current) =>
			current.map((row, position) =>
				position === index ? { ...row, ...patch } : row,
			),
		);
	}

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="sm:max-w-4xl">
				<DialogHeader>
					<DialogTitle>
						{formId
							? t("settings.docauto.editor.editTitle")
							: t("settings.docauto.editor.createTitle")}
					</DialogTitle>
					<DialogDescription>
						{t("settings.docauto.editor.description")}
					</DialogDescription>
				</DialogHeader>

				<div className="max-h-[65vh] space-y-5 overflow-y-auto py-1 pr-1">
					<div className="grid gap-3 sm:grid-cols-2">
						<div className="space-y-1.5">
							<Label htmlFor="docauto-form-name">
								{t("settings.docauto.editor.nameLabel")}
							</Label>
							<Input
								id="docauto-form-name"
								value={name}
								autoFocus
								placeholder={t("settings.docauto.editor.namePlaceholder")}
								onChange={(event) => setName(event.target.value)}
							/>
						</div>
						<div className="space-y-1.5">
							<Label htmlFor="docauto-form-description">
								{t("settings.docauto.editor.descriptionLabel")}{" "}
								<span className="font-normal text-muted-foreground">
									{t("settings.docauto.editor.optional")}
								</span>
							</Label>
							<Input
								id="docauto-form-description"
								value={description}
								placeholder={t(
									"settings.docauto.editor.descriptionPlaceholder",
								)}
								onChange={(event) => setDescription(event.target.value)}
							/>
						</div>
					</div>

					<div className="grid gap-3 sm:grid-cols-2">
						<div className="space-y-1.5">
							<Label>{t("settings.docauto.editor.formatLabel")}</Label>
							<Select
								value={format}
								disabled={formId !== null}
								onValueChange={(next) => {
									if (next) setFormat(next as DocautoOutputFormat);
								}}
							>
								<SelectTrigger className="w-full">
									<SelectValue>
										{t(`settings.docauto.editor.formats.${format}`)}
									</SelectValue>
								</SelectTrigger>
								<SelectContent>
									<SelectItem value="docx">
										{t("settings.docauto.editor.formats.docx")}
									</SelectItem>
									<SelectItem value="xlsx">
										{t("settings.docauto.editor.formats.xlsx")}
									</SelectItem>
									<SelectItem value="json">
										{t("settings.docauto.editor.formats.json")}
									</SelectItem>
								</SelectContent>
							</Select>
							<p className="text-xs text-muted-foreground">
								{t(`settings.docauto.editor.formatHints.${format}`)}
							</p>
						</div>

						{needsTemplate ? (
							<div className="space-y-1.5">
								<Label htmlFor="docauto-form-template">
									{t("settings.docauto.editor.templateLabel")}
								</Label>
								<label
									htmlFor="docauto-form-template"
									className="flex cursor-pointer items-center gap-2 rounded-lg border border-dashed border-border/70 px-3 py-2 text-xs text-muted-foreground hover:bg-muted/30"
								>
									<FileUp className="size-3.5" />
									{template ? (
										<span className="truncate text-foreground">
											{template.name}
										</span>
									) : (
										<span>
											{templateName
												? t("settings.docauto.editor.templateReplace")
												: t("settings.docauto.editor.templateChoose")}
										</span>
									)}
								</label>
								<input
									id="docauto-form-template"
									type="file"
									className="hidden"
									accept={
										format === "xlsx"
											? ".xlsx"
											: ".docx,application/vnd.openxmlformats-officedocument.wordprocessingml.document"
									}
									onChange={(event) => {
										setTemplate(event.target.files?.[0] ?? null);
										setError(null);
									}}
								/>
								<p className="text-xs text-muted-foreground">
									{t("settings.docauto.editor.templateHint")}
								</p>
							</div>
						) : (
							<div className="space-y-1.5">
								<Label htmlFor="docauto-form-json-template">
									{t("settings.docauto.editor.jsonTemplateLabel")}
								</Label>
								<div className="flex items-center gap-2">
									<label
										htmlFor="docauto-form-json-template"
										className="flex flex-1 cursor-pointer items-center gap-2 rounded-lg border border-dashed border-border/70 px-3 py-2 text-xs text-muted-foreground hover:bg-muted/30"
									>
										<FileUp className="size-3.5" />
										{jsonTemplateName ? (
											<span className="truncate text-foreground">
												{jsonTemplateName}
											</span>
										) : (
											<span>
												{jsonTemplate
													? t("settings.docauto.editor.jsonTemplateReplace")
													: t("settings.docauto.editor.jsonTemplateChoose")}
											</span>
										)}
									</label>
									{jsonTemplate ? (
										<Button
											type="button"
											size="icon-sm"
											variant="ghost"
											aria-label={t(
												"settings.docauto.editor.jsonTemplateClear",
											)}
											onClick={() => {
												setJsonTemplate(null);
												setJsonTemplateName(null);
												setClearJsonTemplate(true);
												setError(null);
											}}
										>
											<Trash2 className="size-3.5" />
										</Button>
									) : null}
								</div>
								<input
									id="docauto-form-json-template"
									type="file"
									className="hidden"
									accept=".json,application/json"
									onChange={(event) => {
										const file = event.target.files?.[0];
										if (!file) return;
										void file
											.text()
											.then((text) => {
												setJsonTemplate(JSON.parse(text));
												setJsonTemplateName(file.name);
												setClearJsonTemplate(false);
												setError(null);
											})
											.catch(() => {
												setJsonTemplate(null);
												setJsonTemplateName(null);
												setError(
													t("settings.docauto.editor.jsonTemplateInvalid"),
												);
											});
										// The same file can be picked again after a failure.
										event.target.value = "";
									}}
								/>
								<p className="text-xs text-muted-foreground">
									{t("settings.docauto.editor.jsonTemplateHint")}
								</p>
							</div>
						)}
					</div>

					{needsTemplate ? (
						<p className="rounded-lg bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
							{t("settings.docauto.editor.placeholdersHint")}
						</p>
					) : (
						<p className="rounded-lg bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
							{t("settings.docauto.editor.jsonMarkupHint")}
						</p>
					)}

					<div className="space-y-2">
						<div className="flex items-center justify-between">
							<Label>{t("settings.docauto.editor.fieldsLabel")}</Label>
							<Button
								type="button"
								size="sm"
								variant="ghost"
								onClick={() => setFields((current) => [...current, newField()])}
							>
								<Plus className="size-3.5" />
								{t("settings.docauto.editor.addField")}
							</Button>
						</div>
						<p className="text-xs text-muted-foreground">
							{t("settings.docauto.editor.fieldsHint")}
						</p>
						{needsTemplate && hasTemplate && keyedFields.length === 0 ? (
							<p className="rounded-lg bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
								{t("settings.docauto.editor.fieldsFromMarkupHint")}
							</p>
						) : null}
						<div className="space-y-2">
							{fields.map((field, index) => (
								<div
									key={field.rowKey}
									className="space-y-2 rounded-lg border border-border/60 bg-muted/20 p-2.5"
								>
									<div className="flex items-start gap-2">
										<Input
											value={field.key}
											aria-invalid={fieldProblems[index] ? true : undefined}
											className={
												fieldProblems[index]
													? "w-40 border-destructive"
													: "w-40"
											}
											placeholder={t("settings.docauto.editor.fieldKey")}
											onChange={(event) =>
												patchField(index, { key: event.target.value })
											}
										/>
										<Input
											value={field.label ?? ""}
											className="flex-1"
											placeholder={t("settings.docauto.editor.fieldLabel")}
											onChange={(event) =>
												patchField(index, { label: event.target.value })
											}
										/>
										<Select
											value={field.type ?? "text"}
											onValueChange={(next) =>
												patchField(index, {
													type: (next ?? "text") as DocautoFieldType,
												})
											}
										>
											<SelectTrigger className="w-32">
												<SelectValue>
													{t(
														`settings.docauto.editor.fieldTypes.${field.type ?? "text"}`,
													)}
												</SelectValue>
											</SelectTrigger>
											<SelectContent>
												{FIELD_TYPES.map((type) => (
													<SelectItem key={type} value={type}>
														{t(`settings.docauto.editor.fieldTypes.${type}`)}
													</SelectItem>
												))}
											</SelectContent>
										</Select>
										<label className="flex h-9 items-center gap-1.5 text-xs text-muted-foreground">
											<Checkbox
												checked={field.required === true}
												onCheckedChange={(checked) =>
													patchField(index, { required: checked === true })
												}
											/>
											{t("settings.docauto.editor.fieldRequired")}
										</label>
										<Button
											type="button"
											size="icon-sm"
											variant="ghost"
											className="text-destructive hover:bg-destructive/10 hover:text-destructive"
											title={t("settings.docauto.editor.removeField")}
											aria-label={t("settings.docauto.editor.removeField")}
											onClick={() =>
												setFields((current) =>
													current.filter((_, position) => position !== index),
												)
											}
										>
											<Trash2 className="size-3.5" />
										</Button>
									</div>
									{fieldProblems[index] ? (
										<p className="text-xs text-destructive">
											{t(
												fieldProblems[index] === "missing"
													? "settings.docauto.editor.fieldKeyMissing"
													: "settings.docauto.editor.fieldKeyInvalid",
											)}
										</p>
									) : null}
									<div className="flex items-start gap-2">
										<Input
											value={field.mask ?? ""}
											className="w-40 font-mono text-xs"
											placeholder={t(
												"settings.docauto.editor.fieldMaskPlaceholder",
											)}
											title={t("settings.docauto.editor.fieldMaskHint")}
											onChange={(event) =>
												patchField(index, { mask: event.target.value })
											}
										/>
										<Input
											value={field.search ?? ""}
											className="flex-1 font-mono text-xs"
											placeholder={t(
												"settings.docauto.editor.fieldSearchPlaceholder",
											)}
											onChange={(event) =>
												patchField(index, { search: event.target.value })
											}
										/>
										<Input
											value={field.hint ?? ""}
											className="flex-1"
											placeholder={t(
												"settings.docauto.editor.fieldHintPlaceholder",
											)}
											onChange={(event) =>
												patchField(index, { hint: event.target.value })
											}
										/>
									</div>
								</div>
							))}
						</div>
						<p className="text-xs text-muted-foreground">
							{t("settings.docauto.editor.maskHint")}
						</p>
					</div>

					<div className="space-y-2">
						<div className="flex items-center justify-between">
							<Label>{t("settings.docauto.editor.rulesLabel")}</Label>
							<Button
								type="button"
								size="sm"
								variant="ghost"
								disabled={keyedFields.length === 0}
								onClick={() =>
									setRules((current) => [...current, newRule(keyedFields[0])])
								}
							>
								<Plus className="size-3.5" />
								{t("settings.docauto.editor.addRule")}
							</Button>
						</div>
						<p className="text-xs text-muted-foreground">
							{t("settings.docauto.editor.rulesHint")}
						</p>
						<div className="space-y-2">
							{rules.map((rule, index) => (
								<div
									key={rule.rowKey}
									className="space-y-2 rounded-lg border border-border/60 bg-muted/20 p-2.5"
								>
									<div className="flex items-start gap-2">
										<Select
											value={rule.field}
											aria-invalid={orphanRule ? true : undefined}
											onValueChange={(next) =>
												patchRule(index, { field: next ?? "" })
											}
										>
											<SelectTrigger className="w-44">
												<SelectValue>
													{keyedFields.includes(rule.field.trim())
														? rule.field
														: t("settings.docauto.editor.ruleFieldMissing")}
												</SelectValue>
											</SelectTrigger>
											<SelectContent>
												{keyedRows.map((field) => (
													<SelectItem
														key={field.rowKey}
														value={field.key.trim()}
													>
														{field.label || field.key}
													</SelectItem>
												))}
											</SelectContent>
										</Select>
										<Select
											value={rule.kind}
											onValueChange={(next) => {
												if (next) {
													patchRule(index, {
														kind: next as DocautoRuleKind,
													});
												}
											}}
										>
											<SelectTrigger className="w-44">
												<SelectValue>
													{t(`settings.docauto.editor.ruleKinds.${rule.kind}`)}
												</SelectValue>
											</SelectTrigger>
											<SelectContent>
												{RULE_KINDS.map((kind) => (
													<SelectItem key={kind} value={kind}>
														{t(`settings.docauto.editor.ruleKinds.${kind}`)}
													</SelectItem>
												))}
											</SelectContent>
										</Select>
										{rule.kind === "regex" ? (
											<Input
												value={rule.pattern ?? ""}
												className="flex-1 font-mono text-xs"
												placeholder={t("settings.docauto.editor.rulePattern")}
												onChange={(event) =>
													patchRule(index, { pattern: event.target.value })
												}
											/>
										) : null}
										{rule.kind === "range" ? (
											<>
												<Input
													value={rule.min ?? ""}
													className="w-24"
													placeholder={t("settings.docauto.editor.ruleMin")}
													onChange={(event) =>
														patchRule(index, {
															min:
																event.target.value === ""
																	? null
																	: Number(event.target.value),
														})
													}
												/>
												<Input
													value={rule.max ?? ""}
													className="w-24"
													placeholder={t("settings.docauto.editor.ruleMax")}
													onChange={(event) =>
														patchRule(index, {
															max:
																event.target.value === ""
																	? null
																	: Number(event.target.value),
														})
													}
												/>
											</>
										) : null}
										{rule.kind === "equals_field" || rule.kind === "sum" ? (
											<Input
												value={rule.other ?? ""}
												className="flex-1 font-mono text-xs"
												placeholder={t("settings.docauto.editor.ruleOther")}
												onChange={(event) =>
													patchRule(index, { other: event.target.value })
												}
											/>
										) : null}
										{rule.kind === "in" ? (
											<Input
												value={(rule.values ?? []).join(", ")}
												className="flex-1"
												placeholder={t("settings.docauto.editor.ruleValues")}
												onChange={(event) =>
													patchRule(index, {
														values: event.target.value.split(","),
													})
												}
											/>
										) : null}
										{rule.kind === "llm" ? (
											<Input
												value={rule.prompt ?? ""}
												className="flex-1"
												placeholder={t("settings.docauto.editor.rulePrompt")}
												onChange={(event) =>
													patchRule(index, { prompt: event.target.value })
												}
											/>
										) : null}
										<Button
											type="button"
											size="icon-sm"
											variant="ghost"
											className="text-destructive hover:bg-destructive/10 hover:text-destructive"
											title={t("settings.docauto.editor.removeRule")}
											aria-label={t("settings.docauto.editor.removeRule")}
											onClick={() =>
												setRules((current) =>
													current.filter((_, position) => position !== index),
												)
											}
										>
											<Trash2 className="size-3.5" />
										</Button>
									</div>
									<div className="flex items-start gap-2">
										<Input
											value={rule.message ?? ""}
											className="flex-1"
											placeholder={t("settings.docauto.editor.ruleMessage")}
											onChange={(event) =>
												patchRule(index, { message: event.target.value })
											}
										/>
										<Select
											value={rule.severity ?? "blocking"}
											onValueChange={(next) =>
												patchRule(index, {
													severity: next === "warning" ? "warning" : "blocking",
												})
											}
										>
											<SelectTrigger className="w-40">
												<SelectValue>
													{t(
														`settings.docauto.editor.ruleSeverity.${rule.severity ?? "blocking"}`,
													)}
												</SelectValue>
											</SelectTrigger>
											<SelectContent>
												<SelectItem value="blocking">
													{t("settings.docauto.editor.ruleSeverity.blocking")}
												</SelectItem>
												<SelectItem value="warning">
													{t("settings.docauto.editor.ruleSeverity.warning")}
												</SelectItem>
											</SelectContent>
										</Select>
									</div>
								</div>
							))}
						</div>
					</div>

					{published ? (
						<div className="space-y-1 rounded-lg bg-success/10 px-3 py-2 text-xs text-success">
							<p>
								{t("settings.docauto.editor.published.body", {
									version: published.version,
								})}
							</p>
							{published.missing_template_tokens?.length ? (
								<p className="text-warning">
									{t("settings.docauto.editor.published.missing", {
										tokens: published.missing_template_tokens.join(", "),
									})}
								</p>
							) : null}
						</div>
					) : null}

					{error ? (
						<p className="rounded-lg bg-destructive/10 px-3 py-2 text-xs text-destructive">
							{error}
						</p>
					) : null}
				</div>

				<DialogFooter className="gap-2 sm:justify-between">
					<p className="text-xs text-muted-foreground">
						{formId
							? t("settings.docauto.editor.publishHint")
							: t("settings.docauto.editor.createHint")}
					</p>
					<div className="flex items-center gap-2">
						<Button
							variant="outline"
							size="sm"
							disabled={!canSave || isPending}
							onClick={() => void handleMarkTemplate()}
						>
							<ScanLine className="size-3.5" />
							{t("settings.docauto.editor.markTemplate")}
						</Button>
						<Button
							variant="outline"
							size="sm"
							disabled={isPending}
							onClick={() => onOpenChange(false)}
						>
							{t("settings.docauto.editor.cancel")}
						</Button>
						<Button
							variant="outline"
							size="sm"
							disabled={!canSave || isPending}
							onClick={() => void handleSave()}
						>
							{saveMutation.isPending ? (
								<Spinner aria-hidden="true" className="size-3.5" />
							) : null}
							{t("settings.docauto.editor.save")}
						</Button>
						<Button
							size="sm"
							disabled={!canPublish || isPending}
							onClick={() => void handlePublish()}
						>
							{publishMutation.isPending ? (
								<Spinner aria-hidden="true" className="size-3.5" />
							) : null}
							{t("settings.docauto.editor.publish")}
						</Button>
					</div>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}
