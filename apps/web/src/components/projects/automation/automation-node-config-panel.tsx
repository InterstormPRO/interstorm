import {
	useInfiniteQuery,
	useQueries,
	useQuery,
	useQueryClient,
} from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
	ArrowUp,
	ChevronDown,
	ChevronRight,
	Copy,
	ExternalLink,
	FolderOpen,
	KeyRound,
	Plus,
	Search,
	ShieldAlert,
	Trash2,
	X,
} from "lucide-react";
import { useEffect, useId, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { HttpSecretDialog } from "@/components/admin/settings/HttpSecretDialog";
import { sandboxUnavailableHintKey } from "@/components/projects/agents/code-interpreter";
import {
	getImportanceBucket,
	IMPORTANCE_BUCKET_VALUES,
	PRIORITY_LEVELS,
} from "@/components/projects/interactions/priority";
import { InlineNotice } from "@/components/shared/inline-notice";
import { MemberSelect } from "@/components/shared/member-select";
import { SprintSelect } from "@/components/shared/sprint-select";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import {
	DropdownMenu,
	DropdownMenuContent,
	DropdownMenuItem,
	DropdownMenuSeparator,
	DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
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
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { useProjectPermissions } from "@/hooks/use-project-permissions";
import { useTaskPickerSearch } from "@/hooks/use-task-picker-search";
import { useAgentDirectory } from "@/lib/agent-directory";
import { currentUserQueryOptions } from "@/lib/auth-api";
import {
	ACTION_TYPES,
	type ActionConfig,
	type AutomationNode,
	CHANGED_FIELDS,
	type ChangedField,
	CLEARABLE_FIELDS,
	CONDITION_NODE_TYPE,
	type ConditionBranch,
	type ConditionConfig,
	type ConditionField,
	type ConditionLeaf,
	type ConditionOperator,
	DEFAULT_JEV_CONFIDENCE_THRESHOLD,
	DEFAULT_JEV_NOUL_THRESHOLD,
	DOCAUTO_SEND_SOURCES,
	DOCAUTO_STRATEGIES,
	type DocautoExtractionStrategy,
	type DocautoSendSource,
	DYNAMIC_FIELD_SOURCES,
	type DynamicValue,
	generateWebhookToken,
	IDEMPOTENCY_KEY_MAX,
	INPUT_FIELD_TYPES,
	type InputFieldType,
	isLiteralCredentialHeader,
	JEV_ANSWER_TYPES,
	JEV_CONDITION_NODE_TYPE,
	type JevAnswerType,
	type JevConditionConfig,
	LINK_TYPES,
	type LinkType,
	MAIL_WAIT_MINUTES_MAX,
	MAIL_WAIT_NODE_TYPE,
	MAX_TRIGGER_INPUT_FIELDS,
	MULTI_VALUED_TARGET_KINDS,
	type NotifyRecipient,
	type PluginNodeConfigSchema,
	type PluginNodeConfigSchemaProperty,
	RESERVED_EVENT_FIELD_KEYS,
	type TaskFieldUpdate,
	type TaskTarget,
	type TaskTargetKind,
	TRIGGER_TYPES,
	type TriggerConfig,
	type TriggerInputField,
	webhookTokenKey,
	webhookTokenQueryOptions,
} from "@/lib/automation-api";
import { copyToClipboard } from "@/lib/clipboard";
import { type DocautoForm, docautoFormsQueryOptions } from "@/lib/docauto-api";
import {
	DRIVE_EXTENSIONS_MAX,
	DRIVE_MAX_FILE_MB_DEFAULT,
	DRIVE_MAX_FILE_MB_LIMIT,
	DRIVE_PORTION_DEFAULT,
	DRIVE_PORTION_MAX,
	type DriveAccessMode,
	type DriveAccessQuery,
	driveAccountsQueryOptions,
	driveBrowseQueryOptions,
	driveConnectionsQueryOptions,
} from "@/lib/drive-api";
import {
	type HttpSecret,
	httpSecretsQueryOptions,
	isSecretRef,
} from "@/lib/http-secrets-api";
import {
	type Task,
	taskQueryOptions,
	tasksPickerInfiniteQueryOptions,
} from "@/lib/interaction-api";
import {
	MAIL_ADDRESS_MAX,
	MAIL_IDEMPOTENCY_KEY_MAX,
	MAIL_SUBJECT_MAX,
	mailboxesQueryOptions,
} from "@/lib/mail-api";
import { useMemberDirectory } from "@/lib/member-directory";
import {
	type CustomFieldDefinition,
	type ProjectCrossAccessTarget,
	projectCrossAccessTargetsQueryOptions,
	type TaskStatus,
	type TaskType,
} from "@/lib/project-api";
import {
	browserTimezone,
	type CronSchedule,
	defaultSchedule,
	validateSchedule,
} from "@/lib/schedule-next";
import { createLoadMoreScrollHandler } from "@/lib/scroll-pagination";
import { cn } from "@/lib/utils";
import { ScheduleBuilder } from "./automation-schedule-editor";

interface AutomationNodeConfigPanelProps {
	node: AutomationNode;
	projectId: string;
	automationId: string;
	statuses: TaskStatus[];
	customFields: CustomFieldDefinition[];
	taskTypes: TaskType[];
	canEdit: boolean;
	onSave: (config: Record<string, unknown>) => void;
	onClose: () => void;
	onRemove: () => void;
	saving?: boolean;
	/** Human-readable label for a plugin-contributed node type, from the
	 * plugin's own manifest — used instead of an i18n lookup when the
	 * node's type isn't one of the built-ins. */
	pluginLabel?: string;
	/** JSON Schema for a plugin-contributed node type's config, from the
	 * plugin's own manifest (plugin.json's
	 * automation.{triggers,conditions,actions}[].configSchema). When
	 * present with properties, drives SchemaConfigForm's UI-field
	 * rendering instead of GenericConfigForm's raw JSON textarea. */
	pluginConfigSchema?: PluginNodeConfigSchema;
}

function taskLabel(task: Task): string {
	return `#${task.task_number} ${task.title}`;
}

// <input type="date"> exchanges bare "YYYY-MM-DD" values, but every date
// leaving this form (start_date/due_date on a condition leaf or an
// update_task field) is stored as RFC 3339 — matching how dates travel
// everywhere else in this API (see compareTimePtr's doc comment in
// condition.go) and the same convention task-detail/property-field/
// helpers.ts's toISODate uses for the task detail page's own date editor.
function toDateInputValue(iso?: string): string {
	return iso ? iso.slice(0, 10) : "";
}
function fromDateInputValue(value: string): string {
	return value ? `${value}T00:00:00Z` : "";
}

// Field choices for a condition leaf's Select — matches the domain's Field
// enum in condition.go. Plugin-contributed conditions are their own
// standalone condition node type (see AutomationNodeConfigPanel's dispatch
// on node.type), not a leaf field choice here.
// Ordered to match how these fields read on the task itself — title first
// (what a task is), then status/type/assignee (classification & ownership),
// importance/story_points (planning), tags, reporter, sprint/epic
// (organization), the two dates, and custom_field last since it's the
// generic catch-all that needs a second field_key picker. The run-scoped
// groups follow: the sprint fields, then the document fields, then the fields
// an external activation carried (also picked by key, see event_field below).
const CONDITION_FIELDS: ConditionField[] = [
	"title",
	"status_id",
	"task_type_id",
	"assignee_ids",
	"importance",
	"story_points",
	"tags",
	"reporter_id",
	"sprint_id",
	"parent_task_id",
	"start_date",
	"due_date",
	"child_count",
	"custom_field",
	"sprint_name",
	"sprint_status",
	"sprint_goal",
	"sprint_start_date",
	"sprint_end_date",
	"docauto_status",
	"docauto_issue_count",
	"docauto_disagreement_count",
	"event_field",
];

// SPRINT_CONDITION_FIELDS evaluate against the walk's current sprint (set
// directly by a sprint_* trigger, or resolved via a task's own sprint_id)
// rather than the task — mirrors IsSprintField in domain/automation/condition.go.
const SPRINT_CONDITION_FIELDS: ConditionField[] = [
	"sprint_name",
	"sprint_status",
	"sprint_goal",
	"sprint_start_date",
	"sprint_end_date",
];

// DOCAUTO_CONDITION_FIELDS evaluate against the document the run's blocks
// produced (the published docauto.* values) rather than the task — mirrors
// IsDocautoField in domain/automation/condition.go. This is the branch behind
// "the document is clean → send it on / it has problems → tag someone".
const DOCAUTO_CONDITION_FIELDS: ConditionField[] = [
	"docauto_status",
	"docauto_issue_count",
	"docauto_disagreement_count",
];

// EVENT_CONDITION_FIELDS evaluate against the fields the external activation
// carried (its leaf field_key names one of the trigger's declared input_fields)
// rather than the task — mirrors IsEventField in domain/automation/condition.go.
// Like the two groups above, these have no task to point a Target picker at.
const EVENT_CONDITION_FIELDS: ConditionField[] = ["event_field"];

// The document statuses a docauto condition can compare against — the
// values of docauto's DocumentStatus.
const DOCAUTO_STATUSES = [
	"parsed",
	"review_required",
	"approved",
	"filled",
	"failed",
	"disputed",
] as const;

// Mirrors validOperatorsByField in domain/automation/condition.go exactly —
// keep the two in sync.
const OPERATORS_BY_FIELD: Record<ConditionField, ConditionOperator[]> = {
	status_id: ["equals", "not_equals", "is_empty", "is_not_empty"],
	task_type_id: ["equals", "not_equals", "is_empty", "is_not_empty"],
	importance: ["equals", "not_equals", "greater_than", "less_than"],
	assignee_ids: ["contains", "not_equals", "is_empty", "is_not_empty"],
	tags: ["contains", "not_equals", "is_empty", "is_not_empty"],
	custom_field: [
		"equals",
		"not_equals",
		"is_empty",
		"is_not_empty",
		"greater_than",
		"less_than",
	],
	title: ["equals", "not_equals", "contains", "is_empty", "is_not_empty"],
	story_points: [
		"equals",
		"not_equals",
		"greater_than",
		"less_than",
		"is_empty",
		"is_not_empty",
	],
	sprint_id: ["equals", "not_equals", "is_empty", "is_not_empty"],
	parent_task_id: ["equals", "not_equals", "is_empty", "is_not_empty"],
	child_count: ["equals", "not_equals", "greater_than", "less_than"],
	reporter_id: ["equals", "not_equals", "is_empty", "is_not_empty"],
	start_date: [
		"equals",
		"not_equals",
		"greater_than",
		"less_than",
		"is_empty",
		"is_not_empty",
	],
	due_date: [
		"equals",
		"not_equals",
		"greater_than",
		"less_than",
		"is_empty",
		"is_not_empty",
	],
	sprint_name: ["equals", "not_equals", "contains", "is_empty", "is_not_empty"],
	sprint_status: ["equals", "not_equals"],
	sprint_goal: ["equals", "not_equals", "contains", "is_empty", "is_not_empty"],
	sprint_start_date: [
		"equals",
		"not_equals",
		"greater_than",
		"less_than",
		"is_empty",
		"is_not_empty",
	],
	sprint_end_date: [
		"equals",
		"not_equals",
		"greater_than",
		"less_than",
		"is_empty",
		"is_not_empty",
	],
	docauto_status: ["equals", "not_equals", "is_empty", "is_not_empty"],
	docauto_issue_count: [
		"equals",
		"not_equals",
		"greater_than",
		"less_than",
		"is_empty",
		"is_not_empty",
	],
	docauto_disagreement_count: [
		"equals",
		"not_equals",
		"greater_than",
		"less_than",
		"is_empty",
		"is_not_empty",
	],
	// Event values reach the walk as strings, so comparison behaves like
	// custom_field: text for equals/not_equals/contains, numeric when both
	// sides parse as numbers (see ConditionLeaf.EvaluateEvent).
	event_field: [
		"equals",
		"not_equals",
		"contains",
		"greater_than",
		"less_than",
		"is_empty",
		"is_not_empty",
	],
};

// UpdatableField enumerates every TaskFieldUpdate key with an editor in
// this form — the same set the "add field" picker offers. Ordered to match
// CONDITION_FIELDS above for a consistent field-picking experience across
// conditions and actions.
type UpdatableField = Exclude<
	keyof TaskFieldUpdate,
	"tags_mode" | "assignees_mode" | "clear" | "dynamic"
>;

// How a field row applies its value. "set" is the plain fixed value (for the
// tags / assignee lists it replaces the whole list); add / remove edit the
// list in place; clear empties the field; task / parent / now compute the
// value when the automation runs (see DynamicValue).
type FieldOp = "set" | "add" | "remove" | "clear" | "task" | "parent" | "now";

const DATE_FIELDS: UpdatableField[] = ["start_date", "due_date"];

function fieldOpsFor(key: UpdatableField, isCreate: boolean): FieldOp[] {
	const ops: FieldOp[] = ["set"];
	if (!isCreate && (key === "tags" || key === "assignee_ids")) {
		ops.push("add", "remove");
	}
	if (!isCreate && (CLEARABLE_FIELDS as readonly string[]).includes(key)) {
		ops.push("clear");
	}
	if (DYNAMIC_FIELD_SOURCES[key]) {
		ops.push("task", "parent");
		if (DATE_FIELDS.includes(key)) ops.push("now");
	}
	return ops;
}

interface ParsedFieldConfig {
	fields: TaskFieldUpdate;
	enabled: Set<UpdatableField>;
	ops: Partial<Record<UpdatableField, FieldOp>>;
	dyn: Partial<Record<UpdatableField, DynamicValue>>;
}

// Splits a stored update_task / create_task config into the editor's state:
// the fixed values, which fields have a row, and each row's operation.
function parseFieldConfig(
	cfg: (TaskFieldUpdate & { link?: unknown }) | undefined,
	isCreate: boolean,
): ParsedFieldConfig {
	const { clear, dynamic, tags_mode, assignees_mode, link, ...fixed } =
		cfg ?? {};
	void link;
	const fields = fixed as TaskFieldUpdate;
	const enabled = new Set<UpdatableField>(
		(Object.keys(fields) as UpdatableField[]).filter(
			(k) => fields[k] !== undefined,
		),
	);
	const ops: ParsedFieldConfig["ops"] = {};
	const dyn: ParsedFieldConfig["dyn"] = {};
	for (const f of clear ?? []) {
		enabled.add(f as UpdatableField);
		ops[f as UpdatableField] = "clear";
	}
	for (const [f, dv] of Object.entries(dynamic ?? {})) {
		enabled.add(f as UpdatableField);
		ops[f as UpdatableField] = dv.source;
		dyn[f as UpdatableField] = dv;
	}
	if (tags_mode && tags_mode !== "set") ops.tags = tags_mode;
	if (assignees_mode && assignees_mode !== "set") {
		ops.assignee_ids = assignees_mode;
	}
	if (isCreate) enabled.add("title");
	return { fields, enabled, ops, dyn };
}

// The inverse of parseFieldConfig: the config to store for the rows the user
// has added.
function buildFieldConfig(
	state: ParsedFieldConfig,
	order: UpdatableField[],
): TaskFieldUpdate {
	const out: TaskFieldUpdate = {};
	const clear: string[] = [];
	const dynamic: Record<string, DynamicValue> = {};
	for (const key of order) {
		if (!state.enabled.has(key)) continue;
		const op = state.ops[key] ?? "set";
		if (op === "clear") {
			clear.push(key);
		} else if (op === "task" || op === "parent" || op === "now") {
			const dv: DynamicValue = { source: op };
			const d = state.dyn[key];
			if (d?.field && d.field !== key && op !== "now") dv.field = d.field;
			if (d?.offset_days) dv.offset_days = d.offset_days;
			dynamic[key] = dv;
		} else {
			// biome-ignore lint/suspicious/noExplicitAny: TaskFieldUpdate values are heterogeneous per key
			(out as any)[key] = state.fields[key];
			if (key === "tags" && op !== "set") out.tags_mode = op;
			if (key === "assignee_ids" && op !== "set") out.assignees_mode = op;
		}
	}
	if (clear.length > 0) out.clear = clear;
	if (Object.keys(dynamic).length > 0) out.dynamic = dynamic;
	return out;
}

// True once a row has something to save: a value for a "set"/"add"/"remove"
// row, or just the operation for clear / dynamic ones.
function fieldRowComplete(state: ParsedFieldConfig, key: UpdatableField) {
	const op = state.ops[key] ?? "set";
	if (op !== "set" && op !== "add" && op !== "remove") return true;
	const v = state.fields[key];
	if (Array.isArray(v)) return v.length > 0;
	return v !== undefined && v !== "";
}
const FIELD_UPDATE_ORDER: UpdatableField[] = [
	"title",
	"status_id",
	"task_type_id",
	"assignee_ids",
	"importance",
	"story_points",
	"tags",
	"reporter_id",
	"sprint_id",
	"parent_task_id",
	"start_date",
	"due_date",
	"description",
	"custom_fields",
];

// create_task offers every update_task field except parent_task_id (the new
// task's parent is always the target).
const CREATE_FIELD_ORDER: UpdatableField[] = FIELD_UPDATE_ORDER.filter(
	(k) => k !== "parent_task_id",
);

// Fields whose value names something that lives inside one project — a status, a
// task type, a sprint, a member, a custom field definition. Every picker in this
// panel lists the site's own project, so none of them can be carried to a foreign
// create_task destination; the server checks the same thing on save
// (assertStatusInProject / assertMemberInProject) and refuses the node.
const DESTINATION_BOUND_FIELDS: UpdatableField[] = [
	"task_type_id",
	"status_id",
	"sprint_id",
	"assignee_ids",
	"reporter_id",
	"custom_fields",
];

// The description is stored as BlockNote JSON (one paragraph block per line);
// the editor here is plain text, so convert both ways.
function plainTextToBlocks(text: string): unknown[] | undefined {
	if (text.trim() === "") return undefined;
	return text.split("\n").map((line) => ({
		type: "paragraph",
		content: line ? [{ type: "text", text: line, styles: {} }] : [],
	}));
}

function blocksToPlainText(blocks: unknown): string {
	if (!Array.isArray(blocks)) return "";
	return blocks
		.map((b) => {
			const content = (b as { content?: unknown }).content;
			return Array.isArray(content)
				? content.map((c) => (c as { text?: string }).text ?? "").join("")
				: "";
		})
		.join("\n");
}

export function AutomationNodeConfigPanel({
	node,
	projectId,
	automationId,
	statuses,
	customFields,
	taskTypes,
	canEdit,
	onSave,
	onClose,
	onRemove,
	saving,
	pluginLabel,
	pluginConfigSchema,
}: AutomationNodeConfigPanelProps) {
	const { t } = useTranslation("projects");
	const [removeOpen, setRemoveOpen] = useState(false);

	const isBuiltinTrigger = (TRIGGER_TYPES as readonly string[]).includes(
		node.type,
	);
	const isBuiltinAction = (ACTION_TYPES as readonly string[]).includes(
		node.type,
	);
	const isBuiltinCondition = node.type === CONDITION_NODE_TYPE;
	const isJevCondition = node.type === JEV_CONDITION_NODE_TYPE;

	if (node.kind === "trigger") {
		return (
			<Panel
				title={
					isBuiltinTrigger
						? t(
								`automation.triggerTypes.${node.type as (typeof TRIGGER_TYPES)[number]}`,
							)
						: (pluginLabel ?? node.type)
				}
				kind="trigger"
				canEdit={canEdit}
				onClose={onClose}
				onRemoveClick={() => setRemoveOpen(true)}
			>
				{isBuiltinTrigger ? (
					<TriggerConfigForm
						type={node.type}
						config={node.config as TriggerConfig}
						projectId={projectId}
						automationId={automationId}
						nodeId={node.id}
						statuses={statuses}
						canEdit={canEdit}
						onSave={onSave}
						saving={saving}
					/>
				) : pluginConfigSchema?.properties &&
					Object.keys(pluginConfigSchema.properties).length > 0 ? (
					<SchemaConfigForm
						schema={pluginConfigSchema}
						config={node.config}
						projectId={projectId}
						nodeKind="trigger"
						canEdit={canEdit}
						onSave={onSave}
						saving={saving}
					/>
				) : (
					<PluginTriggerNoConfigNotice />
				)}
				<RemoveDialog
					open={removeOpen}
					onOpenChange={setRemoveOpen}
					onConfirm={onRemove}
				/>
			</Panel>
		);
	}

	if (node.kind === "condition") {
		return (
			<Panel
				title={
					isBuiltinCondition
						? t("automation.nodeKind.condition")
						: isJevCondition
							? t("automation.conditionTypes.jev_condition")
							: (pluginLabel ?? node.type)
				}
				kind="condition"
				canEdit={canEdit}
				onClose={onClose}
				onRemoveClick={() => setRemoveOpen(true)}
			>
				{isBuiltinCondition ? (
					<ConditionConfigForm
						config={node.config as unknown as ConditionConfig}
						projectId={projectId}
						statuses={statuses}
						customFields={customFields}
						taskTypes={taskTypes}
						canEdit={canEdit}
						onSave={onSave}
						saving={saving}
					/>
				) : isJevCondition ? (
					<JevConditionConfigForm
						config={node.config as JevConditionConfig}
						canEdit={canEdit}
						onSave={onSave}
						saving={saving}
					/>
				) : pluginConfigSchema?.properties &&
					Object.keys(pluginConfigSchema.properties).length > 0 ? (
					<SchemaConfigForm
						schema={pluginConfigSchema}
						config={node.config}
						projectId={projectId}
						nodeKind="condition"
						canEdit={canEdit}
						onSave={onSave}
						saving={saving}
					/>
				) : pluginConfigSchema ? (
					<NodeNoConfigNotice />
				) : (
					<GenericConfigForm
						config={node.config}
						canEdit={canEdit}
						onSave={onSave}
						saving={saving}
					/>
				)}
				<RemoveDialog
					open={removeOpen}
					onOpenChange={setRemoveOpen}
					onConfirm={onRemove}
				/>
			</Panel>
		);
	}

	return (
		<Panel
			title={
				isBuiltinAction
					? t(
							`automation.actionTypes.${node.type as (typeof ACTION_TYPES)[number]}`,
						)
					: (pluginLabel ?? node.type)
			}
			kind="action"
			canEdit={canEdit}
			onClose={onClose}
			onRemoveClick={() => setRemoveOpen(true)}
		>
			{isBuiltinAction ? (
				<ActionConfigForm
					type={node.type}
					config={node.config as ActionConfig}
					projectId={projectId}
					statuses={statuses}
					customFields={customFields}
					taskTypes={taskTypes}
					canEdit={canEdit}
					onSave={onSave}
					saving={saving}
				/>
			) : pluginConfigSchema?.properties &&
				Object.keys(pluginConfigSchema.properties).length > 0 ? (
				<SchemaConfigForm
					schema={pluginConfigSchema}
					config={node.config}
					projectId={projectId}
					nodeKind="action"
					canEdit={canEdit}
					onSave={onSave}
					saving={saving}
				/>
			) : pluginConfigSchema ? (
				<NodeNoConfigNotice />
			) : (
				<GenericConfigForm
					config={node.config}
					canEdit={canEdit}
					onSave={onSave}
					saving={saving}
				/>
			)}
			<RemoveDialog
				open={removeOpen}
				onOpenChange={setRemoveOpen}
				onConfirm={onRemove}
			/>
		</Panel>
	);
}

// SchemaConfigForm renders real UI fields (text/number inputs, dropdowns,
// textareas, date pickers, member pickers) for a plugin-contributed node's
// config, driven by the JSON Schema the plugin declares at plugin.json's
// automation.{triggers,conditions,actions}[].configSchema. This is the
// primary editor for any plugin node that declares a configSchema with
// properties — GenericConfigForm's raw JSON textarea remains only as a
// fallback for plugin nodes that declare no schema at all (or one with no
// properties), so an older/minimal plugin never loses the ability to be
// configured.
//
// Condition and action nodes also get the same "applies to" target picker
// the built-in condition leaf/action forms have (TaskTargetSelector, plus
// MatchModeSelector for a condition whose target can resolve to more than
// one task) — stored as config.target/config.match_mode alongside the
// plugin's own declared fields, the same JSON shape ConditionLeaf/
// ActionConfig already use, so the engine picks it up with no
// plugin-specific handling required. Triggers don't get one: a
// plugin-contributed trigger fires from whatever task its own eventTopic
// payload names, not something a user can retarget from the canvas.
function SchemaConfigForm({
	schema,
	config,
	projectId,
	nodeKind,
	canEdit,
	onSave,
	saving,
}: {
	schema: PluginNodeConfigSchema;
	config: Record<string, unknown>;
	projectId: string;
	nodeKind: "trigger" | "condition" | "action";
	canEdit: boolean;
	onSave: (config: Record<string, unknown>) => void;
	saving?: boolean;
}) {
	const { t } = useTranslation("projects");
	const properties = schema.properties ?? {};
	const required = useMemo(() => new Set(schema.required ?? []), [schema]);
	const fieldNames = Object.keys(properties);
	const showTarget = nodeKind !== "trigger";

	const [values, setValues] = useState<Record<string, string | boolean>>(() => {
		const initial: Record<string, string | boolean> = {};
		for (const name of fieldNames) {
			const prop = properties[name];
			const raw = config[name];
			if (prop.type === "boolean") {
				initial[name] =
					typeof raw === "boolean" ? raw : Boolean(prop.default ?? false);
			} else {
				initial[name] =
					raw != null
						? String(raw)
						: prop.default != null
							? String(prop.default)
							: "";
			}
		}
		return initial;
	});
	const [target, setTarget] = useState<TaskTarget | undefined>(
		config.target as TaskTarget | undefined,
	);
	const [matchMode, setMatchMode] = useState<"any" | "all" | undefined>(
		config.match_mode as "any" | "all" | undefined,
	);

	function setField(name: string, value: string | boolean) {
		setValues((prev) => ({ ...prev, [name]: value }));
	}

	const missingRequired = fieldNames.some((name) => {
		if (!required.has(name)) return false;
		const prop = properties[name];
		if (prop.type === "boolean") return false;
		return !String(values[name] ?? "").trim();
	});

	function buildConfig(): Record<string, unknown> {
		const out: Record<string, unknown> = {};
		for (const name of fieldNames) {
			const prop = properties[name];
			const raw = values[name];
			if (prop.type === "boolean") {
				out[name] = Boolean(raw);
				continue;
			}
			const strVal = String(raw ?? "").trim();
			if (!strVal) {
				if (required.has(name)) out[name] = strVal;
				continue;
			}
			if (prop.type === "integer" || prop.type === "number") {
				const num = Number(strVal);
				out[name] = Number.isFinite(num) ? num : strVal;
			} else {
				out[name] = strVal;
			}
		}
		if (showTarget) {
			out.target = target;
			if (nodeKind === "condition") out.match_mode = matchMode;
		}
		return out;
	}

	if (fieldNames.length === 0 && !showTarget) {
		return (
			<GenericConfigForm
				config={config}
				canEdit={canEdit}
				onSave={onSave}
				saving={saving}
			/>
		);
	}

	return (
		<div className="space-y-3">
			<SchemaFields
				projectId={projectId}
				properties={properties}
				required={required}
				values={values}
				setField={setField}
				canEdit={canEdit}
			/>
			{showTarget && (
				<div className="space-y-1">
					<Label className="text-[10px] text-muted-foreground">
						{t("automation.nodeConfig.target.label")}
					</Label>
					<TaskTargetSelector
						projectId={projectId}
						target={target}
						onChange={setTarget}
						canEdit={canEdit}
					/>
					{nodeKind === "condition" &&
						target &&
						MULTI_VALUED_TARGET_KINDS.includes(target.kind) && (
							<MatchModeSelector
								value={matchMode}
								onChange={setMatchMode}
								canEdit={canEdit}
							/>
						)}
				</div>
			)}
			{canEdit && (
				<SaveButton
					saving={saving}
					disabled={missingRequired}
					onClick={() => onSave(buildConfig())}
				/>
			)}
		</div>
	);
}

// SchemaFields renders one input per JSON-Schema property — shared by
// SchemaConfigForm and GenericConfigForm's schema-aware sibling for any
// plugin-contributed node (trigger, condition, or action), so both stay in
// sync with configSchema's supported shapes (boolean/enum/textarea/date/
// member/number/text) automatically.
function SchemaFields({
	projectId,
	properties,
	required,
	values,
	setField,
	canEdit,
}: {
	projectId: string;
	properties: Record<string, PluginNodeConfigSchemaProperty>;
	required: Set<string>;
	values: Record<string, string | boolean>;
	setField: (name: string, value: string | boolean) => void;
	canEdit: boolean;
}) {
	const fieldNames = Object.keys(properties);
	return (
		<>
			{fieldNames.map((name) => {
				const prop = properties[name];
				const label = prop.title ?? name;
				const isRequired = required.has(name);
				const value = values[name];

				if (prop.type === "boolean") {
					return (
						<div key={name} className="flex items-center justify-between gap-2">
							<Label>{label}</Label>
							<Switch
								checked={Boolean(value)}
								onCheckedChange={(checked) => setField(name, checked)}
								disabled={!canEdit}
							/>
						</div>
					);
				}

				if (prop.format === "member") {
					return (
						<div key={name} className="space-y-1.5">
							<Label>
								{label}
								{isRequired && <span className="text-destructive"> *</span>}
							</Label>
							<MemberSelect
								projectId={projectId}
								value={typeof value === "string" ? value : ""}
								onChange={(v) => setField(name, v)}
								disabled={!canEdit}
							/>
						</div>
					);
				}

				if (prop.enum && prop.enum.length > 0) {
					return (
						<div key={name} className="space-y-1.5">
							<Label>
								{label}
								{isRequired && <span className="text-destructive"> *</span>}
							</Label>
							<Select
								value={String(value ?? "")}
								onValueChange={(v) => v && setField(name, v)}
								disabled={!canEdit}
							>
								<SelectTrigger className="w-full">
									<SelectValue>{String(value ?? "")}</SelectValue>
								</SelectTrigger>
								<SelectContent>
									{prop.enum.map((option: string) => (
										<SelectItem key={option} value={option}>
											{option}
										</SelectItem>
									))}
								</SelectContent>
							</Select>
						</div>
					);
				}

				if (prop.format === "textarea") {
					return (
						<div key={name} className="space-y-1.5">
							<Label>
								{label}
								{isRequired && <span className="text-destructive"> *</span>}
							</Label>
							<Textarea
								value={String(value ?? "")}
								onChange={(e) => setField(name, e.target.value)}
								rows={4}
								disabled={!canEdit}
							/>
						</div>
					);
				}

				const inputType =
					prop.format === "date"
						? "date"
						: prop.type === "integer" || prop.type === "number"
							? "number"
							: "text";

				return (
					<div key={name} className="space-y-1.5">
						<Label>
							{label}
							{isRequired && <span className="text-destructive"> *</span>}
						</Label>
						<Input
							type={inputType}
							value={String(value ?? "")}
							onChange={(e) => setField(name, e.target.value)}
							min={prop.minimum}
							disabled={!canEdit}
						/>
					</div>
				);
			})}
		</>
	);
}

// PluginTriggerNoConfigNotice replaces GenericConfigForm's raw-JSON editor
// for a plugin-contributed trigger that declares no configSchema (or one
// with no properties). Unlike a condition or action, a trigger's config is
// never read by the automation engine at all — it matches purely on the
// manifest's declared eventTopic (see AutomationNodeManifest.EventTopic and
// validateTriggerConfig's plugin-trigger branch in the core's
// domain/plugin/entity.go and service/automation/automation_service.go). A
// plugin wanting per-instance filtering contributes a Condition node
// instead, placed right after the trigger in the graph — so offering a JSON
// editor here would just invite the user to configure something that can
// never take effect. Mirrors the "no config fields" message
// TriggerConfigForm shows for the built-in task_created/assignee_changed/
// priority_changed triggers.
function PluginTriggerNoConfigNotice() {
	const { t } = useTranslation("projects");
	return (
		<p className="text-xs text-muted-foreground">
			{t("automation.nodeConfig.trigger.noConfigNeeded")}
		</p>
	);
}

// A plugin/Git condition or action that declares a configSchema with no
// fields (Close/Reopen Pull Request, ...) has nothing to configure — say so
// instead of offering the raw JSON editor, which is only for nodes that
// declare no schema at all.
function NodeNoConfigNotice() {
	const { t } = useTranslation("projects");
	return (
		<p className="text-xs text-muted-foreground">
			{t("automation.nodeConfig.noConfigNeeded")}
		</p>
	);
}

// GenericConfigForm is the fallback config editor for a plugin-contributed
// condition or action node type that declares no configSchema (or one with
// no properties): a raw JSON editor. Any plugin node with a real
// configSchema renders through SchemaConfigForm above instead — this
// remains reachable only so an older or minimal plugin never loses the
// ability to be configured at all. Not used for triggers — see
// PluginTriggerNoConfigNotice above.
function GenericConfigForm({
	config,
	canEdit,
	onSave,
	saving,
}: {
	config: Record<string, unknown>;
	canEdit: boolean;
	onSave: (config: Record<string, unknown>) => void;
	saving?: boolean;
}) {
	const { t } = useTranslation("projects");
	const [text, setText] = useState(() => JSON.stringify(config, null, 2));
	const [parseError, setParseError] = useState<string | null>(null);

	return (
		<div className="space-y-2">
			<Textarea
				value={text}
				onChange={(e) => setText(e.target.value)}
				rows={10}
				className="font-mono text-xs"
				disabled={!canEdit}
			/>
			{parseError && <p className="text-xs text-destructive">{parseError}</p>}
			{canEdit && (
				<SaveButton
					saving={saving}
					onClick={() => {
						try {
							const parsed = JSON.parse(text);
							setParseError(null);
							onSave(parsed);
						} catch {
							setParseError("Invalid JSON");
						}
					}}
				/>
			)}
			<p className="text-xs text-muted-foreground">
				{t("automation.nodeConfig.genericFormHint")}
			</p>
		</div>
	);
}

const NODE_KIND_LABEL_KEY = {
	trigger: "automation.nodeKind.trigger",
	condition: "automation.nodeKind.condition",
	action: "automation.nodeKind.action",
} as const;

function Panel({
	title,
	kind,
	canEdit,
	onClose,
	onRemoveClick,
	children,
}: {
	title: string;
	kind: keyof typeof NODE_KIND_LABEL_KEY;
	canEdit: boolean;
	onClose: () => void;
	onRemoveClick: () => void;
	children: React.ReactNode;
}) {
	const { t } = useTranslation("projects");
	return (
		// Absolute overlay below `lg`, since the canvas has no room to spare
		// beside a fixed-width panel at phone/tablet widths — the panel's
		// `relative` positioning context is the wrapping div in
		// automation/$automationId.tsx.
		<div className="absolute inset-y-0 right-0 z-20 flex h-full w-[88vw] max-w-80 shrink-0 flex-col border-l border-border/60 bg-card shadow-xl lg:static lg:z-auto lg:w-80 lg:shadow-none">
			<div className="flex items-center justify-between border-b border-border/60 px-4 py-3">
				<div>
					<div className="text-[10px] font-mono uppercase tracking-wide text-muted-foreground">
						{t(NODE_KIND_LABEL_KEY[kind])}
					</div>
					<div className="text-sm font-semibold">{title}</div>
				</div>
				<button
					type="button"
					onClick={onClose}
					className="text-muted-foreground hover:text-foreground"
				>
					<X className="size-4" />
				</button>
			</div>
			<div className="flex-1 overflow-y-auto px-4 py-4 space-y-4">
				{children}
			</div>
			{canEdit && (
				<div className="border-t border-border/60 px-4 py-3">
					<Button
						variant="outline"
						size="sm"
						className="w-full gap-1.5 text-destructive hover:text-destructive"
						onClick={onRemoveClick}
					>
						<Trash2 className="size-3.5" />
						{t("automation.nodeConfig.remove")}
					</Button>
				</div>
			)}
		</div>
	);
}

function RemoveDialog({
	open,
	onOpenChange,
	onConfirm,
}: {
	open: boolean;
	onOpenChange: (open: boolean) => void;
	onConfirm: () => void;
}) {
	const { t } = useTranslation("projects");
	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent>
				<DialogHeader>
					<DialogTitle>
						{t("automation.nodeConfig.removeConfirmTitle")}
					</DialogTitle>
				</DialogHeader>
				<p className="text-sm text-muted-foreground">
					{t("automation.nodeConfig.removeConfirmBody")}
				</p>
				<DialogFooter>
					<Button variant="outline" onClick={() => onOpenChange(false)}>
						{t("automation.nodeConfig.cancel")}
					</Button>
					<Button
						variant="destructive"
						onClick={() => {
							onConfirm();
							onOpenChange(false);
						}}
					>
						{t("automation.nodeConfig.removeConfirmAction")}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}

// ── Trigger config form ──────────────────────────────────────────────────────

// An unset TriggerConfig.MailboxID means "any mailbox of this project", which is
// the useful default. Radix's Select rejects an empty item value, so the option
// carries a sentinel and the form turns it back into an omitted field.
const MAILBOX_ANY = "__any__";

function TriggerConfigForm({
	type,
	config,
	projectId,
	automationId,
	nodeId,
	statuses,
	canEdit,
	onSave,
	saving,
}: {
	type: string;
	config: TriggerConfig;
	projectId: string;
	automationId: string;
	nodeId: string;
	statuses: TaskStatus[];
	canEdit: boolean;
	onSave: (config: Record<string, unknown>) => void;
	saving?: boolean;
}) {
	const { t } = useTranslation("projects");
	const [statusId, setStatusId] = useState(config.status_id ?? "");
	const [tag, setTag] = useState(config.tag ?? "");
	const [watchedField, setWatchedField] = useState<string>(config.field ?? "");
	const [offset, setOffset] = useState(
		config.due_date_offset_minutes?.toString() ?? "0",
	);
	const [watchedTaskIds, setWatchedTaskIds] = useState<string[]>(
		config.watched_task_ids ?? [],
	);
	const [targetTaskId, setTargetTaskId] = useState(config.target_task_id ?? "");
	// api_trigger: the declared input fields, as editable rows. Each one is what
	// an external caller has to carry, so the same list drives the run dialog's
	// form and the {{event.*}} names available downstream.
	const [inputFields, setInputFields] = useState<TriggerInputField[]>(
		config.input_fields ?? [],
	);
	const [idempotencyField, setIdempotencyField] = useState(
		config.idempotency_field ?? "",
	);
	const [cronExpression, setCronExpression] = useState(
		config.cron_expression ?? "",
	);
	// A node saved before the builder existed carries only a cron_expression:
	// it opens in "Advanced" and keeps its UTC semantics — silently converting
	// it to another zone would move every fire. A brand-new node, or one that
	// already has a schedule, opens in the builder.
	const [cronMode, setCronMode] = useState<"builder" | "advanced">(
		config.cron_expression && !config.schedule ? "advanced" : "builder",
	);
	const [schedule, setSchedule] = useState<CronSchedule | null>(
		config.schedule ??
			(config.cron_expression ? null : defaultSchedule(browserTimezone())),
	);
	// predecessor_done's watched tasks are added through TargetTaskPicker (a
	// searched, paged list); only the already-watched ones are loaded, by id,
	// to label their badges.
	const watchedQueries = useQueries({
		queries: watchedTaskIds.map((id) => ({
			...taskQueryOptions(projectId, id),
			enabled: type === "predecessor_done",
		})),
	});
	// mail_new_message: which mailbox starts the run. The list is a mail:read
	// resource, and a node narrowed to a mailbox this person may not open is worse
	// than one that fires for every mailbox of the project — so the picker is
	// replaced by a sentence rather than shown empty.
	const [mailboxId, setMailboxId] = useState(config.mailbox_id ?? "");
	const { hasProjectPermission } = useProjectPermissions(projectId);
	const canReadMail = hasProjectPermission("mail:read");
	const mailboxes = useQuery({
		...mailboxesQueryOptions(projectId),
		enabled: type === "mail_new_message" && canReadMail,
	});

	if (type === "field_changed") {
		return (
			<div className="space-y-3">
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.trigger.fieldLabel")}</Label>
					<Select
						value={watchedField}
						onValueChange={(v) => setWatchedField(v ?? "")}
						disabled={!canEdit}
					>
						<SelectTrigger className="w-full">
							<SelectValue
								placeholder={t(
									"automation.nodeConfig.trigger.fieldPlaceholder",
								)}
							>
								{watchedField
									? t(
											`automation.nodeConfig.trigger.changedFields.${watchedField as ChangedField}`,
										)
									: undefined}
							</SelectValue>
						</SelectTrigger>
						<SelectContent>
							{CHANGED_FIELDS.map((f) => (
								<SelectItem key={f} value={f}>
									{t(`automation.nodeConfig.trigger.changedFields.${f}`)}
								</SelectItem>
							))}
						</SelectContent>
					</Select>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.trigger.fieldChangedHint")}
					</p>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						disabled={!watchedField}
						onClick={() => onSave({ field: watchedField })}
					/>
				)}
			</div>
		);
	}

	if (type === "status_changed" || type === "child_changed") {
		return (
			<div className="space-y-3">
				{type === "child_changed" && (
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.trigger.childChangedHint")}
					</p>
				)}
				<div className="space-y-1.5">
					<Label>
						{t(
							type === "child_changed"
								? "automation.nodeConfig.trigger.childStatusLabel"
								: "automation.nodeConfig.trigger.statusLabel",
						)}
					</Label>
					<Select
						value={statusId || "__any__"}
						onValueChange={(v) => setStatusId(!v || v === "__any__" ? "" : v)}
						disabled={!canEdit}
					>
						<SelectTrigger className="w-full">
							<SelectValue>
								{statusId
									? statuses.find((s) => s.id === statusId)?.name
									: t("automation.nodeConfig.trigger.anyStatus")}
							</SelectValue>
						</SelectTrigger>
						<SelectContent>
							<SelectItem value="__any__">
								{t("automation.nodeConfig.trigger.anyStatus")}
							</SelectItem>
							{statuses.map((s) => (
								<SelectItem key={s.id} value={s.id}>
									{s.name}
								</SelectItem>
							))}
						</SelectContent>
					</Select>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						onClick={() => onSave({ status_id: statusId || undefined })}
					/>
				)}
			</div>
		);
	}

	if (type === "tag_added") {
		return (
			<div className="space-y-3">
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.trigger.tagLabel")}</Label>
					<Input
						value={tag}
						onChange={(e) => setTag(e.target.value)}
						placeholder={t("automation.nodeConfig.trigger.anyTag")}
						disabled={!canEdit}
					/>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						onClick={() => onSave({ tag: tag || undefined })}
					/>
				)}
			</div>
		);
	}

	if (type === "due_date_reached") {
		return (
			<div className="space-y-3">
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.trigger.dueDateOffsetLabel")}</Label>
					<Input
						type="number"
						value={offset}
						onChange={(e) => setOffset(e.target.value)}
						disabled={!canEdit}
					/>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.trigger.dueDateOffsetHint")}
					</p>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						onClick={() =>
							onSave({ due_date_offset_minutes: Number(offset) || 0 })
						}
					/>
				)}
			</div>
		);
	}

	if (type === "predecessor_done") {
		const watchedTasks = watchedQueries
			.map((q) => q.data)
			.filter((t): t is Task => t != null);
		return (
			<div className="space-y-3">
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.trigger.targetTaskLabel")}</Label>
					<TargetTaskPicker
						projectId={projectId}
						value={targetTaskId}
						onChange={setTargetTaskId}
						canEdit={canEdit}
					/>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.trigger.targetTaskHint")}
					</p>
				</div>
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.trigger.watchedTasksLabel")}</Label>
					{canEdit && (
						<TargetTaskPicker
							projectId={projectId}
							value=""
							placeholder={t(
								"automation.nodeConfig.trigger.addWatchedTaskPlaceholder",
							)}
							onChange={(id) => {
								if (id && !watchedTaskIds.includes(id)) {
									setWatchedTaskIds((prev) => [...prev, id]);
								}
							}}
							canEdit={canEdit}
						/>
					)}
					{watchedTasks.length > 0 && (
						<div className="flex flex-wrap gap-1.5 pt-1">
							{watchedTasks.map((t) => (
								<Badge key={t.id} variant="secondary" className="gap-1">
									{taskLabel(t)}
									{canEdit && (
										<button
											type="button"
											onClick={() =>
												setWatchedTaskIds((prev) =>
													prev.filter((id) => id !== t.id),
												)
											}
										>
											<X className="size-3" />
										</button>
									)}
								</Badge>
							))}
						</div>
					)}
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.trigger.watchedTasksHint")}
					</p>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						onClick={() =>
							onSave({
								target_task_id: targetTaskId.trim() || undefined,
								watched_task_ids: watchedTaskIds,
							})
						}
					/>
				)}
			</div>
		);
	}

	if (type === "cron") {
		const isBuilder = cronMode === "builder";
		// In the builder a schedule always exists: a new node starts from the
		// defaults and switching modes fills it in lazily.
		const builderValue =
			schedule ?? defaultSchedule(config.schedule?.timezone ?? "UTC");
		const scheduleError = isBuilder ? validateSchedule(builderValue) : null;
		const legacyNode = Boolean(config.cron_expression) && !config.schedule;
		return (
			<div className="space-y-3">
				<div className="flex items-center gap-1 rounded-lg border p-1">
					<Button
						type="button"
						size="sm"
						variant={isBuilder ? "secondary" : "ghost"}
						className="flex-1"
						onClick={() => {
							setCronMode("builder");
							if (!schedule) setSchedule(builderValue);
						}}
					>
						{t("automation.nodeConfig.schedule.modeBuilder")}
					</Button>
					<Button
						type="button"
						size="sm"
						variant={isBuilder ? "ghost" : "secondary"}
						className="flex-1"
						onClick={() => setCronMode("advanced")}
					>
						{t("automation.nodeConfig.schedule.modeAdvanced")}
					</Button>
				</div>

				{isBuilder ? (
					<ScheduleBuilder
						value={builderValue}
						onChange={setSchedule}
						disabled={!canEdit}
					/>
				) : (
					<div className="space-y-1.5">
						<Label>
							{t("automation.nodeConfig.trigger.cronExpressionLabel")}
						</Label>
						<Input
							value={cronExpression}
							onChange={(e) => setCronExpression(e.target.value)}
							placeholder={t(
								"automation.nodeConfig.trigger.cronExpressionPlaceholder",
							)}
							disabled={!canEdit}
						/>
						<p className="text-xs text-muted-foreground">
							{t("automation.nodeConfig.trigger.cronExpressionHint")}
						</p>
						{legacyNode && (
							<>
								<p className="text-xs text-muted-foreground">
									{t("automation.nodeConfig.schedule.legacyNotice")}
								</p>
								<Button
									type="button"
									size="sm"
									variant="outline"
									className="w-full"
									disabled={!canEdit}
									onClick={() => {
										// The old expression is UTC, so the converted
										// schedule starts in UTC too.
										setSchedule(defaultSchedule("UTC"));
										setCronMode("builder");
									}}
								>
									{t("automation.nodeConfig.schedule.convertToBuilder")}
								</Button>
							</>
						)}
					</div>
				)}

				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.trigger.targetTaskLabel")}</Label>
					<TargetTaskPicker
						projectId={projectId}
						value={targetTaskId}
						onChange={setTargetTaskId}
						canEdit={canEdit}
					/>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.trigger.cronTargetTaskHint")}
					</p>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						disabled={
							isBuilder ? scheduleError !== null : !cronExpression.trim()
						}
						onClick={() =>
							onSave(
								isBuilder
									? {
											schedule: builderValue,
											target_task_id: targetTaskId.trim() || undefined,
										}
									: {
											cron_expression: cronExpression.trim(),
											target_task_id: targetTaskId.trim() || undefined,
										},
							)
						}
					/>
				)}
			</div>
		);
	}

	if (type === "api_trigger") {
		const fieldsProblem = inputFieldsProblem(inputFields, idempotencyField);
		const declared = normalizeInputFields(inputFields);
		return (
			<div className="space-y-3">
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.trigger.targetTaskLabel")}</Label>
					<TargetTaskPicker
						projectId={projectId}
						value={targetTaskId}
						onChange={setTargetTaskId}
						canEdit={canEdit}
					/>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.trigger.apiTriggerTargetTaskHint")}
					</p>
				</div>
				<TriggerInputFieldsSection
					fields={inputFields}
					idempotencyField={idempotencyField}
					nodeId={nodeId}
					canEdit={canEdit}
					onChange={(next) => {
						setInputFields(next.fields);
						setIdempotencyField(next.idempotencyField);
					}}
				/>
				{fieldsProblem && canEdit && (
					<p className="text-xs text-destructive">{t(fieldsProblem)}</p>
				)}
				{canEdit && (
					<SaveButton
						saving={saving}
						disabled={fieldsProblem !== null}
						onClick={() =>
							onSave({
								target_task_id: targetTaskId.trim() || undefined,
								input_fields: declared.length > 0 ? declared : undefined,
								idempotency_field: idempotencyField.trim() || undefined,
							})
						}
					/>
				)}
				<WebhookTokenSection
					projectId={projectId}
					automationId={automationId}
					nodeId={nodeId}
					canEdit={canEdit}
				/>
			</div>
		);
	}

	// mail_new_message fires from the interstorm.mail_activities stream, one run per
	// letter that arrives in one of the project's mailboxes.
	if (type === "mail_new_message") {
		const items = mailboxes.data ?? [];
		const named = items.find((m) => m.id === mailboxId);
		return (
			<div className="space-y-3">
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.trigger.mailboxLabel")}</Label>
					{canReadMail ? (
						<Select
							value={mailboxId || MAILBOX_ANY}
							onValueChange={(v) =>
								setMailboxId(!v || v === MAILBOX_ANY ? "" : v)
							}
							disabled={!canEdit}
						>
							<SelectTrigger className="w-full">
								<SelectValue>
									{mailboxId
										? named?.display_name || named?.email || mailboxId
										: t("automation.nodeConfig.trigger.mailboxAny")}
								</SelectValue>
							</SelectTrigger>
							<SelectContent>
								<SelectItem value={MAILBOX_ANY}>
									{t("automation.nodeConfig.trigger.mailboxAny")}
								</SelectItem>
								{items.map((m) => (
									<SelectItem key={m.id} value={m.id}>
										{m.display_name || m.email}
									</SelectItem>
								))}
							</SelectContent>
						</Select>
					) : (
						<p className="rounded-lg border border-border/60 px-2 py-1.5 text-xs text-muted-foreground">
							{t("automation.nodeConfig.trigger.mailNoAccess")}
						</p>
					)}
					<p className="text-xs text-muted-foreground">
						{canReadMail && items.length === 0
							? t("automation.nodeConfig.trigger.mailboxEmpty")
							: t("automation.nodeConfig.trigger.mailboxHint")}
					</p>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						onClick={() => onSave({ mailbox_id: mailboxId || undefined })}
					/>
				)}
			</div>
		);
	}

	// task_created, assignee_changed, priority_changed, and the four
	// sprint_* triggers — no config fields. (The backend supports narrowing
	// a sprint_* trigger to one sprint via TriggerConfig.SprintID, but
	// there's no picker for it here yet — every sprint_* trigger fires
	// project-wide for now.)
	return (
		<p className="text-xs text-muted-foreground">
			{t("automation.nodeConfig.trigger.noConfigNeeded")}
		</p>
	);
}

