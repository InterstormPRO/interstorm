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

	sqlconndom "github.com/InterstormPRO/interstorm/services/api/internal/domain/sqlconn"
)

// sqlConnectionColumns is the list projection: every column a response can
// carry, plus whether a password is stored, and never the sealed password
// itself.
const sqlConnectionColumns = `id, project_id, name, engine, host, port, database_name, username,
	tls_mode, read_only, created_by, created_at, updated_at, (password_secret <> '') AS has_password`

// sqlConnectionColumnsWithSecret adds the sealed password. Only Get and the
// writes' RETURNING clause use it — the list never needs the ciphertext.
const sqlConnectionColumnsWithSecret = sqlConnectionColumns + `, password_secret`

// sqlConnectionRecord is the sqlx model of one sql_connections row. Fields the
// result set does not carry stay zero, so one struct serves both projections.
type sqlConnectionRecord struct {
	ID           string    `db:"id"`
	ProjectID    *string   `db:"project_id"`
	Name         string    `db:"name"`
	Engine       string    `db:"engine"`
	Host         string    `db:"host"`
	Port         int       `db:"port"`
	DatabaseName string    `db:"database_name"`
	Username     string    `db:"username"`
	TLSMode      string    `db:"tls_mode"`
	ReadOnly     bool      `db:"read_only"`
	CreatedBy    *string   `db:"created_by"`
	CreatedAt    time.Time `db:"created_at"`
	UpdatedAt    time.Time `db:"updated_at"`
	HasPassword  bool      `db:"has_password"`
	// PasswordSecret is the sealed password; present only in the Get shape.
	PasswordSecret *string `db:"password_secret"`
}

func sqlConnectionToEntity(r *sqlConnectionRecord) (*sqlconndom.Connection, error) {
	id, err := uuid.Parse(r.ID)
	if err != nil {
		return nil, fmt.Errorf("sql connection repo: parse id %q: %w", r.ID, err)
	}
	engine := sqlconndom.Engine(r.Engine)
	if !engine.Valid() {
		// The column carries a CHECK, so this can only mean the binary and
		// the schema disagree (an old row from a future version).
		return nil, fmt.Errorf("sql connection repo: stored engine %q is not supported by this build", r.Engine)
	}
	tls := sqlconndom.TLSMode(r.TLSMode)
	if !tls.Valid() {
		return nil, fmt.Errorf("sql connection repo: stored tls mode %q is not supported by this build", r.TLSMode)
	}
	var createdBy *uuid.UUID
	if r.CreatedBy != nil {
		creator, err := uuid.Parse(*r.CreatedBy)
		if err != nil {
			return nil, fmt.Errorf("sql connection repo: parse created_by %q: %w", *r.CreatedBy, err)
		}
		createdBy = &creator
	}
	var projectID *uuid.UUID
	if r.ProjectID != nil {
		owner, err := uuid.Parse(*r.ProjectID)
		if err != nil {
			return nil, fmt.Errorf("sql connection repo: parse project_id %q: %w", *r.ProjectID, err)
		}
		projectID = &owner
	}
	c := &sqlconndom.Connection{
		ID:          id,
		ProjectID:   projectID,
		Name:        r.Name,
		Engine:      engine,
		Host:        r.Host,
		Port:        r.Port,
		Database:    r.DatabaseName,
		Username:    r.Username,
		HasPassword: r.HasPassword,
		TLSMode:     tls,
		ReadOnly:    r.ReadOnly,
		CreatedBy:   createdBy,
		CreatedAt:   r.CreatedAt,
		UpdatedAt:   r.UpdatedAt,
	}
	if r.PasswordSecret != nil {
		c.PasswordSecret = *r.PasswordSecret
	}
	return c, nil
}

// writeSecret is the sealed password create always writes. The service always
// supplies it (an empty password seals to an empty string); the fallback keeps
// a hand-built Write from inserting NULL into a NOT NULL column.
func writeSecret(w sqlconndom.Write) string {
	if w.PasswordSecret == nil {
		return ""
	}
	return *w.PasswordSecret
}

// writeProjectID renders a connection's owning project for an INSERT; nil
// stays NULL, which is what makes the row workspace-wide.
func writeProjectID(w sqlconndom.Write) *string {
	if w.ProjectID == nil {
		return nil
	}
	id := w.ProjectID.String()
	return &id
}

// SQLConnectionRepository is the sqlx implementation of
// sqlconndom.Repository, operating on sql_connections and
// agent_sql_bindings (migration 000102).
type SQLConnectionRepository struct {
	db *sqlx.DB
}

