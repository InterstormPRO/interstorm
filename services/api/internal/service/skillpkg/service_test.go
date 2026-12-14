package skillpkg

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	skillpkgdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/skillpkg"
)

// fakeRepo is an in-memory catalog. It keeps one package, which is all these
// tests need, and records writes so a refresh that should not write can be
// caught.
type fakeRepo struct {
	pkg          *skillpkgdom.Package
	files        []skillpkgdom.File
	upserts      int
	deleted      bool
	lastUpserted *skillpkgdom.Package
	lastFiles    []skillpkgdom.File
}

func (r *fakeRepo) List(context.Context) ([]*skillpkgdom.Package, error) {
	return []*skillpkgdom.Package{r.pkg}, nil
}

func (r *fakeRepo) FindByID(_ context.Context, id uuid.UUID) (*skillpkgdom.Package, error) {
	if id != r.pkg.ID {
		return nil, skillpkgdom.ErrNotFound
	}
	out := *r.pkg
	out.Files = make([]skillpkgdom.FileInfo, 0, len(r.files))
	for _, f := range r.files {
		out.Files = append(out.Files, skillpkgdom.FileInfo{Path: f.Path, Size: len(f.Content), Mode: f.Mode})
		if f.Path == skillpkgdom.ManifestPath {
			out.Manifest = f.Content
		}
	}
	return &out, nil
}

func (r *fakeRepo) FindFiles(_ context.Context, id uuid.UUID) ([]skillpkgdom.File, error) {
	if id != r.pkg.ID {
		return nil, skillpkgdom.ErrNotFound
	}
	return r.files, nil
}

func (r *fakeRepo) FindByName(_ context.Context, name string) (*skillpkgdom.Package, error) {
	if name != r.pkg.Name {
		return nil, skillpkgdom.ErrNotFound
	}
	out := *r.pkg
	return &out, nil
}

func (r *fakeRepo) Upsert(_ context.Context, pkg *skillpkgdom.Package, files []skillpkgdom.File) error {
	r.upserts++
	r.lastUpserted = pkg
	r.lastFiles = files
	pkg.ID = r.pkg.ID
	pkg.CreatedAt = r.pkg.CreatedAt
	pkg.UpdatedAt = time.Now().UTC()
	r.pkg = pkg
	r.files = files
	return nil
}

func (r *fakeRepo) Delete(context.Context, uuid.UUID) error {
	r.deleted = true
	return nil
}

// fakeFetcher hands the service a prebuilt repository archive. It records how
// often it was asked, so a test can tell a refresh from a no-op.
type fakeFetcher struct {
	archive []byte
	err     error
	calls   int
}

func (f *fakeFetcher) Fetch(context.Context, string) ([]byte, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return f.archive, nil
}

// repoArchive builds the gzipped tar a Git host serves, wrapper directory
// included ("skills-main/..."), so the refresh path exercises the same
// stripping the real import does.
func repoArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		hdr := &tar.Header{
			Name:     "skills-main/" + name,
			Mode:     0o644,
			Size:     int64(len(content)),
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write tar header %s: %v", name, err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatalf("write tar body %s: %v", name, err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	return buf.Bytes()
}

func skillManifest(name, version string) string {
	return "---\nname: " + name + "\ndescription: Build a PDF report from a task's data\nversion: " + version + "\n---\n\nStep one.\n"
}

func strPtr(s string) *string { return &s }

// seedGitPackage stores a Git-imported "pdf-report" attached to two agents.
func seedGitPackage() *fakeRepo {
	return &fakeRepo{
		pkg: &skillpkgdom.Package{
			ID:          uuid.New(),
			Name:        "pdf-report",
			Description: "Build a PDF report from a task's data",
			Version:     "1.0.0",
			Source:      skillpkgdom.SourceGit,
			SourceURL:   strPtr("https://github.com/acme/skills"),
			SourceRef:   strPtr("main"),
			SourcePath:  strPtr("skills/pdf-report"),
			UsageCount:  2,
			CreatedAt:   time.Now().UTC().Add(-time.Hour),
			UpdatedAt:   time.Now().UTC().Add(-time.Hour),
		},
		files: []skillpkgdom.File{
			{Path: "SKILL.md", Content: []byte(skillManifest("pdf-report", "1.0.0")), Mode: 0o644},
			// No shebang, so an import of the archive a test hands back also
			// stores 0644 — the seed has to match what the importer would store.
			{Path: "scripts/build.py", Content: []byte("print('v1')\n"), Mode: 0o644},
			{Path: "old.txt", Content: []byte("gone after refresh\n"), Mode: 0o644},
		},
	}
}

