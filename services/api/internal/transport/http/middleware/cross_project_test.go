package middleware

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
)

// fakeCrossGate answers the allow-list decision, recording what it was asked.
type fakeCrossGate struct {
	err    error
	called int
	from   uuid.UUID
	to     uuid.UUID
	op     string
}

func (f *fakeCrossGate) EnsureCrossProject(_ context.Context, projectID, targetProjectID uuid.UUID, op string) error {
	f.called++
	f.from, f.to, f.op = projectID, targetProjectID, op
	return f.err
}

// withActingProject stands in for RequireConversationActor, which records the
// conversation's project before any route gate runs.
func withActingProject(origin uuid.UUID) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if origin != uuid.Nil {
				r = r.WithContext(WithConversationOrigin(r.Context(), origin))
			}
			next.ServeHTTP(w, r)
		})
	}
}

const crossPattern = "/projects/{projectId}/tasks/{taskId}"

func crossPath(projectID uuid.UUID) string {
	return "/projects/" + projectID.String() + "/tasks/" + uuid.NewString()
}

// A request that does not act on behalf of a project has nothing to bound: a
// human, a service account and a global chat are judged by their own principal,
// exactly as they were before the allow-list existed.
func TestRequireCrossProjectTasks_NoOriginPasses(t *testing.T) {
	gate := &fakeCrossGate{err: errors.New("the gate must not be asked")}
	rec := serveGate(t, crossPattern, crossPath(uuid.New()), withActingProject(uuid.Nil), RequireCrossProjectTasks(gate, "projectId"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("no origin: got %d %s, want 204", rec.Code, rec.Body.String())
	}
	if gate.called != 0 {
		t.Fatalf("allow-list asked %d times, want 0", gate.called)
	}
}

// Writing in the conversation's own project is not cross-project work: the gate
// does not spend a read on it, so an ordinary task write costs nothing new.
func TestRequireCrossProjectTasks_OwnProjectPasses(t *testing.T) {
	projectID := uuid.New()
	gate := &fakeCrossGate{err: errors.New("the gate must not be asked")}
	rec := serveGate(t, crossPattern, crossPath(projectID), withActingProject(projectID), RequireCrossProjectTasks(gate, "projectId"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("own project: got %d %s, want 204", rec.Code, rec.Body.String())
	}
	if gate.called != 0 {
		t.Fatalf("allow-list asked %d times, want 0", gate.called)
	}
}

// The question the gate asks is about the pair and the operation: from the
// project the conversation lives in, to the one the URL addresses, for tasks.
func TestRequireCrossProjectTasks_AskedAboutThePair(t *testing.T) {
	origin, target := uuid.New(), uuid.New()
	gate := &fakeCrossGate{}
	rec := serveGate(t, crossPattern, crossPath(target), withActingProject(origin), RequireCrossProjectTasks(gate, "projectId"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("granted: got %d %s, want 204", rec.Code, rec.Body.String())
	}
	if gate.called != 1 || gate.from != origin || gate.to != target {
		t.Fatalf("asked %d times for %s->%s, want once for %s->%s", gate.called, gate.from, gate.to, origin, target)
	}
	if gate.op != projectdom.CrossOpTasks {
		t.Fatalf("op = %q, want %q", gate.op, projectdom.CrossOpTasks)
	}
}

// A grant the super admin never made is a 403 of its own, so the panel that
// explains why a lead did not arrive can name the allow-list rather than guess.
func TestRequireCrossProjectTasks_UngrantedRefuses(t *testing.T) {
	origin, target := uuid.New(), uuid.New()
	rec := serveGate(t, crossPattern, crossPath(target),
		withActingProject(origin), RequireCrossProjectTasks(&fakeCrossGate{err: projectdom.ErrCrossProjectNotAllowed}, "projectId"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("ungranted: got %d %s, want 403", rec.Code, rec.Body.String())
	}
	if got := errorCode(t, rec); got != string(apierr.CodeCrossProjectAccessDenied) {
		t.Fatalf("error_code = %q, want %q", got, apierr.CodeCrossProjectAccessDenied)
	}
}

// A gate that cannot answer is not a gate that says yes.
func TestRequireCrossProjectTasks_LookupFailureRefuses(t *testing.T) {
	rec := serveGate(t, crossPattern, crossPath(uuid.New()),
		withActingProject(uuid.New()), RequireCrossProjectTasks(&fakeCrossGate{err: errors.New("db down")}, "projectId"))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("lookup error: got %d %s, want 500", rec.Code, rec.Body.String())
	}
}

// An unwired gate still refuses once a decision is due, but it cannot refuse a
// write it has no reason to judge — the project the conversation lives in always
// keeps its own task board reachable.
func TestRequireCrossProjectTasks_UnwiredGate(t *testing.T) {
	origin := uuid.New()
	rec := serveGate(t, crossPattern, crossPath(uuid.New()),
		withActingProject(origin), RequireCrossProjectTasks(nil, "projectId"))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("unwired cross-project write: got %d %s, want 500", rec.Code, rec.Body.String())
	}

	rec = serveGate(t, crossPattern, crossPath(origin),
		withActingProject(origin), RequireCrossProjectTasks(nil, "projectId"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("unwired own-project write: got %d %s, want 204", rec.Code, rec.Body.String())
	}
}

// The project id is read from the URL, and a malformed one is the caller's 400
// rather than a decision about uuid.Nil.
func TestRequireCrossProjectTasks_BadProjectID(t *testing.T) {
	rec := serveGate(t, crossPattern, "/projects/not-a-uuid/tasks/"+uuid.NewString(),
		withActingProject(uuid.New()), RequireCrossProjectTasks(&fakeCrossGate{}, "projectId"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad project id: got %d %s, want 400", rec.Code, rec.Body.String())
	}
}
