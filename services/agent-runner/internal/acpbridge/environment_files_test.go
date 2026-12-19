package acpbridge

// The internal file-copy endpoint (POST /internal/environments/{id}/files) is how a
// payload larger than one exec argument reaches a container: the tar body is handed
// straight to the sandbox backend's own CopyToEnvironment. These tests cover the two
// things that make that safe to expose at all — the destination path guard and the
// body ceiling — plus the delivery itself.

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/sandbox"
)

const copyTestToken = "internal-token"

// copyBackend records what the endpoint hands to the sandbox. Everything else about
// it is unreachable from this endpoint, so it stays nil-embedded.
type copyBackend struct {
	sandbox.FullBackend
	mu     sync.Mutex
	ref    string
	dest   string
	names  []string
	bodies map[string][]byte
	err    error
}

func (c *copyBackend) CopyToEnvironment(_ context.Context, backendRef, destPath string, tarContent io.Reader) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ref, c.dest = backendRef, destPath
	if c.err != nil {
		return c.err
	}
	tr := tar.NewReader(tarContent)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			return err
		}
		c.names = append(c.names, hdr.Name)
		c.bodies[hdr.Name] = body
	}
}

// delivered reports what reached the backend, with the lock held.
func (c *copyBackend) delivered() (string, string, []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	names := append([]string(nil), c.names...)
	sort.Strings(names)
	return c.ref, c.dest, names
}

func newCopyTestServer(backend *copyBackend) http.Handler {
	return (&Server{
		Log:           slog.New(slog.NewTextHandler(io.Discard, nil)),
		InternalToken: copyTestToken,
		SandboxMgr:    backend,
	}).Routes()
}

// tarArchive packs name→body into the request body the endpoint expects.
func tarArchive(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, name := range names {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(files[name]))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(files[name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func copyRequest(t *testing.T, archive []byte, ref, dest, token string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/internal/environments/"+uuid.New().String()+"/files", bytes.NewReader(archive))
	req.Header.Set("X-Internal-Token", token)
	if ref != "" {
		req.Header.Set("X-Backend-Ref", ref)
	}
	if dest != "" {
		req.Header.Set("X-Destination-Path", dest)
	}
	return req
}

func TestCopyEnvironmentFilesDeliversTheArchive(t *testing.T) {
	backend := &copyBackend{bodies: map[string][]byte{}}
	archive := tarArchive(t, map[string][]byte{
		"paca-image-upload.b64": []byte("YWJj"),
		"body.md":               []byte("# About"),
	})
	rec := httptest.NewRecorder()
	newCopyTestServer(backend).ServeHTTP(rec, copyRequest(t, archive, "container-1", "/tmp", copyTestToken))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
	}
	ref, dest, names := backend.delivered()
	if ref != "container-1" || dest != "/tmp" {
		t.Fatalf("backend received ref %q, dest %q", ref, dest)
	}
	if len(names) != 2 || names[0] != "body.md" || names[1] != "paca-image-upload.b64" {
		t.Fatalf("members = %v", names)
	}
	backend.mu.Lock()
	got := string(backend.bodies["body.md"])
	backend.mu.Unlock()
	if got != "# About" {
		t.Fatalf("member body = %q", got)
	}
}

// TestCopyEnvironmentFilesRefusesUnsafeDestinations: the endpoint exists so a caller
// can write files into a container, so the only thing standing between it and an
// arbitrary write target is this guard. A ".." segment is refused even though
// path.Clean would happily rewrite it — silently landing the payload somewhere else
// is worse than an error.
func TestCopyEnvironmentFilesRefusesUnsafeDestinations(t *testing.T) {
	archive := tarArchive(t, map[string][]byte{"a.txt": []byte("x")})
	for _, tc := range []struct {
		name string
		dest string
	}{
		{"parent escape", "/tmp/../etc/ssh"},
		{"relative", "tmp/staging"},
		{"empty", ""},
		{"filesystem root", "/"},
		{"cleaned to root", "/tmp/.."},
	} {
		backend := &copyBackend{bodies: map[string][]byte{}}
		rec := httptest.NewRecorder()
		newCopyTestServer(backend).ServeHTTP(rec, copyRequest(t, archive, "container-1", tc.dest, copyTestToken))

		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400 (%s)", tc.name, rec.Code, rec.Body)
		}
		if _, _, names := backend.delivered(); len(names) != 0 {
			t.Errorf("%s: the backend was still written to: %v", tc.name, names)
		}
	}
}

func TestCopyEnvironmentFilesRequiresBackendRef(t *testing.T) {
	backend := &copyBackend{bodies: map[string][]byte{}}
	rec := httptest.NewRecorder()
	newCopyTestServer(backend).ServeHTTP(rec, copyRequest(t, tarArchive(t, nil), "", "/tmp", copyTestToken))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (%s)", rec.Code, rec.Body)
	}
}

