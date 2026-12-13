// Package skillpkg is the workspace skill catalog: multi-file skills — a
// directory with a SKILL.md manifest plus whatever the skill needs beside it.
//
// A skill used to be one row in agent_skills holding one SKILL.md's worth of
// text. That is enough to instruct a model, and it stays the shape an agent
// actually consumes (an agent_skills row, see AttachSkill), but it cannot
// carry a Python script, a .docx template or a reference table. This package
// models the other half: the files, stored once per skill in the workspace
// and made available to every agent that attaches it.
//
// The split between this package and the agent is deliberate —
// skill_packages/skill_package_files know nothing about agents; attaching is
// agent_skills.package_id. Uploading a skill once and checking it on for five
// agents is then one row per agent, and updating the skill in place updates
// all five.
package skillpkg

import (
	"time"

	"github.com/google/uuid"
)

// Source values for Package.Source — where a catalog entry came from. The
// catalog shows this so a user can tell a builtin skill from one they
// uploaded from a laptop, and from one that will be refreshed again on the
// next Git import.
type Source string

// Source values.
const (
	// SourceBuiltin is a skill Interstorm PRO ships itself. Phase 2 reserves the value
	// and writes none: the bundled skills still reach an agent through
	// agent_skills, not the catalog.
	SourceBuiltin Source = "builtin"
	// SourceUploaded is a .zip or a folder the user chose in the browser.
	SourceUploaded Source = "uploaded"
	// SourceGit is a public repository archive, imported by URL + path + ref.
	SourceGit Source = "git"
)

// Valid reports whether s is one of the three sources the database accepts.
func (s Source) Valid() bool {
	switch s {
	case SourceBuiltin, SourceUploaded, SourceGit:
		return true
	}
	return false
}

// File is one file of a skill, path relative to the skill's root and
// slash-separated ("SKILL.md", "scripts/build.py").
type File struct {
	Path    string
	Content []byte
	// Mode holds the Unix permission bits the file should get in the
	// sandbox: 0o644 for everything, 0o755 for something the skill expects to
	// run (detected from the archive's own mode bits, or from a shebang).
	Mode int
}

// FileInfo describes a stored file without carrying its bytes — what the
// catalog shows, so listing skills never loads a 5 MB template into memory.
type FileInfo struct {
	Path string
	Size int
	Mode int
}

// Package is one entry of the workspace skill catalog.
type Package struct {
	ID          uuid.UUID
	Name        string
	Description string
	Version     string
	Source      Source
	// SourceURL/SourceRef/SourcePath remember a Git import's coordinates, so
	// the catalog can show where the skill came from and a later import can
	// repeat it.
	SourceURL  *string
	SourceRef  *string
	SourcePath *string
	// CreatedBy is who first imported it. Attribution only.
	CreatedBy *uuid.UUID
	// FileCount and TotalSize are aggregates computed by the repository.
	FileCount int
	TotalSize int
	// UsageCount is how many agent_skills rows attach this package.
	UsageCount int
	CreatedAt  time.Time
	UpdatedAt  time.Time

	// Manifest is SKILL.md's own content. Filled by Get, nil in listings —
	// it is the one file the UI previews.
	Manifest []byte
	// Files lists every stored file (path and size only). Filled by Get.
	Files []FileInfo
}

// RefreshDiff is what re-importing a Git skill changed, file by file. Paths
// are relative to the skill's root, the same form the file list uses.
//
// A refresh can change nothing (an unchanged upstream) or bump the version
// without touching a file (a manifest-only edit) — the two are reported
// separately, so the catalog can say "already up to date" instead of showing
// an empty change list.
type RefreshDiff struct {
	VersionBefore string
	VersionAfter  string
	Added         []string
	Updated       []string
	Removed       []string
}

// UpToDate reports whether the refresh found no file changes at all.
func (d RefreshDiff) UpToDate() bool {
	return len(d.Added) == 0 && len(d.Updated) == 0 && len(d.Removed) == 0
}

// RefreshResult is one refresh: the stored package after the update and what
// changed on the way. Package is the entry as it now stands (file list and
// manifest included), so the caller can answer with the detail view.
type RefreshResult struct {
	Package *Package
	Diff    RefreshDiff
}

// FindManifest returns SKILL.md from a file set, or nil if the set has none.
// Comparison is on the exact path "SKILL.md" (case-sensitively) — the
// manifest is at the skill's root, not nested.
func FindManifest(files []File) *File {
	for i := range files {
		if files[i].Path == ManifestPath {
			return &files[i]
		}
	}
	return nil
}

// Limits on what one package may contain. They exist so a mistaken
// repository archive (a whole monorepo, or a 2 GB dataset) is rejected with
// a clear message instead of filling the database; they are generous for a
// skill, which is instructions plus a handful of assets.
const (
	// ManifestPath is where a skill's manifest lives, relative to its root.
	ManifestPath = "SKILL.md"
	// MaxFiles caps the number of files in one package.
	MaxFiles = 200
	// MaxFileSize caps one file (8 MiB — room for a template or a small
	// asset, not for a dataset).
	MaxFileSize = 8 << 20
	// MaxTotalSize caps the whole package.
	MaxTotalSize = 32 << 20
	// MaxPathLength caps a relative path.
	MaxPathLength = 512
	// MaxPathDepth caps how deeply a file may nest under the skill root.
	MaxPathDepth = 8
	// MaxNameLength caps a skill name.
	MaxNameLength = 64
	// MaxDescriptionLength caps the manifest's description.
	MaxDescriptionLength = 1024
	// MaxManifestSize caps SKILL.md itself; it is prompt material, not data.
	MaxManifestSize = 64 << 10
)