// TargetTaskPicker is the target-task picker shared by predecessor_done,
// cron, and api_trigger — all three fire on a basis unrelated to any
// specific task event, so all three need this same fixed-task picker.
// Mirrors the epic picker's dropdown (task-detail/properties-panel.tsx):
// a debounced server-side search plus an infinite-scroll paginated list,
// rather than loading every project task up front — a project can have far
// more tasks than fit comfortably in one query.
function TargetTaskPicker({
	projectId,
	value,
	onChange,
	canEdit,
	placeholder,
}: {
	projectId: string;
	value: string;
	onChange: (value: string) => void;
	canEdit: boolean;
	/** Trigger text while nothing is selected; defaults to "Select a task". */
	placeholder?: string;
}) {
	const { t } = useTranslation("projects");
	const [open, setOpen] = useState(false);

	const {
		data: pages,
		fetchNextPage,
		hasNextPage,
		isFetchingNextPage,
	} = useInfiniteQuery({
		...tasksPickerInfiniteQueryOptions(projectId),
		enabled: open && !!projectId,
	});
	const tasks = useMemo(
		() => pages?.pages.flatMap((page) => page.items) ?? [],
		[pages],
	);
	const pagination = {
		hasMore: !!hasNextPage,
		isLoadingMore: isFetchingNextPage,
		onLoadMore: () => void fetchNextPage(),
	};

	const {
		search,
		setSearch,
		isSearching,
		results: searchResults,
		isLoading: searchLoading,
		pagination: searchPagination,
	} = useTaskPickerSearch(projectId, open);

	// The selected task may not be in the loaded page/search results yet —
	// fetch it directly so the trigger always shows the right label.
	const { data: selectedTask } = useQuery({
		...taskQueryOptions(projectId, value),
		enabled: !!projectId && !!value,
	});

	const displayedTasks = isSearching ? searchResults : tasks;
	const activePagination = isSearching ? searchPagination : pagination;

	return (
		<DropdownMenu open={open} onOpenChange={setOpen}>
			<DropdownMenuTrigger
				disabled={!canEdit}
				className="flex h-8 w-full items-center justify-between gap-1.5 rounded-lg border border-input bg-transparent px-2.5 py-2 text-sm outline-none transition-colors focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-50 dark:bg-input/30"
			>
				<span className="truncate text-left">
					{selectedTask ? (
						taskLabel(selectedTask)
					) : value ? (
						// A task this project cannot read — deleted, or one the node was
						// pointed at from another project. Showing the placeholder over a
						// saved id would tell the user their config is empty.
						<span className="font-mono text-muted-foreground">
							{value.slice(0, 8)}…
						</span>
					) : (
						<span className="text-muted-foreground">
							{placeholder ??
								t("automation.nodeConfig.trigger.selectTaskPlaceholder")}
						</span>
					)}
				</span>
				<ChevronDown className="size-4 shrink-0 text-muted-foreground" />
			</DropdownMenuTrigger>
			<DropdownMenuContent align="start" className="w-72">
				{value && (
					<>
						<DropdownMenuItem
							className="text-destructive focus:text-destructive"
							onClick={() => onChange("")}
						>
							<X className="size-3.5 mr-2 shrink-0" />
							{t("automation.nodeConfig.trigger.clearTargetTask")}
						</DropdownMenuItem>
						<DropdownMenuSeparator />
					</>
				)}
				<div className="px-1 pb-1">
					<div className="relative">
						<Search className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground/50" />
						<input
							type="text"
							value={search}
							onChange={(e) => setSearch(e.target.value)}
							onKeyDown={(e) => {
								// Let Escape still close the menu; swallow everything
								// else so typing doesn't trigger the menu's own arrow-key
								// navigation / type-ahead item selection.
								if (e.key !== "Escape") e.stopPropagation();
							}}
							placeholder={t(
								"automation.nodeConfig.trigger.searchTaskPlaceholder",
							)}
							className="w-full rounded-lg border border-border/30 bg-muted/25 py-1.5 pr-2 pl-8 text-sm placeholder:text-muted-foreground/50 transition-all duration-150 focus:border-primary/40 focus:outline-none focus:ring-2 focus:ring-primary/20"
						/>
					</div>
				</div>
				<div
					className="max-h-56 overflow-y-auto"
					onScroll={createLoadMoreScrollHandler(activePagination)}
				>
					{isSearching && searchLoading ? (
						<div className="flex items-center justify-center py-4">
							<Spinner
								aria-hidden="true"
								className="text-muted-foreground/50"
							/>
						</div>
					) : (
						<>
							{displayedTasks.map((task) => (
								<DropdownMenuItem
									key={task.id}
									onClick={() => onChange(task.id)}
								>
									<span className="truncate">{taskLabel(task)}</span>
								</DropdownMenuItem>
							))}
							{displayedTasks.length === 0 && (
								<p className="px-2 py-4 text-center text-xs text-muted-foreground/50">
									{isSearching
										? t("automation.nodeConfig.trigger.noTasksFound")
										: t("automation.nodeConfig.trigger.noTasksYet")}
								</p>
							)}
						</>
					)}
					{activePagination.isLoadingMore && (
						<div className="flex items-center justify-center gap-1.5 py-2 text-xs text-muted-foreground/50">
							<Spinner aria-hidden="true" className="size-3" />
							{t("automation.nodeConfig.trigger.loadingMore")}
						</div>
					)}
				</div>
			</DropdownMenuContent>
		</DropdownMenu>
	);
}

