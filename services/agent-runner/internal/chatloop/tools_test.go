package chatloop

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/agent"
)

type stubMCPClient struct {
	name  string
	tools []mcpTool
	err   error
}

func (c stubMCPClient) ListTools(context.Context) ([]mcpTool, error) { return c.tools, c.err }

func (c stubMCPClient) CallTool(_ context.Context, name string, _ json.RawMessage) (mcpCallResult, error) {
	return mcpCallResult{Content: []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}{{Type: "text", Text: c.name + ":" + name}}}, nil
}

func (c stubMCPClient) Close() {}

func newToolset() *mcpToolset {
	return &mcpToolset{byName: map[string]exposedTool{}, log: discardLogger()}
}

func TestToolsetRegistersEachServersTools(t *testing.T) {
	tools := newToolset()
	tools.register(context.Background(), "interstorm", stubMCPClient{name: "interstorm", tools: []mcpTool{
		{Name: "list_projects", Description: "list"},
		{Name: "create_task", InputSchema: json.RawMessage(`{"type":"object"}`)},
	}})

	specs := tools.Specs()
	if len(specs) != 2 {
		t.Fatalf("specs = %#v, want both tools", specs)
	}
	if specs[1].InputSchema == nil {
		t.Fatalf("spec = %#v, want the server's schema kept", specs[1])
	}
	// A tool without a schema still has to be callable — OpenAI rejects
	// parameters that aren't an object schema.
	if string(specs[0].InputSchema) != `{"type":"object","properties":{}}` {
		t.Fatalf("default schema = %s", specs[0].InputSchema)
	}

	out, err := tools.Call(context.Background(), "create_task", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if out != "interstorm:create_task" {
		t.Fatalf("Call result = %q", out)
	}
}

func TestToolsetDisambiguatesCollidingNames(t *testing.T) {
	tools := newToolset()
	tools.register(context.Background(), "first", stubMCPClient{name: "first", tools: []mcpTool{{Name: "search"}}})
	tools.register(context.Background(), "second", stubMCPClient{name: "second", tools: []mcpTool{{Name: "search"}}})

	names := map[string]bool{}
	for _, spec := range tools.Specs() {
		names[spec.Name] = true
	}
	if !names["search"] || !names["second__search"] {
		t.Fatalf("tool names = %#v, want the bare first name and a prefixed second", names)
	}

	// The remote name is what the owning server is actually asked for.
	remote := tools.byName["second__search"].remoteName
	if remote != "search" {
		t.Fatalf("remote name = %q, want the server's own name", remote)
	}
}

func TestToolsetSanitizesNamesForTheProviderGrammar(t *testing.T) {
	tools := newToolset()
	tools.register(context.Background(), "server", stubMCPClient{name: "server", tools: []mcpTool{
		{Name: "tasks.create"},
		{Name: strings.Repeat("x", 80)},
	}})

	specs := tools.Specs()
	if specs[0].Name != "tasks_create" {
		t.Fatalf("name = %q, want dots replaced", specs[0].Name)
	}
	if len(specs[1].Name) != 64 {
		t.Fatalf("name length = %d, want 64", len(specs[1].Name))
	}
	if remote := tools.byName["tasks_create"].remoteName; remote != "tasks.create" {
		t.Fatalf("remote name = %q, want the server's original", remote)
	}
}

func TestToolsetReportsUnknownTools(t *testing.T) {
	tools := newToolset()
	if _, err := tools.Call(context.Background(), "nope", nil); err == nil {
		t.Fatal("Call accepted an unknown tool, want an error")
	}
}

func TestToolsetSurfacesToolErrors(t *testing.T) {
	tools := newToolset()
	tools.register(context.Background(), "interstorm", stubMCPClient{name: "interstorm", tools: []mcpTool{{Name: "boom"}}})
	// A tool that answered with isError is reported as an error, but its
	// text still reaches the model — see mcpToolset.Call.
	byName := tools.byName["boom"]
	byName.client = errorMCPClient{}
	tools.byName["boom"] = byName

	out, err := tools.Call(context.Background(), "boom", nil)
	if err == nil {
		t.Fatal("Call succeeded on an isError result, want an error")
	}
	if out != "the tool said no" {
		t.Fatalf("result text = %q, want the tool's own message kept", out)
	}
}

type errorMCPClient struct{}

func (errorMCPClient) ListTools(context.Context) ([]mcpTool, error) { return nil, nil }

func (errorMCPClient) CallTool(context.Context, string, json.RawMessage) (mcpCallResult, error) {
	return mcpCallResult{
		Content: []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}{{Type: "text", Text: "the tool said no"}},
		IsError: true,
	}, nil
}

