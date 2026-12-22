package router

import (
	"net/http"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

// routeHandlerName reports which function a walked route actually ends in.
// chi registers plain funcs, so a bound method value shows up as
// "(*AgentHandler).ListChattableAgents-fm".
func routeHandlerName(h http.Handler) string {
	rv := reflect.ValueOf(h)
	if rv.Kind() != reflect.Func {
		return rv.Type().String()
	}
	return runtime.FuncForPC(rv.Pointer()).Name()
}

// TestGlobalAgentListingRoutesAreSplit pins the GHSA-98xv-pw56-x8xj fix where
// it can regress silently: the mount itself. GET /agents is open to every
// signed-in caller and must serve the reduced chattable view, while the agent
// configuration stays behind the agents:read admin listing. The handler unit
// test covers what the chattable view returns, not which route reaches it.
func TestGlobalAgentListingRoutesAreSplit(t *testing.T) {
	routes, ok := New(coverageDeps(newTestIAM(&iamUserStore{}))).(chi.Routes)
	if !ok {
		t.Fatal("router is not chi.Routes")
	}
	seen := map[string]string{}
	if err := chi.Walk(routes, func(method, pattern string, h http.Handler, _ ...func(http.Handler) http.Handler) error {
		seen[method+" "+pattern] = routeHandlerName(h)
		return nil
	}); err != nil {
		t.Fatalf("walk router: %v", err)
	}

	for _, want := range []struct{ route, handler string }{
		{"GET /api/v1/agents/", "ListChattableAgents"},
		{"GET /api/v1/admin/agents", "ListGlobalAgents"},
	} {
		got, mounted := seen[want.route]
		if !mounted {
			t.Errorf("%s is not mounted; the global agent surface moved", want.route)
			continue
		}
		if !strings.Contains(got, want.handler) {
			t.Errorf("%s serves %s, want a handler named %s", want.route, got, want.handler)
		}
	}
}
