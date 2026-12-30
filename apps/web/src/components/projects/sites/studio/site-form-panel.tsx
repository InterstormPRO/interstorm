import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ArrowUpRight, Plus, Trash2, X } from "lucide-react";
import {
	type CSSProperties,
	type ReactNode,
	useEffect,
	useMemo,
	useRef,
	useState,
} from "react";
import { useTranslation } from "react-i18next";

import type { ActiveForm } from "@/components/projects/sites/studio/use-inline-field";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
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
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import {
	SITE_FORM_FIELD_TYPES,
	SITE_FORM_MAX_FIELDS,
	SITE_FORM_NAME_MAX_LENGTH,
	type SiteForm,
	type SiteFormField,
	type SiteFormFieldType,
	type SiteFormInput,
	setSiteFormDestination,
	siteFormDestinationsQueryOptions,
	siteFormsQueryOptions,
	sitesKey,
	updateSiteForm,
} from "@/lib/site-api";

// A form edited where it stands (sites studio plan, stage 4). The kit marks the
// rendered <form> with data-paca-form="<slug>", the injected runtime reports the
// slug ahead of any field marker, and this panel opens over the block: its fields,
// labels and texts are the site's own rows, written through the forms API the
// settings tab uses.
//
// The slug is immutable and the destination is a separate write, exactly as in
// Настройки → Формы — the panel is a second door into one contract, never a second
// source of truth. Where a lead actually goes stays a deliberate, separate save,
// because it re-provisions the form's intake graph and can issue a new token.

const POPOVER_WIDTH = 360;
const POPOVER_ESTIMATED_HEIGHT = 320;

/** The field the panel adds when the owner presses «Добавить поле»: a key the
 * intake accepts and a label the owner has to replace. */
function blankField(existing: SiteFormField[]): SiteFormField {
	const taken = new Set(existing.map((field) => field.key));
	let key = "message";
	let index = 1;
	while (taken.has(key)) {
		key = `field${index}`;
		index += 1;
	}
	return { key, label: "", type: "text", required: false };
}

/** The payload's key rules: a bare lowercase identifier, and never one the
 * anti-spam graph already writes. */
const KEY_PATTERN = /^[a-z][a-z0-9_]*$/;
const RESERVED_KEYS = new Set(["honeypot", "lead_seconds"]);

/** The server's row in the shape the editor writes: a fresh copy every time the
 * panel opens on another form. */
function formToInput(form: SiteForm): SiteFormInput {
	return {
		slug: form.slug,
		name: form.name,
		fields: form.fields.map((field) => ({ ...field })),
		submit_label: form.submit_label,
		success_text: form.success_text,
	};
}

