// Package drive holds the cloud-drive connector domain: the accounts a node
// reads a folder with, the folders it watches, and the per-node file ledger
// that makes "files added since the last run" answerable.
//
// The connector shape is the one sql_connections and onec_connections use
// (docs/architecture/data-connectors.md): a row with a nullable project_id,
// where NULL keeps it workspace-wide and a non-NULL value scopes it to one
// project, with every secret sealed by internal/platform/secret. Yandex Disk
// has no service accounts, so a "workspace connector" is a dedicated ordinary
// account authorized once by an administrator; the per-member account rows are
// what let a node read a folder that only that person can see.
package drive

import (
	"time"

	"github.com/google/uuid"
)

// Provider is a cloud drive this build speaks. yandex_disk is the first one;
// Google Drive is meant to land behind the same Provider interface and the same
// node types, which is why nothing outside this package hard-codes "yandex".
type Provider string

// ProviderYandexDisk is Yandex Disk (cloud-api.yandex.net).
const ProviderYandexDisk Provider = "yandex_disk"

// Valid reports whether p is a provider this build speaks.
func (p Provider) Valid() bool { return p == ProviderYandexDisk }

// Providers lists every provider in the order the UI offers them.
var Providers = []Provider{ProviderYandexDisk}

// CredentialKind says how a connector or account authenticates.
type CredentialKind string

const (
	// CredentialOAuth is a refresh token obtained through the provider's
	// consent screen. The service exchanges it for an access token on use.
	CredentialOAuth CredentialKind = "oauth"
	// CredentialToken is an access token pasted by a person. Yandex issues
	// long-lived ones, so it works without any OAuth application of ours —
	// the reason this mode exists at all next to OAuth.
	CredentialToken CredentialKind = "token"
)

// Valid reports whether k is a supported credential kind.
func (k CredentialKind) Valid() bool { return k == CredentialOAuth || k == CredentialToken }

// Status is a connector's or account's state. A revoked row is not deleted: the
// node that uses it needs to say "access revoked" rather than "not found".
type Status string

const (
	StatusActive  Status = "active"
	StatusRevoked Status = "revoked"
)

// AccessMode is how a node reaches its folder — the node panel's single
// "Доступ" selector.
type AccessMode string

const (
	// AccessPublic reads a folder by its public link, with no credential at
	// all.
	AccessPublic AccessMode = "public"
	// AccessConnection reads it with a project or workspace connector.
	AccessConnection AccessMode = "connection"
	// AccessPersonal reads it as the member who connected the account, which
	// is the only way to see a folder shared with that person.
	AccessPersonal AccessMode = "personal"
)

// Valid reports whether m is a supported access mode.
func (m AccessMode) Valid() bool {
	return m == AccessPublic || m == AccessConnection || m == AccessPersonal
}

// FileStatus is one ledger row's state.
type FileStatus string

// Recognized file states. See 000115_drive.sql for what each one means.
const (
	FileQueued    FileStatus = "queued"
	FileRunning   FileStatus = "running"
	FileProcessed FileStatus = "processed"
	FileFailed    FileStatus = "failed"
	FileSkipped   FileStatus = "skipped"
)

// Limits shared by the service, the worker and the panel.
const (
	// MaxNameLength bounds a connector's or account's name.
	MaxNameLength = 100
	// MaxPathLength bounds a folder path inside the provider.
	MaxPathLength = 1024
	// MaxPublicKeyLength bounds a pasted public link.
	MaxPublicKeyLength = 2048

	// DefaultPortion is how many files one run processes. A burst of new
	// files is deliberately spread over several runs: it protects the
	// provider's rate limits and keeps one enormous folder from spending a
	// day's worth of LLM tokens in a single tick.
	DefaultPortion = 10
	// MaxPortion caps a node-configured portion.
	MaxPortion = 50
	// MaxQueue is the ledger backlog at which a node pauses instead of
	// growing without bound.
	MaxQueue = 500
	// MaxAttempts is how many times one file is retried before it becomes
	// failed and needs an explicit retry.
	MaxAttempts = 3
	// DefaultMaxFileMB is the per-file size cap; bigger files are skipped
	// with a reason rather than downloaded.
	DefaultMaxFileMB = 50
	// MaxDepth bounds recursion into subfolders.
	MaxDepth = 5
	// PageLimit is the provider page size used while walking a folder.
	PageLimit = 100
	// BrowseLimit caps one folder-browser answer.
	BrowseLimit = 200
)

