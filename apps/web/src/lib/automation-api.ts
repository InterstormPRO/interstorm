import { infiniteQueryOptions, queryOptions } from "@tanstack/react-query";
import axios from "axios";
import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";
import type { DriveAccessMode } from "./drive-api";
import { isSecretRef } from "./http-secrets-api";
import type { CronSchedule } from "./schedule-next";

// ── API shapes ────────────────────────────────────────────────────────────────

export type AutomationStatus = "active" | "inactive";
export type NodeKind = "trigger" | "condition" | "action";

export const TRIGGER_TYPES = [
	"status_changed",
	"task_created",
	"assignee_changed",
	"priority_changed",
	"tag_added",
	"field_changed",
	"comment_added",
	"link_added",
	"attachment_added",
	"child_changed",
	"due_date_reached",
	"predecessor_done",
	"cron",
	"api_trigger",
	"sprint_created",
	"sprint_started",
	"sprint_completed",
	"sprint_deleted",
	"mail_new_message",
] as const;
export type TriggerType = (typeof TRIGGER_TYPES)[number];

// Groups TRIGGER_TYPES by the activity stream each fires from, so the "Add
// Trigger" picker can section a flat 13-item list instead of dumping it all
// in one scroll — see AutomationNodePalette.
export const TRIGGER_TYPE_GROUPS = [
	{
		labelKey: "taskEvents",
		types: [
			"status_changed",
			"task_created",
			"assignee_changed",
			"priority_changed",
			"tag_added",
			"field_changed",
			"due_date_reached",
		],
	},
	{
		labelKey: "taskActivity",
		types: [
			"child_changed",
			"comment_added",
			"link_added",
			"attachment_added",
			"predecessor_done",
		],
	},
	{
		labelKey: "sprintEvents",
		types: [
			"sprint_created",
			"sprint_started",
			"sprint_completed",
			"sprint_deleted",
		],
	},
	{
		labelKey: "mailEvents",
		types: ["mail_new_message"],
	},
	{
		labelKey: "scheduleWebhook",
		types: ["cron", "api_trigger"],
	},
] as const satisfies readonly {
	labelKey: string;
	types: readonly TriggerType[];
}[];

export const ACTION_TYPES = [
	"update_task",
	"create_task",
	"link_task",
	"add_comment",
	"notify",
	"trigger_ai_agent",
	"call_api",
	"wait",
	"update_sprint",
	"complete_sprint",
	"docauto_parse_scan",
	"docauto_fill_form",
	"docauto_verify_document",
	"docauto_send_document",
	"drive_folder_files",
	"mail_send",
	"mail_wait_reply",
] as const;
export type ActionType = (typeof ACTION_TYPES)[number];

// Groups ACTION_TYPES for the "Add Action" picker, like TRIGGER_TYPE_GROUPS.
export const ACTION_TYPE_GROUPS = [
	{
		labelKey: "taskActions",
		types: ["update_task", "create_task", "link_task", "add_comment", "notify"],
	},
	{
		labelKey: "flowActions",
		types: ["trigger_ai_agent", "call_api", "wait"],
	},
	{
		labelKey: "sprintActions",
		types: ["update_sprint", "complete_sprint"],
	},
	{
		labelKey: "documentActions",
		types: [
			"docauto_parse_scan",
			"docauto_fill_form",
			"docauto_verify_document",
			"docauto_send_document",
		],
	},
	{
		labelKey: "dataActions",
		types: ["drive_folder_files"],
	},
	{
		labelKey: "mailActions",
		types: ["mail_send", "mail_wait_reply"],
	},
] as const satisfies readonly {
	labelKey: string;
	types: readonly ActionType[];
}[];

export const CONDITION_NODE_TYPE = "condition";

export interface Automation {
	id: string;
	project_id: string;
	name: string;
	description: string;
	status: AutomationStatus;
	created_by: string | null;
	created_at: string;
	updated_at: string;
}

export interface AutomationListResult {
	items: Automation[];
	next_cursor?: string | null;
}

export interface AutomationNode {
	id: string;
	automation_id: string;
	kind: NodeKind;
	type: string;
	config: Record<string, unknown>;
	pos_x: number;
	pos_y: number;
}

export interface AutomationEdge {
	id: string;
	automation_id: string;
	source_node_id: string;
	source_handle: string | null;
	target_node_id: string;
}

export interface AutomationGraph {
	automation: Automation;
	nodes: AutomationNode[];
	edges: AutomationEdge[];
}

export type RunStatus = "running" | "completed" | "failed";
export type RunStepStatus = "completed" | "failed" | "skipped";

export interface AutomationRun {
	id: string;
	automation_id: string;
	trigger_node_id: string;
	/** Null when the trigger that started this run had no target task
	 * configured (only possible when the whole walk stayed within call_api
	 * actions). */
	task_id: string | null;
	status: RunStatus;
	started_at: string;
	finished_at: string | null;
	/** External activations only: the business key this run was claimed under
	 * (the Idempotency-Key header or the trigger's idempotency_field value).
	 * Two deliveries of the same key inside the dedup window are the same run,
	 * and this is what makes that visible in the history. */
	external_key?: string | null;
}

export interface AutomationRunStep {
	id: string;
	run_id: string;
	node_id: string;
	status: RunStepStatus;
	input_snapshot: Record<string, unknown> | null;
	output_snapshot: Record<string, unknown> | null;
	error?: string;
	executed_at: string;
}