// Every kind a condition leaf or action can retarget onto, relative to the
// walk's own bound task — "self" (the default, matching every automation's
// behavior before this existed) plus the four link-relation directions
// (mirroring the task-detail "Linked Tasks" section's vocabulary exactly),
// parent, children, and an explicit other task.
const TASK_TARGET_KINDS: TaskTargetKind[] = [
	"self",
	"parent",
	"children",
	"siblings",
	"blocks",
	"is_blocked_by",
	"relates_to",
	"duplicates",
	"is_duplicated_by",
	"other",
];

// A date condition's value is either a fixed date (RFC 3339) or relative to
// today: "now" or "now+3d" / "now-1d" (see ParseTimeValue in the Go domain).
// Relative values let a rule mean "overdue" (due date is before today) or
// "due within 3 days" without a hard-coded date.
const RELATIVE_DATE = /^now([+-]\d+d)?$/;

function DateConditionValue({
	value,
	onChange,
	canEdit,
}: {
	value: string | undefined;
	onChange: (value: string | undefined) => void;
	canEdit: boolean;
}) {
	const { t } = useTranslation("projects");
	const relative = typeof value === "string" && RELATIVE_DATE.test(value);
	const days = relative
		? Number.parseInt(value.slice(3, -1) || "0", 10) || 0
		: 0;
	return (
		<div className="space-y-1.5">
			<Select
				value={relative ? "relative" : "fixed"}
				onValueChange={(v) => onChange(v === "relative" ? "now" : undefined)}
				disabled={!canEdit}
			>
				<SelectTrigger className="h-7 w-full text-xs">
					<SelectValue>
						{t(
							relative
								? "automation.nodeConfig.condition.dateMode.relative"
								: "automation.nodeConfig.condition.dateMode.fixed",
						)}
					</SelectValue>
				</SelectTrigger>
				<SelectContent>
					<SelectItem value="fixed">
						{t("automation.nodeConfig.condition.dateMode.fixed")}
					</SelectItem>
					<SelectItem value="relative">
						{t("automation.nodeConfig.condition.dateMode.relative")}
					</SelectItem>
				</SelectContent>
			</Select>
			{relative ? (
				<div className="space-y-1">
					<Input
						type="number"
						step={1}
						value={days}
						onChange={(e) => {
							const n = Math.trunc(Number(e.target.value) || 0);
							onChange(
								n === 0 ? "now" : `now${n > 0 ? "+" : "-"}${Math.abs(n)}d`,
							);
						}}
						disabled={!canEdit}
						className="h-7 text-xs"
					/>
					<p className="text-[11px] text-muted-foreground">
						{t("automation.nodeConfig.condition.relativeHint")}
					</p>
				</div>
			) : (
				<Input
					type="date"
					value={toDateInputValue(value)}
					onChange={(e) => onChange(fromDateInputValue(e.target.value))}
					disabled={!canEdit}
					className="h-7 text-xs"
				/>
			)}
		</div>
	);
}

// The target kinds that resolve to exactly one task (link_task's "link to").
const SINGLE_TASK_TARGET_KINDS: TaskTargetKind[] = ["self", "parent", "other"];

// ANY_DOCAUTO_FORM is the verification block's "no form pinned" select value.
// A Select cannot hold an empty string as a real option, so the explicit
// sentinel maps to "form_id omitted" on save.
const ANY_DOCAUTO_FORM = "__any__";

// DOCAUTO_SEND_METHOD_DEFAULT is the same idea for the send block's method:
// an empty method on the node lets the worker pick POST for JSON and PUT for
// a file, so the picker offers that as an option of its own.
const DOCAUTO_SEND_METHOD_DEFAULT = "__default__";

// TaskTargetSelector is the shared "applies to" picker for both a
// condition leaf and an action — every action except call_api, and every
// condition leaf, can retarget itself onto a task other than the walk's
// own bound task via this same control.
function TaskTargetSelector({
	projectId,
	target,
	onChange,
	canEdit,
	kinds = TASK_TARGET_KINDS,
	cross,
}: {
	projectId: string;
	target: TaskTarget | undefined;
	onChange: (target: TaskTarget | undefined) => void;
	canEdit: boolean;
	/** Restrict the choices (default: every kind). */
	kinds?: TaskTargetKind[];
	/** Projects this node may write in besides its own, from the super admin's
	 * allow-list. Only a write action on a site project passes it. */
	cross?: ProjectCrossAccessTarget[];
}) {
	const { t } = useTranslation("projects");
	const kind = target?.kind ?? "self";
	// Which project the "other task" is chosen in. The grant opens a write, not a
	// read, so a foreign scope cannot browse: it takes the task id instead, and the
	// server checks the grant again on save.
	const [scope, setScope] = useState(projectId);
	const foreignScope = kind === "other" && scope !== projectId;
	useEffect(() => setScope(projectId), [projectId]);
	return (
		<div className="space-y-1.5">
			<Select
				value={kind}
				onValueChange={(v) => {
					if (!v) return;
					const k = v as TaskTargetKind;
					onChange(k === "self" ? undefined : { kind: k });
				}}
				disabled={!canEdit}
			>
				<SelectTrigger className="h-7 w-full text-xs">
					<SelectValue>
						{t(`automation.nodeConfig.target.kinds.${kind}`)}
					</SelectValue>
				</SelectTrigger>
				<SelectContent>
					{kinds.map((k) => (
						<SelectItem key={k} value={k}>
							{t(`automation.nodeConfig.target.kinds.${k}`)}
						</SelectItem>
					))}
				</SelectContent>
			</Select>
			{kind === "other" && cross && cross.length > 0 && (
				<Select
					value={scope}
					onValueChange={(v) => {
						if (!v || v === scope) return;
						setScope(v);
						// The task belongs to the project it was picked in; carrying an id
						// over would be a config the server has to refuse.
						onChange({ kind: "other" });
					}}
					disabled={!canEdit}
				>
					<SelectTrigger
						className="h-7 w-full text-xs"
						aria-label={t("automation.nodeConfig.target.projectLabel")}
					>
						<SelectValue>
							{scope === projectId
								? t("automation.nodeConfig.target.ownProject")
								: cross.find((d) => d.project_id === scope)?.name || scope}
						</SelectValue>
					</SelectTrigger>
					<SelectContent>
						<SelectItem value={projectId}>
							{t("automation.nodeConfig.target.ownProject")}
						</SelectItem>
						{cross.map((destination) => (
							<SelectItem
								key={destination.project_id}
								value={destination.project_id}
							>
								{destination.name || destination.project_id}
							</SelectItem>
						))}
					</SelectContent>
				</Select>
			)}
			{kind === "other" &&
				(foreignScope ? (
					<div className="space-y-1">
						<Input
							className="h-8 font-mono text-xs"
							value={target?.other_task_id ?? ""}
							disabled={!canEdit}
							placeholder={t(
								"automation.nodeConfig.target.foreignTaskPlaceholder",
							)}
							onChange={(e) =>
								onChange({
									kind: "other",
									other_task_id: e.target.value.trim() || undefined,
								})
							}
						/>
						<p className="text-xs text-muted-foreground">
							{t("automation.nodeConfig.target.foreignTaskHint")}
						</p>
					</div>
				) : (
					<TargetTaskPicker
						projectId={projectId}
						value={target?.other_task_id ?? ""}
						onChange={(taskId) =>
							onChange({ kind: "other", other_task_id: taskId || undefined })
						}
						canEdit={canEdit}
					/>
				))}
		</div>
	);
}

// MatchModeSelector picks how a retargeted condition leaf's resolved tasks
// (when the target can resolve to more than one) combine into a single
// true/false. Only rendered when the leaf's target is actually multi-valued.
function MatchModeSelector({
	value,
	onChange,
	canEdit,
}: {
	value: "any" | "all" | undefined;
	onChange: (mode: "any" | "all") => void;
	canEdit: boolean;
}) {
	const { t } = useTranslation("projects");
	const mode = value ?? "any";
	return (
		<Select
			value={mode}
			onValueChange={(v) => v && onChange(v as "any" | "all")}
			disabled={!canEdit}
		>
			<SelectTrigger className="h-7 w-full text-xs">
				<SelectValue>
					{t(`automation.nodeConfig.target.matchMode.${mode}`)}
				</SelectValue>
			</SelectTrigger>
			<SelectContent>
				<SelectItem value="any">
					{t("automation.nodeConfig.target.matchMode.any")}
				</SelectItem>
				<SelectItem value="all">
					{t("automation.nodeConfig.target.matchMode.all")}
				</SelectItem>
			</SelectContent>
		</Select>
	);
}

