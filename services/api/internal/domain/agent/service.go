package agentdom

import (
	"context"

	"github.com/google/uuid"

	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
)

// Service is the combined AI Agent service contract.
type Service interface {
	AgentService
	MCPServerService
	SkillService
	EnvVarService
	ConversationService
	ChatSessionService
	MemoryService
}

// AgentService defines agent CRUD use cases.
type AgentService interface {
	// ListAgents returns one cursor-paginated page of the agents visible in the
	// project — see AgentRepository.ListAgents.
	ListAgents(ctx context.Context, projectID uuid.UUID, filter AgentFilter, cursorAfter *string, limit int) ([]*Agent, bool, error)
	// ListAllAgents returns every agent visible in the project, for server-side
	// jobs — see AgentRepository.ListAllAgents.
	ListAllAgents(ctx context.Context, projectID uuid.UUID, scope AgentScope) ([]*Agent, error)
	GetAgent(ctx context.Context, projectID, agentID uuid.UUID) (*Agent, error)
	CreateAgent(ctx context.Context, projectID uuid.UUID, in CreateAgentInput) (*Agent, error)
	UpdateAgent(ctx context.Context, projectID, agentID uuid.UUID, in UpdateAgentInput) (*Agent, error)
	DeleteAgent(ctx context.Context, projectID, agentID uuid.UUID) error
	TriggerDescriptionWrite(ctx context.Context, projectID, agentID, taskID, triggeredByMemberID uuid.UUID) (*AgentConversation, error)
	// GenerateACPBridgeToken issues a new local-bridge auth token for an
	// ACP-type agent, replacing any existing one, and returns the plaintext
	// once — only its SHA-256 hash is persisted.
	GenerateACPBridgeToken(ctx context.Context, projectID, agentID uuid.UUID) (plaintext string, err error)
	// GenerateAgentMCPKey issues a new MCP API key for an ACP-type agent,
	// replacing any existing one, and returns the plaintext once — only its
	// SHA-256 hash is persisted. The previous key stops authenticating the
	// moment this is called, so there is only ever one live key per agent
	// (same behavior as GenerateACPBridgeToken). Used in the agent's MCP
	// connect command so tool calls are attributed to the agent itself
	// instead of to whichever human generated the command.
	GenerateAgentMCPKey(ctx context.Context, projectID, agentID uuid.UUID) (plaintext string, err error)
	// VerifyCLILogin probes whether a provider_cli agent's CLI is currently
	// authenticated inside its default environment (a file-existence check
	// — see docs/ai-agent/overview.md's provider_cli section), and records
	// the result's timestamp on success via the repository's
	// SetCLILoginVerifiedAt. Returns ErrAgentNotProviderCLI for any other
	// agent_type.
	VerifyCLILogin(ctx context.Context, projectID, agentID uuid.UUID) (authenticated bool, err error)

	// InitiateAvatarUpload starts an avatar upload for a project-scoped agent.
	InitiateAvatarUpload(ctx context.Context, projectID, agentID uuid.UUID, fileName, contentType string, fileSize int64, uploadedBy uuid.UUID) (*attachmentdom.UploadSession, error)
	// CompleteAvatarUpload finishes an avatar upload for a project-scoped agent.
	CompleteAvatarUpload(ctx context.Context, projectID, agentID, fileID uuid.UUID) (*Agent, error)
	// RemoveAvatar clears a project-scoped agent's avatar.
	RemoveAvatar(ctx context.Context, projectID, agentID uuid.UUID) (*Agent, error)

	// -- Global agents (AgentScope == AgentScopeGlobal). See the Agent doc
	// comment. These never take a projectID: a global agent has none of its
	// own, and is attached to projects only indirectly via project_members
	// (see project.MemberService.AddMember's AgentID branch).

	ListGlobalAgents(ctx context.Context, filter AgentFilter, cursorAfter *string, limit int) ([]*Agent, bool, error)
	// ListAllGlobalAgents returns every global-scope agent, for server-side jobs.
	ListAllGlobalAgents(ctx context.Context) ([]*Agent, error)
	GetGlobalAgent(ctx context.Context, agentID uuid.UUID) (*Agent, error)
	CreateGlobalAgent(ctx context.Context, in CreateGlobalAgentInput) (*Agent, error)
	UpdateGlobalAgent(ctx context.Context, agentID uuid.UUID, in UpdateAgentInput) (*Agent, error)
	// DeleteGlobalAgent soft-deletes the agent and every project_members row
	// referencing it, across every project it was invited into.
	DeleteGlobalAgent(ctx context.Context, agentID uuid.UUID) error
	// ListInvitedProjectIDs returns the IDs of every project a global agent
	// currently has an active project_members row in. Used by the
	// GET /agents/me/projects self-service endpoint.
	ListInvitedProjectIDs(ctx context.Context, agentID uuid.UUID) ([]uuid.UUID, error)
	// GenerateGlobalACPBridgeToken is GenerateACPBridgeToken's global-agent
	// sibling — same token generation, ownership verified via GetGlobalAgent
	// instead of a projectID match.
	GenerateGlobalACPBridgeToken(ctx context.Context, agentID uuid.UUID) (plaintext string, err error)
	// GenerateGlobalAgentMCPKey is GenerateAgentMCPKey's global-agent
	// sibling — ownership verified via GetGlobalAgent instead of a
	// projectID match.
	GenerateGlobalAgentMCPKey(ctx context.Context, agentID uuid.UUID) (plaintext string, err error)

	// InitiateGlobalAvatarUpload is InitiateAvatarUpload's global-agent sibling.
	InitiateGlobalAvatarUpload(ctx context.Context, agentID uuid.UUID, fileName, contentType string, fileSize int64, uploadedBy uuid.UUID) (*attachmentdom.UploadSession, error)
	// CompleteGlobalAvatarUpload is CompleteAvatarUpload's global-agent sibling.
	CompleteGlobalAvatarUpload(ctx context.Context, agentID, fileID uuid.UUID) (*Agent, error)
	// RemoveGlobalAvatar is RemoveAvatar's global-agent sibling.
	RemoveGlobalAvatar(ctx context.Context, agentID uuid.UUID) (*Agent, error)
}