export function SiteFormPanel({
	projectId,
	siteId,
	containerRef,
	active,
	canWrite,
	onSaved,
	onClose,
}: {
	projectId: string;
	siteId: string;
	/** The preview column's box, which the panel is positioned inside. */
	containerRef: React.RefObject<HTMLDivElement | null>;
	active: ActiveForm | null;
	canWrite: boolean;
	/** After a save: the kit rewrote forms.json, so the frame has to repaint. */
	onSaved: () => void;
	onClose: () => void;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const popoverRef = useRef<HTMLDivElement | null>(null);
	const [box, setBox] = useState({ width: 0, height: 0 });

	const formsQuery = useQuery({
		...siteFormsQueryOptions(projectId, siteId),
		enabled: Boolean(active),
	});
	const forms = useMemo(() => formsQuery.data ?? [], [formsQuery.data]);
	const form = useMemo(
		() =>
			active ? forms.find((item) => item.slug === active.form) : undefined,
		[active, forms],
	);

	// The edit is an override of the server's row, keyed by the form it belongs to —
	// the same shape the field popover uses: another block starts from the database's
	// copy, while a refused save keeps what the owner typed.
	const [draft, setDraft] = useState<{
		formId: string;
		input: SiteFormInput;
	} | null>(null);
	const edit = useMemo(
		() =>
			!form
				? null
				: draft && draft.formId === form.id
					? draft.input
					: formToInput(form),
		[draft, form],
	);
	const editInput = (next: SiteFormInput) => {
		if (form) setDraft({ formId: form.id, input: next });
	};

	// The panel is measured against the frame column, the same way the field
	// editor is: the flip above/below depends on how much preview is on screen.
	useEffect(() => {
		const el = containerRef.current;
		if (!el) return;
		const measure = () =>
			setBox({ width: el.clientWidth, height: el.clientHeight });
		measure();
		const observer = new ResizeObserver(measure);
		observer.observe(el);
		return () => observer.disconnect();
	}, [containerRef]);

	// The frame reports a click that misses every marker, but a click on the chat or
	// the header never reaches it, so the panel watches its own outside clicks too.
	useEffect(() => {
		if (!active) return;
		const onPointerDown = (event: PointerEvent) => {
			const target = event.target as Node | null;
			if (target && popoverRef.current?.contains(target)) return;
			onClose();
		};
		const onKeyDown = (event: KeyboardEvent) => {
			if (event.key === "Escape") onClose();
		};
		document.addEventListener("pointerdown", onPointerDown, true);
		document.addEventListener("keydown", onKeyDown);
		return () => {
			document.removeEventListener("pointerdown", onPointerDown, true);
			document.removeEventListener("keydown", onKeyDown);
		};
	}, [active, onClose]);

	const saveMutation = useMutation({
		meta: { success: "updated", subject: "site", silent: true },
		mutationFn: () => {
			if (!form || !edit) throw new Error("no form");
			return updateSiteForm(projectId, siteId, form.id, edit);
		},
		onSuccess: () => {
			// forms.json is a workspace file the kit rewrote, so both the studio's
			// reads and the publish queue have a change to catch up with.
			void queryClient.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "forms"],
			});
			void queryClient.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "publish-status"],
			});
			void queryClient.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "pages"],
			});
			onSaved();
			onClose();
		},
	});

	if (!active) return null;

	const invalidKey =
		edit?.fields.some(
			(field) => !KEY_PATTERN.test(field.key) || RESERVED_KEYS.has(field.key),
		) ?? false;
	const emptyLabel = edit?.fields.some((field) => !field.label.trim()) ?? false;
	const overLimit = (edit?.fields.length ?? 0) > SITE_FORM_MAX_FIELDS;
	const canSave =
		canWrite &&
		Boolean(form && edit) &&
		!saveMutation.isPending &&
		!invalidKey &&
		!overLimit &&
		// An unnamed form is a row the schema refuses, so «Сохранить» waits for one
		// change worth sending.
		(edit?.name.trim().length ?? 0) > 0 &&
		!emptyLabel;

	const style: CSSProperties = {
		width: POPOVER_WIDTH,
		maxHeight: box.height > 0 ? box.height - 16 : "calc(100% - 16px)",
	};
	if (active.rect && box.width > 0) {
		const rect = active.rect;
		style.left = Math.min(
			Math.max(8, rect.x),
			Math.max(8, box.width - POPOVER_WIDTH - 8),
		);
		if (rect.y + rect.height + 8 + POPOVER_ESTIMATED_HEIGHT <= box.height) {
			style.top = rect.y + rect.height + 8;
		} else {
			style.bottom = Math.max(8, box.height - rect.y + 8);
		}
	} else {
		style.top = 12;
		style.right = 12;
	}

	// The forms API refuses a save with codes the panel can name; anything else is
	// reported as a failed save rather than as a mystery.
	const saveErrorLabel = saveMutation.error
		? (() => {
				switch (getApiErrorCode(saveMutation.error)) {
					case ApiErrorCode.SiteFormFieldInvalid:
						return t("sites.studio.form.errorFields");
					case ApiErrorCode.SiteFormLimitReached:
						return t("sites.detail.leads.forms.maxReached", {
							count: SITE_FORM_MAX_FIELDS,
						});
					case ApiErrorCode.SiteNotReady:
						return t("sites.studio.form.errorNotReady");
					default:
						return t("sites.studio.form.saveFailed");
				}
			})()
		: null;

	return (
		<div
			ref={popoverRef}
			role="dialog"
			aria-label={t("sites.studio.form.title")}
			style={style}
			className="absolute z-20 flex flex-col gap-3 overflow-y-auto rounded-xl border border-border/70 bg-card p-3 shadow-xl"
		>
			<div className="flex items-start gap-2">
				<div className="min-w-0 flex-1">
					<p className="text-sm font-medium truncate">
						{form?.name || t("sites.studio.form.title")}
					</p>
					<p className="text-[11px] font-mono text-muted-foreground truncate">
						{active.form}
					</p>
				</div>
				<Button
					variant="ghost"
					size="icon"
					className="size-6 shrink-0 text-muted-foreground hover:text-foreground"
					title={t("sites.studio.inline.close")}
					aria-label={t("sites.studio.inline.close")}
					onClick={onClose}
				>
					<X className="size-3.5" />
				</Button>
			</div>

			{formsQuery.isPending ? (
				<div className="flex items-center gap-2 text-xs text-muted-foreground">
					<Spinner aria-hidden="true" className="size-3.5" />
					{t("sites.studio.form.loading")}
				</div>
			) : formsQuery.isError ? (
				<p className="text-xs text-destructive">
					{t("sites.studio.form.loadFailed")}
				</p>
			) : !form || !edit ? (
				// The page renders a slug the site no longer has: the kit writes the
				// block from forms.json, so an orphan marker is a stale build rather
				// than a form to edit.
				<p className="text-xs text-muted-foreground">
					{t("sites.studio.form.notFound")}
				</p>
			) : (
				<>
					<p className="text-xs text-muted-foreground">
						{t("sites.studio.form.hint")}
					</p>

					<Field
						id={`${active.form}-name`}
						label={t("sites.detail.leads.forms.name")}
					>
						<Input
							id={`${active.form}-name`}
							value={edit.name}
							maxLength={SITE_FORM_NAME_MAX_LENGTH}
							disabled={!canWrite}
							onChange={(event) =>
								editInput({ ...edit, name: event.target.value })
							}
						/>
					</Field>

					<div className="space-y-2">
						<p className="text-xs font-medium">
							{t("sites.detail.leads.forms.fields")}
						</p>
						{edit.fields.length === 0 && (
							<p className="text-xs text-muted-foreground">
								{t("sites.detail.leads.forms.noFields")}
							</p>
						)}
						{edit.fields.map((field, index) => (
							<FormRow
								// A row is keyed by its position, not its key: the owner is
								// editing that very string.
								// biome-ignore lint/suspicious/noArrayIndexKey: rows are positional
								key={index}
								field={field}
								index={index}
								disabled={!canWrite}
								onChange={(next) =>
									editInput({
										...edit,
										fields: edit.fields.map((item, at) =>
											at === index ? next : item,
										),
									})
								}
								onRemove={() =>
									editInput({
										...edit,
										fields: edit.fields.filter((_, at) => at !== index),
									})
								}
							/>
						))}
						<div className="flex items-center justify-between gap-2">
							<Button
								size="sm"
								variant="outline"
								disabled={
									!canWrite || edit.fields.length >= SITE_FORM_MAX_FIELDS
								}
								onClick={() =>
									editInput({
										...edit,
										fields: [...edit.fields, blankField(edit.fields)],
									})
								}
							>
								<Plus className="size-3.5 mr-1.5" />
								{t("sites.detail.leads.forms.addField")}
							</Button>
							{edit.fields.length >= SITE_FORM_MAX_FIELDS && (
								<span className="text-[11px] text-muted-foreground">
									{t("sites.detail.leads.forms.maxReached", {
										count: SITE_FORM_MAX_FIELDS,
									})}
								</span>
							)}
						</div>
						{invalidKey && (
							<p className="text-xs text-destructive">
								{t("sites.studio.form.badKey")}
							</p>
						)}
						{emptyLabel && (
							<p className="text-xs text-destructive">
								{t("sites.studio.form.emptyLabel")}
							</p>
						)}
					</div>

					<div className="grid gap-2">
						<Field
							id={`${active.form}-submit`}
							label={t("sites.detail.leads.forms.submitLabel")}
							hint={t("sites.detail.leads.forms.submitLabelHint")}
						>
							<Input
								id={`${active.form}-submit`}
								value={edit.submit_label}
								disabled={!canWrite}
								onChange={(event) =>
									editInput({ ...edit, submit_label: event.target.value })
								}
							/>
						</Field>
						<Field
							id={`${active.form}-success`}
							label={t("sites.detail.leads.forms.successText")}
							hint={t("sites.detail.leads.forms.successTextHint")}
						>
							<Input
								id={`${active.form}-success`}
								value={edit.success_text}
								disabled={!canWrite}
								onChange={(event) =>
									editInput({ ...edit, success_text: event.target.value })
								}
							/>
						</Field>
					</div>

					{saveErrorLabel && (
						<p className="text-xs text-destructive">{saveErrorLabel}</p>
					)}

					<div className="flex items-center justify-between gap-2">
						<Link
							to="/projects/$projectId/sites/$siteId/settings"
							params={{ projectId, siteId }}
							search={{ tab: "forms" }}
							className="inline-flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground transition-colors"
						>
							<ArrowUpRight className="size-3.5" />
							{t("sites.studio.form.allLeads")}
						</Link>
						<Button
							size="sm"
							disabled={!canSave}
							onClick={() => saveMutation.mutate()}
						>
							{saveMutation.isPending ? (
								<Spinner aria-hidden="true" className="mr-1.5 size-3.5" />
							) : null}
							{saveMutation.isPending
								? t("sites.detail.leads.forms.saving")
								: t("sites.detail.leads.forms.save")}
						</Button>
					</div>

					{/* The destination is the second save: it moves the intake graph and
					    can issue a token the live page is still using. */}
					<FormDestination
						projectId={projectId}
						siteId={siteId}
						form={form}
						canWrite={canWrite}
						onSaved={onSaved}
					/>
				</>
			)}
		</div>
	);
}