// WebhookTokenSection generates/regenerates an api_trigger node's webhook
// secret. The raw token is shown exactly once (right after generation) and
// never fetched back afterward — mirrors the "show once" pattern used for
// user API keys (apps/web/src/routes/_authenticated/account/api-keys.tsx).
function WebhookTokenSection({
	projectId,
	automationId,
	nodeId,
	canEdit,
}: {
	projectId: string;
	automationId: string;
	nodeId: string;
	canEdit: boolean;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const tokenQuery = useQuery(
		webhookTokenQueryOptions(projectId, automationId, nodeId),
	);
	const savedToken = tokenQuery.data;
	const [revealedToken, setRevealedToken] = useState<string | null>(null);
	const [copied, setCopied] = useState<"token" | "url" | null>(null);
	const [generating, setGenerating] = useState(false);
	const [error, setError] = useState<string | null>(null);
	const webhookUrl = `${window.location.origin}/api/v1/webhooks/automations/${nodeId}`;

	async function handleGenerate() {
		setGenerating(true);
		setError(null);
		try {
			const result = await generateWebhookToken(
				projectId,
				automationId,
				nodeId,
			);
			const { token, ...metadata } = result;
			setRevealedToken(token);
			queryClient.setQueryData(
				webhookTokenKey(projectId, automationId, nodeId),
				metadata,
			);
			setCopied(null);
		} catch {
			setError(t("automation.builder.genericError"));
		} finally {
			setGenerating(false);
		}
	}

	async function handleCopy(value: string, which: "token" | "url") {
		// On failure the user can still select-and-copy the visible text.
		if (await copyToClipboard(value)) setCopied(which);
	}

	return (
		<div className="space-y-2 border-t border-border/60 pt-3">
			<div className="space-y-1.5">
				<Label>{t("automation.nodeConfig.trigger.webhookUrlLabel")}</Label>
				<div className="flex items-center gap-2">
					<code className="flex-1 truncate rounded-md bg-muted px-2 py-1.5 text-xs">
						{webhookUrl}
					</code>
					<Button
						variant="outline"
						size="icon"
						className="size-7 shrink-0"
						aria-label={t("automation.nodeConfig.trigger.copy")}
						onClick={() => handleCopy(webhookUrl, "url")}
					>
						<Copy className="size-3.5" />
					</Button>
				</div>
				{copied === "url" && (
					<p className="text-xs text-success">
						{t("automation.nodeConfig.trigger.copied")}
					</p>
				)}
			</div>

			<div className="space-y-1.5">
				<Label>{t("automation.nodeConfig.trigger.webhookTokenLabel")}</Label>
				<p className="text-xs text-muted-foreground">
					{t("automation.nodeConfig.trigger.webhookTokenHeaderHint")}
				</p>
				{revealedToken ? (
					<>
						<div className="flex items-center gap-2">
							<code className="flex-1 truncate rounded-md bg-muted px-2 py-1.5 text-xs">
								{revealedToken}
							</code>
							<Button
								variant="outline"
								size="icon"
								className="size-7 shrink-0"
								aria-label={t("automation.nodeConfig.trigger.copy")}
								onClick={() => handleCopy(revealedToken, "token")}
							>
								<Copy className="size-3.5" />
							</Button>
						</div>
						{copied === "token" && (
							<p className="text-xs text-success">
								{t("automation.nodeConfig.trigger.copied")}
							</p>
						)}
						<p className="text-xs text-destructive">
							{t("automation.nodeConfig.trigger.tokenShownOnceWarning")}
						</p>
					</>
				) : savedToken ? (
					<>
						<code className="block truncate rounded-md bg-muted px-2 py-1.5 text-xs">
							pacahk_{savedToken.token_prefix}…
						</code>
						<p className="text-xs text-muted-foreground">
							{t("automation.nodeConfig.trigger.tokenSavedHint")}
						</p>
					</>
				) : tokenQuery.isLoading ? (
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.trigger.loadingToken")}
					</p>
				) : tokenQuery.isError ? (
					<p className="text-xs text-destructive">
						{t("automation.builder.genericError")}
					</p>
				) : (
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.trigger.noTokenYet")}
					</p>
				)}
			</div>
			{error && <p className="text-xs text-destructive">{error}</p>}
			{canEdit && (
				<Button
					type="button"
					variant="outline"
					size="sm"
					disabled={generating || tokenQuery.isFetching}
					onClick={handleGenerate}
				>
					{revealedToken || savedToken
						? t("automation.nodeConfig.trigger.regenerateTokenButton")
						: t("automation.nodeConfig.trigger.generateTokenButton")}
				</Button>
			)}
		</div>
	);
}

// ── api_trigger input fields ─────────────────────────────────────────────────
// The contract an external activation has to satisfy: which body keys the
// caller sends, what each one is, and which one stands for "this same call
// again". Everything downstream reads this list — {{event.<key>}} in block
// templates, the event_field condition group, the builder's run dialog — so it
// is declared here and nowhere else.

// Mirrors service/automation.isEventVarKey: the key has to survive the template
// renderer's {{event.*}} matcher, or a template could never substitute it.
const EVENT_FIELD_KEY_RE = /^[A-Za-z0-9_]+$/;

// Mirrors service/automation.validateInputFieldDeclarations, the check the
// server runs on save. Kept in step deliberately: the builder should not offer
// a contract the API would answer with a 400, and the run dialog is built from
// the same rules. Returns the i18n key of the first problem, or null — the keys
// are named rather than `string` so `t()` stays checked against the locales.
type InputFieldsProblem =
	| "automation.nodeConfig.trigger.inputKeyMissing"
	| "automation.nodeConfig.trigger.inputKeyInvalid"
	| "automation.nodeConfig.trigger.inputKeyReserved"
	| "automation.nodeConfig.trigger.inputKeyDuplicate"
	| "automation.nodeConfig.trigger.inputEnumNeedsString"
	| "automation.nodeConfig.trigger.inputIdempotencyUnknown";

function inputFieldsProblem(
	fields: TriggerInputField[],
	idempotencyField: string,
): InputFieldsProblem | null {
	const seen = new Set<string>();
	for (const field of fields) {
		const key = field.key.trim();
		if (!key) return "automation.nodeConfig.trigger.inputKeyMissing";
		if (!EVENT_FIELD_KEY_RE.test(key)) {
			return "automation.nodeConfig.trigger.inputKeyInvalid";
		}
		if (RESERVED_EVENT_FIELD_KEYS.includes(key)) {
			return "automation.nodeConfig.trigger.inputKeyReserved";
		}
		if (seen.has(key)) return "automation.nodeConfig.trigger.inputKeyDuplicate";
		seen.add(key);
		const type = field.type ?? "string";
		const options = field.enum ?? [];
		if (options.length > 0 && type !== "string") {
			return "automation.nodeConfig.trigger.inputEnumNeedsString";
		}
	}
	if (idempotencyField.trim() && !seen.has(idempotencyField.trim())) {
		return "automation.nodeConfig.trigger.inputIdempotencyUnknown";
	}
	return null;
}

/** The shape to store: trimmed everywhere, empty strings left out, and a type
 * always written so an old node's config and a new one read the same way. */
function normalizeInputFields(
	fields: TriggerInputField[],
): TriggerInputField[] {
	const out: TriggerInputField[] = [];
	for (const field of fields) {
		const key = field.key.trim();
		if (!key) continue;
		const type = field.type ?? "string";
		const options =
			type === "string"
				? (field.enum ?? []).map((option) => option.trim()).filter(Boolean)
				: [];
		out.push({
			key,
			type,
			...(field.required ? { required: true } : {}),
			...(options.length > 0 ? { enum: options } : {}),
			...(field.label?.trim() ? { label: field.label.trim() } : {}),
			...(field.description?.trim()
				? { description: field.description.trim() }
				: {}),
		});
	}
	return out;
}

/** A body that satisfies the declaration, for the copyable curl example. */
function sampleEventBody(fields: TriggerInputField[]): Record<string, unknown> {
	const body: Record<string, unknown> = {};
	for (const field of fields) {
		const key = field.key.trim();
		if (!key) continue;
		const type = field.type ?? "string";
		if (type === "number") body[key] = 1;
		else if (type === "bool") body[key] = true;
		else body[key] = field.enum?.[0]?.trim() || "value";
	}
	return body;
}

function TriggerInputFieldsSection({
	fields,
	idempotencyField,
	nodeId,
	canEdit,
	onChange,
}: {
	fields: TriggerInputField[];
	idempotencyField: string;
	nodeId: string;
	canEdit: boolean;
	onChange: (next: {
		fields: TriggerInputField[];
		idempotencyField: string;
	}) => void;
}) {
	const { t } = useTranslation("projects");
	const [copied, setCopied] = useState(false);
	// The keys a caller actually sends, in declaration order and without
	// duplicates — what the business-key picker lists.
	const declaredKeys = [
		...new Set(fields.map((field) => field.key.trim()).filter(Boolean)),
	];
	const webhookUrl = `${window.location.origin}/api/v1/webhooks/automations/${nodeId}`;
	const curlExample = [
		`curl -X POST '${webhookUrl}' \\`,
		"  -H 'Content-Type: application/json' \\",
		"  -H 'X-Webhook-Token: YOUR_TOKEN' \\",
		`  -d '${JSON.stringify(sampleEventBody(fields))}'`,
	].join("\n");

	function update(i: number, patch: Partial<TriggerInputField>) {
		onChange({
			fields: fields.map((f, idx) => (idx === i ? { ...f, ...patch } : f)),
			idempotencyField,
		});
	}
	function remove(i: number) {
		const removed = fields[i]?.key.trim();
		onChange({
			fields: fields.filter((_, idx) => idx !== i),
			// Losing the field loses the business key with it; leaving a dangling
			// name would be a contract the server refuses on save.
			idempotencyField:
				idempotencyField && idempotencyField === removed
					? ""
					: idempotencyField,
		});
	}
	async function handleCopy() {
		if (await copyToClipboard(curlExample)) setCopied(true);
	}

	return (
		<div className="space-y-2 border-t border-border/60 pt-3">
			<Label>{t("automation.nodeConfig.trigger.inputFieldsLabel")}</Label>
			<p className="text-xs text-muted-foreground">
				{t("automation.nodeConfig.trigger.inputFieldsHint")}
			</p>
			{fields.map((field, i) => {
				const type = field.type ?? "string";
				return (
					<div
						// biome-ignore lint/suspicious/noArrayIndexKey: input rows aren't stable keys until saved
						key={i}
						className="space-y-1.5 rounded-md border border-border/60 p-2"
					>
						<div className="flex items-center gap-1.5">
							<Input
								aria-label={t("automation.nodeConfig.trigger.inputKeyLabel")}
								value={field.key}
								onChange={(e) => update(i, { key: e.target.value })}
								placeholder="order_id"
								disabled={!canEdit}
								className="h-7 min-w-0 flex-1 font-mono text-xs"
							/>
							<Select
								value={type}
								onValueChange={(v) => {
									if (!v) return;
									const next = v as InputFieldType;
									update(i, {
										type: next,
										// Options mean nothing on a number or a flag, and the
										// server rejects a contract that says otherwise.
										enum: next === "string" ? field.enum : undefined,
									});
								}}
								disabled={!canEdit}
							>
								<SelectTrigger className="h-7 w-24 shrink-0 text-xs">
									<SelectValue>
										{t(`automation.nodeConfig.trigger.inputTypes.${type}`)}
									</SelectValue>
								</SelectTrigger>
								<SelectContent>
									{INPUT_FIELD_TYPES.map((option) => (
										<SelectItem key={option} value={option}>
											{t(`automation.nodeConfig.trigger.inputTypes.${option}`)}
										</SelectItem>
									))}
								</SelectContent>
							</Select>
							{canEdit && (
								<Button
									type="button"
									variant="ghost"
									size="icon"
									className="size-7 shrink-0"
									aria-label={t("automation.nodeConfig.trigger.inputRemove")}
									onClick={() => remove(i)}
								>
									<Trash2 className="size-3.5" />
								</Button>
							)}
						</div>
						<div className="flex items-center justify-between gap-2">
							<Label
								htmlFor={`automation-input-required-${i}`}
								className="text-xs font-normal text-muted-foreground"
							>
								{t("automation.nodeConfig.trigger.inputRequiredLabel")}
							</Label>
							<Switch
								id={`automation-input-required-${i}`}
								checked={!!field.required}
								onCheckedChange={(on) => update(i, { required: on })}
								disabled={!canEdit}
							/>
						</div>
						{type === "string" && (
							<Input
								aria-label={t("automation.nodeConfig.trigger.inputEnumLabel")}
								value={(field.enum ?? []).join(", ")}
								onChange={(e) =>
									update(i, {
										// An empty entry stays while the author is mid-typing the
										// next comma; normalizeInputFields drops it on save.
										enum: e.target.value
											.split(",")
											.map((option) => option.trim())
											.filter(
												(option, idx, all) =>
													!option || all.indexOf(option) === idx,
											),
									})
								}
								placeholder={t(
									"automation.nodeConfig.trigger.inputEnumPlaceholder",
								)}
								disabled={!canEdit}
								className="h-7 text-xs"
							/>
						)}
						<Input
							aria-label={t("automation.nodeConfig.trigger.inputLabelLabel")}
							value={field.label ?? ""}
							onChange={(e) => update(i, { label: e.target.value })}
							placeholder={t("automation.nodeConfig.trigger.inputLabelHint")}
							disabled={!canEdit}
							className="h-7 text-xs"
						/>
					</div>
				);
			})}
			{canEdit && fields.length < MAX_TRIGGER_INPUT_FIELDS && (
				<Button
					type="button"
					variant="outline"
					size="sm"
					className="w-full"
					onClick={() =>
						onChange({
							fields: [...fields, { key: "", type: "string" }],
							idempotencyField,
						})
					}
				>
					<Plus className="size-3.5" />
					{t("automation.nodeConfig.trigger.inputAdd")}
				</Button>
			)}
			{fields.length > 0 && (
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.trigger.idempotencyLabel")}</Label>
					<Select
						value={idempotencyField || "__none__"}
						onValueChange={(v) =>
							onChange({
								fields,
								idempotencyField: !v || v === "__none__" ? "" : v,
							})
						}
						disabled={!canEdit}
					>
						<SelectTrigger className="h-7 w-full text-xs">
							<SelectValue
								placeholder={t(
									"automation.nodeConfig.trigger.idempotencyPlaceholder",
								)}
							>
								{idempotencyField}
							</SelectValue>
						</SelectTrigger>
						<SelectContent>
							<SelectItem value="__none__">
								{t("automation.nodeConfig.trigger.idempotencyNone")}
							</SelectItem>
							{/* Only named rows can be the business key — a row still
							 * being typed has no value to select. */}
							{declaredKeys.map((key) => (
								<SelectItem key={key} value={key}>
									{key}
								</SelectItem>
							))}
						</SelectContent>
					</Select>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.trigger.idempotencyHint")}
					</p>
				</div>
			)}
			<div className="space-y-1.5">
				<Label>{t("automation.nodeConfig.trigger.curlLabel")}</Label>
				<div className="flex items-start gap-2">
					<pre className="flex-1 overflow-x-auto whitespace-pre-wrap break-all rounded-md bg-muted px-2 py-1.5 text-[11px]">
						{curlExample}
					</pre>
					<Button
						type="button"
						variant="outline"
						size="icon"
						className="size-7 shrink-0"
						aria-label={t("automation.nodeConfig.trigger.copy")}
						onClick={handleCopy}
					>
						<Copy className="size-3.5" />
					</Button>
				</div>
				{copied && (
					<p className="text-xs text-success">
						{t("automation.nodeConfig.trigger.copied")}
					</p>
				)}
				<p className="text-xs text-muted-foreground">
					{t("automation.nodeConfig.trigger.curlHint")}
				</p>
			</div>
		</div>
	);
}

// ── Condition config form ────────────────────────────────────────────────────
// Each branch is edited as a single leaf comparison (the common case); the
// backend/domain model supports full nested AND/OR/NOT trees for
// API/MCP-authored automations, but the canvas form intentionally keeps the
// authoring surface simple.

function ConditionConfigForm({
	config,
	projectId,
	statuses,
	customFields,
	taskTypes,
	canEdit,
	onSave,
	saving,
}: {
	config: ConditionConfig;
	projectId: string;
	statuses: TaskStatus[];
	customFields: CustomFieldDefinition[];
	taskTypes: TaskType[];
	canEdit: boolean;
	onSave: (config: Record<string, unknown>) => void;
	saving?: boolean;
}) {
	const { t } = useTranslation("projects");
	const [branches, setBranches] = useState<ConditionBranch[]>(
		config.branches ?? [],
	);

	useEffect(() => {
		setBranches(config.branches ?? []);
	}, [config.branches]);

	function updateBranch(index: number, patch: Partial<ConditionBranch>) {
		setBranches((prev) =>
			prev.map((b, i) => (i === index ? { ...b, ...patch } : b)),
		);
	}

	function updateLeaf(index: number, patch: Partial<ConditionLeaf>) {
		setBranches((prev) =>
			prev.map((b, i) => {
				if (i !== index) return b;
				const current: ConditionLeaf = b.tree ?? {
					field: "status_id",
					operator: "equals",
				};
				return { ...b, tree: { ...current, ...patch } };
			}),
		);
	}

	function addBranch() {
		const handle = `branch_${branches.length + 1}_${Date.now().toString(36)}`;
		setBranches((prev) => [
			...prev,
			{
				handle,
				label: "",
				tree: { field: "status_id", operator: "equals" },
			},
		]);
	}

	function removeBranch(index: number) {
		setBranches((prev) => prev.filter((_, i) => i !== index));
	}

	return (
		<div className="space-y-4">
			<div className="text-xs font-semibold text-muted-foreground">
				{t("automation.nodeConfig.condition.branchesTitle")}
			</div>
			{branches.map((branch, i) => {
				const leaf = branch.tree;
				const field = leaf?.field ?? "status_id";
				const operators = OPERATORS_BY_FIELD[field] ?? [];
				const selectedCustomField = customFields.find(
					(cf) => cf.field_key === leaf?.field_key,
				);
				return (
					<div
						// biome-ignore lint/suspicious/noArrayIndexKey: branch handles aren't stable input keys until saved
						key={i}
						className="space-y-2 rounded-lg border border-border/60 p-2.5"
					>
						<div className="flex items-center gap-2">
							<Input
								value={branch.label ?? ""}
								onChange={(e) => updateBranch(i, { label: e.target.value })}
								placeholder={t("automation.nodeConfig.condition.branchLabel")}
								disabled={!canEdit}
								className="h-7 text-xs"
							/>
							{canEdit && (
								<button
									type="button"
									onClick={() => removeBranch(i)}
									className="shrink-0 text-muted-foreground hover:text-destructive"
								>
									<Trash2 className="size-3.5" />
								</button>
							)}
						</div>
						<div className="grid grid-cols-2 gap-1.5">
							<Select
								value={field}
								onValueChange={(v) => {
									if (!v) return;
									const f = v as ConditionField;
									// The old value belongs to the old field (a status id is
									// not a task type id), so clear it along with field_key.
									updateLeaf(i, {
										field: f,
										operator: (OPERATORS_BY_FIELD[f] ?? [])[0],
										value: undefined,
										field_key: undefined,
									});
								}}
								disabled={!canEdit}
							>
								<SelectTrigger className="h-7 text-xs">
									<SelectValue>
										{t(`automation.nodeConfig.condition.fields.${field}`)}
									</SelectValue>
								</SelectTrigger>
								<SelectContent>
									{CONDITION_FIELDS.map((f) => (
										<SelectItem key={f} value={f}>
											{t(`automation.nodeConfig.condition.fields.${f}`)}
										</SelectItem>
									))}
								</SelectContent>
							</Select>
							<Select
								value={leaf?.operator ?? operators[0]}
								onValueChange={(v) => {
									if (v) updateLeaf(i, { operator: v as ConditionOperator });
								}}
								disabled={!canEdit}
							>
								<SelectTrigger className="h-7 text-xs">
									<SelectValue />
								</SelectTrigger>
								<SelectContent>
									{operators.map((op) => (
										<SelectItem key={op} value={op}>
											{op}
										</SelectItem>
									))}
								</SelectContent>
							</Select>
						</div>
						{field === "custom_field" && (
							<Select
								value={leaf?.field_key ?? ""}
								onValueChange={(v) => updateLeaf(i, { field_key: v ?? "" })}
								disabled={!canEdit}
							>
								<SelectTrigger className="h-7 text-xs">
									<SelectValue
										placeholder={t(
											"automation.nodeConfig.action.fieldKeyLabel",
										)}
									>
										{selectedCustomField?.display_name}
									</SelectValue>
								</SelectTrigger>
								<SelectContent>
									{customFields.map((cf) => (
										<SelectItem key={cf.id} value={cf.field_key}>
											{cf.display_name}
										</SelectItem>
									))}
								</SelectContent>
							</Select>
						)}
						{/* An event field is named by the trigger node's own declared
						 * input_fields, which this form can't read — a plain input keeps
						 * the author typing the key they declared (see EvaluateEvent). */}
						{field === "event_field" && (
							<Input
								value={leaf?.field_key ?? ""}
								onChange={(e) => updateLeaf(i, { field_key: e.target.value })}
								placeholder={t(
									"automation.nodeConfig.condition.eventFieldKeyPlaceholder",
								)}
								disabled={!canEdit}
								className="h-7 font-mono text-xs"
							/>
						)}
						{leaf?.operator !== "is_empty" &&
							leaf?.operator !== "is_not_empty" &&
							(field === "status_id" ? (
								<Select
									value={(leaf?.value as string) ?? ""}
									onValueChange={(v) => updateLeaf(i, { value: v ?? "" })}
									disabled={!canEdit}
								>
									<SelectTrigger className="h-7 w-full text-xs">
										<SelectValue
											placeholder={t("automation.nodeConfig.condition.value")}
										>
											{statuses.find((s) => s.id === leaf?.value)?.name}
										</SelectValue>
									</SelectTrigger>
									<SelectContent>
										{statuses.map((s) => (
											<SelectItem key={s.id} value={s.id}>
												{s.name}
											</SelectItem>
										))}
									</SelectContent>
								</Select>
							) : field === "task_type_id" ? (
								<Select
									value={(leaf?.value as string) ?? ""}
									onValueChange={(v) => updateLeaf(i, { value: v ?? "" })}
									disabled={!canEdit}
								>
									<SelectTrigger className="h-7 w-full text-xs">
										<SelectValue
											placeholder={t("automation.nodeConfig.condition.value")}
										>
											{taskTypes.find((tt) => tt.id === leaf?.value)?.name}
										</SelectValue>
									</SelectTrigger>
									<SelectContent>
										{taskTypes.map((tt) => (
											<SelectItem key={tt.id} value={tt.id}>
												{tt.name}
											</SelectItem>
										))}
									</SelectContent>
								</Select>
							) : field === "assignee_ids" || field === "reporter_id" ? (
								<MemberSelect
									projectId={projectId}
									value={(leaf?.value as string) ?? ""}
									onChange={(v) => updateLeaf(i, { value: v })}
									disabled={!canEdit}
									size="sm"
									placeholder={t("automation.nodeConfig.condition.value")}
								/>
							) : field === "sprint_id" ? (
								<SprintSelect
									projectId={projectId}
									value={(leaf?.value as string) ?? ""}
									onChange={(v) => updateLeaf(i, { value: v })}
									disabled={!canEdit}
									placeholder={t("automation.nodeConfig.condition.value")}
									className="h-7 text-xs"
								/>
							) : field === "parent_task_id" ? (
								<TargetTaskPicker
									projectId={projectId}
									value={(leaf?.value as string) ?? ""}
									onChange={(taskId) => updateLeaf(i, { value: taskId })}
									canEdit={canEdit}
								/>
							) : field === "start_date" ||
								field === "due_date" ||
								field === "sprint_start_date" ||
								field === "sprint_end_date" ? (
								<DateConditionValue
									value={leaf?.value as string | undefined}
									onChange={(v) => updateLeaf(i, { value: v })}
									canEdit={canEdit}
								/>
							) : field === "sprint_status" ? (
								<Select
									value={(leaf?.value as string) ?? ""}
									onValueChange={(v) => updateLeaf(i, { value: v ?? "" })}
									disabled={!canEdit}
								>
									<SelectTrigger className="h-7 w-full text-xs">
										<SelectValue
											placeholder={t("automation.nodeConfig.condition.value")}
										/>
									</SelectTrigger>
									<SelectContent>
										<SelectItem value="planned">
											{t("automation.nodeConfig.action.sprintStatusPlanned")}
										</SelectItem>
										<SelectItem value="active">
											{t("automation.nodeConfig.action.sprintStatusActive")}
										</SelectItem>
										<SelectItem value="completed">
											{t("automation.nodeConfig.action.sprintStatusCompleted")}
										</SelectItem>
									</SelectContent>
								</Select>
							) : field === "docauto_status" ? (
								<Select
									value={(leaf?.value as string) ?? ""}
									onValueChange={(v) => updateLeaf(i, { value: v ?? "" })}
									disabled={!canEdit}
								>
									<SelectTrigger className="h-7 w-full text-xs">
										<SelectValue
											placeholder={t("automation.nodeConfig.condition.value")}
										>
											{leaf?.value
												? t(
														`automation.nodeConfig.condition.docautoStatus.${leaf.value as (typeof DOCAUTO_STATUSES)[number]}`,
													)
												: undefined}
										</SelectValue>
									</SelectTrigger>
									<SelectContent>
										{DOCAUTO_STATUSES.map((status) => (
											<SelectItem key={status} value={status}>
												{t(
													`automation.nodeConfig.condition.docautoStatus.${status}`,
												)}
											</SelectItem>
										))}
									</SelectContent>
								</Select>
							) : field === "story_points" ||
								field === "child_count" ||
								field === "docauto_issue_count" ||
								field === "docauto_disagreement_count" ? (
								<Input
									type="number"
									min={field === "story_points" ? undefined : 0}
									value={(leaf?.value as string | number | undefined) ?? ""}
									onChange={(e) =>
										updateLeaf(i, {
											value:
												e.target.value === ""
													? undefined
													: Number(e.target.value),
										})
									}
									placeholder={t("automation.nodeConfig.condition.value")}
									disabled={!canEdit}
									className="h-7 text-xs"
								/>
							) : field === "custom_field" &&
								selectedCustomField &&
								selectedCustomField.options.length > 0 ? (
								<Select
									value={(leaf?.value as string) ?? ""}
									onValueChange={(v) => updateLeaf(i, { value: v ?? "" })}
									disabled={!canEdit}
								>
									<SelectTrigger className="h-7 w-full text-xs">
										<SelectValue
											placeholder={t("automation.nodeConfig.condition.value")}
										>
											{leaf?.value as string}
										</SelectValue>
									</SelectTrigger>
									<SelectContent>
										{selectedCustomField.options.map((opt) => (
											<SelectItem key={opt.value} value={opt.value}>
												{opt.value}
											</SelectItem>
										))}
									</SelectContent>
								</Select>
							) : (
								<Input
									value={(leaf?.value as string) ?? ""}
									onChange={(e) => updateLeaf(i, { value: e.target.value })}
									placeholder={t("automation.nodeConfig.condition.value")}
									disabled={!canEdit}
									className="h-7 text-xs"
								/>
							))}
						{/* A run-scoped field — a sprint-scoped one (see
						 * SPRINT_CONDITION_FIELDS), a document-scoped one (see
						 * DOCAUTO_CONDITION_FIELDS) or one the activation carried
						 * (see EVENT_CONDITION_FIELDS) — always evaluates against the
						 * walk's own sprint/document/request; Target has no effect on it
						 * server-side, so the picker is hidden rather than shown
						 * non-functional. */}
						{!SPRINT_CONDITION_FIELDS.includes(field) &&
							!DOCAUTO_CONDITION_FIELDS.includes(field) &&
							!EVENT_CONDITION_FIELDS.includes(field) && (
								<div className="space-y-1">
									<Label className="text-[10px] text-muted-foreground">
										{t("automation.nodeConfig.target.label")}
									</Label>
									<TaskTargetSelector
										projectId={projectId}
										target={leaf?.target}
										onChange={(target) => updateLeaf(i, { target })}
										canEdit={canEdit}
									/>
									{leaf?.target &&
										MULTI_VALUED_TARGET_KINDS.includes(leaf.target.kind) && (
											<MatchModeSelector
												value={leaf?.match_mode}
												onChange={(mode) => updateLeaf(i, { match_mode: mode })}
												canEdit={canEdit}
											/>
										)}
								</div>
							)}
					</div>
				);
			})}
			<div className="rounded-lg border border-dashed border-border/60 p-2.5 text-xs text-muted-foreground">
				{t("automation.nodeConfig.condition.elseLabel")}
			</div>
			{canEdit && (
				<>
					<Button
						variant="outline"
						size="sm"
						className="w-full gap-1.5"
						onClick={addBranch}
					>
						<Plus className="size-3.5" />
						{t("automation.nodeConfig.condition.addBranch")}
					</Button>
					<SaveButton saving={saving} onClick={() => onSave({ branches })} />
				</>
			)}
		</div>
	);
}

// ── Jev condition config form ────────────────────────────────────────────────

// JevConditionConfigForm edits a jev_condition node. answer_type picks the
// Jev question and, with it, which editor is shown and which outgoing
// branches the node has: choice edits key→description options (each key an
// edge handle), score an ordered list of 2-10 levels (low to high), and noul
// just a yes/no threshold. Each answer type's fields are kept in their own
// state, so switching back and forth before saving loses nothing; only the
// current type's fields are saved.
function JevConditionConfigForm({
	config,
	canEdit,
	onSave,
	saving,
}: {
	config: JevConditionConfig;
	canEdit: boolean;
	onSave: (config: Record<string, unknown>) => void;
	saving?: boolean;
}) {
	const { t } = useTranslation("projects");
	const [answerType, setAnswerType] = useState<JevAnswerType>(
		config.answer_type ?? "choice",
	);
	const [instructions, setInstructions] = useState(config.instructions ?? "");
	const [choiceOptions, setChoiceOptions] = useState(() =>
		optionsToRows(config.options),
	);
	const [scoreLevels, setScoreLevels] = useState<string[]>(
		() => config.levels ?? ["", ""],
	);
	const [confidenceThreshold, setConfidenceThreshold] = useState(
		config.confidence_threshold ?? DEFAULT_JEV_CONFIDENCE_THRESHOLD,
	);
	const [trueThreshold, setTrueThreshold] = useState(
		config.true_threshold ?? DEFAULT_JEV_NOUL_THRESHOLD,
	);

	useEffect(() => {
		setAnswerType(config.answer_type ?? "choice");
		setInstructions(config.instructions ?? "");
		setChoiceOptions(optionsToRows(config.options));
		setScoreLevels(config.levels ?? ["", ""]);
		setConfidenceThreshold(
			config.confidence_threshold ?? DEFAULT_JEV_CONFIDENCE_THRESHOLD,
		);
		setTrueThreshold(config.true_threshold ?? DEFAULT_JEV_NOUL_THRESHOLD);
	}, [config]);

	function save() {
		if (answerType === "choice") {
			const options: Record<string, string> = {};
			for (const opt of choiceOptions) {
				const key = opt.key.trim();
				if (key) options[key] = opt.description;
			}
			onSave({
				answer_type: answerType,
				instructions,
				options,
				confidence_threshold: confidenceThreshold,
			});
		} else if (answerType === "score") {
			onSave({
				answer_type: answerType,
				instructions,
				levels: scoreLevels.filter((l) => l.trim() !== ""),
				confidence_threshold: confidenceThreshold,
			});
		} else {
			onSave({
				answer_type: answerType,
				instructions,
				true_threshold: trueThreshold,
			});
		}
	}

	const canSave =
		instructions.trim() !== "" &&
		(answerType !== "choice" ||
			choiceOptions.some((o) => o.key.trim() !== "")) &&
		(answerType !== "score" ||
			scoreLevels.filter((l) => l.trim() !== "").length >= 2);

	const threshold = answerType === "noul" ? trueThreshold : confidenceThreshold;
	const setThreshold =
		answerType === "noul" ? setTrueThreshold : setConfidenceThreshold;

	return (
		<div className="space-y-4">
			<div className="space-y-1.5">
				<Label className="text-xs">
					{t("automation.nodeConfig.jev.answerTypeLabel")}
				</Label>
				<Select
					value={answerType}
					onValueChange={(v) => v && setAnswerType(v as JevAnswerType)}
					disabled={!canEdit}
				>
					<SelectTrigger className="w-full">
						<SelectValue>
							{t(`automation.nodeConfig.jev.answerTypes.${answerType}`)}
						</SelectValue>
					</SelectTrigger>
					<SelectContent>
						{JEV_ANSWER_TYPES.map((type) => (
							<SelectItem key={type} value={type}>
								{t(`automation.nodeConfig.jev.answerTypes.${type}`)}
							</SelectItem>
						))}
					</SelectContent>
				</Select>
				{config.answer_type && config.answer_type !== answerType && (
					<p className="text-[11px] text-muted-foreground">
						{t("automation.nodeConfig.jev.answerTypeChangeHint")}
					</p>
				)}
			</div>

			<div className="space-y-1.5">
				<Label className="text-xs">
					{t("automation.nodeConfig.jev.instructionsLabel")}
				</Label>
				<Textarea
					value={instructions}
					onChange={(e) => setInstructions(e.target.value)}
					placeholder={t(
						`automation.nodeConfig.jev.instructionsPlaceholder.${answerType}`,
					)}
					rows={3}
					disabled={!canEdit}
					className="text-xs"
				/>
			</div>

			{answerType === "choice" && (
				<div className="space-y-2">
					<div className="text-xs font-semibold text-muted-foreground">
						{t("automation.nodeConfig.jev.optionsTitle")}
					</div>
					{choiceOptions.map((opt, i) => (
						<div
							// biome-ignore lint/suspicious/noArrayIndexKey: option keys aren't stable input keys until saved
							key={i}
							className="flex items-center gap-1.5"
						>
							<Input
								value={opt.key}
								onChange={(e) =>
									setChoiceOptions((prev) =>
										prev.map((o, idx) =>
											idx === i ? { ...o, key: e.target.value } : o,
										),
									)
								}
								placeholder={t(
									"automation.nodeConfig.jev.optionKeyPlaceholder",
								)}
								disabled={!canEdit}
								className="h-7 w-28 text-xs font-mono"
							/>
							<Input
								value={opt.description}
								onChange={(e) =>
									setChoiceOptions((prev) =>
										prev.map((o, idx) =>
											idx === i ? { ...o, description: e.target.value } : o,
										),
									)
								}
								placeholder={t(
									"automation.nodeConfig.jev.optionDescriptionPlaceholder",
								)}
								disabled={!canEdit}
								className="h-7 flex-1 text-xs"
							/>
							{canEdit && (
								<button
									type="button"
									onClick={() =>
										setChoiceOptions((prev) =>
											prev.filter((_, idx) => idx !== i),
										)
									}
									className="shrink-0 text-muted-foreground hover:text-destructive"
								>
									<Trash2 className="size-3.5" />
								</button>
							)}
						</div>
					))}
					{canEdit && (
						<Button
							variant="outline"
							size="sm"
							className="w-full gap-1.5"
							onClick={() =>
								setChoiceOptions((prev) => [
									...prev,
									{ key: "", description: "" },
								])
							}
						>
							<Plus className="size-3.5" />
							{t("automation.nodeConfig.jev.addOption")}
						</Button>
					)}
				</div>
			)}

			{answerType === "score" && (
				<div className="space-y-2">
					<div className="text-xs font-semibold text-muted-foreground">
						{t("automation.nodeConfig.jev.levelsTitle")}
					</div>
					{scoreLevels.map((level, i) => (
						<div
							// biome-ignore lint/suspicious/noArrayIndexKey: levels aren't stable input keys until saved
							key={i}
							className="flex items-center gap-1.5"
						>
							<span className="w-4 shrink-0 text-center text-[10px] text-muted-foreground">
								{i}
							</span>
							<Input
								value={level}
								onChange={(e) =>
									setScoreLevels((prev) =>
										prev.map((l, idx) => (idx === i ? e.target.value : l)),
									)
								}
								placeholder={t("automation.nodeConfig.jev.levelPlaceholder")}
								disabled={!canEdit}
								className="h-7 flex-1 text-xs"
							/>
							{canEdit && scoreLevels.length > 2 && (
								<button
									type="button"
									onClick={() =>
										setScoreLevels((prev) => prev.filter((_, idx) => idx !== i))
									}
									className="shrink-0 text-muted-foreground hover:text-destructive"
								>
									<Trash2 className="size-3.5" />
								</button>
							)}
						</div>
					))}
					{canEdit && scoreLevels.length < 10 && (
						<Button
							variant="outline"
							size="sm"
							className="w-full gap-1.5"
							onClick={() => setScoreLevels((prev) => [...prev, ""])}
						>
							<Plus className="size-3.5" />
							{t("automation.nodeConfig.jev.addLevel")}
						</Button>
					)}
				</div>
			)}

			<div className="space-y-1.5">
				<Label className="text-xs">
					{answerType === "noul"
						? t("automation.nodeConfig.jev.trueThresholdLabel")
						: t("automation.nodeConfig.jev.confidenceThresholdLabel")}
				</Label>
				<Input
					type="number"
					min={0}
					max={1}
					step={0.05}
					value={threshold}
					onChange={(e) =>
						setThreshold(Math.min(1, Math.max(0, Number(e.target.value))))
					}
					disabled={!canEdit}
					className="h-7 w-24 text-xs"
				/>
				<p className="text-[11px] text-muted-foreground">
					{t("automation.nodeConfig.jev.thresholdHint")}
				</p>
			</div>

			<div className="rounded-lg border border-dashed border-border/60 p-2.5 text-xs text-muted-foreground">
				{t("automation.nodeConfig.condition.elseLabel")}
			</div>

			{canEdit && (
				<SaveButton saving={saving} disabled={!canSave} onClick={save} />
			)}
		</div>
	);
}

function optionsToRows(
	options: Record<string, string> | undefined,
): { key: string; description: string }[] {
	return Object.entries(options ?? {}).map(([key, description]) => ({
		key,
		description,
	}));
}

// ── Outbound secret references ───────────────────────────────────────────────
//
// A credential never belongs in a node config: the builder round-trips the whole
// config to everyone with workflows:read, so an Authorization header written here
// is published to the project. What is stored instead is a reference —
// "secret:" plus a row from the secrets table — and the worker swaps in the
// plaintext inside its own process, immediately before the request.

/** Splices `insert` over the caret's selection in a still-mounted field.
 * `selectionStart` survives a blur, which matters because opening the menu moves
 * focus away from the input before the pick lands. */
function insertAtCaret(
	el: HTMLInputElement | HTMLTextAreaElement | null,
	current: string,
	insert: string,
	apply: (next: string) => void,
): void {
	const start = el?.selectionStart ?? current.length;
	const end = el?.selectionEnd ?? start;
	apply(current.slice(0, start) + insert + current.slice(end));
	// Leave the caret after the reference so a second pick doesn't nest.
	requestAnimationFrame(() => {
		el?.setSelectionRange(start + insert.length, start + insert.length);
	});
}

interface SecretRefMenuProps {
	secrets: HttpSecret[];
	projectId: string;
	disabled?: boolean;
	/** A label to pre-fill the create form with — the header name it goes under. */
	suggestedName?: string;
	/** Hands the chosen reference back to whichever field opened the menu. */
	onPick: (secret: HttpSecret) => void;
}

/**
 * The "секрет" control beside a url, header value or body: pick a stored secret
 * to insert its reference, or store a new one without leaving the node.
 *
 * An empty list is still worth rendering — the block's author is the person who
 * knows which value belongs in the vault, and the create path is the whole point.
 */
function SecretRefMenu({
	secrets,
	projectId,
	disabled,
	suggestedName,
	onPick,
}: SecretRefMenuProps) {
	const { t } = useTranslation("projects");
	const [createOpen, setCreateOpen] = useState(false);

	return (
		<>
			<DropdownMenu>
				<DropdownMenuTrigger
					disabled={disabled}
					title={t("automation.nodeConfig.action.secretMenuTitle")}
					className="flex h-7 shrink-0 items-center gap-1 rounded-lg border border-input bg-transparent px-2 text-xs outline-none transition-colors hover:bg-accent focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-50 dark:bg-input/30"
				>
					<KeyRound className="size-3.5" />
					{t("automation.nodeConfig.action.secretMenuTitle")}
				</DropdownMenuTrigger>
				<DropdownMenuContent
					align="end"
					className="max-h-64 w-56 overflow-y-auto"
				>
					{secrets.length === 0 ? (
						<DropdownMenuItem disabled>
							{t("automation.nodeConfig.action.noSecrets")}
						</DropdownMenuItem>
					) : (
						secrets.map((secret) => (
							<DropdownMenuItem
								key={secret.id}
								onClick={() => onPick(secret)}
								className="flex flex-col items-start gap-0.5"
							>
								<span className="truncate text-xs">{secret.name}</span>
								<span className="truncate font-mono text-[10px] text-muted-foreground">
									{secret.reference}
								</span>
							</DropdownMenuItem>
						))
					)}
					<DropdownMenuSeparator />
					<DropdownMenuItem
						onClick={() => setCreateOpen(true)}
						className="text-xs"
					>
						{t("automation.nodeConfig.action.newSecret")}
					</DropdownMenuItem>
				</DropdownMenuContent>
			</DropdownMenu>

			<HttpSecretDialog
				open={createOpen}
				projectId={projectId}
				suggestedName={suggestedName}
				onStored={onPick}
				onOpenChange={setCreateOpen}
			/>
		</>
	);
}

/**
 * A field whose value may carry a secret reference — the url or the body — with
 * the menu beside it. The reference is spliced in at the caret, so writing
 * `?token=…` or `{"token":"…"}` means typing around the placeholder rather than
 * retyping the field after picking it.
 */
function SecretField({
	label,
	value,
	onChange,
	secrets,
	projectId,
	disabled,
	multiline,
	placeholder,
	textareaClassName,
}: {
	label: string;
	value: string;
	onChange: (next: string) => void;
	secrets: HttpSecret[];
	projectId: string;
	disabled: boolean;
	multiline?: boolean;
	placeholder?: string;
	textareaClassName?: string;
}) {
	const ref = useRef<HTMLInputElement & HTMLTextAreaElement>(null);
	const fieldId = useId();
	const pick = (secret: HttpSecret) =>
		insertAtCaret(ref.current, value, secret.reference, onChange);

	return (
		<div className="space-y-1.5">
			<Label htmlFor={fieldId}>{label}</Label>
			<div className="flex items-start gap-1.5">
				{multiline ? (
					<Textarea
						id={fieldId}
						ref={ref}
						value={value}
						rows={4}
						placeholder={placeholder}
						disabled={disabled}
						className={cn("font-mono text-xs", textareaClassName)}
						onChange={(e) => onChange(e.target.value)}
					/>
				) : (
					<Input
						id={fieldId}
						ref={ref}
						value={value}
						placeholder={placeholder}
						disabled={disabled}
						onChange={(e) => onChange(e.target.value)}
					/>
				)}
				<SecretRefMenu
					secrets={secrets}
					projectId={projectId}
					disabled={disabled}
					onPick={pick}
				/>
			</div>
		</div>
	);
}

/**
 * The header rows of an outbound block, each with its own secret menu.
 *
 * A row whose name is one the API treats as a credential and whose value is a
 * literal gets the warning underneath it: activating the workflow would be
 * refused, and the fix belongs here rather than in an error the author only sees
 * on the activation click.
 */
function OutboundHeaderRows({
	rows,
	onChange,
	secrets,
	projectId,
	disabled,
}: {
	rows: { key: string; value: string }[];
	onChange: (next: { key: string; value: string }[]) => void;
	secrets: HttpSecret[];
	projectId: string;
	disabled: boolean;
}) {
	const { t } = useTranslation("projects");
	const valueRefs = useRef<Record<number, HTMLInputElement | null>>({});
	const setRow = (
		index: number,
		patch: Partial<{ key: string; value: string }>,
	) =>
		onChange(rows.map((row, i) => (i === index ? { ...row, ...patch } : row)));

	return (
		<div className="space-y-1.5">
			<Label>{t("automation.nodeConfig.action.headersLabel")}</Label>
			{rows.map((row, i) => (
				<div
					// biome-ignore lint/suspicious/noArrayIndexKey: header rows aren't stable input keys until saved
					key={i}
					className="flex flex-col gap-1"
				>
					<div className="flex items-center gap-1.5">
						<Input
							value={row.key}
							onChange={(e) => setRow(i, { key: e.target.value })}
							placeholder={t(
								"automation.nodeConfig.action.headerKeyPlaceholder",
							)}
							disabled={disabled}
							className="h-7 text-xs"
						/>
						<Input
							ref={(el) => {
								valueRefs.current[i] = el;
							}}
							value={row.value}
							onChange={(e) => setRow(i, { value: e.target.value })}
							placeholder={t(
								"automation.nodeConfig.action.headerValuePlaceholder",
							)}
							disabled={disabled}
							className="h-7 text-xs"
						/>
						<SecretRefMenu
							secrets={secrets}
							projectId={projectId}
							disabled={disabled}
							suggestedName={row.key.trim() || undefined}
							onPick={(secret) =>
								insertAtCaret(
									valueRefs.current[i] ?? null,
									row.value,
									secret.reference,
									(next) => setRow(i, { value: next }),
								)
							}
						/>
						{!disabled && (
							<button
								type="button"
								onClick={() => onChange(rows.filter((_, idx) => idx !== i))}
								className="shrink-0 text-muted-foreground hover:text-destructive"
							>
								<Trash2 className="size-3.5" />
							</button>
						)}
					</div>
					{isSecretRef(row.value) ? (
						<p className="truncate text-xs text-muted-foreground">
							{t("automation.nodeConfig.action.secretPointsAt", {
								name:
									secrets.find((s) => s.reference === row.value.trim())?.name ??
									t("automation.nodeConfig.action.secretUnresolved"),
							})}
						</p>
					) : null}
					{isLiteralCredentialHeader(row.key, row.value) ? (
						<LiteralCredentialNotice
							projectId={projectId}
							name={row.key.trim()}
							onMigrated={(secret) => setRow(i, { value: secret.reference })}
						/>
					) : null}
				</div>
			))}
			{!disabled && (
				<Button
					variant="outline"
					size="sm"
					className="w-full gap-1.5"
					onClick={() => onChange([...rows, { key: "", value: "" }])}
				>
					<Plus className="size-3.5" />
					{t("automation.nodeConfig.action.addHeader")}
				</Button>
			)}
		</div>
	);
}

/**
 * The two repeat-protection settings every outbound block carries.
 *
 * `idempotency_key` declares what identifies the business case as a template.
 * Left empty, the ledger keys the call on the run id — which still suppresses a
 * re-walk of one run but lets a replayed trigger send again, so a block with a
 * side effect outside Interstorm PRO should name its own key.
 */
function OutboundPolicyFields({
	idempotencyKey,
	onIdempotencyKey,
	saveResponse,
	onSaveResponse,
	canEdit,
}: {
	idempotencyKey: string;
	onIdempotencyKey: (value: string) => void;
	saveResponse: boolean;
	onSaveResponse: (value: boolean) => void;
	canEdit: boolean;
}) {
	const { t } = useTranslation("projects");
	const keyId = useId();
	const switchId = useId();
	const over = idempotencyKey.trim().length > IDEMPOTENCY_KEY_MAX;

	return (
		<div className="space-y-2 rounded-lg border p-3">
			<div className="space-y-1.5">
				<Label htmlFor={keyId}>
					{t("automation.nodeConfig.action.idempotencyKeyLabel")}
				</Label>
				<Input
					id={keyId}
					value={idempotencyKey}
					onChange={(e) => onIdempotencyKey(e.target.value)}
					disabled={!canEdit}
					placeholder="{{task.custom_field.order_no}}"
					className="h-7 font-mono text-xs"
				/>
				<p className="text-xs text-muted-foreground">
					{over
						? t("automation.nodeConfig.action.idempotencyKeyTooLong", {
								max: IDEMPOTENCY_KEY_MAX,
							})
						: t("automation.nodeConfig.action.idempotencyKeyHint")}
				</p>
			</div>
			<div className="flex items-start justify-between gap-3">
				<div className="min-w-0">
					<Label htmlFor={switchId}>
						{t("automation.nodeConfig.action.saveResponseLabel")}
					</Label>
					<p className="mt-0.5 text-xs text-muted-foreground">
						{t("automation.nodeConfig.action.saveResponseHint")}
					</p>
				</div>
				<Switch
					id={switchId}
					checked={saveResponse}
					onCheckedChange={onSaveResponse}
					disabled={!canEdit}
				/>
			</div>
		</div>
	);
}

/**
 * Shown while a header still holds a literal token. Activating the workflow
 * would fail with AUTOMATION_CREDENTIAL_IN_CONFIG; this offers the way out in the
 * place the mistake was made — store the value, put its reference back here.
 * The row's own "секрет" menu covers picking a secret that is already stored.
 */
function LiteralCredentialNotice({
	projectId,
	name,
	onMigrated,
}: {
	projectId: string;
	name: string;
	onMigrated: (secret: HttpSecret) => void;
}) {
	const { t } = useTranslation("projects");
	const [open, setOpen] = useState(false);

	return (
		<>
			<InlineNotice tone="warning">
				<div className="flex flex-wrap items-center justify-between gap-2">
					<span>
						{t("automation.nodeConfig.action.credentialInConfig", { name })}
					</span>
					<Button
						type="button"
						variant="outline"
						size="sm"
						className="h-6 gap-1 text-xs"
						onClick={() => setOpen(true)}
					>
						<ShieldAlert className="size-3.5" />
						{t("automation.nodeConfig.action.migrateToSecret")}
					</Button>
				</div>
			</InlineNotice>

			{/* The value is typed into the create form rather than prefilled: it
			    is already on screen in the header row, and copying it into a
			    second field only spreads the same exposure. */}
			<HttpSecretDialog
				open={open}
				projectId={projectId}
				suggestedName={name}
				onStored={(secret) => {
					onMigrated(secret);
					setOpen(false);
				}}
				onOpenChange={setOpen}
			/>
		</>
	);
}

// ── Action config form ───────────────────────────────────────────────────────

// splitMailAddresses reads the recipient box the way an author writes it: one
// address per line, or several on a line separated the way an address bar
// separates them. Each entry may still be a {{…}} template, so nothing here
// checks that it looks like an address — the run drops a placeholder that never
// resolved, and the server bounds the length.
function splitMailAddresses(raw: string): string[] {
	return raw
		.split(/[\n,;]+/)
		.map((address) => address.trim())
		.filter((address) => address !== "");
}

function ActionConfigForm({
	type,
	config,
	projectId,
	statuses,
	customFields,
	taskTypes,
	canEdit,
	onSave,
	saving,
}: {
	type: string;
	config: ActionConfig;
	projectId: string;
	statuses: TaskStatus[];
	customFields: CustomFieldDefinition[];
	taskTypes: TaskType[];
	canEdit: boolean;
	onSave: (config: Record<string, unknown>) => void;
	saving?: boolean;
}) {
	const { t } = useTranslation("projects");
	const [target, setTarget] = useState<TaskTarget | undefined>(config.target);
	const [message, setMessage] = useState(config.message ?? "");
	const [method, setMethod] = useState(config.method ?? "GET");
	const [url, setUrl] = useState(config.url ?? "");
	const [headerRows, setHeaderRows] = useState<
		{ key: string; value: string }[]
	>(
		config.headers
			? Object.entries(config.headers).map(([key, value]) => ({
					key,
					value,
				}))
			: [],
	);
	const [body, setBody] = useState(config.body ?? "");
	// call_api's ledger key and response-retention choice. docauto_send keeps its
	// own pair below: the API embeds one OutboundPolicy per block, so a node is
	// only ever one of the two types and the two never have to be kept in sync.
	const [idempotencyKey, setIdempotencyKey] = useState(
		config.idempotency_key ?? "",
	);
	const [saveResponse, setSaveResponse] = useState(
		config.save_response ?? false,
	);
	const [waitMinutes, setWaitMinutes] = useState(
		config.wait_minutes?.toString() ?? "",
	);
	const [sprintName, setSprintName] = useState(
		config.sprint_update?.name ?? "",
	);
	const [sprintStartDate, setSprintStartDate] = useState(
		config.sprint_update?.start_date ?? "",
	);
	const [sprintEndDate, setSprintEndDate] = useState(
		config.sprint_update?.end_date ?? "",
	);
	const [sprintGoal, setSprintGoal] = useState(
		config.sprint_update?.goal ?? "",
	);
	const [sprintStatus, setSprintStatus] = useState(
		config.sprint_update?.status ?? "",
	);
	const [moveToSprintId, setMoveToSprintId] = useState(
		config.move_to_sprint_id ?? "",
	);
	// docauto_parse_scan / docauto_fill_form: the published form the block
	// works on. Drafts are listed by the form editor only — a block pinned to
	// a draft could not run, so the picker offers published forms alone.
	const [docautoFormId, setDocautoFormId] = useState(
		config.docauto?.form_id ?? "",
	);
	// How the parse block extracts values: masks and patterns first with the
	// model for the rest (auto, the default), never the model, or always it.
	const [docautoStrategy, setDocautoStrategy] =
		useState<DocautoExtractionStrategy>(config.docauto?.strategy ?? "auto");
	// docauto_send_document: what goes on the wire and where. The method stays
	// empty until the user picks one, so the panel can show the block's own
	// default (POST for JSON, PUT for a file) rather than pretending to know.
	const [sendSource, setSendSource] = useState<DocautoSendSource>(
		config.docauto_send?.source ?? "json",
	);
	const [sendMethod, setSendMethod] = useState(
		config.docauto_send?.method ?? "",
	);
	const [sendUrl, setSendUrl] = useState(config.docauto_send?.url ?? "");
	const [sendHeaderRows, setSendHeaderRows] = useState<
		{ key: string; value: string }[]
	>(
		config.docauto_send?.headers
			? Object.entries(config.docauto_send.headers).map(([key, value]) => ({
					key,
					value,
				}))
			: [],
	);
	const [sendBody, setSendBody] = useState(config.docauto_send?.body ?? "");
	const [sendFieldName, setSendFieldName] = useState(
		config.docauto_send?.field_name ?? "",
	);
	const [sendFileName, setSendFileName] = useState(
		config.docauto_send?.file_name ?? "",
	);
	const [sendIdempotencyKey, setSendIdempotencyKey] = useState(
		config.docauto_send?.idempotency_key ?? "",
	);
	const [sendSaveResponse, setSendSaveResponse] = useState(
		config.docauto_send?.save_response ?? false,
	);
	// The secrets a reference may point at: this project's rows plus the
	// workspace's, which every project is allowed to use. Loaded only for the two
	// blocks that put a value on the wire.
	const httpSecrets = useQuery({
		...httpSecretsQueryOptions(projectId),
		enabled: type === "call_api" || type === "docauto_send_document",
	});
	const secrets = httpSecrets.data ?? [];
	const docautoForms = useQuery({
		...docautoFormsQueryOptions(projectId),
		enabled:
			type === "docauto_parse_scan" ||
			type === "docauto_fill_form" ||
			type === "docauto_verify_document",
	});

	// drive_folder_files: which folder, read with whose eyes. The folder is
	// picked by browsing the very access the block will save, so a folder a
	// person can see here is a folder the run can read. The trail holds the
	// folders walked down to the selection (root first) rather than computing
	// a parent: a share link and a disk path disagree about what that is.
	const driveCfg = config.drive;
	const [driveMode, setDriveMode] = useState<DriveAccessMode>(
		driveCfg?.access.mode ?? "public",
	);
	const [drivePublicKey, setDrivePublicKey] = useState(
		driveCfg?.access.public_key ?? "",
	);
	const [driveConnectionId, setDriveConnectionId] = useState(
		driveCfg?.access.connection_id ?? "",
	);
	const [driveAccountId, setDriveAccountId] = useState(
		driveCfg?.access.user_account_id ?? "",
	);
	// The member a personal block is bound to. Kept as it is even when somebody
	// else opens the panel, so saving from another account cannot quietly move
	// the block onto that person's drive.
	const [driveOwnerId, setDriveOwnerId] = useState(
		driveCfg?.access.owner_user_id ?? "",
	);
	const [driveTrail, setDriveTrail] = useState<string[]>(
		driveCfg?.path ? [driveCfg.path] : [],
	);
	const [driveRecursive, setDriveRecursive] = useState(
		driveCfg?.recursive ?? false,
	);
	const [driveExtensions, setDriveExtensions] = useState(
		(driveCfg?.extensions ?? []).join(", "),
	);
	const [driveBackfill, setDriveBackfill] = useState(
		driveCfg?.backfill ?? false,
	);
	const [drivePortion, setDrivePortion] = useState(
		String(driveCfg?.portion || DRIVE_PORTION_DEFAULT),
	);
	const [driveMaxFileMB, setDriveMaxFileMB] = useState(
		String(driveCfg?.max_file_mb || DRIVE_MAX_FILE_MB_DEFAULT),
	);
	const isDriveBlock = type === "drive_folder_files";
	const driveConnections = useQuery({
		...driveConnectionsQueryOptions(projectId),
		enabled: isDriveBlock,
	});
	const driveAccounts = useQuery({
		...driveAccountsQueryOptions(),
		enabled: isDriveBlock,
	});
	const currentUser = useQuery({
		...currentUserQueryOptions,
		enabled: isDriveBlock,
	});
	const drivePath = driveTrail[driveTrail.length - 1] ?? "";
	// A personal block belongs to the member it was bound to. The API refuses to
	// list another member's account, so the picker says whose access this is and
	// leaves the folder alone instead of offering somebody else's.
	const driveMine = !driveOwnerId || driveOwnerId === currentUser.data?.id;
	const driveAccess: DriveAccessQuery =
		driveMode === "public"
			? { mode: "public", public_key: drivePublicKey.trim() }
			: driveMode === "connection"
				? { mode: "connection", connection_id: driveConnectionId }
				: { mode: "personal", account_id: driveAccountId };
	const driveAccessReady =
		driveMode === "public"
			? drivePublicKey.trim() !== ""
			: driveMode === "connection"
				? driveConnectionId !== ""
				: driveAccountId !== "";
	// A block bound to another member still saves — whoever edits the file
	// types or the limits should not be blocked by the folder being somebody
	// else's — but it cannot be browsed: the API only lists one's own accounts.
	const driveBrowsable =
		driveAccessReady && (driveMode !== "personal" || driveMine);
	const driveListing = useQuery({
		...driveBrowseQueryOptions(
			driveAccess,
			drivePath,
			projectId,
			isDriveBlock && driveBrowsable,
		),
	});
	// mail_send / mail_wait_reply: the letter to write, or the request to wait on.
	// Addresses are edited as one box each and split on save, because pasting a
	// distribution list beats clicking "add" eight times.
	const mailCfg = config.mail;
	const [mailMailboxId, setMailMailboxId] = useState(mailCfg?.mailbox_id ?? "");
	const [mailTo, setMailTo] = useState((mailCfg?.to ?? []).join("\n"));
	const [mailCc, setMailCc] = useState((mailCfg?.cc ?? []).join("\n"));
	const [mailSubject, setMailSubject] = useState(mailCfg?.subject ?? "");
	const [mailText, setMailText] = useState(mailCfg?.text ?? "");
	const [mailHtml, setMailHtml] = useState(mailCfg?.html ?? "");
	const [mailThread, setMailThread] = useState(mailCfg?.thread_id ?? "");
	const [mailKey, setMailKey] = useState(mailCfg?.idempotency_key ?? "");
	const [mailWait, setMailWait] = useState(
		mailCfg?.wait_minutes?.toString() ?? "",
	);
	const isMailBlock = type === "mail_send" || type === MAIL_WAIT_NODE_TYPE;
	// The picker reads a mail:read resource. Someone without it still configures
	// the block — the automation is theirs to build — but from the block's own
	// fields, not from a list of the team's addresses they may not see.
	const { hasProjectPermission: mayReadMail } =
		useProjectPermissions(projectId);
	const canReadMailboxes = mayReadMail("mail:read");
	const mailboxRows = useQuery({
		...mailboxesQueryOptions(projectId),
		enabled: isMailBlock && canReadMailboxes,
	});

	function clearDriveFolder() {
		setDriveTrail([]);
	}

	// update_task's fields, each independently enabled — an unset field is
	// left untouched on the task; only enabled fields are sent.
	const isCreate = type === "create_task";
	// The blocks whose target may name a task in another project — the same set the
	// server checks (CrossProjectReachableActions). Conditions never ask: a grant
	// says work may be sent there, not that anything there may be read.
	const mayWriteAcross =
		type === "create_task" || type === "update_task" || type === "add_comment";
	const [memberId, setMemberId] = useState(config.member_id ?? "");
	const [codeInterpreter, setCodeInterpreter] = useState(
		config.code_interpreter ?? false,
	);
	// Same rule as the chat composer's sandbox pill: only a chat agent without
	// a static default environment runs in a disposable sandbox, so only it
	// can escalate into one. The switch itself stays visible either way — a
	// disabled switch with the reason under it beats a control that silently
	// disappears when the agent changes.
	const getMember = useMemberDirectory(projectId);
	const getAgent = useAgentDirectory(projectId);
	const pickedAgent = getAgent(getMember(memberId || null)?.agent_id);
	// The directory entry type is the chattable subset, because the global
	// listing has no configuration. An automation node always picks among the
	// agents visible in this project, where the lookup goes through listAgents
	// and does carry the pinned environment.
	const pinnedEnvironmentId = (
		pickedAgent as { default_environment_id?: string | null } | undefined
	)?.default_environment_id;
	const sandboxOffered =
		pickedAgent?.agent_type === "chat" && !pinnedEnvironmentId;
	useEffect(() => {
		if (!sandboxOffered) setCodeInterpreter(false);
	}, [sandboxOffered]);
	const [rows, setRows] = useState<ParsedFieldConfig>(() =>
		parseFieldConfig(config.update ?? config.create, isCreate),
	);
	const fields = rows.fields;
	const enabled = rows.enabled;
	const fieldOrder = isCreate ? CREATE_FIELD_ORDER : FIELD_UPDATE_ORDER;
	const [createLink, setCreateLink] = useState<string>(
		config.create?.link ?? "",
	);
	// create_task's destination project. Only a site project is bound by a
	// cross-project allow-list, so the read runs for this node type alone and a
	// standard project never grows the control. A node saved with a destination
	// the list no longer grants stays editable — the server refuses it on save
	// with its own reason, and pretending otherwise would hide what is broken.
	const [createProject, setCreateProject] = useState<string>(
		config.create?.project_id ?? "",
	);
	const crossTargets = useQuery({
		...projectCrossAccessTargetsQueryOptions(projectId),
		enabled: mayWriteAcross,
	});
	// Only a site project is bound by the allow-list, so a standard project gets
	// no control at all — `constrained` is false there and the node keeps saving
	// exactly the payload it saved before this field existed.
	const crossConstrained = crossTargets.data?.constrained === true;
	const crossDestinations = (crossTargets.data?.targets ?? []).filter(
		(destination) => destination.project_id !== projectId,
	);
	const foreignCreateProject =
		isCreate && createProject !== "" && createProject !== projectId;

	// Choosing a destination that isn't this project drops everything bound to the
	// home project's board: leaving those rows in place would show the user a
	// status they can see but the task cannot receive.
	function pickCreateDestination(value: string | null) {
		const next = !value || value === "__home__" ? "" : value;
		setCreateProject(next);
		if (next === "" || next === projectId) return;
		setCreateLink("");
		setRows((prev) => {
			const kept = [...prev.enabled].filter(
				(k) => !DESTINATION_BOUND_FIELDS.includes(k),
			);
			if (kept.length === prev.enabled.size) return prev;
			const fields = { ...prev.fields };
			const ops = { ...prev.ops };
			const dyn = { ...prev.dyn };
			for (const key of DESTINATION_BOUND_FIELDS) {
				delete fields[key];
				delete ops[key];
				delete dyn[key];
			}
			return { fields, enabled: new Set(kept), ops, dyn };
		});
	}
	const [commentText, setCommentText] = useState(config.comment?.text ?? "");
	const [notifyRecipients, setNotifyRecipients] = useState<NotifyRecipient[]>(
		config.notify?.recipients ?? [],
	);
	const [notifyMembers, setNotifyMembers] = useState<string[]>(
		config.notify?.member_ids ?? [],
	);
	const [notifyMessage, setNotifyMessage] = useState(
		config.notify?.message ?? "",
	);
	const [linkType, setLinkType] = useState<LinkType>(
		config.link?.type ?? "relates_to",
	);
	const [linkTo, setLinkTo] = useState<TaskTarget>(
		config.link?.to ?? { kind: "parent" },
	);

	function toggleField(key: UpdatableField, on: boolean) {
		setRows((prev) => {
			const nextEnabled = new Set(prev.enabled);
			if (on) nextEnabled.add(key);
			else nextEnabled.delete(key);
			return { ...prev, enabled: nextEnabled };
		});
	}

	function setFieldValue<K extends UpdatableField>(
		key: K,
		value: TaskFieldUpdate[K],
	) {
		setRows((prev) => ({ ...prev, fields: { ...prev.fields, [key]: value } }));
	}

	function setFieldOp(key: UpdatableField, op: FieldOp) {
		setRows((prev) => ({ ...prev, ops: { ...prev.ops, [key]: op } }));
	}

	function setFieldDynamic(key: UpdatableField, patch: Partial<DynamicValue>) {
		setRows((prev) => ({
			...prev,
			dyn: {
				...prev.dyn,
				[key]: { source: "task", ...prev.dyn[key], ...patch },
			},
		}));
	}

	if (type === "trigger_ai_agent") {
		return (
			<div className="space-y-3">
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.action.agentLabel")}</Label>
					<MemberSelect
						projectId={projectId}
						value={memberId}
						onChange={setMemberId}
						disabled={!canEdit}
						memberType="agent"
					/>
				</div>
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.action.messageLabel")}</Label>
					<Textarea
						value={message}
						onChange={(e) => setMessage(e.target.value)}
						placeholder={t("automation.nodeConfig.action.messagePlaceholder")}
						rows={4}
						disabled={!canEdit}
					/>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.action.variablesHint")}
					</p>
				</div>
				<div className="space-y-1">
					<Label className="text-[10px] text-muted-foreground">
						{t("automation.nodeConfig.target.label")}
					</Label>
					<TaskTargetSelector
						projectId={projectId}
						target={target}
						onChange={setTarget}
						canEdit={canEdit}
					/>
				</div>
				<div className="space-y-1.5">
					<div className="flex items-center justify-between gap-2">
						<Label htmlFor="automation-code-interpreter">
							{t("automation.nodeConfig.action.sandboxLabel")}
						</Label>
						<Switch
							id="automation-code-interpreter"
							checked={codeInterpreter}
							onCheckedChange={setCodeInterpreter}
							disabled={!canEdit || !sandboxOffered}
						/>
					</div>
					<p className="text-xs text-muted-foreground">
						{sandboxOffered
							? t("automation.nodeConfig.action.sandboxHint")
							: t(sandboxUnavailableHintKey(pickedAgent))}
					</p>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						disabled={!memberId}
						onClick={() =>
							onSave({
								member_id: memberId,
								message,
								target,
								code_interpreter: sandboxOffered && codeInterpreter,
							})
						}
					/>
				)}
			</div>
		);
	}

	if (type === "add_comment") {
		return (
			<div className="space-y-3">
				<p className="text-xs text-muted-foreground">
					{t("automation.nodeConfig.action.commentHint")}
				</p>
				<div className="space-y-1.5">
					<Label htmlFor="automation-comment-text">
						{t("automation.nodeConfig.action.commentTextLabel")}
					</Label>
					<Textarea
						id="automation-comment-text"
						value={commentText}
						onChange={(e) => setCommentText(e.target.value)}
						placeholder={t("automation.nodeConfig.action.commentPlaceholder")}
						rows={4}
						disabled={!canEdit}
					/>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.action.variablesHint")}
					</p>
				</div>
				<ActionTargetField
					projectId={projectId}
					target={target}
					onChange={setTarget}
					canEdit={canEdit}
					cross={crossDestinations}
				/>
				{canEdit && (
					<SaveButton
						saving={saving}
						disabled={commentText.trim() === ""}
						onClick={() => onSave({ comment: { text: commentText }, target })}
					/>
				)}
			</div>
		);
	}

	if (type === "notify") {
		const recipientOptions: NotifyRecipient[] = [
			"assignees",
			"reporter",
			"parent_assignees",
		];
		return (
			<div className="space-y-3">
				<p className="text-xs text-muted-foreground">
					{t("automation.nodeConfig.action.notifyHint")}
				</p>
				<div className="space-y-1.5">
					<Label>
						{t("automation.nodeConfig.action.notifyRecipientsLabel")}
					</Label>
					<div className="space-y-1.5 rounded-lg border border-border/60 p-2.5">
						{recipientOptions.map((r) => (
							<div
								key={r}
								className="flex items-center justify-between gap-2 text-xs"
							>
								<Label
									htmlFor={`notify-recipient-${r}`}
									className="text-xs font-normal"
								>
									{t(`automation.nodeConfig.action.notifyRecipients.${r}`)}
								</Label>
								<Switch
									id={`notify-recipient-${r}`}
									checked={notifyRecipients.includes(r)}
									onCheckedChange={(on) =>
										setNotifyRecipients((prev) =>
											on ? [...prev, r] : prev.filter((x) => x !== r),
										)
									}
									disabled={!canEdit}
								/>
							</div>
						))}
					</div>
				</div>
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.action.notifyMembersLabel")}</Label>
					<MemberListPicker
						projectId={projectId}
						value={notifyMembers}
						onChange={setNotifyMembers}
						canEdit={canEdit}
					/>
				</div>
				<div className="space-y-1.5">
					<Label htmlFor="automation-notify-message">
						{t("automation.nodeConfig.action.notifyMessageLabel")}
					</Label>
					<Textarea
						id="automation-notify-message"
						value={notifyMessage}
						onChange={(e) => setNotifyMessage(e.target.value)}
						placeholder={t(
							"automation.nodeConfig.action.notifyMessagePlaceholder",
						)}
						rows={3}
						disabled={!canEdit}
					/>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.action.variablesHint")}
					</p>
				</div>
				<ActionTargetField
					projectId={projectId}
					target={target}
					onChange={setTarget}
					canEdit={canEdit}
				/>
				{canEdit && (
					<SaveButton
						saving={saving}
						disabled={
							notifyMessage.trim() === "" ||
							(notifyRecipients.length === 0 && notifyMembers.length === 0)
						}
						onClick={() =>
							onSave({
								notify: {
									recipients: notifyRecipients,
									member_ids: notifyMembers,
									message: notifyMessage,
								},
								target,
							})
						}
					/>
				)}
			</div>
		);
	}

	if (type === "link_task") {
		return (
			<div className="space-y-3">
				<p className="text-xs text-muted-foreground">
					{t("automation.nodeConfig.action.linkHint")}
				</p>
				<ActionTargetField
					projectId={projectId}
					target={target}
					onChange={setTarget}
					canEdit={canEdit}
				/>
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.action.linkTypeLabel")}</Label>
					<Select
						value={linkType}
						onValueChange={(v) => v && setLinkType(v as LinkType)}
						disabled={!canEdit}
					>
						<SelectTrigger className="w-full">
							<SelectValue>
								{t(`automation.nodeConfig.action.linkTypes.${linkType}`)}
							</SelectValue>
						</SelectTrigger>
						<SelectContent>
							{LINK_TYPES.map((lt) => (
								<SelectItem key={lt} value={lt}>
									{t(`automation.nodeConfig.action.linkTypes.${lt}`)}
								</SelectItem>
							))}
						</SelectContent>
					</Select>
				</div>
				<div className="space-y-1">
					<Label className="text-[10px] text-muted-foreground">
						{t("automation.nodeConfig.action.linkToLabel")}
					</Label>
					<TaskTargetSelector
						projectId={projectId}
						target={linkTo}
						onChange={(v) => setLinkTo(v ?? { kind: "self" })}
						canEdit={canEdit}
						kinds={SINGLE_TASK_TARGET_KINDS}
					/>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						disabled={linkTo.kind === "other" && !linkTo.other_task_id}
						onClick={() =>
							onSave({ link: { type: linkType, to: linkTo }, target })
						}
					/>
				)}
			</div>
		);
	}

	if (type === "wait") {
		const minutes = Math.floor(Number(waitMinutes));
		return (
			<div className="space-y-3">
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.action.waitMinutesLabel")}</Label>
					<Input
						type="number"
						min={1}
						step={1}
						value={waitMinutes}
						onChange={(e) => setWaitMinutes(e.target.value)}
						disabled={!canEdit}
					/>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.action.waitMinutesHint")}
					</p>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						disabled={!(minutes > 0)}
						onClick={() => onSave({ wait_minutes: minutes })}
					/>
				)}
			</div>
		);
	}

	if (type === "update_sprint") {
		const hasAnyField =
			sprintName.trim() !== "" ||
			sprintStartDate !== "" ||
			sprintEndDate !== "" ||
			sprintGoal.trim() !== "" ||
			sprintStatus !== "";
		return (
			<div className="space-y-3">
				<p className="text-xs text-muted-foreground">
					{t("automation.nodeConfig.action.updateSprintHint")}{" "}
					{t("automation.nodeConfig.action.variablesHint")}
				</p>
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.action.sprintNameLabel")}</Label>
					<Input
						value={sprintName}
						onChange={(e) => setSprintName(e.target.value)}
						disabled={!canEdit}
					/>
				</div>
				<div className="space-y-1.5">
					<Label>
						{t("automation.nodeConfig.action.sprintStartDateLabel")}
					</Label>
					<Input
						type="date"
						value={toDateInputValue(sprintStartDate)}
						onChange={(e) =>
							setSprintStartDate(fromDateInputValue(e.target.value))
						}
						disabled={!canEdit}
					/>
				</div>
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.action.sprintEndDateLabel")}</Label>
					<Input
						type="date"
						value={toDateInputValue(sprintEndDate)}
						onChange={(e) =>
							setSprintEndDate(fromDateInputValue(e.target.value))
						}
						disabled={!canEdit}
					/>
				</div>
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.action.sprintGoalLabel")}</Label>
					<Textarea
						value={sprintGoal}
						onChange={(e) => setSprintGoal(e.target.value)}
						rows={3}
						disabled={!canEdit}
					/>
				</div>
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.action.sprintStatusLabel")}</Label>
					<Select
						value={sprintStatus || "__unchanged__"}
						onValueChange={(v) =>
							setSprintStatus(
								!v || v === "__unchanged__"
									? ""
									: (v as "planned" | "active" | "completed"),
							)
						}
						disabled={!canEdit}
					>
						<SelectTrigger className="w-full">
							<SelectValue>
								{
									{
										"": t("automation.nodeConfig.action.sprintStatusUnchanged"),
										planned: t(
											"automation.nodeConfig.action.sprintStatusPlanned",
										),
										active: t(
											"automation.nodeConfig.action.sprintStatusActive",
										),
										completed: t(
											"automation.nodeConfig.action.sprintStatusCompleted",
										),
									}[sprintStatus]
								}
							</SelectValue>
						</SelectTrigger>
						<SelectContent>
							<SelectItem value="__unchanged__">
								{t("automation.nodeConfig.action.sprintStatusUnchanged")}
							</SelectItem>
							<SelectItem value="planned">
								{t("automation.nodeConfig.action.sprintStatusPlanned")}
							</SelectItem>
							<SelectItem value="active">
								{t("automation.nodeConfig.action.sprintStatusActive")}
							</SelectItem>
							<SelectItem value="completed">
								{t("automation.nodeConfig.action.sprintStatusCompleted")}
							</SelectItem>
						</SelectContent>
					</Select>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						disabled={!hasAnyField}
						onClick={() =>
							onSave({
								sprint_update: {
									name: sprintName.trim() || undefined,
									start_date: sprintStartDate || undefined,
									end_date: sprintEndDate || undefined,
									goal: sprintGoal.trim() || undefined,
									status: sprintStatus || undefined,
								},
							})
						}
					/>
				)}
			</div>
		);
	}

	if (type === "complete_sprint") {
		return (
			<div className="space-y-3">
				<p className="text-xs text-muted-foreground">
					{t("automation.nodeConfig.action.completeSprintHint")}
				</p>
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.action.moveToSprintLabel")}</Label>
					<SprintSelect
						projectId={projectId}
						value={moveToSprintId}
						onChange={setMoveToSprintId}
						disabled={!canEdit}
						emptyLabel={t("automation.nodeConfig.action.moveToSprintBacklog")}
					/>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.action.moveToSprintHint")}
					</p>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						onClick={() =>
							onSave({ move_to_sprint_id: moveToSprintId || undefined })
						}
					/>
				)}
			</div>
		);
	}

	if (
		type === "docauto_parse_scan" ||
		type === "docauto_fill_form" ||
		type === "docauto_verify_document"
	) {
		const isParse = type === "docauto_parse_scan";
		// The verification block resolves the form from the document it
		// checks, so picking one here only narrows it — hence the explicit
		// "any form" choice.
		const isVerify = type === "docauto_verify_document";
		const published: DocautoForm[] = (docautoForms.data ?? []).filter(
			(form) => form.status === "published",
		);
		const picked = published.find((form) => form.id === docautoFormId);
		const hintKey = isParse
			? "automation.nodeConfig.action.docautoParseHint"
			: isVerify
				? "automation.nodeConfig.action.docautoVerifyHint"
				: "automation.nodeConfig.action.docautoFillHint";
		const docautoPayload = isVerify
			? { form_id: docautoFormId || undefined }
			: {
					form_id: docautoFormId,
					...(isParse ? { strategy: docautoStrategy } : {}),
					// A pinned version is preserved; re-pointing the block at
					// another form drops it, since it names the other form's.
					...(docautoFormId === config.docauto?.form_id &&
					config.docauto?.version_id
						? { version_id: config.docauto.version_id }
						: {}),
				};
		return (
			<div className="space-y-3">
				<p className="text-xs text-muted-foreground">{t(hintKey)}</p>
				{/* A block with no form cannot be saved, and a form cannot be
				    invented here — the editor lives in the project's settings. */}
				<Link
					to="/projects/$projectId/settings"
					params={{ projectId }}
					hash="documents"
					className="inline-flex w-fit items-center gap-1 text-sm text-primary hover:underline"
				>
					<ExternalLink className="size-3.5" />
					{t("automation.nodeConfig.action.docautoManageForms")}
				</Link>
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.action.docautoFormLabel")}</Label>
					{published.length === 0 && !isVerify ? (
						<p className="text-xs text-muted-foreground">
							{docautoForms.isPending
								? t("automation.nodeConfig.action.docautoFormLoading")
								: t("automation.nodeConfig.action.docautoNoForms")}
						</p>
					) : (
						<Select
							value={
								isVerify ? docautoFormId || ANY_DOCAUTO_FORM : docautoFormId
							}
							onValueChange={(v) =>
								setDocautoFormId(!v || v === ANY_DOCAUTO_FORM ? "" : v)
							}
							disabled={!canEdit}
						>
							<SelectTrigger className="w-full">
								<SelectValue>
									{picked?.name ??
										(isVerify
											? t("automation.nodeConfig.action.docautoAnyForm")
											: t(
													"automation.nodeConfig.action.docautoFormPlaceholder",
												))}
								</SelectValue>
							</SelectTrigger>
							<SelectContent>
								{isVerify ? (
									<SelectItem value={ANY_DOCAUTO_FORM}>
										{t("automation.nodeConfig.action.docautoAnyForm")}
									</SelectItem>
								) : null}
								{published.map((form) => (
									<SelectItem key={form.id} value={form.id}>
										{form.name}
									</SelectItem>
								))}
							</SelectContent>
						</Select>
					)}
					{picked ? (
						<p className="text-xs text-muted-foreground">
							{t("automation.nodeConfig.action.docautoFormMeta", {
								format: picked.output_format,
								count: picked.fields.length,
							})}
						</p>
					) : null}
				</div>
				{isParse ? (
					<div className="space-y-1.5">
						<Label>
							{t("automation.nodeConfig.action.docautoStrategyLabel")}
						</Label>
						<Select
							value={docautoStrategy}
							onValueChange={(v) => {
								if (v) setDocautoStrategy(v as DocautoExtractionStrategy);
							}}
							disabled={!canEdit}
						>
							<SelectTrigger className="w-full">
								<SelectValue>
									{t(
										`automation.nodeConfig.action.docautoStrategy.${docautoStrategy}`,
									)}
								</SelectValue>
							</SelectTrigger>
							<SelectContent>
								{DOCAUTO_STRATEGIES.map((strategy) => (
									<SelectItem key={strategy} value={strategy}>
										{t(
											`automation.nodeConfig.action.docautoStrategy.${strategy}`,
										)}
									</SelectItem>
								))}
							</SelectContent>
						</Select>
						<p className="text-xs text-muted-foreground">
							{t(
								`automation.nodeConfig.action.docautoStrategyHint.${docautoStrategy}`,
							)}
						</p>
					</div>
				) : null}
				<ActionTargetField
					projectId={projectId}
					target={target}
					onChange={setTarget}
					canEdit={canEdit}
				/>
				{canEdit && (
					<SaveButton
						saving={saving}
						disabled={!isVerify && !docautoFormId}
						onClick={() => onSave({ target, docauto: docautoPayload })}
					/>
				)}
			</div>
		);
	}

	if (type === "docauto_send_document") {
		const sendHeadersObject = () => {
			const obj: Record<string, string> = {};
			for (const row of sendHeaderRows) {
				if (row.key.trim()) obj[row.key.trim()] = row.value;
			}
			return obj;
		};
		return (
			<div className="space-y-3">
				<p className="text-xs text-muted-foreground">
					{t("automation.nodeConfig.action.docautoSendHint")}
				</p>
				<div className="space-y-1.5">
					<Label>
						{t("automation.nodeConfig.action.docautoSendSourceLabel")}
					</Label>
					<Select
						value={sendSource}
						onValueChange={(v) => v && setSendSource(v as DocautoSendSource)}
						disabled={!canEdit}
					>
						<SelectTrigger className="w-full">
							<SelectValue>
								{t(
									`automation.nodeConfig.action.docautoSendSource.${sendSource}`,
								)}
							</SelectValue>
						</SelectTrigger>
						<SelectContent>
							{DOCAUTO_SEND_SOURCES.map((source) => (
								<SelectItem key={source} value={source}>
									{t(
										`automation.nodeConfig.action.docautoSendSource.${source}`,
									)}
								</SelectItem>
							))}
						</SelectContent>
					</Select>
				</div>
				<div className="grid grid-cols-[6rem_1fr] gap-1.5">
					<div className="space-y-1.5">
						<Label>{t("automation.nodeConfig.action.methodLabel")}</Label>
						<Select
							value={sendMethod || DOCAUTO_SEND_METHOD_DEFAULT}
							onValueChange={(v) =>
								setSendMethod(
									v === DOCAUTO_SEND_METHOD_DEFAULT ? "" : (v ?? ""),
								)
							}
							disabled={!canEdit}
						>
							<SelectTrigger className="w-full">
								<SelectValue />
							</SelectTrigger>
							<SelectContent>
								<SelectItem value={DOCAUTO_SEND_METHOD_DEFAULT}>
									{t("automation.nodeConfig.action.docautoSendMethodDefault")}
								</SelectItem>
								{["POST", "PUT", "PATCH"].map((m) => (
									<SelectItem key={m} value={m}>
										{m}
									</SelectItem>
								))}
							</SelectContent>
						</Select>
					</div>
					<SecretField
						label={t("automation.nodeConfig.action.urlLabel")}
						value={sendUrl}
						onChange={setSendUrl}
						secrets={secrets}
						projectId={projectId}
						disabled={!canEdit}
						placeholder={t("automation.nodeConfig.action.urlPlaceholder")}
					/>
				</div>
				<p className="text-xs text-muted-foreground">
					{t("automation.nodeConfig.action.variablesHint")}
				</p>
				<OutboundHeaderRows
					rows={sendHeaderRows}
					onChange={setSendHeaderRows}
					secrets={secrets}
					projectId={projectId}
					disabled={!canEdit}
				/>
				{sendSource === "json" ? (
					<>
						<SecretField
							label={t("automation.nodeConfig.action.bodyLabel")}
							value={sendBody}
							onChange={setSendBody}
							secrets={secrets}
							projectId={projectId}
							disabled={!canEdit}
							multiline
						/>
						<p className="text-xs text-muted-foreground">
							{t("automation.nodeConfig.action.docautoSendBodyHint")}
						</p>
					</>
				) : null}
				<div className="grid grid-cols-2 gap-1.5">
					<div className="space-y-1.5">
						<Label>
							{t("automation.nodeConfig.action.docautoSendFieldLabel")}
						</Label>
						<Input
							value={sendFieldName}
							onChange={(e) => setSendFieldName(e.target.value)}
							placeholder="file"
							disabled={!canEdit}
							className="h-7 text-xs"
						/>
					</div>
					<div className="space-y-1.5">
						<Label>
							{t("automation.nodeConfig.action.docautoSendFileNameLabel")}
						</Label>
						<Input
							value={sendFileName}
							onChange={(e) => setSendFileName(e.target.value)}
							disabled={!canEdit || !sendFieldName.trim()}
							className="h-7 text-xs"
						/>
					</div>
				</div>
				<p className="text-xs text-muted-foreground">
					{t("automation.nodeConfig.action.docautoSendFieldHint")}
				</p>
				<OutboundPolicyFields
					idempotencyKey={sendIdempotencyKey}
					onIdempotencyKey={setSendIdempotencyKey}
					saveResponse={sendSaveResponse}
					onSaveResponse={setSendSaveResponse}
					canEdit={canEdit}
				/>
				<ActionTargetField
					projectId={projectId}
					target={target}
					onChange={setTarget}
					canEdit={canEdit}
				/>
				{canEdit && (
					<SaveButton
						saving={saving}
						disabled={!sendUrl.trim()}
						onClick={() =>
							onSave({
								target,
								docauto_send: {
									source: sendSource,
									method: sendMethod || undefined,
									url: sendUrl.trim(),
									headers: sendHeadersObject(),
									body: sendBody,
									field_name: sendFieldName.trim() || undefined,
									file_name: sendFieldName.trim()
										? sendFileName.trim() || undefined
										: undefined,
									...(sendIdempotencyKey.trim()
										? { idempotency_key: sendIdempotencyKey.trim() }
										: {}),
									...(sendSaveResponse ? { save_response: true } : {}),
									...(config.docauto_send?.document_id
										? { document_id: config.docauto_send.document_id }
										: {}),
								},
							})
						}
					/>
				)}
			</div>
		);
	}

	if (type === "call_api") {
		const headersObject = () => {
			const obj: Record<string, string> = {};
			for (const row of headerRows) {
				if (row.key.trim()) obj[row.key.trim()] = row.value;
			}
			return obj;
		};
		return (
			<div className="space-y-3">
				<div className="grid grid-cols-[6rem_1fr] gap-1.5">
					<div className="space-y-1.5">
						<Label>{t("automation.nodeConfig.action.methodLabel")}</Label>
						<Select
							value={method}
							onValueChange={(v) => v && setMethod(v)}
							disabled={!canEdit}
						>
							<SelectTrigger className="w-full">
								<SelectValue>{method}</SelectValue>
							</SelectTrigger>
							<SelectContent>
								{["GET", "POST", "PUT", "PATCH", "DELETE"].map((m) => (
									<SelectItem key={m} value={m}>
										{m}
									</SelectItem>
								))}
							</SelectContent>
						</Select>
					</div>
					<SecretField
						label={t("automation.nodeConfig.action.urlLabel")}
						value={url}
						onChange={setUrl}
						secrets={secrets}
						projectId={projectId}
						disabled={!canEdit}
						placeholder={t("automation.nodeConfig.action.urlPlaceholder")}
					/>
				</div>
				<p className="text-xs text-muted-foreground">
					{t("automation.nodeConfig.action.variablesHint")}
				</p>
				<OutboundHeaderRows
					rows={headerRows}
					onChange={setHeaderRows}
					secrets={secrets}
					projectId={projectId}
					disabled={!canEdit}
				/>
				<SecretField
					label={t("automation.nodeConfig.action.bodyLabel")}
					value={body}
					onChange={setBody}
					secrets={secrets}
					projectId={projectId}
					disabled={!canEdit}
					multiline
				/>
				<OutboundPolicyFields
					idempotencyKey={idempotencyKey}
					onIdempotencyKey={setIdempotencyKey}
					saveResponse={saveResponse}
					onSaveResponse={setSaveResponse}
					canEdit={canEdit}
				/>
				{canEdit && (
					<SaveButton
						saving={saving}
						disabled={!method || !url.trim()}
						onClick={() =>
							onSave({
								method,
								url: url.trim(),
								headers: headersObject(),
								body,
								...(idempotencyKey.trim()
									? { idempotency_key: idempotencyKey.trim() }
									: {}),
								...(saveResponse ? { save_response: true } : {}),
							})
						}
					/>
				)}
			</div>
		);
	}

	if (type === "drive_folder_files") {
		const folders = (driveListing.data ?? []).filter((entry) => entry.is_dir);
		const connectionItems = driveConnections.data ?? [];
		const myAccounts = (driveAccounts.data ?? []).filter(
			(account) => account.has_credential || account.id === driveAccountId,
		);
		// Clamped here rather than on save, so the number the form shows is the
		// number the block stores.
		const portion = Math.min(
			DRIVE_PORTION_MAX,
			Math.max(1, Number.parseInt(drivePortion, 10) || DRIVE_PORTION_DEFAULT),
		);
		const maxFileMB = Math.min(
			DRIVE_MAX_FILE_MB_LIMIT,
			Math.max(
				1,
				Number.parseInt(driveMaxFileMB, 10) || DRIVE_MAX_FILE_MB_DEFAULT,
			),
		);
		const extensions = driveExtensions
			.split(",")
			.map((part) => part.trim().replace(/^\./, "").toLowerCase())
			.filter(Boolean)
			.slice(0, DRIVE_EXTENSIONS_MAX);
		const rootLabel = t("automation.nodeConfig.action.driveFolderRoot");
		const accessModes: DriveAccessMode[] = ["public", "connection", "personal"];
		return (
			<div className="space-y-3">
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.action.driveAccessLabel")}</Label>
					<Select
						value={driveMode}
						onValueChange={(v) => {
							if (!v) return;
							setDriveMode(v as DriveAccessMode);
							// The folder lives inside one access, so a new access starts
							// again at its root rather than keeping a path that may not
							// exist there.
							clearDriveFolder();
						}}
						disabled={!canEdit}
					>
						<SelectTrigger className="h-8 w-full text-xs">
							<SelectValue>
								{t(
									`automation.nodeConfig.action.driveAccessModes.${driveMode}`,
								)}
							</SelectValue>
						</SelectTrigger>
						<SelectContent>
							{accessModes.map((mode) => (
								<SelectItem key={mode} value={mode}>
									{t(`automation.nodeConfig.action.driveAccessModes.${mode}`)}
								</SelectItem>
							))}
						</SelectContent>
					</Select>
					<p className="text-xs text-muted-foreground">
						{t(`automation.nodeConfig.action.driveAccessHints.${driveMode}`)}
					</p>
				</div>

				{driveMode === "public" && (
					<div className="space-y-1.5">
						<Label htmlFor="automation-drive-link">
							{t("automation.nodeConfig.action.drivePublicKeyLabel")}
						</Label>
						<Input
							id="automation-drive-link"
							value={drivePublicKey}
							onChange={(e) => {
								setDrivePublicKey(e.target.value);
								clearDriveFolder();
							}}
							placeholder={t(
								"automation.nodeConfig.action.drivePublicKeyPlaceholder",
							)}
							disabled={!canEdit}
							className="h-7 text-xs"
						/>
					</div>
				)}

				{driveMode === "connection" && (
					<div className="space-y-1.5">
						<Label>
							{t("automation.nodeConfig.action.driveConnectionLabel")}
						</Label>
						<Select
							value={driveConnectionId}
							onValueChange={(v) => {
								if (!v) return;
								setDriveConnectionId(v);
								clearDriveFolder();
							}}
							disabled={!canEdit || connectionItems.length === 0}
						>
							<SelectTrigger className="h-8 w-full text-xs">
								<SelectValue>
									{
										connectionItems.find((c) => c.id === driveConnectionId)
											?.name
									}
								</SelectValue>
							</SelectTrigger>
							<SelectContent>
								{connectionItems.map((connection) => (
									<SelectItem key={connection.id} value={connection.id}>
										{connection.name}
										{connection.has_credential
											? ""
											: ` (${t("automation.nodeConfig.action.driveConnectionSignIn")})`}
									</SelectItem>
								))}
							</SelectContent>
						</Select>
						{connectionItems.length === 0 && (
							<p className="text-xs text-muted-foreground">
								{t("automation.nodeConfig.action.driveConnectionEmpty")}
							</p>
						)}
					</div>
				)}

				{driveMode === "personal" && (
					<div className="space-y-1.5">
						<Label>{t("automation.nodeConfig.action.driveAccountLabel")}</Label>
						{driveMine ? (
							<>
								<Select
									value={driveAccountId}
									onValueChange={(v) => {
										if (!v) return;
										setDriveAccountId(v);
										// The block now reads as this account, so it is bound to
										// the member saving it.
										setDriveOwnerId(currentUser.data?.id ?? "");
										clearDriveFolder();
									}}
									disabled={!canEdit || myAccounts.length === 0}
								>
									<SelectTrigger className="h-8 w-full text-xs">
										<SelectValue>
											{myAccounts.find((a) => a.id === driveAccountId)?.name}
										</SelectValue>
									</SelectTrigger>
									<SelectContent>
										{myAccounts.map((account) => (
											<SelectItem key={account.id} value={account.id}>
												{account.account_login
													? `${account.name} (${account.account_login})`
													: account.name}
											</SelectItem>
										))}
									</SelectContent>
								</Select>
								{myAccounts.length === 0 && (
									<p className="text-xs text-muted-foreground">
										{t("automation.nodeConfig.action.driveAccountEmpty")}{" "}
										<Link
											to="/account/drive"
											className="underline underline-offset-2 hover:text-foreground"
										>
											{t("automation.nodeConfig.action.driveAccountManage")}
										</Link>
									</p>
								)}
							</>
						) : (
							<>
								<div className="rounded-lg border border-border/60 px-2 py-1.5 text-xs">
									{t("automation.nodeConfig.action.driveAccountOtherMember")}
								</div>
								<p className="text-xs text-muted-foreground">
									{t("automation.nodeConfig.action.driveAccountForeign")}
								</p>
							</>
						)}
					</div>
				)}

				<div className="space-y-1.5">
					<div className="flex items-baseline justify-between gap-2">
						<Label>{t("automation.nodeConfig.action.driveFolderLabel")}</Label>
						{driveAccessReady && (
							<span className="truncate text-xs text-muted-foreground">
								{t("automation.nodeConfig.action.driveFolderSelected", {
									path: drivePath || rootLabel,
								})}
							</span>
						)}
					</div>
					<div className="rounded-lg border border-border/60">
						<div className="flex items-center gap-1.5 border-b border-border/60 px-1.5 py-1">
							<Button
								type="button"
								variant="ghost"
								size="sm"
								className="h-6 gap-1 px-1.5 text-xs"
								disabled={!canEdit || driveTrail.length === 0}
								onClick={() => setDriveTrail((prev) => prev.slice(0, -1))}
							>
								<ArrowUp className="size-3.5" />
								{t("automation.nodeConfig.action.driveBrowseUp")}
							</Button>
							<span className="truncate text-xs text-muted-foreground">
								{drivePath || rootLabel}
							</span>
						</div>
						<div className="max-h-52 overflow-y-auto p-1">
							{!driveBrowsable ? (
								<p className="px-2 py-3 text-xs text-muted-foreground">
									{t("automation.nodeConfig.action.driveAccessIncomplete")}
								</p>
							) : driveListing.isPending ? (
								<div className="flex items-center gap-2 px-2 py-3 text-xs text-muted-foreground">
									<Spinner />
									{t("automation.nodeConfig.action.driveBrowseLoading")}
								</div>
							) : driveListing.isError ? (
								<p className="px-2 py-3 text-xs text-destructive">
									{t("automation.nodeConfig.action.driveBrowseFailed")}
								</p>
							) : folders.length === 0 ? (
								<p className="px-2 py-3 text-xs text-muted-foreground">
									{t("automation.nodeConfig.action.driveBrowseEmpty")}
								</p>
							) : (
								folders.map((entry) => (
									<button
										key={entry.path}
										type="button"
										disabled={!canEdit}
										onClick={() =>
											setDriveTrail((prev) => [...prev, entry.path])
										}
										className="flex w-full items-center gap-1.5 rounded px-2 py-1 text-left text-xs hover:bg-accent disabled:opacity-60"
									>
										<FolderOpen className="size-3.5 shrink-0 text-muted-foreground" />
										<span className="truncate">{entry.name}</span>
										<ChevronRight className="ml-auto size-3.5 shrink-0 text-muted-foreground" />
									</button>
								))
							)}
						</div>
					</div>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.action.drivePathHint")}
					</p>
				</div>

				<div className="flex items-start justify-between gap-2">
					<div className="space-y-0.5">
						<Label className="text-xs font-normal">
							{t("automation.nodeConfig.action.driveRecursiveLabel")}
						</Label>
						<p className="text-xs text-muted-foreground">
							{t("automation.nodeConfig.action.driveRecursiveHint")}
						</p>
					</div>
					<Switch
						checked={driveRecursive}
						onCheckedChange={setDriveRecursive}
						disabled={!canEdit}
					/>
				</div>

				<div className="flex items-start justify-between gap-2">
					<div className="space-y-0.5">
						<Label className="text-xs font-normal">
							{t("automation.nodeConfig.action.driveBackfillLabel")}
						</Label>
						<p className="text-xs text-muted-foreground">
							{t("automation.nodeConfig.action.driveBackfillHint")}
						</p>
					</div>
					<Switch
						checked={driveBackfill}
						onCheckedChange={setDriveBackfill}
						disabled={!canEdit}
					/>
				</div>

				<div className="space-y-1.5">
					<Label htmlFor="automation-drive-extensions">
						{t("automation.nodeConfig.action.driveExtensionsLabel")}
					</Label>
					<Input
						id="automation-drive-extensions"
						value={driveExtensions}
						onChange={(e) => setDriveExtensions(e.target.value)}
						placeholder={t(
							"automation.nodeConfig.action.driveExtensionsPlaceholder",
						)}
						disabled={!canEdit}
						className="h-7 text-xs"
					/>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.action.driveExtensionsHint")}
					</p>
				</div>

				<div className="grid grid-cols-2 gap-1.5">
					<div className="space-y-1">
						<Label htmlFor="automation-drive-portion" className="text-xs">
							{t("automation.nodeConfig.action.drivePortionLabel")}
						</Label>
						<Input
							id="automation-drive-portion"
							type="number"
							min={1}
							max={DRIVE_PORTION_MAX}
							value={drivePortion}
							onChange={(e) => setDrivePortion(e.target.value)}
							disabled={!canEdit}
							className="h-7 text-xs"
						/>
						<p className="text-xs text-muted-foreground">
							{t("automation.nodeConfig.action.drivePortionHint")}
						</p>
					</div>
					<div className="space-y-1">
						<Label htmlFor="automation-drive-max-size" className="text-xs">
							{t("automation.nodeConfig.action.driveMaxSizeLabel")}
						</Label>
						<Input
							id="automation-drive-max-size"
							type="number"
							min={1}
							max={DRIVE_MAX_FILE_MB_LIMIT}
							value={driveMaxFileMB}
							onChange={(e) => setDriveMaxFileMB(e.target.value)}
							disabled={!canEdit}
							className="h-7 text-xs"
						/>
						<p className="text-xs text-muted-foreground">
							{t("automation.nodeConfig.action.driveMaxSizeHint")}
						</p>
					</div>
				</div>

				<ActionTargetField
					projectId={projectId}
					target={target}
					onChange={setTarget}
					canEdit={canEdit}
				/>
				{canEdit && (
					<SaveButton
						saving={saving}
						disabled={!driveAccessReady}
						onClick={() =>
							onSave({
								drive: {
									access: {
										mode: driveMode,
										...(driveMode === "public"
											? { public_key: drivePublicKey.trim() }
											: {}),
										...(driveMode === "connection"
											? { connection_id: driveConnectionId }
											: {}),
										...(driveMode === "personal"
											? {
													user_account_id: driveAccountId,
													owner_user_id:
														driveOwnerId || currentUser.data?.id || undefined,
												}
											: {}),
									},
									path: drivePath,
									recursive: driveRecursive,
									extensions,
									backfill: driveBackfill,
									portion,
									max_file_mb: maxFileMB,
								},
								target,
							})
						}
					/>
				)}
			</div>
		);
	}

	// mail_send: a letter written through one of the project's mailboxes. What the
	// node leaves empty is filled from the request the walk carries — the mailbox it
	// arrived at, its subject with "Re: ", its author — so a block placed under a
	// mail trigger needs a body and nothing else.
	if (type === "mail_send") {
		const to = splitMailAddresses(mailTo);
		const cc = splitMailAddresses(mailCc);
		const rows = mailboxRows.data ?? [];
		const picked = rows.find((m) => m.id === mailMailboxId);
		// A mailbox that has lost the right to send stays listed while the node names
		// it: hiding it would quietly drop the saved choice on the next save.
		const listed = rows.filter(
			(m) => (m.allow_send && m.status === "active") || m.id === mailMailboxId,
		);
		const over =
			[...to, ...cc].some((a) => a.length > MAIL_ADDRESS_MAX) ||
			mailSubject.trim().length > MAIL_SUBJECT_MAX ||
			mailKey.trim().length > MAIL_IDEMPOTENCY_KEY_MAX;
		const noBody = mailText.trim() === "" && mailHtml.trim() === "";
		// Only a warning: the run answers the request it came from, so an
		// unaddressed letter is normal under a mail trigger and dead elsewhere.
		const noAddressee = to.length === 0 && mailThread.trim() === "";
		return (
			<div className="space-y-3">
				<p className="text-xs text-muted-foreground">
					{t("automation.nodeConfig.action.mailSendHint")}{" "}
					{t("automation.nodeConfig.action.variablesHint")}
				</p>
				<div className="space-y-1.5">
					<Label>{t("automation.nodeConfig.action.mailMailboxLabel")}</Label>
					{canReadMailboxes ? (
						<Select
							value={mailMailboxId || MAILBOX_ANY}
							onValueChange={(v) =>
								setMailMailboxId(!v || v === MAILBOX_ANY ? "" : v)
							}
							disabled={!canEdit}
						>
							<SelectTrigger className="w-full">
								<SelectValue>
									{mailMailboxId
										? picked?.display_name || picked?.email || mailMailboxId
										: t("automation.nodeConfig.action.mailMailboxAuto")}
								</SelectValue>
							</SelectTrigger>
							<SelectContent>
								<SelectItem value={MAILBOX_ANY}>
									{t("automation.nodeConfig.action.mailMailboxAuto")}
								</SelectItem>
								{listed.map((m) => (
									<SelectItem key={m.id} value={m.id}>
										{m.display_name || m.email}
									</SelectItem>
								))}
							</SelectContent>
						</Select>
					) : (
						<p className="rounded-lg border border-border/60 px-2 py-1.5 text-xs text-muted-foreground">
							{mailMailboxId || t("automation.nodeConfig.action.mailNoAccess")}
						</p>
					)}
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.action.mailMailboxHint")}
					</p>
				</div>
				<div className="space-y-1.5">
					<Label htmlFor="automation-mail-to">
						{t("automation.nodeConfig.action.mailToLabel")}
					</Label>
					<Textarea
						id="automation-mail-to"
						value={mailTo}
						onChange={(e) => setMailTo(e.target.value)}
						rows={2}
						disabled={!canEdit}
						placeholder={t("automation.nodeConfig.action.mailToPlaceholder")}
						className="text-xs"
					/>
					{noAddressee && (
						<p className="text-xs text-muted-foreground">
							{t("automation.nodeConfig.action.mailToEmpty")}
						</p>
					)}
				</div>
				<div className="space-y-1.5">
					<Label htmlFor="automation-mail-cc">
						{t("automation.nodeConfig.action.mailCcLabel")}
					</Label>
					<Textarea
						id="automation-mail-cc"
						value={mailCc}
						onChange={(e) => setMailCc(e.target.value)}
						rows={1}
						disabled={!canEdit}
						className="text-xs"
					/>
				</div>
				<div className="space-y-1.5">
					<Label htmlFor="automation-mail-subject">
						{t("automation.nodeConfig.action.mailSubjectLabel")}
					</Label>
					<Input
						id="automation-mail-subject"
						value={mailSubject}
						onChange={(e) => setMailSubject(e.target.value)}
						disabled={!canEdit}
						placeholder={t(
							"automation.nodeConfig.action.mailSubjectPlaceholder",
						)}
					/>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.action.mailSubjectHint")}
					</p>
				</div>
				<div className="space-y-1.5">
					<Label htmlFor="automation-mail-text">
						{t("automation.nodeConfig.action.mailTextLabel")}
					</Label>
					<Textarea
						id="automation-mail-text"
						value={mailText}
						onChange={(e) => setMailText(e.target.value)}
						rows={6}
						disabled={!canEdit}
						className="text-xs"
					/>
					{noBody && (
						<p className="text-xs text-destructive">
							{t("automation.nodeConfig.action.mailBodyRequired")}
						</p>
					)}
				</div>
				<div className="space-y-1.5">
					<Label htmlFor="automation-mail-html">
						{t("automation.nodeConfig.action.mailHtmlLabel")}
					</Label>
					<Textarea
						id="automation-mail-html"
						value={mailHtml}
						onChange={(e) => setMailHtml(e.target.value)}
						rows={3}
						disabled={!canEdit}
						className="font-mono text-xs"
					/>
				</div>
				<div className="grid grid-cols-2 gap-1.5">
					<div className="space-y-1">
						<Label htmlFor="automation-mail-thread" className="text-xs">
							{t("automation.nodeConfig.action.mailThreadLabel")}
						</Label>
						<Input
							id="automation-mail-thread"
							value={mailThread}
							onChange={(e) => setMailThread(e.target.value)}
							disabled={!canEdit}
							placeholder={"{{mail.thread_id}}"}
							className="h-7 font-mono text-xs"
						/>
						<p className="text-xs text-muted-foreground">
							{t("automation.nodeConfig.action.mailThreadHint")}
						</p>
					</div>
					<div className="space-y-1">
						<Label htmlFor="automation-mail-key" className="text-xs">
							{t("automation.nodeConfig.action.idempotencyKeyLabel")}
						</Label>
						<Input
							id="automation-mail-key"
							value={mailKey}
							onChange={(e) => setMailKey(e.target.value)}
							disabled={!canEdit}
							className="h-7 font-mono text-xs"
						/>
						<p className="text-xs text-muted-foreground">
							{over
								? t("automation.nodeConfig.action.mailBoundsExceeded", {
										addressMax: MAIL_ADDRESS_MAX,
										subjectMax: MAIL_SUBJECT_MAX,
										keyMax: MAIL_IDEMPOTENCY_KEY_MAX,
									})
								: t("automation.nodeConfig.action.mailKeyHint")}
						</p>
					</div>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						disabled={over}
						onClick={() =>
							onSave({
								mail: {
									mailbox_id: mailMailboxId || undefined,
									to: to.length > 0 ? to : undefined,
									cc: cc.length > 0 ? cc : undefined,
									subject: mailSubject.trim() || undefined,
									text: mailText || undefined,
									html: mailHtml.trim() || undefined,
									thread_id: mailThread.trim() || undefined,
									idempotency_key: mailKey.trim() || undefined,
								},
							})
						}
					/>
				)}
			</div>
		);
	}

	// mail_wait_reply: the run stops here until a letter arrives or the deadline
	// passes. The deadline is not optional — unlike a plain wait, this pause is
	// ended by somebody else's action, so without a ceiling a request that never
	// gets answered would hold its run open forever.
	if (type === MAIL_WAIT_NODE_TYPE) {
		const minutes = Math.floor(Number(mailWait));
		const usable = minutes > 0 && minutes <= MAIL_WAIT_MINUTES_MAX;
		return (
			<div className="space-y-3">
				<p className="text-xs text-muted-foreground">
					{t("automation.nodeConfig.action.mailWaitHint")}
				</p>
				<div className="space-y-1.5">
					<Label htmlFor="automation-mail-wait">
						{t("automation.nodeConfig.action.mailWaitMinutesLabel")}
					</Label>
					<Input
						id="automation-mail-wait"
						type="number"
						min={1}
						max={MAIL_WAIT_MINUTES_MAX}
						step={1}
						value={mailWait}
						onChange={(e) => setMailWait(e.target.value)}
						disabled={!canEdit}
					/>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.action.mailWaitMinutesHint", {
							max: MAIL_WAIT_MINUTES_MAX,
						})}
					</p>
				</div>
				<div className="space-y-1.5">
					<Label htmlFor="automation-mail-wait-thread">
						{t("automation.nodeConfig.action.mailThreadLabel")}
					</Label>
					<Input
						id="automation-mail-wait-thread"
						value={mailThread}
						onChange={(e) => setMailThread(e.target.value)}
						disabled={!canEdit}
						placeholder={"{{mail.thread_id}}"}
						className="h-7 font-mono text-xs"
					/>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.action.mailWaitThreadHint")}
					</p>
				</div>
				{/* The node's two endings, named here because they are what the author
				    draws edges from — an unlabelled edge stays valid and means either. */}
				<div className="space-y-1 rounded-lg border border-border/60 p-2">
					<p className="text-xs font-medium">
						{t("automation.nodeConfig.action.mailWaitHandlesLabel")}
					</p>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.action.mailHandleReplied")} —{" "}
						{t("automation.nodeConfig.action.mailHandleRepliedHint")}
					</p>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.action.mailHandleTimeout")} —{" "}
						{t("automation.nodeConfig.action.mailHandleTimeoutHint")}
					</p>
				</div>
				{canEdit && (
					<SaveButton
						saving={saving}
						disabled={!usable}
						onClick={() =>
							onSave({
								mail: {
									thread_id: mailThread.trim() || undefined,
									wait_minutes: minutes,
								},
							})
						}
					/>
				)}
			</div>
		);
	}

	// update_task: dynamic field-update rows. Add a field via the picker,
	// which pairs it with a type-appropriate value editor below; remove it
	// via the trash icon. Fields never added here are left untouched on
	// the task (see TaskFieldUpdate — unset ≠ cleared).
	const selectedCustomFieldKeys = Object.keys(fields.custom_fields ?? {});
	const addableFields = fieldOrder.filter(
		(k) =>
			!enabled.has(k) &&
			!(foreignCreateProject && DESTINATION_BOUND_FIELDS.includes(k)),
	);

	function fieldLabel(key: UpdatableField): string {
		if (key === "custom_fields") {
			return t("automation.nodeConfig.action.customFieldsLabel");
		}
		if (key === "description") {
			return t("automation.nodeConfig.action.descriptionLabel");
		}
		return t(`automation.nodeConfig.condition.fields.${key}`);
	}

	function renderFieldEditor(key: UpdatableField) {
		switch (key) {
			case "title":
				return (
					<Input
						value={fields.title ?? ""}
						onChange={(e) => setFieldValue("title", e.target.value)}
						placeholder={
							isCreate
								? t("automation.nodeConfig.action.createTitlePlaceholder")
								: undefined
						}
						disabled={!canEdit}
						className="h-7 text-xs"
					/>
				);
			case "description":
				return (
					<Textarea
						value={blocksToPlainText(fields.description)}
						onChange={(e) =>
							setFieldValue("description", plainTextToBlocks(e.target.value))
						}
						rows={4}
						disabled={!canEdit}
						className="text-xs"
					/>
				);
			case "status_id":
				return (
					<Select
						value={fields.status_id ?? ""}
						onValueChange={(v) => setFieldValue("status_id", v ?? undefined)}
						disabled={!canEdit}
					>
						<SelectTrigger className="h-7 w-full text-xs">
							<SelectValue>
								{statuses.find((s) => s.id === fields.status_id)?.name}
							</SelectValue>
						</SelectTrigger>
						<SelectContent>
							{statuses.map((s) => (
								<SelectItem key={s.id} value={s.id}>
									{s.name}
								</SelectItem>
							))}
						</SelectContent>
					</Select>
				);
			case "task_type_id":
				return (
					<Select
						value={fields.task_type_id ?? ""}
						onValueChange={(v) => setFieldValue("task_type_id", v ?? undefined)}
						disabled={!canEdit}
					>
						<SelectTrigger className="h-7 w-full text-xs">
							<SelectValue>
								{taskTypes.find((tt) => tt.id === fields.task_type_id)?.name}
							</SelectValue>
						</SelectTrigger>
						<SelectContent>
							{taskTypes.map((tt) => (
								<SelectItem key={tt.id} value={tt.id}>
									{tt.name}
								</SelectItem>
							))}
						</SelectContent>
					</Select>
				);
			case "assignee_ids":
				return (
					<MemberListPicker
						projectId={projectId}
						value={fields.assignee_ids ?? []}
						onChange={(ids) =>
							setFieldValue("assignee_ids", ids.length > 0 ? ids : undefined)
						}
						canEdit={canEdit}
					/>
				);
			case "importance":
				return (
					<Select
						value={getImportanceBucket(fields.importance ?? 0).toString()}
						onValueChange={(v) =>
							v &&
							setFieldValue(
								"importance",
								IMPORTANCE_BUCKET_VALUES[Number(v)] ?? 0,
							)
						}
						disabled={!canEdit}
					>
						<SelectTrigger className="h-7 w-full text-xs">
							<SelectValue>
								{(() => {
									const level = PRIORITY_LEVELS.find(
										(l) =>
											l.value.toString() ===
											getImportanceBucket(fields.importance ?? 0).toString(),
									);
									return level ? t(level.labelKey) : undefined;
								})()}
							</SelectValue>
						</SelectTrigger>
						<SelectContent>
							{PRIORITY_LEVELS.map((level) => (
								<SelectItem key={level.value} value={level.value.toString()}>
									{t(level.labelKey)}
								</SelectItem>
							))}
						</SelectContent>
					</Select>
				);
			case "story_points":
				return (
					<Input
						type="number"
						value={fields.story_points ?? ""}
						onChange={(e) =>
							setFieldValue(
								"story_points",
								e.target.value ? Number(e.target.value) : undefined,
							)
						}
						disabled={!canEdit}
						className="h-7 text-xs"
					/>
				);
			case "tags":
				return (
					<Input
						value={(fields.tags ?? []).join(", ")}
						onChange={(e) =>
							setFieldValue(
								"tags",
								e.target.value
									.split(",")
									.map((s) => s.trim())
									.filter(Boolean),
							)
						}
						placeholder={t("automation.nodeConfig.action.tagLabel")}
						disabled={!canEdit}
						className="h-7 text-xs"
					/>
				);
			case "reporter_id":
				return (
					<MemberSelect
						projectId={projectId}
						value={fields.reporter_id ?? ""}
						onChange={(v) => setFieldValue("reporter_id", v || undefined)}
						disabled={!canEdit}
						size="sm"
					/>
				);
			case "sprint_id":
				return (
					<SprintSelect
						projectId={projectId}
						value={fields.sprint_id ?? ""}
						onChange={(v) => setFieldValue("sprint_id", v || undefined)}
						disabled={!canEdit}
						className="h-7 text-xs"
					/>
				);
			case "parent_task_id":
				return (
					<TargetTaskPicker
						projectId={projectId}
						value={fields.parent_task_id ?? ""}
						onChange={(taskId) => setFieldValue("parent_task_id", taskId)}
						canEdit={canEdit}
					/>
				);
			case "start_date":
				return (
					<Input
						type="date"
						value={toDateInputValue(fields.start_date)}
						onChange={(e) =>
							setFieldValue("start_date", fromDateInputValue(e.target.value))
						}
						disabled={!canEdit}
						className="h-7 text-xs"
					/>
				);
			case "due_date":
				return (
					<Input
						type="date"
						value={toDateInputValue(fields.due_date)}
						onChange={(e) =>
							setFieldValue("due_date", fromDateInputValue(e.target.value))
						}
						disabled={!canEdit}
						className="h-7 text-xs"
					/>
				);
			case "custom_fields":
				return (
					<div className="space-y-1.5">
						<Select
							value=""
							onValueChange={(v) => {
								if (!v) return;
								setFieldValue("custom_fields", {
									...fields.custom_fields,
									[v]: "",
								});
							}}
							disabled={!canEdit}
						>
							<SelectTrigger className="h-7 w-full text-xs">
								<SelectValue
									placeholder={t("automation.nodeConfig.action.addCustomField")}
								/>
							</SelectTrigger>
							<SelectContent>
								{customFields
									.filter(
										(cf) => !selectedCustomFieldKeys.includes(cf.field_key),
									)
									.map((cf) => (
										<SelectItem key={cf.id} value={cf.field_key}>
											{cf.display_name}
										</SelectItem>
									))}
							</SelectContent>
						</Select>
						{selectedCustomFieldKeys.map((key) => {
							const def = customFields.find((cf) => cf.field_key === key);
							return (
								<div key={key} className="flex items-center gap-1.5">
									<span className="w-1/3 shrink-0 truncate text-[10px] text-muted-foreground">
										{def?.display_name ?? key}
									</span>
									<Input
										value={String(fields.custom_fields?.[key] ?? "")}
										onChange={(e) =>
											setFieldValue("custom_fields", {
												...fields.custom_fields,
												[key]: e.target.value,
											})
										}
										disabled={!canEdit}
										className="h-7 text-xs"
									/>
									{canEdit && (
										<button
											type="button"
											onClick={() => {
												const next = { ...fields.custom_fields };
												delete next[key];
												setFieldValue("custom_fields", next);
											}}
											className="shrink-0 text-muted-foreground hover:text-destructive"
										>
											<Trash2 className="size-3.5" />
										</button>
									)}
								</div>
							);
						})}
					</div>
				);
			default:
				return null;
		}
	}

	return (
		<div className="space-y-3">
			<p className="text-xs text-muted-foreground">
				{t(
					isCreate
						? "automation.nodeConfig.action.createTaskHint"
						: "automation.nodeConfig.action.updateTaskHint",
				)}{" "}
				{t("automation.nodeConfig.action.variablesHint")}
			</p>
			{canEdit && addableFields.length > 0 && (
				<Select
					value=""
					onValueChange={(v) => {
						if (!v) return;
						toggleField(v as UpdatableField, true);
					}}
				>
					<SelectTrigger className="h-7 w-full text-xs">
						<SelectValue
							placeholder={t("automation.nodeConfig.action.addFieldToUpdate")}
						/>
					</SelectTrigger>
					<SelectContent>
						{addableFields.map((key) => (
							<SelectItem key={key} value={key}>
								{fieldLabel(key)}
							</SelectItem>
						))}
					</SelectContent>
				</Select>
			)}
			{fieldOrder
				.filter((key) => enabled.has(key))
				.map((key) => {
					const op = rows.ops[key] ?? "set";
					const available = fieldOpsFor(key, isCreate);
					return (
						<DynamicFieldRow
							key={key}
							label={fieldLabel(key)}
							onRemove={() => toggleField(key, false)}
							removable={!(isCreate && key === "title")}
							canEdit={canEdit}
							operation={
								available.length > 1 ? (
									<FieldOperationSelect
										fieldKey={key}
										value={op}
										options={available}
										onChange={(v) => setFieldOp(key, v)}
										canEdit={canEdit}
									/>
								) : undefined
							}
						>
							{op === "clear" ? (
								<p className="text-xs text-muted-foreground">
									{t("automation.nodeConfig.action.clearHint")}
								</p>
							) : op === "task" || op === "parent" || op === "now" ? (
								<DynamicSourceEditor
									fieldKey={key}
									op={op}
									value={rows.dyn[key]}
									onChange={(patch) => setFieldDynamic(key, patch)}
									canEdit={canEdit}
								/>
							) : (
								renderFieldEditor(key)
							)}
						</DynamicFieldRow>
					);
				})}
			{isCreate && (crossConstrained || createProject !== "") && (
				<div className="space-y-1.5">
					<Label className="text-xs">
						{t("automation.nodeConfig.action.createProjectLabel")}
					</Label>
					{createProject === "" &&
					crossConstrained &&
					crossDestinations.length === 0 ? (
						<InlineNotice tone="info">
							{t("automation.nodeConfig.action.createProjectNone")}
						</InlineNotice>
					) : (
						<>
							<Select
								value={createProject || "__home__"}
								onValueChange={pickCreateDestination}
								disabled={!canEdit}
							>
								<SelectTrigger
									className="h-7 w-full text-xs"
									aria-label={t(
										"automation.nodeConfig.action.createProjectLabel",
									)}
								>
									<SelectValue>
										{createProject
											? crossDestinations.find(
													(d) => d.project_id === createProject,
												)?.name || createProject
											: t("automation.nodeConfig.action.createProjectHome")}
									</SelectValue>
								</SelectTrigger>
								<SelectContent>
									<SelectItem value="__home__">
										{t("automation.nodeConfig.action.createProjectHome")}
									</SelectItem>
									{crossDestinations.map((destination) => (
										<SelectItem
											key={destination.project_id}
											value={destination.project_id}
										>
											{destination.name || destination.project_id}
										</SelectItem>
									))}
								</SelectContent>
							</Select>
							{foreignCreateProject &&
								!crossDestinations.some(
									(d) => d.project_id === createProject,
								) && (
									<InlineNotice tone="warning">
										{t("automation.nodeConfig.action.createProjectRevoked")}
									</InlineNotice>
								)}
							<p className="text-xs text-muted-foreground">
								{t(
									foreignCreateProject
										? "automation.nodeConfig.action.createProjectForeignHint"
										: "automation.nodeConfig.action.createProjectHint",
								)}
							</p>
						</>
					)}
				</div>
			)}
			{isCreate && !foreignCreateProject && (
				<div className="space-y-1.5">
					<Label className="text-xs">
						{t("automation.nodeConfig.action.createLinkLabel")}
					</Label>
					<Select
						value={createLink || "__none__"}
						onValueChange={(v) =>
							setCreateLink(!v || v === "__none__" ? "" : v)
						}
						disabled={!canEdit}
					>
						<SelectTrigger className="h-7 w-full text-xs">
							<SelectValue>
								{createLink
									? t(
											`automation.nodeConfig.action.linkTypes.${createLink as LinkType}`,
										)
									: t("automation.nodeConfig.action.createLinkNone")}
							</SelectValue>
						</SelectTrigger>
						<SelectContent>
							<SelectItem value="__none__">
								{t("automation.nodeConfig.action.createLinkNone")}
							</SelectItem>
							{LINK_TYPES.map((lt) => (
								<SelectItem key={lt} value={lt}>
									{t(`automation.nodeConfig.action.linkTypes.${lt}`)}
								</SelectItem>
							))}
						</SelectContent>
					</Select>
					<p className="text-xs text-muted-foreground">
						{t("automation.nodeConfig.action.createLinkHint")}
					</p>
				</div>
			)}
			<ActionTargetField
				projectId={projectId}
				target={target}
				onChange={setTarget}
				canEdit={canEdit}
				cross={crossDestinations}
				labelKey={
					isCreate
						? "automation.nodeConfig.action.createParentLabel"
						: undefined
				}
			/>
			{canEdit && (
				<SaveButton
					saving={saving}
					disabled={
						isCreate
							? !(fields.title ?? "").trim()
							: enabled.size === 0 ||
								[...enabled].some((k) => !fieldRowComplete(rows, k))
					}
					onClick={() => {
						const built = buildFieldConfig(rows, fieldOrder);
						if (isCreate) {
							const { title: _title, ...rest } = built;
							onSave({
								create: {
									...rest,
									title: (fields.title ?? "").trim(),
									project_id: createProject || undefined,
									link: foreignCreateProject
										? undefined
										: createLink || undefined,
								},
								target,
							});
							return;
						}
						onSave({ update: built, target });
					}}
				/>
			)}
		</div>
	);
}

