package skillpkg

import "errors"

// Errors returned by the catalog. Each one is mapped to a distinct API error
// code (see presenter/response.go) so the UI can say what is actually wrong
// with an upload instead of "import failed".
var (
	// ErrNotFound means no catalog entry has the requested id.
	ErrNotFound = errors.New("skill package not found")
	// ErrManifestMissing means the file set has no SKILL.md at its root.
	ErrManifestMissing = errors.New("SKILL.md not found at the skill's root")
	// ErrManifestInvalid means SKILL.md exists but its frontmatter cannot be
	// used: no name, an unparseable block, a name that is not a valid
	// directory name, or a version that is not one.
	ErrManifestInvalid = errors.New("invalid skill manifest")
	// ErrTooLarge means the package, or one file in it, exceeds the limits in
	// entity.go.
	ErrTooLarge = errors.New("skill package exceeds the size limits")
	// ErrUnsupportedSource means the requested import source cannot be
	// fetched — a Git host the archive fetcher does not support, or a
	// non-https URL.
	ErrUnsupportedSource = errors.New("unsupported skill source")
	// ErrFetchFailed means the repository artifact could not be downloaded:
	// the repository or ref does not exist, the host rate-limited us, or the
	// connection failed.
	ErrFetchFailed = errors.New("skill source could not be downloaded")
	// ErrNameReserved means the manifest's name collides with a name Interstorm PRO
	// reserves for its own trigger scaffolding.
	ErrNameReserved = errors.New("skill name is reserved")
	// ErrEmpty means the import produced no usable files.
	ErrEmpty = errors.New("skill package contains no files")
	// ErrInUse means the package is attached to at least one agent and the
	// caller did not ask to detach them — the catalog refuses to delete a
	// skill out from under an agent by accident.
	ErrInUse = errors.New("skill package is attached to agents")
)