// NewSQLConnectionRepository returns a new SQLConnectionRepository.
func NewSQLConnectionRepository(db *sqlx.DB) *SQLConnectionRepository {
	return &SQLConnectionRepository{db: db}
}

// ListConnections returns every workspace-wide connection ordered by name.
func (r *SQLConnectionRepository) ListConnections(ctx context.Context) ([]*sqlconndom.Connection, error) {
	return r.list(ctx, `project_id IS NULL`)
}

// ListConnectionsForProject returns the workspace connections plus the
// project's own, ordered by name.
func (r *SQLConnectionRepository) ListConnectionsForProject(ctx context.Context, projectID uuid.UUID) ([]*sqlconndom.Connection, error) {
	return r.list(ctx, `(project_id IS NULL OR project_id = $1)`, projectID)
}

func (r *SQLConnectionRepository) list(ctx context.Context, where string, args ...any) ([]*sqlconndom.Connection, error) {
	var recs []sqlConnectionRecord
	if err := r.db.SelectContext(ctx, &recs,
		`SELECT `+sqlConnectionColumns+` FROM sql_connections WHERE `+where+` ORDER BY lower(name), name`, args...); err != nil {
		return nil, fmt.Errorf("sql connection repo: list: %w", err)
	}
	out := make([]*sqlconndom.Connection, 0, len(recs))
	for i := range recs {
		c, err := sqlConnectionToEntity(&recs[i])
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// GetConnection returns one connection including its sealed password.
func (r *SQLConnectionRepository) GetConnection(ctx context.Context, id uuid.UUID) (*sqlconndom.Connection, error) {
	var rec sqlConnectionRecord
	err := r.db.GetContext(ctx, &rec,
		`SELECT `+sqlConnectionColumnsWithSecret+` FROM sql_connections WHERE id = $1`, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, sqlconndom.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("sql connection repo: get: %w", err)
	}
	return sqlConnectionToEntity(&rec)
}

// CreateConnection inserts a connection. Name uniqueness is the database's
// case-insensitive index, so two concurrent creates cannot both succeed.
func (r *SQLConnectionRepository) CreateConnection(ctx context.Context, w sqlconndom.Write, createdBy *uuid.UUID) (*sqlconndom.Connection, error) {
	var creator *string
	if createdBy != nil {
		id := createdBy.String()
		creator = &id
	}
	var rec sqlConnectionRecord
	err := r.db.QueryRowxContext(ctx, `
		INSERT INTO sql_connections
			(project_id, name, engine, host, port, database_name, username, password_secret, tls_mode, read_only, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, TRUE, $10)
		RETURNING `+sqlConnectionColumnsWithSecret,
		writeProjectID(w), w.Name, string(w.Engine), w.Host, w.Port, w.Database, w.Username, writeSecret(w), string(w.TLSMode), creator,
	).StructScan(&rec)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, sqlconndom.ErrNameTaken
		}
		return nil, fmt.Errorf("sql connection repo: create: %w", err)
	}
	return sqlConnectionToEntity(&rec)
}

// UpdateConnection overwrites every setting of the connection. A nil
// PasswordSecret keeps the stored password (COALESCE), which is what the edit
// form sends when the admin leaves the field untouched.
func (r *SQLConnectionRepository) UpdateConnection(ctx context.Context, id uuid.UUID, w sqlconndom.Write) (*sqlconndom.Connection, error) {
	var rec sqlConnectionRecord
	err := r.db.QueryRowxContext(ctx, `
		UPDATE sql_connections
		SET name = $2, engine = $3, host = $4, port = $5, database_name = $6, username = $7,
		    password_secret = COALESCE($8, password_secret), tls_mode = $9, updated_at = now()
		WHERE id = $1
		RETURNING `+sqlConnectionColumnsWithSecret,
		id, w.Name, string(w.Engine), w.Host, w.Port, w.Database, w.Username, w.PasswordSecret, string(w.TLSMode),
	).StructScan(&rec)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, sqlconndom.ErrNotFound
	}
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, sqlconndom.ErrNameTaken
		}
		return nil, fmt.Errorf("sql connection repo: update: %w", err)
	}
	return sqlConnectionToEntity(&rec)
}