// MCPServerService defines MCP server CRUD use cases.
type MCPServerService interface {
	ListMCPServers(ctx context.Context, agentID uuid.UUID) ([]*AgentMCPServer, error)
	AddMCPServer(ctx context.Context, agentID uuid.UUID, in AddMCPServerInput) (*AgentMCPServer, error)
	UpdateMCPServer(ctx context.Context, agentID, serverID uuid.UUID, in UpdateMCPServerInput) (*AgentMCPServer, error)
	DeleteMCPServer(ctx context.Context, agentID, serverID uuid.UUID) error
}

// SkillService defines skill CRUD use cases.
type SkillService interface {
	ListSkills(ctx context.Context, agentID uuid.UUID) ([]*AgentSkill, error)
	AddSkill(ctx context.Context, agentID uuid.UUID, in AddSkillInput) (*AgentSkill, error)
	UpdateSkill(ctx context.Context, agentID, skillID uuid.UUID, in UpdateSkillInput) (*AgentSkill, error)
	DeleteSkill(ctx context.Context, agentID, skillID uuid.UUID) error
}

// EnvVarService defines secret environment variable CRUD use cases.
type EnvVarService interface {
	ListEnvVars(ctx context.Context, agentID uuid.UUID) ([]*AgentEnvironmentVariable, error)
	AddEnvVar(ctx context.Context, agentID uuid.UUID, in AddEnvVarInput) (*AgentEnvironmentVariable, error)
	UpdateEnvVar(ctx context.Context, agentID, envVarID uuid.UUID, in UpdateEnvVarInput) (*AgentEnvironmentVariable, error)
	DeleteEnvVar(ctx context.Context, agentID, envVarID uuid.UUID) error
}

