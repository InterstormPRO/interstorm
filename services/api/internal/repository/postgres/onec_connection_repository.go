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

	onecdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/onec"
)

// onecConnectionColumns is the list projection: every column a response can
// carry, plus whether a password is stored, and never the sealed password
// itself.
const onecConnectionColumns = `id, project_id, name, url, database_name, username,
	read_only, created_by, created_at, updated_at, (password_secret <> '') AS has_password`

// onecConnectionColumnsWithSecret adds the sealed password. Only Get and the
// writes' RETURNING clause use it.
const onecConnectionColumnsWithSecret = onecConnectionColumns + `, password_secret`

// onecConnectionRecord is the sqlx model of one onec_connections row.
type onecConnectionRecord struct {
	ID           string    `db:"id"`
	ProjectID    *string   `db:"project_id"`
	Name         string    `db:"name"`
	URL          string    `db:"url"`
	DatabaseName string    `db:"database_name"`
	Username     string    `db:"username"`
	ReadOnly     bool      `db:"read_only"`
	CreatedBy    *string   `db:"created_by"`
	CreatedAt    time.Time `db:"created_at"`
	UpdatedAt    time.Time `db:"updated_at"`
	HasPassword  bool      `db:"has_password"`
	// PasswordSecret is the sealed password; present only in the Get shape.
	PasswordSecret *string `db:"password_secret"`
}

func onecConnectionToEntity(r *onecConnectionRecord) (*onecdom.Connection, error) {
	id, err := uuid.Parse(r.ID)
	if err != nil {
		return nil, fmt.Errorf("onec connection repo: parse id %q: %w", r.ID, err)
	}
	var createdBy *uuid.UUID
	if r.CreatedBy != nil {
		creator, err := uuid.Parse(*r.CreatedBy)
		if err != nil {
			return nil, fmt.Errorf("onec connection repo: parse created_by %q: %w", *r.CreatedBy, err)
		}
		createdBy = &creator
	}
	var projectID *uuid.UUID
	if r.ProjectID != nil {
		owner, err := uuid.Parse(*r.ProjectID)
		if err != nil {
			return nil, fmt.Errorf("onec connection repo: parse project_id %q: %w", *r.ProjectID, err)
		}
		projectID = &owner
	}
	c := &onecdom.Connection{
		ID:          id,
		ProjectID:   projectID,
		Name:        r.Name,
		URL:         r.URL,
		Database:    r.DatabaseName,
		Username:    r.Username,
		HasPassword: r.HasPassword,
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

// writeOnecSecret is the sealed password create always writes; the fallback
// keeps a hand-built Write from inserting NULL into a NOT NULL column.
func writeOnecSecret(w onecdom.Write) string {
	if w.PasswordSecret == nil {
		return ""
	}
	return *w.PasswordSecret
}

// writeOnecProjectID renders a connection's owning project for an INSERT; nil
// stays NULL, which is what makes the row workspace-wide.
func writeOnecProjectID(w onecdom.Write) *string {
	if w.ProjectID == nil {
		return nil
	}
	id := w.ProjectID.String()
	return &id
}

// OnecConnectionRepository is the sqlx implementation of
// onecdom.Repository, operating on onec_connections and agent_onec_bindings
// (migration 000104).
type OnecConnectionRepository struct {
	db *sqlx.DB
}

// NewOnecConnectionRepository returns a new OnecConnectionRepository.
func NewOnecConnectionRepository(db *sqlx.DB) *OnecConnectionRepository {
	return &OnecConnectionRepository{db: db}
}

// ListConnections returns every workspace-wide connection ordered by name.
func (r *OnecConnectionRepository) ListConnections(ctx context.Context) ([]*onecdom.Connection, error) {
	return r.list(ctx, `project_id IS NULL`)
}

// ListConnectionsForProject returns the workspace connections plus the
// project's own, ordered by name.
func (r *OnecConnectionRepository) ListConnectionsForProject(ctx context.Context, projectID uuid.UUID) ([]*onecdom.Connection, error) {
	return r.list(ctx, `(project_id IS NULL OR project_id = $1)`, projectID)
}

func (r *OnecConnectionRepository) list(ctx context.Context, where string, args ...any) ([]*onecdom.Connection, error) {
	var recs []onecConnectionRecord
	if err := r.db.SelectContext(ctx, &recs,
		`SELECT `+onecConnectionColumns+` FROM onec_connections WHERE `+where+` ORDER BY lower(name), name`, args...); err != nil {
		return nil, fmt.Errorf("onec connection repo: list: %w", err)
	}
	out := make([]*onecdom.Connection, 0, len(recs))
	for i := range recs {
		c, err := onecConnectionToEntity(&recs[i])
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// GetConnection returns one connection including its sealed password.
func (r *OnecConnectionRepository) GetConnection(ctx context.Context, id uuid.UUID) (*onecdom.Connection, error) {
	var rec onecConnectionRecord
	err := r.db.GetContext(ctx, &rec,
		`SELECT `+onecConnectionColumnsWithSecret+` FROM onec_connections WHERE id = $1`, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, onecdom.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("onec connection repo: get: %w", err)
	}
	return onecConnectionToEntity(&rec)
}

// CreateConnection inserts a connection. Name uniqueness is the database's
// case-insensitive index, so two concurrent creates cannot both succeed.
func (r *OnecConnectionRepository) CreateConnection(ctx context.Context, w onecdom.Write, createdBy *uuid.UUID) (*onecdom.Connection, error) {
	var creator *string
	if createdBy != nil {
		id := createdBy.String()
		creator = &id
	}
	var rec onecConnectionRecord
	err := r.db.QueryRowxContext(ctx, `
		INSERT INTO onec_connections
			(project_id, name, url, database_name, username, password_secret, read_only, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, TRUE, $7)
		RETURNING `+onecConnectionColumnsWithSecret,
		writeOnecProjectID(w), w.Name, w.URL, w.Database, w.Username, writeOnecSecret(w), creator,
	).StructScan(&rec)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, onecdom.ErrNameTaken
		}
		return nil, fmt.Errorf("onec connection repo: create: %w", err)
	}
	return onecConnectionToEntity(&rec)
}

// UpdateConnection overwrites every setting of the connection. A nil
// PasswordSecret keeps the stored password (COALESCE), which is what the edit
// form sends when the admin leaves the field untouched.
func (r *OnecConnectionRepository) UpdateConnection(ctx context.Context, id uuid.UUID, w onecdom.Write) (*onecdom.Connection, error) {
	var rec onecConnectionRecord
	err := r.db.QueryRowxContext(ctx, `
		UPDATE onec_connections
		SET name = $2, url = $3, database_name = $4, username = $5,
		    password_secret = COALESCE($6, password_secret), updated_at = now()
		WHERE id = $1
		RETURNING `+onecConnectionColumnsWithSecret,
		id, w.Name, w.URL, w.Database, w.Username, w.PasswordSecret,
	).StructScan(&rec)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, onecdom.ErrNotFound
	}
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, onecdom.ErrNameTaken
		}
		return nil, fmt.Errorf("onec connection repo: update: %w", err)
	}
	return onecConnectionToEntity(&rec)
}

