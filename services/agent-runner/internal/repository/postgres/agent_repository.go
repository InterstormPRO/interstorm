package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/agent"
)

// ErrNotLLMAgent is returned by FindByID for an agent that exists but isn't
// agent_type='llm', 'provider_cli' or 'chat' — this service only ever
// executes those types (llm/provider_cli both run through the same
// goose-serve-over-ACP path, chat runs in-process via internal/chatloop;
// acp-type agents stay entirely on apps/acp-bridge instead), so a caller
// that reaches this for an acp agent has a routing bug upstream, not a
// data problem to paper over here. Name kept as-is despite covering more
// than one type — provider_cli and chat reuse this exact same resolution
// path and callers branch on the returned AgentType, so "not (llm or
// provider_cli or chat)" still reads naturally enough without a rename.
var ErrNotLLMAgent = errors.New("postgres: agent is not agent_type=llm, provider_cli or chat")

type agentRecord struct {
	ID              uuid.UUID `db:"id"`
	Name            string    `db:"name"`
	Handle          string    `db:"handle"`
	AgentScope      string    `db:"agent_scope"`
	AgentType       string    `db:"agent_type"`
	LLMProvider     string    `db:"llm_provider"`
	LLMModel        string    `db:"llm_model"`
	LLMAPIKeySecret string    `db:"llm_api_key_secret"`
	LLMBaseURL      string    `db:"llm_base_url"`
	// CLIProvider/CLIModel/CLIAuthMode/CLIAPIKeySecret are provider_cli-only
	// — see agent.Config.CLIProvider's doc comment.
	CLIProvider       *string `db:"cli_provider"`
	CLIModel          string  `db:"cli_model"`
	CLIAuthMode       string  `db:"cli_auth_mode"`
	CLIAPIKeySecret   string  `db:"cli_api_key_secret"`
	SystemPrompt      string  `db:"system_prompt"`
	MaxIterations     int     `db:"max_iterations"`
	TimeoutMinutes    int     `db:"timeout_minutes"`
	GitCommitterName  string  `db:"git_committer_name"`
	GitCommitterEmail string  `db:"git_committer_email"`
	DockerEnabled     bool    `db:"docker_enabled"`
	// SelfVerifyEnabled is phase 3's chat-agent switch — only a chat agent
	// ever sets it meaningfully; see agent.Config.SelfVerifyEnabled.
	SelfVerifyEnabled bool `db:"self_verify_enabled"`
	// VisionEnabled is the chat agent's multimodal switch (migration 000119) —
	// see agent.Config.LLMVisionEnabled.
	VisionEnabled bool `db:"vision_enabled"`
	// RagMode is the chat agent's knowledge-base mode (phase 4, task 4.4)
	// — "off" or "auto" in practice; see agent.Config.RagMode.
	RagMode string `db:"rag_mode"`
}

type mcpServerRecord struct {
	ServerName string          `db:"server_name"`
	Transport  string          `db:"transport"`
	Command    *string         `db:"command"`
	Args       json.RawMessage `db:"args"`
	URL        *string         `db:"url"`
	Env        json.RawMessage `db:"env"`
	IsEnabled  bool            `db:"is_enabled"`
}

type skillRecord struct {
	ID           string          `db:"id"`
	SkillName    string          `db:"skill_name"`
	SkillContent string          `db:"skill_content"`
	Triggers     json.RawMessage `db:"triggers"`
	IsEnabled    bool            `db:"is_enabled"`
}

// skillFileRecord is one file of a multi-file skill attached to an agent,
// joined back to its agent_skills row by that row's package_id.
type skillFileRecord struct {
	SkillID string `db:"skill_id"`
	Path    string `db:"path"`
	Content []byte `db:"content"`
	Mode    int    `db:"mode"`
}

type envVarRecord struct {
	Key            string `db:"key"`
	EncryptedValue string `db:"encrypted_value"`
}

// AgentRepository reads llm-type agent configuration. Read-only — agent
// CRUD stays owned by services/api (see docs/architecture/service-
// boundaries.md's Boundary Rule); this service only ever reads what it
// needs to run a conversation.
type AgentRepository struct {
	db *sqlx.DB
}

// NewAgentRepository builds an AgentRepository backed by db.
func NewAgentRepository(db *sqlx.DB) *AgentRepository {
	return &AgentRepository{db: db}
}