func TestRefreshReportsChangedFiles(t *testing.T) {
	repo := seedGitPackage()
	repo.files = append(repo.files, skillpkgdom.File{
		Path: "templates/offer.docx", Content: []byte("v1"), Mode: 0o644,
	})
	fetcher := &fakeFetcher{archive: repoArchive(t, map[string]string{
		"skills/pdf-report/SKILL.md":             skillManifest("pdf-report", "1.1.0"),
		"skills/pdf-report/scripts/build.py":     "print('v1')\n",
		"skills/pdf-report/templates/offer.docx": "v1",
		"skills/pdf-report/new.txt":              "just added\n",
	})}
	svc := New(repo).WithArchiveFetcher(fetcher)

	res, err := svc.Refresh(context.Background(), repo.pkg.ID)
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if res.Diff.VersionBefore != "1.0.0" || res.Diff.VersionAfter != "1.1.0" {
		t.Fatalf("versions: got %q -> %q, want 1.0.0 -> 1.1.0", res.Diff.VersionBefore, res.Diff.VersionAfter)
	}
	if got, want := res.Diff.Updated, []string{"SKILL.md"}; !equalPaths(got, want) {
		t.Fatalf("updated: got %v, want %v", got, want)
	}
	if got, want := res.Diff.Added, []string{"new.txt"}; !equalPaths(got, want) {
		t.Fatalf("added: got %v, want %v", got, want)
	}
	if got, want := res.Diff.Removed, []string{"old.txt"}; !equalPaths(got, want) {
		t.Fatalf("removed: got %v, want %v", got, want)
	}
	if res.Diff.UpToDate() {
		t.Fatal("diff claims up to date after a file set changed")
	}
	if repo.upserts != 1 {
		t.Fatalf("upserts: got %d, want 1", repo.upserts)
	}
	if res.Package.Version != "1.1.0" {
		t.Fatalf("package version: got %q, want 1.1.0", res.Package.Version)
	}
	// The refresh must keep the entry attached to its agents.
	if res.Package.ID != repo.pkg.ID || res.Package.UsageCount != 2 {
		t.Fatalf("identity lost: id %s usage %d", res.Package.ID, res.Package.UsageCount)
	}
	if repo.pkg.Source != skillpkgdom.SourceGit || repo.pkg.SourceURL == nil {
		t.Fatal("refresh dropped the Git coordinates")
	}
}

func TestRefreshUpToDateDoesNotWrite(t *testing.T) {
	repo := seedGitPackage()
	before := repo.pkg.UpdatedAt
	fetcher := &fakeFetcher{archive: repoArchive(t, map[string]string{
		"skills/pdf-report/SKILL.md":         skillManifest("pdf-report", "1.0.0"),
		"skills/pdf-report/scripts/build.py": "print('v1')\n",
		"skills/pdf-report/old.txt":          "gone after refresh\n",
	})}
	svc := New(repo).WithArchiveFetcher(fetcher)

	res, err := svc.Refresh(context.Background(), repo.pkg.ID)
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if !res.Diff.UpToDate() {
		t.Fatalf("diff not empty: %+v", res.Diff)
	}
	if repo.upserts != 0 {
		t.Fatalf("upserts: got %d, want 0", repo.upserts)
	}
	if !repo.pkg.UpdatedAt.Equal(before) {
		t.Fatal("an up-to-date refresh bumped updated_at")
	}
}

func TestRefreshDetectsModeChange(t *testing.T) {
	repo := seedGitPackage()
	// Same bytes, but now a shebang: the importer marks the script 0755, so
	// the refresh has to report the file even though its content is unchanged.
	fetcher := &fakeFetcher{archive: repoArchive(t, map[string]string{
		"skills/pdf-report/SKILL.md":         skillManifest("pdf-report", "1.0.0"),
		"skills/pdf-report/scripts/build.py": "#!/usr/bin/env python3\nprint('v1')\n",
		"skills/pdf-report/old.txt":          "gone after refresh\n",
	})}
	svc := New(repo).WithArchiveFetcher(fetcher)

	res, err := svc.Refresh(context.Background(), repo.pkg.ID)
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if got, want := res.Diff.Updated, []string{"scripts/build.py"}; !equalPaths(got, want) {
		t.Fatalf("updated: got %v, want %v", got, want)
	}
}

func TestRefreshRejectsRename(t *testing.T) {
	repo := seedGitPackage()
	fetcher := &fakeFetcher{archive: repoArchive(t, map[string]string{
		"skills/pdf-report/SKILL.md": skillManifest("pdf-report-v2", "2.0.0"),
	})}
	svc := New(repo).WithArchiveFetcher(fetcher)

	_, err := svc.Refresh(context.Background(), repo.pkg.ID)
	if !errors.Is(err, skillpkgdom.ErrManifestInvalid) {
		t.Fatalf("want ErrManifestInvalid, got %v", err)
	}
	if repo.upserts != 0 {
		t.Fatalf("a rename still wrote: %d upserts", repo.upserts)
	}
}

func TestRefreshRequiresGitSource(t *testing.T) {
	repo := seedGitPackage()
	repo.pkg.Source = skillpkgdom.SourceUploaded
	svc := New(repo).WithArchiveFetcher(&fakeFetcher{})

	if _, err := svc.Refresh(context.Background(), repo.pkg.ID); !errors.Is(err, skillpkgdom.ErrUnsupportedSource) {
		t.Fatalf("want ErrUnsupportedSource, got %v", err)
	}
}

func TestDeleteRefusesAttachedPackageUnlessDetached(t *testing.T) {
	repo := seedGitPackage()
	svc := New(repo).WithArchiveFetcher(&fakeFetcher{})

	if err := svc.Delete(context.Background(), repo.pkg.ID, false); !errors.Is(err, skillpkgdom.ErrInUse) {
		t.Fatalf("want ErrInUse, got %v", err)
	}
	if repo.deleted {
		t.Fatal("attached package was deleted without confirmation")
	}
	if err := svc.Delete(context.Background(), repo.pkg.ID, true); err != nil {
		t.Fatalf("Delete with detach: %v", err)
	}
	if !repo.deleted {
		t.Fatal("package was not deleted after detach was confirmed")
	}
}

func TestDeleteUnattachedPackageDoesNotNeedDetach(t *testing.T) {
	repo := seedGitPackage()
	repo.pkg.UsageCount = 0
	svc := New(repo).WithArchiveFetcher(&fakeFetcher{})

	if err := svc.Delete(context.Background(), repo.pkg.ID, false); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if !repo.deleted {
		t.Fatal("package was not deleted")
	}
}

func equalPaths(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}
