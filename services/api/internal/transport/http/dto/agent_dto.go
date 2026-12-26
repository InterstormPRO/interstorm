package dto

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	activitydom "github.com/InterstormPRO/interstorm/services/api/internal/domain/activity"
	agentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/agent"
)

// =========================================================================
// Agent DTOs
// =========================================================================

// AgentResponse is the public view of an agent. ProjectID is nil for a
// global-scope agent (AgentScope == "global"); Roles lists the platform roles
// attached to a global-scope agent (omitted for project agents).
type AgentResponse struct {
	ID         uuid.UUID             `json:"id"`
	ProjectID  *uuid.UUID            `json:"project_id,omitempty"`
	AgentScope string                `json:"agent_scope"`
	Roles      []RoleSummaryResponse `json:"roles,omitempty"`
	MemberID   *uuid.UUID            `json:"member_id,omitempty"`
	Name       string                `json:"name"`
	Handle     string                `json:"handle"`
	// Description is shown to Jev (the AI decision API) when picking which
	// agent should handle a chat in Auto mode, or whether to assign it a
	// task — see agentdom.Agent.ComposeJevDescription.
	Description string `json:"description"`
	// AvatarURL/AvatarThumbURL are presigned GET URLs, populated by the
	// handler (not this mapper) via attachmentdom.AvatarService — nil when
	// no avatar has been uploaded.
	AvatarURL         *string  `json:"avatar_url,omitempty"`
	AvatarThumbURL    *string  `json:"avatar_thumb_url,omitempty"`
	AgentType         string   `json:"agent_type"`
	LLMProvider       string   `json:"llm_provider"`
	LLMModel          string   `json:"llm_model"`
	LLMBaseURL        string   `json:"llm_base_url"`
	ACPProvider       *string  `json:"acp_provider,omitempty"`
	ACPCommand        []string `json:"acp_command,omitempty"`
	ACPModel          string   `json:"acp_model,omitempty"`
	ACPEffort         string   `json:"acp_effort,omitempty"`
	HasACPBridgeToken bool     `json:"has_acp_bridge_token"`
	HasMCPAPIKey      bool     `json:"has_mcp_api_key"`
	// CLIProvider/CLIModel/CLIAuthMode/HasCLIAPIKey/CLILoginVerifiedAt are
	// provider_cli-only, empty/nil for other agent types — see
	// agentdom.Agent.CLIProvider's doc comment. HasCLIAPIKey mirrors
	// HasACPBridgeToken/HasMCPAPIKey: the raw key is never exposed.
	CLIProvider        *string    `json:"cli_provider,omitempty"`
	CLIModel           string     `json:"cli_model,omitempty"`
	CLIAuthMode        string     `json:"cli_auth_mode,omitempty"`
	HasCLIAPIKey       bool       `json:"has_cli_api_key"`
	CLILoginVerifiedAt *time.Time `json:"cli_login_verified_at,omitempty"`
	SystemPrompt       string     `json:"system_prompt"`
	MaxIterations      int        `json:"max_iterations"`
	TimeoutMinutes     int        `json:"timeout_minutes"`
	GitCommitterName   string     `json:"git_committer_name"`
	GitCommitterEmail  string     `json:"git_committer_email"`
	DockerEnabled      bool       `json:"docker_enabled"`
	// ParallelismLimit caps how many of this agent's conversations may be
	// "running" at once — see agentdom.Agent.ParallelismLimit's doc comment.
	ParallelismLimit int `json:"parallelism_limit"`
	// DefaultEnvironmentID is the static environment (environmentdom.Environment)
	// this agent's conversations attach to by default — nil for a global-scope
	// agent, or a project-scoped agent with no default set. See
	// agentdom.Agent.DefaultEnvironmentID's doc comment.
	DefaultEnvironmentID *uuid.UUID `json:"default_environment_id,omitempty"`
	// DefaultFolderID is which folder inside DefaultEnvironmentID this
	// agent's conversations work in by default — nil unless
	// DefaultEnvironmentID is also set. See
	// agentdom.Agent.DefaultFolderID's doc comment.
	DefaultFolderID *uuid.UUID `json:"default_folder_id,omitempty"`
	// EscalationAgentID is set only on a chat agent once Code Interpreter
	// was turned on for one of its conversations — the llm-type sandbox
	// twin its escalated turns execute in (see
	// agentdom.Agent.EscalationAgentID). Chats always work; this only says
	// the twin already exists.
	EscalationAgentID *uuid.UUID `json:"escalation_agent_id,omitempty"`
	// SelfVerifyEnabled is the chat agent's switch for the bundled
	// self-verify skill its escalated sandbox runs — see
	// agentdom.Agent.SelfVerifyEnabled.
	SelfVerifyEnabled bool `json:"self_verify_enabled"`
	// VisionEnabled is the chat agent's multimodal switch — whether an attached
	// image goes to the model as a picture or only as its stored description.
	// See agentdom.Agent.VisionEnabled.
	VisionEnabled bool `json:"vision_enabled"`
	// RagMode is the chat agent's knowledge-base mode ("off" or "auto") —
	// see agentdom.Agent.RagMode.
	RagMode string `json:"rag_mode"`
	// WebEnabled is the agent's own internet switch — false makes the web tools
	// answer status "disabled" for it. On for every agent type, unlike the
	// chat-only switches above. See agentdom.Agent.WebEnabled.
	WebEnabled bool                     `json:"web_enabled"`
	CreatedBy  *uuid.UUID               `json:"created_by,omitempty"`
	CreatedAt  time.Time                `json:"created_at"`
	UpdatedAt  time.Time                `json:"updated_at"`
	MCPServers []AgentMCPServerResponse `json:"mcp_servers,omitempty"`
	Skills     []AgentSkillResponse     `json:"skills,omitempty"`
	EnvVars    []AgentEnvVarResponse    `json:"env_vars,omitempty"`
}

