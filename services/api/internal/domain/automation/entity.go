// Package automationdom defines the unified automation-graph aggregate and
// its domain contracts.
//
// An Automation is a project-scoped, active/inactive graph of typed
// steps — Trigger, Condition, Action — connected by directed edges. Unlike
// the workflow feature it replaces, a node no longer wraps a task: a Trigger
// node matches ANY task satisfying its type+config against an incoming
// event, a Condition node branches on a single field comparison evaluated
// against that event's task, and an Action node mutates it.
//
// Every automation whose trigger matches an event runs independently (no
// cross-automation priority); competing outcomes for the same decision are
// expressed as a single Condition node's branches, evaluated in order,
// first-true-wins, with an optional "else" fallback.
//
// "Done" (used by the predecessor_done trigger) is not tracked by this
// package at all — it means task_statuses.category = 'done', a concept that
// already exists independent of automation.
package automationdom

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	sprintdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/sprint"
)

// Status is the lifecycle state of an Automation.
type Status string

const (
	// StatusActive means the engine evaluates this automation on every
	// relevant task event. The graph can still be edited while active; the
	// engine reads it fresh per event, so an edit takes effect on the next
	// event rather than requiring a deactivate/reactivate round-trip.
	StatusActive Status = "active"
	// StatusInactive means the engine ignores this automation — the initial
	// state for a newly created automation, and where Deactivate returns it
	// to. The graph remains fully editable while inactive.
	StatusInactive Status = "inactive"
)

// ValidStatuses is the set of allowed automation status values.
var ValidStatuses = map[Status]bool{
	StatusActive:   true,
	StatusInactive: true,
}

// Kind discriminates the three node kinds a graph can contain.
type Kind string

// The three node kinds.
const (
	KindTrigger   Kind = "trigger"
	KindCondition Kind = "condition"
	KindAction    Kind = "action"
)

// ValidKinds is the set of allowed node kind values.
var ValidKinds = map[Kind]bool{
	KindTrigger:   true,
	KindCondition: true,
	KindAction:    true,
}

// TriggerType enumerates the built-in Trigger node types. A plugin may
// contribute additional, reverse-DNS-namespaced trigger types not listed
// here — see the plugin automation bridge.
type TriggerType string

// Built-in trigger types.
const (
	TriggerStatusChanged   TriggerType = "status_changed"
	TriggerTaskCreated     TriggerType = "task_created"
	TriggerAssigneeChanged TriggerType = "assignee_changed"
	TriggerPriorityChanged TriggerType = "priority_changed"
	TriggerTagAdded        TriggerType = "tag_added"
	// TriggerFieldChanged fires when the field named by TriggerConfig.Field
	// (sprint, due date, start date, title, story points, reporter, task
	// type, parent, or a custom field) is updated on a task.
	TriggerFieldChanged TriggerType = "field_changed"
	// TriggerCommentAdded fires when a person (not an automation) comments
	// on a task. TriggerLinkAdded and TriggerAttachmentAdded fire when a
	// link / attachment is added to one.
	TriggerCommentAdded    TriggerType = "comment_added"
	TriggerLinkAdded       TriggerType = "link_added"
	TriggerAttachmentAdded TriggerType = "attachment_added"
	// TriggerChildChanged fires on a PARENT task when one of its subtasks is
	// created or moves to another status (narrowed by TriggerConfig.StatusID
	// to "moved into this status"). The walk's task is the parent, so
	// "close the parent once all children are done" is condition(children
	// all done) → update_task(self).
	TriggerChildChanged   TriggerType = "child_changed"
	TriggerDueDateReached TriggerType = "due_date_reached"
	// TriggerPredecessorDone subsumes the old workflow canvas's dependency
	// edges: it fires when ALL of its WatchedTaskIDs are (re-checked fresh,
	// statelessly, every time — see TriggerConfig) currently in a status
	// whose category is "done".
	TriggerPredecessorDone TriggerType = "predecessor_done"
	// TriggerCron fires on a recurring schedule — either the user-facing
	// TriggerConfig.Schedule or, for nodes saved before it existed, the
	// legacy TriggerConfig.CronExpression — rather than reacting to a task
	// event. Like TriggerPredecessorDone, it has no natural task of its own,
	// so it always carries a fixed TargetTaskID — the task the graph runs
	// against on every fire.
	TriggerCron TriggerType = "cron"
	// TriggerAPITrigger fires when an external caller POSTs to this node's
	// webhook endpoint with a valid secret token (see WebhookToken). Like
	// TriggerCron, it always carries a fixed TargetTaskID.
	TriggerAPITrigger TriggerType = "api_trigger"

	// The four sprint triggers below start a walk with a Sprint in context
	// instead of a Task (see the worker's executeRunForSprint) — fired from
	// StreamSprintActivities, not the task-activity stream. TriggerConfig's
	// SprintID optionally narrows to one sprint, the same pattern
	// TriggerStatusChanged's StatusID uses to narrow to one status.
	TriggerSprintCreated TriggerType = "sprint_created"
	// TriggerSprintStarted fires on a sprint's transition into Active
	// status — the only status transition sprintsvc.Service distinguishes
	// today (see UpdateSprint's wasActive diff).
	TriggerSprintStarted   TriggerType = "sprint_started"
	TriggerSprintCompleted TriggerType = "sprint_completed"
	TriggerSprintDeleted   TriggerType = "sprint_deleted"

	// TriggerMailNewMessage starts a walk with a mail request in context instead
	// of a Task (see the worker's executeRunForMail), fired from
	// StreamMailActivities rather than the task-activity stream. TriggerConfig's
	// MailboxID optionally narrows it to one connected address, the same shape
	// SprintID gives the sprint triggers. A letter is the event: a request can
	// receive many letters, and each of them is someone waiting.
	TriggerMailNewMessage TriggerType = "mail_new_message"
)

// ValidBuiltinTriggerTypes is the set of built-in trigger type values.
var ValidBuiltinTriggerTypes = map[TriggerType]bool{
	TriggerStatusChanged:   true,
	TriggerTaskCreated:     true,
	TriggerAssigneeChanged: true,
	TriggerPriorityChanged: true,
	TriggerTagAdded:        true,
	TriggerFieldChanged:    true,
	TriggerCommentAdded:    true,
	TriggerLinkAdded:       true,
	TriggerAttachmentAdded: true,
	TriggerChildChanged:    true,
	TriggerDueDateReached:  true,
	TriggerPredecessorDone: true,
	TriggerCron:            true,
	TriggerAPITrigger:      true,
	TriggerSprintCreated:   true,
	TriggerSprintStarted:   true,
	TriggerSprintCompleted: true,
	TriggerSprintDeleted:   true,
	TriggerMailNewMessage:  true,
}

// ConditionNodeType is the sole built-in "type" value for a deterministic,
// field-comparison kind=condition node (there is only one shape — an
// N-branch switch — unlike triggers and actions, which have several
// distinct types). JevConditionNodeType below is the other built-in
// condition type: it routes on a typed answer from Jev (the AI decision API,
// see internal/platform/jev) instead of a hand-written field/operator/value
// comparison.
const ConditionNodeType = "condition"

// JevConditionNodeType is the built-in Jev-backed condition node type. Its
// JevConditionConfig.AnswerType picks which Jev question primitive it asks.
// Any condition Type that is neither ConditionNodeType nor this is assumed
// to be a plugin-contributed condition (see validateEdgeHandle and
// walkCondition's dispatch order).
const JevConditionNodeType = "jev_condition"

// JevAnswerChoice/JevAnswerScore/JevAnswerNoul are the allowed values of
// JevConditionConfig.AnswerType, one per Jev question primitive:
//   - choice: pick one of several labeled options; one edge handle per
//     option key
//   - score: rate along an ordered scale; one edge handle per level index
//     ("0".."len(Levels)-1", matching jev.Answer.Legend's keys)
//   - noul: a yes/no statement; PluginConditionTrueHandle when true, reusing
//     the plugin-condition boolean-gate handle so it needs no new frontend
//     branch rendering (see ConditionBranchRows)
//
// All three also route to ElseHandle when confidence is below the node's
// threshold or the Jev call fails.
const (
	JevAnswerChoice = "choice"
	JevAnswerScore  = "score"
	JevAnswerNoul   = "noul"
)

// DefaultJevConfidenceThreshold/DefaultJevNoulThreshold are the confidence/
// noul gates a Jev condition node uses when its config doesn't set one
// explicitly — see JevConditionConfig.EffectiveConfidenceThreshold and
// EffectiveTrueThreshold. Matches the docs' own
// confidence-gated-routing starting point
// (https://docs.typesafe.ai/patterns/confidence-routing).
const (
	DefaultJevConfidenceThreshold = 0.6
	DefaultJevNoulThreshold       = 0.5
)

