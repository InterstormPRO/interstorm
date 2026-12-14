// Package agent holds the domain types services/agent-runner needs for
// llm-type agent conversations. Deliberately a separate copy of the
// relevant fields from services/api's agentdom package rather than a shared
// import: agentdom lives under services/api/internal, which Go's internal-
// package visibility rules make unimportable from this sibling module. This
// mirrors the existing convention in this codebase (services/ai-agent has
// its own copies in models/agent.py) — see docs/architecture/service-
// boundaries.md's "shared code stays inside the owning runtime until
// duplication is real and proven".
package agent

import "github.com/google/uuid"

// TriggerType mirrors the trigger_type values services/api publishes to
// interstorm:agent:triggers — see services/api/internal/service/agent/
// agent_service.go's publishTrigger call sites.
type TriggerType string

const (
	// TriggerTaskAssigned fires when a task is assigned to an agent.
	TriggerTaskAssigned TriggerType = "task_assigned"
	// TriggerCommentMention fires when an agent is @-mentioned in a comment.
	TriggerCommentMention TriggerType = "comment_mention"
	// TriggerChatMessage fires for a chat message sent to an agent.
	TriggerChatMessage TriggerType = "chat_message"
	// TriggerDescriptionWrite fires when an agent is asked to draft a description.
	TriggerDescriptionWrite TriggerType = "description_write"
	// TriggerAutomationMessage fires for a message sent by an automation rule.
	TriggerAutomationMessage TriggerType = "automation_message"
)

// Trigger is one decoded message off the interstorm:agent:triggers Valkey Stream.
// Field names mirror the flat stream fields written by
// Service.publishTrigger/publishChatTrigger (AppendFlat — no JSON envelope,
// see internal/messaging for the decode side).
type Trigger struct {
	ConversationID uuid.UUID
	// ProjectID is the zero value (uuid.Nil) for a global-chat trigger — see
	// agentdom.AgentConversation's own doc comment on the same convention.
	ProjectID uuid.UUID
	AgentID   uuid.UUID
	TaskID    *uuid.UUID
	// DocumentID is set for a comment_mention on a document (TaskID is nil).
	DocumentID    *uuid.UUID
	CommentID     *uuid.UUID
	ChatSessionID *uuid.UUID
	Message       string
	// ActorMemberID is nil when the automation-workflow engine fired this
	// trigger rather than a human — see entity.go's AgentConversation doc
	// comment on TriggeredByMemberID/ActorAccountID. Never set together with
	// ActorAccountID.
	ActorMemberID *uuid.UUID
	// ActorAccountID is set only for a global-chat trigger (ProjectID is
	// uuid.Nil) — publishGlobalChatTrigger in agent_service.go identifies
	// the human by actor_account_id instead of actor_member_id, since there
	// may be no project_members row for them at all.
	ActorAccountID *uuid.UUID
	TriggerType    TriggerType
	// RepoPluginIDs is the comma-separated repo_plugin_ids stream field,
	// already split — a project can have more than one repository plugin
	// installed.
	RepoPluginIDs []string
	// EnvironmentID names the static environment (see
	// docs/ai-agent/environment-management.md) this conversation is
	// attached to, when one is — resolved server-side by services/api at
	// chat-start time (agent.DefaultEnvironmentID or an explicit
	// StartChatSessionRequest.environment_id) and published as-is, the
	// same "already-resolved, not re-looked-up" principle RepoPluginIDs
	// above follows: agent-runner never decides which environment a
	// conversation should use, only attaches to the one it's told. nil for
	// the (still-default) ephemeral-sandbox path.
	EnvironmentID *uuid.UUID
	// Workdir is the absolute path inside EnvironmentID's container the
	// ACP session's cwd should be set to — an environment_folders.path
	// row, resolved server-side the same way EnvironmentID is. Only
	// meaningful alongside EnvironmentID; nil whenever EnvironmentID is
	// nil.
	Workdir *string
	// ContextItems are Task/Doc/Conversation/Automation references the user
	// attached to this chat message via the frontend composer's
	// context-item picker (see ContextItemRef) — decoded from the flat
	// context_items JSON-string stream field by messaging.decodeTrigger.
	// Rendered into the prompt as a "## Attached Context" hint block by
	// FormatAttachedContext. nil/empty when no items were attached.
	ContextItems []ContextItemRef
	// AttachmentIDs are the conversation attachments this message carries, from
	// the flat attachment_ids JSON-string stream field. Decoded here; the bytes
	// themselves are fetched separately by handler.Handle (see Attachments).
	AttachmentIDs []uuid.UUID
	// Attachments is the resolved content of AttachmentIDs, filled in by
	// handler.Handle before the turn runs: metadata plus the bytes, read back
	// through the agent attachment endpoints. Not decoded from the stream — the
	// payload deliberately carries ids only, so a queue message never holds a
	// megabyte file.
	//
	// A handler that could not resolve the files leaves this nil: the turn still
	// runs, and the agent is simply told nothing about them.
	Attachments []AttachedFile
	// ConversationContext is the chat transcript so far, rendered as
	// Markdown — set by handler.Handle on the first turn of a Code
	// Interpreter conversation (the one that escalates a chat thread into
	// its sandbox twin for the first time), when there is no resumed
	// sandbox that would already carry the conversation. The executor
	// writes it into the sandbox as conversationContextFile and points the
	// first prompt at it; empty on every other turn and for every other
	// agent type.
	ConversationContext string
	// Regenerate marks a replay of a turn this conversation already answered,
	// published by services/api's RegenerateConversation (flat stream field
	// "regenerate", absent on every other trigger). The transcript still holds
	// the original user_message and the API appended a turn_restarted boundary
	// above it, so recording the message a second time would show the person
	// their own question twice — this turn therefore writes no user_message and
	// changes nothing else about how it runs.
	Regenerate bool
}

// Extract status values, mirroring services/api's
// conversation_attachments.extract_status CHECK constraint (migration 000119).
// Named here rather than reused because this module cannot import
// services/api's internal domain package (see this file's own package comment).
const (
	// ExtractStatusNone is a file that was never offered for extraction — an
	// agent's own artifact, in practice.
	ExtractStatusNone = "none"
	// ExtractStatusReady means ExtractText holds the file's text.
	ExtractStatusReady = "ready"
	// ExtractStatusFailed means an extraction step ran and errored.
	ExtractStatusFailed = "failed"
	// ExtractStatusSkipped means the deployment has nothing configured to
	// extract the type with.
	ExtractStatusSkipped = "skipped"
	// ExtractStatusTooLarge means the file is above the inline-read ceiling.
	ExtractStatusTooLarge = "too_large"
)

// AttachedFile is one conversation file the runner has already fetched.
type AttachedFile struct {
	ID          uuid.UUID
	FileName    string
	ContentType string
	Size        int64
	// ExtractStatus is one of the constants above.
	ExtractStatus string
	// ExtractText is the text the API pulled out of the file when it was
	// uploaded, present only on the agent-facing list. The chat loop budgets and
	// truncates it (chatloop's attachment budgets); the sandbox path only names
	// the file, since there the agent reads the original itself.
	ExtractText string
	// Data is the file's bytes, for the sandbox delivery path. Nil for a turn
	// that only needs the text.
	Data []byte
}
