import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Check, Code, Copy, Plus, RefreshCw, Trash2, X } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import {
	AlertDialog,
	AlertDialogAction,
	AlertDialogCancel,
	AlertDialogContent,
	AlertDialogDescription,
	AlertDialogFooter,
	AlertDialogHeader,
	AlertDialogTitle,
	AlertDialogTrigger,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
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
import { Skeleton } from "@/components/ui/skeleton";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import { notifyError } from "@/lib/notify";
import {
	listProjectMembers,
	projectCrossAccessTargetsQueryOptions,
	projectsQueryOptions,
	taskTypesQueryOptions,
} from "@/lib/project-api";
import {
	createSiteForm,
	deleteSiteForm,
	isPrimarySiteForm,
	isValidSiteFormSlug,
	regenerateSiteFormToken,
	SITE_FORM_FIELD_TYPES,
	SITE_FORM_MAX_DUE_DAYS,
	SITE_FORM_MAX_FIELDS,
	SITE_FORM_MAX_FORMS,
	SITE_FORM_MAX_NOTIFY_EMAILS,
	SITE_FORM_NAME_MAX_LENGTH,
	SITE_FORM_SLUG_MAX_LENGTH,
	type SiteForm,
	type SiteFormDestinationInput,
	type SiteFormDestinationKind,
	type SiteFormField,
	type SiteFormFieldType,
	type SiteFormInput,
	setSiteFormDestination,
	siteFormDestinationsQueryOptions,
	siteFormRunsQueryOptions,
	siteFormsQueryOptions,
	sitesKey,
	updateSiteForm,
} from "@/lib/site-api";
import { cn } from "@/lib/utils";

// The «Forms and leads» section of a site (slice 2 of the sites plan): one
// site carries a curated set of named forms, each with its own field set and
// its own destination — a lead task behind a provisioned anti-spam graph, or a
// webhook node of one of the project's automations. The site's original intake
// is the primary form ('main'); /leads is still served from it, so it can be
// re-pointed but never deleted.
//
// Everything here is a thin adapter over the same service the agent reaches
// through MCP: the listing, the field editor, the destination picker, the
// token and the runs ledger. The webhook URL follows the automation builder's
// convention — the API returns the path under /api/v1, the origin comes from
// the browser.
export function SiteLeadsPanel({
	projectId,
	siteId,
	canWrite = true,
}: {
	projectId: string;
	siteId: string;
	canWrite?: boolean;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const { data: forms, isLoading } = useQuery(
		siteFormsQueryOptions(projectId, siteId),
	);
	const [selectedId, setSelectedId] = useState<string | null>(null);
	const [createOpen, setCreateOpen] = useState(false);
	const [tokenDialog, setTokenDialog] = useState<string | null>(null);
	const [snippetOpen, setSnippetOpen] = useState(false);
	const [copied, setCopied] = useState<"url" | "token" | "snippet" | null>(
		null,
	);

	const items = forms ?? [];
	const selected =
		items.find((form) => form.id === selectedId) ?? items[0] ?? null;

	// Every forms query hangs under [...sitesKey, siteId, "forms"], so one
	// prefix invalidation refreshes the listing, the destination picker and the
	// runs ledger together.
	const invalidateForms = () =>
		void qc.invalidateQueries({
			queryKey: [...sitesKey(projectId), siteId, "forms"] as const,
		});

	const regenerateMutation = useMutation({
		meta: { success: "updated", subject: "site" },
		mutationFn: () =>
			regenerateSiteFormToken(projectId, siteId, selected?.id ?? ""),
		onSuccess: (token) => setTokenDialog(token),
		onError: (error) => notifyError(error),
	});

	const deleteMutation = useMutation({
		meta: { success: "deleted", subject: "site" },
		mutationFn: () => deleteSiteForm(projectId, siteId, selected?.id ?? ""),
		onSuccess: () => {
			setSelectedId(null);
			invalidateForms();
		},
		onError: (error) => notifyError(error),
	});

	const copy = (what: "url" | "token" | "snippet", value: string) => {
		void navigator.clipboard?.writeText(value);
		setCopied(what);
		window.setTimeout(() => setCopied(null), 1500);
	};

	if (isLoading || !selected) {
		return (
			<div className="space-y-3">
				<Skeleton className="h-10 w-64 rounded-lg" />
				<Skeleton className="h-40 rounded-xl" />
			</div>
		);
	}

	// A form with no destination yet posts nowhere: the kit renders it, but its
	// submissions have no webhook to walk.
	const webhookUrl = selected.webhook_path
		? `${window.location.origin}${selected.webhook_path}`
		: "";

	return (
		<div className="rounded-xl border border-border/60 bg-card divide-y divide-border/50">
			{/* Form picker */}
			<div className="px-5 py-3.5 space-y-2.5">
				<div className="flex items-center gap-2 flex-wrap">
					<span className="text-xs text-muted-foreground shrink-0">
						{t("sites.detail.leads.forms.title")}
					</span>
					{canWrite && (
						<Button
							size="sm"
							variant="outline"
							className="ml-auto"
							disabled={items.length >= SITE_FORM_MAX_FORMS}
							onClick={() => setCreateOpen(true)}
						>
							<Plus className="size-4 mr-1.5" />
							{t("sites.detail.leads.forms.add")}
						</Button>
					)}
				</div>
				{items.length >= SITE_FORM_MAX_FORMS && (
					<p className="text-xs text-amber-500">
						{t("sites.detail.leads.forms.maxReached", {
							count: SITE_FORM_MAX_FORMS,
						})}
					</p>
				)}
				<div className="flex items-center gap-1.5 flex-wrap">
					{items.map((form) => (
						<button
							key={form.id}
							type="button"
							onClick={() => setSelectedId(form.id)}
							className={cn(
								"rounded-lg border px-2.5 py-1 text-xs transition-colors",
								form.id === selected.id
									? "border-primary bg-primary/10 text-foreground"
									: "border-border/60 text-muted-foreground hover:text-foreground",
							)}
						>
							<span className="font-medium">{form.name}</span>
							<span className="font-mono opacity-70 ml-1.5">{form.slug}</span>
							{isPrimarySiteForm(form) && (
								<span className="ml-1.5 text-[10px] uppercase tracking-wide opacity-70">
									{t("sites.detail.leads.forms.primary")}
								</span>
							)}
						</button>
					))}
				</div>
				<p className="text-xs text-muted-foreground">
					{t("sites.detail.leads.forms.description")}
				</p>
			</div>

			{/* Webhook endpoint */}
			<div className="px-5 py-3.5 space-y-2">
				<div className="flex items-center gap-2">
					<span className="text-xs text-muted-foreground shrink-0">
						{t("sites.detail.leads.webhookUrl")}
					</span>
					{webhookUrl ? (
						<code className="text-xs font-mono truncate flex-1">
							{webhookUrl}
						</code>
					) : (
						<span className="text-xs text-muted-foreground flex-1">
							{t("sites.detail.leads.dest.unset")}
						</span>
					)}
					{webhookUrl && (
						<Button
							variant="ghost"
							size="icon"
							className="size-6 shrink-0 text-muted-foreground hover:text-foreground"
							aria-label={t("sites.detail.leads.copyUrl")}
							onClick={() => copy("url", webhookUrl)}
						>
							{copied === "url" ? (
								<Check className="size-3.5 text-emerald-500" />
							) : (
								<Copy className="size-3.5" />
							)}
						</Button>
					)}
					<Button
						variant="ghost"
						size="icon"
						className="size-6 shrink-0 text-muted-foreground hover:text-foreground"
						aria-label={t("sites.detail.leads.copyFormCode")}
						onClick={() => setSnippetOpen(true)}
					>
						<Code className="size-3.5" />
					</Button>
				</div>
			</div>

			{/* The form's own fields and labels */}
			<FormEditor
				key={selected.id}
				projectId={projectId}
				siteId={siteId}
				form={selected}
				canWrite={canWrite}
				onSaved={invalidateForms}
			/>

			{/* Where its submissions go */}
			<FormDestination
				key={`${selected.id}:${selected.destination_kind}`}
				projectId={projectId}
				siteId={siteId}
				form={selected}
				canWrite={canWrite}
				onSaved={invalidateForms}
				onToken={setTokenDialog}
			/>

			{/* Token */}
			<div className="flex flex-wrap items-center gap-2 px-5 py-3">
				<span className="text-xs text-muted-foreground">
					{t("sites.detail.leads.token")}
				</span>
				{selected.has_token ? (
					selected.token ? (
						<>
							<code className="text-xs font-mono truncate max-w-56">
								{selected.token}
							</code>
							<Button
								variant="ghost"
								size="icon"
								className="size-6 text-muted-foreground hover:text-foreground"
								aria-label={t("sites.detail.leads.copyToken")}
								onClick={() => copy("token", selected.token as string)}
							>
								{copied === "token" ? (
									<Check className="size-3.5 text-emerald-500" />
								) : (
									<Copy className="size-3.5" />
								)}
							</Button>
						</>
					) : (
						<span className="text-xs text-muted-foreground">
							{t("sites.detail.leads.tokenStored")}
						</span>
					)
				) : (
					<span className="text-xs text-muted-foreground">
						{t("sites.detail.leads.tokenNone")}
					</span>
				)}
				{canWrite && (
					<Button
						size="sm"
						variant="outline"
						className="ml-auto"
						onClick={() => regenerateMutation.mutate()}
						disabled={regenerateMutation.isPending}
					>
						<RefreshCw className="size-4 mr-1.5" />
						{regenerateMutation.isPending
							? t("sites.detail.leads.regenerating")
							: t("sites.detail.leads.regenerate")}
					</Button>
				)}
			</div>

			{/* Runs ledger — one submission per run */}
			<FormRuns projectId={projectId} siteId={siteId} form={selected} />

			{/* Danger zone: the primary form is protected, the rest go with
			    their provisioned graph. */}
			{canWrite && (
				<div className="px-5 py-3 flex items-center gap-2 flex-wrap">
					{isPrimarySiteForm(selected) ? (
						<p className="text-xs text-muted-foreground">
							{t("sites.detail.leads.forms.primaryProtected")}
						</p>
					) : (
						<AlertDialog>
							<AlertDialogTrigger
								render={
									<Button
										variant="outline"
										size="sm"
										className="text-destructive"
									>
										<Trash2 className="size-4 mr-1.5" />
										{t("sites.detail.leads.forms.delete")}
									</Button>
								}
							/>
							<AlertDialogContent>
								<AlertDialogHeader>
									<AlertDialogTitle>
										{t("sites.detail.leads.forms.deleteTitle")}
									</AlertDialogTitle>
									<AlertDialogDescription>
										{t("sites.detail.leads.forms.deleteDescription", {
											name: selected.name,
										})}
									</AlertDialogDescription>
								</AlertDialogHeader>
								<AlertDialogFooter>
									<AlertDialogCancel>
										{t("sites.detail.leads.close")}
									</AlertDialogCancel>
									<AlertDialogAction
										onClick={() => deleteMutation.mutate()}
										disabled={deleteMutation.isPending}
									>
										{deleteMutation.isPending
											? t("sites.detail.leads.forms.deleting")
											: t("sites.detail.leads.forms.deleteConfirm")}
									</AlertDialogAction>
								</AlertDialogFooter>
							</AlertDialogContent>
						</AlertDialog>
					)}
				</div>
			)}

			{/* New form */}
			<CreateFormDialog
				projectId={projectId}
				siteId={siteId}
				open={createOpen}
				onOpenChange={setCreateOpen}
				onCreated={(form) => {
					setSelectedId(form.id);
					invalidateForms();
				}}
			/>

			{/* Token (shown once per regeneration) */}
			<Dialog
				open={tokenDialog !== null}
				onOpenChange={(open) => !open && setTokenDialog(null)}
			>
				<DialogContent className="sm:max-w-md">
					<DialogHeader>
						<DialogTitle>{t("sites.detail.leads.newTokenTitle")}</DialogTitle>
						<DialogDescription>
							{t("sites.detail.leads.newTokenDescription")}
						</DialogDescription>
					</DialogHeader>
					{tokenDialog && (
						<code className="text-xs font-mono break-all rounded-lg border border-border/60 bg-muted/40 px-3 py-2">
							{tokenDialog}
						</code>
					)}
					<DialogFooter>
						<Button variant="outline" onClick={() => setTokenDialog(null)}>
							{t("sites.detail.leads.close")}
						</Button>
						{tokenDialog && (
							<Button onClick={() => copy("token", tokenDialog)}>
								<Copy className="size-4 mr-1.5" />
								{t("sites.detail.leads.copyToken")}
							</Button>
						)}
					</DialogFooter>
				</DialogContent>
			</Dialog>

			{/* Form code: the kit's component first, the raw snippet second */}
			<Dialog
				open={snippetOpen}
				onOpenChange={(open) => {
					setSnippetOpen(open);
					if (!open) setCopied(null);
				}}
			>
				<DialogContent className="sm:max-w-2xl">
					<DialogHeader>
						<DialogTitle>{t("sites.detail.leads.code.title")}</DialogTitle>
						<DialogDescription>
							{t("sites.detail.leads.code.description")}
						</DialogDescription>
					</DialogHeader>
					<div className="space-y-1.5">
						<span className="text-xs font-medium">
							{t("sites.detail.leads.code.recommended")}
						</span>
						<div className="flex items-center gap-2">
							<code className="text-xs font-mono flex-1 rounded-lg border border-border/60 bg-muted/40 px-3 py-2">
								{`<LeadForm form="${selected.slug}" />`}
							</code>
							<Button
								variant="ghost"
								size="icon"
								className="size-7 shrink-0"
								aria-label={t("sites.detail.leads.code.copy")}
								onClick={() =>
									copy("snippet", `<LeadForm form="${selected.slug}" />`)
								}
							>
								{copied === "snippet" ? (
									<Check className="size-3.5 text-emerald-500" />
								) : (
									<Copy className="size-3.5" />
								)}
							</Button>
						</div>
					</div>
					<div className="space-y-1.5">
						<span className="text-xs font-medium">
							{t("sites.detail.leads.code.raw")}
						</span>
						<pre className="text-xs font-mono rounded-lg border border-border/60 bg-muted/40 p-3 overflow-auto max-h-72">
							<code>{buildFormSnippet(selected, webhookUrl)}</code>
						</pre>
						{!selected.token && (
							<p className="text-xs text-amber-500">
								{t("sites.detail.leads.snippetTokenHint")}
							</p>
						)}
					</div>
					<DialogFooter>
						<Button variant="outline" onClick={() => setSnippetOpen(false)}>
							{t("sites.detail.leads.close")}
						</Button>
						<Button
							onClick={() =>
								copy("snippet", buildFormSnippet(selected, webhookUrl))
							}
						>
							{copied === "snippet" ? (
								<Check className="size-4 mr-1.5 text-emerald-500" />
							) : (
								<Copy className="size-4 mr-1.5" />
							)}
							{t("sites.detail.leads.copyFormCode")}
						</Button>
					</DialogFooter>
				</DialogContent>
			</Dialog>
		</div>
	);
}

// ── The form's own fields and labels ──────────────────────────────────────────

// One field as the editor holds it: the options stay a comma-separated string
// while the user types and are split on save, the same posture the routing tags
// take. `id` is the editor's own row key — a field has no server id until it is
// saved, and reordering or deleting a row must not remount the inputs the user
// is typing in.
interface FieldDraft {
	id: string;
	key: string;
	label: string;
	type: SiteFormFieldType;
	required: boolean;
	placeholder: string;
	options: string;
}

interface FormDraft {
	name: string;
	submitLabel: string;
	successText: string;
	fields: FieldDraft[];
}

let fieldSeq = 0;

function nextFieldId(): string {
	fieldSeq += 1;
	return `field-${fieldSeq}`;
}

function draftOf(form: SiteForm): FormDraft {
	return {
		name: form.name,
		submitLabel: form.submit_label,
		successText: form.success_text,
		fields: form.fields.map((field) => ({
			id: nextFieldId(),
			key: field.key,
			label: field.label,
			type: field.type,
			required: field.required ?? false,
			placeholder: field.placeholder ?? "",
			options: (field.options ?? []).join(", "),
		})),
	};
}

function splitList(value: string): string[] {
	return value
		.split(",")
		.map((part) => part.trim())
		.filter((part) => part.length > 0);
}

function inputOf(draft: FormDraft, slug: string): SiteFormInput {
	return {
		slug,
		name: draft.name,
		submit_label: draft.submitLabel,
		success_text: draft.successText,
		fields: draft.fields.map((field) => {
			const next: SiteFormField = {
				key: field.key.trim(),
				label: field.label.trim(),
				type: field.type,
			};
			if (field.required) next.required = true;
			if (field.placeholder.trim().length > 0)
				next.placeholder = field.placeholder.trim();
			if (field.type === "select") {
				const options = splitList(field.options);
				if (options.length > 0) next.options = options;
			}
			return next;
		}),
	};
}

// The usual three inputs a new form starts with; the editor rewrites them.
function defaultFields(): FieldDraft[] {
	return [
		{
			id: nextFieldId(),
			key: "name",
			label: "Name",
			type: "text",
			required: true,
			placeholder: "",
			options: "",
		},
		{
			id: nextFieldId(),
			key: "email",
			label: "Email",
			type: "email",
			required: false,
			placeholder: "",
			options: "",
		},
		{
			id: nextFieldId(),
			key: "message",
			label: "Message",
			type: "textarea",
			required: false,
			placeholder: "",
			options: "",
		},
	];
}

function FormEditor({
	projectId,
	siteId,
	form,
	canWrite,
	onSaved,
}: {
	projectId: string;
	siteId: string;
	form: SiteForm;
	canWrite: boolean;
	onSaved: () => void;
}) {
	const { t } = useTranslation("projects");
	// Keyed on the form's id by the caller, so the draft starts from the row
	// and is never clobbered by a refetch while the user is typing.
	const [draft, setDraft] = useState<FormDraft>(() => draftOf(form));

	const saveMutation = useMutation({
		meta: { success: "updated", subject: "site" },
		mutationFn: () =>
			updateSiteForm(projectId, siteId, form.id, inputOf(draft, form.slug)),
		onSuccess: onSaved,
		onError: (error) => notifyError(error),
	});

	const patch = (next: Partial<FormDraft>) =>
		setDraft((current) => ({ ...current, ...next }));

	const patchField = (id: string, next: Partial<FieldDraft>) =>
		setDraft((current) => ({
			...current,
			fields: current.fields.map((field) =>
				field.id === id ? { ...field, ...next } : field,
			),
		}));

	return (
		<div className="px-5 py-3.5 space-y-3">
			<div className="grid gap-3 sm:grid-cols-2">
				<div className="space-y-1.5">
					<Label className="text-xs text-muted-foreground">
						{t("sites.detail.leads.forms.name")}
					</Label>
					<Input
						className="h-8 text-xs"
						maxLength={SITE_FORM_NAME_MAX_LENGTH}
						value={draft.name}
						disabled={!canWrite}
						placeholder={t("sites.detail.leads.forms.nameHint")}
						onChange={(event) => patch({ name: event.target.value })}
					/>
				</div>
				<div className="space-y-1.5">
					<Label className="text-xs text-muted-foreground">
						{t("sites.detail.leads.forms.slug")}
					</Label>
					<div className="flex items-center gap-2">
						<code className="text-xs font-mono flex-1 rounded-lg border border-border/60 bg-muted/40 px-2.5 py-1.5">
							{form.slug}
						</code>
						<span className="text-[11px] text-muted-foreground">
							{t("sites.detail.leads.forms.slugImmutable")}
						</span>
					</div>
				</div>
			</div>

			<div className="space-y-2">
				<div className="flex items-center gap-2">
					<span className="text-xs font-medium">
						{t("sites.detail.leads.forms.fields")}
					</span>
					{canWrite && draft.fields.length < SITE_FORM_MAX_FIELDS && (
						<Button
							size="sm"
							variant="ghost"
							className="ml-auto h-7 px-2 text-xs"
							onClick={() =>
								patch({
									fields: [
										...draft.fields,
										{
											id: nextFieldId(),
											key: "",
											label: "",
											type: "text",
											required: false,
											placeholder: "",
											options: "",
										},
									],
								})
							}
						>
							<Plus className="size-3.5 mr-1" />
							{t("sites.detail.leads.forms.addField")}
						</Button>
					)}
				</div>
				<div className="space-y-2">
					{draft.fields.map((field) => (
						<div
							key={field.id}
							className="rounded-lg border border-border/50 p-2.5 space-y-2"
						>
							<div className="flex items-center gap-2">
								<Input
									className="h-8 text-xs flex-1 min-w-0"
									value={field.key}
									disabled={!canWrite}
									placeholder={t("sites.detail.leads.forms.fieldKey")}
									onChange={(event) =>
										patchField(field.id, { key: event.target.value })
									}
								/>
								<Input
									className="h-8 text-xs flex-1 min-w-0"
									value={field.label}
									disabled={!canWrite}
									placeholder={t("sites.detail.leads.forms.fieldLabel")}
									onChange={(event) =>
										patchField(field.id, { label: event.target.value })
									}
								/>
								<Select
									value={field.type}
									onValueChange={(value) =>
										patchField(field.id, { type: value as SiteFormFieldType })
									}
								>
									<SelectTrigger className="h-8 w-28 text-xs shrink-0">
										<SelectValue />
									</SelectTrigger>
									<SelectContent>
										{SITE_FORM_FIELD_TYPES.map((type) => (
											<SelectItem key={type} value={type}>
												{t(`sites.detail.leads.forms.type.${type}`)}
											</SelectItem>
										))}
									</SelectContent>
								</Select>
								{canWrite && (
									<Button
										variant="ghost"
										size="icon"
										className="size-7 shrink-0 text-muted-foreground hover:text-foreground"
										aria-label={t("sites.detail.leads.forms.removeField")}
										onClick={() =>
											patch({
												fields: draft.fields.filter(
													(item) => item.id !== field.id,
												),
											})
										}
									>
										<X className="size-3.5" />
									</Button>
								)}
							</div>
							<div className="flex items-center gap-3 flex-wrap">
								<label className="flex items-center gap-1.5 text-xs text-muted-foreground cursor-pointer">
									<Checkbox
										checked={field.required}
										disabled={!canWrite}
										onCheckedChange={(checked) =>
											patchField(field.id, { required: checked === true })
										}
									/>
									{t("sites.detail.leads.forms.required")}
								</label>
								<Input
									className="h-8 text-xs flex-1 min-w-40"
									value={field.placeholder}
									disabled={!canWrite}
									placeholder={t("sites.detail.leads.forms.placeholder")}
									onChange={(event) =>
										patchField(field.id, { placeholder: event.target.value })
									}
								/>
								{field.type === "select" && (
									<Input
										className="h-8 text-xs flex-1 min-w-40"
										value={field.options}
										disabled={!canWrite}
										placeholder={t("sites.detail.leads.forms.optionsHint")}
										onChange={(event) =>
											patchField(field.id, { options: event.target.value })
										}
									/>
								)}
							</div>
						</div>
					))}
					{draft.fields.length === 0 && (
						<p className="text-xs text-muted-foreground">
							{t("sites.detail.leads.forms.noFields")}
						</p>
					)}
				</div>
			</div>

			<div className="grid gap-3 sm:grid-cols-2">
				<div className="space-y-1.5">
					<Label className="text-xs text-muted-foreground">
						{t("sites.detail.leads.forms.submitLabel")}
					</Label>
					<Input
						className="h-8 text-xs"
						value={draft.submitLabel}
						disabled={!canWrite}
						placeholder={t("sites.detail.leads.forms.submitLabelHint")}
						onChange={(event) => patch({ submitLabel: event.target.value })}
					/>
				</div>
				<div className="space-y-1.5">
					<Label className="text-xs text-muted-foreground">
						{t("sites.detail.leads.forms.successText")}
					</Label>
					<Input
						className="h-8 text-xs"
						value={draft.successText}
						disabled={!canWrite}
						placeholder={t("sites.detail.leads.forms.successTextHint")}
						onChange={(event) => patch({ successText: event.target.value })}
					/>
				</div>
			</div>

			{canWrite && (
				<div className="flex justify-end">
					<Button
						size="sm"
						variant="outline"
						onClick={() => saveMutation.mutate()}
						disabled={saveMutation.isPending}
					>
						{saveMutation.isPending
							? t("sites.detail.leads.forms.saving")
							: t("sites.detail.leads.forms.save")}
					</Button>
				</div>
			)}
		</div>
	);
}

// ── The destination ───────────────────────────────────────────────────────────

// Sentinels the selects use for "no value": a project the caller did not pick
// is the site's own, and an automation node left on "create one" sends null so
// the service provisions the form's own webhook node.
const OWN_PROJECT = "__own__";
const CREATE_NODE = "__create__";

function FormDestination({
	projectId,
	siteId,
	form,
	canWrite,
	onSaved,
	onToken,
}: {
	projectId: string;
	siteId: string;
	form: SiteForm;
	canWrite: boolean;
	onSaved: () => void;
	onToken: (token: string) => void;
}) {
	const { t } = useTranslation("projects");
	const [kind, setKind] = useState<SiteFormDestinationKind>(
		form.destination_kind,
	);
	const [project, setProject] = useState(form.lead_project_id ?? "");
	const [tags, setTags] = useState((form.lead_tags ?? []).join(", "));
	const [assignee, setAssignee] = useState(form.lead_assignee_id ?? "");
	// lead_task 2.0 (migration 000156): task type, arrival-relative due offset
	// and the e-mail notification list, all baked into the provisioned graph.
	const [taskTypeId, setTaskTypeId] = useState(form.lead_task_type_id ?? "");
	const [dueDays, setDueDays] = useState(
		form.lead_due_days != null ? String(form.lead_due_days) : "",
	);
	const [notifyEmails, setNotifyEmails] = useState(
		(form.lead_notify_emails ?? []).join(", "),
	);
	// The receiver has no sendable mailbox: the server refused the save with
	// LEAD_NOTIFY_MAILBOX_MISSING and the hint explains what to fix.
	const [mailboxMissing, setMailboxMissing] = useState(false);
	const [automationId, setAutomationId] = useState(form.automation_id ?? "");
	const [nodeId, setNodeId] = useState(form.node_id ?? "");

	const projectsQuery = useQuery(projectsQueryOptions());
	const destinationsQuery = useQuery(
		siteFormDestinationsQueryOptions(projectId, siteId),
	);
	// The receiver project stopped being "any project I can browse". A site files
	// leads only where a super admin put it on the cross-project allow-list, and
	// that list — not the project directory — is what the picker offers: a choice
	// the save would refuse is not a choice. When the list does not bind the site
	// (a project outside the site kind) the directory keeps its old meaning.
	const crossQuery = useQuery(projectCrossAccessTargetsQueryOptions(projectId));
	const constrained = crossQuery.data?.constrained === true;
	const allowedDestinations = constrained
		? (crossQuery.data?.targets ?? []).filter(
				(target) => target.project_id !== projectId,
			)
		: (projectsQuery.data?.items ?? [])
				.filter((item) => item.id !== projectId)
				.map((item) => ({
					project_id: item.id,
					name: item.name,
					op: "",
				}));
	// A destination saved while the grant was in force and revoked since stays in
	// the list under its own name: the form is still routing there, and hiding it
	// would leave the user looking at "own project" while the server says
	// otherwise. The warning below is what tells them it no longer holds.
	const savedOffList =
		project.length > 0 &&
		constrained &&
		!allowedDestinations.some((target) => target.project_id === project);
	const savedName =
		(projectsQuery.data?.items ?? []).find((item) => item.id === project)
			?.name ?? project;
	// The assignee has to be a member of the project the task lands in, so the
	// roster follows the routing target.
	const targetProjectId =
		kind === "lead_task" && project.length > 0 ? project : projectId;
	const membersQuery = useQuery({
		queryKey: [
			"projects",
			targetProjectId,
			"members",
			"form-assignees",
		] as const,
		queryFn: () => listProjectMembers(targetProjectId, { pageSize: 100 }),
		enabled: kind === "lead_task",
	});
	// The task type is validated against the receiver's own catalog, so the
	// select follows the routing target the same way the assignee roster does.
	const taskTypesQuery = useQuery({
		...taskTypesQueryOptions(targetProjectId),
		enabled: kind === "lead_task",
	});
	const taskTypes = taskTypesQuery.data ?? [];

	const automations = destinationsQuery.data ?? [];
	const chosenAutomation = automations.find(
		(option) => option.automation_id === automationId,
	);

	const saveMutation = useMutation({
		meta: { success: "updated", subject: "site" },
		mutationFn: () => {
			const input: SiteFormDestinationInput = { kind };
			if (kind === "lead_task") {
				input.project_id = project.length > 0 ? project : null;
				input.tags = splitList(tags);
				input.assignee_id = assignee.length > 0 ? assignee : null;
				input.task_type_id = taskTypeId.length > 0 ? taskTypeId : null;
				const parsedDue = Number.parseInt(dueDays.trim(), 10);
				input.due_days = Number.isFinite(parsedDue) ? parsedDue : null;
				input.notify_emails = splitList(notifyEmails);
			} else {
				input.automation_id =
					automationId.length > 0 && automationId !== OWN_PROJECT
						? automationId
						: null;
				input.node_id =
					nodeId.length > 0 && nodeId !== CREATE_NODE ? nodeId : null;
			}
			return setSiteFormDestination(projectId, siteId, form.id, input);
		},
		onSuccess: (fresh) => {
			setMailboxMissing(false);
			onSaved();
			// Switching kind or automation mints a credential the live page may
			// still be using; surface it the way regeneration does.
			if (fresh.token) onToken(fresh.token);
		},
		onError: (error) => {
			setMailboxMissing(
				getApiErrorCode(error) === ApiErrorCode.LeadNotifyMailboxMissing,
			);
			notifyError(error);
		},
	});

	return (
		<div className="px-5 py-3.5 space-y-3">
			<div className="flex items-center justify-between gap-2">
				<span className="text-xs font-medium">
					{t("sites.detail.leads.dest.title")}
				</span>
				{canWrite && (
					<Button
						size="sm"
						variant="outline"
						onClick={() => saveMutation.mutate()}
						disabled={saveMutation.isPending}
					>
						{saveMutation.isPending
							? t("sites.detail.leads.dest.saving")
							: t("sites.detail.leads.dest.save")}
					</Button>
				)}
			</div>
			<p className="text-xs text-muted-foreground">
				{t("sites.detail.leads.dest.description")}
			</p>

			<div className="grid gap-3 sm:grid-cols-2">
				<div className="space-y-1.5">
					<Label className="text-xs text-muted-foreground">
						{t("sites.detail.leads.dest.kind")}
					</Label>
					<Select
						value={kind}
						disabled={!canWrite}
						onValueChange={(value) => setKind(value as SiteFormDestinationKind)}
					>
						<SelectTrigger className="h-8 text-xs">
							<SelectValue />
						</SelectTrigger>
						<SelectContent>
							<SelectItem value="lead_task">
								{t("sites.detail.leads.dest.kindLeadTask")}
							</SelectItem>
							<SelectItem value="automation">
								{t("sites.detail.leads.dest.kindAutomation")}
							</SelectItem>
						</SelectContent>
					</Select>
				</div>

				{kind === "lead_task" ? (
					<div className="space-y-1.5">
						<Label className="text-xs text-muted-foreground">
							{t("sites.detail.leads.dest.project")}
						</Label>
						<Select
							value={project || OWN_PROJECT}
							disabled={!canWrite}
							onValueChange={(value) => {
								const next = !value || value === OWN_PROJECT ? "" : value;
								// The assignee and the task type must belong to the
								// receiver, so a changed receiver invalidates both.
								if (next !== project) {
									setAssignee("");
									setTaskTypeId("");
								}
								setProject(next);
							}}
						>
							<SelectTrigger
								className="h-8 text-xs"
								aria-label={t("sites.detail.leads.dest.project")}
							>
								<SelectValue />
							</SelectTrigger>
							<SelectContent>
								<SelectItem value={OWN_PROJECT}>
									{t("sites.detail.leads.dest.ownProject")}
								</SelectItem>
								{savedOffList && (
									<SelectItem value={project}>{savedName}</SelectItem>
								)}
								{allowedDestinations.map((target) => (
									<SelectItem key={target.project_id} value={target.project_id}>
										{target.name || target.project_id}
									</SelectItem>
								))}
							</SelectContent>
						</Select>
						{constrained && allowedDestinations.length === 0 ? (
							<p className="text-xs text-muted-foreground">
								{t("sites.detail.leads.dest.projectNone")}
							</p>
						) : (
							<p className="text-xs text-muted-foreground">
								{t("sites.detail.leads.dest.projectHint")}
							</p>
						)}
						{savedOffList && (
							<p className="text-xs text-amber-500">
								{t("sites.detail.leads.dest.projectRevoked")}
							</p>
						)}
					</div>
				) : (
					<div className="space-y-1.5">
						<Label className="text-xs text-muted-foreground">
							{t("sites.detail.leads.dest.automation")}
						</Label>
						<Select
							value={automationId || OWN_PROJECT}
							disabled={!canWrite}
							onValueChange={(value) => {
								setAutomationId(!value || value === OWN_PROJECT ? "" : value);
								// A different automation has different nodes.
								setNodeId("");
							}}
						>
							<SelectTrigger className="h-8 text-xs">
								<SelectValue />
							</SelectTrigger>
							<SelectContent>
								<SelectItem value={OWN_PROJECT}>
									{t("sites.detail.leads.dest.createAutomation")}
								</SelectItem>
								{automations.map((option) => (
									<SelectItem
										key={option.automation_id}
										value={option.automation_id}
									>
										{option.name}
										{option.status !== "active" && (
											<span className="text-[10px] opacity-70 ml-1.5">
												{t("sites.detail.leads.dest.statusInactive")}
											</span>
										)}
									</SelectItem>
								))}
							</SelectContent>
						</Select>
					</div>
				)}
			</div>

			{kind === "lead_task" && (
				<div className="space-y-3">
					<div className="grid gap-3 sm:grid-cols-2">
						<div className="space-y-1.5">
							<Label className="text-xs text-muted-foreground">
								{t("sites.detail.leads.dest.taskType")}
							</Label>
							<Select
								value={taskTypeId || OWN_PROJECT}
								disabled={!canWrite}
								onValueChange={(value) =>
									setTaskTypeId(!value || value === OWN_PROJECT ? "" : value)
								}
							>
								<SelectTrigger
									className="h-8 text-xs"
									aria-label={t("sites.detail.leads.dest.taskType")}
								>
									<SelectValue />
								</SelectTrigger>
								<SelectContent>
									<SelectItem value={OWN_PROJECT}>
										{t("sites.detail.leads.dest.taskTypeDefault")}
									</SelectItem>
									{taskTypeId.length > 0 &&
										!taskTypes.some(
											(taskType) => taskType.id === taskTypeId,
										) && (
											<SelectItem value={taskTypeId}>{taskTypeId}</SelectItem>
										)}
									{taskTypes.map((taskType) => (
										<SelectItem key={taskType.id} value={taskType.id}>
											{taskType.name}
										</SelectItem>
									))}
								</SelectContent>
							</Select>
						</div>
						<div className="space-y-1.5">
							<Label className="text-xs text-muted-foreground">
								{t("sites.detail.leads.dest.dueDays")}
							</Label>
							<Input
								type="number"
								min={0}
								max={SITE_FORM_MAX_DUE_DAYS}
								step={1}
								className="h-8 text-xs"
								value={dueDays}
								disabled={!canWrite}
								placeholder={t("sites.detail.leads.dest.dueDaysHint")}
								onChange={(event) => setDueDays(event.target.value)}
							/>
							<p className="text-xs text-muted-foreground">
								{t("sites.detail.leads.dest.dueDaysHint")}
							</p>
						</div>
					</div>
					<div className="space-y-1.5">
						<Label className="text-xs text-muted-foreground">
							{t("sites.detail.leads.dest.notifyEmails")}
						</Label>
						<Input
							className="h-8 text-xs"
							value={notifyEmails}
							disabled={!canWrite}
							placeholder={t("sites.detail.leads.dest.notifyEmailsHint")}
							onChange={(event) => {
								setNotifyEmails(event.target.value);
								if (mailboxMissing) setMailboxMissing(false);
							}}
						/>
						<p className="text-xs text-muted-foreground">
							{t("sites.detail.leads.dest.notifyEmailsHelp", {
								max: SITE_FORM_MAX_NOTIFY_EMAILS,
							})}
						</p>
						{mailboxMissing && (
							<p className="text-xs text-amber-500">
								{t("sites.detail.leads.dest.notifyMailboxMissing")}
							</p>
						)}
					</div>
				</div>
			)}

			{kind === "lead_task" ? (
				<div className="grid gap-3 sm:grid-cols-2">
					<div className="space-y-1.5">
						<Label className="text-xs text-muted-foreground">
							{t("sites.detail.leads.dest.tags")}
						</Label>
						<Input
							className="h-8 text-xs"
							value={tags}
							disabled={!canWrite}
							placeholder={t("sites.detail.leads.dest.tagsHint")}
							onChange={(event) => setTags(event.target.value)}
						/>
					</div>
					<div className="space-y-1.5">
						<Label className="text-xs text-muted-foreground">
							{t("sites.detail.leads.dest.assignee")}
						</Label>
						<Select
							value={assignee || OWN_PROJECT}
							disabled={!canWrite}
							onValueChange={(value) =>
								setAssignee(!value || value === OWN_PROJECT ? "" : value)
							}
						>
							<SelectTrigger className="h-8 text-xs">
								<SelectValue />
							</SelectTrigger>
							<SelectContent>
								<SelectItem value={OWN_PROJECT}>
									{t("sites.detail.leads.dest.noAssignee")}
								</SelectItem>
								{(membersQuery.data?.items ?? []).map((member) => (
									<SelectItem
										key={member.id}
										value={
											member.user_id ||
											member.agent_id ||
											member.service_account_id ||
											""
										}
									>
										{member.full_name ||
											member.username ||
											member.agent_name ||
											member.id}
									</SelectItem>
								))}
							</SelectContent>
						</Select>
					</div>
				</div>
			) : (
				<div className="space-y-1.5">
					<Label className="text-xs text-muted-foreground">
						{t("sites.detail.leads.dest.node")}
					</Label>
					<Select
						value={nodeId || CREATE_NODE}
						disabled={!canWrite}
						onValueChange={(value) =>
							setNodeId(!value || value === CREATE_NODE ? "" : value)
						}
					>
						<SelectTrigger className="h-8 text-xs">
							<SelectValue />
						</SelectTrigger>
						<SelectContent>
							<SelectItem value={CREATE_NODE}>
								{t("sites.detail.leads.dest.createNode")}
							</SelectItem>
							{(chosenAutomation?.webhook_nodes ?? []).map((node) => (
								<SelectItem key={node.node_id} value={node.node_id}>
									<code className="font-mono text-xs">{node.node_id}</code>
								</SelectItem>
							))}
						</SelectContent>
					</Select>
					<p className="text-xs text-muted-foreground">
						{t("sites.detail.leads.dest.nodeHint")}
					</p>
					{automations.length === 0 && (
						<p className="text-xs text-amber-500">
							{t("sites.detail.leads.dest.noAutomation")}
						</p>
					)}
				</div>
			)}
		</div>
	);
}

// ── The runs ledger ───────────────────────────────────────────────────────────

function FormRuns({
	projectId,
	siteId,
	form,
}: {
	projectId: string;
	siteId: string;
	form: SiteForm;
}) {
	const { t } = useTranslation("projects");
	const { data, isLoading } = useQuery(
		siteFormRunsQueryOptions(projectId, siteId, form.id),
	);
	const runs = data?.items ?? [];
	// A lead filed in another project is still this form's lead, and the ledger is
	// where the owner checks it arrived. The receiver's name comes from the
	// directory the destination panel already warmed; a project no longer listed
	// (left, archived, or simply not readable here) is named by its id.
	const foreignTarget =
		form.destination_kind === "lead_task" &&
		form.target_project_id.length > 0 &&
		form.target_project_id !== projectId;
	const projectsQuery = useQuery({
		...projectsQueryOptions(),
		enabled: foreignTarget,
	});
	const targetName =
		(projectsQuery.data?.items ?? []).find(
			(item) => item.id === form.target_project_id,
		)?.name ?? form.target_project_id;

	return (
		<div className="divide-y divide-border/40">
			{foreignTarget && (
				<p className="px-5 py-2 text-xs text-muted-foreground">
					{t("sites.detail.leads.dest.runsTarget", { project: targetName })}
				</p>
			)}
			{isLoading ? (
				<div className="px-5 py-4">
					<Skeleton className="h-6 w-48 rounded-lg" />
				</div>
			) : runs.length === 0 ? (
				<div className="px-5 py-4">
					<p className="text-sm text-muted-foreground">
						{t("sites.detail.leads.noRuns")}
					</p>
				</div>
			) : (
				<ul className="divide-y divide-border/40">
					{runs.map((run) => (
						<li
							key={run.id}
							className="flex items-center gap-2 px-5 py-2.5 flex-wrap"
						>
							<Badge
								variant="outline"
								className={cn(
									"text-xs font-medium",
									RUN_STATUS_COLORS[run.status],
								)}
							>
								{t(`sites.detail.leads.status.${run.status}`)}
							</Badge>
							<span className="text-xs text-muted-foreground font-mono">
								{run.id.slice(0, 8)}
							</span>
							{run.task_id && (
								<Link
									to="/projects/$projectId/tasks/$taskId"
									params={{
										projectId: form.target_project_id || projectId,
										taskId: run.task_id,
									}}
									className="text-xs text-muted-foreground hover:text-foreground underline underline-offset-2"
								>
									{t("sites.detail.leads.dest.openTask")}
								</Link>
							)}
							<span className="text-xs text-muted-foreground ml-auto">
								{new Date(run.started_at).toLocaleString()}
							</span>
						</li>
					))}
				</ul>
			)}
		</div>
	);
}

// ── New form ──────────────────────────────────────────────────────────────────

function CreateFormDialog({
	projectId,
	siteId,
	open,
	onOpenChange,
	onCreated,
}: {
	projectId: string;
	siteId: string;
	open: boolean;
	onOpenChange: (open: boolean) => void;
	onCreated: (form: SiteForm) => void;
}) {
	const { t } = useTranslation("projects");
	const [slug, setSlug] = useState("");
	const [name, setName] = useState("");

	const createMutation = useMutation({
		meta: { success: "created", subject: "site" },
		mutationFn: () =>
			createSiteForm(projectId, siteId, {
				slug: slug.trim(),
				name: name.trim(),
				// A form needs at least one input to be valid, so it starts with
				// the usual three and the editor rewrites them.
				fields: defaultFields().map((field) => ({
					key: field.key,
					label: field.label,
					type: field.type,
					required: field.required,
				})),
			}),
		onSuccess: (form) => {
			onCreated(form);
			onOpenChange(false);
			setSlug("");
			setName("");
		},
		onError: (error) => notifyError(error),
	});

	const slugValid =
		slug.trim().length === 0 || isValidSiteFormSlug(slug.trim());

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="sm:max-w-md">
				<DialogHeader>
					<DialogTitle>{t("sites.detail.leads.forms.addTitle")}</DialogTitle>
					<DialogDescription>
						{t("sites.detail.leads.forms.addDescription")}
					</DialogDescription>
				</DialogHeader>
				<div className="space-y-3">
					<div className="space-y-1.5">
						<Label className="text-xs text-muted-foreground">
							{t("sites.detail.leads.forms.slug")}
						</Label>
						<Input
							className="h-8 text-xs"
							maxLength={SITE_FORM_SLUG_MAX_LENGTH}
							value={slug}
							placeholder="callback"
							aria-invalid={!slugValid}
							onChange={(event) => setSlug(event.target.value)}
						/>
						<p
							className={cn(
								"text-xs",
								slugValid ? "text-muted-foreground" : "text-destructive",
							)}
						>
							{t("sites.detail.leads.forms.slugHint")}
						</p>
					</div>
					<div className="space-y-1.5">
						<Label className="text-xs text-muted-foreground">
							{t("sites.detail.leads.forms.name")}
						</Label>
						<Input
							className="h-8 text-xs"
							maxLength={SITE_FORM_NAME_MAX_LENGTH}
							value={name}
							placeholder={t("sites.detail.leads.forms.nameHint")}
							onChange={(event) => setName(event.target.value)}
						/>
					</div>
				</div>
				<DialogFooter>
					<Button variant="outline" onClick={() => onOpenChange(false)}>
						{t("sites.detail.leads.close")}
					</Button>
					<Button
						onClick={() => createMutation.mutate()}
						disabled={
							createMutation.isPending || slug.trim().length === 0 || !slugValid
						}
					>
						{createMutation.isPending
							? t("sites.detail.leads.forms.creating")
							: t("sites.detail.leads.forms.add")}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}

const RUN_STATUS_COLORS: Record<string, string> = {
	running: "text-amber-500",
	completed: "text-emerald-500",
	failed: "text-destructive",
};

// The slug shape lives in site-api next to the cap it is checked against; the
// dialog mirrors it so the user hears about a bad slug while still typing.

// buildFormSnippet renders the form for a page outside the site kit: the fields
// the row declares, the two anti-spam inputs the provisioned graph's condition
// nodes read (a hidden honeypot and the fill time), and the webhook URL with the
// token in X-Webhook-Token. The kit's <LeadForm> is the recommended route — this
// is the fallback for a page that cannot import it.
function buildFormSnippet(form: SiteForm, webhookUrl: string): string {
	const url = webhookUrl.length > 0 ? webhookUrl : "YOUR_WEBHOOK_URL";
	const token =
		form.token && form.token.length > 0 ? form.token : "YOUR_WEBHOOK_TOKEN";
	const lines: string[] = [
		`<!-- Paca lead form "${form.slug}": posts to the site's intake webhook.`,
		"     The honeypot and lead_seconds fields are anti-spam checks — keep them hidden. -->",
		"<form data-paca-lead-form>",
	];
	for (const field of form.fields) {
		lines.push(...renderField(field));
	}
	lines.push(
		'  <input type="text" name="honeypot" tabindex="-1" autocomplete="off" aria-hidden="true"',
		'         style="position:absolute;left:-9999px;top:-9999px" />',
		'  <input type="hidden" name="lead_seconds" value="" />',
		`  <button type="submit">${form.submit_label || "Send"}</button>`,
		"</form>",
		"<script>",
		"(function () {",
		'  var form = document.querySelector("[data-paca-lead-form]");',
		"  if (!form) return;",
		"  var startedAt = Date.now();",
		'  form.addEventListener("submit", function (event) {',
		"    event.preventDefault();",
		"    form.querySelector('[name=\"lead_seconds\"]').value = String(Math.round((Date.now() - startedAt) / 1000));",
		"    var data = {};",
		"    new FormData(form).forEach(function (value, key) { data[key] = value; });",
		`    fetch("${url}", {`,
		'      method: "POST",',
		'      headers: { "Content-Type": "application/json", "X-Webhook-Token": "' +
			token +
			'" },',
		"      body: JSON.stringify(data)",
		"    }).then(function (response) {",
		"      form.reset();",
		"      startedAt = Date.now();",
		`      if (response.ok) alert(${JSON.stringify(form.success_text || "Thanks!")});`,
		"    });",
		"  });",
		"})()",
		"</script>",
	);
	return lines.join("\n");
}

// renderField is one input of the raw snippet: a textarea for a long answer, a
// select for a fixed choice, a checkbox for a yes/no, and a typed input for the
// rest (an email or a phone keeps its type so the browser validates it).
function renderField(field: SiteFormField): string[] {
	const required = field.required ? " required" : "";
	const placeholder = field.placeholder
		? ` placeholder="${field.placeholder}"`
		: "";
	const label = `<label>${field.label} `;
	if (field.type === "textarea") {
		return [
			`${label}<textarea name="${field.key}" rows="4"${required}${placeholder}></textarea></label>`,
		];
	}
	if (field.type === "select") {
		const options = (field.options ?? [])
			.map((option) => `<option value="${option}">${option}</option>`)
			.join("");
		return [
			`${label}<select name="${field.key}"${required}>${options}</select></label>`,
		];
	}
	if (field.type === "checkbox") {
		return [
			`<label><input type="checkbox" name="${field.key}"${required} /> ${field.label}</label>`,
		];
	}
	const type = field.type === "text" ? "text" : field.type;
	return [
		`${label}<input type="${type}" name="${field.key}"${required}${placeholder} /></label>`,
	];
}