// ActionType enumerates the built-in Action node types. A plugin may
// contribute additional, reverse-DNS-namespaced action types not listed
// here — see the plugin automation bridge.
type ActionType string

// Built-in action types.
const (
	// ActionUpdateTask sets one or more task fields at once (ActionConfig's
	// Update) — replaces the old one-node-per-field actions (assign,
	// set_status, set_priority, add_tag, set_custom_field), each of which
	// could only ever touch a single field per node.
	ActionUpdateTask     ActionType = "update_task"
	ActionTriggerAIAgent ActionType = "trigger_ai_agent"
	// ActionCallAPI makes an outbound HTTP request (ActionConfig's
	// Method/URL/Headers/Body) when the graph walk reaches it. Unlike every
	// other built-in action, it doesn't mutate the task, so it has no
	// "already applied" idempotency check — it always executes when visited.
	ActionCallAPI ActionType = "call_api"
	// ActionWait pauses the graph walk for ActionConfig.WaitMinutes before
	// continuing to its outgoing edges — no task involved, just a clock.
	// Mirrors trigger_ai_agent's pause-the-walk shape (see the worker's
	// PendingDelay/walkWait/WaitScheduler) rather than call_api's
	// run-to-completion one.
	ActionWait ActionType = "wait"
	// ActionUpdateSprint and ActionCompleteSprint resolve their target
	// sprint from the walk's own context (w.sprint if Sprint-triggered, else
	// task.SprintID if Task-triggered — see the worker's resolveSprint), not
	// from a Target the way task actions do. ActionCompleteSprint is its own
	// action rather than folded into ActionUpdateSprint's generic field-set,
	// since completing has the extra bulk-task-move side effect
	// sprintsvc.CompleteSprint provides (ActionConfig.MoveToSprintID) that a
	// plain status-field update wouldn't get.
	ActionUpdateSprint ActionType = "update_sprint"
	// ActionCreateTask creates a new task as a child of the resolved target
	// task (the walk's task by default). ActionConfig.Create carries its
	// fields; Title supports {{variable}} templates such as {{task.title}}.
	ActionCreateTask ActionType = "create_task"
	// ActionAddComment posts an automation-authored comment on the target
	// task. ActionNotify sends an in-app notification to members.
	// ActionLinkTask links the target task to another one.
	ActionAddComment     ActionType = "add_comment"
	ActionNotify         ActionType = "notify"
	ActionLinkTask       ActionType = "link_task"
	ActionCompleteSprint ActionType = "complete_sprint"
	// ActionDocautoParseScan reads the newest scan attached to the target
	// task, runs OCR (classic engine, falling back to a vision model),
	// extracts the form's fields and validates them. The result is stored as
	// a docauto document; blocking issues put it up for review.
	ActionDocautoParseScan ActionType = "docauto_parse_scan"
	// ActionDocautoFillForm fills the form's template (docx/xlsx) or builds
	// the JSON document from the approved values and attaches the result to
	// the task. It refuses to fill while blocking issues remain unapproved.
	ActionDocautoFillForm ActionType = "docauto_fill_form"
	// ActionDocautoVerifyDocument is the escalation check: it compares the
	// filled document with the values the form holds and with the scan the
	// document was parsed from, and attaches a протокол разногласий when a
	// value disagrees. The document goes to "disputed" instead of "failed" —
	// the file exists, a human has to settle what it says.
	ActionDocautoVerifyDocument ActionType = "docauto_verify_document"
	// ActionDriveFolderFiles reads a cloud-drive folder — a public link, a
	// project connector or the member's own account — and attaches the files
	// it finds to the target task, one run step per file's ledger entry. The
	// per-node ledger makes "only what is new" the default: the first run
	// records the folder's existing files as skipped unless the node asks for
	// a backfill.
	ActionDriveFolderFiles ActionType = "drive_folder_files"
	// ActionDocautoSendDocument hands a document on to another system: the
	// filled file itself or the document as JSON (values, issues and the last
	// check's disagreements). It reuses call_api's outbound shape — templated
	// url/headers/body — but the payload comes from the task's document rather
	// than from the config, and a file is sent as the raw request body or as a
	// multipart part. A non-2xx answer fails the step with the response body,
	// exactly like call_api.
	ActionDocautoSendDocument ActionType = "docauto_send_document"
	// ActionWaitMailReply pauses the graph walk until the customer answers the
	// request it is working on, or until the node's own deadline passes. It is
	// the mail counterpart to wait: the walk stops here and takes one of the
	// node's two handles (MailWaitHandleReplied / MailWaitHandleTimeout), so a
	// graph can chase a silent requester and file a stale one. Pausing is the
	// worker's PendingMailWait/walkWaitMailReply, resumed by an arriving letter
	// or by WaitScheduler once ResumeAt passes.
	ActionWaitMailReply ActionType = "mail_wait_reply"
	// ActionSendMail mails a letter through one of the project's mailboxes. It
	// is the block that turns an automation's output into something a customer
	// reads: an acknowledgement on arrival, a reminder after a pause timed out,
	// a reply carrying a task's status. Every field accepts a template, and the
	// letter answers the request the walk is working on unless the node names
	// another one — so leaving To empty is the normal case, because the request
	// already knows who to write to. One run visits the node once per run, and
	// the run's own id is the send's idempotency key, so a stream replayed after
	// a restart cannot mail the customer twice.
	ActionSendMail ActionType = "mail_send"
)

// ValidBuiltinActionTypes is the set of built-in action type values.
var ValidBuiltinActionTypes = map[ActionType]bool{
	ActionUpdateTask:            true,
	ActionCreateTask:            true,
	ActionAddComment:            true,
	ActionNotify:                true,
	ActionLinkTask:              true,
	ActionTriggerAIAgent:        true,
	ActionCallAPI:               true,
	ActionWait:                  true,
	ActionUpdateSprint:          true,
	ActionCompleteSprint:        true,
	ActionDocautoParseScan:      true,
	ActionDocautoFillForm:       true,
	ActionDocautoVerifyDocument: true,
	ActionDocautoSendDocument:   true,
	ActionDriveFolderFiles:      true,
	ActionWaitMailReply:         true,
	ActionSendMail:              true,
}

// NodeRequiresTask reports whether a node needs a task in context to
// execute, judged from its kind and type alone. It is the coarse form kept
// for callers that have no node/config at hand (and for tests); the
// authoritative, config-aware check is NodeRunnableWithoutTask.
//
// true for every condition node (built-in or plugin — a built-in condition
// may still be runnable without a task when every branch leaf is
// event-/document-scoped, which only NodeRunnableWithoutTask can see) and
// every built-in action except call_api, trigger_ai_agent, wait,
// update_sprint, complete_sprint, mail_send and mail_wait_reply. call_api
// operates on static config with no task involved;
// trigger_ai_agent starts an agent conversation either way, task bound (see
// the worker's applyTriggerAIAgentOnTask and agentsvc.TriggerTaskAssigned)
// or, with no task, as a standalone message (see applyDirectAgentMessage and
// agentsvc.TriggerDirectMessage) — so it works either way, and neither path
// touches the task's assignee. wait just pauses the walk for a duration, no
// task touched either. update_sprint/complete_sprint resolve their own sprint
// from context (see ActionUpdateSprint's doc comment) rather than strictly
// requiring a task — they can run from a Sprint-triggered walk with no task
// at all. create_task and notify are config-dependent and conservatively
// require a task here; NodeRunnableWithoutTask knows when they don't. A
// plugin-contributed action is conservatively treated as requiring a task,
// since there's no manifest flag today declaring otherwise.
//
// This (together with NodeRunnableWithoutTask) is the single source of truth
// for two enforcement points that must agree: the service layer rejects an
// edge/node-update that would let a trigger with no target task (see
// TriggerConfig.TargetTaskID) reach a node it cannot run without one, and the
// worker's graph walk defensively refuses to visit such a node with a nil
// task rather than panic. Neither enforcement point currently walks from a
// Sprint trigger at all (validateTaskReachability only ever starts its BFS
// from predecessor_done/cron/api_trigger), so this function's KindCondition
// case staying unconditionally true doesn't block a legitimate Sprint-trigger
// → sprint-field-condition edge at creation time — only the worker's own
// runtime check needs the extra nil-task tolerance.
func NodeRequiresTask(kind Kind, nodeType string) bool {
	switch kind {
	case KindCondition:
		return true
	case KindAction:
		switch ActionType(nodeType) {
		case ActionCallAPI, ActionTriggerAIAgent, ActionWait, ActionUpdateSprint, ActionCompleteSprint, ActionWaitMailReply, ActionSendMail:
			return false
		default:
			return true
		}
	default:
		return false
	}
}

