// Package agentdom defines the AI Agent aggregate and its domain contracts.
package agentdom

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	roledom "github.com/InterstormPRO/interstorm/services/api/internal/domain/role"
)

// Agent represents an AI agent. A project-scoped agent (AgentScope ==
// AgentScopeProject) belongs to exactly one project (ProjectID set); a
// global agent (AgentScope == AgentScopeGlobal) belongs to none (ProjectID
// is the zero value, uuid.Nil) and is instead attached to zero or more
// projects indirectly via project_members rows, the same "add a member"
// mechanism used for humans (see project.MemberService.AddMember). This
// mirrors the existing ProjectMember.UserID convention ("zero-value for
// agent members") rather than using a pointer, to avoid rippling a type
// change through every existing project-scoped call site.
type Agent struct {
	ID        uuid.UUID
	ProjectID uuid.UUID // zero value (uuid.Nil) for global-scope agents
	// AgentScope is "project" (default) or "global". See the Agent doc
	// comment above.
	AgentScope AgentScope
	// Roles are the platform roles attached to this agent: what it may do via
	// admin-shaped tools (create users, manage roles, manage projects) when
	// acting with no project context. Only populated for AgentScopeGlobal
	// agents (by ListGlobalAgents, FindAgentByID and CreateGlobalAgent); empty
	// means no platform-wide permissions.
	Roles  []roledom.Summary
	Name   string
	Handle string
	// Description is free text describing what this agent is for. Shown to
	// Jev (the AI decision API, see internal/platform/jev) as the criteria
	// description when deciding which agent should handle a chat in Auto
	// mode, or whether to assign it a task — see ComposeJevDescription,
	// which appends this agent's provider/model at call time rather than
	// storing them merged into this field.
	Description string
	// AvatarKey and AvatarThumbKey are object-storage keys for the two
	// server-generated avatar variants (256x256 full, 64x64 thumb). Both nil
	// when no avatar has been uploaded. See attachmentdom.AvatarService.
	AvatarKey       *string
	AvatarThumbKey  *string
	AgentType       string // llm | acp | provider_cli | chat
	LLMProvider     string
	LLMModel        string
	LLMAPIKeySecret string // reference to secrets store entry
	LLMBaseURL      string
	// ACPProvider is one of claude-code | codex | gemini-cli | goose | opencode | custom;
	// nil for llm-type agents.
	ACPProvider *string
	// ACPCommand is the command + args used to launch the ACP server. Only
	// meaningful (and required) when ACPProvider == "custom" — the other
	// built-in providers resolve a default command themselves: claude-code /
	// codex / gemini-cli via the OpenHands SDK's own provider registry, goose
	// via a small local override in apps/acp-bridge's runner.py (the SDK's
	// registry doesn't know about goose).
	ACPCommand []string
	// ACPModel/ACPEffort optionally pin the model and reasoning effort the
	// ACP agent runs with; empty means the provider's own default. Only
	// meaningful for acp-type agents.
	ACPModel  string
	ACPEffort string
	// CLIProvider is one of claude-code | codex | cursor-agent | gemini-cli;
	// nil unless AgentType == provider_cli. Unlike ACPProvider (which names
	// the ACP client the *user's own machine* runs via apps/acp-bridge),
	// CLIProvider names which coding CLI Goose itself shells out to *inside*
	// agent-runner's own sandbox/environment container, using Goose's "CLI
	// providers" feature (GOOSE_PROVIDER=<CLIProvider>) — see
	// docs/ai-agent/overview.md's provider_cli section. Turn control still
	// goes through the exact same goose serve + ACP client path llm-type
	// agents use; only the underlying model provider differs.
	CLIProvider *string
	// CLIModel is passed through as GOOSE_MODEL when CLIProvider is set —
	// provider-specific free text (e.g. "sonnet"/"haiku" for claude-code),
	// not validated against Interstorm PRO's own LLM model catalog.
	CLIModel string
	// CLIAuthMode is "api_key" or "login" (default). Goose itself never
	// brokers auth for a CLI provider — "Goose doesn't handle
	// authentication, it assumes the underlying CLI is already logged in
	// and functional" — so this is entirely about how *Interstorm PRO* gets that CLI
	// authenticated: "api_key" injects CLIAPIKeySecret under that CLI's own
	// native non-interactive auth env var (see
	// CLIProvidersWithAPIKeyAuth); "login" requires the user to run the
	// CLI's own interactive login command in the agent's default
	// environment's terminal. cursor-agent supports "login" only in this
	// version.
	CLIAuthMode string
	// CLIAPIKeySecret is the encrypted value stored in
	// agents.cli_api_key_secret — decrypt with secret.Encryptor before
	// injecting into a container. Empty when CLIAuthMode is "login" or
	// unset. Never log this field.
	CLIAPIKeySecret string
	// CLILoginVerifiedAt is set by the "Verify login" action — a file-
	// existence probe run inside DefaultEnvironmentID, never an actual CLI
	// invocation (see docs/ai-agent/overview.md). Advisory only: never
	// re-validated automatically, so a login that later expires or is
	// revoked won't clear this. nil until the user has verified at least
	// once.
	CLILoginVerifiedAt *time.Time
	// HasACPBridgeToken reports whether a local-bridge auth token has been
	// generated; the token itself (and its hash) are never exposed here.
	HasACPBridgeToken bool
	// ACPBridgeTokenHash is the SHA-256 hex digest of the current bridge
	// token, used only for verification — never serialized to API responses.
	ACPBridgeTokenHash string
	// HasMCPAPIKey reports whether an MCP API key has been generated; the
	// key itself (and its hash) are never exposed here.
	HasMCPAPIKey bool
	// SystemPrompt, GitCommitterName, and GitCommitterEmail are LLM-shaped —
	// an ACP agent runs via the user's own local ACP client (see
	// ACPProvider), which owns its own system prompt and git identity, so
	// Interstorm PRO never forwards these; they stay zero-valued on acp-type agents
	// (see CreateAgent/UpdateAgent in service/agent). A chat agent has no
	// sandbox at all, so it accepts SystemPrompt but never the git identity
	// fields.
	SystemPrompt      string
	MaxIterations     int
	TimeoutMinutes    int
	GitCommitterName  string
	GitCommitterEmail string
	// DockerEnabled opts this agent into agent-runner's per-conversation
	// Docker-in-Docker sandbox sidecar (see
	// services/agent-runner/internal/sandbox/docker/dind.go and
	// services/agent-runner/internal/sandbox/k8s/dind.go) — off by default, since
	// most agents never run a Docker command and the sidecar is a real
	// per-session cost (a privileged container plus a private network) to
	// start unconditionally. LLM-only, same as SystemPrompt/GitCommitter*
	// above — an ACP agent's sandboxing is owned by the user's own local ACP
	// client, not agent-runner, and a chat agent runs no sandbox at all.
	DockerEnabled bool
	// DefaultEnvironmentID, when set, is the static environment
	// (environmentdom.Environment) this agent's conversations attach to by
	// default instead of getting a fresh ephemeral sandbox — see
	// docs/ai-agent/environment-management.md. Only meaningful for
	// project-scoped agents: a global agent has no single project's
	// environments to default to, so this stays nil for
	// AgentScopeGlobal agents (enforced by CreateAgent/UpdateAgent, not a
	// DB constraint — see that validation for why). Overridable per
	// conversation at chat-start.
	//
	// MANDATORY (not just optional) for AgentType == provider_cli: a
	// provider_cli agent's underlying CLI persists its own login
	// credentials on disk, which must survive across conversations/turns —
	// only a static environment's persistent volume provides that, so this
	// type never falls back to an ephemeral sandbox. Enforced by
	// CreateAgent/UpdateAgent and re-checked at every conversation start
	// (resolveConversationEnvironment), never just at creation time.
	//
	// Never set for AgentType == chat: a chat agent runs no container at
	// all, so it has no environment to attach to (rejected by
	// CreateAgent/UpdateAgent along with DockerEnabled).
	DefaultEnvironmentID *uuid.UUID
	// DefaultFolderID, when set, is which folder
	// (environmentdom.EnvironmentFolder) inside DefaultEnvironmentID this
	// agent's conversations should work in by default — meaningless
	// without DefaultEnvironmentID also being set, since a folder only
	// ever belongs to exactly one environment (enforced by
	// CreateAgent/UpdateAgent, not a DB constraint — see that validation
	// for why). Overridable per conversation at chat-start, same as
	// DefaultEnvironmentID.
	DefaultFolderID *uuid.UUID
	// EscalationAgentID, set only on AgentTypeChat, points at the llm-type
	// "sandbox twin" this chat agent's conversations switch to while their
	// code_interpreter flag is on (phase 3.2, Code Interpreter). Created
	// lazily by EnsureEscalationAgent on the first toggle-on and reused by
	// every conversation of this chat agent afterwards — see migration
	// 000097_chat_mode.sql's doc comment for why the link lives here and
	// not only on agent_conversations.
	EscalationAgentID *uuid.UUID
	// SelfVerifyEnabled is the per-chat-agent switch for the bundled
	// self-verify skill (phase 3.3): when true (the default), an escalated
	// sandbox is told to check its own result before answering; when false
	// the runner leaves that skill out. Meaningless on other agent types.
	SelfVerifyEnabled bool
	// VisionEnabled is the chat agent's multimodal switch (migration 000119):
	// when true, the runner sends an attached image as an image part on the turn
	// that carries it, so the model sees the picture itself. When false the
	// runner never sends image parts and falls back to the stored visual
	// description (conversation_attachments.extract_text), which every text-only
	// provider can still read. Meaningless on other agent types, where it is
	// rejected rather than stored.
	VisionEnabled bool
	// RagMode is the chat agent's knowledge-base mode (see the RagMode*
	// constants): "off" (the default) searches only when the model calls
	// rag_search, "auto" searches the bound bases before every turn.
	// Meaningless on other agent types, where it is rejected rather than
	// stored.
	RagMode string
	// WebEnabled is the agent's own internet switch (migration 000125): when true
	// — the default for every agent of every type — the web tools answer its calls.
	// When false they answer status "disabled", whatever the deployment's row says.
	// It is a kill switch rather than a grant: web access is on by default because
	// the platform, not the agent, makes every outbound call under the same
	// budgets and the same address guard. Meaningful on every agent type, unlike
	// the chat-only switches above, because the API authorizes a tool call against
	// the calling agent's own row.
	WebEnabled bool
	// ParallelismLimit caps how many of this agent's conversations may be
	// status "running" at once, across every project it belongs to (a global
	// agent's conversations all still share the same default
	// environment/working directory regardless of which project triggered
	// them, so this is never scoped per-project). Defaults to 1: without an
	// explicit opt-in, an agent works through its conversations one at a
	// time rather than racing several turns against the same working
	// directory — see https://github.com/Paca-AI/paca/issues/462. A trigger
	// that would exceed it is held in agent_pending_triggers instead of
	// being dispatched — see PendingTrigger.
	ParallelismLimit int
	CreatedBy        *uuid.UUID
	CreatedAt        time.Time
	UpdatedAt        time.Time
	DeletedAt        *time.Time
	// Member ID in project_members (populated on create / list)
	MemberID   *uuid.UUID
	MCPServers []*AgentMCPServer
	Skills     []*AgentSkill
	EnvVars    []*AgentEnvironmentVariable
}

