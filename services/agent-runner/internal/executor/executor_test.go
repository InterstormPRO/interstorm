package executor

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/acp"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/agent"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/repository/postgres"
)

func findInterstormServer(t *testing.T, servers []acp.MCPServerConfig) acp.MCPServerConfig {
	t.Helper()
	for _, s := range servers {
		if s.Name == "interstorm" {
			return s
		}
	}
	t.Fatalf("no MCP server named %q in %+v", "interstorm", servers)
	return acp.MCPServerConfig{}
}

func envValue(env *[]acp.EnvVariable, name string) (string, bool) {
	if env == nil {
		return "", false
	}
	for _, e := range *env {
		if e.Name == name {
			return e.Value, true
		}
	}
	return "", false
}

// TestBuildMCPServers_AlwaysSetsConversationID pins that INTERSTORM_CONVERSATION_ID
// is forwarded unconditionally (trigger.ConversationID is always set,
// unlike ProjectID/ActorAccountID).
func TestBuildMCPServers_AlwaysSetsConversationID(t *testing.T) {
	e := &Executor{opts: Options{AgentKeys: fakeAgentKeys{}, InterstormAPIURL: "http://api", InterstormGatewayURL: "http://gw"}}
	conversationID := uuid.New()
	trigger := agent.Trigger{ConversationID: conversationID, AgentID: uuid.New()}
	cfg := agent.Config{ID: uuid.New()}

	servers := e.buildMCPServers(trigger, cfg)
	interstorm := findInterstormServer(t, servers)

	val, ok := envValue(interstorm.Env, "INTERSTORM_CONVERSATION_ID")
	if !ok {
		t.Fatalf("INTERSTORM_CONVERSATION_ID not set in interstorm MCP server env: %+v", interstorm.Env)
	}
	if val != conversationID.String() {
		t.Errorf("INTERSTORM_CONVERSATION_ID = %q, want %q", val, conversationID.String())
	}
}

func TestBuildMCPServers_SetsOwnerMemberIDWhenPresent(t *testing.T) {
	e := &Executor{opts: Options{AgentKeys: fakeAgentKeys{}, InterstormAPIURL: "http://api", InterstormGatewayURL: "http://gw"}}
	owner := uuid.New()
	cfg := agent.Config{ID: uuid.New()}

	with := findInterstormServer(t, e.buildMCPServers(agent.Trigger{ConversationID: uuid.New(), AgentID: uuid.New(), ActorMemberID: &owner}, cfg))
	if val, ok := envValue(with.Env, "INTERSTORM_OWNER_MEMBER_ID"); !ok || val != owner.String() {
		t.Errorf("INTERSTORM_OWNER_MEMBER_ID = %q (set=%v), want %q", val, ok, owner.String())
	}

	without := findInterstormServer(t, e.buildMCPServers(agent.Trigger{ConversationID: uuid.New(), AgentID: uuid.New()}, cfg))
	if _, ok := envValue(without.Env, "INTERSTORM_OWNER_MEMBER_ID"); ok {
		t.Error("INTERSTORM_OWNER_MEMBER_ID must be absent when the run has no actor member")
	}
}

func TestBuildMCPServers_SetsRepoPluginIDsWhenPresent(t *testing.T) {
	e := &Executor{opts: Options{AgentKeys: fakeAgentKeys{}, InterstormAPIURL: "http://api", InterstormGatewayURL: "http://gw"}}
	trigger := agent.Trigger{
		ConversationID: uuid.New(),
		AgentID:        uuid.New(),
		RepoPluginIDs:  []string{"com.interstorm.github", "com.interstorm.gitlab"},
	}
	cfg := agent.Config{ID: uuid.New()}

	servers := e.buildMCPServers(trigger, cfg)
	interstorm := findInterstormServer(t, servers)

	val, ok := envValue(interstorm.Env, "INTERSTORM_REPO_PLUGIN_IDS")
	if !ok {
		t.Fatalf("INTERSTORM_REPO_PLUGIN_IDS not set in interstorm MCP server env: %+v", interstorm.Env)
	}
	if val != "com.interstorm.github,com.interstorm.gitlab" {
		t.Errorf("INTERSTORM_REPO_PLUGIN_IDS = %q, want %q", val, "com.interstorm.github,com.interstorm.gitlab")
	}
}

func TestBuildMCPServers_OmitsRepoPluginIDsWhenAbsent(t *testing.T) {
	e := &Executor{opts: Options{AgentKeys: fakeAgentKeys{}, InterstormAPIURL: "http://api", InterstormGatewayURL: "http://gw"}}
	trigger := agent.Trigger{ConversationID: uuid.New(), AgentID: uuid.New()}
	cfg := agent.Config{ID: uuid.New()}

	servers := e.buildMCPServers(trigger, cfg)
	interstorm := findInterstormServer(t, servers)

	if _, ok := envValue(interstorm.Env, "INTERSTORM_REPO_PLUGIN_IDS"); ok {
		t.Errorf("INTERSTORM_REPO_PLUGIN_IDS should be omitted when trigger.RepoPluginIDs is empty, env: %+v", interstorm.Env)
	}
}

