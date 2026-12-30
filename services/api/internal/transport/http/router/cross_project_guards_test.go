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

	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/authz/iam"
	jwttoken "github.com/InterstormPRO/interstorm/services/api/internal/platform/token"
	httpmw "github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
)

// stubCrossGate is the project_cross_access lookup the cross-project gate reads.
type stubCrossGate struct {
	allowed bool
	err     error
	calls   int
	from    uuid.UUID
	to      uuid.UUID
	op      string
}

func (s *stubCrossGate) EnsureCrossProject(_ context.Context, projectID, targetProjectID uuid.UUID, op string) error {
	s.calls++
	s.from, s.to, s.op = projectID, targetProjectID, op
	if s.err != nil {
		return s.err
	}
	if !s.allowed {
		return projectdom.ErrCrossProjectNotAllowed
	}
	return nil
}

// withActingProject stands in for RequireConversationActor, which the project
// mount runs before any route gate and which records the conversation's project.
func withActingProject(origin uuid.UUID) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if origin != uuid.Nil {
				r = r.WithContext(httpmw.WithConversationOrigin(r.Context(), origin))
			}
			next.ServeHTTP(w, r)
		})
	}
}

const (
	crossGatePattern = "/projects/{projectId}/tasks/{taskId}"
	crossGateBody    = `{"title":"x"}`
)

// serveCrossGate runs one PATCH through authentication, the route's action gate
// and the cross-project gate, as an agent acting for `origin`.
func serveCrossGate(t *testing.T, deps Deps, origin uuid.UUID, path string) *httptest.ResponseRecorder {
	t.Helper()
	g := newGuards(deps)
	r := chi.NewRouter()
	r.With(httpmw.OptionalAuthn(jwttoken.New("test-secret", 15*time.Minute, 24*time.Hour)),
		withActingProject(origin),
		g.Project(iam.ActionTasksWrite),
		g.CrossProjectTasks()).
		Patch(crossGatePattern, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPatch, path, strings.NewReader(crossGateBody))
	req.Header.Set("Authorization", "Bearer "+issueAccessTokenForRouterTests(t))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func crossGatePath(projectID uuid.UUID) string {
	return "/projects/" + projectID.String() + "/tasks/" + uuid.NewString()
}

// The allow-list is the second half of one declared gate: IAM decides first, so a
// caller who may not write tasks in the project gets the ordinary 403 FORBIDDEN
// whether or not the acting project is granted, and never learns about the list.
func TestGuardsIAM_CrossProjectGateAfterActions(t *testing.T) {
	home, target := uuid.New(), uuid.New()
	allowed := &iamUserStore{grants: []iam.Grant{platformRole(allow([]string{"*"}, "*"))}}
	nobody := &iamUserStore{}

	for _, tc := range []struct {
		name        string
		origin      uuid.UUID
		path        uuid.UUID
		store       *iamUserStore
		granted     bool
		want        int
		wantErrCode string
		wantReads   int
	}{
		{name: "own project", origin: home, path: home, store: allowed, want: http.StatusNoContent, wantReads: 0},
		{name: "granted target", origin: home, path: target, store: allowed, granted: true, want: http.StatusNoContent, wantReads: 1},
		{name: "ungranted target", origin: home, path: target, store: allowed, want: http.StatusForbidden, wantErrCode: "CROSS_PROJECT_ACCESS_DENIED", wantReads: 1},
		// No rights in the target project: the list is never consulted, so a
		// refused caller cannot use the route to probe which pairs are granted.
		{name: "no IAM rights", origin: home, path: target, store: nobody, want: http.StatusForbidden, wantErrCode: "FORBIDDEN", wantReads: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gate := &stubCrossGate{allowed: tc.granted}
			rec := serveCrossGate(t, Deps{IAM: newTestIAM(tc.store), CrossAccess: gate}, tc.origin, crossGatePath(tc.path))
			if rec.Code != tc.want {
				t.Fatalf("got %d %q, want %d", rec.Code, rec.Body.String(), tc.want)
			}
			if tc.wantErrCode != "" && errorCodeOf(rec) != tc.wantErrCode {
				t.Fatalf("error_code = %q, want %q", errorCodeOf(rec), tc.wantErrCode)
			}
			if gate.calls != tc.wantReads {
				t.Fatalf("allow-list read %d times, want %d", gate.calls, tc.wantReads)
			}
			if gate.calls == 1 && (gate.from != tc.origin || gate.to != tc.path || gate.op != projectdom.CrossOpTasks) {
				t.Fatalf("asked about %s->%s op %q, want %s->%s op %q",
					gate.from, gate.to, gate.op, tc.origin, tc.path, projectdom.CrossOpTasks)
			}
		})
	}
}

// A request that acts for no project at all — a human at the keyboard, a service
// account, a global chat — is not cross-project work, so an unwired allow-list
// costs it nothing.
func TestGuardsIAM_CrossProjectGateSkippedWithoutOrigin(t *testing.T) {
	rec := serveCrossGate(t, Deps{IAM: newTestIAM(&iamUserStore{grants: []iam.Grant{platformRole(allow([]string{"*"}, "*"))}})},
		uuid.Nil, crossGatePath(uuid.New()))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("no origin: got %d %s, want 204", rec.Code, rec.Body.String())
	}
}

