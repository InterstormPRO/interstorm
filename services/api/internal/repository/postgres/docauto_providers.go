package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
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
//
// Every column is named, including the recognition ones: a repository that read
// SELECT * would hand the resolver a source column it never validated whenever a
// migration added one.
func (r *DocautoProviderRepository) GetProviderSettings(ctx context.Context) (*docautodom.ProviderSettings, error) {
	var row struct {
		ExtractSource           string    `db:"extract_source"`
		ExtractBaseURL          string    `db:"extract_base_url"`
		ExtractModel            string    `db:"extract_model"`
		ExtractAPIKeyCiphertext *string   `db:"extract_api_key_ciphertext"`
		WorkerSource            string    `db:"worker_source"`
		WorkerURL               string    `db:"worker_url"`
		WorkerTokenCiphertext   *string   `db:"worker_token_ciphertext"`
		OCRSource               string    `db:"ocr_source"`
		OCREndpoint             string    `db:"ocr_endpoint"`
		OCRAPIKeyCiphertext     *string   `db:"ocr_api_key_ciphertext"`
		OCRFolderID             string    `db:"ocr_folder_id"`
		OCRModel                string    `db:"ocr_model"`
		VisionSource            string    `db:"vision_source"`
		VisionBaseURL           string    `db:"vision_base_url"`
		VisionAPIKeyCiphertext  *string   `db:"vision_api_key_ciphertext"`
		VisionModel             string    `db:"vision_model"`
		ExtractTimeoutSeconds   int       `db:"extract_timeout_seconds"`
		WorkerTimeoutSeconds    int       `db:"worker_timeout_seconds"`
		OCRTimeoutSeconds       int       `db:"ocr_timeout_seconds"`
		VisionTimeoutSeconds    int       `db:"vision_timeout_seconds"`
		MinAvgConfidence        float64   `db:"min_avg_confidence"`
		MaxLowConfidenceShare   float64   `db:"max_low_confidence_share"`
		MinWordCount            int       `db:"min_word_count"`
		UpdatedBy               *string   `db:"updated_by"`
		UpdatedAt               time.Time `db:"updated_at"`
	}
	err := r.db.GetContext(ctx, &row, `SELECT extract_source, extract_base_url, extract_model,
		extract_api_key_ciphertext,
		worker_source, worker_url, worker_token_ciphertext,
		ocr_source, ocr_endpoint, ocr_api_key_ciphertext, ocr_folder_id, ocr_model,
		vision_source, vision_base_url, vision_api_key_ciphertext, vision_model,
		extract_timeout_seconds, worker_timeout_seconds, ocr_timeout_seconds, vision_timeout_seconds,
		min_avg_confidence, max_low_confidence_share, min_word_count,
		updated_by, updated_at
		FROM docauto_provider_settings WHERE id`)
	if errors.Is(err, sql.ErrNoRows) {
		return defaultProviderSettings(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("docauto provider repo: get settings: %w", err)
	}
	return &docautodom.ProviderSettings{
		ExtractSource:           row.ExtractSource,
		ExtractBaseURL:          row.ExtractBaseURL,
		ExtractModel:            row.ExtractModel,
		ExtractAPIKeyCiphertext: row.ExtractAPIKeyCiphertext,
		WorkerSource:            row.WorkerSource,
		WorkerURL:               row.WorkerURL,
		WorkerTokenCiphertext:   row.WorkerTokenCiphertext,
		OCRSource:               row.OCRSource,
		OCREndpoint:             row.OCREndpoint,
		OCRAPIKeyCiphertext:     row.OCRAPIKeyCiphertext,
		OCRFolderID:             row.OCRFolderID,
		OCRModel:                row.OCRModel,
		VisionSource:            row.VisionSource,
		VisionBaseURL:           row.VisionBaseURL,
		VisionAPIKeyCiphertext:  row.VisionAPIKeyCiphertext,
		VisionModel:             row.VisionModel,
		ExtractTimeoutSeconds:   row.ExtractTimeoutSeconds,
		WorkerTimeoutSeconds:    row.WorkerTimeoutSeconds,
		OCRTimeoutSeconds:       row.OCRTimeoutSeconds,
		VisionTimeoutSeconds:    row.VisionTimeoutSeconds,
		MinAvgConfidence:        row.MinAvgConfidence,
		MaxLowConfidenceShare:   row.MaxLowConfidenceShare,
		MinWordCount:            row.MinWordCount,
		UpdatedBy:               stringPtrToUUIDPtr(row.UpdatedBy),
		UpdatedAt:               row.UpdatedAt,
	}, nil
}

// defaultProviderSettings is what an installation with no row means: every layer
// follows its environment variables, which is the behaviour that predates both
// provider migrations. The thresholds come from the domain rather than from the
// column defaults so the two cannot drift apart silently.
func defaultProviderSettings() *docautodom.ProviderSettings {
	return &docautodom.ProviderSettings{
		ExtractSource:         docautodom.ProviderSourceEnv,
		WorkerSource:          docautodom.ProviderSourceEnv,
		OCRSource:             docautodom.ProviderSourceEnv,
		VisionSource:          docautodom.ProviderSourceEnv,
		MinAvgConfidence:      docautodom.DefaultMinAvgConfidence,
		MaxLowConfidenceShare: docautodom.DefaultMaxLowConfidenceShare,
		MinWordCount:          docautodom.DefaultMinWordCount,
	}
}

// SaveProviderSettings writes the whole singleton row. The ON CONFLICT target is
// the primary key, whose CHECK forces it to the one TRUE row, so an installation
// that somehow lost the seeded row gets it back instead of a silent no-op.
//
// Every column is in the value list because the write replaces the row: leaving a
// tier out would keep a secret an administrator just destroyed, or a source nobody
// can see any more.
func (r *DocautoProviderRepository) SaveProviderSettings(ctx context.Context, s *docautodom.ProviderSettings) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO docauto_provider_settings
		(id, extract_source, extract_base_url, extract_model, extract_api_key_ciphertext,
		 worker_source, worker_url, worker_token_ciphertext,
		 ocr_source, ocr_endpoint, ocr_api_key_ciphertext, ocr_folder_id, ocr_model,
		 vision_source, vision_base_url, vision_api_key_ciphertext, vision_model,
		 extract_timeout_seconds, worker_timeout_seconds, ocr_timeout_seconds, vision_timeout_seconds,
		 min_avg_confidence, max_low_confidence_share, min_word_count,
		 updated_by, updated_at)
		VALUES (TRUE, $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16,
			$17, $18, $19, $20, $21, $22, $23, $24, NOW())
		ON CONFLICT (id) DO UPDATE SET
			extract_source = EXCLUDED.extract_source,
			extract_base_url = EXCLUDED.extract_base_url,
			extract_model = EXCLUDED.extract_model,
			extract_api_key_ciphertext = EXCLUDED.extract_api_key_ciphertext,
			worker_source = EXCLUDED.worker_source,
			worker_url = EXCLUDED.worker_url,
			worker_token_ciphertext = EXCLUDED.worker_token_ciphertext,
			ocr_source = EXCLUDED.ocr_source,
			ocr_endpoint = EXCLUDED.ocr_endpoint,
			ocr_api_key_ciphertext = EXCLUDED.ocr_api_key_ciphertext,
			ocr_folder_id = EXCLUDED.ocr_folder_id,
			ocr_model = EXCLUDED.ocr_model,
			vision_source = EXCLUDED.vision_source,
			vision_base_url = EXCLUDED.vision_base_url,
			vision_api_key_ciphertext = EXCLUDED.vision_api_key_ciphertext,
			vision_model = EXCLUDED.vision_model,
			extract_timeout_seconds = EXCLUDED.extract_timeout_seconds,
			worker_timeout_seconds = EXCLUDED.worker_timeout_seconds,
			ocr_timeout_seconds = EXCLUDED.ocr_timeout_seconds,
			vision_timeout_seconds = EXCLUDED.vision_timeout_seconds,
			min_avg_confidence = EXCLUDED.min_avg_confidence,
			max_low_confidence_share = EXCLUDED.max_low_confidence_share,
			min_word_count = EXCLUDED.min_word_count,
			updated_by = EXCLUDED.updated_by,
			updated_at = NOW()`,
		providerArgs(s)...)
	if err != nil {
		return fmt.Errorf("docauto provider repo: save settings: %w", err)
	}
	return nil
}

// providerArgs is the statement's value list in order, with the source columns
// normalised. providerSource says why.
func providerArgs(s *docautodom.ProviderSettings) []any {
	return []any{
		providerSource(s.ExtractSource), s.ExtractBaseURL, s.ExtractModel, s.ExtractAPIKeyCiphertext,
		providerSource(s.WorkerSource), s.WorkerURL, s.WorkerTokenCiphertext,
		providerSource(s.OCRSource), s.OCREndpoint, s.OCRAPIKeyCiphertext, s.OCRFolderID, s.OCRModel,
		providerSource(s.VisionSource), s.VisionBaseURL, s.VisionAPIKeyCiphertext, s.VisionModel,
		s.ExtractTimeoutSeconds, s.WorkerTimeoutSeconds, s.OCRTimeoutSeconds, s.VisionTimeoutSeconds,
		s.MinAvgConfidence, s.MaxLowConfidenceShare, s.MinWordCount,
		uuidPtrToStringPtr(s.UpdatedBy),
	}
}

// providerSource keeps an empty enum column from being written. The service names a
// source for every layer it saves, but the table's CHECK has no word for "unset", and a
// repository that handed over "" would fail a save whose reason nobody could read. An
// unnamed source is the environment's — which is what the resolver treats it as.
func providerSource(source string) string {
	if strings.TrimSpace(source) == "" {
		return docautodom.ProviderSourceEnv
	}
	return source
}
