import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import type { InterstormAPIAutomationClient } from "../api/index.js";
import { moreNotice, pagingFields, pagingProperties } from "../api/paginate.js";
import type {
	Automation,
	AutomationGraph,
	DocautoForm,
	PluginAutomationNodeType,
} from "../types/index.js";
import { formatToolError } from "../utils/index.js";

const PROJECT_ID_DESC =
	"The technical UUID of the project (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_projects to get the project ID. Do NOT use the project name.";

const AUTOMATION_ID_DESC =
	"The technical UUID of the automation. Use get_automation (without automationId) to list automations and get their IDs.";

const STATUS_ID_DESC =
	"The technical UUID of a task status in this project. Use list_task_statuses to get status IDs.";

const MEMBER_ID_DESC =
	"The technical UUID of the project member (human or agent) to assign. Use list_project_members to get member IDs.";

const AutomationStatusEnum = z.enum(["draft", "active", "archived"]);
const NodeKindEnum = z.enum(["trigger", "condition", "action"]);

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
];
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
	"mail_wait_reply",
	"mail_send",
];

// .strict() on every item schema below is deliberate: agents occasionally
// invent a plausible-but-wrong field name. Without .strict(), Zod silently
// drops the unrecognized key; with .strict(), the caller also gets an
// explicit "Unrecognized key(s)" issue naming the mistake.

const NodeSetInputSchema = z
	.object({
		id: z
			.string()
			.optional()
			.describe(
				"Omit to CREATE a new node (kind/type are then required). Pass an existing node's id to UPDATE its config/position instead (kind/type are ignored for an update — a node's kind/type can't change after creation).",
			),
		ref: z
			.string()
			.optional()
			.describe(
				"Only meaningful when creating a new node (id omitted): a label YOU choose for this node, so edges.add in this SAME call can reference it by ref before it has a real id yet.",
			),
		kind: NodeKindEnum.optional(),
		type: z
			.string()
			.optional()
			.describe(
				`Built-in trigger types: ${TRIGGER_TYPES.join(", ")}. Built-in action types: ${ACTION_TYPES.join(", ")}. A deterministic Condition node's type is always "condition" — an N-branch switch comparing task fields. One more built-in Condition type, "jev_condition", routes on a typed decision from Jev (an AI decision API) instead of a field comparison — its config.answer_type picks "choice" (pick one of several labeled outcomes), "score" (rate along an ordered scale) or "noul" (answer a yes/no question); see the config field below for its shape. A plugin may also contribute its own reverse-DNS-namespaced type (e.g. "com.acme.github.pr_status") — check the project's installed plugins if unsure what's available.`,
			),
		config: z.record(z.string(), z.unknown()).optional(),
		posX: z.number().optional(),
		posY: z.number().optional(),
	})
	.strict();