// DynamicFieldRow pairs a field's label + value editor with a remove
// button — matches TaskFieldUpdate's "unset = untouched" semantics: a
// removed field is never sent, not sent-as-empty. Styled as a small card
// (mirrors the condition-branch cards above) so a multi-field update
// reads as a stack of distinct edits rather than a flat form.
function DynamicFieldRow({
	label,
	onRemove,
	removable = true,
	operation,
	canEdit,
	children,
}: {
	label: string;
	onRemove: () => void;
	removable?: boolean;
	/** The row's "how to apply" control, shown beside the label. */
	operation?: React.ReactNode;
	canEdit: boolean;
	children: React.ReactNode;
}) {
	return (
		<div className="group space-y-1.5 rounded-lg border border-border/60 bg-muted/20 p-2.5 transition-colors hover:border-border">
			<div className="flex items-center justify-between gap-2">
				<Label className="text-xs font-medium">{label}</Label>
				<div className="ml-auto flex items-center gap-1">{operation}</div>
				{canEdit && removable && (
					<button
						type="button"
						onClick={onRemove}
						className="shrink-0 rounded-md p-1 text-muted-foreground opacity-60 transition-opacity hover:bg-destructive/10 hover:text-destructive hover:opacity-100 group-hover:opacity-100"
					>
						<Trash2 className="size-3.5" />
					</button>
				)}
			</div>
			{children}
		</div>
	);
}

