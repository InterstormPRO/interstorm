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

	httpsecretdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/httpsecret"
)

// httpSecretColumns is the list projection: everything a settings screen or a
// node picker shows, and never the sealed value.
const httpSecretColumns = `id, project_id, name, created_by, created_at, updated_at`

// httpSecretColumnsWithValue adds the sealed value. Only GetValue uses it.
const httpSecretColumnsWithValue = httpSecretColumns + `, value_secret`

// httpSecretRecord is the sqlx model of one http_secret_values row.
type httpSecretRecord struct {
	ID        string    `db:"id"`
	ProjectID *string   `db:"project_id"`
	Name      string    `db:"name"`
	CreatedBy *string   `db:"created_by"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
	// ValueSecret is present only in the GetValue shape.
	ValueSecret *string `db:"value_secret"`
}

func httpSecretToEntity(r *httpSecretRecord) (*httpsecretdom.Value, error) {
	id, err := uuid.Parse(r.ID)
	if err != nil {
		return nil, fmt.Errorf("http secret repo: parse id %q: %w", r.ID, err)
	}
	var projectID *uuid.UUID
	if r.ProjectID != nil {
		owner, err := uuid.Parse(*r.ProjectID)
		if err != nil {
			return nil, fmt.Errorf("http secret repo: parse project_id %q: %w", *r.ProjectID, err)
		}
		projectID = &owner
	}
	var createdBy *uuid.UUID
	if r.CreatedBy != nil {
		creator, err := uuid.Parse(*r.CreatedBy)
		if err != nil {
			return nil, fmt.Errorf("http secret repo: parse created_by %q: %w", *r.CreatedBy, err)
		}
		createdBy = &creator
	}
	v := &httpsecretdom.Value{
		ID:        id,
		ProjectID: projectID,
		Name:      r.Name,
		CreatedBy: createdBy,
		CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt,
	}
	if r.ValueSecret != nil {
		v.SecretValue = *r.ValueSecret
	}
	return v, nil
}

// httpSecretProjectID renders the owning project for an INSERT; nil stays NULL,
// which is what makes the row workspace-wide.
func httpSecretProjectID(w httpsecretdom.Write) *string {
	if w.ProjectID == nil {
		return nil
	}
	id := w.ProjectID.String()
	return &id
}

// httpSecretValueOrEmpty keeps a hand-built Write from inserting NULL into a
// NOT NULL column; an explicit empty string is what clears a value.
func httpSecretValueOrEmpty(w httpsecretdom.Write) *string {
	if w.ValueSecret == nil {
		return nil
	}
	return w.ValueSecret
}

// HttpSecretRepository is the sqlx implementation of httpsecretdom.Repository
// over http_secret_values (migration 000121).
type HttpSecretRepository struct {
	db *sqlx.DB
}

// NewHttpSecretRepository returns a new HttpSecretRepository.
func NewHttpSecretRepository(db *sqlx.DB) *HttpSecretRepository {
	return &HttpSecretRepository{db: db}
}

// ListValues returns every workspace-wide secret, without values.
func (r *HttpSecretRepository) ListValues(ctx context.Context) ([]*httpsecretdom.Value, error) {
	return r.list(ctx, `project_id IS NULL`)
}

// ListValuesForProject returns the workspace secrets plus the project's own,
// without values.
func (r *HttpSecretRepository) ListValuesForProject(ctx context.Context, projectID uuid.UUID) ([]*httpsecretdom.Value, error) {
	return r.list(ctx, `(project_id IS NULL OR project_id = $1)`, projectID)
}

func (r *HttpSecretRepository) list(ctx context.Context, where string, args ...any) ([]*httpsecretdom.Value, error) {
	var recs []httpSecretRecord
	if err := r.db.SelectContext(ctx, &recs,
		`SELECT `+httpSecretColumns+` FROM http_secret_values WHERE `+where+` ORDER BY lower(name), name`, args...); err != nil {
		return nil, fmt.Errorf("http secret repo: list: %w", err)
	}
	out := make([]*httpsecretdom.Value, 0, len(recs))
	for i := range recs {
		v, err := httpSecretToEntity(&recs[i])
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// GetValue returns one secret including its sealed value.
func (r *HttpSecretRepository) GetValue(ctx context.Context, id uuid.UUID) (*httpsecretdom.Value, error) {
	var rec httpSecretRecord
	err := r.db.GetContext(ctx, &rec,
		`SELECT `+httpSecretColumnsWithValue+` FROM http_secret_values WHERE id = $1`, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, httpsecretdom.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("http secret repo: get: %w", err)
	}
	return httpSecretToEntity(&rec)
}

// CreateValue inserts a secret. Name uniqueness is the database's per-scope
// case-insensitive index.
func (r *HttpSecretRepository) CreateValue(ctx context.Context, w httpsecretdom.Write, createdBy *uuid.UUID) (*httpsecretdom.Value, error) {
	var creator *string
	if createdBy != nil {
		id := createdBy.String()
		creator = &id
	}
	value := httpSecretValueOrEmpty(w)
	if value == nil {
		empty := ""
		value = &empty
	}
	var rec httpSecretRecord
	err := r.db.QueryRowxContext(ctx, `
		INSERT INTO http_secret_values (project_id, name, value_secret, created_by)
		VALUES ($1, $2, $3, $4)
		RETURNING `+httpSecretColumnsWithValue,
		httpSecretProjectID(w), w.Name, *value, creator,
	).StructScan(&rec)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, httpsecretdom.ErrNameTaken
		}
		return nil, fmt.Errorf("http secret repo: create: %w", err)
	}
	return httpSecretToEntity(&rec)
}

// UpdateValue writes the merged row. A NULL value_secret keeps the stored one,
// which is what the edit form sends when only the name changed.
func (r *HttpSecretRepository) UpdateValue(ctx context.Context, id uuid.UUID, w httpsecretdom.Write) (*httpsecretdom.Value, error) {
	var rec httpSecretRecord
	err := r.db.QueryRowxContext(ctx, `
		UPDATE http_secret_values
		SET name = $2,
		    value_secret = COALESCE($3, value_secret),
		    updated_at = NOW()
		WHERE id = $1
		RETURNING `+httpSecretColumnsWithValue,
		id, w.Name, httpSecretValueOrEmpty(w),
	).StructScan(&rec)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, httpsecretdom.ErrNotFound
	}
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, httpsecretdom.ErrNameTaken
		}
		return nil, fmt.Errorf("http secret repo: update: %w", err)
	}
	return httpSecretToEntity(&rec)
}

// DeleteValue removes one secret. Nodes that referenced it keep their
// reference and report it as unreadable, which is the actionable state — the
// same way the drive ledger treats a connector that was removed.
func (r *HttpSecretRepository) DeleteValue(ctx context.Context, id uuid.UUID) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM http_secret_values WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("http secret repo: delete: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("http secret repo: delete rows: %w", err)
	}
	if affected == 0 {
		return httpsecretdom.ErrNotFound
	}
	return nil
}