// AgentType values.
//
// llm/provider_cli agents run inside a per-conversation sandbox (or a static
// environment) driven over ACP by agent-runner; acp agents run entirely on
// the user's own machine via apps/acp-bridge; chat agents are agent-runner's
// in-process LLM loop (internal/chatloop) with MCP tools but no sandbox — see
// docs/ai-agent/overview.md's "chat agents" section.
const (
	AgentTypeLLM         = "llm"
	AgentTypeACP         = "acp"
	AgentTypeProviderCLI = "provider_cli"
	AgentTypeChat        = "chat"
)

// RagMode values — the chat agent's knowledge-base mode (phase 4, task 4.4).
//
// RagModeOff leaves searching to an explicit rag_search tool call. RagModeAuto
// makes agent-runner search the agent's bound bases with the user's message
// before the first model call and put the best fragments in the prompt, so a
// library-style question is answered with citations without the model having
// to decide to search. Meaningless on every other agent type.
const (
	RagModeOff  = "off"
	RagModeAuto = "auto"
)

// NormalizeRagMode validates a requested mode, treating an empty value as the
// default rather than as an error (a client that omits the field means "off").
func NormalizeRagMode(v string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", RagModeOff:
		return RagModeOff, nil
	case RagModeAuto:
		return RagModeAuto, nil
	default:
		return "", ErrRagModeInvalid
	}
}

