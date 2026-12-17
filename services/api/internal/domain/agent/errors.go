package agentdom

import (
	"errors"
	"strings"
)

// Agent errors
var (
	ErrAgentNotFound = errors.New("agent not found")
	// ErrInvalidCursor is returned when an agent-list cursor cannot be decoded.
	ErrInvalidCursor      = errors.New("agent: invalid pagination cursor")
	ErrAgentHandleTaken   = errors.New("agent handle already in use")
	ErrAgentHandleInvalid = errors.New("agent handle is invalid")
	ErrAgentNameInvalid   = errors.New("agent name is empty or invalid")
	ErrAgentTypeInvalid   = errors.New("agent_type must be one of: llm, acp, provider_cli, chat")
	ErrACPProviderInvalid = errors.New("acp_provider must be one of: claude-code, codex, gemini-cli, goose, opencode, custom")
	ErrACPCommandRequired = errors.New("acp_command is required when acp_provider is custom")
	ErrACPModelInvalid    = errors.New("acp_model and acp_effort must be at most 200 characters with no control characters")
	// ErrFieldNotSupportedForAgentType is returned when a create/update
	// request sets an LLM-only field (system_prompt, git_committer_name,
	// git_committer_email) on an ACP or provider_cli agent. Those agents'
	// local CLI owns its own system prompt and git identity, so storing the
	// value would silently never take effect. Callers wrap it with the
	// offending field names.
	ErrFieldNotSupportedForAgentType = errors.New("field not supported for this agent type")
	// ErrNotSupportedForACPAgent is returned when a caller tries to manage
	// an MCP server, skill, or environment variable on an ACP-type agent.
	// ACP agents run entirely in the user's own local CLI via the
	// interstorm-acp-bridge daemon — Interstorm PRO never forwards any of that
	// configuration into the ACP conversation (services/ai-agent's
	// acp_dispatch.py never reads agent_mcp_servers/agent_skills/
	// agent_environment_variables at all) — so accepting these calls for
	// an ACP agent would silently no-op rather than do anything.
	ErrNotSupportedForACPAgent = errors.New("not supported for ACP-type agents — the local ACP client owns its own tool/MCP/skill/environment configuration")
	// ErrDefaultEnvironmentInvalid is returned when default_environment_id
	// doesn't resolve to a static environment (environmentdom.Environment)
	// belonging to this agent's own project, or is set on a global-scope
	// agent — see Agent.DefaultEnvironmentID's doc comment for why a global
	// agent can never have one.
	ErrDefaultEnvironmentInvalid = errors.New("default environment must be a static environment belonging to this agent's own project")
	// ErrDefaultFolderInvalid is returned when default_folder_id doesn't
	// resolve to a folder belonging to this agent's own
	// default_environment_id, is set without a default_environment_id also
	// set, or is set on a global-scope agent — see
	// Agent.DefaultFolderID's doc comment.
	ErrDefaultFolderInvalid = errors.New("default folder must belong to this agent's own default environment")
	// ErrParallelismLimitRequiresIsolatedSandbox is returned when
	// parallelism_limit > 1 is requested for an agent that can't safely run
	// more than one conversation at once — see
	// agentsvc.requiresSerialDispatch's doc comment for the two cases this
	// covers: an ACP-type agent (apps/acp-bridge's own Runner rejects a
	// second concurrent turn sharing its session key rather than queueing
	// it) and any agent (LLM or provider_cli) attached to a static
	// DefaultEnvironmentID (its filesystem is shared across every
	// conversation attached to it, unlike the default ephemeral
	// per-conversation sandbox).
	ErrParallelismLimitRequiresIsolatedSandbox = errors.New("parallelism_limit greater than 1 is only supported for agents using an ephemeral per-conversation sandbox — not ACP-type agents or agents attached to a shared default environment")
	// ErrOnBusyInvalid is returned when on_busy is set to anything other
	// than "" (ask), OnBusyQueue, or OnBusyForce. Without this check an
	// unrecognized value (a client typo, e.g. "Queue") would silently fall
	// back to "ask" semantics inside checkParallelismCapacity/
	// checkFolderCapacity instead of surfacing the mistake.
	ErrOnBusyInvalid = errors.New(`on_busy must be "", "queue", or "force"`)
)

