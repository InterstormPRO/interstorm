package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"

	drivedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/drive"
)

// driveFileColumnsPrefixed is driveFileColumns qualified with the alias the
// claim query's RETURNING clause needs.
const driveFileColumnsPrefixed = `f.id, f.node_id, f.project_id, f.provider_file_id, f.provider_path,
	f.file_name, f.checksum, f.size_bytes, f.status, f.attempts, f.run_id,
	f.task_attachment_id, f.last_error, f.first_seen_at, f.updated_at`

// driveConnectionColumns is the connector projection. The sealed credential is
// part of it because every read of a connector is about to use it (or has to
// say whether one is stored); the service clears it before a value leaves the
// process.
const driveConnectionColumns = `id, project_id, provider, name, credential_kind, credential_secret,
	account_login, token_expires_at, status, created_by, created_at, updated_at`

// driveAccountColumns is the same for a per-member account.
const driveAccountColumns = `id, user_id, provider, name, credential_kind, credential_secret,
	account_login, token_expires_at, status, created_at, updated_at`

// driveFileColumns is the ledger projection.
const driveFileColumns = `id, node_id, project_id, provider_file_id, provider_path, file_name, checksum,
	size_bytes, status, attempts, run_id, task_attachment_id, last_error, first_seen_at, updated_at`

type driveConnectionRecord struct {
	ID               string     `db:"id"`
	ProjectID        *string    `db:"project_id"`
	Provider         string     `db:"provider"`
	Name             string     `db:"name"`
	CredentialKind   string     `db:"credential_kind"`
	CredentialSecret string     `db:"credential_secret"`
	AccountLogin     string     `db:"account_login"`
	TokenExpiresAt   *time.Time `db:"token_expires_at"`
	Status           string     `db:"status"`
	CreatedBy        *string    `db:"created_by"`
	CreatedAt        time.Time  `db:"created_at"`
	UpdatedAt        time.Time  `db:"updated_at"`
}

type driveAccountRecord struct {
	ID               string     `db:"id"`
	UserID           string     `db:"user_id"`
	Provider         string     `db:"provider"`
	Name             string     `db:"name"`
	CredentialKind   string     `db:"credential_kind"`
	CredentialSecret string     `db:"credential_secret"`
	AccountLogin     string     `db:"account_login"`
	TokenExpiresAt   *time.Time `db:"token_expires_at"`
	Status           string     `db:"status"`
	CreatedAt        time.Time  `db:"created_at"`
	UpdatedAt        time.Time  `db:"updated_at"`
}

type driveFileRecord struct {
	ID               string    `db:"id"`
	NodeID           string    `db:"node_id"`
	ProjectID        string    `db:"project_id"`
	ProviderFileID   string    `db:"provider_file_id"`
	ProviderPath     string    `db:"provider_path"`
	FileName         string    `db:"file_name"`
	Checksum         string    `db:"checksum"`
	SizeBytes        int64     `db:"size_bytes"`
	Status           string    `db:"status"`
	Attempts         int       `db:"attempts"`
	RunID            *string   `db:"run_id"`
	TaskAttachmentID *string   `db:"task_attachment_id"`
	LastError        string    `db:"last_error"`
	FirstSeenAt      time.Time `db:"first_seen_at"`
	UpdatedAt        time.Time `db:"updated_at"`
}

func driveConnectionToEntity(r *driveConnectionRecord) (*drivedom.Connection, error) {
	id, err := uuid.Parse(r.ID)
	if err != nil {
		return nil, fmt.Errorf("drive repo: parse connection id %q: %w", r.ID, err)
	}
	provider := drivedom.Provider(r.Provider)
	if !provider.Valid() {
		return nil, fmt.Errorf("drive repo: stored provider %q is not supported by this build", r.Provider)
	}
	kind := drivedom.CredentialKind(r.CredentialKind)
	if !kind.Valid() {
		return nil, fmt.Errorf("drive repo: stored credential kind %q is not supported by this build", r.CredentialKind)
	}
	projectID, err := optionalParsedUUID(r.ProjectID, "project_id")
	if err != nil {
		return nil, err
	}
	createdBy, err := optionalParsedUUID(r.CreatedBy, "created_by")
	if err != nil {
		return nil, err
	}
	return &drivedom.Connection{
		ID:               id,
		ProjectID:        projectID,
		Provider:         provider,
		Name:             r.Name,
		CredentialKind:   kind,
		CredentialSecret: r.CredentialSecret,
		HasCredential:    r.CredentialSecret != "",
		AccountLogin:     r.AccountLogin,
		TokenExpiresAt:   r.TokenExpiresAt,
		Status:           drivedom.Status(r.Status),
		CreatedBy:        createdBy,
		CreatedAt:        r.CreatedAt,
		UpdatedAt:        r.UpdatedAt,
	}, nil
}