// ChattableAgentResponse is what any signed-in caller may see of a global
// agent (GET /agents): enough to pick one to chat with or to invite into a
// project, and nothing about how it is configured or what it may do — that
// needs agents:read (AgentResponse). Every field is listed here on purpose:
// never embed AgentResponse, and add a field only if it is safe for every
// user of the instance to read. The provider names pick the fallback avatar.
type ChattableAgentResponse struct {
	ID          uuid.UUID `json:"id"`
	AgentScope  string    `json:"agent_scope"`
	Name        string    `json:"name"`
	Handle      string    `json:"handle"`
	Description string    `json:"description"`
	// AvatarURL/AvatarThumbURL: see AgentResponse.
	AvatarURL      *string `json:"avatar_url,omitempty"`
	AvatarThumbURL *string `json:"avatar_thumb_url,omitempty"`
	AgentType      string  `json:"agent_type"`
	LLMProvider    string  `json:"llm_provider"`
	ACPProvider    *string `json:"acp_provider,omitempty"`
	CLIProvider    *string `json:"cli_provider,omitempty"`
}

// ChattableAgentFromEntity maps a global Agent entity to
// ChattableAgentResponse.
func ChattableAgentFromEntity(a *agentdom.Agent) ChattableAgentResponse {
	return ChattableAgentResponse{
		ID:          a.ID,
		AgentScope:  string(agentdom.AgentScopeGlobal),
		Name:        a.Name,
		Handle:      a.Handle,
		Description: a.Description,
		AgentType:   a.AgentType,
		LLMProvider: a.LLMProvider,
		ACPProvider: a.ACPProvider,
		CLIProvider: a.CLIProvider,
	}
}

// CreateAgentRequest is the body for POST /projects/:projectId/agents.
// LLM fields are required when agent_type is "llm" (the default when
// omitted); ACP fields are required when agent_type is "acp" — validated in
// the handler since it depends on the value of AgentType itself.
// SystemPrompt, GitCommitterName, and GitCommitterEmail are LLM-only too —
// the service silently drops them for "acp" agents (see agent.CreateAgent).
type CreateAgentRequest struct {
	Name        string   `json:"name" binding:"required"`
	Handle      string   `json:"handle" binding:"required"`
	Description string   `json:"description"`
	AgentType   string   `json:"agent_type"`
	LLMProvider string   `json:"llm_provider"`
	LLMModel    string   `json:"llm_model"`
	LLMAPIKey   string   `json:"llm_api_key"`
	LLMBaseURL  string   `json:"llm_base_url"`
	ACPProvider string   `json:"acp_provider"`
	ACPCommand  []string `json:"acp_command"`
	ACPModel    string   `json:"acp_model"`
	ACPEffort   string   `json:"acp_effort"`
	// CLIProvider/CLIModel/CLIAuthMode/CLIAPIKey are required (and the
	// fields above meaningless) when agent_type is "provider_cli" — see
	// agentdom.Agent.CLIProvider's doc comment. CLIAuthMode defaults to
	// "login" when omitted.
	CLIProvider       string `json:"cli_provider"`
	CLIModel          string `json:"cli_model"`
	CLIAuthMode       string `json:"cli_auth_mode"`
	CLIAPIKey         string `json:"cli_api_key"`
	SystemPrompt      string `json:"system_prompt"`
	MaxIterations     int    `json:"max_iterations"`
	TimeoutMinutes    int    `json:"timeout_minutes"`
	GitCommitterName  string `json:"git_committer_name"`
	GitCommitterEmail string `json:"git_committer_email"`
	DockerEnabled     bool   `json:"docker_enabled"`
	// ParallelismLimit: omit or 0 defaults to 1 — see
	// agentdom.Agent.ParallelismLimit's doc comment.
	ParallelismLimit int `json:"parallelism_limit"`
	// DefaultEnvironmentID optionally sets the static environment this
	// agent's conversations attach to by default — must belong to this same
	// project (validated in agent.CreateAgent). MANDATORY (not optional)
	// when agent_type is "provider_cli" — see
	// agentdom.ErrDefaultEnvironmentRequiredForCLIProvider.
	DefaultEnvironmentID *uuid.UUID `json:"default_environment_id"`
	// DefaultFolderID optionally sets which folder inside
	// DefaultEnvironmentID this agent's conversations work in by default —
	// must belong to DefaultEnvironmentID, also set in this same request
	// (validated in agent.CreateAgent).
	DefaultFolderID *uuid.UUID `json:"default_folder_id"`
	// RoleIDs are the roles the new agent holds in the project (at least one).
	RoleIDs []uuid.UUID `json:"role_ids"`
}

// UpdateAgentRequest is the body for PATCH /projects/:projectId/agents/:agentId
// and PATCH /admin/agents/:agentId.
type UpdateAgentRequest struct {
	Name        *string  `json:"name"`
	Handle      *string  `json:"handle"`
	Description *string  `json:"description"`
	LLMProvider *string  `json:"llm_provider"`
	LLMModel    *string  `json:"llm_model"`
	LLMAPIKey   *string  `json:"llm_api_key"`
	LLMBaseURL  *string  `json:"llm_base_url"`
	ACPProvider *string  `json:"acp_provider"`
	ACPCommand  []string `json:"acp_command"`
	ACPModel    *string  `json:"acp_model"`
	ACPEffort   *string  `json:"acp_effort"`
	// CLIProvider/CLIModel/CLIAuthMode/CLIAPIKey: nil means "unchanged",
	// same convention as every other pointer field here — only meaningful
	// for an existing provider_cli agent.
	CLIProvider       *string `json:"cli_provider"`
	CLIModel          *string `json:"cli_model"`
	CLIAuthMode       *string `json:"cli_auth_mode"`
	CLIAPIKey         *string `json:"cli_api_key"`
	SystemPrompt      *string `json:"system_prompt"`
	MaxIterations     *int    `json:"max_iterations"`
	TimeoutMinutes    *int    `json:"timeout_minutes"`
	GitCommitterName  *string `json:"git_committer_name"`
	GitCommitterEmail *string `json:"git_committer_email"`
	DockerEnabled     *bool   `json:"docker_enabled"`
	// ParallelismLimit: nil means unchanged, same convention as every other
	// pointer field here.
	ParallelismLimit *int `json:"parallelism_limit"`
	// DefaultEnvironmentID: omit to leave unchanged, pass a zero UUID
	// ("00000000-0000-0000-0000-000000000000") to clear it, or a real
	// environment ID to set it — see agentdom.UpdateAgentInput.
	// DefaultEnvironmentID's doc comment. Ignored for global-scope agents.
	DefaultEnvironmentID *uuid.UUID `json:"default_environment_id"`
	// DefaultFolderID: same omit/zero-UUID/real-ID contract as
	// DefaultEnvironmentID above — see agentdom.UpdateAgentInput.
	// DefaultFolderID's doc comment. Ignored for global-scope agents.
	DefaultFolderID *uuid.UUID `json:"default_folder_id"`
	// SelfVerifyEnabled toggles the bundled self-verify skill the chat
	// agent's escalated sandbox runs — chat agents only; setting it on any
	// other type is rejected (AGENT_FIELD_NOT_SUPPORTED_FOR_TYPE).
	SelfVerifyEnabled *bool `json:"self_verify_enabled"`
	// VisionEnabled toggles sending attached images to the model as pictures on
	// the turn that carries them — chat agents only; setting it on any other
	// type is rejected (AGENT_FIELD_NOT_SUPPORTED_FOR_TYPE). Off, an image is
	// still usable: the runner passes the stored visual description instead.
	VisionEnabled *bool `json:"vision_enabled"`
	// RagMode selects the chat agent's knowledge-base mode: "off" searches
	// only on an explicit rag_search call, "auto" also searches before every
	// turn — chat agents only; setting it on any other type is rejected
	// (AGENT_FIELD_NOT_SUPPORTED_FOR_TYPE).
	RagMode *string `json:"rag_mode"`
	// WebEnabled toggles the agent's access to the web tools. Unlike the three
	// fields above it is accepted on every agent type — the API authorizes each
	// web call against the calling agent's own row.
	WebEnabled *bool `json:"web_enabled"`
}

