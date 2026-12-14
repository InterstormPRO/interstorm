package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	embeddingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/embedding"
)

// embeddingSettingsColumns is shared by Get and Update's RETURNING clause so
// the two can't drift apart.
const embeddingSettingsColumns = `provider, base_url, model, dimension, api_key_ciphertext, updated_at, updated_by`

// embeddingSettingsRecord is the sqlx write model for the singleton
// embedding_settings row.
type embeddingSettingsRecord struct {
	Provider         string    `db:"provider"`
	BaseURL          string    `db:"base_url"`
	Model            string    `db:"model"`
	Dimension        int       `db:"dimension"`
	APIKeyCiphertext *string   `db:"api_key_ciphertext"`
	UpdatedAt        time.Time `db:"updated_at"`
	UpdatedBy        *string   `db:"updated_by"`
}

func embeddingSettingsToEntity(r *embeddingSettingsRecord) (*embeddingdom.Settings, error) {
	var updatedBy *uuid.UUID
	if r.UpdatedBy != nil {
		id, err := uuid.Parse(*r.UpdatedBy)
		if err != nil {
			return nil, fmt.Errorf("embedding repo: parse updated_by %q: %w", *r.UpdatedBy, err)
		}
		updatedBy = &id
	}
	provider := embeddingdom.Provider(r.Provider)
	if !provider.Valid() {
		// The column carries a CHECK, so this can only mean the binary and the
		// schema disagree (an old row from a future version, a manual edit).
		return nil, fmt.Errorf("embedding repo: stored provider %q is not supported by this build", r.Provider)
	}
	return &embeddingdom.Settings{
		Provider:         provider,
		BaseURL:          r.BaseURL,
		Model:            r.Model,
		Dimension:        r.Dimension,
		APIKeyCiphertext: r.APIKeyCiphertext,
		HasAPIKey:        r.APIKeyCiphertext != nil,
		UpdatedAt:        r.UpdatedAt,
		UpdatedBy:        updatedBy,
	}, nil
}

// EmbeddingRepository is the sqlx implementation of embeddingdom.Repository,
// operating on the singleton embedding_settings row (id = true, seeded by
// migration 000099).
type EmbeddingRepository struct {
	db *sqlx.DB
}

// NewEmbeddingRepository returns a new EmbeddingRepository.
func NewEmbeddingRepository(db *sqlx.DB) *EmbeddingRepository {
	return &EmbeddingRepository{db: db}
}

// Get returns the embedding settings row.
func (r *EmbeddingRepository) Get(ctx context.Context) (*embeddingdom.Settings, error) {
	var rec embeddingSettingsRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+embeddingSettingsColumns+` FROM embedding_settings WHERE id = true`)
	if errors.Is(err, sql.ErrNoRows) {
		// The seed row (migration 000099) always exists.
		return nil, fmt.Errorf("embedding repo: get: embedding_settings row missing")
	}
	if err != nil {
		return nil, fmt.Errorf("embedding repo: get: %w", err)
	}
	return embeddingSettingsToEntity(&rec)
}

// Update overwrites the row and returns what was stored. updated_at is stamped
// here rather than by the caller so every write gets the database's clock.
func (r *EmbeddingRepository) Update(ctx context.Context, s *embeddingdom.Settings) (*embeddingdom.Settings, error) {
	var updatedBy *string
	if s.UpdatedBy != nil {
		id := s.UpdatedBy.String()
		updatedBy = &id
	}
	var rec embeddingSettingsRecord
	err := r.db.QueryRowxContext(ctx, `UPDATE embedding_settings
		SET provider = $1, base_url = $2, model = $3, dimension = $4, api_key_ciphertext = $5, updated_at = now(), updated_by = $6
		WHERE id = true
		RETURNING `+embeddingSettingsColumns,
		string(s.Provider), s.BaseURL, s.Model, s.Dimension, s.APIKeyCiphertext, updatedBy,
	).StructScan(&rec)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("embedding repo: update: embedding_settings row missing")
	}
	if err != nil {
		return nil, fmt.Errorf("embedding repo: update: %w", err)
	}
	return embeddingSettingsToEntity(&rec)
}