// ChatAgentForbiddenFields lists request fields a chat agent never accepts:
// it has no sandbox (DockerEnabled, DefaultEnvironmentID/DefaultFolderID) and
// no local CLI or ACP client (ACP*/CLI* fields). Kept here, next to the type
// constants, so validation and documentation can't drift apart.
var ChatAgentForbiddenFields = []string{
	"acp_provider",
	"acp_command",
	"acp_model",
	"acp_effort",
	"cli_provider",
	"cli_model",
	"cli_auth_mode",
	"cli_api_key",
	"git_committer_name",
	"git_committer_email",
	"docker_enabled",
	"default_environment_id",
	"default_folder_id",
}

// Conversation source-channel values. A conversation's channel records which
// UI/API surface started it; it is deliberately separate from TriggerType,
// which records *why* the agent ran. Existing task/comment/automation runs
// keep the default "task"; the "Диалоги" tab writes "chat"; "api" is
// reserved for service-account-started conversations.
const (
	SourceChannelTask = "task"
	SourceChannelChat = "chat"
	SourceChannelAPI  = "api"
)

// ValidSourceChannels is the set of allowed source_channel values — kept in
// sync with the agent_conversations_source_channel_check constraint in
// migration 000093_chat_conversations.sql.
var ValidSourceChannels = map[string]bool{
	SourceChannelTask: true,
	SourceChannelChat: true,
	SourceChannelAPI:  true,
}