// DeleteConnection removes the connection; its bindings follow by ON DELETE
// CASCADE.
func (r *SQLConnectionRepository) DeleteConnection(ctx context.Context, id uuid.UUID) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM sql_connections WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("sql connection repo: delete: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("sql connection repo: delete rows: %w", err)
	}
	if n == 0 {
		return sqlconndom.ErrNotFound
	}
	return nil
}

// ListAgentBindings returns every connection the agent is bound to.
func (r *SQLConnectionRepository) ListAgentBindings(ctx context.Context, agentID uuid.UUID) ([]*sqlconndom.Binding, error) {
	rows, err := r.db.QueryxContext(ctx, `
		SELECT b.agent_id, b.connection_id, c.name, c.engine, b.enabled, b.created_at
		FROM agent_sql_bindings b
		JOIN sql_connections c ON c.id = b.connection_id
		WHERE b.agent_id = $1
		ORDER BY lower(c.name), c.name`, agentID)
	if err != nil {
		return nil, fmt.Errorf("sql connection repo: list bindings: %w", err)
	}
	defer func() { _ = rows.Close() }()

	bindings := []*sqlconndom.Binding{}
	for rows.Next() {
		var (
			b      sqlconndom.Binding
			engine string
		)
		if err := rows.Scan(&b.AgentID, &b.ConnectionID, &b.Name, &engine, &b.Enabled, &b.CreatedAt); err != nil {
			return nil, fmt.Errorf("sql connection repo: scan binding: %w", err)
		}
		b.Engine = sqlconndom.Engine(engine)
		bindings = append(bindings, &b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sql connection repo: list bindings: %w", err)
	}
	return bindings, nil
}

// ReplaceAgentBindings makes connectionIDs the agent's exact set. One
// transaction, so a failure halfway cannot leave the agent bound to nothing.
func (r *SQLConnectionRepository) ReplaceAgentBindings(ctx context.Context, agentID uuid.UUID, connectionIDs []uuid.UUID) error {
	ids := make([]string, len(connectionIDs))
	for i, id := range connectionIDs {
		ids[i] = id.String()
	}

	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sql connection repo: bindings tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if len(ids) == 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM agent_sql_bindings WHERE agent_id = $1`, agentID); err != nil {
			return fmt.Errorf("sql connection repo: clear bindings: %w", err)
		}
		return tx.Commit()
	}

	if _, err := tx.ExecContext(ctx, `
		DELETE FROM agent_sql_bindings
		WHERE agent_id = $1 AND connection_id <> ALL($2::uuid[])`, agentID, ids); err != nil {
		return fmt.Errorf("sql connection repo: remove stale bindings: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO agent_sql_bindings (agent_id, connection_id, enabled)
		SELECT $1, connection_id, TRUE FROM unnest($2::uuid[]) AS connection_id
		ON CONFLICT (agent_id, connection_id) DO UPDATE SET enabled = TRUE`, agentID, ids); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			return sqlconndom.ErrUnknownConnection
		}
		return fmt.Errorf("sql connection repo: add bindings: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("sql connection repo: bindings commit: %w", err)
	}
	return nil
}

// BoundConnectionIDs returns the enabled connections an agent may query.
func (r *SQLConnectionRepository) BoundConnectionIDs(ctx context.Context, agentID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	if err := r.db.SelectContext(ctx, &ids, `
		SELECT connection_id FROM agent_sql_bindings
		WHERE agent_id = $1 AND enabled
		ORDER BY connection_id`, agentID); err != nil {
		return nil, fmt.Errorf("sql connection repo: bound connections: %w", err)
	}
	return ids, nil
}

// GetBoundConnection returns one connection if, and only if, the binding
// between it and the agent exists and is enabled. The EXISTS clause is the
// whole authorization check, and it lets the projection stay the same one
// every other read uses; a missing connection and an unbound one are one
// answer on purpose.
func (r *SQLConnectionRepository) GetBoundConnection(ctx context.Context, agentID, connectionID uuid.UUID) (*sqlconndom.Connection, error) {
	var rec sqlConnectionRecord
	err := r.db.GetContext(ctx, &rec, `
		SELECT `+sqlConnectionColumnsWithSecret+`
		FROM sql_connections
		WHERE id = $1 AND EXISTS (
			SELECT 1 FROM agent_sql_bindings b
			WHERE b.connection_id = sql_connections.id AND b.agent_id = $2 AND b.enabled
		)`, connectionID, agentID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, sqlconndom.ErrNotBound
	}
	if err != nil {
		return nil, fmt.Errorf("sql connection repo: get bound connection: %w", err)
	}
	return sqlConnectionToEntity(&rec)
}