// ConversationService defines conversation management use cases.
type ConversationService interface {
	ListConversations(ctx context.Context, in ListConversationsFilter, limit int) (convs []*AgentConversation, hasMore bool, err error)
	// GetConversation returns a single project conversation after verifying
	// it belongs to projectID and that memberID may read it (project-shared
	// conversations are readable by any project member; owner-private ones
	// only by their chat-session owner).
	GetConversation(ctx context.Context, projectID, conversationID, memberID uuid.UUID) (*AgentConversation, error)
	// GetConversationForAgent returns a conversation for an agent-authenticated
	// caller — used by the read_conversation MCP tool. callerAgentID is the
	// agent account the API key / token proves (never a client-supplied
	// value). Whether that agent may read conversations at all is the router's
	// conversations:read gate on /agents/me/conversations/*, judged on the
	// agent's own roles over the conversation's resource — so a role can be
	// limited to some conversations (for instance its own) with an IAM
	// condition. This only applies the data rules the gate can't see:
	//   - a soft-deleted conversation is not found;
	//   - an owner-private chat is never reachable, the agent's own included:
	//     an agent is not the member who owns it, and one agent chats with many
	//     members, so nothing proves the human it acts for is that owner.
	// Anything else returns ErrConversationNotFound.
	GetConversationForAgent(ctx context.Context, conversationID, callerAgentID uuid.UUID) (*AgentConversation, error)
	// AuthorizeConversationArtifacts fails closed (ErrConversationNotFound)
	// unless callerAgentID is the agent actually running conversationID тАФ
	// its agent_id, or the sandbox twin a code-interpreter turn escalated
	// to (escalated_agent_id). This backs the agent's own file tools
	// (attach_conversation_file / list_conversation_attachments), so unlike
	// GetConversationForAgent an owner-private chat IS reachable: the caller
	// is the agent that conversation runs as, not another agent reading a
	// transcript it has nothing to do with.
	AuthorizeConversationArtifacts(ctx context.Context, conversationID, callerAgentID uuid.UUID) error
	// ConversationForArtifacts is the same check as
	// AuthorizeConversationArtifacts, returning the conversation itself: the
	// artifact upload path needs its project_id and task_id to link a turn's
	// files to the task the turn was started from.
	ConversationForArtifacts(ctx context.Context, conversationID, callerAgentID uuid.UUID) (*AgentConversation, error)
	ListConversationEvents(ctx context.Context, conversationID uuid.UUID, window ConversationEventWindow) ([]*AgentConversationEvent, int64, error)
	// StopConversation interrupts (if running) and permanently tears down the
	// conversation's sandbox. memberID gates ownership (see GetConversation).
	StopConversation(ctx context.Context, projectID, conversationID, memberID uuid.UUID) error
	// PauseConversation interrupts the in-flight turn only — the sandbox
	// stays alive and the conversation can be replied to again once it pauses.
	PauseConversation(ctx context.Context, projectID, conversationID, memberID uuid.UUID) error
	// UpdateConversationTitle renames a conversation, returning the updated
	// row. Once set this way, agent-runner's own best-effort copy of
	// goose's session title never overwrites it again (see
	// ConversationRepository.UpdateConversationTitle).
	UpdateConversationTitle(ctx context.Context, projectID, conversationID, memberID uuid.UUID, title string) (*AgentConversation, error)
	// UpdateConversationChatMode flips the per-conversation Code Interpreter
	// switch (phase 3.1/3.2). Turning it on for the first time creates the
	// chat agent's llm-type "sandbox twin" (see EnsureEscalationAgent) and
	// links the conversation to it; turning it off only flips the flag —
	// the transcript already lives in agent_conversation_events, so
	// nothing has to be moved back. Rejects a non-chat agent with
	// ErrCodeInterpreterRequiresChatAgent.
	UpdateConversationChatMode(ctx context.Context, projectID, conversationID, memberID uuid.UUID, enabled bool) (*AgentConversation, error)
	// DeleteConversation removes a conversation from the Conversations list
	// for good, auto-stopping it first if it isn't already in a terminal
	// status — deleting a still-active conversation is one action, not
	// "stop, then delete". Soft delete, not a hard DELETE — see
	// ConversationRepository.SoftDeleteConversation's doc comment.
	DeleteConversation(ctx context.Context, projectID, conversationID, memberID uuid.UUID) error
	// Heartbeat refreshes a chat conversation's idle timer; called
	// periodically by the frontend while a conversation is loaded in a tab.
	Heartbeat(ctx context.Context, projectID, conversationID, memberID uuid.UUID) error
	// SendConversationMessage replies to conversationID. onBusy ("" |
	// OnBusyQueue | OnBusyForce — see OnBusyQueue's doc comment) only
	// matters when this resumes an ACP or environment-attached conversation
	// in place (see the implementation's doc comment): every other
	// conversation must already be "running" to accept a reply at all, so
	// there's no capacity decision to make there.
	//
	// attachmentIDs names the conversation's own attachments this message
	// carries — files the user brought from their own disk. The caller has
	// already validated them (authorship, per-turn count and volume: see
	// attachmentdom.Service.ResolveTurnAttachments); the service only puts the
	// ids on the trigger, because the bytes are the runner's to read.
	SendConversationMessage(ctx context.Context, projectID, conversationID uuid.UUID, message string, memberID uuid.UUID, contextItems []ContextItemRef, attachmentIDs []uuid.UUID, onBusy string) error
	// RegenerateConversation replays the conversation's last user message as a
	// fresh turn and strikes the answer it is replacing out of the transcript:
	// a `turn_restarted` boundary event is appended, and ListConversationEvents
	// then hides everything at or below the message the replay reuses. Nothing
	// is deleted — agent_conversation_events stays append-only.
	//
	// Refuses with ErrConversationNotRegenerable unless the conversation sits
	// in a terminal status (running/queued would mean the turn to be superseded
	// has not ended, and it is the only concurrent writer of event_index) and
	// has a user_message to replay.
	RegenerateConversation(ctx context.Context, projectID, conversationID, memberID uuid.UUID) error

	// -- Global chat conversations (ProjectID == uuid.Nil). Thin siblings of
	// the methods above with the ownership check inverted (ProjectID must be
	// uuid.Nil instead of matching a given projectID) and the actor
	// identified by ActorAccountID instead of a resolved project_members.id.

	// ListGlobalConversations returns the caller's own global-chat
	// conversations (never another user's — actorAccountID is forced
	// server-side, not client-suppliable) matching the filter. Global chat
	// has no project-team concept to grant shared visibility the way project
	// conversations do, so this stays scoped to the caller.
	ListGlobalConversations(ctx context.Context, actorAccountID uuid.UUID, in ListConversationsFilter, limit int) (convs []*AgentConversation, hasMore bool, err error)
	// GetGlobalConversation returns a single conversation after verifying it
	// is both a global-chat conversation and owned by actorAccountID — the
	// global-chat equivalent of GetConversation's projectID ownership check.
	// Every other Global* conversation method below funnels through this for
	// its existence+ownership gate, so actorAccountID must never be dropped
	// from any of them.
	GetGlobalConversation(ctx context.Context, conversationID, actorAccountID uuid.UUID) (*AgentConversation, error)
	StopGlobalConversation(ctx context.Context, conversationID, actorAccountID uuid.UUID) error
	PauseGlobalConversation(ctx context.Context, conversationID, actorAccountID uuid.UUID) error
	// UpdateGlobalConversationTitle/DeleteGlobalConversation are
	// UpdateConversationTitle/DeleteConversation's global-chat siblings —
	// see those doc comments.
	UpdateGlobalConversationTitle(ctx context.Context, conversationID, actorAccountID uuid.UUID, title string) (*AgentConversation, error)
	// UpdateGlobalConversationChatMode is UpdateConversationChatMode's
	// global-chat sibling — see its doc comment.
	UpdateGlobalConversationChatMode(ctx context.Context, conversationID, actorAccountID uuid.UUID, enabled bool) (*AgentConversation, error)
	DeleteGlobalConversation(ctx context.Context, conversationID, actorAccountID uuid.UUID) error
	GlobalHeartbeat(ctx context.Context, conversationID, actorAccountID uuid.UUID) error
	// SendGlobalConversationMessage is SendConversationMessage's global-chat
	// sibling — see its doc comment for onBusy and attachmentIDs.
	SendGlobalConversationMessage(ctx context.Context, conversationID uuid.UUID, message string, actorAccountID uuid.UUID, contextItems []ContextItemRef, attachmentIDs []uuid.UUID, onBusy string) error
	// RegenerateGlobalConversation is RegenerateConversation's global-chat
	// sibling — same boundary-event semantics, ownership gated by
	// GetGlobalConversation instead of a project.
	RegenerateGlobalConversation(ctx context.Context, conversationID, actorAccountID uuid.UUID) error

	// -- Chat dialogs ("Диалоги", source_channel = 'chat'). Creation only:
	// a dialog is an ordinary conversation once it exists, so reading its
	// events, replying, renaming, stopping and deleting all go through the
	// project/global methods above.

	// CreateChatDialog starts a project dialog whose first message is
	// firstMessage. The dialog is project-shared (visible to every project
	// member) and carries no chat_session_id — see the implementation's
	// "Chat dialogs" doc comment. title, when empty, is derived from
	// firstMessage. codeInterpreter starts the dialog with its sandbox mode
	// already on, so its opening turn executes in the escalated sandbox.
	//
	// An empty firstMessage creates a draft dialog and dispatches nothing: that
	// is how the composer attaches a file to a dialog that does not exist yet —
	// upload needs a conversation_id, so the dialog is created empty first, the
	// files are uploaded into it, and the user's real first message then names
	// them through SendConversationMessage.
	CreateChatDialog(ctx context.Context, projectID, agentID, memberID uuid.UUID, title, firstMessage string, contextItems []ContextItemRef, codeInterpreter bool, onBusy string) (*AgentConversation, error)
	// CreateGlobalChatDialog is CreateChatDialog's workspace-level sibling:
	// outside any project and private to actorAccountID.
	CreateGlobalChatDialog(ctx context.Context, agentID, actorAccountID uuid.UUID, title, firstMessage string, contextItems []ContextItemRef, codeInterpreter bool, onBusy string) (*AgentConversation, error)
}