export interface DependencyMapEntry {
	automation_id: string;
	automation_name: string;
	node_id: string;
	target_task_id: string;
	watched_task_ids: string[];
}

// A single field within a plugin node's configSchema (JSON Schema, draft-07
// subset). Only the shape the config-panel's SchemaConfigForm knows how to
// render is modeled here — plugins are expected to stick to this subset for
// their automation node configSchema (see interstorm-plugin-github/time-logging's
// plugin.json for real examples).
export interface PluginNodeConfigSchemaProperty {
	type?: "string" | "integer" | "number" | "boolean";
	title?: string;
	/** Rendered as a Select dropdown when present. */
	enum?: string[];
	/** "textarea" -> multi-line Textarea, "date" -> <input type="date">,
	 * "member" -> a project-member picker Select (options come from the
	 * config panel's own members list, not this schema — the plugin just
	 * asks for a member ID instead of asking the user to type one in). */
	format?: string;
	minimum?: number;
	default?: string | number | boolean;
}

// A plugin node's config shape, declared under plugin.json's
// automation.{triggers,conditions,actions}[].configSchema. Drives
// SchemaConfigForm's UI-field rendering in automation-node-config-panel.tsx
// instead of the raw-JSON fallback.
export interface PluginNodeConfigSchema {
	type?: string;
	required?: string[];
	properties?: Record<string, PluginNodeConfigSchemaProperty>;
}

// A plugin-contributed node type — Type is reverse-DNS namespaced (e.g.
// "com.acme.github.pr_merged") and doubles as its own registry key.
export interface PluginNodeType {
	type: string;
	label: string;
	configSchema?: PluginNodeConfigSchema;
	eventTopic?: string;
	/** A trigger whose events carry no task (an opened issue). */
	taskless?: boolean;
}

export interface PluginNodeTypes {
	triggers: PluginNodeType[];
	conditions: PluginNodeType[];
	actions: PluginNodeType[];
}

// ── Trigger/condition/action config shapes ───────────────────────────────────

export interface TriggerConfig {
	status_id?: string;
	tag?: string;
	due_date_offset_minutes?: number;
	watched_task_ids?: string[];
	/** predecessor_done: the task the graph runs against once every watched
	 * task is done — a distinct task from its predecessors, re-evaluated
	 * using its own current state.
	 *
	 * Also used by cron and api_trigger: both fire on a basis unrelated to
	 * any specific task event, so — like predecessor_done — they need an
	 * explicit fixed task for the graph to run against. */
	target_task_id?: string;
	/** cron: the legacy form — a standard 5-field cron expression (minute hour
	 * day-of-month month day-of-week), evaluated in UTC. Mutually exclusive
	 * with `schedule`; the builder sends only one of the two. */
	cron_expression?: string;
	/** cron: the builder form — weekdays, a daily window, a step inside it and
	 * the timezone it is read in. See lib/schedule-next. */
	schedule?: CronSchedule;
	/** Narrows any of the four sprint_* trigger types to firing only for
	 * this one sprint. Omitted means "any sprint in the project". */
	sprint_id?: string;
	/** field_changed: which field to watch (see CHANGED_FIELDS). */
	field?: ChangedField;
	/** api_trigger: the fields an external activation has to carry. Each one
	 * becomes `{{event.<key>}}` for the whole walk and a condition field; the
	 * whole body also arrives verbatim as `{{event.raw}}`. Declaring a field
	 * is what makes a missing or wrongly-typed value fail the call with a 400
	 * before any run exists. */
	input_fields?: TriggerInputField[];
	/** api_trigger: which declared field's value identifies "this same call
	 * again" — a repeat within the dedup window returns the first run's id
	 * instead of starting a second one. Omitted means no deduplication. */
	idempotency_field?: string;
	/** mail_new_message: narrow the trigger to letters arriving in this one
	 * mailbox. Omitted means any mailbox of the project — a project with a
	 * newsletter archive beside its support address names the one it answers. */
	mailbox_id?: string;
}

export const INPUT_FIELD_TYPES = ["string", "number", "bool"] as const;
export type InputFieldType = (typeof INPUT_FIELD_TYPES)[number];

/** Mirrors automationdom.MaxInputFields — the cap on one api_trigger node. */
export const MAX_TRIGGER_INPUT_FIELDS = 30;
/** Mirrors automationdom.RawEventVarKey — the whole body arrives under this
 * one, so no declared field may take its name. */
export const RESERVED_EVENT_FIELD_KEYS = ["raw"];

/** One declared input of an api_trigger node. `key` is the JSON body key and
 * the `{{event.<key>}}` variable name, so it has to be a plain identifier and
 * can never be "raw" (reserved for the whole body). */
export interface TriggerInputField {
	key: string;
	type?: InputFieldType;
	required?: boolean;
	/** string only: the values the field may take. */
	enum?: string[];
	label?: string;
	description?: string;
}

/** The task fields a field_changed trigger can watch — the names the task
 * activity records, not the condition-field names. */
export const CHANGED_FIELDS = [
	"sprint",
	"due_date",
	"start_date",
	"title",
	"story_points",
	"reporter",
	"task_type",
	"parent_task",
	"description",
	"custom_fields",
] as const;
export type ChangedField = (typeof CHANGED_FIELDS)[number];

export type ConditionOperator =
	| "equals"
	| "not_equals"
	| "contains"
	| "greater_than"
	| "less_than"
	| "is_empty"
	| "is_not_empty";
