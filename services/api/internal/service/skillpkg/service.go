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
	"strings"

	"github.com/google/uuid"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	skillpkgdom "github.com/Paca-AI/api/internal/domain/skillpkg"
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

// Delete removes a catalog entry. Attached agents are detached by the
// database (skill_packages.delete → agent_skills.package_id = NULL) and keep
// the manifest text they were configured with.
func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	return s.repo.Delete(ctx, id)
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
	files, err := skillpkgdom.Normalize(in.Files)
	if err != nil {
		return nil, err
	}
	manifestFile := skillpkgdom.FindManifest(files)
	manifest, err := skillpkgdom.ParseManifest(manifestFile.Content)
	if err != nil {
		return nil, err
	}
	if agentdom.IsReservedSkillName(manifest.Name) {
		return nil, fmt.Errorf("%w: %q is used by Paca's own trigger scaffolding", skillpkgdom.ErrNameReserved, manifest.Name)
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
	repo, err := skillpkgdom.ParseRepoURL(in.RepositoryURL)
	if err != nil {
		return nil, err
	}
	ref := strings.TrimSpace(in.Ref)
	if ref == "" {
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
	// A repository archive wraps everything in "<repo>-<sha>/"; strip that
	// before selecting the skill's directory inside the repository.
	files = skillpkgdom.StripRootDir(files)
	files, err = skillpkgdom.FilterPrefix(files, in.Path)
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
