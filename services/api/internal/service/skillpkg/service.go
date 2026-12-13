// Package skillpkg is the workspace skill catalog's use cases: importing a
// multi-file skill from a .zip, a folder or a public Git repository, listing
// and deleting catalog entries.
//
// Importing is idempotent by name — importing "pdf-report" a second time
// replaces its files and bumps its version rather than failing — because the
// spec's update path is "re-import to update". Every agent that attached the
// package keeps its attachment either way: attaching is an agent_skills row
// pointing at the package, and the package's id survives the update.
package skillpkg

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/google/uuid"

	agentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/agent"
	skillpkgdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/skillpkg"
)

// Service implements the catalog use cases.
type Service struct {
	repo    skillpkgdom.Repository
	fetcher skillpkgdom.ArchiveFetcher
}

// New returns a Service backed by repo, downloading repository archives over
// HTTPS.
func New(repo skillpkgdom.Repository) *Service {
	return &Service{repo: repo, fetcher: NewHTTPFetcher()}
}

// WithArchiveFetcher replaces the archive fetcher — used by tests to exercise
// the Git import path without network access.
func (s *Service) WithArchiveFetcher(f skillpkgdom.ArchiveFetcher) *Service {
	s.fetcher = f
	return s
}

// List returns the whole catalog.
func (s *Service) List(ctx context.Context) ([]*skillpkgdom.Package, error) {
	return s.repo.List(ctx)
}

// Get returns one catalog entry with its file list and manifest.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (*skillpkgdom.Package, error) {
	return s.repo.FindByID(ctx, id)
}

// Delete removes a catalog entry.
//
// An entry that agents still attach is refused unless detach is true: the
// foreign key would silently null package_id and leave every one of those
// agents holding just the manifest text it was configured with, which is the
// half of the skill that never contained the scripts. "Delete only together
// with detaching" is the catalog's own rule, so the caller has to say so.
func (s *Service) Delete(ctx context.Context, id uuid.UUID, detach bool) error {
	pkg, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if pkg.UsageCount > 0 && !detach {
		return fmt.Errorf("%w: %d agents still attach %q", skillpkgdom.ErrInUse, pkg.UsageCount, pkg.Name)
	}
	return s.repo.Delete(ctx, id)
}

// Refresh re-imports a Git skill from the coordinates it was imported with
// and reports what changed. The entry keeps its id and every agent that
// attached it stays attached — same name, same row.
//
// A refresh that finds nothing new neither writes nor bumps updated_at, so
// the catalog's "last updated" stays honest. A manifest that renames the
// skill is refused: the name is the catalog's key, and renaming would create
// a second entry while every attachment kept pointing at the old one.
func (s *Service) Refresh(ctx context.Context, id uuid.UUID) (*skillpkgdom.RefreshResult, error) {
	pkg, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if pkg.Source != skillpkgdom.SourceGit {
		return nil, fmt.Errorf("%w: %q is a %s skill; only a Git import can be refreshed", skillpkgdom.ErrUnsupportedSource, pkg.Name, pkg.Source)
	}
	if pkg.SourceURL == nil || strings.TrimSpace(*pkg.SourceURL) == "" {
		return nil, fmt.Errorf("%w: %q has no repository URL recorded", skillpkgdom.ErrUnsupportedSource, pkg.Name)
	}

	raw, err := s.fetchGitFiles(ctx, *pkg.SourceURL, derefString(pkg.SourceRef), derefString(pkg.SourcePath))
	if err != nil {
		return nil, err
	}
	files, manifest, manifestFile, err := normalizeSkillFiles(raw)
	if err != nil {
		return nil, err
	}
	if manifest.Name != pkg.Name {
		return nil, fmt.Errorf("%w: the manifest now names the skill %q, but the catalog entry is %q — delete the entry and import it again", skillpkgdom.ErrManifestInvalid, manifest.Name, pkg.Name)
	}

	fresh := &skillpkgdom.Package{
		Name:        pkg.Name,
		Description: manifest.Description,
		Version:     manifest.Version,
		Source:      skillpkgdom.SourceGit,
		SourceURL:   pkg.SourceURL,
		SourceRef:   pkg.SourceRef,
		SourcePath:  pkg.SourcePath,
		CreatedBy:   pkg.CreatedBy,
		UsageCount:  pkg.UsageCount,
	}

	stored, err := s.repo.FindFiles(ctx, id)
	if err != nil {
		return nil, err
	}
	diff := diffFileSets(stored, files)
	diff.VersionBefore = pkg.Version
	diff.VersionAfter = fresh.Version
	// A manifest-only edit changes the prompt material without touching a
	// path, so "up to date" has to look at the version too.
	if diff.UpToDate() && fresh.Version == pkg.Version && fresh.Description == pkg.Description {
		pkg.Manifest = manifestFile.Content
		return &skillpkgdom.RefreshResult{Package: pkg, Diff: diff}, nil
	}

	if err := s.repo.Upsert(ctx, fresh, files); err != nil {
		return nil, err
	}
	fresh.Manifest = manifestFile.Content
	fresh.Files = make([]skillpkgdom.FileInfo, 0, len(files))
	for _, f := range files {
		fresh.Files = append(fresh.Files, skillpkgdom.FileInfo{Path: f.Path, Size: len(f.Content), Mode: f.Mode})
	}
	return &skillpkgdom.RefreshResult{Package: fresh, Diff: diff}, nil
}