export type ConditionField =
	| "status_id"
	| "task_type_id"
	| "importance"
	| "assignee_ids"
	| "tags"
	| "custom_field"
	| "title"
	| "story_points"
	| "sprint_id"
	| "parent_task_id"
	| "reporter_id"
	| "start_date"
	| "due_date"
	/** Number of subtasks the task has. */
	| "child_count"
	/** The five fields below evaluate against the walk's current sprint
	 * (set directly by a sprint_* trigger, or resolved via a task's own
	 * sprint_id) rather than the task — distinct from "sprint_id" above,
	 * which stays meaning "this task's sprint ID". */
	| "sprint_name"
	| "sprint_status"
	| "sprint_goal"
	| "sprint_start_date"
	| "sprint_end_date"
	/** The three fields below evaluate against the run's document blocks
	 * (their published `docauto.*` values) rather than the task — this is how
	 * a graph branches on the outcome of a document: "ok → send it on",
	 * "problems → tag someone". A run with no document behind it only
	 * satisfies is_empty. */
	| "docauto_status"
	| "docauto_issue_count"
	| "docauto_disagreement_count"
	/** The field an external activation carried, named by `field_key` (see
	 * TriggerConfig.input_fields). Evaluated against the run's own event
	 * variables rather than the task, so a run started by any other trigger
	 * only satisfies is_empty / is_not_empty. */
	| "event_field";

/** Which task a condition leaf or action operates on, relative to the
 * walk's own bound task — "self" (or omitted) is the walk's own task, the
 * default and every automation's behavior before this existed. The rest
 * resolve relative to that task: its linked tasks by relation type (the
 * same five directions the task-detail "Linked Tasks" section uses), its
 * parent, its children, or an explicit other task chosen by ID. */
export type TaskTargetKind =
	| "self"
	| "parent"
	| "children"
	| "siblings"
	| "blocks"
	| "is_blocked_by"
	| "relates_to"
	| "duplicates"
	| "is_duplicated_by"
	| "other";

/** Target kinds that can resolve to more than one task — a task can have
 * several children, or block/relate to/duplicate several other tasks. */
export const MULTI_VALUED_TARGET_KINDS: readonly TaskTargetKind[] = [
	"children",
	"siblings",
	"blocks",
	"is_blocked_by",
	"relates_to",
	"duplicates",
	"is_duplicated_by",
];

export interface TaskTarget {
	kind: TaskTargetKind;
	/** other: the explicit task to operate on, unrelated to the walk's own
	 * task. Unused for every other kind. */
	other_task_id?: string;
}

export interface ConditionLeaf {
	field: ConditionField;
	field_key?: string;
	operator?: ConditionOperator;
	value?: unknown;
	/** Retargets this leaf onto a task other than the walk's own bound task
	 * (omitted/self = evaluated against the walk's task directly). */
	target?: TaskTarget;
	/** How a MultiValued target's resolved tasks combine into one
	 * true/false: "all" requires every resolved task to satisfy the leaf;
	 * anything else (including omitted and "any") requires only one.
	 * Ignored unless target resolves to more than one task. */
	match_mode?: "any" | "all";
}

export const ELSE_HANDLE = "else";

// PLUGIN_CONDITION_TRUE_HANDLE is the source handle a plugin-contributed
// condition node's "matched" edge uses — mirrors the worker's
// pluginConditionTrueHandle (automation_consumer.go): a plugin condition is
// a boolean gate (Matched: true/false), not an N-branch switch, so it only
// ever needs this one handle plus the shared ELSE_HANDLE fallback.
export const PLUGIN_CONDITION_TRUE_HANDLE = "true";

export interface ConditionBranch {
	handle: string;
	label?: string;
	tree: ConditionLeaf;
}

export interface ConditionConfig {
	branches: ConditionBranch[];
}

// The Jev condition node type — routes on a typed decision from Jev (an AI
// decision API) instead of ConditionConfig's hand-written field comparison.
// Mirrors automationdom.JevConditionNodeType server-side.
export const JEV_CONDITION_NODE_TYPE = "jev_condition";

/** Which Jev question a Jev condition asks — mirrors automationdom's
 * JevAnswerX constants. Each has its own outgoing edge handles:
 *   - choice: one per option key (the key IS the handle)
 *   - score: one per level index ("0".."levels.length-1")
 *   - noul: PLUGIN_CONDITION_TRUE_HANDLE when the answer is a confident yes
 * plus the shared ELSE_HANDLE fallback for all three. */
export const JEV_ANSWER_TYPES = ["choice", "score", "noul"] as const;
export type JevAnswerType = (typeof JEV_ANSWER_TYPES)[number];

export const DEFAULT_JEV_CONFIDENCE_THRESHOLD = 0.6;
export const DEFAULT_JEV_NOUL_THRESHOLD = 0.5;

/** jev_condition's Node.Config. answer_type decides which of the other
 * fields apply. Mirrors automationdom.JevConditionConfig. */
export interface JevConditionConfig {
	answer_type?: JevAnswerType;
	instructions?: string;
	/** choice only: option key -> description of when to pick it. */
	options?: Record<string, string>;
	/** score only: ORDERED level descriptions, lowest first. */
	levels?: string[];
	/** choice and score. */
	confidence_threshold?: number;
	/** noul only. */
	true_threshold?: number;
}

/** ActionUpdateTask's config: every field change to apply, in one node —
 * replaces the old one-node-per-field actions (assign/set_status/
 * set_priority/add_tag/set_custom_field). A field left unset means "don't
 * touch it"; tags/custom_fields are full replacements, not merges (mirrors
 * the Go worker's TaskFieldUpdate). */
