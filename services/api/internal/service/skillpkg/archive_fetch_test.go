package skillpkg

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	skillpkgdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/skillpkg"
)

// TestMirrorFetcherRewritesOntoMirror checks the one thing the mirror has to
// get right: the archive URL an import would have requested from GitHub
// arrives at the mirror with the host kept as the first path segment, so a
// stand can serve the same tree it would have got from github.com.
func TestMirrorFetcherRewritesOntoMirror(t *testing.T) {
	var gotPath, gotAccept string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAccept = r.Header.Get("Accept")
		_, _ = w.Write([]byte("archive-bytes"))
	}))
	defer srv.Close()

	body, err := NewMirrorFetcher(srv.URL+"/").Fetch(context.Background(),
		"https://github.com/InterstormPRO/skills/archive/v1.2.0.tar.gz")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if string(body) != "archive-bytes" {
		t.Fatalf("body = %q, want the mirror's bytes", body)
	}
	want := "/github.com/InterstormPRO/skills/archive/v1.2.0.tar.gz"
	if gotPath != want {
		t.Fatalf("mirror path = %q, want %q", gotPath, want)
	}
	if gotAccept == "" {
		t.Fatal("the request carried no Accept header")
	}
}

// TestMirrorFetcherMapsMissingArchive keeps a mirror's 404 meaning what a Git
// host's 404 means, so the UI says "repository or ref not found" either way.
func TestMirrorFetcherMapsMissingArchive(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	_, err := NewMirrorFetcher(srv.URL).Fetch(context.Background(),
		"https://github.com/InterstormPRO/skills/archive/v9.tar.gz")
	if !errors.Is(err, skillpkgdom.ErrFetchFailed) {
		t.Fatalf("err = %v, want ErrFetchFailed", err)
	}
}

// TestMirrorFetcherRejectsRelativeBase catches a mistyped
// SKILL_IMPORT_ARCHIVE_MIRROR at the point of use instead of turning every
// import into an opaque request error.
func TestMirrorFetcherRejectsRelativeBase(t *testing.T) {
	_, err := NewMirrorFetcher("mock-git:8080").Fetch(context.Background(),
		"https://github.com/InterstormPRO/skills/archive/v1.tar.gz")
	if !errors.Is(err, skillpkgdom.ErrUnsupportedSource) {
		t.Fatalf("err = %v, want ErrUnsupportedSource", err)
	}
}
