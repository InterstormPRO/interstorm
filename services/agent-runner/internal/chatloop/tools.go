package chatloop

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/agent"
)

// toolConnectTimeout bounds connecting one MCP server during a turn's
// setup. A server that can't be reached is left out of this turn (and
// logged) rather than failing the whole reply — the agent still has its
// other tools and can tell the user what it couldn't reach.
const toolConnectTimeout = 30 * time.Second

// invalidToolNameChars matches everything OpenAI's tool-name grammar
// disallows (^[a-zA-Z0-9_-]{1,64}$). Names are sanitized rather than
// rejected: the model only needs a stable identifier, and MCP servers in the
// wild do use dots.
var invalidToolNameChars = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

// exposedTool is one tool as advertised to the model, together with the
// server and the server-side name it actually calls.
type exposedTool struct {
	spec       ToolSpec
	client     mcpClient
	remoteName string
}

// mcpToolset aggregates every connected MCP server into one flat tool list.
// Tool calls are executed sequentially by the loop, so no locking is needed
// beyond what each client already does for its own transport.
type mcpToolset struct {
	clients []mcpClient
	tools   []exposedTool
	byName  map[string]exposedTool
	log     *slog.Logger
}

func (t *mcpToolset) Specs() []ToolSpec {
	out := make([]ToolSpec, 0, len(t.tools))
	for _, tool := range t.tools {
		out = append(out, tool.spec)
	}
	return out
}

func (t *mcpToolset) Call(ctx context.Context, name string, args json.RawMessage) (string, error) {
	tool, ok := t.byName[name]
	if !ok {
		return "", fmt.Errorf("chatloop: unknown tool %q", name)
	}
	result, err := tool.client.CallTool(ctx, tool.remoteName, args)
	if err != nil {
		return "", fmt.Errorf("chatloop: tool %s failed: %w", name, err)
	}
	text := result.text()
	if result.IsError {
		return text, fmt.Errorf("chatloop: tool %s reported an error", name)
	}
	return text, nil
}

func (t *mcpToolset) Close() {
	for _, c := range t.clients {
		c.Close()
	}
	t.clients = nil
}

// openToolset connects cfg's enabled MCP servers plus the built-in Interstorm PRO
// server, the same set the sandbox path gives goose (see
// executor.buildMCPServers) — with the difference that a server which
// fails to connect is skipped here, since there is no in-sandbox fallback.
func (r *Runner) openToolset(ctx context.Context, cfg agent.Config, trigger agent.Trigger) Toolset {
	tools := &mcpToolset{byName: map[string]exposedTool{}, log: r.log}
	addServer := func(name, transport, command string, args []string, url string, env map[string]string) {
		connectCtx, cancel := context.WithTimeout(ctx, toolConnectTimeout)
		defer cancel()
		client, err := connectMCP(connectCtx, name, transport, command, args, url, env, r.log)
		if err != nil {
			r.log.Warn("chatloop: skipping an mcp server that failed to connect",
				"agent_id", cfg.ID, "server", name, "transport", transport, "error", err)
			return
		}
		if err := initializeMCP(connectCtx, client, name); err != nil {
			client.Close()
			r.log.Warn("chatloop: skipping an mcp server that failed to initialize",
				"agent_id", cfg.ID, "server", name, "error", err)
			return
		}
		tools.clients = append(tools.clients, client)
		tools.register(ctx, name, client)
	}
	for _, server := range cfg.MCPServers {
		if !server.IsEnabled {
			continue
		}
		addServer(server.ServerName, server.Transport, server.Command, server.Args, server.URL, server.Env)
	}
	if name, command, args, env, ok := r.interstormServerCommandAndEnv(ctx, cfg, trigger); ok {
		addServer(name, "stdio", command, args, "", env)
	}
	return tools
}

