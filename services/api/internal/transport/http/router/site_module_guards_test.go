package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/platform/authz/iam"
	jwttoken "github.com/InterstormPRO/interstorm/services/api/internal/platform/token"
	httpmw "github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
)

// stubSiteModules is the projects.sites_enabled lookup the sites gates read.
type stubSiteModules struct {
	enabled bool
	calls   int
}

func (s *stubSiteModules) SitesEnabled(context.Context, uuid.UUID) (bool, error) {
	s.calls++
	return s.enabled, nil
}

// siteModuleOn is the stub the route walks use: those tests assert the IAM half
// of the chain, so they need a project whose module is switched on.
type siteModuleOn struct{}

func (siteModuleOn) SitesEnabled(context.Context, uuid.UUID) (bool, error) { return true, nil }

const siteGatePattern = "/projects/{projectId}/sites/{siteId}"

// serveSiteGate runs one GET through OptionalAuthn and a gate built from deps,
// as an authenticated caller or anonymously.
func serveSiteGate(t *testing.T, deps Deps, build func(g guards) func(http.Handler) http.Handler, path string, authenticated bool) *httptest.ResponseRecorder {
	t.Helper()
	g := newGuards(deps)
	r := chi.NewRouter()
	r.With(httpmw.OptionalAuthn(jwttoken.New("test-secret", 15*time.Minute, 24*time.Hour)), build(g)).
		Get(siteGatePattern, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
	if authenticated {
		req.Header.Set("Authorization", "Bearer "+issueAccessTokenForRouterTests(t))
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func siteGatePath(projectID, siteID uuid.UUID) string {
	return "/projects/" + projectID.String() + "/sites/" + siteID.String()
}

// The sites module gate is the second half of one declared gate: IAM decides
// first, so a caller without sites:read gets the ordinary 403 FORBIDDEN whether
// the module is on or off, and only a caller who is allowed to use the section
// ever learns that it is closed. A super admin's "*" holder is exactly that
// caller, which is also what the settings panel flips.
func TestGuardsIAM_SitesModuleGateAfterActions(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()
	allowed := &iamUserStore{grants: []iam.Grant{platformRole(allow([]string{"*"}, "*"))}}
	nobody := &iamUserStore{}

	gates := []struct {
		name  string
		build func(g guards) func(http.Handler) http.Handler
	}{
		{"Sites", func(g guards) func(http.Handler) http.Handler { return g.Sites(iam.ActionSitesRead) }},
		{"SiteEntity", func(g guards) func(http.Handler) http.Handler { return g.SiteEntity(iam.ActionSitesRead) }},
	}
	for _, gate := range gates {
		for _, tc := range []struct {
			name        string
			enabled     bool
			store       *iamUserStore
			want        int
			wantErrCode string
		}{
			{name: "off for an allowed caller", enabled: false, store: allowed, want: http.StatusForbidden, wantErrCode: "SITE_MODULE_DISABLED"},
			{name: "on for an allowed caller", enabled: true, store: allowed, want: http.StatusNoContent},
			{name: "off with no grants", enabled: false, store: nobody, want: http.StatusForbidden, wantErrCode: "FORBIDDEN"},
			{name: "on with no grants", enabled: true, store: nobody, want: http.StatusForbidden, wantErrCode: "FORBIDDEN"},
		} {
			t.Run(gate.name+"/"+tc.name, func(t *testing.T) {
				mod := &stubSiteModules{enabled: tc.enabled}
				deps := Deps{IAM: newTestIAM(tc.store), SiteModules: mod}
				rec := serveSiteGate(t, deps, gate.build, siteGatePath(projectID, siteID), true)
				if rec.Code != tc.want {
					t.Fatalf("got %d %q, want %d", rec.Code, rec.Body.String(), tc.want)
				}
				if tc.wantErrCode != "" && errorCodeOf(rec) != tc.wantErrCode {
					t.Fatalf("error_code = %q, want %q", errorCodeOf(rec), tc.wantErrCode)
				}
				// A refused caller never reaches the project row: the flag is read
				// only for someone whose actions already passed.
				wantReads := 1
				if tc.store == nobody {
					wantReads = 0
				}
				if mod.calls != wantReads {
					t.Fatalf("flag read %d times, want %d", mod.calls, wantReads)
				}

				// Authentication runs before both halves, so an anonymous
				// caller adds nothing to that count.
				if rec := serveSiteGate(t, deps, gate.build, siteGatePath(projectID, siteID), false); rec.Code != http.StatusUnauthorized {
					t.Fatalf("anonymous: got %d, want 401", rec.Code)
				}
				if mod.calls != wantReads {
					t.Fatalf("anonymous caller read the flag: %d reads, want %d", mod.calls, wantReads)
				}
			})
		}
	}
}

// An unwired flag is a misconfiguration, and the safe reading of "we cannot tell
// whether the module is on" is "it is not open": the route refuses rather than
// quietly losing its gate.
func TestGuardsIAM_SitesModuleGateUnwired(t *testing.T) {
	rec := serveSiteGate(t, Deps{IAM: newTestIAM(allowedStarStore())},
		func(g guards) func(http.Handler) http.Handler { return g.SiteEntity(iam.ActionSitesRead) },
		siteGatePath(uuid.New(), uuid.New()), true)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("unwired: got %d %s, want 500", rec.Code, rec.Body.String())
	}
}

func allowedStarStore() *iamUserStore {
	return &iamUserStore{grants: []iam.Grant{platformRole(allow([]string{"*"}, "*"))}}
}

// TestSitesRoutesAllCarryTheModuleGate is the regression net for the placement:
// every project route of the module declares the flag, so a route added tomorrow
// with require.Project/ProjectEntity instead of require.Sites/SiteEntity fails
// here rather than staying open after a super admin switches the section off.
func TestSitesRoutesAllCarryTheModuleGate(t *testing.T) {
	deps := coverageDeps(newTestIAM(allowedStarStore()))
	deps.SiteModules = &stubSiteModules{enabled: false}
	routes, ok := New(deps).(chi.Routes)
	if !ok {
		t.Fatal("router is not chi.Routes")
	}
	token := issueAccessTokenForRouterTests(t)

	var walked, open []string
	err := chi.Walk(routes, func(method, pattern string, _ http.Handler, mws ...func(http.Handler) http.Handler) error {
		if !strings.HasPrefix(pattern, "/api/v1/projects/{projectId}/sites") &&
			!strings.HasPrefix(pattern, "/api/v1/projects/{projectId}/publish-targets") {
			return nil
		}
		switch method {
		case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			return nil
		}
		walked = append(walked, method+" "+pattern)
		mini := chi.NewRouter()
		mini.With(mws...).MethodFunc(method, pattern, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
		req := httptest.NewRequestWithContext(t.Context(), method, concretePath(pattern), nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		mini.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden || errorCodeOf(rec) != "SITE_MODULE_DISABLED" {
			open = append(open, method+" "+pattern)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk router: %v", err)
	}
	if len(walked) < 60 {
		t.Fatalf("only %d module routes were walked; the walk is not seeing them all", len(walked))
	}
	if len(open) > 0 {
		sort.Strings(open)
		t.Errorf("%d of %d sites module routes stayed open with the flag off: %v", len(open), len(walked), strings.Join(open, ", "))
	}
}