func driveAccountToEntity(r *driveAccountRecord) (*drivedom.UserAccount, error) {
	id, err := uuid.Parse(r.ID)
	if err != nil {
		return nil, fmt.Errorf("drive repo: parse account id %q: %w", r.ID, err)
	}
	userID, err := uuid.Parse(r.UserID)
	if err != nil {
		return nil, fmt.Errorf("drive repo: parse user_id %q: %w", r.UserID, err)
	}
	provider := drivedom.Provider(r.Provider)
	if !provider.Valid() {
		return nil, fmt.Errorf("drive repo: stored provider %q is not supported by this build", r.Provider)
	}
	return &drivedom.UserAccount{
		ID:               id,
		UserID:           userID,
		Provider:         provider,
		Name:             r.Name,
		CredentialKind:   drivedom.CredentialKind(r.CredentialKind),
		CredentialSecret: r.CredentialSecret,
		HasCredential:    r.CredentialSecret != "",
		AccountLogin:     r.AccountLogin,
		TokenExpiresAt:   r.TokenExpiresAt,
		Status:           drivedom.Status(r.Status),
		CreatedAt:        r.CreatedAt,
		UpdatedAt:        r.UpdatedAt,
	}, nil
}

func driveFileToEntity(r *driveFileRecord) (*drivedom.LedgerFile, error) {
	id, err := uuid.Parse(r.ID)
	if err != nil {
		return nil, fmt.Errorf("drive repo: parse file id %q: %w", r.ID, err)
	}
	nodeID, err := uuid.Parse(r.NodeID)
	if err != nil {
		return nil, fmt.Errorf("drive repo: parse node_id %q: %w", r.NodeID, err)
	}
	projectID, err := uuid.Parse(r.ProjectID)
	if err != nil {
		return nil, fmt.Errorf("drive repo: parse project_id %q: %w", r.ProjectID, err)
	}
	runID, err := optionalParsedUUID(r.RunID, "run_id")
	if err != nil {
		return nil, err
	}
	attachmentID, err := optionalParsedUUID(r.TaskAttachmentID, "task_attachment_id")
	if err != nil {
		return nil, err
	}
	return &drivedom.LedgerFile{
		ID:               id,
		NodeID:           nodeID,
		ProjectID:        projectID,
		ProviderFileID:   r.ProviderFileID,
		ProviderPath:     r.ProviderPath,
		FileName:         r.FileName,
		Checksum:         r.Checksum,
		SizeBytes:        r.SizeBytes,
		Status:           drivedom.FileStatus(r.Status),
		Attempts:         r.Attempts,
		RunID:            runID,
		TaskAttachmentID: attachmentID,
		LastError:        r.LastError,
		FirstSeenAt:      r.FirstSeenAt,
		UpdatedAt:        r.UpdatedAt,
	}, nil
}

// optionalParsedUUID parses a nullable uuid column.
func optionalParsedUUID(value *string, column string) (*uuid.UUID, error) {
	if value == nil {
		return nil, nil
	}
	parsed, err := uuid.Parse(*value)
	if err != nil {
		return nil, fmt.Errorf("drive repo: parse %s %q: %w", column, *value, err)
	}
	return &parsed, nil
}

func driveOptionalString(value *uuid.UUID) *string {
	if value == nil {
		return nil
	}
	rendered := value.String()
	return &rendered
}

// DriveRepository is the sqlx implementation of drivedom.Repository (migration
// 000115).
type DriveRepository struct {
	db *sqlx.DB
}