export interface TaskFieldUpdate {
	task_type_id?: string;
	status_id?: string;
	sprint_id?: string;
	parent_task_id?: string;
	title?: string;
	description?: unknown;
	importance?: number;
	story_points?: number;
	assignee_ids?: string[];
	reporter_id?: string;
	custom_fields?: Record<string, unknown>;
	start_date?: string;
	due_date?: string;
	tags?: string[];
	/** How tags / assignee_ids apply: "set" (replace the list, the default),
	 * "add" (keep the existing entries and add these) or "remove". */
	tags_mode?: ListMode;
	assignees_mode?: ListMode;
	/** Fields to empty (see CLEARABLE_FIELDS). */
	clear?: string[];
	/** Fields computed when the automation runs instead of a fixed value. */
	dynamic?: Record<string, DynamicValue>;
}

export type ListMode = "set" | "add" | "remove";

/** A value copied at run time: from the triggering task, its parent, or the
 * current date (dates only), optionally shifted by offset_days. */
export interface DynamicValue {
	source: "task" | "parent" | "now";
	/** Source field; omitted = the same field. */
	field?: string;
	offset_days?: number;
}

/** Fields update_task can clear. */
export const CLEARABLE_FIELDS = [
	"assignee_ids",
	"tags",
	"sprint_id",
	"story_points",
	"reporter_id",
	"start_date",
	"due_date",
	"parent_task_id",
] as const;

/** Fields that can be set dynamically, with the source fields each can read
 * (the first is the default: the same field). */
export const DYNAMIC_FIELD_SOURCES: Record<string, readonly string[]> = {
	assignee_ids: ["assignee_ids", "reporter_id"],
	reporter_id: ["reporter_id", "assignee_ids"],
	sprint_id: ["sprint_id"],
	importance: ["importance"],
	story_points: ["story_points"],
	start_date: ["start_date", "due_date"],
	due_date: ["due_date", "start_date"],
	tags: ["tags"],
	task_type_id: ["task_type_id"],
	status_id: ["status_id"],
};

/** create_task's new-task fields: every TaskFieldUpdate field except
 * parent_task_id (always the target task), with title required. */
export type TaskCreate = Omit<
	TaskFieldUpdate,
	"title" | "parent_task_id" | "tags_mode" | "assignees_mode" | "clear"
> & {
	title: string;
	/** Destination project of the new task — a site's automation filing a lead
	 *  into another project. Omitted or the automation's own project keeps the
	 *  node's behaviour exactly as it was. A foreign one needs the super admin's
	 *  cross-project grant for this project, and it re-reads the node: the
	 *  resolved parent task is used only while it lives in the destination, so
	 *  the task lands at the destination's top level otherwise, and `link`
	 *  below has nothing to link. */
	project_id?: string;
	/** Link the new task to its parent right after creating it; the type
	 * reads from the new task's side (blocks, relates_to, ...). */
	link?: LinkType;
};

export const LINK_TYPES = [
	"blocks",
	"is_blocked_by",
	"relates_to",
	"duplicates",
	"is_duplicated_by",
] as const;
export type LinkType = (typeof LINK_TYPES)[number];

export type NotifyRecipient = "assignees" | "reporter" | "parent_assignees";

/** ActionConfig payloads of add_comment, notify and link_task. */
export interface CommentAction {
	text: string;
}
export interface NotifyAction {
	recipients?: NotifyRecipient[];
	member_ids?: string[];
	message: string;
}
export interface LinkAction {
	type: LinkType;
	to: TaskTarget;
}

/** ActionUpdateSprint's config: every sprint-field change to apply, in one
 * node — the sprint-scoped counterpart to TaskFieldUpdate, applied to
 * whichever sprint the walk resolves (its own, for a sprint_* trigger, or
 * the triggering task's sprint_id). */
export interface SprintFieldUpdate {
	name?: string;
	start_date?: string;
	end_date?: string;
	goal?: string;
	status?: "planned" | "active" | "completed";
}

export interface ActionConfig {
	/** trigger_ai_agent: who runs the agent conversation — distinct from
	 * update.assignee_ids, which reassigns the task itself. */
	member_id?: string;
	message?: string;
	/** trigger_ai_agent: run the agent's conversation in a disposable sandbox
	 * it can escalate into, so its answer can be executed and verified with
	 * code. Off by default, like the chat composer's pill — cheap replies
	 * shouldn't pay for a sandbox. */
	code_interpreter?: boolean;
	/** update_task: every task-field change to apply, in one node. */
	update?: TaskFieldUpdate;
	/** call_api: the outbound request to make when the walk reaches this node. */
	method?: string;
	url?: string;
	headers?: Record<string, string>;
	body?: string;
	/** Every outbound block also carries the pair of repeat-protection
	 * settings: the business key that identifies "this same call again", and
	 * whether to keep the callee's answer. Empty key = the run id, which
	 * suppresses a re-walk of one run but not a replayed trigger. */
	idempotency_key?: string;
	save_response?: boolean;
	/** Retargets this action onto a task other than the walk's own bound
	 * task (omitted/self = today's behavior). Not supported by call_api,
	 * which doesn't operate on a task at all. When target resolves to more
	 * than one task, the action fans out — applied once per resolved task. */
	target?: TaskTarget;
	/** wait: how long the graph walk pauses at this node before continuing
	 * to its outgoing edges. Required, must be > 0. */
	wait_minutes?: number;
	/** update_sprint: every sprint-field change to apply. */
	sprint_update?: SprintFieldUpdate;
	/** create_task: the new child task of the target task. title is a
	 * {{variable}} template, e.g. "{{task.title}} - Review". */
	create?: TaskCreate;
	/** add_comment / notify / link_task. */
	comment?: CommentAction;
	notify?: NotifyAction;
	link?: LinkAction;
	/** complete_sprint: where to move the sprint's non-done tasks (omitted =
	 * backlog). */
	move_to_sprint_id?: string;
	/** docauto_*: the form the block works on. The verification block may
	 * leave it out and check whichever document the fill produced. */
	docauto?: DocautoAction;
	/** docauto_send_document: where the finished document goes. */
	docauto_send?: DocautoSendAction;
	/** drive_folder_files: which folder, whose eyes, and which files count. */
	drive?: DriveAction;
	/** mail_send / mail_wait_reply: the letter to write, or the request to wait
	 * on and how long. */
	mail?: MailAction;
}