// The config vocabulary shared by every automation node type — the paragraph
// carried by the get_automation tool description. The tool inputSchemas MCP
// sends clients are plain JSON without zod descriptions, so the tool
// description is the only place an agent actually reads this text. It sits
// after the zod schemas on purpose: it interpolates STATUS_ID_DESC and
// MEMBER_ID_DESC, and NodeSetInputSchema must not reference it before it is
// initialized.
export const AUTOMATION_NODE_CONFIG_DESC = `Type-specific config. Trigger: {field} for field_changed (one of sprint, due_date, start_date, title, story_points, reporter, task_type, parent_task, description, custom_fields), {status_id?} for child_changed (fires on the PARENT task when a subtask is created or enters that status; omit = any create/status change — pair it with a condition on target "children"), comment_added / link_added / attachment_added need no config (comments posted by automations do not count), {status_id?} for status_changed (omit = any status; ${STATUS_ID_DESC}), {tag?} for tag_added (omit = any tag), {due_date_offset_minutes?} for due_date_reached, {watched_task_ids, target_task_id?} for predecessor_done (fires once every watched task is done; watched_task_ids is required; target_task_id is the DIFFERENT task the graph then runs against, re-evaluated using its own current state — optional, see the note below), {schedule, target_task_id?} or {cron_expression, target_task_id?} for cron (prefer schedule — the user-facing form: {days, time_from, time_to, interval_minutes, timezone}, e.g. {"days": [1,2,3,4,5], "time_from": "09:00", "time_to": "19:00", "interval_minutes": 45, "timezone": "Europe/Moscow"} = every weekday from 09:00 to 19:00 every 45 minutes, about 14 fires a day; days are ISO weekdays 1 = Monday … 7 = Sunday and must be non-empty, time_from/time_to are "HH:MM" with time_to after time_from, interval_minutes is 5–1440 and must fit the window — fires start at time_from and never land later than time_to — and timezone is an IANA zone name the window is read in (UTC when empty); cron_expression is the legacy form, a standard 5-field cron expression evaluated in UTC, e.g. "*/15 * * * *", which cannot express a step inside a daily window; exactly one of schedule / cron_expression is required and sending both is rejected; target_task_id is the fixed task the graph runs against on every fire — optional, see the note below), {target_task_id?} for api_trigger (fires when an external caller POSTs to this node's webhook URL with a valid secret token; target_task_id is the fixed task the graph runs against on every call — optional, see the note below; the webhook secret itself can only be generated from the web UI, not via this tool), {sprint_id?} for sprint_created / sprint_started / sprint_completed / sprint_deleted (a sprint lifecycle event starts the walk with that sprint in context and NO task bound — sprint_started fires when a sprint becomes active; omit sprint_id = any sprint of the project; update_sprint, complete_sprint and the sprint_* condition fields read this sprint), {mailbox_id?} for mail_new_message (fires once per incoming letter — the walk starts from that mail request, with no task bound; omit mailbox_id = any connected mailbox of the project; the letter's fields reach the graph as {{mail.subject}}, {{mail.sender}}, {{mail.message_id}} and {{mail.thread_id}} templates, read by mail_send, mail_wait_reply and any text template). Note on target_task_id: leave it unset for a task-less run — the caller's fields still reach the graph as {{event.*}} templates and event_field conditions. Without target_task_id the downstream nodes may only be: call_api, trigger_ai_agent (direct message), wait, update_sprint, complete_sprint, mail_send, mail_wait_reply; create_task (creates a top-level task in create.project_id or this project — it must not set target, link, or dynamic values with source "task"/"parent"); notify (explicit member_ids only — role recipients need a task); and a built-in condition whose every branch leaf is event_field or a docauto_* field. Any other node (update_task, add_comment, link_task, target-based rules, task-field conditions, jev_condition, docauto/drive actions) needs target_task_id — edge/node-update/activate calls that would connect a task-less trigger to one are rejected (AUTOMATION_EDGE_REQUIRES_TARGET_TASK). A mail_new_message trigger has no target_task_id at all and runs task-less the same way, while a sprint_* trigger runs with its sprint in context instead of a task. Action: {member_id, message?} for trigger_ai_agent (${MEMBER_ID_DESC} message is a free-text instruction for the agent; it is required when the upstream trigger has no target_task_id, since there's no task for the agent to fall back to), {update: {...}} for update_task — any of title, status_id, task_type_id, sprint_id, parent_task_id, description, importance, story_points, assignee_ids, reporter_id, custom_fields ({key: value}), start_date, due_date, tags; plus: tags_mode / assignees_mode ("set" = replace the whole list, the default; "add" = keep existing and add; "remove" = remove these and keep the rest), clear (a list of fields to empty: assignee_ids, tags, sprint_id, story_points, reporter_id, start_date, due_date, parent_task_id — an unset field is otherwise left untouched) and dynamic ({field: {source: "task"|"parent"|"now", field?, offset_days?}} to compute assignee_ids, reporter_id, sprint_id, importance, story_points, start_date, due_date, tags, task_type_id or status_id when the automation runs: copy it from the triggering task, from that task's parent, or — dates only — today, shifted by offset_days; "field" picks a different source field, e.g. assignee_ids from reporter_id; an empty source leaves the field unchanged; dynamic overrides the same field's fixed value). Titles, descriptions (plain text of each paragraph) and string custom-field values accept {{variable}} templates: {{task.title}}, {{task.due_date}}, {{task.start_date}}, {{task.reporter_id}}, {{parent.title}}, {{parent.id}}, {{event.*}}, {{automation.name}}. Also {comment: {text}} for add_comment (posts a comment authored by the automation; text is a template), {notify: {recipients?: ["assignees"|"reporter"|"parent_assignees"], member_ids?, message}} for notify (an in-app notification; message is a template; needs at least one recipient; agents are skipped; for e-mail use mail_send. Role recipients are resolved from the task, so a task-less trigger may use member_ids only), {link: {type, to: {kind: "self"|"parent"|"other", other_task_id?}}} for link_task (type is blocks / is_blocked_by / relates_to / duplicates / is_duplicated_by, read from the target task's side; an existing link is left alone), {create: {title, project_id?, ...any other optional task field: task_type_id, status_id, sprint_id, description (BlockNote JSON), importance, story_points, assignee_ids, reporter_id, custom_fields, start_date, due_date, tags, dynamic (as for update_task, e.g. {"due_date": {"source": "now", "offset_days": 0}}), link ("blocks"/"relates_to"/... links the new task to its parent)}} for create_task (creates a NEW task as a CHILD of the target task — the walked task by default; title is a template, e.g. "{{task.title}} - Review", where {{task.title}} is the walked task's title; task_type_id/status_id/assignee_ids/reporter_id must come from the destination project. project_id files the task at the TOP LEVEL of another project (requires a super-admin cross-project grant on tasks; the parent is dropped; it is skipped, not duplicated, when that project already has a task with exactly the rendered title). In a task-less walk it creates a top-level task in project_id or the automation's own project, and must not set target, link, or dynamic source "task"/"parent". The created task does not fire other automations), {method, url, headers?, body?} for call_api (method is one of GET/POST/PUT/PATCH/DELETE; url must be http(s); headers is a string→string map; body is sent verbatim — both method and url are required; url/headers/body are templates and a credential is written as a secret: reference, never a literal), {wait_minutes} for wait (required, > 0 — pauses the walk that many minutes before following its edge), {sprint_update: {name?, start_date?, end_date?, goal?, status?}} for update_sprint (at least one field at activation; status is "planned"|"active"|"completed"; updates the sprint in context — the Sprint trigger's sprint, or the walked task's sprint), {move_to_sprint_id?} for complete_sprint (completes the sprint in context; its non-done tasks move to move_to_sprint_id, omitted = backlog), {mail: {to?, cc?, subject?, text?, html?, mailbox_id?, thread_id?, idempotency_key?}} for mail_send (sends an e-mail; every field accepts templates — {{task.*}}, {{mail.*}} — to/cc are recipient addresses or templates and an empty to answers whoever wrote the request, so activation requires at least one recipient or thread_id; subject/text/html are the letter with at least one of text/html; mailbox_id names a sendable mailbox of this project — omitted uses the request's own mailbox in a mail-triggered walk, and a project without a sendable mailbox fails; thread_id may be a template and defaults to the walk's request), {mail: {wait_minutes, thread_id?, mailbox_id?}} for mail_wait_reply (wait_minutes is required, 1–43200 minutes — up to 30 days; the walk pauses until a reply arrives on the request/thread or the deadline passes, then continues down ONE of two sourceHandles: "replied" when an answer arrived or "timeout" when the deadline passed — an edge from this node with neither handle follows either outcome), {docauto: {form_id, version_id?, document_id?, strategy?}} for docauto_parse_scan (reads the newest scan attached to the target task, extracts the form's fields and validates them) and docauto_fill_form (fills the form's template from the approved values and attaches it to the task) — form_id is a published form of this project (use list_docauto_forms to find one — only published forms run) and is required; document_id pins a concrete document, omitted = the newest one the parse block produced on this task; version_id pins an exact published version, omitted = the form's latest published version; strategy is parse-only: "auto" (the default) resolves masked/patterned fields from the text and asks the model only about the rest, "rules" never asks a model, "llm" skips the deterministic pass, {docauto: {form_id?, version_id?, document_id?}} for docauto_verify_document (compares the filled document with the form's values and with the scan it came from — form_id is optional here because it reads the document it checks), {docauto_send: {source?, document_id?, method?, url, headers?, body?, field_name?, file_name?, idempotency_key?, save_response?}} for docauto_send_document (source is "json" — the default: the document's values, issues, disagreements and status — or "filled": the file the fill block produced; document_id pins a document, omitted = the newest on the target task; url is required at activation and, like headers and body, is a {{variable}} template that may read {{docauto.*}}, {{task.*}}, {{automation.run_id}} and use secret: references exactly like call_api — a literal credential in a header is refused; method is POST (default for json), PUT (default for filled) or PATCH; body overrides JSON mode's default payload; field_name switches the request to multipart/form-data with the payload as one part under that name, file_name names the part), {drive: {access: {mode, public_key?, connection_id?, user_account_id?, owner_user_id?}, path?, recursive?, extensions?, backfill?, portion?, max_file_mb?}} for drive_folder_files (reads a cloud-drive folder and attaches what it finds to the target task, one run step per file; access.mode is "public" (a share link in public_key), "connection" (a project/workspace connector in connection_id) or "personal" (a member's own account in user_account_id, owner_user_id recording whose — the node reads as that member); path is the folder inside the disk ("Documents/Inbox") and is ignored for a public link; recursive walks subfolders; extensions keeps only those file types ("pdf", "docx"), empty keeps every file; backfill processes files that were already in the folder on the first run — without it the first run only records them as skipped; portion is how many files one run attaches; max_file_mb is the per-file size cap in MB and a bigger file is skipped with a reason). Every task-scoped action — update_task, create_task, link_task, add_comment, notify, trigger_ai_agent and the docauto / drive blocks — also accepts {target?} (see the target note below) to retarget itself onto a task other than the one the graph is walking — e.g. update_task with target {kind: "children"} sets every child task's status instead of the walked task's own; call_api, wait, update_sprint, complete_sprint, mail_send and mail_wait_reply do not operate on a target and reject one. Condition: {branches: [{handle, label?, tree}]} where tree is a single leaf comparison {field, operator, value?, target?, match_mode?}; fields are status_id/task_type_id/importance/assignee_ids/tags/custom_field (custom_field also needs field_key)/title/story_points/sprint_id/parent_task_id/reporter_id/start_date/due_date/child_count (number of subtasks)/sprint_name/sprint_status/sprint_goal/sprint_start_date/sprint_end_date (the sprint_* fields read the walk's sprint — a Sprint trigger's sprint or the walked task's sprint — so they work in a Sprint-triggered walk with no task)/event_field (reads the caller's {{event.<field_key>}} value — no task needed; for api_trigger)/docauto_status/docauto_issue_count/docauto_disagreement_count (published by document blocks — no task needed); a date value is an RFC 3339 timestamp or relative to now: "now", "now+3d", "now-1d" (due_date less_than "now" = overdue), operators are equals/not_equals/contains/greater_than/less_than/is_empty/is_not_empty; target retargets the leaf the same way an action's does (see below); match_mode ("any", the default, or "all") only matters when target resolves to more than one task — "any" passes if at least one resolved task satisfies the leaf, "all" requires every one to. Target shape (shared by every action's and condition leaf's {target}): {kind, other_task_id?} — kind is one of "self" (default; the task the graph is walking, i.e. omit target entirely for today's behavior), "parent", "children", "siblings" (the walked task's parent's OTHER children, excluding the walked task itself — use match_mode "all" for "all other subtasks are done"; a task with no parent has none), "blocks", "is_blocked_by", "relates_to", "duplicates", "is_duplicated_by" (the same five relation directions as the task's Linked Tasks section, minus self), or "other" (an explicit, otherwise-unrelated task — requires other_task_id). "children", "siblings" and the four link kinds can resolve to more than one task (e.g. several children, or several blocking tasks); a retargeted action then fans out, applying once per resolved task. A trigger with no target_task_id has no task to retarget FROM, so its downstream nodes may only use target "self"/omitted with the task-less-reachable nodes listed in the target_task_id note — a condition leaf, create_task or notify carrying a target needs a task to resolve relative to. Cross-project reach: only update_task, create_task and add_comment may name a task in another project — update_task / add_comment via target {kind: "other", other_task_id}, create_task via create.project_id — and only while the super admin has granted this project write access to that one on tasks (a project_cross_access grant, op "tasks"); every id such a node names inside the destination (status_id, task_type_id, sprint_id, parent_task_id, assignee_ids, reporter_id) must come from the destination project. Without the grant the save is refused with AUTOMATION_NODE_CROSS_PROJECT, and the worker checks the grant again at run time. link_task, notify and trigger_ai_agent stay inside this project, and no trigger or condition leaf can read another project — a grant lets work be sent there, never read. Jev condition (type "jev_condition"; needs Jev configured on this project and a task in context — the walked task's title/description/importance/tags/custom fields are sent as context): {answer_type, instructions, ...} where answer_type is one of: "choice" — also takes {options: {option_key: description, ...}, confidence_threshold?}; instructions is the question to ask, options maps each possible outcome to a description of when to pick it, and each option key becomes a valid edges.add sourceHandle (plus the shared "else" fallback, used below confidence_threshold, default 0.6, or if the Jev call fails). "score" — also takes {levels: [level_0_description, level_1_description, ...], confidence_threshold?}; levels is an ORDERED list of 2-10 levels from lowest to highest, and the valid sourceHandles are the level's numeric index as a string ("0", "1", ...) plus "else". "noul" — also takes {true_threshold?}; instructions is a yes/no statement, e.g. "The customer is asking for a refund.", and the valid sourceHandles are "true" (the noul answer is >= true_threshold, default 0.5) and "else" (no, or uncertain). Set answer_type before adding edges: which handles are valid depends on it.`;