// fetchGitFiles downloads a repository archive at ref and returns the skill's
// own files — the archive's wrapper directory stripped, everything kept under
// path. Shared by ImportGit and Refresh so the two can never disagree about
// which files a repository contributes.
func (s *Service) fetchGitFiles(ctx context.Context, repositoryURL, ref, path string) ([]skillpkgdom.File, error) {
	repo, err := skillpkgdom.ParseRepoURL(repositoryURL)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(ref) == "" {
		ref = "main"
	}
	archiveURL, err := repo.ArchiveURL(ref)
	if err != nil {
		return nil, err
	}
	archive, err := s.fetcher.Fetch(ctx, archiveURL)
	if err != nil {
		return nil, err
	}
	files, err := skillpkgdom.ReadTarGz(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	files = skillpkgdom.StripRootDir(files)
	return skillpkgdom.FilterPrefix(files, path)
}

// diffFileSets compares two file sets by path, content and mode. Both sides
// are normalized sets (see Normalize), so a path appearing twice cannot make
// the diff lie about an update.
func diffFileSets(before, after []skillpkgdom.File) skillpkgdom.RefreshDiff {
	stored := make(map[string]skillpkgdom.File, len(before))
	for _, f := range before {
		stored[f.Path] = f
	}
	var diff skillpkgdom.RefreshDiff
	for _, f := range after {
		prev, ok := stored[f.Path]
		switch {
		case !ok:
			diff.Added = append(diff.Added, f.Path)
		case !bytes.Equal(prev.Content, f.Content) || prev.Mode != f.Mode:
			diff.Updated = append(diff.Updated, f.Path)
		}
		delete(stored, f.Path)
	}
	for path := range stored {
		diff.Removed = append(diff.Removed, path)
	}
	sort.Strings(diff.Added)
	sort.Strings(diff.Updated)
	sort.Strings(diff.Removed)
	return diff
}

// derefString reads an optional coordinate as the empty string.
func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// ImportInput is one catalog write: an already-extracted file set plus where
// it came from.
type ImportInput struct {
	// Files are the raw files as read from the archive; Import normalizes
	// them (wrapper directory, limits, manifest) itself.
	Files  []skillpkgdom.File
	Source skillpkgdom.Source
	// SourceURL/Ref/Path are recorded for a Git import and left nil for an
	// upload.
	SourceURL  *string
	SourceRef  *string
	SourcePath *string
	CreatedBy  *uuid.UUID
}

// Import validates a file set and stores it as a catalog entry, replacing an
// existing entry of the same name.
func (s *Service) Import(ctx context.Context, in ImportInput) (*skillpkgdom.Package, error) {
	if !in.Source.Valid() {
		return nil, fmt.Errorf("%w: %q", skillpkgdom.ErrUnsupportedSource, string(in.Source))
	}
	files, manifest, manifestFile, err := normalizeSkillFiles(in.Files)
	if err != nil {
		return nil, err
	}

	pkg := &skillpkgdom.Package{
		Name:        manifest.Name,
		Description: manifest.Description,
		Version:     manifest.Version,
		Source:      in.Source,
		SourceURL:   in.SourceURL,
		SourceRef:   in.SourceRef,
		SourcePath:  in.SourcePath,
		CreatedBy:   in.CreatedBy,
	}
	if err := s.repo.Upsert(ctx, pkg, files); err != nil {
		return nil, err
	}
	pkg.Manifest = manifestFile.Content
	pkg.Files = make([]skillpkgdom.FileInfo, 0, len(files))
	for _, f := range files {
		pkg.Files = append(pkg.Files, skillpkgdom.FileInfo{Path: f.Path, Size: len(f.Content), Mode: f.Mode})
	}
	return pkg, nil
}

// normalizeSkillFiles turns a raw file set into what the catalog stores:
// relative paths, limits enforced, wrapper directory dropped, the manifest's
// own text parsed. Imports and refreshes both go through it, so a refresh can
// only ever store what an import would have stored.
func normalizeSkillFiles(raw []skillpkgdom.File) ([]skillpkgdom.File, *skillpkgdom.Manifest, *skillpkgdom.File, error) {
	files, err := skillpkgdom.Normalize(raw)
	if err != nil {
		return nil, nil, nil, err
	}
	manifestFile := skillpkgdom.FindManifest(files)
	manifest, err := skillpkgdom.ParseManifest(manifestFile.Content)
	if err != nil {
		return nil, nil, nil, err
	}
	if agentdom.IsReservedSkillName(manifest.Name) {
		return nil, nil, nil, fmt.Errorf("%w: %q is used by Interstorm PRO's own trigger scaffolding", skillpkgdom.ErrNameReserved, manifest.Name)
	}
	return files, manifest, manifestFile, nil
}

// ImportZip installs a skill from an uploaded .zip.
func (s *Service) ImportZip(ctx context.Context, data []byte, createdBy *uuid.UUID) (*skillpkgdom.Package, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: the upload is empty", skillpkgdom.ErrEmpty)
	}
	if len(data) > skillpkgdom.MaxTotalSize {
		return nil, fmt.Errorf("%w: the archive is larger than %d MiB", skillpkgdom.ErrTooLarge, skillpkgdom.MaxTotalSize>>20)
	}
	files, err := skillpkgdom.ReadZip(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	return s.Import(ctx, ImportInput{Files: files, Source: skillpkgdom.SourceUploaded, CreatedBy: createdBy})
}

// ImportFiles installs a skill from a folder the browser sent as individual
// files ("выбор каталога"): the relative paths are the file names, the same
// layout the .zip would have had.
func (s *Service) ImportFiles(ctx context.Context, files []skillpkgdom.File, createdBy *uuid.UUID) (*skillpkgdom.Package, error) {
	return s.Import(ctx, ImportInput{Files: files, Source: skillpkgdom.SourceUploaded, CreatedBy: createdBy})
}

// GitImportInput is the "repository + path + branch" form.
type GitImportInput struct {
	RepositoryURL string
	// Path is the skill's directory inside the repository; empty means the
	// repository root is the skill.
	Path string
	// Ref is a branch, tag or commit; empty means main.
	Ref       string
	CreatedBy *uuid.UUID
}

// ImportGit fetches a public repository's archive over HTTPS and installs the
// skill found at Path. It does not run git: the API image has no git binary,
// and a skill only needs the files at one ref. Private repositories are out
// of scope — see skillpkgdom.RepoRef.
func (s *Service) ImportGit(ctx context.Context, in GitImportInput) (*skillpkgdom.Package, error) {
	ref := strings.TrimSpace(in.Ref)
	if ref == "" {
		ref = "main"
	}
	files, err := s.fetchGitFiles(ctx, in.RepositoryURL, ref, in.Path)
	if err != nil {
		return nil, err
	}
	sourceURL := in.RepositoryURL
	sourceRef := ref
	sourcePath := strings.Trim(strings.TrimSpace(in.Path), "/")
	return s.Import(ctx, ImportInput{
		Files:      files,
		Source:     skillpkgdom.SourceGit,
		SourceURL:  &sourceURL,
		SourceRef:  &sourceRef,
		SourcePath: &sourcePath,
		CreatedBy:  in.CreatedBy,
	})
}