/** A mail block's config. Which fields mean anything depends on the node: a
 * `mail_wait_reply` pause reads `thread_id` and `wait_minutes`, a `mail_send`
 * letter reads the addressing and the body. Every id-shaped field accepts a
 * `{{…}}` template, and an empty `thread_id` means "the request this walk is
 * already answering" — which is the normal case, not an unfinished node. */
export interface MailAction {
	/** Which mailbox writes the letter. Omitted = the request's own mailbox. */
	mailbox_id?: string;
	/** Which request to answer or wait on. Omitted = `{{mail.thread_id}}`. */
	thread_id?: string;
	/** mail_wait_reply: minutes before the pause takes its "timeout" branch.
	 * Required at activation — a pause with no deadline never ends. */
	wait_minutes?: number;
	/** mail_send: recipients, each a template. Empty means "whoever wrote the
	 * request", which the mail service fills from the thread. */
	to?: string[];
	cc?: string[];
	subject?: string;
	text?: string;
	html?: string;
	/** mail_send: what identifies "this same letter again". Empty = the run and
	 * the node, so a replayed trigger cannot mail the customer twice. */
	idempotency_key?: string;
}

/** MAIL_WAIT_NODE_TYPE is the one built-in action that ends two ways, so it is
 * the one action node the canvas gives a second source handle. Mirrors
 * automationdom.ActionWaitMailReply. */
export const MAIL_WAIT_NODE_TYPE = "mail_wait_reply";

/** The pause's two outcomes, mirroring automationdom.MailWaitHandleReplied /
 * MailWaitHandleTimeout. An edge drawn with neither label (source_handle null)
 * stays legal and means "either outcome" — see validateEdgeHandle. */
export const MAIL_WAIT_HANDLE_REPLIED = "replied";
export const MAIL_WAIT_HANDLE_TIMEOUT = "timeout";

/** The pause's longest deadline, mirrored from the service's maxMailWaitMinutes:
 * a month of waiting is already a graph nobody meant to leave running. */
export const MAIL_WAIT_MINUTES_MAX = 43200;

/** Whose access a drive folder is read with. `public` needs only the share
 * link; `connection` reads through a project/workspace connector; `personal`
 * reads as the member the node was bound to, recorded as owner_user_id so the
 * panel can say "от имени X" and the run can refuse to fall back to anyone
 * else when that member revokes it. */
export interface DriveAccess {
	mode: DriveAccessMode;
	public_key?: string;
	connection_id?: string;
	user_account_id?: string;
	owner_user_id?: string;
}

/** The cloud-drive block's config. `path` is the folder inside the owner's
 * disk (a public link addresses its own folder, so it may be empty).
 * `recursive` walks subfolders; `extensions` keeps only those file types;
 * `backfill` processes the files that were already there when the block was
 * first enabled — without it they are recorded as skipped, so switching a block
 * on does not fire hundreds of runs. `portion` caps one run (0 = default) and
 * `max_file_mb` caps one file (0 = default). */
export interface DriveAction {
	access: DriveAccess;
	path?: string;
	recursive?: boolean;
	extensions?: string[];
	backfill?: boolean;
	portion?: number;
	max_file_mb?: number;
}

/** Shared config of the document blocks. `version_id` pins an exact
 * published version; omitted means the form's latest published version.
 * `document_id` defaults at run time to the newest document the parse block
 * produced on the same task. `strategy` decides how the parse
 * block extracts values: auto (masks and patterns first, the model only for
 * what is left), rules (never ask the model) or llm (always ask it). */
export interface DocautoAction {
	form_id?: string;
	version_id?: string;
	document_id?: string;
	strategy?: DocautoExtractionStrategy;
}

/** What docauto_send_document transmits: the document as JSON (its values,
 * issues and the last check's disagreements) or the file the fill block
 * produced. */
export type DocautoSendSource = "json" | "filled";

export const DOCAUTO_SEND_SOURCES: readonly DocautoSendSource[] = [
	"json",
	"filled",
];

/** The "send document" block's config. `url`, `headers` and `body` are
 * {{variable}} templates, so a request can carry the receiving system's own
 * id from a task custom field ({{task.custom_field.<key>}}) and
 * {{automation.run_id}} as an idempotency key. `body` replaces the document's
 * own JSON payload; `field_name` sends the payload as one multipart part
 * instead of the raw request body, and `file_name` names that part. */