const EdgeAddInputSchema = z
	.object({
		source: z
			.string()
			.describe(
				"Either an existing node's id, or a ref you assigned to a node being created in the SAME call's nodes.set list.",
			),
		sourceHandle: z
			.string()
			.optional()
			.describe(
				'Required when source is a Condition node: must match one of that node\'s declared branch handles, or the literal "else" for the fallback path. Optional on a mail_wait_reply action ("replied" or "timeout"; omitted = either outcome). Must be omitted when source is any other Trigger or Action node (they have exactly one outgoing path).',
			),
		target: z
			.string()
			.describe(
				"Either an existing node's id, or a ref you assigned to a node being created in the SAME call's nodes.set list. Cannot be a Trigger node (nothing can point into a trigger).",
			),
	})
	.strict();

const GetAutomationSchema = z.object({
	projectId: z.string(),
	automationId: z.string().optional(),
	status: AutomationStatusEnum.optional(),
	...pagingFields,
});

const CreateAutomationSchema = z.object({
	projectId: z.string(),
	name: z.string().trim().min(1),
	description: z.string().optional(),
	nodes: z.array(NodeSetInputSchema).optional(),
	edges: z.array(EdgeAddInputSchema).optional(),
	activate: z.boolean().optional(),
});

const UpdateAutomationSchema = z.object({
	projectId: z.string(),
	automationId: z.string(),
	name: z.string().trim().min(1).optional(),
	description: z.string().optional(),
	status: AutomationStatusEnum.optional(),
	nodes: z
		.object({
			set: z.array(NodeSetInputSchema).optional(),
			remove: z.array(z.string()).optional(),
		})
		.optional(),
	edges: z
		.object({
			add: z.array(EdgeAddInputSchema).optional(),
			remove: z.array(z.string()).optional(),
		})
		.optional(),
});