// NodeRunnableWithoutTask reports whether node can execute in a walk with no
// task bound — a run started by a trigger whose TriggerConfig.TargetTaskID is
// nil (predecessor_done, cron, api_trigger, or a taskless plugin trigger).
// It is the config-aware counterpart of NodeRequiresTask: a node that passes
// has no task to dereference, while one that fails needs the walk anchored to
// a task.
//
//   - The built-in condition is taskless only when at least one branch is
//     declared and every branch's leaf is event-scoped (FieldEvent) or
//     document-scoped (IsDocautoField) — the two field groups evaluateLeaf
//     already resolves without a task. A task-, sprint-, target- or
//     child_count leaf, a Jev condition and a plugin condition still need a
//     task.
//   - call_api, trigger_ai_agent, wait, update_sprint, complete_sprint,
//     mail_send and mail_wait_reply need no task.
//   - create_task is taskless when it does not retarget itself (Target) and
//     neither links to nor reads dynamic values from a task/parent that does
//     not exist in a taskless walk. A cross-project destination
//     (cfg.Create.ProjectID, or the automation's own project when unset)
//     still files the new task at the top level.
//   - notify is taskless only when its recipients are all explicit
//     MemberIDs; role recipients (assignees/reporter/parent_assignees) and a
//     retarget are read off a task and need one.
//   - Every other action (update_task, add_comment, link_task, the docauto
//     blocks, drive_folder_files and plugin actions) needs a task.
//
// The service layer's validateTaskReachability and the worker's walker.walk
// guard both use this function so save-time and run-time agree.
func NodeRunnableWithoutTask(node *Node) bool {
	if node == nil {
		return true
	}
	switch node.Kind {
	case KindCondition:
		if node.Type != ConditionNodeType {
			return false
		}
		return conditionIsTaskless(node.Config)
	case KindAction:
		return actionRunnableWithoutTask(ActionType(node.Type), node.Config)
	default:
		return true
	}
}

// conditionIsTaskless reports whether a built-in condition's config declares
// branches whose leaves all evaluate without a task (event_field or a
// docauto_* field). No branches at all is not considered taskless: an empty
// condition still has to be evaluated in a walk, and the reachability check
// has always treated a config-less condition as needing its trigger anchored.
func conditionIsTaskless(raw json.RawMessage) bool {
	var cfg ConditionConfig
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return false
		}
	}
	if len(cfg.Branches) == 0 {
		return false
	}
	for _, b := range cfg.Branches {
		if b.Tree == nil {
			continue
		}
		if !IsEventField(b.Tree.Field) && !IsDocautoField(b.Tree.Field) {
			return false
		}
	}
	return true
}

// actionRunnableWithoutTask is NodeRunnableWithoutTask's action half.
func actionRunnableWithoutTask(t ActionType, raw json.RawMessage) bool {
	switch t {
	case ActionCallAPI, ActionTriggerAIAgent, ActionWait, ActionUpdateSprint, ActionCompleteSprint, ActionWaitMailReply, ActionSendMail:
		return true
	case ActionCreateTask, ActionNotify:
	default:
		return false
	}
	var cfg ActionConfig
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return false
		}
	}
	if cfg.Target != nil && cfg.Target.Kind != "" && cfg.Target.Kind != TaskTargetSelf {
		return false
	}
	if t == ActionCreateTask {
		if cfg.Create == nil {
			return true
		}
		if cfg.Create.Link != "" {
			return false
		}
		for _, dv := range cfg.Create.Dynamic {
			if dv.Source == DynamicSourceTask || dv.Source == DynamicSourceParent {
				return false
			}
		}
		return true
	}
	if cfg.Notify == nil {
		return true
	}
	return len(cfg.Notify.Recipients) == 0
}

// Automation is the aggregate root: a named automation graph within a project.
type Automation struct {
	ID          uuid.UUID
	ProjectID   uuid.UUID
	Name        string
	Description string
	Status      Status
	CreatedBy   *uuid.UUID
	CreatedAt   time.Time
	UpdatedAt   time.Time
	DeletedAt   *time.Time
}