// ChatSessionService defines chat session use cases.
type ChatSessionService interface {
	ListChatSessions(ctx context.Context, projectID, agentID, memberID uuid.UUID) ([]*AgentChatSession, error)
	// StartChatSession creates a new chat session and its first conversation.
	// title names that conversation; empty means it is derived from message, the
	// same contract CreateChatDialog offers above.
	// environmentID/folderID are optional (nil means "no override" —
	// environmentID falls back to the agent's own DefaultEnvironmentID;
	// folderID auto-selects if the resolved environment has exactly one
	// folder). See environmentdom.EnvironmentService.ResolveConversationWorkdir.
	// onBusy is one of "" (ask, the default) | OnBusyQueue | OnBusyForce —
	// see OnBusyQueue's doc comment for what each does when agentID is
	// already at ParallelismLimit running conversations.
	StartChatSession(ctx context.Context, projectID, agentID, memberID uuid.UUID, title, message string, environmentID, folderID *uuid.UUID, contextItems []ContextItemRef, onBusy string) (*AgentChatSession, *AgentConversation, error)
	SendChatMessage(ctx context.Context, projectID, agentID, sessionID, memberID uuid.UUID, message string, contextItems []ContextItemRef, attachmentIDs []uuid.UUID, onBusy string) (*AgentConversation, error)
	ListChatMessages(ctx context.Context, sessionID, memberID uuid.UUID, offset, limit int) ([]*AgentConversationEvent, int64, error)

	// -- Global chat sessions (chatting with a global agent from the home
	// page / admin pages — no project context). See ChatSession's doc
	// comment.

	ListGlobalChatSessions(ctx context.Context, agentID, actorAccountID uuid.UUID) ([]*AgentChatSession, error)
	StartGlobalChatSession(ctx context.Context, agentID, actorAccountID uuid.UUID, message string, contextItems []ContextItemRef, onBusy string) (*AgentChatSession, *AgentConversation, error)
	SendGlobalChatMessage(ctx context.Context, sessionID, actorAccountID uuid.UUID, message string, contextItems []ContextItemRef, attachmentIDs []uuid.UUID, onBusy string) (*AgentConversation, error)
}