const DeleteAutomationSchema = z.object({
	projectId: z.string(),
	automationId: z.string(),
});

const ListPluginNodeTypesSchema = z.object({
	projectId: z.string(),
});

const ListDocautoFormsSchema = z.object({
	projectId: z.string(),
});

/**
 * Returns all automation MCP tools.
 */
export function getAutomationTools(): Tool[] {
	return [
		{
			name: "get_automation",
			description:
				"Get information about automations in a project. Pass automationId to fetch one automation's full graph: every node (Trigger/Condition/Action, with its type and config) and every edge (which node feeds which, and — for a Condition source — which branch). Omit automationId to list the automations in the project instead, one page at a time (optionally filtered by status; when more remain the reply gives a cursor to pass to the next call) — e.g. to find an automation's ID before fetching its graph.\n\n" +
				"An automation is a graph of three node kinds:\n" +
				"- Trigger: starts a run when a matching event occurs (a task's status/assignee/priority changes, a task is created, a tag is added, a due date is reached, all of a set of watched tasks reach a 'done' status, a sprint is created/started/completed/deleted, a message arrives in a connected mailbox, a schedule or cron expression is due, or an external caller posts to the trigger's webhook). A graph can have more than one trigger — any of them firing starts the same downstream chain. A trigger can also run task-less (api_trigger, cron, sprint lifecycle, incoming mail, plus the task-event triggers without target_task_id): its downstream nodes are then limited to the task-less-reachable set listed in the config vocabulary below.\n" +
				"- Condition: branches. Evaluates each declared branch's leaf-tree in order against the walked task (or the sprint / incoming mail event when the run is task-less) and follows the first one that matches, or the 'else' edge if none do. A jev_condition type routes on a typed decision from Jev instead of a field comparison.\n" +
				"- Action: does one thing (updates, creates or links tasks, posts a comment, sends an in-app notification, hands off to an AI agent, calls an external API, waits, pauses for a mail reply, sends an e-mail, reads a cloud-drive folder, or runs a document-flow block), then continues along its own edge.\n\n" +
				"Every automation whose trigger matches an event runs independently — there's no cross-automation priority; if two automations could both act on the same event, put that decision inside one automation's Condition branches instead of splitting it across two automations.\n\n" +
				"Call this before editing an automation you didn't just create, so you know its current graph and node IDs — update_automation addresses existing nodes/edges by the IDs this tool returns.\n\n" +
				`Node types. Built-in trigger types: ${TRIGGER_TYPES.join(", ")}. Built-in action types: ${ACTION_TYPES.join(", ")}. A deterministic Condition node's type is always "condition"; "jev_condition" routes on a typed decision from Jev. A plugin may also contribute its own reverse-DNS-namespaced type — call list_plugin_node_types to see which plugin-contributed types this project has installed, together with each one's label and configSchema.\n\n` +
				"Config shape per node type (the `config` every node carries in create_automation / update_automation, and the same shape this tool prints for each node):\n" +
				AUTOMATION_NODE_CONFIG_DESC +
				"\n\n" +
				'Edge fields (create_automation edges and update_automation edges.add): {source, sourceHandle?, target}, where source and target are node ids or refs from the same call. sourceHandle is required when source is a Condition node (one of its branch handles, or the literal "else" for the fallback); on a mail_wait_reply action it is optional ("replied" or "timeout", omitted = either outcome); on every other Trigger or Action it must be omitted (they have exactly one outgoing path).',
			inputSchema: {
				type: "object",
				properties: {
					projectId: { type: "string", description: PROJECT_ID_DESC },
					automationId: {
						type: "string",
						description: `Optional. ${AUTOMATION_ID_DESC} Omit to list all automations in the project instead of fetching one's graph.`,
					},
					status: {
						type: "string",
						enum: ["draft", "active", "archived"],
						description:
							"Optional filter by lifecycle status. Only used when automationId is omitted.",
					},
					...pagingProperties,
				},
				required: ["projectId"],
			},
		},
		{
			name: "create_automation",
			description:
				"Create a new automation, optionally building out its whole graph in one call: nodes (triggers/conditions/actions) and edges between them. Starts in 'draft' state — the engine ignores it until activated (pass activate: true once the graph is complete, or activate later via update_automation). Activating requires at least one Trigger node and at least one Action node, and the graph must remain acyclic.\n\n" +
				"Give each new node a `ref` (a label you choose) so edges in this SAME call can wire them together before they have real IDs — e.g. nodes: [{ref:'t1', kind:'trigger', type:'status_changed', config:{status_id:'...'}}, {ref:'a1', kind:'action', type:'update_task', config:{update:{assignee_ids:['...']}}}], edges: [{source:'t1', target:'a1'}]. See get_automation's tool description for the node-kind vocabulary, the config shape per type and the edge fields.\n\n" +
				"Each entry in nodes/edges is applied independently — one bad entry (e.g. an edge that would create a cycle) doesn't block the others; check the response for any 'failed' items. activate is only attempted if every requested item above succeeded.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: { type: "string", description: PROJECT_ID_DESC },
					name: { type: "string", description: "Automation name." },
					description: {
						type: "string",
						description: "Optional description.",
					},
					nodes: {
						type: "array",
						description:
							"Nodes to create. Each requires kind and type; config/posX/posY are optional. Assign a ref to reference this node from edges in the same call.",
					},
					edges: {
						type: "array",
						description:
							"Links between the nodes above (by ref) — see get_automation's tool description for the edge fields.",
					},
					activate: {
						type: "boolean",
						description:
							"If true, activate the automation immediately after building the graph above — only attempted if every item succeeded.",
					},
				},
				required: ["projectId", "name"],
			},
		},
		{
			name: "update_automation",
			description:
				"Update an automation: rename/describe it, change its lifecycle status, and/or edit its graph (nodes, edges) — all in one call. Use get_automation first to see the automation's current graph and node IDs.\n\n" +
				"Graph edits work whether the automation is 'draft' or 'active'. Only 'archived' locks the graph (delete or build a new one instead). Do not call this tool once per node; pass every node you're touching as one nodes.set array in a single call.\n\n" +
				"Pass status when you want a different lifecycle state: 'draft' to pause the engine while keeping the automation editable; 'active' to activate a currently-draft automation (requires at least one Trigger node and at least one Action node, and an acyclic graph); 'archived' to archive a currently-active one (archived automations can never be reverted — delete or build a new one instead).\n\n" +
				"nodes.set: pass id to update an existing node's config/position; omit id (and supply kind+type) to create a new node, optionally with a ref other edges.add entries in this same call can reference. nodes.remove deletes nodes by id (and their edges). edges.add creates new edges (source/target may be an id or a ref from nodes.set in this call); edges.remove deletes edges by id. Every item in every list is attempted independently — one item failing doesn't block its siblings.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: { type: "string", description: PROJECT_ID_DESC },
					automationId: { type: "string", description: AUTOMATION_ID_DESC },
					name: { type: "string", description: "New name." },
					description: { type: "string", description: "New description." },
					status: {
						type: "string",
						enum: ["draft", "active", "archived"],
						description:
							"New lifecycle status. See the tool description above for preconditions.",
					},
					nodes: {
						type: "object",
						description: "Add/update or remove nodes.",
						properties: {
							set: { type: "array", description: "Nodes to create or update." },
							remove: {
								type: "array",
								description: "Node IDs to remove.",
								items: { type: "string" },
							},
						},
					},
					edges: {
						type: "object",
						description: "Add or remove edges.",
						properties: {
							add: { type: "array", description: "Edges to create." },
							remove: {
								type: "array",
								description: "Edge IDs to remove.",
								items: { type: "string" },
							},
						},
					},
				},
				required: ["projectId", "automationId"],
			},
		},
		{
			name: "delete_automation",
			description: "Permanently delete an automation.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: { type: "string", description: PROJECT_ID_DESC },
					automationId: { type: "string", description: AUTOMATION_ID_DESC },
				},
				required: ["projectId", "automationId"],
			},
		},
		{
			name: "list_plugin_node_types",
			description:
				"List the plugin-contributed automation node types installed in a project — extra Trigger / Condition / Action types a plugin adds on top of the built-in vocabulary (which is documented in get_automation's tool description).\n\n" +
				'Each entry carries its reverse-DNS `type` (use it verbatim as the node `type` in create_automation / update_automation — e.g. "com.acme.github.pr_status"), a human `label`, and a `configSchema` (JSON Schema describing the node\'s `config` — read it to learn which config keys the plugin expects; send the config as a plain object that satisfies it).\n\n' +
				"Trigger entries may also report `eventTopic` (the event stream the plugin listens on) and `taskless: true` (the trigger fires without a task in context, like api_trigger or mail_new_message — see the task-less note in get_automation's description for which downstream nodes that allows).\n\n" +
				"Call this before adding a plugin node, or when an agent doesn't know whether a project has plugin types at all. An empty result means only the built-in types are available. Requires workflows:read in the project.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: { type: "string", description: PROJECT_ID_DESC },
				},
				required: ["projectId"],
			},
		},
		{
			name: "list_docauto_forms",
			description:
				"List the document-automation forms (docauto) in a project — each with its `id`, `name`, `status` (draft | published), output format and how many fields it defines.\n\n" +
				"Automation document blocks (docauto_parse_scan, docauto_fill_form, docauto_verify_document) take a `config.docauto.form_id` naming one of these forms; docauto_parse_scan and docauto_fill_form require it, and only a form with status `published` actually runs — a draft form is skipped/fails, so never pass a draft form's id to a live block (publish it in the project's Documents settings first).\n\n" +
				"Forms are authored in the project's Documents settings; this tool is read-only and is how an agent discovers a real form_id — never invent a form_id. An empty result means the project has no forms yet. Requires workflows:read in the project.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: { type: "string", description: PROJECT_ID_DESC },
				},
				required: ["projectId"],
			},
		},
	];
}

