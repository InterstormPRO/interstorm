package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
)

// AutomationBlockSettingsRepository persists the superadmin block registry
// seeded by migration 000112. A missing row reads as "enabled".
type AutomationBlockSettingsRepository struct {
	db *sqlx.DB
}

// NewAutomationBlockSettingsRepository returns the registry repository.
func NewAutomationBlockSettingsRepository(db *sqlx.DB) *AutomationBlockSettingsRepository {
	return &AutomationBlockSettingsRepository{db: db}
}

type automationBlockSettingRecord struct {
	BlockType string    `db:"block_type"`
	Enabled   bool      `db:"enabled"`
	UpdatedBy *string   `db:"updated_by"`
	UpdatedAt time.Time `db:"updated_at"`
}

func (r *automationBlockSettingRecord) toDomain() *automationdom.BlockSetting {
	return &automationdom.BlockSetting{
		BlockType: r.BlockType,
		Enabled:   r.Enabled,
		UpdatedBy: stringPtrToUUIDPtr(r.UpdatedBy),
		UpdatedAt: r.UpdatedAt,
	}
}

// ListBlockSettings returns every stored row.
func (r *AutomationBlockSettingsRepository) ListBlockSettings(ctx context.Context) ([]*automationdom.BlockSetting, error) {
	var records []automationBlockSettingRecord
	if err := r.db.SelectContext(ctx, &records, `SELECT block_type, enabled, updated_by, updated_at
		FROM automation_block_settings ORDER BY block_type`); err != nil {
		return nil, fmt.Errorf("automation block settings repo: list: %w", err)
	}
	settings := make([]*automationdom.BlockSetting, 0, len(records))
	for i := range records {
		settings = append(settings, records[i].toDomain())
	}
	return settings, nil
}

// SetBlockSetting upserts one row.
func (r *AutomationBlockSettingsRepository) SetBlockSetting(ctx context.Context, blockType string, enabled bool, updatedBy uuid.UUID) (*automationdom.BlockSetting, error) {
	var rec automationBlockSettingRecord
	err := r.db.GetContext(ctx, &rec, `INSERT INTO automation_block_settings
		(block_type, enabled, updated_by, updated_at)
		VALUES ($1, $2, $3, NOW())
		ON CONFLICT (block_type) DO UPDATE SET
			enabled = EXCLUDED.enabled,
			updated_by = EXCLUDED.updated_by,
			updated_at = NOW()
		RETURNING block_type, enabled, updated_by, updated_at`,
		blockType, enabled, updatedBy)
	if err != nil {
		return nil, fmt.Errorf("automation block settings repo: set %q: %w", blockType, err)
	}
	return rec.toDomain(), nil
}
