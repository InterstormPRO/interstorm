package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/platform/authz/iam"
)

// alwaysGlobalAgent is a scope lookup that calls every project agent a global
// one, so a route gated with AgentManage has to authorize on "agent/{agentId}"
// instead of the project's own agent resource.
type alwaysGlobalAgent struct{}

func (alwaysGlobalAgent) IsGlobalAgent(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return true, nil
}

// agentManageMounts names every route that configures one project agent: its
// settings, credentials, bridge and MCP keys, avatar, MCP servers, skills, env
// vars and Git setup. Each is mounted with require.AgentManage, so a global
// agent invited into the project cannot be configured through a grant scoped to
// that single project (GHSA-4g24-wfv6-mqg9). A key is the method, a space, and
// the pattern tail after "/projects/{projectId}/agents/{agentId}" — so the
// agent's own row is "PATCH " and "DELETE ".
var agentManageMounts = map[string]bool{
	http.MethodPatch + " ":                          true,
	http.MethodDelete + " ":                         true,
	http.MethodPost + " /acp-bridge-token":          true,
	http.MethodPost + " /mcp-agent-key":             true,
	http.MethodPost + " /verify-cli-login":          true,
	http.MethodPost + " /avatar/initiate-upload":    true,
	http.MethodPost + " /avatar/complete-upload":    true,
	http.MethodDelete + " /avatar":                  true,
	http.MethodPut + " /git/triggers/{kind}":        true,
	http.MethodPost + " /git/identity/setup":        true,
	http.MethodDelete + " /git/identity":            true,
	http.MethodPost + " /git/identity/access/begin": true,
	http.MethodPost + " /mcp-servers":               true,
	http.MethodPatch + " /mcp-servers/{serverId}":   true,
	http.MethodDelete + " /mcp-servers/{serverId}":  true,
	http.MethodPost + " /skills":                    true,
	http.MethodPatch + " /skills/{skillId}":         true,
	http.MethodDelete + " /skills/{skillId}":        true,
	http.MethodPost + " /env-vars":                  true,
	http.MethodPatch + " /env-vars/{envVarId}":      true,
	http.MethodDelete + " /env-vars/{envVarId}":     true,
}

// TestProjectAgentConfigRoutesAreScopeAware is the mount-side guard for the same
// fix: it walks the real router with a lookup reporting every agent as global
// and drives one request per project agent route as a caller holding only
// project-scoped grants. A configuration route must refuse — its gate asks for
// the platform resource the grant does not reach — while the routes that merely
// use the agent (reads, chat sessions, memories) stay reachable. Reverting one
// mount to AgentUse turns that route's 403 into a 204.
func TestProjectAgentConfigRoutesAreScopeAware(t *testing.T) {
	token := issueAccessTokenForRouterTests(t)
	project, agent := uuid.NewString(), uuid.NewString()
	grants := []iam.Grant{
		projectRole(project,
			allow([]string{"agents:read", "agents:write"}, "project/"+project, "project/"+project+"/agent/*"),
			allow([]string{"git:read", "git:write"}, "project/"+project),
			// Chatting with an agent is authorized on the same agent resource
			// under the conversation actions; it is a use, not a configuration.
			allow([]string{"conversations:read", "conversations:write"}, "project/"+project, "project/"+project+"/agent/*"),
		),
		// An agent's Git identity also needs a workspace-level action; it is
		// granted so that only the agent gate can be what refuses.
		platformRole(allow([]string{"git.identities:manage"}, "git_identity/*")),
	}
	deps := coverageDeps(newTestIAM(&iamUserStore{grants: grants}))
	deps.AgentScopes = alwaysGlobalAgent{}

	// The same walk backs both the assertions and the mount-table check, so the
	// table cannot drift from what was actually probed.
	walked := walkGates(t, deps)

	const root = "/api/v1/projects/{projectId}/agents/{agentId}"
	seen, used := 0, 0
	for _, rt := range walked {
		if !strings.HasPrefix(rt.pattern, root) {
			continue
		}
		agentGated := false
		for _, g := range rt.gates {
			if g.resource == resAgent {
				agentGated = true
			}
		}
		if !agentGated {
			continue
		}
		key := rt.method + " " + strings.TrimPrefix(rt.pattern, root)
		// A route is either a configuration route or one that merely uses the
		// agent; a configuration route missing from the table would silently
		// join the second group, so the table is checked for exactness below.
		config := agentManageMounts[key]
		if !config {
			used++
		}
		path := routeParamRe.ReplaceAllStringFunc(strings.ReplaceAll(rt.pattern, "*", "x"), func(p string) string {
			switch p {
			case "{projectId}":
				return project
			case "{agentId}":
				return agent
			}
			return uuid.NewString()
		})
		req := httptest.NewRequestWithContext(t.Context(), rt.method, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		rt.handler.ServeHTTP(rec, req)
		want := http.StatusNoContent
		if config {
			want = http.StatusForbidden
		}
		if rec.Code != want {
			t.Errorf("%s %s: got %d, want %d (configuration route: %v on a global agent)", rt.method, path, rec.Code, want, config)
		}
		seen++
	}
	for key := range agentManageMounts {
		mounted := false
		for _, rt := range walked {
			if rt.method+" "+strings.TrimPrefix(rt.pattern, root) != key {
				continue
			}
			for _, g := range rt.gates {
				if g.resource == resAgent {
					mounted = true
				}
			}
		}
		if !mounted {
			t.Errorf("route %q is not mounted on a project agent with an agent gate", key)
		}
	}
	// The harness has to reach the routes it claims to check: every
	// configuration route plus the plain use routes of the same agent.
	if seen < len(agentManageMounts)+10 {
		t.Errorf("exercised %d project agent routes, want at least %d", seen, len(agentManageMounts)+10)
	}
	if used == 0 {
		t.Error("no agent use route was exercised, so these assertions prove nothing")
	}
}