// NewDriveRepository returns a new DriveRepository.
func NewDriveRepository(db *sqlx.DB) *DriveRepository {
	return &DriveRepository{db: db}
}

// ListConnections returns every workspace-wide connector, ordered by name.
func (r *DriveRepository) ListConnections(ctx context.Context) ([]*drivedom.Connection, error) {
	return r.listConnections(ctx, `project_id IS NULL`)
}

// ListConnectionsForProject returns the workspace connectors plus the project's
// own, ordered by name.
func (r *DriveRepository) ListConnectionsForProject(ctx context.Context, projectID uuid.UUID) ([]*drivedom.Connection, error) {
	return r.listConnections(ctx, `(project_id IS NULL OR project_id = $1)`, projectID)
}

func (r *DriveRepository) listConnections(ctx context.Context, where string, args ...any) ([]*drivedom.Connection, error) {
	var recs []driveConnectionRecord
	if err := r.db.SelectContext(ctx, &recs,
		`SELECT `+driveConnectionColumns+` FROM drive_connections WHERE `+where+` ORDER BY lower(name), name`, args...); err != nil {
		return nil, fmt.Errorf("drive repo: list connections: %w", err)
	}
	out := make([]*drivedom.Connection, 0, len(recs))
	for i := range recs {
		conn, err := driveConnectionToEntity(&recs[i])
		if err != nil {
			return nil, err
		}
		out = append(out, conn)
	}
	return out, nil
}

// GetConnection returns one connector including its sealed credential.
func (r *DriveRepository) GetConnection(ctx context.Context, id uuid.UUID) (*drivedom.Connection, error) {
	var rec driveConnectionRecord
	err := r.db.GetContext(ctx, &rec,
		`SELECT `+driveConnectionColumns+` FROM drive_connections WHERE id = $1`, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, drivedom.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("drive repo: get connection: %w", err)
	}
	return driveConnectionToEntity(&rec)
}

// CreateConnection inserts a connector. Name uniqueness is the database's
// per-scope case-insensitive index, so two concurrent creates cannot both
// succeed.
func (r *DriveRepository) CreateConnection(ctx context.Context, w drivedom.Write, createdBy *uuid.UUID) (*drivedom.Connection, error) {
	var rec driveConnectionRecord
	err := r.db.QueryRowxContext(ctx, `
		INSERT INTO drive_connections
			(project_id, provider, name, credential_kind, credential_secret, account_login,
			 token_expires_at, status, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING `+driveConnectionColumns,
		driveOptionalString(w.ProjectID), string(w.Provider), w.Name, string(w.CredentialKind),
		driveSecretOrEmpty(w.CredentialSecret), w.AccountLogin, w.TokenExpiresAt, string(w.Status),
		driveOptionalString(createdBy),
	).StructScan(&rec)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, drivedom.ErrNameTaken
		}
		return nil, fmt.Errorf("drive repo: create connection: %w", err)
	}
	return driveConnectionToEntity(&rec)
}

// UpdateConnection writes the merged row; a nil CredentialSecret keeps the
// stored one, which is what the edit form sends when the token is left alone.
func (r *DriveRepository) UpdateConnection(ctx context.Context, id uuid.UUID, w drivedom.Write) (*drivedom.Connection, error) {
	var rec driveConnectionRecord
	err := r.db.QueryRowxContext(ctx, `
		UPDATE drive_connections
		SET name = $2,
		    credential_kind = $3,
		    credential_secret = COALESCE($4, credential_secret),
		    account_login = $5,
		    token_expires_at = $6,
		    status = $7,
		    updated_at = now()
		WHERE id = $1
		RETURNING `+driveConnectionColumns,
		id, w.Name, string(w.CredentialKind), w.CredentialSecret, w.AccountLogin, w.TokenExpiresAt, string(w.Status),
	).StructScan(&rec)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, drivedom.ErrNotFound
	}
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, drivedom.ErrNameTaken
		}
		return nil, fmt.Errorf("drive repo: update connection: %w", err)
	}
	return driveConnectionToEntity(&rec)
}