func (errorMCPClient) Close() {}

// ─── interstorm MCP server wiring ─────────────────────────────────────────────────

type stubKeys struct{ key string }

func (k stubKeys) APIKeyFor(context.Context, uuid.UUID) (string, error) { return k.key, nil }

func TestInterstormServerCommandAndEnv(t *testing.T) {
	agentID := uuid.New()
	conversationID := uuid.New()
	projectID := uuid.New()
	memberID := uuid.New()
	workdir := "/workspace/repo"
	r := New(nil, Options{
		AgentKeys:      stubKeys{key: "interstorm-key"},
		InterstormAPIURL:     "http://api:8080",
		InterstormGatewayURL: "http://gateway:8080",
	}, discardLogger())

	name, command, args, env, ok := r.interstormServerCommandAndEnv(context.Background(), agent.Config{ID: agentID}, agent.Trigger{
		ConversationID: conversationID,
		ProjectID:      projectID,
		ActorMemberID:  &memberID,
		RepoPluginIDs:  []string{"repo-a", "repo-b"},
		Workdir:        &workdir,
	})
	if !ok {
		t.Fatal("interstormServerCommandAndEnv returned ok=false, want the built-in server")
	}
	if name != "interstorm" || command != interstormMCPBinName || len(args) != 0 {
		t.Fatalf("server = %q/%q %v, want the installed binary", name, command, args)
	}
	want := map[string]string{
		"INTERSTORM_API_KEY":         "interstorm-key",
		"INTERSTORM_API_URL":         "http://api:8080",
		"INTERSTORM_GATEWAY_URL":     "http://gateway:8080",
		"INTERSTORM_AGENT_ID":        agentID.String(),
		"INTERSTORM_CONVERSATION_ID": conversationID.String(),
		"INTERSTORM_PROJECT_ID":      projectID.String(),
		"INTERSTORM_OWNER_MEMBER_ID": memberID.String(),
		"INTERSTORM_REPO_PLUGIN_IDS": "repo-a,repo-b",
		"INTERSTORM_WORKDIR":         workdir,
	}
	for k, v := range want {
		if env[k] != v {
			t.Errorf("env[%s] = %q, want %q", k, env[k], v)
		}
	}
}

func TestInterstormServerOmittedWithoutAWiring(t *testing.T) {
	// No AgentKeys (a test/tooling Handler) or no API URL: the turn still
	// runs, just with the agent's own MCP servers only.
	for _, opts := range []Options{
		{InterstormAPIURL: "http://api:8080"},
		{AgentKeys: stubKeys{key: "k"}},
	} {
		r := New(nil, opts, discardLogger())
		if _, _, _, _, ok := r.interstormServerCommandAndEnv(context.Background(), agent.Config{ID: uuid.New()}, agent.Trigger{}); ok {
			t.Fatalf("opts %#v produced an interstorm server, want it omitted", opts)
		}
	}
}

func TestInterstormServerDevSourceDirRunsNode(t *testing.T) {
	r := New(nil, Options{
		AgentKeys:       stubKeys{key: "k"},
		InterstormAPIURL:      "http://api:8080",
		MCPDevSourceDir: "/home/dev/interstorm/apps/mcp",
	}, discardLogger())

	_, command, args, _, ok := r.interstormServerCommandAndEnv(context.Background(), agent.Config{ID: uuid.New()}, agent.Trigger{
		ConversationID: uuid.New(),
	})
	if !ok {
		t.Fatal("interstormServerCommandAndEnv returned ok=false")
	}
	if command != "node" || len(args) != 1 || args[0] != "/home/dev/interstorm/apps/mcp/build/index.js" {
		t.Fatalf("command = %q %v, want the local checkout", command, args)
	}
}

func TestInterstormServerOmitsProjectScopedEnvForGlobalChats(t *testing.T) {
	r := New(nil, Options{AgentKeys: stubKeys{key: "k"}, InterstormAPIURL: "http://api:8080"}, discardLogger())
	_, _, _, env, ok := r.interstormServerCommandAndEnv(context.Background(), agent.Config{ID: uuid.New()}, agent.Trigger{
		ConversationID: uuid.New(),
	})
	if !ok {
		t.Fatal("interstormServerCommandAndEnv returned ok=false")
	}
	if _, set := env["INTERSTORM_PROJECT_ID"]; set {
		t.Fatalf("env = %#v, want no project for a global chat", env)
	}
}