// Provider-CLI agent errors
var (
	ErrCLIProviderInvalid = errors.New("cli_provider must be one of: claude-code, codex, cursor-agent, gemini-cli")
	ErrCLIAuthModeInvalid = errors.New("cli_auth_mode must be one of: api_key, login")
	// ErrCLIProviderNoAPIKeyAuth is returned when cli_auth_mode=api_key is
	// requested for a cli_provider with no known non-interactive API-key
	// auth path — see agentdom.CLIProvidersWithAPIKeyAuth.
	ErrCLIProviderNoAPIKeyAuth = errors.New("this CLI provider does not support api_key auth mode — use login mode and log in via the environment terminal instead")
	// ErrDefaultEnvironmentRequiredForCLIProvider is returned when a
	// provider_cli agent is created/updated, or a conversation started for
	// one, without a default_environment_id resolving to a real
	// environment — a provider_cli agent's CLI login state must persist
	// across conversations, which only a static environment's persistent
	// volume provides; it never falls back to an ephemeral sandbox.
	ErrDefaultEnvironmentRequiredForCLIProvider = errors.New("provider_cli agents require a default_environment_id — CLI login state must persist across conversations")
	// ErrCLIProviderNotSupportedForGlobalAgents is returned when
	// agent_type=provider_cli is requested for a global-scope agent — see
	// Agent.DefaultEnvironmentID's doc comment on why a global agent has no
	// single project's environments to default to.
	ErrCLIProviderNotSupportedForGlobalAgents = errors.New("provider_cli agents are not supported for global-scope agents")
	// ErrAgentNotProviderCLI is returned by VerifyCLILogin for any other
	// agent_type.
	ErrAgentNotProviderCLI = errors.New("agent is not a provider_cli-type agent")
	// ErrChatAgentLLMRequired is returned when a chat agent is created or
	// updated without a complete LLM configuration. A chat agent runs its
	// own in-process LLM loop (services/agent-runner/internal/chatloop)
	// rather than shelling out to a CLI, so provider, model, API key and base
	// URL are all mandatory — unlike an llm agent, which may omit base_url
	// and let its provider resolve a default.
	ErrChatAgentLLMRequired = errors.New("chat agents require llm_provider, llm_model, llm_api_key and llm_base_url")
	// ErrRagModeInvalid is a rag_mode other than "off" or "auto".
	ErrRagModeInvalid = errors.New(`rag_mode must be "off" or "auto"`)
)

// Global agent errors
var (
	// ErrAgentNotGlobal is returned when a global-agent-only operation
	// (admin CRUD, global chat) targets a project-scoped agent.
	ErrAgentNotGlobal = errors.New("agent is not a global agent")
)

// MCP server errors
var (
	ErrMCPServerNotFound        = errors.New("MCP server not found")
	ErrMCPServerNameTaken       = errors.New("MCP server name already in use on this agent")
	ErrMCPServerCommandRequired = errors.New("command is required for stdio transport")
)

// Skill errors
var (
	ErrSkillNotFound     = errors.New("skill not found")
	ErrSkillNameTaken    = errors.New("skill name already in use on this agent")
	ErrSkillNameReserved = errors.New("skill name is reserved for internal agent scaffolding")
	// ErrSkillNameInvalid is returned for a skill name that would let the
	// on-disk SKILL.md path built from it (executor/skills.go's
	// buildSkillsTar, and providercli's claude_code.go SyncFiles) escape
	// the skills directory it's meant to land in — neither writer
	// sanitizes the name itself, so this is enforced once, here, at the
	// one place every skill name passes through before either ever sees
	// it.
	ErrSkillNameInvalid = errors.New("skill name must not be empty, \".\", \"..\", or contain \"/\" or \"\\\"")
	// ErrSkillAlreadyAttached is returned when a catalog skill is attached to
	// an agent that already has it — the checkbox is already ticked.
	ErrSkillAlreadyAttached = errors.New("skill package already attached to this agent")
)