// IsValidSourceChannel reports whether s is an allowed source_channel value.
func IsValidSourceChannel(s string) bool {
	return ValidSourceChannels[s]
}

// AgentScope discriminates a project-owned agent from an instance-wide
// (global) one. See the Agent doc comment.
type AgentScope string

// AgentScope values.
const (
	AgentScopeProject AgentScope = "project"
	AgentScopeGlobal  AgentScope = "global"
)

// ACPProvider values.
const (
	ACPProviderClaudeCode = "claude-code"
	ACPProviderCodex      = "codex"
	ACPProviderGeminiCLI  = "gemini-cli"
	ACPProviderGoose      = "goose"
	ACPProviderOpenCode   = "opencode"
	ACPProviderCustom     = "custom"
)

// ValidACPProviders is the set of allowed acp_provider values.
var ValidACPProviders = map[string]bool{
	ACPProviderClaudeCode: true,
	ACPProviderCodex:      true,
	ACPProviderGeminiCLI:  true,
	ACPProviderGoose:      true,
	ACPProviderOpenCode:   true,
	ACPProviderCustom:     true,
}

// CLIProvider values — see Agent.CLIProvider's doc comment. Deliberately a
// separate set from ACPProvider's, even though claude-code/codex/gemini-cli
// spell the same as three ACP provider values: the two enumerate unrelated
// concepts (which CLI Goose shells out to inside agent-runner's own sandbox,
// vs. which ACP client the user's own machine runs), and CLIProvider adds
// cursor-agent, which has no ACP-provider equivalent.
const (
	CLIProviderClaudeCode = "claude-code"
	CLIProviderCodex      = "codex"
	CLIProviderCursor     = "cursor-agent"
	CLIProviderGeminiCLI  = "gemini-cli"
)

// ValidCLIProviders is the set of allowed cli_provider values.
var ValidCLIProviders = map[string]bool{
	CLIProviderClaudeCode: true,
	CLIProviderCodex:      true,
	CLIProviderCursor:     true,
	CLIProviderGeminiCLI:  true,
}

// CLIAuthMode values — see Agent.CLIAuthMode's doc comment.
const (
	CLIAuthModeAPIKey = "api_key"
	CLIAuthModeLogin  = "login"
)

// CLIProvidersWithAPIKeyAuth is the set of cli_provider values that support
// CLIAuthModeAPIKey — each CLI's own native non-interactive auth env var
// (see executor/providercli's per-adapter APIKeyEnvVar on the agent-runner
// side), completely independent of Goose's own provider/API-key mechanism,
// which does not apply once GOOSE_PROVIDER names a CLI provider. cursor-agent
// is left out even though a CURSOR_API_KEY env var is confirmed to exist
// (see providercli's cursor_agent.go, APIKeyEnvVar's own doc comment) —
// deliberately not wired up yet, left as a follow-up.
var CLIProvidersWithAPIKeyAuth = map[string]bool{
	CLIProviderClaudeCode: true,
	CLIProviderCodex:      true,
	CLIProviderGeminiCLI:  true,
}