// CreateGlobalAgentRequest is the body for POST /admin/agents. Mirrors
// CreateAgentRequest minus RoleIDs (nothing to assign at creation time — a
// global agent gets a project role only later, when invited into a project).
// A new global agent starts with the default role; change its roles with
// PUT /admin/agents/:agentId/roles.
type CreateGlobalAgentRequest struct {
	Name              string   `json:"name" binding:"required"`
	Handle            string   `json:"handle" binding:"required"`
	Description       string   `json:"description"`
	AgentType         string   `json:"agent_type"`
	LLMProvider       string   `json:"llm_provider"`
	LLMModel          string   `json:"llm_model"`
	LLMAPIKey         string   `json:"llm_api_key"`
	LLMBaseURL        string   `json:"llm_base_url"`
	ACPProvider       string   `json:"acp_provider"`
	ACPCommand        []string `json:"acp_command"`
	ACPModel          string   `json:"acp_model"`
	ACPEffort         string   `json:"acp_effort"`
	SystemPrompt      string   `json:"system_prompt"`
	MaxIterations     int      `json:"max_iterations"`
	TimeoutMinutes    int      `json:"timeout_minutes"`
	GitCommitterName  string   `json:"git_committer_name"`
	GitCommitterEmail string   `json:"git_committer_email"`
	DockerEnabled     bool     `json:"docker_enabled"`
	ParallelismLimit  int      `json:"parallelism_limit"`
}

// GenerateACPBridgeTokenResponse is the body returned for POST
// /projects/:projectId/agents/:agentId/acp-bridge-token. Token is shown once
// and cannot be retrieved again — only its hash is persisted.
type GenerateACPBridgeTokenResponse struct {
	Token      string `json:"token"`
	RunCommand string `json:"run_command"`
}

// GenerateMCPAgentKeyResponse is the body returned for POST
// /projects/:projectId/agents/:agentId/mcp-agent-key (and its
// /admin/agents/:agentId/mcp-agent-key global sibling). Token is shown once
// and cannot be retrieved again — only its hash is persisted, and
// generating a new one invalidates whatever key was live before (same
// one-live-key-at-a-time behavior as GenerateACPBridgeTokenResponse). Used
// as INTERSTORM_API_KEY alongside INTERSTORM_AGENT_ID in the agent's MCP connect
// command so tool calls are attributed to the agent, not to whichever human
// requested this.
type GenerateMCPAgentKeyResponse struct {
	Token string `json:"token"`
}

// VerifyCLILoginResponse is the body returned for POST
// /projects/:projectId/agents/:agentId/verify-cli-login and its
// environment-scoped sibling, POST
// /projects/:projectId/environments/:environmentId/verify-cli-login
// (EnvironmentHandler.VerifyCLILogin).
type VerifyCLILoginResponse struct {
	Authenticated bool `json:"authenticated"`
}

// AgentFromEntity maps an Agent entity to AgentResponse.
func AgentFromEntity(a *agentdom.Agent) AgentResponse {
	scope := string(a.AgentScope)
	if scope == "" {
		scope = string(agentdom.AgentScopeProject)
	}
	resp := AgentResponse{
		ID:                   a.ID,
		AgentScope:           scope,
		Roles:                roleSummaries(a),
		MemberID:             a.MemberID,
		Name:                 a.Name,
		Handle:               a.Handle,
		Description:          a.Description,
		AgentType:            a.AgentType,
		LLMProvider:          a.LLMProvider,
		LLMModel:             a.LLMModel,
		LLMBaseURL:           a.LLMBaseURL,
		ACPProvider:          a.ACPProvider,
		ACPCommand:           a.ACPCommand,
		ACPModel:             a.ACPModel,
		ACPEffort:            a.ACPEffort,
		HasACPBridgeToken:    a.HasACPBridgeToken,
		HasMCPAPIKey:         a.HasMCPAPIKey,
		CLIProvider:          a.CLIProvider,
		CLIModel:             a.CLIModel,
		CLIAuthMode:          a.CLIAuthMode,
		HasCLIAPIKey:         a.CLIAPIKeySecret != "",
		CLILoginVerifiedAt:   a.CLILoginVerifiedAt,
		SystemPrompt:         a.SystemPrompt,
		MaxIterations:        a.MaxIterations,
		TimeoutMinutes:       a.TimeoutMinutes,
		GitCommitterName:     a.GitCommitterName,
		GitCommitterEmail:    a.GitCommitterEmail,
		DockerEnabled:        a.DockerEnabled,
		ParallelismLimit:     a.ParallelismLimit,
		DefaultEnvironmentID: a.DefaultEnvironmentID,
		DefaultFolderID:      a.DefaultFolderID,
		EscalationAgentID:    a.EscalationAgentID,
		SelfVerifyEnabled:    a.SelfVerifyEnabled,
		VisionEnabled:        a.VisionEnabled,
		RagMode:              a.RagMode,
		WebEnabled:           a.WebEnabled,
		CreatedBy:            a.CreatedBy,
		CreatedAt:            a.CreatedAt,
		UpdatedAt:            a.UpdatedAt,
	}
	if a.ProjectID != uuid.Nil {
		id := a.ProjectID
		resp.ProjectID = &id
	}
	if len(a.MCPServers) > 0 {
		resp.MCPServers = make([]AgentMCPServerResponse, 0, len(a.MCPServers))
		for _, s := range a.MCPServers {
			resp.MCPServers = append(resp.MCPServers, MCPServerFromEntity(s))
		}
	}
	if len(a.Skills) > 0 {
		resp.Skills = make([]AgentSkillResponse, 0, len(a.Skills))
		for _, s := range a.Skills {
			resp.Skills = append(resp.Skills, SkillFromEntity(s))
		}
	}
	if len(a.EnvVars) > 0 {
		resp.EnvVars = make([]AgentEnvVarResponse, 0, len(a.EnvVars))
		for _, v := range a.EnvVars {
			resp.EnvVars = append(resp.EnvVars, EnvVarFromEntity(v))
		}
	}
	return resp
}