function formatPluginNodeType(t: PluginAutomationNodeType): string {
	const flags: string[] = [];
	if (t.taskless) flags.push("taskless");
	if (t.eventTopic) flags.push(`eventTopic: ${t.eventTopic}`);
	const suffix = flags.length > 0 ? ` (${flags.join(", ")})` : "";
	const schema =
		t.configSchema && Object.keys(t.configSchema).length > 0
			? JSON.stringify(t.configSchema)
			: "(none)";
	return `- **${t.label}** type=${t.type}${suffix}\n  configSchema: ${schema}`;
}

function formatPluginNodeTypes(
	triggers: PluginAutomationNodeType[],
	conditions: PluginAutomationNodeType[],
	actions: PluginAutomationNodeType[],
): string {
	if (
		triggers.length === 0 &&
		conditions.length === 0 &&
		actions.length === 0
	) {
		return "No plugin-contributed automation node types in this project — only the built-in types listed in get_automation's description are available.";
	}
	const lines = [
		`Plugin-contributed automation node types: ${triggers.length} trigger(s), ${conditions.length} condition(s), ${actions.length} action(s).`,
	];
	const sections: Array<[string, PluginAutomationNodeType[]]> = [
		["Triggers", triggers],
		["Conditions", conditions],
		["Actions", actions],
	];
	for (const [title, items] of sections) {
		if (items.length === 0) continue;
		lines.push("", `${title}:`, ...items.map(formatPluginNodeType));
	}
	return lines.join("\n");
}