// Without the internal token the endpoint is unreachable — the same check every
// other route in this file uses, and the reason it can write into containers at all.
func TestCopyEnvironmentFilesRequiresInternalToken(t *testing.T) {
	for _, token := range []string{"", "wrong"} {
		backend := &copyBackend{bodies: map[string][]byte{}}
		req := copyRequest(t, tarArchive(t, map[string][]byte{"a.txt": []byte("x")}), "container-1", "/tmp", token)
		req.Header.Del("X-Internal-Token")
		if token != "" {
			req.Header.Set("X-Internal-Token", token)
		}
		rec := httptest.NewRecorder()
		newCopyTestServer(backend).ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("token %q: status = %d, want 401", token, rec.Code)
		}
	}
}

// TestCopyEnvironmentFilesRefusesOversizedPayload: the declared size is checked
// before a single byte is read, so an oversized upload costs a response instead of
// whatever disk the container has.
func TestCopyEnvironmentFilesRefusesOversizedPayload(t *testing.T) {
	backend := &copyBackend{bodies: map[string][]byte{}}
	req := copyRequest(t, nil, "container-1", "/tmp", copyTestToken)
	req.Body = io.NopCloser(bytes.NewReader(nil))
	req.ContentLength = environmentCopyMaxBytes + 1
	rec := httptest.NewRecorder()
	newCopyTestServer(backend).ServeHTTP(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 (%s)", rec.Code, rec.Body)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("error body = %s", rec.Body)
	}
	if body["error"] == "" {
		t.Fatalf("413 must say why: %s", rec.Body)
	}
	if _, _, names := backend.delivered(); len(names) != 0 {
		t.Fatalf("an oversized payload still reached the backend: %v", names)
	}
}

// A backend that refuses the write is a 5xx carrying its reason — the caller's
// archive is not there, and "copy failed" without the reason is what made the old
// chunked path impossible to diagnose.
func TestCopyEnvironmentFilesReportsBackendFailure(t *testing.T) {
	backend := &copyBackend{bodies: map[string][]byte{}, err: errors.New("no such container")}
	rec := httptest.NewRecorder()
	newCopyTestServer(backend).ServeHTTP(rec, copyRequest(t, tarArchive(t, map[string][]byte{"a.txt": []byte("x")}), "container-1", "/tmp", copyTestToken))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (%s)", rec.Code, rec.Body)
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte("no such container")) {
		t.Fatalf("the backend's reason was dropped: %s", rec.Body)
	}
}

// TestSafeCopyDestinationNormalizes: a path that is safe but untidy is accepted in
// its resolved form, so the backend gets one canonical directory.
func TestSafeCopyDestinationNormalizes(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"/tmp", "/tmp"},
		{"/tmp/", "/tmp"},
		{"/tmp//staging", "/tmp/staging"},
		{"/home/interstorm/workspaces/site", "/home/interstorm/workspaces/site"},
	} {
		got, err := safeCopyDestination(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("safeCopyDestination(%q) = %q, %v; want %q, nil", tc.in, got, err, tc.want)
		}
	}
}