// =========================================================================
// MCP Server DTOs
// =========================================================================

// AgentMCPServerResponse is the public view of an MCP server configuration.
type AgentMCPServerResponse struct {
	ID         uuid.UUID         `json:"id"`
	AgentID    uuid.UUID         `json:"agent_id"`
	ServerName string            `json:"server_name"`
	Transport  string            `json:"transport"`
	Command    *string           `json:"command,omitempty"`
	Args       []string          `json:"args"`
	URL        *string           `json:"url,omitempty"`
	Env        map[string]string `json:"env"`
	IsEnabled  bool              `json:"is_enabled"`
	CreatedAt  time.Time         `json:"created_at"`
}

// AddMCPServerRequest is the body for POST /agents/:agentId/mcp-servers.
type AddMCPServerRequest struct {
	ServerName string            `json:"server_name" binding:"required"`
	Transport  string            `json:"transport" binding:"required,oneof=stdio sse http"`
	Command    *string           `json:"command"`
	Args       []string          `json:"args"`
	URL        *string           `json:"url"`
	Env        map[string]string `json:"env"`
}

// UpdateMCPServerRequest is the body for PATCH /agents/:agentId/mcp-servers/:serverId.
type UpdateMCPServerRequest struct {
	Command   *string           `json:"command"`
	Args      []string          `json:"args"`
	URL       *string           `json:"url"`
	Env       map[string]string `json:"env"`
	IsEnabled *bool             `json:"is_enabled"`
}

// secretEnvKeyPatterns lists substrings that indicate an env var holds a secret.
// Values whose keys contain any of these (case-insensitive) are redacted in API responses.
var secretEnvKeyPatterns = []string{"key", "token", "secret", "password", "pass", "auth", "credential", "private"}

// maskSecretEnv returns a copy of env with likely-secret values replaced by "***".
func maskSecretEnv(env map[string]string) map[string]string {
	if len(env) == 0 {
		return map[string]string{}
	}
	masked := make(map[string]string, len(env))
	for k, v := range env {
		kLower := strings.ToLower(k)
		redact := false
		for _, pat := range secretEnvKeyPatterns {
			if strings.Contains(kLower, pat) {
				redact = true
				break
			}
		}
		if redact {
			masked[k] = "***"
		} else {
			masked[k] = v
		}
	}
	return masked
}

// MCPServerFromEntity maps an AgentMCPServer entity to its DTO.
func MCPServerFromEntity(s *agentdom.AgentMCPServer) AgentMCPServerResponse {
	args := s.Args
	if args == nil {
		args = []string{}
	}
	return AgentMCPServerResponse{
		ID:         s.ID,
		AgentID:    s.AgentID,
		ServerName: s.ServerName,
		Transport:  s.Transport,
		Command:    s.Command,
		Args:       args,
		URL:        s.URL,
		Env:        maskSecretEnv(s.Env),
		IsEnabled:  s.IsEnabled,
		CreatedAt:  s.CreatedAt,
	}
}

// =========================================================================
// Skill DTOs
// =========================================================================

// AgentSkillResponse is the public view of an agent skill.
type AgentSkillResponse struct {
	ID      uuid.UUID `json:"id"`
	AgentID uuid.UUID `json:"agent_id"`
	// PackageID is set when the skill was attached from the workspace catalog
	// (skill_packages) and therefore has files beside its manifest. Omitted
	// for an inline or marketplace skill.
	PackageID    *uuid.UUID `json:"package_id,omitempty"`
	SkillName    string     `json:"skill_name"`
	SkillSource  string     `json:"skill_source"`
	SkillContent string     `json:"skill_content"`
	SourceURL    *string    `json:"source_url,omitempty"`
	Triggers     []string   `json:"triggers"`
	IsEnabled    bool       `json:"is_enabled"`
	CreatedAt    time.Time  `json:"created_at"`
}

// AddSkillRequest is the body for POST /agents/:agentId/skills.
//
// Attaching a catalog skill sends package_id alone: the service copies the
// package's name, source and SKILL.md text, so the other fields are ignored.
// An inline skill sends skill_name/skill_source/skill_content as before.
type AddSkillRequest struct {
	PackageID    *uuid.UUID `json:"package_id"`
	SkillName    string     `json:"skill_name"`
	SkillSource  string     `json:"skill_source"`
	SkillContent string     `json:"skill_content"`
	SourceURL    *string    `json:"source_url"`
	Triggers     []string   `json:"triggers"`
}

// UpdateSkillRequest is the body for PATCH /agents/:agentId/skills/:skillId.
type UpdateSkillRequest struct {
	SkillContent *string  `json:"skill_content"`
	Triggers     []string `json:"triggers"`
	IsEnabled    *bool    `json:"is_enabled"`
}