// DeleteConnection removes the connection; its bindings follow by ON DELETE
// CASCADE.
func (r *OnecConnectionRepository) DeleteConnection(ctx context.Context, id uuid.UUID) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM onec_connections WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("onec connection repo: delete: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("onec connection repo: delete rows: %w", err)
	}
	if n == 0 {
		return onecdom.ErrNotFound
	}
	return nil
}

// ListAgentBindings returns every connection the agent is bound to.
func (r *OnecConnectionRepository) ListAgentBindings(ctx context.Context, agentID uuid.UUID) ([]*onecdom.Binding, error) {
	rows, err := r.db.QueryxContext(ctx, `
		SELECT b.agent_id, b.connection_id, c.name, c.database_name, b.enabled, b.created_at
		FROM agent_onec_bindings b
		JOIN onec_connections c ON c.id = b.connection_id
		WHERE b.agent_id = $1
		ORDER BY lower(c.name), c.name`, agentID)
	if err != nil {
		return nil, fmt.Errorf("onec connection repo: list bindings: %w", err)
	}
	defer func() { _ = rows.Close() }()

	bindings := []*onecdom.Binding{}
	for rows.Next() {
		var b onecdom.Binding
		if err := rows.Scan(&b.AgentID, &b.ConnectionID, &b.Name, &b.Database, &b.Enabled, &b.CreatedAt); err != nil {
			return nil, fmt.Errorf("onec connection repo: scan binding: %w", err)
		}
		bindings = append(bindings, &b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("onec connection repo: list bindings: %w", err)
	}
	return bindings, nil
}

// ReplaceAgentBindings makes connectionIDs the agent's exact set. One
// transaction, so a failure halfway cannot leave the agent bound to nothing.
func (r *OnecConnectionRepository) ReplaceAgentBindings(ctx context.Context, agentID uuid.UUID, connectionIDs []uuid.UUID) error {
	ids := make([]string, len(connectionIDs))
	for i, id := range connectionIDs {
		ids[i] = id.String()
	}

	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("onec connection repo: bindings tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if len(ids) == 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM agent_onec_bindings WHERE agent_id = $1`, agentID); err != nil {
			return fmt.Errorf("onec connection repo: clear bindings: %w", err)
		}
		return tx.Commit()
	}

	if _, err := tx.ExecContext(ctx, `
		DELETE FROM agent_onec_bindings
		WHERE agent_id = $1 AND connection_id <> ALL($2::uuid[])`, agentID, ids); err != nil {
		return fmt.Errorf("onec connection repo: remove stale bindings: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO agent_onec_bindings (agent_id, connection_id, enabled)
		SELECT $1, connection_id, TRUE FROM unnest($2::uuid[]) AS connection_id
		ON CONFLICT (agent_id, connection_id) DO UPDATE SET enabled = TRUE`, agentID, ids); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			return onecdom.ErrUnknownConnection
		}
		return fmt.Errorf("onec connection repo: add bindings: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("onec connection repo: bindings commit: %w", err)
	}
	return nil
}

// GetBoundConnection returns one connection if, and only if, the binding
// between it and the agent exists and is enabled. A missing connection and an
// unbound one are one answer on purpose.
func (r *OnecConnectionRepository) GetBoundConnection(ctx context.Context, agentID, connectionID uuid.UUID) (*onecdom.Connection, error) {
	var rec onecConnectionRecord
	err := r.db.GetContext(ctx, &rec, `
		SELECT `+onecConnectionColumnsWithSecret+`
		FROM onec_connections
		WHERE id = $1 AND EXISTS (
			SELECT 1 FROM agent_onec_bindings b
			WHERE b.connection_id = onec_connections.id AND b.agent_id = $2 AND b.enabled
		)`, connectionID, agentID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, onecdom.ErrNotBound
	}
	if err != nil {
		return nil, fmt.Errorf("onec connection repo: get bound connection: %w", err)
	}
	return onecConnectionToEntity(&rec)
}