export interface DocautoSendAction {
	source?: DocautoSendSource;
	document_id?: string;
	method?: string;
	url?: string;
	headers?: Record<string, string>;
	body?: string;
	field_name?: string;
	file_name?: string;
	/** The same pair of repeat-protection settings call_api has, inlined into
	 * this object by the API's embedded OutboundPolicy. */
	idempotency_key?: string;
	save_response?: boolean;
}

/** `auto` is the default when the block does not name a strategy. */
export type DocautoExtractionStrategy = "auto" | "rules" | "llm";

export const DOCAUTO_STRATEGIES: readonly DocautoExtractionStrategy[] = [
	"auto",
	"rules",
	"llm",
];

// ── API calls ─────────────────────────────────────────────────────────────────

export const AUTOMATIONS_PAGE_SIZE = 50;

/** One page of a project's automations, newest first. `status` and `search`
 *  (a case-insensitive name match) narrow the list; follow next_cursor for
 *  further pages. */
export async function listAutomations(
	projectId: string,
	opts: {
		status?: AutomationStatus;
		search?: string;
		cursor?: string;
		pageSize?: number;
	} = {},
): Promise<AutomationListResult> {
	const params: Record<string, string | number> = {
		page_size: opts.pageSize ?? AUTOMATIONS_PAGE_SIZE,
	};
	if (opts.status) params.status = opts.status;
	if (opts.search?.trim()) params.search = opts.search.trim();
	if (opts.cursor) params.cursor = opts.cursor;
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<AutomationListResult>
	>(`/projects/${projectId}/automations`, { params });
	return data.data;
}

export async function createAutomation(
	projectId: string,
	payload: { name: string; description?: string },
): Promise<Automation> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<Automation>>(
		`/projects/${projectId}/automations`,
		payload,
	);
	return data.data;
}

export async function getAutomation(
	projectId: string,
	automationId: string,
): Promise<AutomationGraph> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<AutomationGraph>
	>(`/projects/${projectId}/automations/${automationId}`);
	return data.data;
}

export async function updateAutomation(
	projectId: string,
	automationId: string,
	payload: { name?: string; description?: string },
): Promise<Automation> {
	const { data } = await apiClient.instance.patch<SuccessEnvelope<Automation>>(
		`/projects/${projectId}/automations/${automationId}`,
		payload,
	);
	return data.data;
}

export async function deleteAutomation(
	projectId: string,
	automationId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`/projects/${projectId}/automations/${automationId}`,
	);
}

export async function activateAutomation(
	projectId: string,
	automationId: string,
): Promise<Automation> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<Automation>>(
		`/projects/${projectId}/automations/${automationId}/activate`,
	);
	return data.data;
}

export async function deactivateAutomation(
	projectId: string,
	automationId: string,
): Promise<Automation> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<Automation>>(
		`/projects/${projectId}/automations/${automationId}/deactivate`,
	);
	return data.data;
}

export async function addAutomationNode(
	projectId: string,
	automationId: string,
	payload: {
		kind: NodeKind;
		type: string;
		config: Record<string, unknown>;
		pos_x: number;
		pos_y: number;
	},
): Promise<AutomationNode> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<AutomationNode>
	>(`/projects/${projectId}/automations/${automationId}/nodes`, payload);
	return data.data;
}

export async function updateAutomationNode(
	projectId: string,
	automationId: string,
	nodeId: string,
	payload: {
		config?: Record<string, unknown>;
		pos_x?: number;
		pos_y?: number;
	},
): Promise<AutomationNode> {
	const { data } = await apiClient.instance.patch<
		SuccessEnvelope<AutomationNode>
	>(
		`/projects/${projectId}/automations/${automationId}/nodes/${nodeId}`,
		payload,
	);
	return data.data;
}

export async function removeAutomationNode(
	projectId: string,
	automationId: string,
	nodeId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`/projects/${projectId}/automations/${automationId}/nodes/${nodeId}`,
	);
}

export interface WebhookTokenResponse {
	id: string;
	token_prefix: string;
	created_at: string;
	last_used_at: string | null;
}

/** Token is present only on this response — shown once, never retrievable
 * again afterward. */
export interface CreateWebhookTokenResponse extends WebhookTokenResponse {
	token: string;
}

export async function getWebhookToken(
	projectId: string,
	automationId: string,
	nodeId: string,
): Promise<WebhookTokenResponse | null> {
	try {
		const { data } = await apiClient.instance.get<
			SuccessEnvelope<WebhookTokenResponse>
		>(
			`/projects/${projectId}/automations/${automationId}/nodes/${nodeId}/webhook-token`,
		);
		return data.data;
	} catch (err) {
		if (axios.isAxiosError(err) && err.response?.status === 404) return null;
		throw err;
	}
}

export async function generateWebhookToken(
	projectId: string,
	automationId: string,
	nodeId: string,
): Promise<CreateWebhookTokenResponse> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<CreateWebhookTokenResponse>
	>(
		`/projects/${projectId}/automations/${automationId}/nodes/${nodeId}/webhook-token`,
	);
	return data.data;
}

export async function addAutomationEdge(
	projectId: string,
	automationId: string,
	payload: {
		source_node_id: string;
		source_handle?: string | null;
		target_node_id: string;
	},
): Promise<AutomationEdge> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<AutomationEdge>
	>(`/projects/${projectId}/automations/${automationId}/edges`, payload);
	return data.data;
}

export async function removeAutomationEdge(
	projectId: string,
	automationId: string,
	edgeId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`/projects/${projectId}/automations/${automationId}/edges/${edgeId}`,
	);
}

export const AUTOMATION_RUNS_PAGE_SIZE = 50;