// AgentMCPServer is a custom MCP server configuration attached to an agent.
type AgentMCPServer struct {
	ID         uuid.UUID
	AgentID    uuid.UUID
	ServerName string
	Transport  string // stdio | sse | http
	Command    *string
	Args       []string
	URL        *string
	Env        map[string]string
	IsEnabled  bool
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// AgentEnvironmentVariable is a secret environment variable injected into an
// agent's sandbox container at run time. Value is always stored encrypted;
// the plaintext is never persisted on this struct once it round-trips
// through the repository.
type AgentEnvironmentVariable struct {
	ID             uuid.UUID
	AgentID        uuid.UUID
	Key            string
	EncryptedValue string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// AgentSkill is a skill associated with an agent.
type AgentSkill struct {
	ID      uuid.UUID
	AgentID uuid.UUID
	// PackageID links this skill to the workspace catalog (skill_packages)
	// when it was attached as a multi-file skill. Nil for an inline,
	// marketplace or github_url skill, whose content is all there is — see
	// migration 000096_skill_packages.sql.
	PackageID    *uuid.UUID
	SkillName    string
	SkillSource  string // inline | marketplace | github_url | uploaded | git
	SkillContent string
	SourceURL    *string
	Triggers     []string
	IsEnabled    bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// AgentMemory is one thing an agent chose to remember across conversations —
// see migration 000095_agent_memories.sql for the scoping rules.
//
// A memory is plain text, deliberately (not a summary, not a transcript
// excerpt): it is pasted verbatim into the system prompt, so it has to read
// correctly on its own, outside the conversation it came from.
type AgentMemory struct {
	ID      uuid.UUID
	AgentID uuid.UUID
	// ProjectID scopes a memory to the project it was learned in; nil means a
	// global (project-less) conversation. Recall matches the scope exactly, so
	// one project's memories never surface in another.
	ProjectID *uuid.UUID
	// AccountID is the human who taught it, when there was one. Attribution
	// only — the owner of a memory is the agent.
	AccountID *uuid.UUID
	Content   string
	CreatedAt time.Time
	// LastUsedAt is the last time recall put this memory into a prompt; nil
	// until the first time.
	LastUsedAt *time.Time
	// Files are the objects this memory keeps next to its text — a template,
	// a logo, a reference sheet. Populated by the list queries (one query for
	// the whole page, not one per memory); empty for a text-only memory, which
	// is what every memory was before files existed.
	Files []AgentMemoryFile
}

// AgentMemoryFile is one file a memory keeps, joining the shared files
// registry (the same row task attachments and conversation artifacts use) to
// agent_memories — see migration 000141_agent_memory_files.sql.
//
// The bytes are the point: a memory file is delivered to the agent's working
// environment whole, so a sandbox agent can open a .pptx template with its own
// tools instead of being told about it. ExtractText is only the text a turn
// without a filesystem can carry.
type AgentMemoryFile struct {
	ID       uuid.UUID
	MemoryID uuid.UUID
	// AgentID and ProjectID are the memory's own scope, denormalised onto the
	// row so the cold-start query ("every file this agent remembers here") is
	// one indexed read instead of a join plus a scope check.
	AgentID   uuid.UUID
	ProjectID *uuid.UUID
	// AccountID is the human who put the file there, when there was one; nil
	// for something the agent stored on its own initiative.
	AccountID *uuid.UUID
	FileID    uuid.UUID
	// ExtractStatus is one of attachmentdom's Extract* values — the same
	// vocabulary a conversation attachment uses, so one meaning covers
	// "was this file's text read".
	ExtractStatus string
	// ExtractText is the text pulled out of the file at upload time, capped by
	// attachmentdom.MaxStoredExtractChars. Empty whenever ExtractStatus is not
	// "ready".
	ExtractText string
	CreatedAt   time.Time
	// File is the stored object's metadata (name, type, size, storage key),
	// joined in by the list and find queries. A caller that only needs to know
	// a file exists need not read it.
	File *attachmentdom.File
}

// MaxMemoryContentLength caps one memory. A long one would crowd out the rest
// of the system prompt and stop being a "fact" at all; 4000 characters is
// roughly a page of text.
const MaxMemoryContentLength = 4000

// MaxMemoryFilesPerMemory caps how many files one memory may carry. A memory is
// a handful of things an agent keeps, and every file in it is re-delivered to
// every future conversation's working directory — an unbounded set would turn
// the memory tab into a file dump and make a cold start pay for it.
const MaxMemoryFilesPerMemory = 5

// MaxMemoryDeliveryBytes caps the total volume of one agent's memory files that
// the runner writes into a working environment (services/agent-runner's
// executor/memory_files.go). It is the same figure as the attachment policy's
// per-turn volume, because the two are the same kind of cost: bytes copied into
// a container the agent works in.
const MaxMemoryDeliveryBytes = 40 * 1024 * 1024 // 40 MiB

// ReservedSkillNames are names the ai-agent service assigns itself, per
// conversation trigger type, as fixed scaffolding (see
// services/ai-agent/src/agent/trigger_skills.py). They are always appended
// to an agent's skill list and are not meant to be user- or plugin-editable;
// a skill with one of these names would collide and fail conversation setup
// (AgentContext rejects duplicate skill names). Keep in sync with
// trigger_skills.py's get_trigger_skill().
var ReservedSkillNames = map[string]bool{
	"interstorm-trigger-task-assigned":     true,
	"interstorm-trigger-doc-comment":       true,
	"interstorm-trigger-chat":              true,
	"interstorm-trigger-description-write": true,
	"interstorm-trigger-automation":        true,
}

// IsReservedSkillName reports whether name is one of the fixed trigger-skill
// names reserved by the ai-agent runtime (see ReservedSkillNames). Both
// agent-owned skills and plugin-contributed skills are checked against this
// at creation/validation time.
func IsReservedSkillName(name string) bool {
	return ReservedSkillNames[name]
}

// SkillTemplate is a reusable, hardcoded skill definition that users can
// browse and apply when configuring their agents.  Templates are defined
// in code (not in the database) so they are always available without
// migrations and cannot be accidentally deleted.
type SkillTemplate struct {
	Slug        string   `json:"slug"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Content     string   `json:"content"`
	Triggers    []string `json:"triggers"`
}

// ConversationAudience discriminates who may read/write a conversation's
// transcript. It is a STORED GENERATED column (see migration
// 000038_add_agent_conversation_audience) derived from chat_session_id /
// actor_account_id, so it can never drift from those source columns.
type ConversationAudience string

// ConversationAudience values.
const (
	// AudienceOwnerPrivate marks a chat conversation (project chat backed by a
	// chat session, or global chat backed by actor_account_id): only the acting
	// member (project) or actor user (global) may read/write the transcript.
	AudienceOwnerPrivate ConversationAudience = "owner_private"
	// AudienceProjectShared marks a sessionless run (task_assigned /
	// comment_mention / description_write / automation_message): any project
	// member with agents:read may read it.
	AudienceProjectShared ConversationAudience = "project_shared"
)

// ContextItemType discriminates which kind of resource a ContextItemRef
// points at.
type ContextItemType string

// ContextItemType values.
const (
	ContextItemTask         ContextItemType = "task"
	ContextItemDoc          ContextItemType = "doc"
	ContextItemConversation ContextItemType = "conversation"
	ContextItemAutomation   ContextItemType = "automation"
	ContextItemAnnotation   ContextItemType = "annotation"
)

// ContextItemRef is a reference to a Task, Doc, Conversation, or Automation
// the user attached to a chat message from the frontend composer's
// context-item picker (shown as removable badges above the composer). It
// rides the send-message DTOs → the Redis/Valkey trigger stream (JSON-
// encoded into a single flat string field, since AppendFlat needs scalar
// values — see agentsvc.Service.publishTrigger) → agent-runner, which
// renders it into a "## Attached Context" prompt hint telling the agent
// which MCP tool to call for full details. It is also persisted verbatim
// (as a nested JSON array, not re-stringified) on the conversation's
// user_message event payload so the frontend can redisplay the badges when
// a conversation is reloaded. services/agent-runner keeps its own
// byte-identical copy of this type (internal/agent/context_item.go) since
// it is a separate Go module and cannot import this package — see that
// copy's doc comment.
type ContextItemRef struct {
	Type      ContextItemType `json:"type"`
	ID        string          `json:"id"`
	ProjectID *string         `json:"project_id,omitempty"`
	Title     string          `json:"title"`
}

// MaxContextItems bounds how many ContextItemRefs a single send-message
// request may carry — see ValidateContextItems. The UI's composer never
// stages more than a handful; this just keeps a malformed or abusive client
// payload from ballooning the persisted event row and every prompt built
// from it.
const MaxContextItems = 20

// MaxContextItemTitleLength bounds ContextItemRef.Title — see
// ValidateContextItems.
const MaxContextItemTitleLength = 500

// ValidateContextItems rejects a client-supplied context_items payload that
// is too large or malformed: too many items, an unrecognized Type, a blank
// ID, or an oversized Title. Called at the HTTP boundary (see the
// send-message/chat-session handlers) before the items are persisted
// verbatim and rendered into every subsequent prompt — see ContextItemRef's
// own doc comment for that data flow.
func ValidateContextItems(items []ContextItemRef) error {
	if len(items) > MaxContextItems {
		return fmt.Errorf("context_items: at most %d items allowed, got %d", MaxContextItems, len(items))
	}
	for i, item := range items {
		switch item.Type {
		case ContextItemTask, ContextItemDoc, ContextItemConversation, ContextItemAutomation, ContextItemAnnotation:
		default:
			return fmt.Errorf("context_items[%d]: unknown type %q", i, item.Type)
		}
		if item.ID == "" {
			return fmt.Errorf("context_items[%d]: id is required", i)
		}
		if utf8.RuneCountInString(item.Title) > MaxContextItemTitleLength {
			return fmt.Errorf("context_items[%d]: title exceeds %d characters", i, MaxContextItemTitleLength)
		}
	}
	return nil
}

// AgentConversation tracks each OpenHands conversation session.
type AgentConversation struct {
	ID        uuid.UUID
	AgentID   uuid.UUID
	ProjectID uuid.UUID // zero value (uuid.Nil) for a global-chat conversation
	// SourceChannel records which surface started this conversation — see
	// SourceChannelTask/SourceChannelChat/SourceChannelAPI. Empty is treated
	// as "task" by the repository, matching the column's default, so older
	// in-memory callers that never set it keep working unchanged.
	SourceChannel string // task | chat | api
	TriggerType   string // task_assigned | comment_mention | chat_message | description_write | automation_message
	TaskID        *uuid.UUID
	CommentID     *uuid.UUID
	ChatSessionID *uuid.UUID
	// TriggeredByMemberID is nil for conversations triggered by the
	// automation-workflow engine (no human member behind it) OR by the
	// global chat (ActorAccountID is set instead — see below). Never set
	// together with ActorAccountID.
	TriggeredByMemberID *uuid.UUID
	// ActorAccountID is set only for a global-chat conversation (ProjectID is
	// uuid.Nil): the human user who sent the message, identified directly
	// since there may be no project_members row for them at all.
	ActorAccountID *uuid.UUID
	// Audience is the derived transcript audience (owner_private |
	// project_shared) — see ConversationAudience. Read-only on this entity:
	// it is a generated column, never set by the repository on write.
	Audience ConversationAudience
	Status   string // queued | running | paused | finished | failed | stopped
	// EnvironmentID/EnvironmentFolderID are set only when this conversation
	// is attached to a static environment (environmentdom.Environment)
	// instead of getting a fresh ephemeral sandbox — see
	// docs/ai-agent/environment-management.md. Replaced the old
	// ContainerID/HostPort/RepoCloneURL/BranchName/PersistenceDir columns
	// (migration 000042_add_environments.sql), which encoded a
	// different cardinality (one conversation owning one container) that a
	// many-conversations-to-one-environment model doesn't fit.
	EnvironmentID       *uuid.UUID
	EnvironmentFolderID *uuid.UUID
	// CodeInterpreter is the composer's "Code Interpreter" toggle (phase
	// 3.1): while true, this conversation's turns run in the linked sandbox
	// agent (EscalatedAgentID) instead of the chat loop. Per conversation,
	// not per agent — see migration 000097_chat_mode.sql.
	CodeInterpreter bool
	// EscalatedAgentID is the agent a code_interpreter turn actually runs
	// in. Filled from the chat agent's own EscalationAgentID when the flag
	// is turned on; nil on a conversation that never escalated.
	EscalatedAgentID *uuid.UUID
	IterationCount   int
	// InputTokens/OutputTokens/TotalTokens/CostUSD are computed live from
	// agent_conversation_events (event_type = 'turn_usage'), the same
	// pattern IterationCount uses — see conversationCols's doc comment in
	// the postgres repository. CostUSD is nil until at least one turn has
	// reported a cost.
	InputTokens  int64
	OutputTokens int64
	TotalTokens  int64
	CostUSD      *float64
	// LastMessageSnippet is the transcript's newest dialogue line, truncated by
	// the server to 160 characters. Computed live from agent_conversation_events
	// on read (see conversationCols's lastMessageSnippetCol), never stored, and
	// nil when the conversation has no message text yet — a draft session or a
	// run that only called tools. It exists for list surfaces (the sites studio
	// chat archive) that must show a preview without fetching each
	// conversation's events; nothing writes back to it.
	LastMessageSnippet *string
	ErrorMessage       *string
	RepoPluginID       *uuid.UUID
	PRUrl              *string
	// Title is nil until either goose names the underlying ACP session
	// itself (agent-runner's best-effort copy — see
	// docs/ai-agent/agent-runner-service.md) or the user renames the
	// conversation directly (UpdateConversationTitle, which also sets
	// TitleSetByUser so agent-runner's own copy never overwrites it again).
	// A nil Title has no stored default: the frontend falls back to
	// displaying the agent's name instead.
	Title          *string
	TitleSetByUser bool
	// DeletedAt marks a soft-deleted conversation — see
	// GetConversation/GetGlobalConversation, which treat a non-nil value as
	// ErrConversationNotFound for user-facing reads. Deliberately NOT
	// filtered out of the raw repository lookup by id (FindConversationByID)
	// that worker.AgentQueueConsumer and internal/service/agent's own
	// automation-resume path use — those must keep resolving a
	// just-deleted conversation. Never a hard DELETE: see this entity's
	// migration (000058_add_conversation_title.sql) doc comment for why.
	DeletedAt  *time.Time
	StartedAt  *time.Time
	FinishedAt *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
	// Populated by JOIN
	AgentName   string
	AgentHandle string
	TaskTitle   *string
}

// Event types of agent_conversation_events the API itself reads or appends.
// The transcript is mostly agent-runner's to write (its handler uses the same
// literal names — see services/agent-runner/internal/handler/handler.go), so
// these are the two regenerate depends on rather than a full list.
const (
	// EventUserMessage carries the person's own message, and is the row
	// regenerate replays: the API never sees the text again after the turn, so
	// the transcript is the only place the question still exists.
	EventUserMessage = "user_message"
	// EventTurnRestarted is regenerate's boundary marker. Appended once per
	// regenerate with payload {"supersede_after": <event_index of the
	// user_message being replayed>}; every event written between that message
	// and the marker — the answer being replaced, but not the question, which
	// stays the transcript's only user_message — is hidden by
	// ListConversationEvents rather than deleted, so the table stays
	// append-only and what the model actually said first survives.
	EventTurnRestarted = "turn_restarted"
)

// AgentConversationEvent is a single event emitted by the OpenHands SDK.
type AgentConversationEvent struct {
	ID             uuid.UUID
	ConversationID uuid.UUID
	EventIndex     int
	EventType      string
	EventSource    string // agent | user | system
	Payload        map[string]any
	CreatedAt      time.Time
}

// PendingTrigger is a trigger held back from dispatch, either because its
// agent was already at ParallelismLimit running conversations (see
// Agent.ParallelismLimit's doc comment) or because its target environment
// folder already had another conversation running in it, from any agent
// (see checkFolderCapacity's doc comment) — EnvironmentID/EnvironmentFolderID
// are nil in the former case. Topic/Payload are exactly what would have
// been passed to the service's publishTrigger at the moment the
// conversation was created; AdvanceQueue/AdvanceFolderQueue replay them
// unchanged once a slot frees up. Payload is a flat string map (not
// arbitrary JSON) because that's what publishTrigger's own AppendFlat call
// requires.
type PendingTrigger struct {
	ID             uuid.UUID
	AgentID        uuid.UUID
	ConversationID uuid.UUID
	Topic          string
	Payload        map[string]string
	// EnvironmentID/EnvironmentFolderID mirror the same fields already
	// embedded (as strings) in Payload — promoted to first-class fields so
	// DequeueOldestPendingTriggerForFolder can find "whichever queued
	// trigger, from any agent, was waiting on this folder" without parsing
	// Payload. nil for a trigger that was only ever blocked by its agent's
	// own ParallelismLimit (no shared folder to protect).
	EnvironmentID       *uuid.UUID
	EnvironmentFolderID *uuid.UUID
	CreatedAt           time.Time
}

// OnBusy policy values a client may pass when sending an interactive chat
// message to an agent that is already at ParallelismLimit running
// conversations — see ChatSessionService.SendChatMessage's doc comment. The
// zero value "" ("ask") is the default: the call fails with
// apierr.CodeAgentParallelismLimitReached instead of creating anything,
// leaving it to the caller to re-request with one of the two values below.
const (
	// OnBusyQueue creates the conversation and holds its trigger in
	// PendingTrigger instead of dispatching it — the same behavior every
	// non-interactive trigger (task_assigned, comment_mention, etc.) always
	// gets, since there's no human to ask in those cases.
	OnBusyQueue = "queue"
	// OnBusyForce skips the parallelism check entirely and dispatches
	// immediately, exceeding ParallelismLimit if necessary — today's
	// unconditional pre-feature behavior.
	OnBusyForce = "force"
)

// AgentChatSession is a persistent chat session between a user and an agent.
// A project-scoped session (started from a project's own chat) has
// ProjectID and MemberID set and ActorAccountID nil; a global-chat session
// (started from the home page / admin pages, no project context) has
// ProjectID and MemberID zero-valued and ActorAccountID set instead — the
// human's identity carried directly, since they may not be a member of any
// project.
type AgentChatSession struct {
	ID             uuid.UUID
	AgentID        uuid.UUID
	ProjectID      uuid.UUID // zero value (uuid.Nil) for a global chat session
	MemberID       uuid.UUID // zero value (uuid.Nil) for a global chat session
	ActorAccountID *uuid.UUID
	Title          *string
	LastMessageAt  *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}