// ── One field row ─────────────────────────────────────────────────────────────

function FormRow({
	field,
	index,
	disabled,
	onChange,
	onRemove,
}: {
	field: SiteFormField;
	index: number;
	disabled: boolean;
	onChange: (next: SiteFormField) => void;
	onRemove: () => void;
}) {
	const { t } = useTranslation("projects");
	// Options only mean something to a select, and the service drops them for any
	// other type, so the row hides what the form would not render.
	const needsOptions = field.type === "select";
	return (
		<div className="rounded-lg border border-border/60 px-2.5 py-2 space-y-2">
			<div className="flex items-center gap-2">
				<Input
					aria-label={t("sites.detail.leads.forms.fieldKey")}
					value={field.key}
					disabled={disabled}
					className="h-7 flex-1 font-mono text-xs"
					placeholder={t("sites.detail.leads.forms.fieldKey")}
					onChange={(event) =>
						onChange({ ...field, key: event.target.value.trim() })
					}
				/>
				<Select
					value={field.type}
					disabled={disabled}
					onValueChange={(value) =>
						onChange({
							...field,
							type: (value as SiteFormFieldType) ?? "text",
							...(value === "select" && !field.options?.length
								? { options: [""] }
								: {}),
						})
					}
				>
					<SelectTrigger className="h-7 w-28 text-xs">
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
				<Button
					variant="ghost"
					size="icon"
					className="size-6 shrink-0 text-muted-foreground hover:text-destructive"
					title={t("sites.detail.leads.forms.removeField")}
					aria-label={`${t("sites.detail.leads.forms.removeField")} ${index + 1}`}
					disabled={disabled}
					onClick={onRemove}
				>
					<Trash2 className="size-3.5" />
				</Button>
			</div>
			<Input
				aria-label={t("sites.detail.leads.forms.fieldLabel")}
				value={field.label}
				disabled={disabled}
				placeholder={t("sites.detail.leads.forms.fieldLabel")}
				onChange={(event) => onChange({ ...field, label: event.target.value })}
			/>
			{needsOptions && (
				<Input
					aria-label={t("sites.detail.leads.forms.optionsHint")}
					value={(field.options ?? []).join(", ")}
					disabled={disabled}
					placeholder={t("sites.detail.leads.forms.optionsHint")}
					onChange={(event) =>
						onChange({
							...field,
							options: event.target.value
								.split(",")
								.map((option) => option.trim())
								.filter((option) => option.length > 0),
						})
					}
				/>
			)}
			<label className="flex items-center gap-2 text-xs text-muted-foreground">
				<Checkbox
					checked={field.required === true}
					disabled={disabled}
					onCheckedChange={(checked) =>
						onChange({ ...field, required: checked === true })
					}
				/>
				{t("sites.detail.leads.forms.required")}
			</label>
		</div>
	);
}