function formatDocautoForms(forms: DocautoForm[]): string {
	if (forms.length === 0) {
		return "No document-automation forms in this project. A docauto_parse_scan / docauto_fill_form node needs a published form_id — forms are authored in the project's Documents settings first.";
	}
	const lines = [`Document-automation forms (${forms.length}):`];
	for (const f of forms) {
		const fieldCount = Array.isArray(f.fields) ? f.fields.length : 0;
		const notPublished =
			f.status !== "published"
				? " — not published yet; a docauto block only runs a published form"
				: "";
		lines.push(
			`- **${f.name}** (status: ${f.status}${notPublished}, format: ${f.output_format}, ${fieldCount} field(s))`,
			`  ID: ${f.id}`,
		);
		if (f.description) lines.push(`  Description: ${f.description}`);
	}
	return lines.join("\n");
}

function formatAutomation(automation: Automation): string {
	return (
		`- **${automation.name}** (status: ${automation.status})\n` +
		`  ID: ${automation.id}\n` +
		`  Description: ${automation.description || "(none)"}`
	);
}

function formatAutomationGraph(graph: AutomationGraph): string {
	const a = graph.automation;
	const nodes = graph.nodes || [];
	const edges = graph.edges || [];
	const lines = [
		`Automation '${a.name}' (status: ${a.status}, id: ${a.id})`,
		`${nodes.length} node(s), ${edges.length} edge(s):`,
		"",
	];
	for (const n of nodes) {
		lines.push(
			`- node ${n.id}: kind=${n.kind} type=${n.type} config=${JSON.stringify(n.config)} position=(${n.pos_x}, ${n.pos_y})`,
		);
	}
	for (const e of edges) {
		lines.push(
			`- edge ${e.id}: ${e.source_node_id}${e.source_handle ? ` [${e.source_handle}]` : ""} -> ${e.target_node_id}`,
		);
	}
	return lines.join("\n");
}