// register lists one server's tools and adds the ones whose names don't
// already belong to an earlier server. A collision keeps the first server's
// bare name and exposes the later one as "<server>__<tool>", so a model
// prompt that names a tool (the bundled `interstorm` skill does) keeps working.
func (t *mcpToolset) register(ctx context.Context, server string, client mcpClient) {
	listCtx, cancel := context.WithTimeout(ctx, toolConnectTimeout)
	defer cancel()
	list, err := client.ListTools(listCtx)
	if err != nil {
		t.log.Warn("chatloop: failed to list an mcp server's tools", "server", server, "error", err)
		return
	}
	for _, tool := range list {
		name := sanitizeToolName(tool.Name)
		if _, taken := t.byName[name]; taken {
			name = sanitizeToolName(server + "__" + tool.Name)
			if _, stillTaken := t.byName[name]; stillTaken {
				t.log.Warn("chatloop: two mcp servers expose the same tool name", "server", server, "tool", tool.Name)
				continue
			}
		}
		schema := tool.InputSchema
		if len(schema) == 0 || !json.Valid(schema) {
			schema = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		exposed := exposedTool{
			spec: ToolSpec{
				Name:        name,
				Description: tool.Description,
				InputSchema: schema,
			},
			client:     client,
			remoteName: tool.Name,
		}
		t.tools = append(t.tools, exposed)
		t.byName[name] = exposed
	}
}

// sanitizeToolName maps a tool name onto OpenAI's tool-name grammar and
// caps it at the 64-character limit.
func sanitizeToolName(name string) string {
	cleaned := invalidToolNameChars.ReplaceAllString(strings.TrimSpace(name), "_")
	if cleaned == "" {
		cleaned = "tool"
	}
	if len(cleaned) > 64 {
		cleaned = cleaned[:64]
	}
	return cleaned
}

// interstormMCPBinName is the Interstorm PRO MCP server's executable as installed in the
// agent-runner image (the Dockerfile puts @interstormpro/interstorm-mcp's `interstorm` bin on
// PATH). The sandbox path uses an absolute /usr/bin/interstorm for ACP's own
// schema requirement; exec.Command here resolves via PATH, which is what a
// locally-spawned child process wants.
const interstormMCPBinName = "interstorm"

// interstormServerCommandAndEnv resolves the built-in Interstorm PRO MCP server for a chat
// turn. Mirrors executor.interstormMCPServerCommandAndEnv's env contract exactly —
// apps/mcp reads INTERSTORM_API_KEY/INTERSTORM_API_URL/INTERSTORM_PROJECT_ID/... and the agent
// acts with its own account's key.
func (r *Runner) interstormServerCommandAndEnv(ctx context.Context, cfg agent.Config, trigger agent.Trigger) (name, command string, args []string, env map[string]string, ok bool) {
	if r.opts.AgentKeys == nil || r.opts.InterstormAPIURL == "" {
		return "", "", nil, nil, false
	}
	keyCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	apiKey, err := r.opts.AgentKeys.APIKeyFor(keyCtx, cfg.ID)
	if err != nil {
		r.log.Warn("chatloop: failed to get the agent's api key; the Interstorm PRO MCP server is omitted",
			"agent_id", cfg.ID, "error", err)
		return "", "", nil, nil, false
	}
	env = map[string]string{
		"INTERSTORM_API_KEY":         apiKey,
		"INTERSTORM_API_URL":         r.opts.InterstormAPIURL,
		"INTERSTORM_GATEWAY_URL":     r.opts.InterstormGatewayURL,
		"INTERSTORM_AGENT_ID":        cfg.ID.String(),
		"INTERSTORM_CONVERSATION_ID": trigger.ConversationID.String(),
	}
	if trigger.ProjectID != uuid.Nil {
		env["INTERSTORM_PROJECT_ID"] = trigger.ProjectID.String()
	}
	if trigger.ActorMemberID != nil {
		env["INTERSTORM_OWNER_MEMBER_ID"] = trigger.ActorMemberID.String()
	}
	if len(trigger.RepoPluginIDs) > 0 {
		env["INTERSTORM_REPO_PLUGIN_IDS"] = strings.Join(trigger.RepoPluginIDs, ",")
	}
	if trigger.Workdir != nil {
		env["INTERSTORM_WORKDIR"] = *trigger.Workdir
	}
	command, args = interstormMCPBinName, []string{}
	if r.opts.MCPDevSourceDir != "" {
		// Dev override: run from a local apps/mcp checkout. Unlike the
		// sandbox path, this process sees the host directory directly (no
		// bind mount involved), so the checkout's own path is used as-is.
		command = "node"
		args = []string{strings.TrimRight(r.opts.MCPDevSourceDir, "/") + "/build/index.js"}
	}
	return "interstorm", command, args, env, true
}