// Node is one Trigger/Condition/Action step in an automation's graph. Config
// is stored as raw JSON so each Kind/Type can carry its own shape — see
// TriggerConfig, ConditionConfig, ActionConfig — without a wide, mostly-null
// column set.
type Node struct {
	ID           uuid.UUID
	AutomationID uuid.UUID
	Kind         Kind
	Type         string
	Config       json.RawMessage
	PosX         float64
	PosY         float64
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// ElseHandle is the reserved branch handle a Condition node's fallback edge
// uses when none of its branches match.
const ElseHandle = "else"

// PluginConditionTrueHandle is the source handle a plugin-contributed
// condition node's "matched" edge uses. Unlike the built-in Condition node
// (an N-branch switch backed by ConditionConfig.Branches), a plugin
// condition is a simple boolean gate — EvaluateCondition returns
// Matched: true/false — so it only ever needs this one handle plus the
// shared ElseHandle fallback. Used by both the worker (walkPluginCondition
// in automation_consumer.go) and edge-handle validation (validateEdgeHandle
// in automation_service.go), which must agree on the same string.
const PluginConditionTrueHandle = "true"

// A mail_wait_reply node ends in one of two ways, and the graph says what each
// of them means by drawing an edge from the matching handle. Without the split,
// every graph that waits would have to send its own reminder through a condition
// on some field nobody can read from the canvas.
const (
	// MailWaitHandleReplied is followed when a letter from outside arrived in the
	// request the node is waiting on.
	MailWaitHandleReplied = "replied"
	// MailWaitHandleTimeout is followed when the node's deadline passed with no
	// answer. A paused run never simply expires otherwise.
	MailWaitHandleTimeout = "timeout"
)

// Edge is a directed link between two nodes in the same automation.
// SourceHandle is nil for Trigger/Action sources (a single outgoing path)
// and a branch handle (or ElseHandle) for a Condition source.
type Edge struct {
	ID           uuid.UUID
	AutomationID uuid.UUID
	SourceNodeID uuid.UUID
	SourceHandle *string
	TargetNodeID uuid.UUID
	CreatedAt    time.Time
}

// Graph bundles an automation with its full node/edge set, as returned by
// the single-fetch "get automation" read used to hydrate the canvas builder.
type Graph struct {
	Automation *Automation
	Nodes      []*Node
	Edges      []*Edge
}

// RunStatus is the lifecycle state of one graph execution.
type RunStatus string

// The three run lifecycle states.
const (
	RunStatusRunning   RunStatus = "running"
	RunStatusCompleted RunStatus = "completed"
	RunStatusFailed    RunStatus = "failed"
)

// Run is one execution of an automation's graph, started by a matched
// trigger node against one task. TaskID is nil when the trigger that
// started it has no target task configured (cron/api_trigger/
// predecessor_done with TargetTaskID unset) — only possible when the whole
// walk stays within call_api actions, the one node type that doesn't touch
// a task.
type Run struct {
	ID            uuid.UUID
	AutomationID  uuid.UUID
	TriggerNodeID uuid.UUID
	TaskID        *uuid.UUID
	Status        RunStatus
	StartedAt     time.Time
	FinishedAt    *time.Time
	// ExternalKey is the business key an external activation claimed for this
	// run (see TriggerConfig.IdempotencyField and the request's
	// Idempotency-Key header). Nil for every run started by any other trigger,
	// and for an api_trigger call that sent no key. While
	// ExternalKeyExpiresAt is in the future, a repeat of the same key on the
	// same node returns this run instead of starting another one.
	ExternalKey *string
	// ExternalKeyExpiresAt bounds that window.
	ExternalKeyExpiresAt *time.Time
}

// RunStepStatus is the outcome of a single node visited during a Run.
type RunStepStatus string

// The three outcomes a visited node's run step can record.
const (
	RunStepCompleted RunStepStatus = "completed"
	RunStepFailed    RunStepStatus = "failed"
	RunStepSkipped   RunStepStatus = "skipped"
)

// RunStep is one node actually visited within a Run — the per-node execution
// trace the prior workflow/rule engines lacked.
type RunStep struct {
	ID             uuid.UUID
	RunID          uuid.UUID
	NodeID         uuid.UUID
	Status         RunStepStatus
	InputSnapshot  json.RawMessage
	OutputSnapshot json.RawMessage
	Error          string
	ExecutedAt     time.Time
}

// Input types an external activation can declare for one of its fields, and
// the size/count caps that keep an unauthenticated caller from inflating a run
// row or a paused walk's stored context. The per-value cap is the worker's own
// maxEventVarBytes (see eventVarsFromPayload), so the two stay one budget.
const (
	InputTypeString = "string"
	InputTypeNumber = "number"
	InputTypeBool   = "bool"

	// MaxInputFields caps how many fields one api_trigger node can declare.
	MaxInputFields = 30
	// MaxEventBodyBytes caps the request body an external activation reads.
	// A form/order payload is a few kilobytes; anything larger is refused
	// before it is buffered.
	MaxEventBodyBytes = 1 << 20
	// MaxRawEventVarBytes caps {{event.raw}} — the body stored verbatim so a
	// block can forward what the author did not declare. Kept well under the
	// body cap because it travels into every paused run's WalkContext.
	MaxRawEventVarBytes = 16 << 10
	// MaxEventVarValueBytes caps one {{event.*}} value, so a long text field
	// cannot bloat a paused run's stored context. The worker truncates plugin
	// event values to the same length (see worker.maxEventVarBytes), which
	// keeps declared and plugin-sourced fields under one budget.
	MaxEventVarValueBytes = 4000
	// RawEventVarKey is the {{event.*}} name carrying the whole request body.
	RawEventVarKey = "raw"
	// DefaultIdempotencyWindowHours is how long an external key blocks a
	// second run for the same node — long enough to swallow an integrator's
	// retry storm, short enough that a legitimately repeated case can re-run
	// the next day without an operator clearing anything.
	DefaultIdempotencyWindowHours = 24
)

// ValidInputTypes is the set of TriggerInputField.Type values.
var ValidInputTypes = map[string]bool{
	InputTypeString: true,
	InputTypeNumber: true,
	InputTypeBool:   true,
}

// TriggerInputField declares one field an external activation accepts. The
// declaration is a contract for the caller, not a filter: a required field
// that is missing or a value of the wrong shape is refused with
// ErrInputInvalid before any run exists, while fields nobody declared still
// arrive as {{event.*}} when they are scalars and inside {{event.raw}} always.
type TriggerInputField struct {
	// Key is the field name in the JSON body and the {{event.<Key>}} variable.
	Key string `json:"key"`
	// Type is one of ValidInputTypes; empty means string.
	Type string `json:"type,omitempty"`
	// Required makes a missing or empty value a refusal rather than an
	// unsubstituted placeholder downstream.
	Required bool `json:"required,omitempty"`
	// Enum, when set, restricts the value to these options (string fields
	// only — the builder offers it for those).
	Enum []string `json:"enum,omitempty"`
	// Label is the human-readable name shown in the builder and the run
	// dialog. Purely cosmetic.
	Label string `json:"label,omitempty"`
	// Description tells the integrator what the field is for. Cosmetic in the
	// builder, surfaced in the generated request example.
	Description string `json:"description,omitempty"`
}

// EffectiveType returns Type, defaulting to InputTypeString when unset.
func (f TriggerInputField) EffectiveType() string {
	if f.Type == "" {
		return InputTypeString
	}
	return f.Type
}

// TriggerConfig carries every trigger-type-specific field. Only the fields
// relevant to a node's Type are set; the rest stay zero. Marshaled into
// Node.Config for kind=trigger nodes.
type TriggerConfig struct {
	// StatusID narrows TriggerStatusChanged to firing only when the task's
	// new status is this one. Nil means "any status change."
	StatusID *uuid.UUID `json:"status_id,omitempty"`
	// Tag narrows TriggerTagAdded to firing only when this specific tag is
	// the one that was added.
	Tag string `json:"tag,omitempty"`
	// DueDateOffsetMinutes configures TriggerDueDateReached: fire this many
	// minutes relative to the task's due date (0 = at the due date itself,
	// negative = that many minutes before, positive = after).
	DueDateOffsetMinutes *int `json:"due_date_offset_minutes,omitempty"`
	// WatchedTaskIDs configures TriggerPredecessorDone: the set of tasks
	// that must ALL currently be in a status with category "done" for this
	// trigger to fire. Re-checked fresh (not tracked as in-progress state)
	// every time a candidate event arrives for any one of them.
	WatchedTaskIDs []uuid.UUID `json:"watched_task_ids,omitempty"`
	// TargetTaskID configures TriggerPredecessorDone: the task the graph
	// walk runs against once every WatchedTaskIDs entry is done — mirrors
	// the old workflow canvas's "downstream node," a distinct task from its
	// predecessors, re-evaluated using its OWN current state rather than
	// any predecessor's.
	//
	// Also configures TriggerCron and TriggerAPITrigger: both fire on a
	// basis unrelated to any specific task event (a schedule, an external
	// POST), so — like TriggerPredecessorDone — they normally need an
	// explicit fixed task for the graph to run against.
	//
	// Optional: left nil, the trigger fires with no task at all. Only nodes
	// NodeRunnableWithoutTask accepts can run in that walk: call_api,
	// trigger_ai_agent, wait, update_sprint, complete_sprint, mail_send,
	// mail_wait_reply, create_task (without a link or task/parent dynamic
	// source), notify (explicit member_ids only), and a built-in condition
	// whose every leaf is event- or document-scoped. Anything else needs the
	// trigger anchored — enforced at edge-creation/node-update/activate time,
	// not just here.
	TargetTaskID *uuid.UUID `json:"target_task_id,omitempty"`
	// CronExpression configures TriggerCron in its legacy form: a standard
	// 5-field cron expression (minute hour day-of-month month day-of-week),
	// parsed via robfig/cron's ParseStandard and evaluated in UTC. A node that
	// carries Schedule instead (the builder UI's normal shape) must leave this
	// empty — the two are mutually exclusive sources of the same schedule.
	CronExpression string `json:"cron_expression,omitempty"`
	// Schedule configures TriggerCron in its user-facing form: weekdays, a
	// daily window, a fixed step inside it and the timezone all of that is
	// read in. It exists because "every 45 minutes from 09:00 to 19:00" is not
	// expressible as a 5-field cron at all (see CronSchedule). Mutually
	// exclusive with CronExpression.
	Schedule *CronSchedule `json:"schedule,omitempty"`
	// Field configures TriggerFieldChanged: one of ValidChangedFields. A
	// "custom_fields" change fires for any custom field (the recorded change
	// does not say which one was edited).
	Field string `json:"field,omitempty"`
	// SprintID narrows any of the four TriggerSprint* types to firing only
	// for this one sprint. Nil means "any sprint in the project" — the same
	// optional-narrowing shape as StatusID above.
	SprintID *uuid.UUID `json:"sprint_id,omitempty"`
	// MailboxID narrows TriggerMailNewMessage to firing only for letters of this
	// one connected address. Nil means "any mailbox of the project", which is what
	// a team running several addresses under one triage rule wants.
	MailboxID *uuid.UUID `json:"mailbox_id,omitempty"`
	// InputFields configures TriggerAPITrigger: the fields the external
	// caller is expected to send, validated at the entry point and published
	// as {{event.<key>}} for the walk's blocks and condition leaves. Empty
	// means the node accepts any JSON object body (or none at all), which is
	// exactly how every api_trigger node saved before this field existed
	// behaves.
	InputFields []TriggerInputField `json:"input_fields,omitempty"`
	// IdempotencyField configures TriggerAPITrigger: the key of one declared
	// InputFields entry whose value identifies the business case, so a
	// redelivered call (an integrator's retry, an at-least-once queue) reuses
	// the run it already started instead of creating a second one. Empty
	// means no deduplication. A request's Idempotency-Key header wins over
	// this field — see automationsvc.Service.startExternalRun.
	IdempotencyField string `json:"idempotency_field,omitempty"`
}

// ValidChangedFields is the set of task fields TriggerFieldChanged can watch.
// The values are the field names the task handler records in a task.updated
// activity's changes (not the condition-field names), because that is what
// the trigger matches against.
var ValidChangedFields = map[string]bool{
	"sprint":        true,
	"due_date":      true,
	"start_date":    true,
	"title":         true,
	"story_points":  true,
	"reporter":      true,
	"task_type":     true,
	"parent_task":   true,
	"description":   true,
	"custom_fields": true,
}

// TaskTargetKind selects which task a condition leaf or action operates on,
// relative to the walk's own bound task — "self" (nil/empty also means
// self), the default, matches every automation's behavior before this type
// existed. The rest resolve relative to that task.
type TaskTargetKind string

// Recognized TaskTargetKind values.
const (
	TaskTargetSelf     TaskTargetKind = "self"
	TaskTargetParent   TaskTargetKind = "parent"
	TaskTargetChildren TaskTargetKind = "children"
	// TaskTargetSiblings resolves to the walk task's parent's children,
	// excluding the walk task itself ("every OTHER subtask of my parent").
	// A task with no parent has no siblings. Use with a leaf's MatchMode
	// "all" for "all my siblings are done" checks; the walk's own task is
	// evaluated separately (self), since its status is what just changed.
	TaskTargetSiblings TaskTargetKind = "siblings"
	// TaskTargetBlocks and the three link kinds below it mirror task_link's
	// DisplayLinkType vocabulary exactly (see domain/task/entity.go's
	// TaskLink) — blocks and duplicates are directional (hence the
	// "is_x_by" inverse), relates_to is symmetric.
	TaskTargetBlocks         TaskTargetKind = "blocks"
	TaskTargetIsBlockedBy    TaskTargetKind = "is_blocked_by"
	TaskTargetRelatesTo      TaskTargetKind = "relates_to"
	TaskTargetDuplicates     TaskTargetKind = "duplicates"
	TaskTargetIsDuplicatedBy TaskTargetKind = "is_duplicated_by"
	// TaskTargetOther configures an explicit, otherwise-unrelated task,
	// chosen by ID — the same "pick a task" pattern as a trigger's
	// TargetTaskID.
	TaskTargetOther TaskTargetKind = "other"
)

// ValidTaskTargetKinds is the set of recognized TaskTargetKind values.
var ValidTaskTargetKinds = map[TaskTargetKind]bool{
	TaskTargetSelf:           true,
	TaskTargetParent:         true,
	TaskTargetChildren:       true,
	TaskTargetSiblings:       true,
	TaskTargetBlocks:         true,
	TaskTargetIsBlockedBy:    true,
	TaskTargetRelatesTo:      true,
	TaskTargetDuplicates:     true,
	TaskTargetIsDuplicatedBy: true,
	TaskTargetOther:          true,
}

// MultiValued reports whether Kind can resolve to more than one task —
// true for children and every link-based kind (a task can have several
// children, or block/relate to/duplicate several other tasks); false for
// self, parent (at most one), and other (a single explicit choice).
func (k TaskTargetKind) MultiValued() bool {
	switch k {
	case TaskTargetChildren, TaskTargetSiblings, TaskTargetBlocks, TaskTargetIsBlockedBy, TaskTargetRelatesTo, TaskTargetDuplicates, TaskTargetIsDuplicatedBy:
		return true
	default:
		return false
	}
}

// CrossProjectReachableActions is the set of action nodes whose target may name a
// task in another project, and therefore write there. This is the single source of
// truth for two enforcement points that must agree: the automation service refuses
// a node config that reaches outside without the allow-list's grant, and the worker
// refuses the same write again at run time, by which time a grant may have been
// revoked since the graph was activated.
//
// Only the blocks that write task content are listed: link_task's link joins two
// tasks of one project (the task service itself rejects a cross-project pair),
// notify resolves its receivers from this project's members, and trigger_ai_agent
// starts a conversation inside this project — none of them is a task write in the
// receiver. Conditions are absent by kind rather than by entry: a grant says work
// may be sent to another project, not that anything there may be read.
var CrossProjectReachableActions = map[ActionType]bool{
	ActionUpdateTask: true,
	ActionCreateTask: true,
	ActionAddComment: true,
}

// TaskTarget lets a condition leaf or action node retarget itself onto a
// task other than the walk's own bound task. Nil (or a zero-value Kind)
// means "self" — the walk's task, unchanged from before this existed.
type TaskTarget struct {
	Kind TaskTargetKind `json:"kind,omitempty"`
	// OtherTaskID configures Kind == TaskTargetOther: the explicit task to
	// operate on, unrelated to the walk's own task. Unused otherwise.
	OtherTaskID *uuid.UUID `json:"other_task_id,omitempty"`
}

// OutboundPolicy is the pair of settings every block that calls another system
// carries: how to recognize "this same call again", and whether to keep the
// answer. It is embedded in ActionConfig (call_api) and in DocautoSendAction so
// the two blocks cannot drift apart, and it is inlined into their JSON so the
// builder sees the same two fields under either block.
type OutboundPolicy struct {
	// IdempotencyKey declares what identifies the business case, as a
	// template: {{task.id}}, {{task.custom_field.order_no}},
	// {{event.delivery_id}}. The rendered value plus the node id is the
	// ledger's unique key, so a second run of the same graph over the same
	// order does not send the payment twice.
	//
	// Empty means "the run id", which keeps today's behavior: it still
	// suppresses a re-walk of the same run and still journals the call, but a
	// replayed trigger message starts a new run_id, so it would send again.
	// Any node whose call has a side effect outside Interstorm PRO should set a key.
	IdempotencyKey string `json:"idempotency_key,omitempty"`
	// SaveResponse keeps the callee's response body on the ledger row instead
	// of only its status code. Off by default: an answer from 1С or a МИС
	// carries personal data, so the copy is opt-in, kept for a short window,
	// and readable only through the connector permission.
	SaveResponse bool `json:"save_response,omitempty"`
}

// ActionConfig carries every action-type-specific field. Only the fields
// relevant to a node's Type are set. Marshaled into Node.Config for
// kind=action nodes.
type ActionConfig struct {
	// Message is trigger_ai_agent's free-text instruction for the agent.
	Message string `json:"message,omitempty"`
	// MemberID is trigger_ai_agent's target agent — who runs the agent
	// conversation, unrelated to Update.AssigneeIDs (which reassigns the
	// task itself when Type is ActionUpdateTask).
	MemberID *uuid.UUID `json:"member_id,omitempty"`
	// CodeInterpreter is trigger_ai_agent's sandbox switch: with it on, the
	// conversation the action starts is created in Code Interpreter mode
	// (see agentsvc.startConversationInSandbox), so the agent's answer can be
	// executed and verified with code. Off by default — a plain answer should
	// not pay for a sandbox, same default as the chat composer's pill. Only a
	// chat agent without a static default environment can escalate into one:
	// a non-chat agent fails the run with the agent service's
	// ErrCodeInterpreterRequiresChatAgent, and an agent with a static
	// default environment never runs in a sandbox, so the flag is inert there
	// (which is why the node config panel only offers the switch for the
	// former).
	CodeInterpreter bool `json:"code_interpreter,omitempty"`

	// Update carries every task-field change to apply when Type is
	// ActionUpdateTask — one node settable across any number of fields at
	// once (see TaskFieldUpdate), replacing the old one-node-per-field
	// actions (assign/set_status/set_priority/add_tag/set_custom_field).
	Update *TaskFieldUpdate `json:"update,omitempty"`

	// Create carries the new task's fields when Type is ActionCreateTask.
	Create *TaskCreate `json:"create,omitempty"`

	// Comment is add_comment's payload; Notify is notify's; Link is
	// link_task's.
	Comment *CommentAction `json:"comment,omitempty"`
	Notify  *NotifyAction  `json:"notify,omitempty"`
	Link    *LinkAction    `json:"link,omitempty"`

	// call_api: the outbound request to make when the walk reaches this node.
	//
	// A credential no longer belongs here. Headers/Body/URL are still stored
	// and returned verbatim to anyone with workflows:read (dto.AutomationNode
	// Response passes Config through as raw JSON, so masking on output cannot
	// work), which is why a secret is written as a reference —
	// httpsecret.RefPrefix plus a row id — and the worker substitutes the
	// plaintext only at request time, inside its own process.
	// OutboundPolicy adds this node's idempotency key and response-retention
	// choice, enforced through automation_api_calls (see api_call.go).
	OutboundPolicy
	Method  string            `json:"method,omitempty"`  // call_api: GET/POST/PUT/PATCH/DELETE
	URL     string            `json:"url,omitempty"`     // call_api
	Headers map[string]string `json:"headers,omitempty"` // call_api
	Body    string            `json:"body,omitempty"`    // call_api: sent verbatim

	// DocautoSend is docauto_send_document's payload: which document file to
	// send and where. Its URL/Headers/Body take secret: references exactly
	// like call_api's, and its own OutboundPolicy governs the send.
	DocautoSend *DocautoSendAction `json:"docauto_send,omitempty"`

	// Target retargets this action onto a task other than the walk's own
	// bound task (nil/self = today's behavior). Not supported by call_api,
	// which doesn't operate on a task at all. When Target.Kind.MultiValued()
	// resolves more than one task, the action fans out — applied once per
	// resolved task (see the worker's runAction).
	Target *TaskTarget `json:"target,omitempty"`

	// WaitMinutes is wait's pause duration — how long the graph walk stays
	// paused at this node (see the worker's PendingDelay/walkWait) before
	// continuing to its outgoing edges. Required, must be > 0 (validated at
	// strict/activate time by automationsvc).
	WaitMinutes *int `json:"wait_minutes,omitempty"`

	// SprintUpdate carries every sprint-field change to apply when Type is
	// ActionUpdateSprint — the sprint-scoped counterpart to Update, applied
	// to whichever sprint the walk resolves via the worker's resolveSprint.
	SprintUpdate *SprintFieldUpdate `json:"sprint_update,omitempty"`
	// MoveToSprintID is complete_sprint's optional destination for the
	// sprint's non-done tasks (nil = move to backlog) — mirrors
	// sprintdom.CompleteSprintInput.MoveToSprintID.
	MoveToSprintID *uuid.UUID `json:"move_to_sprint_id,omitempty"`

	// Docauto carries the docauto blocks' config: which form (and, for fill,
	// which parsed document) the block works on.
	Docauto *DocautoAction `json:"docauto,omitempty"`

	// Drive carries the drive_folder_files block's config: which folder,
	// with whose access, and how much of it one run takes.
	Drive *DriveAction `json:"drive,omitempty"`

	// Mail carries the mail blocks' config: which mailbox and request a pause
	// watches (see the worker's walkWaitMailReply), and later the letter
	// mail_send writes.
	Mail *MailAction `json:"mail,omitempty"`
}

// DriveAccess is the drive node's "Доступ" choice — one of the three ways a
// folder can be reached, exactly as the node panel offers them.
type DriveAccess struct {
	// Mode is "public" (a share link, no credential), "connection" (a
	// project or workspace connector) or "personal" (a member's own
	// account).
	Mode string `json:"mode"`
	// PublicKey is the share link of a published folder, used with
	// Mode "public". The service accepts both the link and a bare key.
	PublicKey string `json:"public_key,omitempty"`
	// ConnectionID selects the connector, used with Mode "connection".
	ConnectionID *uuid.UUID `json:"connection_id,omitempty"`
	// UserAccountID selects a personal account, used with Mode "personal".
	UserAccountID *uuid.UUID `json:"user_account_id,omitempty"`
	// OwnerUserID records whose personal account it is. The node reads "от
	// имени X": after that member leaves or revokes the account the node
	// pauses with this name in the reason instead of silently reading the
	// folder as someone else.
	OwnerUserID *uuid.UUID `json:"owner_user_id,omitempty"`
}

// DriveAction is the "Файлы из папки" block's config.
type DriveAction struct {
	Access DriveAccess `json:"access"`
	// Path is the folder inside the owner's disk ("Documents/Inbox");
	// ignored for a public link, which addresses the folder itself.
	Path string `json:"path,omitempty"`
	// Recursive walks subfolders too, up to the drive package's depth cap.
	Recursive bool `json:"recursive,omitempty"`
	// Extensions keeps only these file types ("pdf", "docx"); empty keeps
	// every file.
	Extensions []string `json:"extensions,omitempty"`
	// Backfill processes the files that were already in the folder when the
	// node first ran. Without it the first run only records them, so
	// enabling a node on a folder with years of history does not fire
	// hundreds of runs.
	Backfill bool `json:"backfill,omitempty"`
	// Portion is how many files one run attaches; zero takes the drive
	// package's default.
	Portion int `json:"portion,omitempty"`
	// MaxFileMB is the per-file size cap in megabytes; zero takes the drive
	// package's default, and a bigger file is skipped with a reason.
	MaxFileMB int `json:"max_file_mb,omitempty"`
}

// DocautoAction is the shared config of the docauto blocks.
//
// FormID must reference a published form of the automation's project; the
// verification block may leave it empty and check whichever document the fill
// produced. DocumentID picks a concrete document: nil means "the newest one the
// parse block produced on this task", which is what a parse -> fill -> verify
// chain wants.
// VersionID pins an exact published version; nil means the form's latest
// published version (resolved at run time, so republishing a form does not
// silently change a live automation only when a version was pinned).
// Strategy is parse-only: "auto" (the default) resolves the fields that carry
// a mask or a search pattern from the recognised text and asks the model only
// about the rest, "rules" never asks a model, "llm" skips the deterministic
// pass.
type DocautoAction struct {
	FormID     *uuid.UUID `json:"form_id,omitempty"`
	VersionID  *uuid.UUID `json:"version_id,omitempty"`
	DocumentID *uuid.UUID `json:"document_id,omitempty"`
	Strategy   string     `json:"strategy,omitempty"`
}

// What docauto_send_document transmits.
const (
	// DocautoSendJSON sends the document as JSON: its values, issues, the last
	// check's disagreements and its status. A body template overrides the
	// default payload when the receiving system wants a different shape.
	DocautoSendJSON = "json"
	// DocautoSendFilled sends the file the fill block produced (document.docx,
	// document.xlsx or document.json, per the form's output format).
	DocautoSendFilled = "filled"
)

// DocautoSendAction is docauto_send_document's config. URL and Body are
// {{variable}} templates rendered against the walk's vars, so a request can
// carry {{task.custom_field.<key>}} — the outside system's own id — and
// {{automation.run_id}} as an idempotency key, alongside the document's own
// {{docauto.*}} values.
type DocautoSendAction struct {
	// OutboundPolicy is this send's idempotency key and response retention.
	// A document pushed to an ЭДО gateway twice is the case the ledger exists
	// for, so the block gets the same guard call_api has rather than a
	// separate one it could drift from.
	OutboundPolicy

	// Source is DocautoSendJSON or DocautoSendFilled; empty means json.
	Source string `json:"source,omitempty"`
	// DocumentID pins a document; nil sends the newest one on the target task.
	DocumentID *uuid.UUID `json:"document_id,omitempty"`

	// Method defaults to PUT for a file and POST for JSON.
	Method string `json:"method,omitempty"`
	// URL is the endpoint, rendered as a template. Substituted values are
	// URL-escaped, like call_api's.
	URL string `json:"url,omitempty"`
	// Headers are rendered as templates; newlines are stripped so a value
	// can't split the request into extra headers.
	Headers map[string]string `json:"headers,omitempty"`
	// Body is JSON mode's body template. Empty means the document's own JSON
	// payload (see the worker's docautoSendPayload).
	Body string `json:"body,omitempty"`
	// FieldName switches the request to multipart/form-data: the payload is
	// one part under this name. Empty sends the payload as the raw body.
	FieldName string `json:"field_name,omitempty"`
	// FileName names the part (multipart only), defaulting to the document's
	// own file name in file mode and "document.json" in JSON mode.
	FileName string `json:"file_name,omitempty"`
}

// DynamicSources are the tasks a DynamicValue can read from: the walk's own
// (triggering) task, that task's parent, or the current time.
const (
	DynamicSourceTask   = "task"
	DynamicSourceParent = "parent"
	DynamicSourceNow    = "now"
)

// DynamicValue computes a field's value when the action runs, instead of
// storing a fixed one: copy Field (default: the same field) from the Source
// task, optionally shifted by OffsetDays for date fields ("due 3 days after
// the parent's due date"; source "now" = today + offset). The empty result of
// a dynamic value (the source field is unset) leaves the field untouched.
type DynamicValue struct {
	Source     string `json:"source"`
	Field      string `json:"field,omitempty"`
	OffsetDays *int   `json:"offset_days,omitempty"`
}

// DynamicFields are the task fields that can be set dynamically, and the
// source fields each can read. Every source field maps onto the target field
// by kind: member ids (assignee_ids, reporter_id), a sprint, a number, a
// date, tags, status/type.
var DynamicFields = map[string]bool{
	"assignee_ids": true,
	"reporter_id":  true,
	"sprint_id":    true,
	"importance":   true,
	"story_points": true,
	"start_date":   true,
	"due_date":     true,
	"tags":         true,
	"task_type_id": true,
	"status_id":    true,
}

// Set modes for the list fields (tags, assignees) of update_task.
const (
	ListModeSet    = "set"
	ListModeAdd    = "add"
	ListModeRemove = "remove"
)

// ClearableFields are the nullable/list task fields update_task can empty.
var ClearableFields = map[string]bool{
	"assignee_ids":   true,
	"tags":           true,
	"sprint_id":      true,
	"story_points":   true,
	"reporter_id":    true,
	"start_date":     true,
	"due_date":       true,
	"parent_task_id": true,
}

// CommentAction is add_comment's payload: Text is a {{variable}} template,
// posted as plain-text paragraphs (one per line).
type CommentAction struct {
	Text string `json:"text"`
}

// Notification recipient roles for NotifyAction.Recipients.
const (
	RecipientAssignees       = "assignees"
	RecipientReporter        = "reporter"
	RecipientParentAssignees = "parent_assignees"
)

// NotifyAction is notify's payload: an in-app notification to each resolved
// recipient. Recipients are role names (RecipientAssignees, ...) of the
// target task; MemberIDs add explicit project members. Message is a template.
type NotifyAction struct {
	Recipients []string    `json:"recipients,omitempty"`
	MemberIDs  []uuid.UUID `json:"member_ids,omitempty"`
	Message    string      `json:"message"`
}

// LinkAction is link_task's payload: link the target task to To (one task:
// self, parent, or an explicit other task) with Type, which reads from the
// target task's side — "blocks" means the target blocks To. One of
// blocks / is_blocked_by / relates_to / duplicates / is_duplicated_by.
type LinkAction struct {
	Type string     `json:"type"`
	To   TaskTarget `json:"to"`
}

// ValidLinkActionTypes are the LinkAction.Type values.
var ValidLinkActionTypes = map[string]bool{
	"blocks":           true,
	"is_blocked_by":    true,
	"relates_to":       true,
	"duplicates":       true,
	"is_duplicated_by": true,
}

// TaskCreate is the payload for ActionCreateTask. The created task is a child of
// the action's resolved target task, in the same project — unless ProjectID
// names another one, which is the whole point of the field. It
// carries every field a task can be created with — the same set as
// TaskFieldUpdate minus ParentTaskID (fixed to the target) — and only Title is
// required; any field left unset falls back to the task service's own defaults
// (first status, default task type, no assignees, ...). Title is a {{variable}}
// template (e.g. "{{task.title}} - Review"); Description is BlockNote JSON,
// stored verbatim like update_task's.
type TaskCreate struct {
	Title string `json:"title"`
	// ProjectID is the destination project of the new task: the receiver of a
	// lead a site's automation files outside its own project. Nil (or the
	// automation's own project) leaves every part of the node's behaviour
	// exactly as it was. A foreign project binds the node twice over: the
	// resolved target task is used as the parent only while it lives in that
	// project, and a parentless task is created at the destination's top level —
	// a task cannot be a child across projects.
	//
	// The allow-list is the only barrier on this write, at save time and again
	// at run time: the walk carries the system's authority rather than a
	// member's IAM rights, so nothing else stands between the node and the
	// receiver's board.
	ProjectID    *uuid.UUID      `json:"project_id,omitempty"`
	TaskTypeID   *uuid.UUID      `json:"task_type_id,omitempty"`
	StatusID     *uuid.UUID      `json:"status_id,omitempty"`
	SprintID     *uuid.UUID      `json:"sprint_id,omitempty"`
	Description  json.RawMessage `json:"description,omitempty"`
	Importance   *int            `json:"importance,omitempty"`
	StoryPoints  *int            `json:"story_points,omitempty"`
	AssigneeIDs  []uuid.UUID     `json:"assignee_ids,omitempty"`
	ReporterID   *uuid.UUID      `json:"reporter_id,omitempty"`
	CustomFields map[string]any  `json:"custom_fields,omitempty"`
	StartDate    *time.Time      `json:"start_date,omitempty"`
	DueDate      *time.Time      `json:"due_date,omitempty"`
	Tags         []string        `json:"tags,omitempty"`
	// Dynamic computes fields at run time (see DynamicValue); a key set here
	// overrides the same field's fixed value above.
	Dynamic map[string]DynamicValue `json:"dynamic,omitempty"`
	// Link, when set, links the new task to its parent right after creating
	// it (Type reads from the new task's side, like LinkAction.Type).
	Link string `json:"link,omitempty"`
}

// SprintFieldUpdate is the sparse "which fields to set" payload for
// ActionUpdateSprint — same field set sprintdom.UpdateSprintInput exposes,
// with TaskFieldUpdate's simpler nil-means-untouched convention rather than
// UpdateSprintInput's explicit-clear **T plumbing (no built-in action node
// needs to explicitly clear a sprint field to nil today).
type SprintFieldUpdate struct {
	Name      string                  `json:"name,omitempty"`
	StartDate *time.Time              `json:"start_date,omitempty"`
	EndDate   *time.Time              `json:"end_date,omitempty"`
	Goal      *string                 `json:"goal,omitempty"`
	Status    *sprintdom.SprintStatus `json:"status,omitempty"`
}

// TaskFieldUpdate is the sparse "which fields to set" payload for
// ActionUpdateTask — same field set as taskdom's UpdateTaskInput (see
// services/api/internal/domain/task/service.go), minus its **T
// explicit-clear plumbing: a nil field here means "leave this field
// alone," matching how every one of the old single-field actions already
// worked (set_status could set a status but never clear one, etc.) — this
// merge doesn't add or remove that capability, just lets one action node
// touch several fields instead of exactly one.
type TaskFieldUpdate struct {
	TaskTypeID   *uuid.UUID      `json:"task_type_id,omitempty"`
	StatusID     *uuid.UUID      `json:"status_id,omitempty"`
	SprintID     *uuid.UUID      `json:"sprint_id,omitempty"`
	ParentTaskID *uuid.UUID      `json:"parent_task_id,omitempty"`
	Title        string          `json:"title,omitempty"`
	Description  json.RawMessage `json:"description,omitempty"`
	Importance   *int            `json:"importance,omitempty"`
	StoryPoints  *int            `json:"story_points,omitempty"`
	AssigneeIDs  []uuid.UUID     `json:"assignee_ids,omitempty"`
	ReporterID   *uuid.UUID      `json:"reporter_id,omitempty"`
	CustomFields map[string]any  `json:"custom_fields,omitempty"`
	StartDate    *time.Time      `json:"start_date,omitempty"`
	DueDate      *time.Time      `json:"due_date,omitempty"`
	Tags         []string        `json:"tags,omitempty"`

	// TagsMode / AssigneesMode say how Tags / AssigneeIDs apply: ListModeSet
	// (the default, replace the whole list), ListModeAdd (keep the existing
	// entries and add these) or ListModeRemove (remove these, keep the rest).
	TagsMode      string `json:"tags_mode,omitempty"`
	AssigneesMode string `json:"assignees_mode,omitempty"`
	// Clear empties the named fields (see ClearableFields) — the only way to
	// unassign, clear a due date or take a task out of a sprint, since an
	// unset field above means "leave alone".
	Clear []string `json:"clear,omitempty"`
	// Dynamic computes fields at run time (see DynamicValue); a key set here
	// overrides the same field's fixed value above.
	Dynamic map[string]DynamicValue `json:"dynamic,omitempty"`
}

// ConditionConfig holds a Condition node's ordered branches. Marshaled into
// Node.Config for kind=condition nodes (Type is always ConditionNodeType).
type ConditionConfig struct {
	// Branches are evaluated in order; the first whose Tree.Evaluate(task)
	// is true is followed, via the edge whose SourceHandle equals that
	// branch's Handle. A 2-branch Condition is exactly today's binary IF.
	Branches []ConditionBranch `json:"branches"`
}

// ConditionBranch is one arm of a Condition node's switch.
type ConditionBranch struct {
	// Handle matches an Edge.SourceHandle — the wire this branch follows.
	Handle string `json:"handle"`
	// Label is a human-readable name for the branch, shown in the canvas
	// (e.g. "type = Bug"). Purely cosmetic.
	Label string         `json:"label,omitempty"`
	Tree  *ConditionLeaf `json:"tree"`
}

// JevConditionConfig is Node.Config for Type == JevConditionNodeType.
// AnswerType decides which of the other fields apply — see the JevAnswerX
// constants for each type's edge handles.
type JevConditionConfig struct {
	AnswerType string `json:"answer_type"`
	// Instructions is the question put to Jev, e.g. "Which team should
	// handle this?", or for noul a yes/no statement such as "The customer is
	// asking for a refund."
	Instructions string `json:"instructions"`
	// Options (choice only) maps an option key to a description of when to
	// choose it. Each key is also an outgoing edge handle.
	Options map[string]string `json:"options,omitempty"`
	// Levels (score only) is an ORDERED list of 2-10 level descriptions,
	// lowest first.
	Levels []string `json:"levels,omitempty"`
	// ConfidenceThreshold (choice and score): below this the walk follows
	// ElseHandle. Zero means DefaultJevConfidenceThreshold.
	ConfidenceThreshold float64 `json:"confidence_threshold,omitempty"`
	// TrueThreshold (noul only): noul >= this follows
	// PluginConditionTrueHandle. Zero means DefaultJevNoulThreshold.
	TrueThreshold float64 `json:"true_threshold,omitempty"`
}

// EffectiveConfidenceThreshold returns ConfidenceThreshold, or
// DefaultJevConfidenceThreshold when unset (<= 0).
func (c JevConditionConfig) EffectiveConfidenceThreshold() float64 {
	if c.ConfidenceThreshold <= 0 {
		return DefaultJevConfidenceThreshold
	}
	return c.ConfidenceThreshold
}

// EffectiveTrueThreshold returns TrueThreshold, or DefaultJevNoulThreshold
// when unset (<= 0).
func (c JevConditionConfig) EffectiveTrueThreshold() float64 {
	if c.TrueThreshold <= 0 {
		return DefaultJevNoulThreshold
	}
	return c.TrueThreshold
}

// Validate checks c's shape. strict follows validateNodeTypeAndConfig's
// contract: a brand-new node starts with an empty {} config, so the
// required-field checks only apply when strict. An AnswerType that is set
// but unknown is always rejected.
func (c JevConditionConfig) Validate(strict bool) error {
	switch c.AnswerType {
	case JevAnswerChoice, JevAnswerScore, JevAnswerNoul:
	case "":
		if strict {
			return fmt.Errorf("%w: answer_type is required", ErrNodeConfigInvalid)
		}
		return nil
	default:
		return fmt.Errorf("%w: answer_type must be %q, %q or %q", ErrNodeConfigInvalid, JevAnswerChoice, JevAnswerScore, JevAnswerNoul)
	}
	if !strict {
		return nil
	}
	if strings.TrimSpace(c.Instructions) == "" {
		return fmt.Errorf("%w: instructions is required", ErrNodeConfigInvalid)
	}
	switch c.AnswerType {
	case JevAnswerChoice:
		if len(c.Options) == 0 {
			return fmt.Errorf("%w: at least one option is required", ErrNodeConfigInvalid)
		}
		for key := range c.Options {
			if key == "" || key == ElseHandle {
				return fmt.Errorf("%w: option key must be non-empty and not the reserved %q value", ErrNodeConfigInvalid, ElseHandle)
			}
		}
	case JevAnswerScore:
		if len(c.Levels) < 2 || len(c.Levels) > 10 {
			return fmt.Errorf("%w: levels must have between 2 and 10 entries", ErrNodeConfigInvalid)
		}
	}
	return nil
}

// HasHandle reports whether handle is one of c's own outgoing edge handles
// (ElseHandle, valid for every answer type, is checked by the caller).
func (c JevConditionConfig) HasHandle(handle string) bool {
	switch c.AnswerType {
	case JevAnswerChoice:
		_, ok := c.Options[handle]
		return ok
	case JevAnswerScore:
		idx, err := strconv.Atoi(handle)
		return err == nil && idx >= 0 && idx < len(c.Levels)
	case JevAnswerNoul:
		return handle == PluginConditionTrueHandle
	}
	return false
}

// CronCandidate pairs a TriggerCron node with the last time it fired (nil if
// it has never fired), for the cron scheduler's per-tick "is it due" check.
type CronCandidate struct {
	Node        *Node
	LastFiredAt *time.Time
}

// WalkContext is the set of walk-scoped identifiers — task, sprint, and any
// future context type a trigger might carry — that a paused node needs in
// order to resume correctly. Stored as a single JSON blob on
// PendingAgentWait/PendingDelay (see below) rather than one column per
// field, so adding a new context type is a new field here plus a version
// bump, never a migration.
type WalkContext struct {
	TaskID   *uuid.UUID `json:"task_id,omitempty"`
	SprintID *uuid.UUID `json:"sprint_id,omitempty"`
	// MailThreadID is set for a walk triggered by a letter (see
	// TriggerMailNewMessage). It is an id rather than a snapshot because a thread's
	// triage and task move while a run sits paused, and the resumed walk must act on
	// the state the request reached rather than the state the trigger remembered.
	MailThreadID *uuid.UUID `json:"mail_thread_id,omitempty"`
	// MailVars are the triggering letter's own fields ({{mail.subject}},
	// {{mail.sender}}, {{mail.message_id}}), which no later read of the thread can
	// reconstruct: the letter that fired the walk is not necessarily its newest one.
	// A resume that arrives with a different letter replaces them (see the worker's
	// mail_wait_reply), and a timeout resume keeps the ones the walk paused with.
	MailVars map[string]string `json:"mail_vars,omitempty"`
	// EventVars are the {{event.*}} placeholders of the event that started the run.
	EventVars map[string]string `json:"event_vars,omitempty"`
	// BlockVars are the placeholders a block published earlier in the walk
	// (today {{docauto.*}} — see worker.walker.publishDocautoVars). Persisting
	// them is what keeps a node after a wait/agent pause able to template the
	// document a preceding block produced.
	BlockVars map[string]string `json:"block_vars,omitempty"`
}

// PendingAgentWait is one in-flight "graph walk is paused here" marker,
// created when a trigger_ai_agent action node starts an agent conversation
// and deleted (via Repository.DeletePendingAgentWait) once that
// conversation's terminal status has actually been resumed — see
// worker.AutomationConsumer.walkAction and
// handleAgentConversationStatus. AutomationID is stored directly (not
// derived by joining through NodeID) so resuming the walk can LoadGraph
// without an extra lookup. Context mirrors the walker's own task/sprint
// fields at the point the walk paused, so resumeWalkFrom can reconstruct
// them fresh on resume.
type PendingAgentWait struct {
	ID             uuid.UUID
	RunID          uuid.UUID
	NodeID         uuid.UUID
	AutomationID   uuid.UUID
	ConversationID uuid.UUID
	ProjectID      uuid.UUID
	Context        WalkContext
	CreatedAt      time.Time
}

// PendingDelay is one in-flight "graph walk is paused here" marker, created
// when a wait action node is visited and deleted (via
// Repository.DeletePendingDelay) once ResumeAt has passed and the walk has
// actually resumed — see the worker's walkWait and WaitScheduler. Same shape
// as PendingAgentWait, with ResumeAt standing in for a conversation ID as
// the thing being waited on.
type PendingDelay struct {
	ID           uuid.UUID
	RunID        uuid.UUID
	NodeID       uuid.UUID
	AutomationID uuid.UUID
	ProjectID    uuid.UUID
	Context      WalkContext
	ResumeAt     time.Time
	CreatedAt    time.Time
}

// MailAction is a mail block's config. Which fields mean anything depends on the
// node: a mail_wait_reply pause reads ThreadID and WaitMinutes, a mail_send
// letter reads the addressing and the body. An ordinary thread is one whose
// request the walk is already answering, so leaving ThreadID empty is the normal
// case rather than an incomplete node.
type MailAction struct {
	// MailboxID names the mailbox to work through. Empty means the request's own
	// mailbox, which is what a reply to an incoming letter needs.
	MailboxID *uuid.UUID `json:"mailbox_id,omitempty"`
	// ThreadID is the request a pause watches or a letter answers. It accepts a
	// {{mail.thread_id}} template, and the node falls back to the walk's own
	// request when empty.
	ThreadID *string `json:"thread_id,omitempty"`
	// WaitMinutes is how long a mail_wait_reply pause waits for the answer before
	// it takes its timeout handle. Required, must be > 0 (validated at
	// strict/activate time by automationsvc) — a pause nobody can wake is a run
	// that hangs forever, which is the hole the agent pause left open.
	WaitMinutes *int `json:"wait_minutes,omitempty"`
	// To and Cc are the letter's recipients, each a template so a graph can write
	// to {{mail.sender}} or to a task's reporter. Empty To means "answer whoever
	// wrote the request", which the mail service resolves from the thread.
	To []string `json:"to,omitempty"`
	Cc []string `json:"cc,omitempty"`
	// Subject, Text and HTML are the letter. Subject falls back to the request's
	// own when empty; at least one of Text/HTML must be non-empty at activate time.
	Subject string `json:"subject,omitempty"`
	Text    string `json:"text,omitempty"`
	HTML    string `json:"html,omitempty"`
	// IdempotencyKey is what makes a repeated visit one send. Empty means the
	// worker's own "run:<run id>:<node id>", which is the whole guarantee an
	// automation can offer: this run, this node, once.
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}

// PendingMailWait is one in-flight "graph walk is paused waiting for a letter"
// marker, created when a mail_wait_reply node is visited and deleted once either
// its thread got an answer or its ResumeAt passed — see the worker's
// walkWaitMailReply, handleMailActivity and WaitScheduler. Same shape as
// PendingDelay, with ThreadID standing in for a resume_at as the thing being
// waited on, which is why one row carries both: an answer that arrives a minute
// before the deadline must win, and one that arrives after it must not resume a
// walk the timeout already continued.
type PendingMailWait struct {
	ID           uuid.UUID
	RunID        uuid.UUID
	NodeID       uuid.UUID
	AutomationID uuid.UUID
	ProjectID    uuid.UUID
	ThreadID     uuid.UUID
	Context      WalkContext
	ResumeAt     time.Time
	CreatedAt    time.Time
}

// WebhookToken is the secret credential an external caller presents to fire
// a TriggerAPITrigger node. Only TokenPrefix is ever exposed back to the
// project; the raw token is shown once at generation time and never
// persisted — only its SHA-256 hash is stored, checked in-handler.
// At most one non-revoked token exists per node at a time: generating a new
// one atomically revokes whichever one preceded it.
type WebhookToken struct {
	ID           uuid.UUID
	NodeID       uuid.UUID
	AutomationID uuid.UUID
	TokenPrefix  string
	CreatedBy    *uuid.UUID
	CreatedAt    time.Time
	LastUsedAt   *time.Time
	RevokedAt    *time.Time
}