/** Resolves a node-set item's ref/id pairing after nodes.set has been applied. */
interface RefResolution {
	refToId: Map<string, string>;
}

async function applyNodeSet(
	client: InterstormAPIAutomationClient,
	projectId: string,
	automationId: string,
	items: z.infer<typeof NodeSetInputSchema>[] | undefined,
): Promise<{ refToId: Map<string, string>; failures: string[] }> {
	const refToId = new Map<string, string>();
	const failures: string[] = [];
	for (const item of items ?? []) {
		try {
			if (item.id) {
				await client.updateAutomationNode(projectId, automationId, item.id, {
					config: item.config,
					pos_x: item.posX,
					pos_y: item.posY,
				});
				if (item.ref) refToId.set(item.ref, item.id);
			} else {
				if (!item.kind || !item.type) {
					failures.push(
						`node ${item.ref ?? "(no ref)"}: kind and type are required when creating a new node`,
					);
					continue;
				}
				const created = await client.addAutomationNode(
					projectId,
					automationId,
					{
						kind: item.kind,
						type: item.type,
						config: item.config ?? {},
						pos_x: item.posX ?? 0,
						pos_y: item.posY ?? 0,
					},
				);
				if (item.ref) refToId.set(item.ref, created.id);
			}
		} catch (err) {
			failures.push(
				`node ${item.ref ?? item.id ?? "(unknown)"}: ${err instanceof Error ? err.message : String(err)}`,
			);
		}
	}
	return { refToId, failures };
}

async function applyNodeRemovals(
	client: InterstormAPIAutomationClient,
	projectId: string,
	automationId: string,
	ids: string[] | undefined,
): Promise<string[]> {
	const failures: string[] = [];
	for (const id of ids ?? []) {
		try {
			await client.removeAutomationNode(projectId, automationId, id);
		} catch (err) {
			failures.push(
				`node ${id}: ${err instanceof Error ? err.message : String(err)}`,
			);
		}
	}
	return failures;
}

async function applyEdgeAdds(
	client: InterstormAPIAutomationClient,
	projectId: string,
	automationId: string,
	items: z.infer<typeof EdgeAddInputSchema>[] | undefined,
	resolution: RefResolution,
): Promise<string[]> {
	const failures: string[] = [];
	for (const item of items ?? []) {
		const sourceId = resolution.refToId.get(item.source) ?? item.source;
		const targetId = resolution.refToId.get(item.target) ?? item.target;
		try {
			await client.addAutomationEdge(projectId, automationId, {
				source_node_id: sourceId,
				source_handle: item.sourceHandle,
				target_node_id: targetId,
			});
		} catch (err) {
			failures.push(
				`edge ${item.source}->${item.target}: ${err instanceof Error ? err.message : String(err)}`,
			);
		}
	}
	return failures;
}

async function applyEdgeRemovals(
	client: InterstormAPIAutomationClient,
	projectId: string,
	automationId: string,
	ids: string[] | undefined,
): Promise<string[]> {
	const failures: string[] = [];
	for (const id of ids ?? []) {
		try {
			await client.removeAutomationEdge(projectId, automationId, id);
		} catch (err) {
			failures.push(
				`edge ${id}: ${err instanceof Error ? err.message : String(err)}`,
			);
		}
	}
	return failures;
}