// Connection is one project- or workspace-owned drive account.
type Connection struct {
	ID uuid.UUID
	// ProjectID nil means workspace-wide (managed with settings:write); a
	// non-nil value names the project whose members manage it.
	ProjectID      *uuid.UUID
	Provider       Provider
	Name           string
	CredentialKind CredentialKind
	// CredentialSecret is the sealed refresh token (oauth) or access token
	// (token). It is filled only by the reads that are about to use it; every
	// value leaving the process has it cleared.
	CredentialSecret string
	// HasCredential reports whether a secret is stored at all.
	HasCredential bool
	// AccountLogin is the provider's label for the account, e.g.
	// "ivan.petrov". Empty until the credential was verified once.
	AccountLogin   string
	TokenExpiresAt *time.Time
	Status         Status
	CreatedBy      *uuid.UUID
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// UserAccount is one member's own drive account ("Мой Яндекс").
type UserAccount struct {
	ID               uuid.UUID
	UserID           uuid.UUID
	Provider         Provider
	Name             string
	CredentialKind   CredentialKind
	CredentialSecret string
	HasCredential    bool
	AccountLogin     string
	TokenExpiresAt   *time.Time
	Status           Status
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// Access is a node's resolved access choice.
type Access struct {
	Mode AccessMode
	// PublicKey is the link form of a public folder, used with AccessPublic.
	PublicKey string
	// ConnectionID and UserAccountID select the credential, one of them per
	// mode.
	ConnectionID  *uuid.UUID
	UserAccountID *uuid.UUID
}

// FolderSpec is everything one node needs from a folder: where it is, whose
// eyes it is read with, and which files count.
type FolderSpec struct {
	Access Access
	// Path is the folder inside the owner's disk ("disk:/Documents/Inbox");
	// unused for a public link, which addresses the folder itself.
	Path string
	// Recursive walks subfolders up to MaxDepth.
	Recursive bool
	// Extensions, when non-empty, keeps only these extensions ("pdf", "docx").
	Extensions []string
	// MaxBytes is the per-file size cap; zero means DefaultMaxFileMB.
	MaxBytes int64
}

// Entry is one file or folder as the provider lists it.
type Entry struct {
	// Path is the provider's own identifier (the file's full path) — the
	// ledger's provider_file_id.
	Path string
	Name string
	// IsDir says the entry is a folder; folders are containers, never files.
	IsDir bool
	// Checksum is md5 on Yandex Disk, empty for folders.
	Checksum string
	Size     int64
	Modified time.Time
}

// LedgerFile is one automation_drive_files row.
type LedgerFile struct {
	ID               uuid.UUID
	NodeID           uuid.UUID
	ProjectID        uuid.UUID
	ProviderFileID   string
	ProviderPath     string
	FileName         string
	Checksum         string
	SizeBytes        int64
	Status           FileStatus
	Attempts         int
	RunID            *uuid.UUID
	TaskAttachmentID *uuid.UUID
	LastError        string
	FirstSeenAt      time.Time
	UpdatedAt        time.Time
}

// NodeState is one automation_drive_states row.
type NodeState struct {
	NodeID              uuid.UUID
	LastPollAt          *time.Time
	ConsecutiveFailures int
	PausedReason        string
	PausedAt            *time.Time
}

// Paused reports whether the node is paused.
func (s *NodeState) Paused() bool { return s != nil && s.PausedReason != "" }

// Stats is a node's ledger summary, as the panel shows it.
type Stats struct {
	Queued    int
	Processed int
	Failed    int
	Skipped   int
}

// AttachedFile is one file a run downloaded and attached.
type AttachedFile struct {
	LedgerID     uuid.UUID
	FileName     string
	Path         string
	Checksum     string
	SizeBytes    int64
	AttachmentID uuid.UUID
}

// FolderRunInput is one run of the drive action node.
type FolderRunInput struct {
	NodeID    uuid.UUID
	ProjectID uuid.UUID
	TaskID    uuid.UUID
	Spec      FolderSpec
	// Portion caps how many queued files this run processes; zero means
	// DefaultPortion.
	Portion int
	// Backfill processes files that were already in the folder when the node
	// was first enabled. Without it they are recorded as skipped, so enabling
	// a node on a folder with years of history does not fire hundreds of runs.
	Backfill bool
	// RunID is stamped on every ledger row this run touches, for the run
	// history.
	RunID uuid.UUID
}

// FolderRun is what one run did, in the terms the node panel and the run step
// report.
type FolderRun struct {
	// Listed is how many files the walk saw in the folder.
	Listed int
	// NewlyQueued is how many of them the ledger did not know before.
	NewlyQueued int
	// Skipped is how many were recorded as skipped (pre-existing without
	// backfill, gone from the provider, too large, filtered out).
	Skipped int
	// Failed is how many processed files failed in this run.
	Failed int
	// Attached lists the files this run attached, oldest first.
	Attached []AttachedFile
	// Errors carries one message per failed file.
	Errors []string
	// Paused reports that the node entered (or stayed in) a pause during
	// this run; PauseReason says why.
	Paused      bool
	PauseReason string
}

// CreateInput is the write model for a new connector.
type CreateInput struct {
	ProjectID      *uuid.UUID
	Provider       Provider
	Name           string
	CredentialKind CredentialKind
	// Credential is the pasted token, or empty for the oauth kind — that one
	// is filled in by the consent callback.
	Credential string
	CreatedBy  *uuid.UUID
}

// UpdateInput is a partial update of a connector.
type UpdateInput struct {
	Name       *string
	Credential *string
}

// TestResult is the answer to "проверить": a credential the provider refused is
// a result with OK=false, not an error, so the form can render the diagnostic.
type TestResult struct {
	OK           bool
	AccountLogin string
	Error        string
}

// OAuthStart is where a member's browser has to go to grant read access.
type OAuthStart struct {
	URL   string
	State string
}

// OAuthResult says which row the consent callback filled in: a member account
// (AccountID) or a connector (ConnectionID), never both.
type OAuthResult struct {
	AccountID    *uuid.UUID
	ConnectionID *uuid.UUID
	AccountLogin string
}