// FindByID loads one agent's full llm-type, provider_cli-type or chat-type
// conversation config — the base row plus its MCP servers, skills, and
// environment variables (the same three tables, and the same rows,
// regardless of which of those types the agent is — see
// agent.Config.MCPServers' doc comment on why). Returns ErrNotLLMAgent for
// an acp-type agent and sql.ErrNoRows (via the underlying Get) for a
// missing/deleted one.
func (r *AgentRepository) FindByID(ctx context.Context, id uuid.UUID) (*agent.Config, error) {
	var rec agentRecord
	err := r.db.GetContext(ctx, &rec, `
		SELECT a.id, ac.name, a.handle,
		       CASE WHEN a.project_id IS NULL THEN 'global' ELSE 'project' END AS agent_scope,
		       a.agent_type, a.llm_provider, a.llm_model,
		       a.llm_api_key_secret, a.llm_base_url, a.system_prompt,
		       a.max_iterations, a.timeout_minutes,
		       a.git_committer_name, a.git_committer_email, a.docker_enabled,
		       a.cli_provider, a.cli_model, a.cli_auth_mode, a.cli_api_key_secret,
		       a.self_verify_enabled, a.rag_mode, a.vision_enabled
		FROM agents a
		JOIN accounts ac ON ac.id = a.id
		WHERE a.id = $1 AND ac.deleted_at IS NULL
	`, id)
	if err != nil {
		return nil, fmt.Errorf("postgres: find agent %s: %w", id, err)
	}
	if rec.AgentType != agent.AgentTypeLLM && rec.AgentType != agent.AgentTypeProviderCLI && rec.AgentType != agent.AgentTypeChat {
		return nil, fmt.Errorf("postgres: agent %s: %w", id, ErrNotLLMAgent)
	}

	mcpServers, err := r.listMCPServers(ctx, id)
	if err != nil {
		return nil, err
	}
	skills, err := r.listSkills(ctx, id)
	if err != nil {
		return nil, err
	}
	envVars, err := r.listEnvVars(ctx, id)
	if err != nil {
		return nil, err
	}

	return &agent.Config{
		ID:                rec.ID,
		Name:              rec.Name,
		Handle:            rec.Handle,
		AgentScope:        rec.AgentScope,
		AgentType:         rec.AgentType,
		LLMProvider:       rec.LLMProvider,
		LLMModel:          rec.LLMModel,
		LLMAPIKeySecret:   rec.LLMAPIKeySecret,
		LLMBaseURL:        rec.LLMBaseURL,
		CLIProvider:       derefOr(rec.CLIProvider, ""),
		CLIModel:          rec.CLIModel,
		CLIAuthMode:       rec.CLIAuthMode,
		CLIAPIKeySecret:   rec.CLIAPIKeySecret,
		SystemPrompt:      rec.SystemPrompt,
		MaxIterations:     rec.MaxIterations,
		TimeoutMinutes:    rec.TimeoutMinutes,
		GitCommitterName:  rec.GitCommitterName,
		GitCommitterEmail: rec.GitCommitterEmail,
		DockerEnabled:     rec.DockerEnabled,
		SelfVerifyEnabled: rec.SelfVerifyEnabled,
		LLMVisionEnabled:  rec.VisionEnabled,
		RagMode:           rec.RagMode,
		MCPServers:        mcpServers,
		Skills:            skills,
		EnvVars:           envVars,
	}, nil
}

func (r *AgentRepository) listMCPServers(ctx context.Context, agentID uuid.UUID) ([]agent.MCPServer, error) {
	var recs []mcpServerRecord
	err := r.db.SelectContext(ctx, &recs, `
		SELECT server_name, transport, command, args, url, env, is_enabled
		FROM agent_mcp_servers WHERE agent_id = $1
	`, agentID)
	if err != nil {
		return nil, fmt.Errorf("postgres: list mcp servers for agent %s: %w", agentID, err)
	}

	out := make([]agent.MCPServer, 0, len(recs))
	for _, rec := range recs {
		var args []string
		_ = json.Unmarshal(rec.Args, &args)
		var env map[string]string
		_ = json.Unmarshal(rec.Env, &env)
		out = append(out, agent.MCPServer{
			ServerName: rec.ServerName,
			Transport:  rec.Transport,
			Command:    derefOr(rec.Command, ""),
			Args:       args,
			URL:        derefOr(rec.URL, ""),
			Env:        env,
			IsEnabled:  rec.IsEnabled,
		})
	}
	return out, nil
}

func (r *AgentRepository) listSkills(ctx context.Context, agentID uuid.UUID) ([]agent.Skill, error) {
	var recs []skillRecord
	err := r.db.SelectContext(ctx, &recs, `
		SELECT id, skill_name, skill_content, triggers, is_enabled
		FROM agent_skills WHERE agent_id = $1
	`, agentID)
	if err != nil {
		return nil, fmt.Errorf("postgres: list skills for agent %s: %w", agentID, err)
	}

	files, err := r.listSkillFiles(ctx, agentID)
	if err != nil {
		return nil, err
	}

	out := make([]agent.Skill, 0, len(recs))
	for _, rec := range recs {
		var triggers []string
		_ = json.Unmarshal(rec.Triggers, &triggers)
		out = append(out, agent.Skill{
			SkillName:    rec.SkillName,
			SkillContent: rec.SkillContent,
			Files:        files[rec.ID],
			Triggers:     triggers,
			IsEnabled:    rec.IsEnabled,
		})
	}
	return out, nil
}