/**
 * Handles automation MCP tool calls.
 */
export async function handleAutomationTool(
	name: string,
	args: unknown,
	client: InterstormAPIAutomationClient,
): Promise<{
	content: Array<{ type: "text"; text: string }>;
	isError?: boolean;
}> {
	try {
		switch (name) {
			case "get_automation": {
				const input = GetAutomationSchema.parse(args);
				if (input.automationId) {
					const graph = await client.getAutomation(
						input.projectId,
						input.automationId,
					);
					return {
						content: [{ type: "text", text: formatAutomationGraph(graph) }],
					};
				}
				const page = await client.listAutomations(input.projectId, {
					status: input.status,
					cursor: input.cursor,
					pageSize: input.pageSize,
				});
				const automations = page.items;
				if (automations.length === 0) {
					return {
						content: [
							{ type: "text", text: "No automations found in this project." },
						],
					};
				}
				return {
					content: [
						{
							type: "text",
							text: `${automations.map(formatAutomation).join("\n\n")}${moreNotice(page, "get_automation")}`,
						},
					],
				};
			}

			case "create_automation": {
				const input = CreateAutomationSchema.parse(args);
				const automation = await client.createAutomation(input.projectId, {
					name: input.name,
					description: input.description,
				});

				const { refToId, failures: nodeFailures } = await applyNodeSet(
					client,
					input.projectId,
					automation.id,
					input.nodes,
				);
				const edgeFailures = await applyEdgeAdds(
					client,
					input.projectId,
					automation.id,
					input.edges,
					{ refToId },
				);

				const allFailures = [...nodeFailures, ...edgeFailures];
				let activated = false;
				if (input.activate && allFailures.length === 0) {
					await client.activateAutomation(input.projectId, automation.id);
					activated = true;
				}

				const graph = await client.getAutomation(
					input.projectId,
					automation.id,
				);
				const lines = [formatAutomationGraph(graph)];
				if (activated) lines.push("\nActivated.");
				if (allFailures.length > 0) {
					lines.push(
						`\nSome items failed:\n${allFailures.map((f) => `- ${f}`).join("\n")}`,
					);
				}
				return { content: [{ type: "text", text: lines.join("\n") }] };
			}

			case "update_automation": {
				const input = UpdateAutomationSchema.parse(args);

				if (
					input.name !== undefined ||
					input.description !== undefined ||
					(input.status !== undefined && input.status === "draft")
				) {
					await client.updateAutomation(input.projectId, input.automationId, {
						name: input.name,
						description: input.description,
					});
				}
				if (input.status === "draft") {
					await client.revertAutomationToDraft(
						input.projectId,
						input.automationId,
					);
				}

				const { refToId, failures: nodeSetFailures } = await applyNodeSet(
					client,
					input.projectId,
					input.automationId,
					input.nodes?.set,
				);
				const nodeRemoveFailures = await applyNodeRemovals(
					client,
					input.projectId,
					input.automationId,
					input.nodes?.remove,
				);
				const edgeAddFailures = await applyEdgeAdds(
					client,
					input.projectId,
					input.automationId,
					input.edges?.add,
					{ refToId },
				);
				const edgeRemoveFailures = await applyEdgeRemovals(
					client,
					input.projectId,
					input.automationId,
					input.edges?.remove,
				);

				if (input.status === "active") {
					await client.activateAutomation(input.projectId, input.automationId);
				} else if (input.status === "archived") {
					await client.archiveAutomation(input.projectId, input.automationId);
				}

				const allFailures = [
					...nodeSetFailures,
					...nodeRemoveFailures,
					...edgeAddFailures,
					...edgeRemoveFailures,
				];

				const graph = await client.getAutomation(
					input.projectId,
					input.automationId,
				);
				const lines = [formatAutomationGraph(graph)];
				if (allFailures.length > 0) {
					lines.push(
						`\nSome items failed:\n${allFailures.map((f) => `- ${f}`).join("\n")}`,
					);
				}
				return { content: [{ type: "text", text: lines.join("\n") }] };
			}

			case "delete_automation": {
				const input = DeleteAutomationSchema.parse(args);
				await client.deleteAutomation(input.projectId, input.automationId);
				return {
					content: [
						{ type: "text", text: `Automation ${input.automationId} deleted.` },
					],
				};
			}

			case "list_plugin_node_types": {
				const input = ListPluginNodeTypesSchema.parse(args);
				const types = await client.listPluginNodeTypes(input.projectId);
				return {
					content: [
						{
							type: "text",
							text: formatPluginNodeTypes(
								types.triggers,
								types.conditions,
								types.actions,
							),
						},
					],
				};
			}

			case "list_docauto_forms": {
				const input = ListDocautoFormsSchema.parse(args);
				const forms = await client.listDocautoForms(input.projectId);
				return {
					content: [{ type: "text", text: formatDocautoForms(forms) }],
				};
			}

			default:
				return {
					content: [{ type: "text", text: `Unknown automation tool: ${name}` }],
					isError: true,
				};
		}
	} catch (err) {
		return {
			content: [{ type: "text", text: formatToolError(err) }],
			isError: true,
		};
	}
}