/** One page of an automation's run history, newest first; follow next_cursor
 *  for older runs. */
export async function listAutomationRuns(
	projectId: string,
	automationId: string,
	cursor?: string,
): Promise<{ items: AutomationRun[]; next_cursor?: string | null }> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: AutomationRun[]; next_cursor?: string | null }>
	>(`/projects/${projectId}/automations/${automationId}/runs`, {
		params: {
			page_size: AUTOMATION_RUNS_PAGE_SIZE,
			...(cursor ? { cursor } : {}),
		},
	});
	return data.data;
}

export async function listAutomationRunSteps(
	projectId: string,
	automationId: string,
	runId: string,
): Promise<AutomationRunStep[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: AutomationRunStep[] }>
	>(`/projects/${projectId}/automations/${automationId}/runs/${runId}/steps`);
	return data.data.items;
}

/** Mirrors the handler's maxRunWaitMS — how long a caller may ask the server to
 * watch the walk before it has to come back with just the run id. */
export const MAX_RUN_WAIT_MS = 5000;

/** The body of POST .../automations/:automationId/run — an authenticated
 * external activation. `fields` is the JSON object whose keys become
 * `{{event.*}}` for the walk; the trigger node's declared input_fields decide
 * what is required, so an unmet contract fails with a 400 before any run. */
export interface RunAutomationPayload {
	/** Picks the trigger node when the graph has several api_trigger nodes. */
	node_id?: string;
	fields?: Record<string, unknown>;
	/** Wins over the trigger's idempotency_field; the two ask the same question
	 * — "is this the same call as one I already started?". */
	idempotency_key?: string;
	/** How long to watch the walk for, in milliseconds (cap 5000). A graph that
	 * pauses on a wait or an agent conversation answers "running" at the cap and
	 * the caller keeps watching through getAutomationRun. */
	wait_ms?: number;
}

/** What an external activation returns: the run id first, the walk's result
 * only if it happened to finish inside the caller's wait window. */
export interface RunOutcome {
	run_id: string;
	status: RunStatus;
	started_at: string;
	/** True when this key had already started the run inside the dedup window —
	 * the same run_id came back and no second walk was published. */
	duplicate: boolean;
	steps?: AutomationRunStep[];
}

export async function runAutomation(
	projectId: string,
	automationId: string,
	payload: RunAutomationPayload,
): Promise<RunOutcome> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<RunOutcome>>(
		`/projects/${projectId}/automations/${automationId}/run`,
		payload,
	);
	return data.data;
}

/** One run's current state — how a caller follows an activation that returned
 * before its graph finished. */
export async function getAutomationRun(
	projectId: string,
	automationId: string,
	runId: string,
): Promise<AutomationRun> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<AutomationRun>>(
		`/projects/${projectId}/automations/${automationId}/runs/${runId}`,
	);
	return data.data;
}

export async function getAutomationDependencyMap(
	projectId: string,
): Promise<DependencyMapEntry[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: DependencyMapEntry[] }>
	>(`/projects/${projectId}/automation-dependency-map`);
	return data.data.items;
}

export async function getPluginNodeTypes(
	projectId: string,
): Promise<PluginNodeTypes> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<PluginNodeTypes>
	>(`/projects/${projectId}/automation-plugin-node-types`);
	return data.data;
}

// ── Query Options ─────────────────────────────────────────────────────────────

export const automationsQueryOptions = (
	projectId: string,
	status?: AutomationStatus,
) =>
	infiniteQueryOptions({
		queryKey: ["projects", projectId, "automations", { status }],
		queryFn: ({ pageParam }: { pageParam: string | undefined }) =>
			listAutomations(projectId, { status, cursor: pageParam }),
		initialPageParam: undefined as string | undefined,
		getNextPageParam: (lastPage) => lastPage.next_cursor ?? undefined,
	});

export const automationQueryOptions = (
	projectId: string,
	automationId: string,
) =>
	queryOptions({
		queryKey: ["projects", projectId, "automations", automationId],
		queryFn: () => getAutomation(projectId, automationId),
	});

export const automationRunsQueryOptions = (
	projectId: string,
	automationId: string,
) =>
	infiniteQueryOptions({
		queryKey: ["projects", projectId, "automations", automationId, "runs"],
		queryFn: ({ pageParam }: { pageParam: string | undefined }) =>
			listAutomationRuns(projectId, automationId, pageParam),
		initialPageParam: undefined as string | undefined,
		getNextPageParam: (lastPage) => lastPage.next_cursor ?? undefined,
	});

export const automationRunStepsQueryOptions = (
	projectId: string,
	automationId: string,
	runId: string,
) =>
	queryOptions({
		queryKey: [
			"projects",
			projectId,
			"automations",
			automationId,
			"runs",
			runId,
			"steps",
		],
		queryFn: () => listAutomationRunSteps(projectId, automationId, runId),
	});

export const automationDependencyMapQueryOptions = (projectId: string) =>
	queryOptions({
		queryKey: ["projects", projectId, "automation-dependency-map"],
		queryFn: () => getAutomationDependencyMap(projectId),
	});

export const pluginNodeTypesQueryOptions = (projectId: string) =>
	queryOptions({
		queryKey: ["projects", projectId, "automation-plugin-node-types"],
		queryFn: () => getPluginNodeTypes(projectId),
	});

export const webhookTokenKey = (
	projectId: string,
	automationId: string,
	nodeId: string,
) =>
	[
		"projects",
		projectId,
		"automations",
		automationId,
		"nodes",
		nodeId,
		"webhook-token",
	] as const;

