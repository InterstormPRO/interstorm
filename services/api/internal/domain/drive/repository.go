package drive

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Write is the repository-level connector write model: every column a caller
// can set, with the credential already sealed. A nil CredentialSecret on update
// keeps the stored one.
type Write struct {
	ProjectID        *uuid.UUID
	Provider         Provider
	Name             string
	CredentialKind   CredentialKind
	CredentialSecret *string
	AccountLogin     string
	TokenExpiresAt   *time.Time
	Status           Status
}

// AccountWrite is the same model for a per-member account. UserID is set once on
// create and never moves.
type AccountWrite struct {
	UserID           uuid.UUID
	Provider         Provider
	Name             string
	CredentialKind   CredentialKind
	CredentialSecret *string
	AccountLogin     string
	TokenExpiresAt   *time.Time
	Status           Status
}

// NewFile is one ledger insert. The repository dedupes on
// (node_id, provider_file_id, checksum), so inserting a file the node already
// has is a no-op rather than an error.
type NewFile struct {
	ProviderFileID string
	ProviderPath   string
	FileName       string
	Checksum       string
	SizeBytes      int64
}

// Repository is the persistence port: connectors, member accounts and the
// per-node ledger with its pause state.
type Repository interface {
	ListConnections(ctx context.Context) ([]*Connection, error)
	ListConnectionsForProject(ctx context.Context, projectID uuid.UUID) ([]*Connection, error)
	// GetConnection returns one connector including its sealed credential.
	GetConnection(ctx context.Context, id uuid.UUID) (*Connection, error)
	CreateConnection(ctx context.Context, w Write, createdBy *uuid.UUID) (*Connection, error)
	// UpdateConnection writes the merged row; a nil CredentialSecret keeps
	// the stored one.
	UpdateConnection(ctx context.Context, id uuid.UUID, w Write) (*Connection, error)
	DeleteConnection(ctx context.Context, id uuid.UUID) error
	// SetConnectionStatus flips active/revoked after a provider refusal.
	SetConnectionStatus(ctx context.Context, id uuid.UUID, status Status) error

	ListUserAccounts(ctx context.Context, userID uuid.UUID) ([]*UserAccount, error)
	// GetUserAccount returns one account including its sealed credential.
	GetUserAccount(ctx context.Context, id uuid.UUID) (*UserAccount, error)
	CreateUserAccount(ctx context.Context, w AccountWrite) (*UserAccount, error)
	UpdateUserAccount(ctx context.Context, id uuid.UUID, w AccountWrite) (*UserAccount, error)
	DeleteUserAccount(ctx context.Context, id uuid.UUID) error
	SetUserAccountStatus(ctx context.Context, id uuid.UUID, status Status) error

	// InsertFiles records every file the walk found that the ledger did not
	// know, in one statement, and reports how many were actually inserted.
	InsertFiles(ctx context.Context, nodeID, projectID uuid.UUID, status FileStatus, files []NewFile) (int, error)
	// MarkMissingSkipped moves every queued/running row of the node whose
	// provider_file_id is not in keep to skipped — a file deleted or renamed
	// in the provider. It returns how many rows changed.
	MarkMissingSkipped(ctx context.Context, nodeID uuid.UUID, keep []string, reason string) (int, error)
	// CountFiles reports how many rows the node has in one state; 0 is not
	// an error.
	CountFiles(ctx context.Context, nodeID uuid.UUID, status FileStatus) (int, error)
	// ClaimFiles takes the oldest rows the node may run now — queued ones and
	// failed ones that still have attempts left — marks them running for this
	// run and returns them, so two replicas never process the same file.
	ClaimFiles(ctx context.Context, nodeID, runID uuid.UUID, limit, maxAttempts int) ([]*LedgerFile, error)
	MarkProcessed(ctx context.Context, id, attachmentID uuid.UUID) error
	// ReleaseRun puts every row still running under runID back to queued, so
	// an aborted run (a pause, a crash) does not strand them in running.
	ReleaseRun(ctx context.Context, runID uuid.UUID, reason string) error
	// MarkSkipped parks one row with a reason: a file above the node's size
	// cap, or one whose extension the node filters out.
	MarkSkipped(ctx context.Context, id uuid.UUID, reason string) error
	// MarkFailed increments attempts and sets the final status: failed once
	// attempts reach maxAttempts, queued otherwise.
	MarkFailed(ctx context.Context, id uuid.UUID, errText string, maxAttempts int) (FileStatus, error)
	// RetryFailed moves every failed row of the node back to queued with a
	// cleared attempt counter; it returns how many rows changed.
	RetryFailed(ctx context.Context, nodeID uuid.UUID) (int, error)
	// Stats summarises the node's ledger for the panel's counters.
	Stats(ctx context.Context, nodeID uuid.UUID) (*Stats, error)

	GetState(ctx context.Context, nodeID uuid.UUID) (*NodeState, error)
	// TouchPoll stamps the node's last successful poll.
	TouchPoll(ctx context.Context, nodeID uuid.UUID, at time.Time) error
	PauseNode(ctx context.Context, nodeID uuid.UUID, reason string) error
	ClearPause(ctx context.Context, nodeID uuid.UUID) error
}

// Service is the drive application service: connector and account management,
// the OAuth exchange, folder browsing for the node panel, and the folder run
// the worker's drive nodes execute.
type Service interface {
	List(ctx context.Context) ([]*Connection, error)
	ListForProject(ctx context.Context, projectID uuid.UUID) ([]*Connection, error)
	Get(ctx context.Context, id uuid.UUID) (*Connection, error)
	Create(ctx context.Context, in CreateInput) (*Connection, error)
	Update(ctx context.Context, id uuid.UUID, in UpdateInput) (*Connection, error)
	Delete(ctx context.Context, id uuid.UUID) error
	Test(ctx context.Context, id uuid.UUID) (*TestResult, error)

	// ListAccounts returns the caller's own accounts.
	ListAccounts(ctx context.Context, userID uuid.UUID) ([]*UserAccount, error)
	// ConnectAccount stores a pasted token as the caller's account.
	ConnectAccount(ctx context.Context, userID uuid.UUID, name, token string) (*UserAccount, error)
	DeleteAccount(ctx context.Context, userID, id uuid.UUID) error
	// StartOAuth returns the consent URL for a new member account, or
	// ErrOAuthNotConfigured.
	StartOAuth(ctx context.Context, userID uuid.UUID, name string) (*OAuthStart, error)
	// StartConnectionOAuth returns the consent URL for an existing connector:
	// the administrator authorizes the dedicated account once, and the
	// callback stores its refresh token on the connector.
	StartConnectionOAuth(ctx context.Context, connectionID uuid.UUID) (*OAuthStart, error)
	// FinishOAuth exchanges the callback's code and stores the credential on
	// whichever row the signed state names.
	FinishOAuth(ctx context.Context, state, code string) (*OAuthResult, error)

	// Browse lists one folder for the node panel's folder picker.
	Browse(ctx context.Context, userID uuid.UUID, access Access, path string) ([]*Entry, error)
	// RunFolder is one drive node run: refresh the ledger from the provider,
	// then download and attach up to Portion files.
	RunFolder(ctx context.Context, in FolderRunInput) (*FolderRun, error)
	// Stats and State feed the node panel's counters and pause banner.
	Stats(ctx context.Context, nodeID uuid.UUID) (*Stats, error)
	State(ctx context.Context, nodeID uuid.UUID) (*NodeState, error)
	// Retry clears the failed rows of a node.
	Retry(ctx context.Context, nodeID uuid.UUID) (int, error)
}