// listSkillFiles loads the package files of every multi-file skill attached to
// the agent, keyed by the agent_skills row that attaches the package. A skill
// attached from the catalog keeps its manifest in skill_content and its other
// files here; an inline skill simply has no rows and no entry in the map.
func (r *AgentRepository) listSkillFiles(ctx context.Context, agentID uuid.UUID) (map[string][]agent.SkillFile, error) {
	var recs []skillFileRecord
	err := r.db.SelectContext(ctx, &recs, `
		SELECT s.id AS skill_id, f.path, f.content, f.mode
		FROM agent_skills s
		JOIN skill_package_files f ON f.package_id = s.package_id
		WHERE s.agent_id = $1
		ORDER BY f.path
	`, agentID)
	if err != nil {
		return nil, fmt.Errorf("postgres: list skill files for agent %s: %w", agentID, err)
	}
	out := make(map[string][]agent.SkillFile, len(recs))
	for _, rec := range recs {
		out[rec.SkillID] = append(out[rec.SkillID], agent.SkillFile{
			Path:    rec.Path,
			Content: rec.Content,
			Mode:    rec.Mode,
		})
	}
	return out, nil
}

func (r *AgentRepository) listEnvVars(ctx context.Context, agentID uuid.UUID) ([]agent.EnvVar, error) {
	var recs []envVarRecord
	err := r.db.SelectContext(ctx, &recs, `
		SELECT key, encrypted_value FROM agent_environment_variables WHERE agent_id = $1
	`, agentID)
	if err != nil {
		return nil, fmt.Errorf("postgres: list env vars for agent %s: %w", agentID, err)
	}

	out := make([]agent.EnvVar, 0, len(recs))
	for _, rec := range recs {
		out = append(out, agent.EnvVar{Key: rec.Key, EncryptedValue: rec.EncryptedValue})
	}
	return out, nil
}

func derefOr(s *string, fallback string) string {
	if s == nil {
		return fallback
	}
	return *s
}

type acpAgentRecord struct {
	ID             uuid.UUID       `db:"id"`
	ProjectID      *uuid.UUID      `db:"project_id"`
	ACPProvider    *string         `db:"acp_provider"`
	ACPCommand     json.RawMessage `db:"acp_command"`
	ACPModel       string          `db:"acp_model"`
	ACPEffort      string          `db:"acp_effort"`
	TimeoutMinutes int             `db:"timeout_minutes"`
}

// FindByBridgeTokenHash resolves the acp-type agent whose current bridge
// token hashes to tokenHash — mirrors
// find_agent_by_bridge_token_hash, used to authenticate an incoming
// /agent-bridge/ws connection (see internal/acpbridge/server.go). Returns
// (nil, nil) — not an error — for a hash miss, a non-acp agent, or a
// soft-deleted one; sql.ErrNoRows is deliberately swallowed here rather
// than surfaced, since "no match" is an ordinary, expected outcome for an
// unauthenticated caller, not a data-layer failure.
func (r *AgentRepository) FindByBridgeTokenHash(ctx context.Context, tokenHash string) (*agent.ACPConfig, error) {
	var rec acpAgentRecord
	err := r.db.GetContext(ctx, &rec, `
		SELECT a.id, a.project_id, a.acp_provider, a.acp_command, a.acp_model, a.acp_effort, a.timeout_minutes
		FROM agents a
		JOIN accounts ac ON ac.id = a.id AND ac.deleted_at IS NULL
		WHERE a.acp_bridge_token_hash = $1 AND a.agent_type = 'acp'
	`, tokenHash)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("postgres: find agent by bridge token hash: %w", err)
	}
	return rec.toACPConfig()
}

// FindACPByID loads one acp-type agent's dispatch configuration by ID —
// used by acpdispatch to resolve the agent a trigger names, after the
// caller has already established (via handler.Handler's own agent_type
// lookup) that this agent is acp-type. Returns sql.ErrNoRows, via the
// underlying Get, for a missing/deleted agent or one that turns out not to
// be acp-type after all — that second case is a routing bug upstream, not
// something this method distinguishes from "not found".
func (r *AgentRepository) FindACPByID(ctx context.Context, id uuid.UUID) (*agent.ACPConfig, error) {
	var rec acpAgentRecord
	err := r.db.GetContext(ctx, &rec, `
		SELECT a.id, a.project_id, a.acp_provider, a.acp_command, a.acp_model, a.acp_effort, a.timeout_minutes
		FROM agents a
		JOIN accounts ac ON ac.id = a.id AND ac.deleted_at IS NULL
		WHERE a.id = $1 AND a.agent_type = 'acp'
	`, id)
	if err != nil {
		return nil, fmt.Errorf("postgres: find acp agent %s: %w", id, err)
	}
	return rec.toACPConfig()
}

func (rec acpAgentRecord) toACPConfig() (*agent.ACPConfig, error) {
	var acpCommand []string
	if len(rec.ACPCommand) > 0 {
		if err := json.Unmarshal(rec.ACPCommand, &acpCommand); err != nil {
			return nil, fmt.Errorf("postgres: decode acp_command for agent %s: %w", rec.ID, err)
		}
	}
	return &agent.ACPConfig{
		ID:             rec.ID,
		ProjectID:      rec.ProjectID,
		ACPProvider:    derefOr(rec.ACPProvider, ""),
		ACPCommand:     acpCommand,
		ACPModel:       rec.ACPModel,
		ACPEffort:      rec.ACPEffort,
		TimeoutMinutes: rec.TimeoutMinutes,
	}, nil
}