// The small "how to apply" dropdown in a field row's header: set / add /
// remove / clear / copy from the triggering task or its parent / today.
function FieldOperationSelect({
	fieldKey,
	value,
	options,
	onChange,
	canEdit,
}: {
	fieldKey: string;
	value: FieldOp;
	options: FieldOp[];
	onChange: (op: FieldOp) => void;
	canEdit: boolean;
}) {
	const { t } = useTranslation("projects");
	const isList = fieldKey === "tags" || fieldKey === "assignee_ids";
	const label = (op: FieldOp): string =>
		t(
			(op === "set" && isList
				? "automation.nodeConfig.action.ops.replace"
				: `automation.nodeConfig.action.ops.${op}`) as "automation.nodeConfig.action.ops.set",
		);
	return (
		<Select
			value={value}
			onValueChange={(v) => v && onChange(v as FieldOp)}
			disabled={!canEdit}
		>
			<SelectTrigger
				aria-label={t("automation.nodeConfig.action.opsLabel")}
				className="h-6 gap-1 border-0 bg-muted/60 px-2 text-[11px] shadow-none"
			>
				<SelectValue>{label(value)}</SelectValue>
			</SelectTrigger>
			<SelectContent align="end">
				{options.map((op) => (
					<SelectItem key={op} value={op}>
						{label(op)}
					</SelectItem>
				))}
			</SelectContent>
		</Select>
	);
}