// SkillFromEntity maps an AgentSkill entity to its DTO.
func SkillFromEntity(s *agentdom.AgentSkill) AgentSkillResponse {
	triggers := s.Triggers
	if triggers == nil {
		triggers = []string{}
	}
	return AgentSkillResponse{
		ID:           s.ID,
		AgentID:      s.AgentID,
		PackageID:    s.PackageID,
		SkillName:    s.SkillName,
		SkillSource:  s.SkillSource,
		SkillContent: s.SkillContent,
		SourceURL:    s.SourceURL,
		Triggers:     triggers,
		IsEnabled:    s.IsEnabled,
		CreatedAt:    s.CreatedAt,
	}
}

// =========================================================================
// Agent Memory DTOs
// =========================================================================

// AgentMemoryResponse is the public view of one memory an agent keeps across
// conversations.
type AgentMemoryResponse struct {
	ID      uuid.UUID `json:"id"`
	AgentID uuid.UUID `json:"agent_id"`
	// ProjectID is the scope the memory was learned in; omitted for a global
	// (project-less) memory.
	ProjectID *uuid.UUID `json:"project_id,omitempty"`
	// AccountID is who taught it, when a human did. Omitted when the agent
	// saved it on its own.
	AccountID  *uuid.UUID `json:"account_id,omitempty"`
	Content    string     `json:"content"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	// Files are the objects this memory keeps next to its text — a template, a
	// logo. Always an array, empty for a text-only memory, so a client never has
	// to tell null from "no files".
	Files []AgentMemoryFileResponse `json:"files"`
}

// AgentMemoryFileResponse is the public view of one file a memory keeps.
//
// The stored object's metadata only: the extracted text is deliberately absent.
// It can be hundreds of kilobytes per file, nobody reading a memory list needs
// it, and the one consumer that does (the runner, building a prompt) reads the
// row straight from the database.
type AgentMemoryFileResponse struct {
	// ID is the link row, which is what the download and delete routes take.
	ID uuid.UUID `json:"id"`
	// FileID is the shared files registry row, which is what the object store and
	// the cleanup path know it by.
	FileID uuid.UUID `json:"file_id"`
	// MemoryID is the memory this file belongs to.
	MemoryID uuid.UUID `json:"memory_id"`
	FileName string    `json:"file_name"`
	// ContentType is what the upload recorded, inferred from the extension when
	// the client's own guess said nothing.
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
	// ExtractStatus says whether the file's text was read: ready, failed,
	// skipped, too_large or none. A caller that cannot open the file itself needs
	// to know which of those it is looking at.
	ExtractStatus string    `json:"extract_status"`
	CreatedAt     time.Time `json:"created_at"`
}

// SaveMemoryRequest is the body for POST .../memories. ProjectID is only read
// on the agent-self-service path, where it selects the scope; the
// project-scoped and admin routes take the scope from the URL instead.
type SaveMemoryRequest struct {
	Content   string     `json:"content" binding:"required"`
	ProjectID *uuid.UUID `json:"project_id"`
}

// MemoryFromEntity maps an AgentMemory entity to its DTO.
func MemoryFromEntity(m *agentdom.AgentMemory) AgentMemoryResponse {
	files := make([]AgentMemoryFileResponse, 0, len(m.Files))
	for _, f := range m.Files {
		files = append(files, MemoryFileFromEntity(&f))
	}
	return AgentMemoryResponse{
		ID:         m.ID,
		AgentID:    m.AgentID,
		ProjectID:  m.ProjectID,
		AccountID:  m.AccountID,
		Content:    m.Content,
		CreatedAt:  m.CreatedAt,
		LastUsedAt: m.LastUsedAt,
		Files:      files,
	}
}

// MemoryFileFromEntity maps an AgentMemoryFile entity to its DTO. A link whose
// files record is absent yields an empty name and size rather than a panic: the
// repository's join makes that impossible to read from the database, but an
// entity assembled by hand (a test, a future caller) must not take the process
// down over a missing metadata row.
func MemoryFileFromEntity(f *agentdom.AgentMemoryFile) AgentMemoryFileResponse {
	out := AgentMemoryFileResponse{
		ID:            f.ID,
		FileID:        f.FileID,
		MemoryID:      f.MemoryID,
		ExtractStatus: f.ExtractStatus,
		CreatedAt:     f.CreatedAt,
	}
	if f.File != nil {
		out.FileName = f.File.FileName
		out.ContentType = f.File.ContentType
		out.Size = f.File.FileSize
	}
	return out
}

// =========================================================================
// Environment Variable DTOs
// =========================================================================

// AgentEnvVarResponse is the public view of a secret environment variable.
// Value is always redacted — the plaintext is never returned once set.
type AgentEnvVarResponse struct {
	ID        uuid.UUID `json:"id"`
	AgentID   uuid.UUID `json:"agent_id"`
	Key       string    `json:"key"`
	Value     string    `json:"value"`
	CreatedAt time.Time `json:"created_at"`
}

// AddEnvVarRequest is the body for POST /agents/:agentId/env-vars.
type AddEnvVarRequest struct {
	Key   string `json:"key" binding:"required"`
	Value string `json:"value" binding:"required"`
}

// UpdateEnvVarRequest is the body for PATCH /agents/:agentId/env-vars/:envVarId.
type UpdateEnvVarRequest struct {
	Value string `json:"value" binding:"required"`
}

// EnvVarFromEntity maps an AgentEnvironmentVariable entity to its DTO. The
// value is always masked; it is never decrypted for API responses.
func EnvVarFromEntity(v *agentdom.AgentEnvironmentVariable) AgentEnvVarResponse {
	return AgentEnvVarResponse{
		ID:        v.ID,
		AgentID:   v.AgentID,
		Key:       v.Key,
		Value:     "***",
		CreatedAt: v.CreatedAt,
	}
}

// WriteWithAIRequest is the body for POST /projects/:projectId/tasks/:taskId/write-with-ai.
type WriteWithAIRequest struct {
	AgentID uuid.UUID `json:"agent_id" binding:"required"`
}

// =========================================================================
// Conversation DTOs
// =========================================================================

// AgentConversationResponse is the public view of a conversation. ProjectID
// is nil for a global-chat conversation, which carries ActorAccountID instead
// of TriggeredByMemberID.
type AgentConversationResponse struct {
	ID        uuid.UUID  `json:"id"`
	AgentID   uuid.UUID  `json:"agent_id"`
	ProjectID *uuid.UUID `json:"project_id,omitempty"`
	// SourceChannel says which surface started this conversation —
	// "task" (a task/comment/automation trigger), "chat" (a "Диалоги"
	// dialog), or "api". The new Диалоги screens list only "chat"; the
	// legacy Conversations screens exclude it so a dialog never appears
	// twice.
	SourceChannel       string     `json:"source_channel"`
	TriggerType         string     `json:"trigger_type"`
	TaskID              *uuid.UUID `json:"task_id,omitempty"`
	ChatSessionID       *uuid.UUID `json:"chat_session_id,omitempty"`
	TriggeredByMemberID *uuid.UUID `json:"triggered_by_member_id,omitempty"`
	ActorAccountID      *uuid.UUID `json:"actor_account_id,omitempty"`
	Status              string     `json:"status"`
	IterationCount      int        `json:"iteration_count"`
	InputTokens         int64      `json:"input_tokens"`
	OutputTokens        int64      `json:"output_tokens"`
	TotalTokens         int64      `json:"total_tokens"`
	// CostUSD is the raw amount the provider billed. A plain member no longer
	// receives it — only a settings.cost:write holder does (see
	// ConversationCostView.ShowRaw) — because the workspace now publishes a
	// marked-up figure instead and the purchase rate behind it is not theirs.
	CostUSD *float64 `json:"cost_usd,omitempty"`
	// CostDisplay is CostUSD converted into CostCurrency with the admin's
	// modifier applied. Nil when the active currency has no number behind it
	// yet (RUB chosen before a rate was entered) — the web then shows "—" and
	// never silently falls back to the hidden dollars.
	CostDisplay *float64 `json:"cost_display,omitempty"`
	// CostCurrency is the one display currency ("USD" | "RUB") CostDisplay is
	// expressed in, from the admin settings' cost section.
	CostCurrency string  `json:"cost_currency,omitempty"`
	ErrorMessage *string `json:"error_message,omitempty"`
	// LastMessageSnippet is the transcript's newest dialogue line, already
	// truncated server-side to 160 characters. Absent for a conversation with no
	// message text yet. Only list surfaces need it (the sites studio chat archive);
	// it is computed per row, so a caller that lists conversations it will never
	// preview still pays nothing extra to receive it.
	LastMessageSnippet *string `json:"last_message_snippet,omitempty"`
	// BranchName was dropped along with agent_conversations.branch_name
	// (migration 000042_add_environments.sql) — that column
	// encoded 1-conversation-owns-1-container, a shape static environments
	// replace (see agentdom.AgentConversation.EnvironmentID's doc comment).
	// No replacement field: branch_name no longer appears in conversation
	// API responses at all.
	PRUrl *string `json:"pr_url,omitempty"`
	// Title is nil until goose names the underlying session (agent-runner's
	// best-effort copy) or the user renames the conversation directly (see
	// UpdateConversationTitleRequest). apps/web falls back to displaying
	// the agent's name when this is absent — there is no server-generated
	// default string.
	Title      *string    `json:"title,omitempty"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	// UpdatedAt is the row's last write — a turn starting, settling or being
	// renamed. The list is ordered by created_at (its keyset cursor), but a person
	// scanning a chat archive reads "when did anything last happen here", which is
	// this. apps/web's AgentConversation has declared the field all along; the
	// server simply never sent it.
	UpdatedAt   time.Time `json:"updated_at"`
	AgentName   string    `json:"agent_name,omitempty"`
	AgentHandle string    `json:"agent_handle,omitempty"`
	// EnvironmentID mirrors agentdom.AgentConversation.EnvironmentID: set only
	// when this conversation is attached to a static environment rather than
	// an ephemeral sandbox. The web app uses its presence to keep the
	// composer open past a terminal status and to skip the idle-timer
	// heartbeat, both of which only make sense for an ephemeral sandbox — see
	// conversation-view.tsx's canReply and heartbeat effect.
	EnvironmentID *uuid.UUID `json:"environment_id,omitempty"`
	// CodeInterpreter is the composer's "Code Interpreter" toggle — see
	// agentdom.AgentConversation.CodeInterpreter. When true, turns execute
	// in the sandbox rather than the chat loop.
	CodeInterpreter bool `json:"code_interpreter"`
	// EscalatedAgentID is the sandbox twin a code_interpreter turn runs in
	// — see agentdom.AgentConversation.EscalatedAgentID.
	EscalatedAgentID *uuid.UUID `json:"escalated_agent_id,omitempty"`
}