// An unwired list is a misconfiguration, and the safe reading of "we cannot tell
// whether this pair is granted" is "it is not": the route refuses rather than
// quietly losing its second barrier.
func TestGuardsIAM_CrossProjectGateUnwired(t *testing.T) {
	rec := serveCrossGate(t, Deps{IAM: newTestIAM(allowedStarStore())}, uuid.New(), crossGatePath(uuid.New()))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("unwired: got %d %s, want 500", rec.Code, rec.Body.String())
	}
}

// meetingAttachRoute is gated like any other task write, but the meetings surface
// is registered only when Deps.Meeting is wired, which coverageDeps does not do.
const meetingAttachRoute = "POST /api/v1/projects/{projectId}/meetings/{meetingId}/attach-to-task"

// crossProjectRoutes is every route that writes a task, and so carries the second
// barrier: the task board itself, the ordering routes that move tasks, and the
// three surfaces that turn something else — a mail request, an annotation, an
// artifact of a dialog — into or onto a task. A route that starts writing tasks
// without listing itself here fails the walk below, and so does one that drops the
// gate; the sites module gate is pinned the same way.
var crossProjectRoutes = map[string]bool{
	"POST /api/v1/projects/{projectId}/tasks/":                       true,
	"PATCH /api/v1/projects/{projectId}/tasks/{taskId}":              true,
	"DELETE /api/v1/projects/{projectId}/tasks/{taskId}":             true,
	"POST /api/v1/projects/{projectId}/tasks/{taskId}/write-with-ai": true,

	"POST /api/v1/projects/{projectId}/tasks/{taskId}/activities/comments":               true,
	"PATCH /api/v1/projects/{projectId}/tasks/{taskId}/activities/comments/{commentId}":  true,
	"DELETE /api/v1/projects/{projectId}/tasks/{taskId}/activities/comments/{commentId}": true,

	"POST /api/v1/projects/{projectId}/tasks/{taskId}/links/":           true,
	"DELETE /api/v1/projects/{projectId}/tasks/{taskId}/links/{linkId}": true,

	"POST /api/v1/projects/{projectId}/tasks/{taskId}/attachments/initiate-upload":  true,
	"POST /api/v1/projects/{projectId}/tasks/{taskId}/attachments/complete-upload":  true,
	"DELETE /api/v1/projects/{projectId}/tasks/{taskId}/attachments/{attachmentId}": true,

	"POST /api/v1/projects/{projectId}/tasks/{taskId}/git/change-requests":            true,
	"DELETE /api/v1/projects/{projectId}/tasks/{taskId}/git/change-requests/{number}": true,
	"POST /api/v1/projects/{projectId}/tasks/{taskId}/git/branches":                   true,
	"POST /api/v1/projects/{projectId}/tasks/{taskId}/git/branches/new":               true,
	"DELETE /api/v1/projects/{projectId}/tasks/{taskId}/git/branches":                 true,

	"PUT /api/v1/projects/{projectId}/views/{viewId}/task-positions":          true,
	"PUT /api/v1/projects/{projectId}/views/{viewId}/task-positions/{taskId}": true,

	"POST /api/v1/projects/{projectId}/mail/threads/{threadId}/task":                                                                      true,
	"POST /api/v1/projects/{projectId}/environments/{environmentId}/port-forwards/{portForwardId}/annotations/{annotationId}/create-task": true,
	"POST /api/v1/projects/{projectId}/conversations/{conversationId}/attachments/{attachmentId}/attach-to-task":                          true,

	meetingAttachRoute: true,
}

// TestTaskWriteRoutesAllCarryTheCrossProjectGate is the placement net. The gate
// belongs on writes only: a grant says work may be sent to another project, not
// that everything there may be read, so a walked route answering GET with the
// gate is a mistake of its own.
func TestTaskWriteRoutesAllCarryTheCrossProjectGate(t *testing.T) {
	routes := map[string]routeGates{}
	gated := map[string]bool{}
	for _, rt := range walkGates(t, coverageDeps(newTestIAM(allowedStarStore()))) {
		routes[rt.key()] = rt
		for _, g := range rt.gates {
			if g.resource == resCrossProject {
				gated[rt.key()] = true
				if rt.method == http.MethodGet {
					t.Errorf("%s is a read but carries the cross-project write gate", rt.key())
				}
			}
		}
	}

	var missing, extra []string
	for key := range crossProjectRoutes {
		rt, ok := routes[key]
		if !ok {
			if key != meetingAttachRoute {
				t.Errorf("%q is not a registered route", key)
			}
			continue
		}
		if !gated[rt.key()] {
			missing = append(missing, key)
		}
	}
	for key := range gated {
		if !crossProjectRoutes[key] {
			extra = append(extra, key)
		}
	}
	if len(routes) < 200 {
		t.Fatalf("only %d routes were walked; the walk is not seeing the whole API", len(routes))
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 {
		t.Errorf("%d task-write routes lost the cross-project gate: %v", len(missing), strings.Join(missing, ", "))
	}
	if len(extra) > 0 {
		t.Errorf("%d routes carry the cross-project gate but are not in crossProjectRoutes: %v", len(extra), strings.Join(extra, ", "))
	}
}