// The body of a field row whose value is computed when the automation runs:
// which field of the source to copy (when more than one makes sense) and, for
// dates, how many days to shift it.
function DynamicSourceEditor({
	fieldKey,
	op,
	value,
	onChange,
	canEdit,
}: {
	fieldKey: string;
	op: "task" | "parent" | "now";
	value: DynamicValue | undefined;
	onChange: (patch: Partial<DynamicValue>) => void;
	canEdit: boolean;
}) {
	const { t } = useTranslation("projects");
	const sources = DYNAMIC_FIELD_SOURCES[fieldKey] ?? [fieldKey];
	const isDate = fieldKey === "start_date" || fieldKey === "due_date";
	const sourceField = value?.field ?? fieldKey;
	return (
		<div className="space-y-2">
			{op !== "now" && sources.length > 1 && (
				<div className="space-y-1">
					<Label className="text-[10px] text-muted-foreground">
						{t("automation.nodeConfig.action.dynamicFieldLabel")}
					</Label>
					<Select
						value={sourceField}
						onValueChange={(v) => v && onChange({ source: op, field: v })}
						disabled={!canEdit}
					>
						<SelectTrigger className="h-7 w-full text-xs">
							<SelectValue>
								{t(
									`automation.nodeConfig.condition.fields.${sourceField as ConditionField}`,
								)}
							</SelectValue>
						</SelectTrigger>
						<SelectContent>
							{sources.map((f) => (
								<SelectItem key={f} value={f}>
									{t(
										`automation.nodeConfig.condition.fields.${f as ConditionField}`,
									)}
								</SelectItem>
							))}
						</SelectContent>
					</Select>
				</div>
			)}
			{isDate && (
				<div className="space-y-1">
					<Label className="text-[10px] text-muted-foreground">
						{t("automation.nodeConfig.action.offsetDaysLabel")}
					</Label>
					<Input
						type="number"
						step={1}
						value={value?.offset_days ?? 0}
						onChange={(e) =>
							onChange({
								source: op,
								offset_days: Math.trunc(Number(e.target.value) || 0),
							})
						}
						disabled={!canEdit}
						className="h-7 text-xs"
					/>
					<p className="text-[11px] text-muted-foreground">
						{t("automation.nodeConfig.action.offsetDaysHint")}
					</p>
				</div>
			)}
			<p className="text-[11px] text-muted-foreground">
				{t(`automation.nodeConfig.action.dynamicHint.${op}`)}
			</p>
		</div>
	);
}