// DeleteConnection removes the connector. Ledger rows are per node and stay: a
// node that lost its connector reports the missing connector, which is the
// actionable state.
func (r *DriveRepository) DeleteConnection(ctx context.Context, id uuid.UUID) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM drive_connections WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("drive repo: delete connection: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("drive repo: delete rows: %w", err)
	}
	if affected == 0 {
		return drivedom.ErrNotFound
	}
	return nil
}

// SetConnectionStatus flips a connector active/revoked.
func (r *DriveRepository) SetConnectionStatus(ctx context.Context, id uuid.UUID, status drivedom.Status) error {
	if _, err := r.db.ExecContext(ctx,
		`UPDATE drive_connections SET status = $2, updated_at = now() WHERE id = $1`, id, string(status)); err != nil {
		return fmt.Errorf("drive repo: set connection status: %w", err)
	}
	return nil
}

// ListUserAccounts returns the member's own accounts, ordered by name.
func (r *DriveRepository) ListUserAccounts(ctx context.Context, userID uuid.UUID) ([]*drivedom.UserAccount, error) {
	var recs []driveAccountRecord
	if err := r.db.SelectContext(ctx, &recs,
		`SELECT `+driveAccountColumns+` FROM drive_user_accounts WHERE user_id = $1 ORDER BY lower(name), name`, userID); err != nil {
		return nil, fmt.Errorf("drive repo: list accounts: %w", err)
	}
	out := make([]*drivedom.UserAccount, 0, len(recs))
	for i := range recs {
		account, err := driveAccountToEntity(&recs[i])
		if err != nil {
			return nil, err
		}
		out = append(out, account)
	}
	return out, nil
}

// GetUserAccount returns one account including its sealed credential.
func (r *DriveRepository) GetUserAccount(ctx context.Context, id uuid.UUID) (*drivedom.UserAccount, error) {
	var rec driveAccountRecord
	err := r.db.GetContext(ctx, &rec,
		`SELECT `+driveAccountColumns+` FROM drive_user_accounts WHERE id = $1`, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, drivedom.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("drive repo: get account: %w", err)
	}
	return driveAccountToEntity(&rec)
}

// CreateUserAccount inserts one member account.
func (r *DriveRepository) CreateUserAccount(ctx context.Context, w drivedom.AccountWrite) (*drivedom.UserAccount, error) {
	var rec driveAccountRecord
	err := r.db.QueryRowxContext(ctx, `
		INSERT INTO drive_user_accounts
			(user_id, provider, name, credential_kind, credential_secret, account_login, token_expires_at, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING `+driveAccountColumns,
		w.UserID, string(w.Provider), w.Name, string(w.CredentialKind), driveSecretOrEmpty(w.CredentialSecret),
		w.AccountLogin, w.TokenExpiresAt, string(w.Status),
	).StructScan(&rec)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, drivedom.ErrNameTaken
		}
		return nil, fmt.Errorf("drive repo: create account: %w", err)
	}
	return driveAccountToEntity(&rec)
}

// UpdateUserAccount writes the merged account row.
func (r *DriveRepository) UpdateUserAccount(ctx context.Context, id uuid.UUID, w drivedom.AccountWrite) (*drivedom.UserAccount, error) {
	var rec driveAccountRecord
	err := r.db.QueryRowxContext(ctx, `
		UPDATE drive_user_accounts
		SET name = $2,
		    credential_kind = $3,
		    credential_secret = COALESCE($4, credential_secret),
		    account_login = $5,
		    token_expires_at = $6,
		    status = $7,
		    updated_at = now()
		WHERE id = $1
		RETURNING `+driveAccountColumns,
		id, w.Name, string(w.CredentialKind), w.CredentialSecret, w.AccountLogin, w.TokenExpiresAt, string(w.Status),
	).StructScan(&rec)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, drivedom.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("drive repo: update account: %w", err)
	}
	return driveAccountToEntity(&rec)
}

// DeleteUserAccount removes one member account.
func (r *DriveRepository) DeleteUserAccount(ctx context.Context, id uuid.UUID) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM drive_user_accounts WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("drive repo: delete account: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("drive repo: delete account rows: %w", err)
	}
	if affected == 0 {
		return drivedom.ErrNotFound
	}
	return nil
}