// --- Input types ---

// CreateAgentInput carries fields required to create an agent.
type CreateAgentInput struct {
	Name        string
	Handle      string
	Description string
	// AgentType is "llm" (default) or "acp". LLM fields below are required
	// (and ACP fields ignored) for "llm"; ACP fields are required (and LLM
	// fields ignored) for "acp".
	AgentType   string
	LLMProvider string
	LLMModel    string
	LLMAPIKey   string // plain text key; stored encrypted by service
	LLMBaseURL  string
	ACPProvider string
	ACPCommand  []string
	ACPModel    string
	ACPEffort   string
	// CLIProvider is one of claude-code | codex | cursor-agent | gemini-cli
	// — required (and the fields below meaningful) only when AgentType is
	// "provider_cli". See Agent.CLIProvider's doc comment.
	CLIProvider string
	CLIModel    string
	// CLIAuthMode is "api_key" or "login"; defaults to "login" if empty.
	CLIAuthMode string
	// CLIAPIKey is a plaintext key; stored encrypted by the service. Only
	// meaningful when CLIAuthMode is "api_key".
	CLIAPIKey         string
	SystemPrompt      string
	MaxIterations     int
	TimeoutMinutes    int
	GitCommitterName  string
	GitCommitterEmail string
	DockerEnabled     bool
	// DefaultEnvironmentID, when set, must belong to the same project this
	// agent is being created in — see Agent.DefaultEnvironmentID's doc
	// comment. Rejected by CreateAgent for AgentScopeGlobal agents (there is
	// no AgentScope field here because CreateAgentInput is only ever used
	// for project-scoped creation — CreateGlobalAgentInput is its own type
	// below, and deliberately has no DefaultEnvironmentID field at all).
	DefaultEnvironmentID *uuid.UUID
	// DefaultFolderID, when set, must belong to DefaultEnvironmentID (also
	// set in the same request) — see Agent.DefaultFolderID's doc comment.
	// Like DefaultEnvironmentID, CreateGlobalAgentInput has no equivalent
	// field.
	DefaultFolderID *uuid.UUID
	// ParallelismLimit is clamped the same way MaxIterations is (<= 0 ->
	// default of 1, above the cap -> the cap) — see Agent.ParallelismLimit's
	// doc comment.
	ParallelismLimit int
	// RoleIDs are the roles the agent holds in the project (at least one),
	// attached together with its membership.
	RoleIDs   []uuid.UUID
	CreatedBy *uuid.UUID
}

