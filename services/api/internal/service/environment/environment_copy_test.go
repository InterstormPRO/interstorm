package environmentsvc

// The client half of the internal file-copy endpoint (see
// agent-runner's environment_handlers.go). These tests pin the wire contract the
// sites service depends on: the archive body is streamed untouched, the destination
// and backend travel as headers, and an environment that is not running is refused
// before any request is made.

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
)

// runningEnvRepo answers every lookup with a running environment.
func runningEnvRepo(envID uuid.UUID, backendRef string) *mockRepo {
	return &mockRepo{findVisibleEnvironmentInProject: func(context.Context, uuid.UUID, uuid.UUID) (*environmentdom.Environment, error) {
		return &environmentdom.Environment{
			ID: envID, Status: environmentdom.StatusRunning, BackendRef: &backendRef,
		}, nil
	}}
}

func TestCopyToEnvironmentStreamsTheArchive(t *testing.T) {
	var path, ref, dest, token, contentType string
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, ref = r.URL.Path, r.Header.Get("X-Backend-Ref")
		dest, token = r.Header.Get("X-Destination-Path"), r.Header.Get("X-Internal-Token")
		contentType = r.Header.Get("Content-Type")
		body, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{}`)
	}))
	defer srv.Close()

	envID, projectID := uuid.New(), uuid.New()
	svc := New(runningEnvRepo(envID, "container-1"), srv.URL, "internal-key")
	require.NoError(t, svc.CopyToEnvironment(context.Background(), projectID, envID, "/tmp", strings.NewReader("tar-bytes")))

	assert.Equal(t, "/internal/environments/"+envID.String()+"/files", path)
	assert.Equal(t, "container-1", ref)
	assert.Equal(t, "/tmp", dest)
	assert.Equal(t, "internal-key", token)
	assert.Equal(t, "application/x-tar", contentType)
	// The payload arrives byte for byte: a client that re-encoded it would have to
	// buffer a whole workspace archive in memory to send it.
	assert.Equal(t, "tar-bytes", string(body))
}

func TestCopyToEnvironmentRequiresARunningEnvironment(t *testing.T) {
	envID := uuid.New()
	ref := "container-1"
	var reached bool
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer srv.Close()

	for _, status := range []string{environmentdom.StatusStopped, environmentdom.StatusCreating} {
		repo := &mockRepo{findVisibleEnvironmentInProject: func(context.Context, uuid.UUID, uuid.UUID) (*environmentdom.Environment, error) {
			return &environmentdom.Environment{ID: envID, Status: status, BackendRef: &ref}, nil
		}}
		svc := New(repo, srv.URL, "internal-key")
		err := svc.CopyToEnvironment(context.Background(), uuid.New(), envID, "/tmp", strings.NewReader("x"))
		assert.ErrorIs(t, err, environmentdom.ErrEnvironmentNotRunning, "status %s", status)
	}

	// No backend_ref either: there is no container to copy into.
	noRef := &mockRepo{findVisibleEnvironmentInProject: func(context.Context, uuid.UUID, uuid.UUID) (*environmentdom.Environment, error) {
		return &environmentdom.Environment{ID: envID, Status: environmentdom.StatusRunning}, nil
	}}
	assert.ErrorIs(t, New(noRef, srv.URL, "internal-key").CopyToEnvironment(context.Background(), uuid.New(), envID, "/tmp", strings.NewReader("x")),
		environmentdom.ErrEnvironmentNotRunning)
	assert.False(t, reached, "a refused environment must not be contacted")
}

// The runner's reason has to survive the hop: "copy to environment failed" without
// the backend's own message is how a staging problem becomes an hour of guessing.
func TestCopyToEnvironmentReportsRunnerFailure(t *testing.T) {
	envID := uuid.New()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":"copy to environment failed: no such container"}`)
	}))
	defer srv.Close()

	err := New(runningEnvRepo(envID, "container-1"), srv.URL, "internal-key").
		CopyToEnvironment(context.Background(), uuid.New(), envID, "/tmp", strings.NewReader("x"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no such container")
}