// SetUserAccountStatus flips an account active/revoked.
func (r *DriveRepository) SetUserAccountStatus(ctx context.Context, id uuid.UUID, status drivedom.Status) error {
	if _, err := r.db.ExecContext(ctx,
		`UPDATE drive_user_accounts SET status = $2, updated_at = now() WHERE id = $1`, id, string(status)); err != nil {
		return fmt.Errorf("drive repo: set account status: %w", err)
	}
	return nil
}

// InsertFiles records the files the walk found, skipping the ledger's existing
// (node, file, checksum) triples, and returns how many rows were new.
func (r *DriveRepository) InsertFiles(ctx context.Context, nodeID, projectID uuid.UUID, status drivedom.FileStatus, files []drivedom.NewFile) (int, error) {
	if len(files) == 0 {
		return 0, nil
	}
	ids := make([]string, len(files))
	providerIDs := make([]string, len(files))
	paths := make([]string, len(files))
	names := make([]string, len(files))
	checksums := make([]string, len(files))
	sizes := make([]int64, len(files))
	for i, file := range files {
		ids[i] = uuid.New().String()
		providerIDs[i] = file.ProviderFileID
		paths[i] = file.ProviderPath
		names[i] = file.FileName
		checksums[i] = file.Checksum
		sizes[i] = file.SizeBytes
	}
	var inserted int
	if err := r.db.QueryRowxContext(ctx, `
		WITH input AS (
			SELECT * FROM unnest($1::uuid[], $2::text[], $3::text[], $4::text[], $5::text[], $6::bigint[])
				AS t(id, provider_file_id, provider_path, file_name, checksum, size_bytes)
		), added AS (
			INSERT INTO automation_drive_files
				(id, node_id, project_id, provider_file_id, provider_path, file_name, checksum, size_bytes, status)
			SELECT id, $7, $8, provider_file_id, provider_path, file_name, checksum, size_bytes, $9
			FROM input
			ON CONFLICT (node_id, provider_file_id, checksum) DO NOTHING
			RETURNING 1
		) SELECT count(*) FROM added`,
		ids, providerIDs, paths, names, checksums, sizes, nodeID, projectID, string(status),
	).Scan(&inserted); err != nil {
		return 0, fmt.Errorf("drive repo: insert files: %w", err)
	}
	return inserted, nil
}