export const webhookTokenQueryOptions = (
	projectId: string,
	automationId: string,
	nodeId: string,
) =>
	queryOptions({
		queryKey: webhookTokenKey(projectId, automationId, nodeId),
		queryFn: () => getWebhookToken(projectId, automationId, nodeId),
		retry: false,
	});

// ── Outbound-call journal ─────────────────────────────────────────────────────
//
// One row per (node, business key). Its metadata is readable with
// workflows:read; the callee's answer is a separate endpoint behind
// connections:read, so `response_body` never appears in the list or the row —
// only `has_body` does, which is what lets the screen offer the answer without
// fetching it.

export type APICallStatus = "pending" | "sent" | "failed" | "unknown";
export type APICallKind = "call_api" | "docauto_send";

export interface APICall {
	id: string;
	automation_id: string;
	node_id: string;
	kind: APICallKind;
	/** The rendered business key, never a secret reference — the API refuses a
	 * node whose idempotency key points at a secret row. */
	dedup_key: string;
	run_id: string | null;
	status: APICallStatus;
	/** How many runs claimed the row, and how many were suppressed: the two
	 * numbers that show the guard doing its job. */
	attempts: number;
	duplicates: number;
	method: string;
	/** Host and path without the query string, so a token configured into a URL
	 * cannot reappear in a table workflows:read may list. */
	host: string;
	path: string;
	/** Null while the call has not been answered. */
	response_status: number | null;
	/** Why the attempt failed or stayed unknown — never the callee's body. */
	last_error: string;
	expires_at: string;
	body_expires_at: string | null;
	has_body: boolean;
	created_at: string;
	updated_at: string;
}

/** The only shape that carries an answer, and only for a node that opted in. */
export interface APICallBody {
	id: string;
	/** Empty when the block never opted in or the copy already aged out;
	 * body_expires_at says which of the two the operator is looking at. */
	response_body: string;
	body_expires_at: string | null;
}

export const API_CALLS_PAGE_SIZE = 50;
/** The note's bound mirrors the handler's trimAPICallNote. */
export const API_CALL_RESET_NOTE_MAX = 400;
/** Mirrors automationdom.MaxDedupKeyLength: the rendered key's bound, which the
 * API measures after trimming, so a padded template can still overflow. */
export const IDEMPOTENCY_KEY_MAX = 512;
/** The header names the API refuses to activate with a literal value. Kept in
 * sync with service/automation's literalCredentialHeaders — a narrow list,
 * because a wrong guess turns a working integration into an error. */
export const LITERAL_CREDENTIAL_HEADERS: readonly string[] = [
	"authorization",
	"proxy-authorization",
	"x-api-key",
	"x-apikey",
	"api-key",
	"apikey",
	"x-token",
	"token",
	"x-auth-token",
];

/** True when a header value is a credential sitting in the config: not empty,
 * not already a secret reference, and not a {{variable}} template that only
 * carries a token at run time. Mirrors the API's looksLikeLiteralCredential. */
export function isLiteralCredentialHeader(
	name: string,
	value: string,
): boolean {
	if (!LITERAL_CREDENTIAL_HEADERS.includes(name.trim().toLowerCase())) {
		return false;
	}
	const trimmed = value.trim();
	return trimmed.length > 0 && !isSecretRef(trimmed) && !trimmed.includes("{{");
}

export async function listApiCalls(
	projectId: string,
	automationId: string,
	opts: {
		status?: APICallStatus;
		kind?: APICallKind;
		nodeId?: string;
		runId?: string;
		page?: number;
		pageSize?: number;
	} = {},
): Promise<APICall[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: APICall[] }>
	>(`/projects/${projectId}/automations/${automationId}/api-calls`, {
		params: {
			...(opts.status ? { status: opts.status } : {}),
			...(opts.kind ? { kind: opts.kind } : {}),
			...(opts.nodeId ? { node: opts.nodeId } : {}),
			...(opts.runId ? { run: opts.runId } : {}),
			...(opts.page ? { page: opts.page } : {}),
			page_size: opts.pageSize ?? API_CALLS_PAGE_SIZE,
		},
	});
	return data.data.items;
}

export async function getApiCallBody(
	projectId: string,
	automationId: string,
	callId: string,
): Promise<APICallBody> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<APICallBody>>(
		`/projects/${projectId}/automations/${automationId}/api-calls/${callId}/body`,
	);
	return data.data;
}

/** Lets the node send this business case again. The operator is attesting they
 * checked the receiving system, so the reason is stored on the row. A row
 * already sent answers AUTOMATION_API_CALL_RESET_REFUSED — resetting it would
 * let the next run send the same call twice. */
export async function resetApiCall(
	projectId: string,
	automationId: string,
	callId: string,
	reason: string,
): Promise<APICall> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<APICall>>(
		`/projects/${projectId}/automations/${automationId}/api-calls/${callId}/reset`,
		{ reason },
	);
	return data.data;
}

export const apiCallsQueryOptions = (
	projectId: string,
	automationId: string,
	filters: {
		status?: APICallStatus;
		kind?: APICallKind;
		nodeId?: string;
		runId?: string;
		page?: number;
	} = {},
) =>
	queryOptions({
		queryKey: [
			"projects",
			projectId,
			"automations",
			automationId,
			"api-calls",
			filters,
		],
		queryFn: () => listApiCalls(projectId, automationId, filters),
	});