// AgentConversationEventResponse is the public view of a conversation event.
type AgentConversationEventResponse struct {
	ID             uuid.UUID      `json:"id"`
	ConversationID uuid.UUID      `json:"conversation_id"`
	EventIndex     int            `json:"event_index"`
	EventType      string         `json:"event_type"`
	EventSource    string         `json:"event_source"`
	Payload        map[string]any `json:"payload"`
	CreatedAt      time.Time      `json:"created_at"`
}

// SendMessageRequest is the body for POST /conversations/:id/messages.
type SendMessageRequest struct {
	Message string `json:"message" binding:"required"`
	// ContextItems are Task/Doc/Conversation/Automation references the user
	// attached to this message via the frontend composer's context-item
	// picker — see agentdom.ContextItemRef.
	ContextItems []agentdom.ContextItemRef `json:"context_items,omitempty"`
	// AttachmentIDs are conversation attachments this message carries — files the
	// user brought from their own disk (or an earlier artifact of the dialog).
	// The handler validates them against the workspace's per-turn limits and the
	// trigger then names only the ids; the runner reads the bytes back through
	// the agent attachment-content route, so a large file never sits in a queue
	// message.
	AttachmentIDs []uuid.UUID `json:"attachment_ids,omitempty"`
	// OnBusy is one of "" (ask, the default) | "queue" | "force" — see
	// agentdom.OnBusyQueue's doc comment. Only takes effect when this
	// reply resumes an ACP or environment-attached conversation in place;
	// ignored otherwise.
	OnBusy string `json:"on_busy,omitempty"`
}

