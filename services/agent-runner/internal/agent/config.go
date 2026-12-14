package agent

import "github.com/google/uuid"

// AgentScopeGlobal is the Config.AgentScope value for a global agent (mirrors
// services/api's agentdom.AgentScopeGlobal — see Config.AgentScope's doc
// comment).
const AgentScopeGlobal = "global"

// AgentType values this service actually executes — mirrors services/api's
// agentdom.AgentType* constants (agent-runner is a separate Go module and
// can't import that package directly, same reason ContextItemRef keeps its
// own byte-identical copy — see that type's doc comment). agent_type=acp
// has no constant here at all: those agents stay entirely on
// apps/acp-bridge and never reach this service (see
// postgres.AgentRepository.FindByID's ErrNotLLMAgent gate).
//
// AgentTypeChat is the model-only agent: it has no sandbox and no CLI, and
// runs entirely inside internal/chatloop (see handler.Handler.Handle's
// branch). It shares the LLM* fields with AgentTypeLLM.
const (
	AgentTypeLLM         = "llm"
	AgentTypeProviderCLI = "provider_cli"
	AgentTypeChat        = "chat"
)

// CLIAuthMode values — mirrors services/api's agentdom.CLIAuthMode*
// constants. Only meaningful when Config.AgentType == AgentTypeProviderCLI.
const (
	CLIAuthModeAPIKey = "api_key"
	CLIAuthModeLogin  = "login"
)

// RagMode values — mirrors services/api's agentdom.RagMode* constants. Only
// meaningful for AgentTypeChat.
const (
	RagModeOff  = "off"
	RagModeAuto = "auto"
)

// Config is the subset of agentdom.Agent this service needs to run an
// llm-type, provider_cli-type or chat-type conversation — the first two
// execute through the exact same goose-serve-over-ACP path (buildAgentContainerEnv
// branches on AgentType for the rest); a chat-type one runs in-process via
// internal/chatloop. agent-runner never handles acp-type agents (those stay
// on apps/acp-bridge), so ACPProvider/ACPCommand and friends are
// intentionally omitted here.
type Config struct {
	ID     uuid.UUID
	Name   string
	Handle string
	// AgentScope is "project" or "global" (agents.agent_scope). Only a
	// global agent may legitimately be attributed to a human actor — see
	// buildMCPServers's use of this field and services/api's
	// verifyAgentIdentity, which enforces the same rule server-side
	// ("a project-scoped agent's actions are attributed via its
	// project_members.id, never a raw actor_account_id").
	AgentScope string
	// AgentType is "llm", "provider_cli" or "chat" (see the AgentType*
	// consts above) — branches buildAgentContainerEnv and
	// coldStartEnvironment's skills/MCP-sync step between Goose's own native
	// config (llm), a provider_cli agent's underlying CLI's own config files
	// (see internal/executor/providercli), and internal/chatloop (chat, no
	// sandbox at all).
	AgentType string

	LLMProvider string
	LLMModel    string
	// LLMAPIKeySecret is the encrypted value stored in agents.llm_api_key_secret
	// — decrypt with secret.Encryptor before injecting into a container. Never
	// log this field. LLM and chat agents only.
	LLMAPIKeySecret string
	LLMBaseURL      string

	// CLIProvider is one of claude-code | codex | cursor-agent | gemini-cli
	// — set only when AgentType == AgentTypeProviderCLI. Passed through as
	// GOOSE_PROVIDER (see executor/provider.go's resolveCLIProviderEnv).
	CLIProvider string
	// CLIModel is passed through as GOOSE_MODEL when set — provider-
	// specific free text (e.g. "sonnet"/"haiku" for claude-code).
	CLIModel string
	// CLIAuthMode is "api_key" or "login" (see the CLIAuthMode* consts
	// above). Goose itself never brokers auth for a CLI provider — this
	// only controls whether buildProviderCLIContainerEnv injects
	// CLIAPIKeySecret under the CLI's own native auth env var.
	CLIAuthMode string
	// CLIAPIKeySecret is the encrypted value stored in
	// agents.cli_api_key_secret — decrypt like LLMAPIKeySecret. Empty when
	// CLIAuthMode is "login". Never log this field.
	CLIAPIKeySecret string

	SystemPrompt      string
	MaxIterations     int
	TimeoutMinutes    int
	GitCommitterName  string
	GitCommitterEmail string
	// DockerEnabled opts this agent into the per-conversation Docker-in-
	// Docker sandbox sidecar (see internal/sandbox/docker/dind.go and
	// internal/sandbox/k8s/dind.go) — off by default, since most agents
	// never run a Docker command and the sidecar is real per-session
	// latency and resource cost to pay unconditionally.
	DockerEnabled bool
	// SelfVerifyEnabled is the chat agent's self-verify switch (database
	// column agents.self_verify_enabled, phase 3) — read from the *chat*
	// agent even when the turn itself escalates to its llm-type twin, so
	// toggling it in settings affects the twin's very next turn without
	// any extra synchronization. Ignored for every other agent type.
	SelfVerifyEnabled bool
	// LLMVisionEnabled is the chat agent's multimodal switch (database column
	// agents.vision_enabled, migration 000119). Off, chatloop never puts an
	// image part on a request and a picture reaches the model only through the
	// description stored under its attachment. Read from cfg, the *chat* agent,
	// exactly like SelfVerifyEnabled above, so flipping it in settings takes
	// effect on the next turn.
	LLMVisionEnabled bool
	// RagMode is the chat agent's knowledge-base mode (agents.rag_mode):
	// "off" (the default) searches only when the model calls rag_search,
	// "auto" also searches before every turn — see chatloop's
	// retrieveSources. Ignored for every other agent type.
	RagMode string

	// MCPServers/Skills are read from the exact same agent_mcp_servers/
	// agent_skills rows for both llm and provider_cli agents — only the
	// *consumer* differs at execution time: an llm agent's are written into
	// Goose's own .agents/skills discovery + ACP session/new MCP list
	// (buildMCPServers/buildSkillsTar); a provider_cli agent's are instead
	// synced into its underlying CLI's own config files on every
	// conversation attach (see internal/executor/providercli), since Goose
	// ignores its own extension/skill config entirely once a CLI provider
	// is active.
	MCPServers []MCPServer
	Skills     []Skill
	EnvVars    []EnvVar
}

