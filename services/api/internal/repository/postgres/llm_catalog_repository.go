package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	llmcatalogdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/llmcatalog"
)

const llmCatalogColumns = `disabled_providers, model_overrides, updated_at, updated_by`

type llmCatalogRecord struct {
	DisabledProviders []byte    `db:"disabled_providers"`
	ModelOverrides    []byte    `db:"model_overrides"`
	UpdatedAt         time.Time `db:"updated_at"`
	UpdatedBy         *string   `db:"updated_by"`
}

func llmCatalogRecordToEntity(r *llmCatalogRecord) (*llmcatalogdom.Overrides, error) {
	var disabled []string
	if err := json.Unmarshal(r.DisabledProviders, &disabled); err != nil {
		return nil, fmt.Errorf("llm catalog repo: decode disabled_providers: %w", err)
	}
	var models map[string][]string
	if err := json.Unmarshal(r.ModelOverrides, &models); err != nil {
		return nil, fmt.Errorf("llm catalog repo: decode model_overrides: %w", err)
	}
	if disabled == nil {
		disabled = []string{}
	}
	if models == nil {
		models = map[string][]string{}
	}
	var updatedBy *uuid.UUID
	if r.UpdatedBy != nil {
		id, err := uuid.Parse(*r.UpdatedBy)
		if err != nil {
			return nil, fmt.Errorf("llm catalog repo: parse updated_by %q: %w", *r.UpdatedBy, err)
		}
		updatedBy = &id
	}
	return &llmcatalogdom.Overrides{
		DisabledProviders: disabled,
		ModelOverrides:    models,
		UpdatedAt:         r.UpdatedAt,
		UpdatedBy:         updatedBy,
	}, nil
}

// LLMCatalogRepository persists the singleton llm_catalog_settings row seeded
// by migration 000106.
type LLMCatalogRepository struct {
	db *sqlx.DB
}

// NewLLMCatalogRepository returns a new LLMCatalogRepository.
func NewLLMCatalogRepository(db *sqlx.DB) *LLMCatalogRepository {
	return &LLMCatalogRepository{db: db}
}

// Get returns the current catalog overrides.
func (r *LLMCatalogRepository) Get(ctx context.Context) (*llmcatalogdom.Overrides, error) {
	var rec llmCatalogRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+llmCatalogColumns+` FROM llm_catalog_settings WHERE id = true`)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("llm catalog repo: get: singleton row missing")
	}
	if err != nil {
		return nil, fmt.Errorf("llm catalog repo: get: %w", err)
	}
	return llmCatalogRecordToEntity(&rec)
}

// WithLock serializes read-modify-write calls with SELECT ... FOR UPDATE, matching
// the workspace_settings singleton repository pattern.
func (r *LLMCatalogRepository) WithLock(ctx context.Context, fn func(*llmcatalogdom.Overrides) (*llmcatalogdom.Overrides, error)) (*llmcatalogdom.Overrides, error) {
	var result *llmcatalogdom.Overrides
	err := WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		var rec llmCatalogRecord
		err := tx.GetContext(ctx, &rec, `SELECT `+llmCatalogColumns+` FROM llm_catalog_settings WHERE id = true FOR UPDATE`)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("llm catalog repo: with lock: singleton row missing")
		}
		if err != nil {
			return fmt.Errorf("llm catalog repo: with lock: %w", err)
		}
		current, err := llmCatalogRecordToEntity(&rec)
		if err != nil {
			return err
		}
		updated, err := fn(current)
		if err != nil {
			return err
		}
		if updated == nil {
			result = current
			return nil
		}
		if err := updateLLMCatalogRow(ctx, tx, updated); err != nil {
			return err
		}
		result = updated
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func updateLLMCatalogRow(ctx context.Context, tx *sqlx.Tx, overrides *llmcatalogdom.Overrides) error {
	disabled, err := json.Marshal(nonNilStrings(overrides.DisabledProviders))
	if err != nil {
		return fmt.Errorf("llm catalog repo: encode disabled_providers: %w", err)
	}
	models := overrides.ModelOverrides
	if models == nil {
		models = map[string][]string{}
	}
	modelJSON, err := json.Marshal(models)
	if err != nil {
		return fmt.Errorf("llm catalog repo: encode model_overrides: %w", err)
	}
	var updatedBy *string
	if overrides.UpdatedBy != nil {
		id := overrides.UpdatedBy.String()
		updatedBy = &id
	}
	_, err = tx.ExecContext(ctx, `UPDATE llm_catalog_settings SET disabled_providers = $1::jsonb, model_overrides = $2::jsonb, updated_at = $3, updated_by = $4 WHERE id = true`,
		disabled, modelJSON, overrides.UpdatedAt, updatedBy,
	)
	if err != nil {
		return fmt.Errorf("llm catalog repo: update: %w", err)
	}
	return nil
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