// Memory errors
var (
	ErrMemoryNotFound = errors.New("memory not found")
	// ErrMemoryContentInvalid rejects a memory with no text and no files, or
	// one whose text is longer than MaxMemoryContentLength. A memory carries
	// either, never neither: with neither there is nothing to put in a prompt
	// and nothing to deliver to a working directory.
	ErrMemoryContentInvalid = errors.New("memory must carry text or at least one file, and at most 4000 characters of text")
)

// Memory file errors
var (
	ErrMemoryFileNotFound = errors.New("memory file not found")
	// ErrMemoryFileCountExceeded rejects a memory that would hold more files
	// than MaxMemoryFilesPerMemory.
	ErrMemoryFileCountExceeded = errors.New("memory already holds the maximum number of files")
	// ErrMemoryFilesUnsupported reports a deployment whose agent service was
	// wired without a memory-file store. It is a configuration gap, not a bad
	// request, so it is stated as such rather than passed off as an invalid
	// memory: the caller asked for something this instance cannot do.
	ErrMemoryFilesUnsupported = errors.New("this deployment cannot store memory files")
	// A file too large for a memory, or of a blocked extension, is reported
	// through the attachment domain's own sentinels (ErrAttachmentTooLarge,
	// ErrAttachmentTypeBlocked) rather than duplicated here: the ceilings are the
	// workspace upload policy's — the same ones a conversation upload is bound
	// by — and the service that enforces them is the attachment service's.
)

// Environment variable errors
var (
	ErrEnvVarNotFound    = errors.New("environment variable not found")
	ErrEnvVarKeyTaken    = errors.New("environment variable key already in use on this agent")
	ErrEnvVarKeyInvalid  = errors.New("environment variable key must start with a letter or underscore and contain only letters, digits, and underscores")
	ErrEnvVarKeyReserved = errors.New("environment variable key is reserved for internal sandbox configuration")
)

// Conversation errors
var (
	ErrConversationNotFound       = errors.New("conversation not found")
	ErrConversationNotRunning     = errors.New("conversation is not running")
	ErrConversationAlreadyStopped = errors.New("conversation is already stopped")
	// ErrConversationBusy is returned when a chat reply is sent while the
	// session's current conversation is still mid-turn (status "running").
	ErrConversationBusy = errors.New("agent is still responding to the previous message")
	// ErrConversationInvalidCursor is returned when a client-supplied
	// pagination cursor fails to decode.
	ErrConversationInvalidCursor = errors.New("invalid pagination cursor")
	// ErrConversationEventInvalidCursor is returned when a client-supplied
	// conversation-events window cursor (after/before) fails to decode.
	ErrConversationEventInvalidCursor = errors.New("invalid pagination cursor")
	// ErrCodeInterpreterRequiresChatAgent is returned when a conversation
	// whose agent is not agent_type=chat is switched into Code Interpreter
	// mode — only a chat agent has an llm-type sandbox twin to escalate to
	// (see Agent.EscalationAgentID).
	ErrCodeInterpreterRequiresChatAgent = errors.New("code interpreter mode is only available for chat agents")
	// ErrConversationNotRegenerable is returned when there is no completed turn
	// to replay: the conversation is still running or queued (its turn has not
	// ended, and it is the only concurrent writer of the transcript's
	// event_index), or it holds no user_message at all. Distinct from
	// ErrConversationBusy on purpose — the UI can offer "wait, then retry" for
	// one and has nothing to offer for a dialog that never had a question.
	ErrConversationNotRegenerable = errors.New("conversation has no finished turn to regenerate")
)

// Chat session errors
var (
	ErrChatSessionNotFound = errors.New("chat session not found")
)

// FieldNotSupportedError is the concrete error behind
// ErrFieldNotSupportedForAgentType; it carries the offending field names so
// the transport layer can expose them as structured details.
type FieldNotSupportedError struct {
	Fields []string
}

func (e *FieldNotSupportedError) Error() string {
	return ErrFieldNotSupportedForAgentType.Error() + ": " + strings.Join(e.Fields, ", ")
}

// Is makes errors.Is(err, ErrFieldNotSupportedForAgentType) match.
func (e *FieldNotSupportedError) Is(target error) bool {
	return target == ErrFieldNotSupportedForAgentType
}