// MCPServer mirrors agentdom.AgentMCPServer.
type MCPServer struct {
	ServerName string
	Transport  string // stdio | sse | http
	Command    string
	Args       []string
	URL        string
	Env        map[string]string
	IsEnabled  bool
}

// Skill mirrors agentdom.AgentSkill. executor.splitSkills decides per-skill
// whether it's written to the sandbox as a real SKILL.md for Goose's own
// skill discovery/`load_skill` tool, or (the `interstorm` root skill, plus any
// skill whose content isn't already a well-formed SKILL.md) folded directly
// into the initial prompt — see executor/skills.go's package doc comment.
// Trigger-based (keyword-activated) skills have no direct Goose equivalent
// — Triggers is unused for now, since Goose's own discovery already
// provides on-demand loading gated on the model's own judgment of
// relevance, which supersedes what Triggers was meant to eventually do.
type Skill struct {
	SkillName    string
	SkillContent string
	// Files are a multi-file skill's package contents (scripts, templates,
	// assets) beside SKILL.md, path relative to the skill's own directory.
	// Empty for an inline skill. The sandbox gets them written to disk so a
	// script can run; a chat agent has no filesystem, so there they are
	// instruction-only (chatloop.renderSkills says so in the prompt).
	Files     []SkillFile
	Triggers  []string
	IsEnabled bool
}

// SkillFile is one auxiliary file of a multi-file skill.
type SkillFile struct {
	// Path is relative to the skill's directory and was validated on import
	// (skillpkg.cleanPath): no absolute paths, no "..".
	Path    string
	Content []byte
	// Mode is the permission bits to write with — 0755 for something the
	// manifest tells the model to run, 0644 otherwise.
	Mode int
}

// EnvVar mirrors agentdom.AgentEnvironmentVariable — injected into the
// sandbox container at run time, decrypted the same way as LLMAPIKeySecret.
type EnvVar struct {
	Key            string
	EncryptedValue string
}