// MarkMissingSkipped parks the node's queued/running rows that are not in keep:
// files deleted or renamed in the provider.
func (r *DriveRepository) MarkMissingSkipped(ctx context.Context, nodeID uuid.UUID, keep []string, reason string) (int, error) {
	if keep == nil {
		keep = []string{}
	}
	res, err := r.db.ExecContext(ctx, `
		UPDATE automation_drive_files
		SET status = 'skipped', last_error = $3, run_id = NULL, updated_at = now()
		WHERE node_id = $1 AND status IN ('queued', 'running')
		  AND NOT (provider_file_id = ANY($2::text[]))`, nodeID, keep, reason)
	if err != nil {
		return 0, fmt.Errorf("drive repo: mark missing: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("drive repo: mark missing rows: %w", err)
	}
	return int(affected), nil
}

// CountFiles reports how many rows the node has in one state.
func (r *DriveRepository) CountFiles(ctx context.Context, nodeID uuid.UUID, status drivedom.FileStatus) (int, error) {
	var count int
	if err := r.db.GetContext(ctx, &count,
		`SELECT count(*) FROM automation_drive_files WHERE node_id = $1 AND status = $2`, nodeID, string(status)); err != nil {
		return 0, fmt.Errorf("drive repo: count files: %w", err)
	}
	return count, nil
}

// ClaimFiles takes the oldest runnable rows for this run. FOR UPDATE SKIP LOCKED
// keeps two replicas from processing the same file when a scheduled poll and a
// cron-run action overlap.
func (r *DriveRepository) ClaimFiles(ctx context.Context, nodeID, runID uuid.UUID, limit, maxAttempts int) ([]*drivedom.LedgerFile, error) {
	var recs []driveFileRecord
	if err := r.db.SelectContext(ctx, &recs, `
		WITH due AS (
			SELECT id FROM automation_drive_files
			WHERE node_id = $1
			  AND (status = 'queued' OR (status = 'running' AND run_id IS NULL) OR (status = 'failed' AND attempts < $3))
			ORDER BY first_seen_at, id
			LIMIT $4
			FOR UPDATE SKIP LOCKED
		)
		UPDATE automation_drive_files f
		SET status = 'running', run_id = $2, updated_at = now()
		FROM due
		WHERE f.id = due.id
		RETURNING `+driveFileColumnsPrefixed,
		nodeID, runID, maxAttempts, limit); err != nil {
		return nil, fmt.Errorf("drive repo: claim files: %w", err)
	}
	out := make([]*drivedom.LedgerFile, 0, len(recs))
	for i := range recs {
		file, err := driveFileToEntity(&recs[i])
		if err != nil {
			return nil, err
		}
		out = append(out, file)
	}
	return out, nil
}

// MarkProcessed records a successful attach.
func (r *DriveRepository) MarkProcessed(ctx context.Context, id, attachmentID uuid.UUID) error {
	if _, err := r.db.ExecContext(ctx, `
		UPDATE automation_drive_files
		SET status = 'processed', task_attachment_id = $2, last_error = '', run_id = NULL, updated_at = now()
		WHERE id = $1`, id, attachmentID); err != nil {
		return fmt.Errorf("drive repo: mark processed: %w", err)
	}
	return nil
}

// ReleaseRun returns the rows a run claimed but never finished to the queue.
func (r *DriveRepository) ReleaseRun(ctx context.Context, runID uuid.UUID, reason string) error {
	if _, err := r.db.ExecContext(ctx, `
		UPDATE automation_drive_files
		SET status = 'queued', run_id = NULL, last_error = $2, updated_at = now()
		WHERE run_id = $1 AND status = 'running'`, runID, reason); err != nil {
		return fmt.Errorf("drive repo: release run: %w", err)
	}
	return nil
}

// MarkSkipped parks one row with a reason.
func (r *DriveRepository) MarkSkipped(ctx context.Context, id uuid.UUID, reason string) error {
	if _, err := r.db.ExecContext(ctx, `
		UPDATE automation_drive_files
		SET status = 'skipped', last_error = $2, run_id = NULL, updated_at = now()
		WHERE id = $1`, id, reason); err != nil {
		return fmt.Errorf("drive repo: mark skipped: %w", err)
	}
	return nil
}

// MarkFailed counts one attempt and moves the row back to queued or to failed
// once the budget is spent.
func (r *DriveRepository) MarkFailed(ctx context.Context, id uuid.UUID, errText string, maxAttempts int) (drivedom.FileStatus, error) {
	var status string
	if err := r.db.QueryRowxContext(ctx, `
		UPDATE automation_drive_files
		SET attempts = attempts + 1,
		    status = CASE WHEN attempts + 1 >= $2 THEN 'failed' ELSE 'queued' END,
		    last_error = $3,
		    run_id = NULL,
		    updated_at = now()
		WHERE id = $1
		RETURNING status`, id, maxAttempts, errText).Scan(&status); err != nil {
		return "", fmt.Errorf("drive repo: mark failed: %w", err)
	}
	return drivedom.FileStatus(status), nil
}

// RetryFailed moves every failed row of the node back to queued with a cleared
// attempt counter.
func (r *DriveRepository) RetryFailed(ctx context.Context, nodeID uuid.UUID) (int, error) {
	res, err := r.db.ExecContext(ctx, `
		UPDATE automation_drive_files
		SET status = 'queued', attempts = 0, last_error = '', updated_at = now()
		WHERE node_id = $1 AND status = 'failed'`, nodeID)
	if err != nil {
		return 0, fmt.Errorf("drive repo: retry failed: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("drive repo: retry rows: %w", err)
	}
	return int(affected), nil
}

// Stats summarises one node's ledger.
func (r *DriveRepository) Stats(ctx context.Context, nodeID uuid.UUID) (*drivedom.Stats, error) {
	var row struct {
		Queued    int `db:"queued"`
		Processed int `db:"processed"`
		Failed    int `db:"failed"`
		Skipped   int `db:"skipped"`
	}
	if err := r.db.GetContext(ctx, &row, `
		SELECT
			count(*) FILTER (WHERE status = 'queued')    AS queued,
			count(*) FILTER (WHERE status = 'processed') AS processed,
			count(*) FILTER (WHERE status = 'failed')    AS failed,
			count(*) FILTER (WHERE status = 'skipped')   AS skipped
		FROM automation_drive_files WHERE node_id = $1`, nodeID); err != nil {
		return nil, fmt.Errorf("drive repo: stats: %w", err)
	}
	return &drivedom.Stats{Queued: row.Queued, Processed: row.Processed, Failed: row.Failed, Skipped: row.Skipped}, nil
}

// GetState returns the node's pause and poll state; a node that never polled has
// no row, which is an empty state rather than an error.
func (r *DriveRepository) GetState(ctx context.Context, nodeID uuid.UUID) (*drivedom.NodeState, error) {
	var row struct {
		LastPollAt          *time.Time `db:"last_poll_at"`
		ConsecutiveFailures int        `db:"consecutive_failures"`
		PausedReason        string     `db:"paused_reason"`
		PausedAt            *time.Time `db:"paused_at"`
	}
	err := r.db.GetContext(ctx, &row, `
		SELECT last_poll_at, consecutive_failures, paused_reason, paused_at
		FROM automation_drive_states WHERE node_id = $1`, nodeID)
	if errors.Is(err, sql.ErrNoRows) {
		return &drivedom.NodeState{NodeID: nodeID}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("drive repo: get state: %w", err)
	}
	return &drivedom.NodeState{
		NodeID:              nodeID,
		LastPollAt:          row.LastPollAt,
		ConsecutiveFailures: row.ConsecutiveFailures,
		PausedReason:        row.PausedReason,
		PausedAt:            row.PausedAt,
	}, nil
}

// TouchPoll stamps the node's last successful poll and clears the failure
// counter.
func (r *DriveRepository) TouchPoll(ctx context.Context, nodeID uuid.UUID, at time.Time) error {
	if _, err := r.db.ExecContext(ctx, `
		INSERT INTO automation_drive_states (node_id, last_poll_at, consecutive_failures)
		VALUES ($1, $2, 0)
		ON CONFLICT (node_id) DO UPDATE SET last_poll_at = EXCLUDED.last_poll_at, consecutive_failures = 0`,
		nodeID, at); err != nil {
		return fmt.Errorf("drive repo: touch poll: %w", err)
	}
	return nil
}

// PauseNode records why the node stopped; the reason is what the panel shows.
func (r *DriveRepository) PauseNode(ctx context.Context, nodeID uuid.UUID, reason string) error {
	if _, err := r.db.ExecContext(ctx, `
		INSERT INTO automation_drive_states (node_id, consecutive_failures, paused_reason, paused_at)
		VALUES ($1, 1, $2, now())
		ON CONFLICT (node_id) DO UPDATE
		SET consecutive_failures = automation_drive_states.consecutive_failures + 1,
		    paused_reason = EXCLUDED.paused_reason,
		    paused_at = now()`, nodeID, reason); err != nil {
		return fmt.Errorf("drive repo: pause node: %w", err)
	}
	return nil
}

// ClearPause resumes the node.
func (r *DriveRepository) ClearPause(ctx context.Context, nodeID uuid.UUID) error {
	if _, err := r.db.ExecContext(ctx, `
		INSERT INTO automation_drive_states (node_id, consecutive_failures)
		VALUES ($1, 0)
		ON CONFLICT (node_id) DO UPDATE
		SET consecutive_failures = 0, paused_reason = '', paused_at = NULL`, nodeID); err != nil {
		return fmt.Errorf("drive repo: clear pause: %w", err)
	}
	return nil
}

// driveSecretOrEmpty renders the sealed credential a create always writes: the
// column is NOT NULL, and an oauth row is legitimately empty between its create
// and the consent callback.
func driveSecretOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