// UpdateConversationTitleRequest is the body for PATCH
// /conversations/:id — renames a conversation and/or flips its Code
// Interpreter mode. Both fields are optional (nil means "leave unchanged"),
// but a body that sets neither is rejected; Title is trimmed/length-checked
// by the handler (see handler.MaxConversationTitleLength), not by a struct
// tag, since this package's handlers decode with encoding/json directly
// rather than a binding library that would enforce "binding" tags.
type UpdateConversationTitleRequest struct {
	Title *string `json:"title"`
	// CodeInterpreter turns sandbox execution on/off for this conversation
	// — see agentdom.AgentConversation.CodeInterpreter. Only a chat agent's
	// conversation can be switched on.
	CodeInterpreter *bool `json:"code_interpreter"`
}

// CreateChatDialogRequest is the body for POST /projects/:projectId/chat/dialogs
// and POST /agents/chat/dialogs — starts a "Диалог" with firstMessage as its
// opening turn.
type CreateChatDialogRequest struct {
	AgentID uuid.UUID `json:"agent_id"`
	// Title is optional; when empty the server derives one from Message
	// (see agent.CreateChatDialog).
	Title string `json:"title"`
	// Message is the dialog's opening turn — required unless Draft asks for an
	// empty dialog instead.
	Message string `json:"message"`
	// ContextItems are optional Task/Doc/Conversation/Automation references
	// attached to the opening turn — see agentdom.ContextItemRef.
	ContextItems []agentdom.ContextItemRef `json:"context_items,omitempty"`
	// Draft creates an empty dialog and dispatches nothing. The chat composer
	// needs it to put a file in the very first message: an upload is bound to a
	// conversation, so the dialog has to exist before the file can go into it.
	// The user's real first message then names the uploaded files.
	Draft bool `json:"draft,omitempty"`
	// CodeInterpreter starts this dialog with its sandbox mode already on —
	// see agentdom.AgentConversation.CodeInterpreter. Writing it at creation
	// (rather than via a follow-up PATCH) is what makes the very first
	// answer execute in the escalated sandbox instead of racing the runner's
	// read of the flag. Only a chat agent's dialog can be started this way.
	CodeInterpreter bool `json:"code_interpreter,omitempty"`
	// OnBusy is one of "" (ask, the default) | "queue" | "force" — see
	// agentdom.OnBusyQueue's doc comment.
	OnBusy string `json:"on_busy,omitempty"`
}

// ConversationCostView is one conversation's money, already shaped for the
// caller who is reading it. The handler resolves it (see costShaper): the
// modifiers come from the workspace settings row and ShowRaw from IAM, so the
// DTO layer is the only place that has both in hand while mapping.
type ConversationCostView struct {
	// Currency is the display currency every member sees ("USD" | "RUB").
	Currency string
	// Display is the converted amount, nil when it cannot be computed yet.
	Display *float64
	// ShowRaw grants cost_usd itself: true only for a settings.cost:write holder.
	ShowRaw bool
}

// ConversationFromEntity maps an AgentConversation entity to its DTO. The cost
// view is a required argument rather than an option on purpose: a call site
// that forgot it would leak the raw USD amount to a member, so the signature
// makes every mapping of a conversation state its money policy.
func ConversationFromEntity(c *agentdom.AgentConversation, cost ConversationCostView) AgentConversationResponse {
	resp := AgentConversationResponse{
		ID:                  c.ID,
		AgentID:             c.AgentID,
		SourceChannel:       c.SourceChannel,
		TriggerType:         c.TriggerType,
		TaskID:              c.TaskID,
		ChatSessionID:       c.ChatSessionID,
		TriggeredByMemberID: c.TriggeredByMemberID,
		ActorAccountID:      c.ActorAccountID,
		Status:              c.Status,
		IterationCount:      c.IterationCount,
		InputTokens:         c.InputTokens,
		OutputTokens:        c.OutputTokens,
		TotalTokens:         c.TotalTokens,
		LastMessageSnippet:  c.LastMessageSnippet,
		ErrorMessage:        c.ErrorMessage,
		PRUrl:               c.PRUrl,
		Title:               c.Title,
		StartedAt:           c.StartedAt,
		FinishedAt:          c.FinishedAt,
		CreatedAt:           c.CreatedAt,
		UpdatedAt:           c.UpdatedAt,
		AgentName:           c.AgentName,
		AgentHandle:         c.AgentHandle,
		EnvironmentID:       c.EnvironmentID,
		CodeInterpreter:     c.CodeInterpreter,
		EscalatedAgentID:    c.EscalatedAgentID,
	}
	if c.ProjectID != uuid.Nil {
		id := c.ProjectID
		resp.ProjectID = &id
	}
	// Money fields only appear once a turn has reported usage: a conversation
	// that never ran a model has nothing to show in either currency.
	if c.CostUSD != nil {
		resp.CostCurrency = cost.Currency
		resp.CostDisplay = cost.Display
		if cost.ShowRaw {
			resp.CostUSD = c.CostUSD
		}
	}
	return resp
}

// AgentActivityResponse is the public view of one item in an agent's unified
// task+doc activity feed.
type AgentActivityResponse struct {
	ID            uuid.UUID       `json:"id"`
	SourceType    string          `json:"source_type"`
	SourceID      uuid.UUID       `json:"source_id"`
	SourceTitle   string          `json:"source_title"`
	SourceDeleted bool            `json:"source_deleted"`
	ActivityType  string          `json:"activity_type"`
	Content       json.RawMessage `json:"content"`
	CreatedAt     time.Time       `json:"created_at"`
	UpdatedAt     time.Time       `json:"updated_at"`
}

// AgentActivityFromEntity maps an activity log entry to the agent tab's
// task/doc-shaped view of it.
func AgentActivityFromEntity(a *activitydom.Activity) AgentActivityResponse {
	content := a.Content
	if len(content) == 0 {
		content = json.RawMessage("{}")
	}
	return AgentActivityResponse{
		ID:            a.ID,
		SourceType:    a.EntityType,
		SourceID:      a.EntityIDOrNil(),
		SourceTitle:   a.EntityTitle,
		SourceDeleted: a.EntityDeleted,
		ActivityType:  a.ActivityType,
		Content:       content,
		CreatedAt:     a.CreatedAt,
		UpdatedAt:     a.UpdatedAt,
	}
}

// ConversationEventFromEntity maps an AgentConversationEvent entity to its DTO.
func ConversationEventFromEntity(e *agentdom.AgentConversationEvent) AgentConversationEventResponse {
	payload := e.Payload
	if payload == nil {
		payload = map[string]any{}
	}
	return AgentConversationEventResponse{
		ID:             e.ID,
		ConversationID: e.ConversationID,
		EventIndex:     e.EventIndex,
		EventType:      e.EventType,
		EventSource:    e.EventSource,
		Payload:        payload,
		CreatedAt:      e.CreatedAt,
	}
}