// TestBuildMCPServers_OmitsActorUserIDForProjectScopedAgent reproduces the
// real failure: a project-scoped conversation resumed on a persistent
// environment/sandbox somehow carries a non-nil trigger.ActorAccountID (its
// origin predates this fix and isn't itself reproduced here), and that
// value gets baked into the sandbox's env at creation and persists across
// every resume. Forwarding it to a project-scoped agent's MCP calls made
// every one of them fail auth with "unable to verify claimed agent
// identity" (401) — including read_conversation, list_tasks, anything —
// because services/api's verifyAgentIdentity rejects an actor claim
// outright for a non-global agent, in required (not optional) auth
// middleware that runs before any handler-specific logic. AgentScope is
// the guard: it must never be forwarded for a project-scoped agent
// regardless of what trigger.ActorAccountID holds.
func TestBuildMCPServers_NeverForwardsAnActorUser(t *testing.T) {
	e := &Executor{opts: Options{AgentKeys: fakeAgentKeys{}, InterstormAPIURL: "http://api", InterstormGatewayURL: "http://gw"}}
	actorAccountID := uuid.New()
	trigger := agent.Trigger{ConversationID: uuid.New(), AgentID: uuid.New(), ActorAccountID: &actorAccountID}
	for _, scope := range []string{"project", agent.AgentScopeGlobal} {
		cfg := agent.Config{ID: uuid.New(), AgentScope: scope}
		interstorm := findInterstormServer(t, e.buildMCPServers(trigger, cfg))
		if val, ok := envValue(interstorm.Env, "INTERSTORM_ACTOR_USER_ID"); ok {
			t.Errorf("%s agent: an agent acts with its own permissions only, but INTERSTORM_ACTOR_USER_ID = %q", scope, val)
		}
	}
}

// The agent's MCP server authenticates with the key issued for that agent.
func TestBuildMCPServers_UsesTheAgentsOwnKey(t *testing.T) {
	e := &Executor{opts: Options{AgentKeys: fakeAgentKeys{}, InterstormAPIURL: "http://api", InterstormGatewayURL: "http://gw"}}
	cfg := agent.Config{ID: uuid.New(), AgentScope: "project"}
	interstorm := findInterstormServer(t, e.buildMCPServers(agent.Trigger{ConversationID: uuid.New(), AgentID: cfg.ID}, cfg))
	if val, _ := envValue(interstorm.Env, "INTERSTORM_API_KEY"); val != "paca_issued-key" {
		t.Errorf("INTERSTORM_API_KEY = %q", val)
	}
}

// fakeAgentKeys is an AgentKeyIssuer returning a fixed key.
type fakeAgentKeys struct{}

func (fakeAgentKeys) APIKeyFor(context.Context, uuid.UUID) (string, error) {
	return "paca_issued-key", nil
}

// TestEnvironmentHasOtherActiveTurn_FailsClosedOnADownDatabase pins the safe
// direction of the uncertainty behind sandbox.ErrProviderConflictBusy: not
// knowing whether a turn is live must never be read as "idle", because the
// alternative silently rolls the container out from under a running
// conversation — losing its in-flight turn and everything not on the volume.
func TestEnvironmentHasOtherActiveTurn_FailsClosedOnADownDatabase(t *testing.T) {
	sqlDB, err := sql.Open("pgx", "host=127.0.0.1 port=1 dbname=nope user=nope sslmode=disable connect_timeout=1")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { sqlDB.Close() })

	e := &Executor{
		convRepo: postgres.NewConversationRepository(sqlx.NewDb(sqlDB, "pgx")),
		log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if !e.environmentHasOtherActiveTurn(ctx, uuid.New(), uuid.New()) {
		t.Error("environmentHasOtherActiveTurn reported an unreachable database as idle, want busy (fail closed)")
	}
}

// TestEnvironmentHasOtherActiveTurn_NoRepositoryIsIdle covers the ephemeral
// path: an executor built without an environment repository never attaches a
// conversation to a static environment, so there is no other turn to wait for
// — and it must not panic on the nil field.
func TestEnvironmentHasOtherActiveTurn_NoRepositoryIsIdle(t *testing.T) {
	e := &Executor{}
	if e.environmentHasOtherActiveTurn(context.Background(), uuid.New(), uuid.New()) {
		t.Error("environmentHasOtherActiveTurn without a convRepo = busy, want idle")
	}
}
