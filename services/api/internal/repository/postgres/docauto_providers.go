package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"

	docautodom "github.com/Paca-AI/api/internal/domain/docauto"
)

// DocautoProviderRepository persists the singleton docauto_provider_settings
// row seeded by migration 000123. It stores the key column exactly as the
// service handed it — sealing is the service's job, so the repository stays
// usable with an installation that has no ENCRYPTION_KEY.
type DocautoProviderRepository struct {
	db *sqlx.DB
}

// NewDocautoProviderRepository returns a new DocautoProviderRepository.
func NewDocautoProviderRepository(db *sqlx.DB) *DocautoProviderRepository {
	return &DocautoProviderRepository{db: db}
}

// GetProviderSettings reads the row. A missing row is returned as empty
// settings rather than an error: the migrated table always has one, and an
// installation that lost it should read as "use the environment", not as a
// failure of every document block.
func (r *DocautoProviderRepository) GetProviderSettings(ctx context.Context) (*docautodom.ProviderSettings, error) {
	var row struct {
		ExtractSource           string    `db:"extract_source"`
		ExtractBaseURL          string    `db:"extract_base_url"`
		ExtractModel            string    `db:"extract_model"`
		ExtractAPIKeyCiphertext *string   `db:"extract_api_key_ciphertext"`
		UpdatedBy               *string   `db:"updated_by"`
		UpdatedAt               time.Time `db:"updated_at"`
	}
	err := r.db.GetContext(ctx, &row, `SELECT extract_source, extract_base_url, extract_model,
		extract_api_key_ciphertext, updated_by, updated_at
		FROM docauto_provider_settings WHERE id`)
	if errors.Is(err, sql.ErrNoRows) {
		return &docautodom.ProviderSettings{ExtractSource: docautodom.ProviderSourceEnv}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("docauto provider repo: get settings: %w", err)
	}
	return &docautodom.ProviderSettings{
		ExtractSource:           row.ExtractSource,
		ExtractBaseURL:          row.ExtractBaseURL,
		ExtractModel:            row.ExtractModel,
		ExtractAPIKeyCiphertext: row.ExtractAPIKeyCiphertext,
		UpdatedBy:               stringPtrToUUIDPtr(row.UpdatedBy),
		UpdatedAt:               row.UpdatedAt,
	}, nil
}

// SaveProviderSettings writes the whole singleton row. The ON CONFLICT target is
// the primary key, whose CHECK forces it to the one TRUE row, so an installation
// that somehow lost the seeded row gets it back instead of a silent no-op.
func (r *DocautoProviderRepository) SaveProviderSettings(ctx context.Context, s *docautodom.ProviderSettings) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO docauto_provider_settings
		(id, extract_source, extract_base_url, extract_model, extract_api_key_ciphertext, updated_by, updated_at)
		VALUES (TRUE, $1, $2, $3, $4, $5, NOW())
		ON CONFLICT (id) DO UPDATE SET
			extract_source = EXCLUDED.extract_source,
			extract_base_url = EXCLUDED.extract_base_url,
			extract_model = EXCLUDED.extract_model,
			extract_api_key_ciphertext = EXCLUDED.extract_api_key_ciphertext,
			updated_by = EXCLUDED.updated_by,
			updated_at = NOW()`,
		s.ExtractSource, s.ExtractBaseURL, s.ExtractModel, s.ExtractAPIKeyCiphertext, uuidPtrToStringPtr(s.UpdatedBy))
	if err != nil {
		return fmt.Errorf("docauto provider repo: save settings: %w", err)
	}
	return nil
}
