package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"

	imagegendom "github.com/InterstormPRO/interstorm/services/api/internal/domain/imagegen"
)

// ImageProviderRepository persists the singleton image_provider_settings row
// seeded by migration 000111. Empty base_url/model means "not configured";
// the environment fallback lives in the service, not here.
type ImageProviderRepository struct {
	db *sqlx.DB
}

// NewImageProviderRepository returns a new ImageProviderRepository.
func NewImageProviderRepository(db *sqlx.DB) *ImageProviderRepository {
	return &ImageProviderRepository{db: db}
}

// GetImageProviderSettings reads the row. A missing row is returned as empty
// settings rather than an error: the migrated table always has one, and an
// installation that lost it should read as "configure me", not as a failure.
func (r *ImageProviderRepository) GetImageProviderSettings(ctx context.Context) (*imagegendom.Settings, error) {
	var row struct {
		BaseURL          string    `db:"base_url"`
		APIKeyCiphertext *string   `db:"api_key_ciphertext"`
		Model            string    `db:"model"`
		DefaultSize      string    `db:"default_size"`
		UpdatedBy        *string   `db:"updated_by"`
		UpdatedAt        time.Time `db:"updated_at"`
	}
	err := r.db.GetContext(ctx, &row, `SELECT base_url, api_key_ciphertext, model, default_size,
		updated_by, updated_at FROM image_provider_settings WHERE id`)
	if errors.Is(err, sql.ErrNoRows) {
		return &imagegendom.Settings{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("image provider repo: get settings: %w", err)
	}
	return &imagegendom.Settings{
		BaseURL:          row.BaseURL,
		APIKeyCiphertext: row.APIKeyCiphertext,
		Model:            row.Model,
		DefaultSize:      row.DefaultSize,
		UpdatedBy:        stringPtrToUUIDPtr(row.UpdatedBy),
		UpdatedAt:        row.UpdatedAt,
	}, nil
}

// SaveImageProviderSettings writes the whole singleton row.
func (r *ImageProviderRepository) SaveImageProviderSettings(ctx context.Context, s *imagegendom.Settings) error {
	_, err := r.db.ExecContext(ctx, `UPDATE image_provider_settings SET
		base_url=$1, api_key_ciphertext=$2, model=$3, default_size=$4,
		updated_by=$5, updated_at=NOW() WHERE id`,
		s.BaseURL, s.APIKeyCiphertext, s.Model, s.DefaultSize, uuidPtrToStringPtr(s.UpdatedBy))
	if err != nil {
		return fmt.Errorf("image provider repo: save settings: %w", err)
	}
	return nil
}