// ── The destination, in the panel's own compact shape ─────────────────────────

function FormDestination({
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
	const queryClient = useQueryClient();
	const destinationsQuery = useQuery(
		siteFormDestinationsQueryOptions(projectId, siteId),
	);
	const automations = destinationsQuery.data ?? [];
	const [kind, setKind] = useState(form.destination_kind);
	const [automationId, setAutomationId] = useState(form.automation_id ?? "");
	// The row is the source of truth: a save that re-provisioned the intake changes
	// what the picker should show, and the panel follows it.
	useEffect(() => {
		setKind(form.destination_kind);
		setAutomationId(form.automation_id ?? "");
	}, [form.destination_kind, form.automation_id]);

	const saveMutation = useMutation({
		meta: { success: "updated", subject: "site", silent: true },
		mutationFn: () =>
			setSiteFormDestination(projectId, siteId, form.id, {
				kind,
				// An empty automation means "make one": the service provisions the
				// form's own webhook node, which is what a fresh site needs.
				...(kind === "automation" && automationId
					? { automation_id: automationId }
					: {}),
				// This panel switches the destination kind only; the lead routing set up
				// on the leads tab belongs to the form, so re-saving a lead_task
				// destination carries it instead of silently pulling the leads home.
				...(kind === "lead_task" && form.lead_project_id
					? { project_id: form.lead_project_id }
					: {}),
			}),
		onSuccess: () => {
			void queryClient.invalidateQueries({
				queryKey: [...sitesKey(projectId), siteId, "forms"],
			});
			onSaved();
		},
	});

	return (
		<div className="space-y-2 border-t border-border/60 pt-3">
			<p className="text-xs font-medium">
				{t("sites.detail.leads.dest.title")}
			</p>
			<div className="grid gap-2">
				<Select
					value={kind}
					disabled={!canWrite}
					onValueChange={(value) =>
						setKind(value as SiteForm["destination_kind"])
					}
				>
					<SelectTrigger className="h-7 text-xs">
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
				{kind === "automation" && (
					<Select
						value={automationId || PENDING}
						disabled={!canWrite}
						onValueChange={(value) =>
							setAutomationId(!value || value === PENDING ? "" : value)
						}
					>
						<SelectTrigger className="h-7 text-xs">
							<SelectValue />
						</SelectTrigger>
						<SelectContent>
							<SelectItem value={PENDING}>
								{t("sites.detail.leads.dest.createAutomation")}
							</SelectItem>
							{automations.map((option) => (
								<SelectItem
									key={option.automation_id}
									value={option.automation_id}
								>
									{option.name}
								</SelectItem>
							))}
						</SelectContent>
					</Select>
				)}
			</div>
			<div className="flex items-center justify-between gap-2">
				{/* The form posts nowhere until a destination exists, and the row says so
				    rather than letting a live form collect leads into silence. */}
				<span className="text-[11px] text-muted-foreground">
					{form.destination_kind === "lead_task" && !form.inbox_task_id
						? t("sites.detail.leads.dest.unset")
						: t("sites.studio.form.destinationNote")}
				</span>
				<Button
					size="sm"
					variant="outline"
					disabled={!canWrite || saveMutation.isPending}
					onClick={() => saveMutation.mutate()}
				>
					{saveMutation.isPending
						? t("sites.detail.leads.dest.saving")
						: t("sites.detail.leads.dest.save")}
				</Button>
			</div>
		</div>
	);
}

/** Sentinel for "nothing picked yet": a Select cannot hold an empty string. */
const PENDING = "__pending__";

function Field({
	id,
	label,
	hint,
	children,
}: {
	id: string;
	label: string;
	hint?: string;
	children: ReactNode;
}) {
	return (
		<div className="space-y-1">
			<Label htmlFor={id} className="text-xs text-muted-foreground">
				{label}
			</Label>
			{children}
			{hint && <p className="text-[11px] text-muted-foreground">{hint}</p>}
		</div>
	);
}