// CreateGlobalAgentInput carries fields required to create a global agent.
// Mirrors CreateAgentInput minus RoleIDs (nothing to assign at
// creation time — a global agent gets a project role only later, when
// invited into a project). A new global agent has no global role either: it
// gets the default role and is given others through PUT /admin/agents/{agentId}/roles.
type CreateGlobalAgentInput struct {
	Name              string
	Handle            string
	Description       string
	AgentType         string
	LLMProvider       string
	LLMModel          string
	LLMAPIKey         string
	LLMBaseURL        string
	ACPProvider       string
	ACPCommand        []string
	ACPModel          string
	ACPEffort         string
	SystemPrompt      string
	MaxIterations     int
	TimeoutMinutes    int
	GitCommitterName  string
	GitCommitterEmail string
	DockerEnabled     bool
	ParallelismLimit  int
	CreatedBy         *uuid.UUID
}

// UpdateAgentInput carries mutable agent fields.
type UpdateAgentInput struct {
	Name        *string
	Handle      *string
	Description *string
	LLMProvider *string
	LLMModel    *string
	LLMAPIKey   *string
	LLMBaseURL  *string
	ACPProvider *string
	ACPCommand  []string
	ACPModel    *string
	ACPEffort   *string
	// CLIProvider/CLIModel/CLIAuthMode/CLIAPIKey mirror CreateAgentInput's
	// fields — nil means "unchanged" (same convention as every other
	// pointer field here); only meaningful for an existing provider_cli
	// agent (see UpdateAgent's per-type field guard).
	CLIProvider       *string
	CLIModel          *string
	CLIAuthMode       *string
	CLIAPIKey         *string
	SystemPrompt      *string
	MaxIterations     *int
	TimeoutMinutes    *int
	GitCommitterName  *string
	GitCommitterEmail *string
	DockerEnabled     *bool
	// SelfVerifyEnabled: nil means unchanged. Only meaningful for a chat
	// agent — it controls whether that agent's escalated sandboxes get the
	// bundled self-verify skill (phase 3.3); silently ignored on every
	// other agent type, same as the other type-specific fields above.
	SelfVerifyEnabled *bool
	// VisionEnabled: nil means unchanged. Only meaningful for a chat agent — it
	// decides whether an image attached to a turn reaches the model as a picture
	// or only as its stored description (see Agent.VisionEnabled).
	VisionEnabled *bool
	// RagMode: nil means unchanged. Only meaningful for a chat agent —
	// "auto" makes the runner search the agent's bound knowledge bases
	// before every turn (phase 4, task 4.4). Rejected on every other type.
	RagMode *string
	// WebEnabled: nil means unchanged. Unlike the chat-only switches above it is
	// accepted on every agent type — the web tools authorize a call against the
	// calling agent's own row, so the flag means the same thing everywhere (see
	// Agent.WebEnabled).
	WebEnabled *bool
	// ParallelismLimit: nil means unchanged, same convention as every other
	// pointer field here. See Agent.ParallelismLimit's doc comment.
	ParallelismLimit *int
	// DefaultEnvironmentID: nil means "the request didn't mention
	// default_environment_id — leave it unchanged" (a JSON body with the
	// key absent, or explicit null, decode to the same nil pointer either
	// way); a pointer to uuid.Nil explicitly clears it (a plain pointer
	// can't otherwise tell "omitted" from "explicit null"). Ignored by
	// UpdateGlobalAgent — a global agent can never have a default
	// environment (see Agent.DefaultEnvironmentID's doc comment).
	DefaultEnvironmentID *uuid.UUID
	// DefaultFolderID: same "nil means unchanged, uuid.Nil clears" contract
	// as DefaultEnvironmentID above. When both fields are set in the same
	// request, DefaultFolderID is validated against the *newly* resolved
	// DefaultEnvironmentID; when DefaultEnvironmentID changes without a
	// DefaultFolderID alongside it, the agent's existing default folder
	// (which belongs to the old environment) is cleared automatically —
	// see agentsvc.Service.UpdateAgent. Ignored by UpdateGlobalAgent, same
	// as DefaultEnvironmentID.
	DefaultFolderID *uuid.UUID
}