// =========================================================================
// Chat Session DTOs
// =========================================================================

// AgentChatSessionResponse is the public view of a chat session. ProjectID
// and MemberID are nil for a global chat session, which carries
// ActorAccountID instead.
type AgentChatSessionResponse struct {
	ID             uuid.UUID  `json:"id"`
	AgentID        uuid.UUID  `json:"agent_id"`
	ProjectID      *uuid.UUID `json:"project_id,omitempty"`
	MemberID       *uuid.UUID `json:"member_id,omitempty"`
	ActorAccountID *uuid.UUID `json:"actor_account_id,omitempty"`
	Title          *string    `json:"title,omitempty"`
	LastMessageAt  *time.Time `json:"last_message_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
}

// StartChatSessionRequest is the body for POST /agents/:agentId/chat.
// EnvironmentID/FolderID are optional: omitting EnvironmentID falls back to
// the agent's own default_environment_id; omitting FolderID auto-selects
// the environment's sole folder, or fails if that's ambiguous — see
// agentdom.ChatSessionService.StartChatSession's doc comment.
type StartChatSessionRequest struct {
	// Message is the session's opening turn — required unless Draft asks for an
	// empty session instead.
	Message string `json:"message"`
	// Title names the session in the conversation lists. Optional: when empty
	// the server derives one from Message (see agent.StartChatSession) — the same
	// contract dto.CreateChatDialogRequest.Title offers. Worth sending when
	// Message is a boilerplate-wrapped prompt (the sites studio's case): the
	// caller knows the user's actual request, the first line of the template is
	// not a title anybody wants to read in an archive.
	Title string `json:"title,omitempty"`
	// Draft creates the session and its conversation and dispatches nothing. The
	// chat composer needs it to put a file in the very first message: an upload
	// is bound to a conversation, so the conversation has to exist before the
	// file can go into it. See dto.CreateChatDialogRequest.Draft.
	Draft         bool       `json:"draft,omitempty"`
	EnvironmentID *uuid.UUID `json:"environment_id"`
	FolderID      *uuid.UUID `json:"folder_id"`
	// ContextItems are Task/Doc/Conversation/Automation references the user
	// attached to this message via the frontend composer's context-item
	// picker — see agentdom.ContextItemRef.
	ContextItems []agentdom.ContextItemRef `json:"context_items,omitempty"`
	// OnBusy is "" (ask, the default) | "queue" | "force" — see
	// agentdom.OnBusyQueue/OnBusyForce's doc comments. Only meaningful when
	// the agent is already at its parallelism_limit of running
	// conversations; ignored otherwise.
	OnBusy string `json:"on_busy,omitempty"`
}

// ResolveAutoAgentRequest is the body for POST /projects/:projectId/agents/resolve-auto
// and POST /agents/resolve-auto (global) — Auto mode's first step, resolving
// which agent should handle a new conversation before StartChatSession/
// StartGlobalChatSession is called with the answer.
type ResolveAutoAgentRequest struct {
	Message string `json:"message" binding:"required"`
}

// ResolveAutoAgentResponse is the resolved agent to start (or continue) the
// chat with. Confidence is 0 when Jev wasn't configured/reachable and the
// resolution fell back to an arbitrary candidate — see
// handler.resolveAutoAgent's doc comment on why that's the right fallback
// for a low-stakes, reversible action like picking a chat agent.
type ResolveAutoAgentResponse struct {
	AgentID    uuid.UUID `json:"agent_id"`
	Confidence float64   `json:"confidence"`
}

// SendChatMessageRequest is the body for POST /chat-sessions/:sessionId/messages.
type SendChatMessageRequest struct {
	Message string `json:"message" binding:"required"`
	// ContextItems are Task/Doc/Conversation/Automation references the user
	// attached to this message via the frontend composer's context-item
	// picker — see agentdom.ContextItemRef.
	ContextItems []agentdom.ContextItemRef `json:"context_items,omitempty"`
	// AttachmentIDs are the dialog attachments this message carries — see
	// SendMessageRequest.AttachmentIDs.
	AttachmentIDs []uuid.UUID `json:"attachment_ids,omitempty"`
	// OnBusy: see StartChatSessionRequest.OnBusy's doc comment.
	OnBusy string `json:"on_busy,omitempty"`
}

// ChatSessionFromEntity maps an AgentChatSession entity to its DTO.
func ChatSessionFromEntity(s *agentdom.AgentChatSession) AgentChatSessionResponse {
	resp := AgentChatSessionResponse{
		ID:             s.ID,
		AgentID:        s.AgentID,
		ActorAccountID: s.ActorAccountID,
		Title:          s.Title,
		LastMessageAt:  s.LastMessageAt,
		CreatedAt:      s.CreatedAt,
	}
	if s.ProjectID != uuid.Nil {
		id := s.ProjectID
		resp.ProjectID = &id
	}
	if s.MemberID != uuid.Nil {
		id := s.MemberID
		resp.MemberID = &id
	}
	return resp
}

// =========================================================================
// Skill Template DTOs
// =========================================================================

// SkillTemplateResponse is the public view of a built-in skill template.
type SkillTemplateResponse struct {
	Slug        string   `json:"slug"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Content     string   `json:"content"`
	Triggers    []string `json:"triggers"`
}

// SkillTemplateFromEntity maps a SkillTemplate domain struct to its DTO.
func SkillTemplateFromEntity(t *agentdom.SkillTemplate) SkillTemplateResponse {
	triggers := t.Triggers
	if triggers == nil {
		triggers = []string{}
	}
	return SkillTemplateResponse{
		Slug:        t.Slug,
		Name:        t.Name,
		Description: t.Description,
		Content:     t.Content,
		Triggers:    triggers,
	}
}

// roleSummaries maps the roles of a global agent; project agents show none.
func roleSummaries(a *agentdom.Agent) []RoleSummaryResponse {
	if a.AgentScope != agentdom.AgentScopeGlobal {
		return nil
	}
	return RoleSummariesFromEntities(a.Roles)
}