// A list of project members with an "add" picker underneath — assignees of
// update_task, extra recipients of notify.
function MemberListPicker({
	projectId,
	value,
	onChange,
	canEdit,
}: {
	projectId: string;
	value: string[];
	onChange: (ids: string[]) => void;
	canEdit: boolean;
}) {
	const { t } = useTranslation("projects");
	const getMember = useMemberDirectory(projectId);
	return (
		<div className="space-y-1.5">
			{value.length > 0 && (
				<div className="flex flex-wrap gap-1">
					{value.map((id) => {
						const m = getMember(id);
						return (
							<Badge key={id} variant="secondary" className="gap-1 pr-1">
								{m ? m.full_name || m.username : id.slice(0, 8)}
								{canEdit && (
									<button
										type="button"
										aria-label={t("automation.nodeConfig.action.removeMember")}
										onClick={() => onChange(value.filter((x) => x !== id))}
										className="rounded-sm p-0.5 hover:bg-destructive/10 hover:text-destructive"
									>
										<X className="size-3" />
									</button>
								)}
							</Badge>
						);
					})}
				</div>
			)}
			{canEdit && (
				<MemberSelect
					projectId={projectId}
					value=""
					onChange={(id) =>
						id && !value.includes(id) && onChange([...value, id])
					}
					size="sm"
					placeholder={t("automation.nodeConfig.action.addMember")}
				/>
			)}
		</div>
	);
}

// The "applies to" picker as a labelled form section — shared by the action
// forms that retarget onto another task.
function ActionTargetField({
	projectId,
	target,
	onChange,
	canEdit,
	labelKey = "automation.nodeConfig.target.label",
	cross,
}: {
	projectId: string;
	target: TaskTarget | undefined;
	onChange: (target: TaskTarget | undefined) => void;
	canEdit: boolean;
	labelKey?: string;
	/** Projects this action may write in besides its own; empty for a project the
	 * cross-project allow-list does not bind. */
	cross?: ProjectCrossAccessTarget[];
}) {
	const { t } = useTranslation("projects");
	return (
		<div className="space-y-1">
			<Label className="text-[10px] text-muted-foreground">
				{t(labelKey as "automation.nodeConfig.target.label")}
			</Label>
			<TaskTargetSelector
				projectId={projectId}
				target={target}
				onChange={onChange}
				canEdit={canEdit}
				cross={cross}
			/>
		</div>
	);
}

function SaveButton({
	onClick,
	saving,
	disabled,
}: {
	onClick: () => void;
	saving?: boolean;
	disabled?: boolean;
}) {
	const { t } = useTranslation("projects");
	return (
		<Button
			size="sm"
			className="w-full"
			disabled={saving || disabled}
			onClick={onClick}
		>
			{t("automation.nodeConfig.save")}
		</Button>
	);
}