// AddMCPServerInput carries fields to add an MCP server.
type AddMCPServerInput struct {
	ServerName string
	Transport  string
	Command    *string
	Args       []string
	URL        *string
	Env        map[string]string
}

// UpdateMCPServerInput carries mutable MCP server fields.
type UpdateMCPServerInput struct {
	Command   *string
	Args      []string
	URL       *string
	Env       map[string]string
	IsEnabled *bool
}

// AddEnvVarInput carries fields to add a secret environment variable.
type AddEnvVarInput struct {
	Key   string
	Value string // plain text; encrypted by the service before storage
}

// UpdateEnvVarInput carries the new value for an existing environment variable.
type UpdateEnvVarInput struct {
	Value string // plain text; encrypted by the service before storage
}

// MemoryService defines the agent memory use cases: what an agent remembers
// across conversations (see AgentMemory and migration 000095).
type MemoryService interface {
	// ListMemories lists agentID's memories in one scope, newest first — the
	// "Память" settings section and the memory_list MCP path. Every returned
	// memory carries its files (AgentMemory.Files), loaded in one query for the
	// whole list.
	ListMemories(ctx context.Context, agentID uuid.UUID, projectID *uuid.UUID) ([]*AgentMemory, error)
	// SaveMemory stores one memory. Content is trimmed and validated here, so
	// every caller (MCP tool, settings UI) shares one rule: a memory carries
	// text, files, or both, never neither.
	SaveMemory(ctx context.Context, agentID uuid.UUID, in SaveMemoryInput) (*AgentMemory, error)
	// DeleteMemory forgets one memory, after verifying it belongs to agentID.
	// Its files go with it.
	DeleteMemory(ctx context.Context, agentID, memoryID uuid.UUID) error
	// DeleteMemoryFile removes one file from one memory, after verifying the file
	// belongs to agentID and to memoryID. Only the link goes: the stored object
	// is left to the file-cleanup path, as a conversation attachment's is.
	DeleteMemoryFile(ctx context.Context, agentID, memoryID, memoryFileID uuid.UUID) error
	// ReadMemoryFile loads one of agentID's memory files back out of the object
	// store, for the download route a person's browser and the agent-runner both
	// use. Returns the bytes with the stored name and content type.
	ReadMemoryFile(ctx context.Context, agentID, memoryFileID uuid.UUID) (data []byte, fileName, contentType string, err error)
}

// SaveMemoryInput carries the fields of a new memory.
type SaveMemoryInput struct {
	ProjectID *uuid.UUID
	AccountID *uuid.UUID
	Content   string
	// Files are stored with the memory in the same request. Empty is the normal
	// case — a memory is still plain text — and Content may then be blank: a
	// memory that only carries a template is a memory too.
	Files []MemoryFileInput
}

// MemoryFileInput is one file to put into a memory, as the caller holds it:
// bytes in hand, from a multipart form field or from an MCP client's local file.
type MemoryFileInput struct {
	FileName string
	// ContentType is the client's guess and may be empty.
	ContentType string
	Data        []byte
}

// AddSkillInput carries fields to add a skill.
type AddSkillInput struct {
	// PackageID attaches a workspace catalog skill (skill_packages) instead of
	// supplying content inline. When set, the service takes the name, source
	// and SKILL.md text from the package, so a rename in the catalog can never
	// leave an agent holding a stale name.
	PackageID    *uuid.UUID
	SkillName    string
	SkillSource  string
	SkillContent string
	SourceURL    *string
	Triggers     []string
}

// UpdateSkillInput carries mutable skill fields.
type UpdateSkillInput struct {
	SkillContent *string
	Triggers     []string
	IsEnabled    *bool
}
