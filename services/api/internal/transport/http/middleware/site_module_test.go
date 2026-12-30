package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
)

// fakeSiteModules answers the sites module flag for one project, recording the
// id it was asked about and whether it was asked at all.
type fakeSiteModules struct {
	enabled bool
	err     error
	called  int
	gotID   uuid.UUID
}

func (f *fakeSiteModules) SitesEnabled(_ context.Context, projectID uuid.UUID) (bool, error) {
	f.called++
	f.gotID = projectID
	return f.enabled, f.err
}

const sitePattern = "/projects/{projectId}/sites/{siteId}"

func sitePath(projectID, siteID uuid.UUID) string {
	return "/projects/" + projectID.String() + "/sites/" + siteID.String()
}

func siteModuleErrorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var env struct {
		ErrorCode string `json:"error_code"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	return env.ErrorCode
}

// The flag is the whole story for a caller who already passed the action gate:
// off refuses with its own error code, on lets the handler answer.
func TestRequireSiteModule_FlagDecides(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()

	lookup := &fakeSiteModules{enabled: false}
	rec := serveGate(t, sitePattern, sitePath(projectID, siteID), RequireSiteModule(lookup, "projectId"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("module off: got %d, want 403", rec.Code)
	}
	if got := siteModuleErrorCode(t, rec); got != string(apierr.CodeSiteModuleDisabled) {
		t.Fatalf("module off: error_code = %q, want %q", got, apierr.CodeSiteModuleDisabled)
	}
	if lookup.called != 1 || lookup.gotID != projectID {
		t.Fatalf("module off: asked %d times for %s, want once for %s", lookup.called, lookup.gotID, projectID)
	}

	lookup = &fakeSiteModules{enabled: true}
	rec = serveGate(t, sitePattern, sitePath(projectID, siteID), RequireSiteModule(lookup, "projectId"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("module on: got %d %s, want 204", rec.Code, rec.Body.String())
	}
}

// A lookup failure means the flag is unknown, and an unknown flag is not "on":
// the request is refused with the lookup's own error rather than reaching the
// handler (a sites write must not run on a guess).
func TestRequireSiteModule_LookupFailureRefuses(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()
	rec := serveGate(t, sitePattern, sitePath(projectID, siteID),
		RequireSiteModule(&fakeSiteModules{err: errors.New("db down")}, "projectId"))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("lookup error: got %d %s, want 500", rec.Code, rec.Body.String())
	}
}

// Without a wired lookup the gate would silently stop gating anything, so it
// refuses instead (see RequireSiteModule's doc comment).
func TestRequireSiteModule_UnwiredRefuses(t *testing.T) {
	rec := serveGate(t, sitePattern, sitePath(uuid.New(), uuid.New()), RequireSiteModule(nil, "projectId"))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("unwired: got %d %s, want 500", rec.Code, rec.Body.String())
	}
}

// The project id comes from the URL, and a route never matches a malformed one
// by accident: the answer is the caller's 400, not a lookup for uuid.Nil.
func TestRequireSiteModule_BadProjectID(t *testing.T) {
	rec := serveGate(t, sitePattern, "/projects/not-a-uuid/sites/"+uuid.NewString(),
		RequireSiteModule(&fakeSiteModules{enabled: true}, "projectId"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad project id: got %d %s, want 400", rec.Code, rec.Body.String())
	}
}

// The gate reads the project parameter only: the site id in the same URL is the
// action gate's business, so a nonsense site id must not change this answer.
func TestRequireSiteModule_IgnoresSiteID(t *testing.T) {
	rec := serveGate(t, sitePattern, sitePath(uuid.New(), uuid.New()),
		RequireSiteModule(&fakeSiteModules{enabled: true}, "projectId"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("want 204, got %d", rec.Code)
	}
	rec = serveGate(t, sitePattern, "/projects/"+uuid.NewString()+"/sites/not-a-uuid",
		RequireSiteModule(&fakeSiteModules{enabled: true}, "projectId"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("site id is not this gate's concern: got %d, want 204", rec.Code)
	}
}
