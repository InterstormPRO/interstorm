package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	accountdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/account"
	apikeydom "github.com/InterstormPRO/interstorm/services/api/internal/domain/apikey"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/authz/iam"
)

// agentHoldsPlatformRole is a role-attachment lookup that answers that the
// agent whose credential is being minted holds one platform role. That is the
// situation the minting gate exists for: the key would carry that role.
type agentHoldsPlatformRole struct{ noRoleAttachments }

func (agentHoldsPlatformRole) AgentRoleIDs(context.Context, uuid.UUID) ([]uuid.UUID, error) {
	return []uuid.UUID{uuid.New()}, nil
}

// agentHoldsProjectRole answers that the agent holds one role inside the
// project whose credential is being minted, and none on the platform: the
// situation the project half of the gate exists for (GHSA-ff88-f94w-7fqc).
type agentHoldsProjectRole struct{ noRoleAttachments }

func (agentHoldsProjectRole) ProjectAgentRoleIDs(context.Context, uuid.UUID, uuid.UUID) ([]uuid.UUID, error) {
	return []uuid.UUID{uuid.New()}, nil
}

// userKeyAuth resolves every API key to the same user account, so a request
// carrying a key is authenticated as a real user — just not through a session.
type userKeyAuth struct{ accountID uuid.UUID }

func (f userKeyAuth) Authenticate(context.Context, string) (*apikeydom.APIKey, error) {
	return &apikeydom.APIKey{ID: uuid.New(), AccountID: f.accountID, AccountKind: accountdom.KindUser, Name: "key"}, nil
}

// The four routes that mint a credential authenticating as an agent.
var agentCredentialRoutes = []string{
	"POST /api/v1/admin/agents/{agentId}/acp-bridge-token",
	"POST /api/v1/admin/agents/{agentId}/mcp-agent-key",
	"POST /api/v1/projects/{projectId}/agents/{agentId}/acp-bridge-token",
	"POST /api/v1/projects/{projectId}/agents/{agentId}/mcp-agent-key",
}

// Minting a key or bridge token is bounded by role assignment and needs a
// session: agents:write alone must not borrow the authority of an agent holding
// a role the caller cannot assign (GHSA-h3wf-x2v5-x7xf), and a leaked key must
// not mint more credentials. The upstream guard for both halves is a Playwright
// spec; this pins them on the routing itself, so a route that drops either
// middleware fails here as well.
func TestRouteCoverage_AgentCredentialMintingNeedsSessionAndRoles(t *testing.T) {
	session := issueAccessTokenForRouterTests(t)
	walk := func(deps Deps, credential string) map[string]*httptest.ResponseRecorder {
		t.Helper()
		wanted := map[string]bool{}
		for _, k := range agentCredentialRoutes {
			wanted[k] = true
		}
		got := map[string]*httptest.ResponseRecorder{}
		for _, rt := range walkGates(t, deps) {
			if !wanted[rt.key()] {
				continue
			}
			req := httptest.NewRequestWithContext(t.Context(), rt.method, concretePath(rt.pattern), strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			if credential != "" {
				req.Header.Set("Authorization", credential)
			}
			rec := httptest.NewRecorder()
			rt.handler.ServeHTTP(rec, req)
			got[rt.key()] = rec
		}
		if len(got) != len(agentCredentialRoutes) {
			t.Fatalf("only %d of the %d minting routes were walked", len(got), len(agentCredentialRoutes))
		}
		return got
	}
	assertAll := func(t *testing.T, got map[string]*httptest.ResponseRecorder, code int, needle string) {
		t.Helper()
		for _, k := range agentCredentialRoutes {
			rec := got[k]
			if rec.Code != code || !strings.Contains(rec.Body.String(), needle) {
				t.Errorf("%s: got %d %q, want %d containing %q", k, rec.Code, rec.Body.String(), code, needle)
			}
		}
	}

	// agents:write on a privileged agent, without roles:assign on its role.
	writer := coverageDeps(newTestIAM(&iamUserStore{grants: []iam.Grant{platformRole(allow([]string{"agents:write"}, "*"))}}))
	writer.RoleAttachments = agentHoldsPlatformRole{}
	assertAll(t, walk(writer, "Bearer "+session), http.StatusForbidden, "not allowed to assign")

	// The same caller over an agent holding no platform roles, which is what a
	// project-scoped agent is: the gate adds nothing, so it still mints.
	plain := coverageDeps(newTestIAM(&iamUserStore{grants: []iam.Grant{platformRole(allow([]string{"agents:write"}, "*"))}}))
	assertAll(t, walk(plain, "Bearer "+session), http.StatusNoContent, "")

	// A caller allowed to assign that role may mint.
	grantor := coverageDeps(newTestIAM(&iamUserStore{grants: []iam.Grant{platformRole(allow([]string{"agents:write", "roles:assign"}, "*"))}}))
	grantor.RoleAttachments = agentHoldsPlatformRole{}
	assertAll(t, walk(grantor, "Bearer "+session), http.StatusNoContent, "")

	// A key of a "*" holder: the IAM checks would pass, so the only thing left
	// refusing the request is the session requirement.
	key := uuid.New()
	keyed := coverageDeps(newTestIAM(&iamUserStore{grants: []iam.Grant{platformRole(allow([]string{"*"}, "*"))}}))
	keyed.APIKeyAuth = userKeyAuth{accountID: key}
	keyed.RoleAttachments = agentHoldsPlatformRole{}
	assertAll(t, walk(keyed, "ApiKey "+uuid.NewString()), http.StatusForbidden, "does not accept API key credentials")

	// The very same grants over a session get through, which is what makes the
	// line above about the credential rather than about permissions.
	assertAll(t, walk(keyed, "Bearer "+session), http.StatusNoContent, "")

	// The project half: an agent holding a role inside the project is not
	// mintable by agents:write alone, while the platform routes - which ask
	// only about platform roles, and this agent holds none - stay open.
	privileged := coverageDeps(newTestIAM(&iamUserStore{grants: []iam.Grant{platformRole(allow([]string{"agents:write"}, "*"))}}))
	privileged.RoleAttachments = agentHoldsProjectRole{}
	for k, rec := range walk(privileged, "Bearer "+session) {
		if strings.Contains(k, "/projects/") {
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not allowed to assign") {
				t.Errorf("%s: got %d %q, want 403 refusing to assign the agent's project role", k, rec.Code, rec.Body.String())
			}
			continue
		}
		if rec.Code != http.StatusNoContent {
			t.Errorf("%s: got %d %q, want 204 - a platform route does not read project roles", k, rec.Code, rec.Body.String())
		}
	}

	// A caller whose roles:assign reaches the project role may mint there too.
	projectGrantor := coverageDeps(newTestIAM(&iamUserStore{grants: []iam.Grant{platformRole(allow([]string{"agents:write", "roles:assign"}, "*"))}}))
	projectGrantor.RoleAttachments = agentHoldsProjectRole{}
	assertAll(t, walk(projectGrantor, "Bearer "+session), http.StatusNoContent, "")
}
