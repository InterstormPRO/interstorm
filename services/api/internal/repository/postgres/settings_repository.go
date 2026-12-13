package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	settingsdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/settings"
)

// settingsColumns is shared between Get and WithLock's locked read so the
// two queries can't drift apart.
const settingsColumns = `logo_key, logo_thumb_key, favicon_key, favicon_thumb_key, primary_color_light, primary_color_dark, brand_name, feedback_enabled, cost_currency, cost_usd_factor, cost_rub_per_usd, attachment_blocked_extensions, attachment_max_file_bytes, attachment_max_files_per_turn, attachment_max_turn_bytes, attachment_presigned_enabled, attachment_presigned_max_file_bytes, updated_at, updated_by`

// workspaceSettingsRecord is the sqlx write model for the singleton
// workspace_settings row.
type workspaceSettingsRecord struct {
	LogoKey           *string `db:"logo_key"`
	LogoThumbKey      *string `db:"logo_thumb_key"`
	FaviconKey        *string `db:"favicon_key"`
	FaviconThumbKey   *string `db:"favicon_thumb_key"`
	PrimaryColorLight *string `db:"primary_color_light"`
	PrimaryColorDark  *string `db:"primary_color_dark"`
	BrandName         *string `db:"brand_name"`
	FeedbackEnabled   bool    `db:"feedback_enabled"`
	// Cost display modifiers (migration 000117). cost_currency is NOT NULL in
	// the table, but a row written before that migration ran (or a test fixture
	// that inserts the old column list) reads back empty — hence the pointer
	// and the normalization in workspaceSettingsToEntity.
	CostCurrency  *string   `db:"cost_currency"`
	CostUSDFactor *float64  `db:"cost_usd_factor"`
	CostRubPerUSD *float64  `db:"cost_rub_per_usd"`
	UpdatedAt     time.Time `db:"updated_at"`
	UpdatedBy     *string   `db:"updated_by"`
	// Attachment upload limits (migration 000119). The extensions are stored as
	// one comma-separated text column — the same shape the migration's default
	// literal has — and parsed back into the domain list here, so the admin form
	// and the attachment service both see a list and only the row is a string.
	AttachmentBlockedExtensions string `db:"attachment_blocked_extensions"`
	AttachmentMaxFileBytes      *int64 `db:"attachment_max_file_bytes"`
	AttachmentMaxFilesPerTurn   *int   `db:"attachment_max_files_per_turn"`
	AttachmentMaxTurnBytes      *int64 `db:"attachment_max_turn_bytes"`
	// The direct-to-store path. Both are pointers because a row written before the
	// columns existed reads back NULL, and the migration's own defaults are the
	// answer for that case.
	AttachmentPresignedEnabled      *bool  `db:"attachment_presigned_enabled"`
	AttachmentPresignedMaxFileBytes *int64 `db:"attachment_presigned_max_file_bytes"`
}

func workspaceSettingsToEntity(r *workspaceSettingsRecord) (*settingsdom.WorkspaceSettings, error) {
	var updatedBy *uuid.UUID
	if r.UpdatedBy != nil {
		id, err := uuid.Parse(*r.UpdatedBy)
		if err != nil {
			return nil, fmt.Errorf("settings repo: parse record updated_by %q: %w", *r.UpdatedBy, err)
		}
		updatedBy = &id
	}
	return &settingsdom.WorkspaceSettings{
		LogoKey:           r.LogoKey,
		LogoThumbKey:      r.LogoThumbKey,
		FaviconKey:        r.FaviconKey,
		FaviconThumbKey:   r.FaviconThumbKey,
		PrimaryColorLight: r.PrimaryColorLight,
		PrimaryColorDark:  r.PrimaryColorDark,
		BrandName:         r.BrandName,
		FeedbackEnabled:   r.FeedbackEnabled,
		CostCurrency:      costCurrencyFromRecord(r.CostCurrency),
		CostUSDFactor:     costUSDFactorFromRecord(r.CostUSDFactor),
		CostRubPerUSD:     r.CostRubPerUSD,
		// A row written before migration 000119 (or a fixture that inserts the
		// old column list) reads back NULLs; each helper substitutes the
		// migration's own default so an unconfigured instance behaves exactly as
		// the column default says it does.
		AttachmentBlockedExtensions:     settingsdom.ParseBlockedExtensions(r.AttachmentBlockedExtensions),
		AttachmentMaxFileBytes:          attachmentFileBytesFromRecord(r.AttachmentMaxFileBytes),
		AttachmentMaxFilesPerTurn:       attachmentFilesFromRecord(r.AttachmentMaxFilesPerTurn),
		AttachmentMaxTurnBytes:          attachmentTurnBytesFromRecord(r.AttachmentMaxTurnBytes),
		AttachmentPresignedEnabled:      attachmentPresignedEnabledFromRecord(r.AttachmentPresignedEnabled),
		AttachmentPresignedMaxFileBytes: attachmentPresignedBytesFromRecord(r.AttachmentPresignedMaxFileBytes),
		UpdatedAt:                       r.UpdatedAt,
		UpdatedBy:                       updatedBy,
	}, nil
}

// attachmentPresignedEnabledFromRecord reads the direct-path switch, defaulting
// to on: that is what migration 000119 seeds the column with, and a row written
// before the column existed must keep the behaviour the instance was installed
// with rather than silently closing the path.
func attachmentPresignedEnabledFromRecord(v *bool) bool {
	if v == nil {
		return true
	}
	return *v
}

// attachmentPresignedBytesFromRecord is the same guard for the direct path's
// ceiling, defaulting to the domain's hard 50 MiB.
func attachmentPresignedBytesFromRecord(v *int64) int64 {
	if v == nil || !settingsdom.AttachmentPresignedFileBytesInRange(*v) {
		return settingsdom.MaxAttachmentPresignedFileBytes
	}
	return *v
}

// attachmentFileBytesFromRecord substitutes the default for a missing or
// out-of-range per-file ceiling. A value the column's CHECK would refuse must
// never reach the entity, because updateRow writes the whole row back and would
// turn a stale row into an unhandled 500 on the next unrelated save.
func attachmentFileBytesFromRecord(v *int64) int64 {
	if v == nil || !settingsdom.AttachmentFileBytesInRange(*v) {
		return settingsdom.DefaultAttachmentMaxFileBytes
	}
	return *v
}

// attachmentTurnBytesFromRecord is the same guard for the per-message volume,
// whose usable range is wider.
func attachmentTurnBytesFromRecord(v *int64) int64 {
	if v == nil || !settingsdom.AttachmentTurnBytesInRange(*v) {
		return settingsdom.DefaultAttachmentMaxTurnBytes
	}
	return *v
}

// attachmentFilesFromRecord substitutes the default for a missing or
// out-of-range per-message file count.
func attachmentFilesFromRecord(v *int) int {
	if v == nil || !settingsdom.AttachmentFilesPerTurnInRange(*v) {
		return settingsdom.DefaultAttachmentMaxFilesPerTurn
	}
	return *v
}

// costCurrencyFromRecord turns the stored string into the domain type,
// defaulting to USD for anything unrecognized (an empty or stale value must
// never leave the money pills without a currency to format).
func costCurrencyFromRecord(v *string) settingsdom.CostCurrency {
	if v != nil && settingsdom.CostCurrency(*v).Valid() {
		return settingsdom.CostCurrency(*v)
	}
	return settingsdom.CostCurrencyUSD
}

// costUSDFactorFromRecord defaults a missing factor to 1 — "show exactly what
// the provider billed" — so a NULL never becomes a zero-dollar cost.
func costUSDFactorFromRecord(v *float64) float64 {
	if v == nil || *v <= 0 {
		return 1
	}
	return *v
}

// SettingsRepository is the sqlx implementation of settingsdom.Repository,
// operating on the singleton workspace_settings row (id = true, seeded by
// migration 000035).
type SettingsRepository struct {
	db *sqlx.DB
}

// NewSettingsRepository returns a new SettingsRepository.
func NewSettingsRepository(db *sqlx.DB) *SettingsRepository {
	return &SettingsRepository{db: db}
}

// Get returns the workspace settings row.
func (r *SettingsRepository) Get(ctx context.Context) (*settingsdom.WorkspaceSettings, error) {
	var rec workspaceSettingsRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+settingsColumns+` FROM workspace_settings WHERE id = true`)
	if errors.Is(err, sql.ErrNoRows) {
		// The seed row (migration 000035) always exists; ErrNoRows here would
		// mean the table was somehow emptied out from under the app.
		return nil, fmt.Errorf("settings repo: get: workspace_settings row missing")
	}
	if err != nil {
		return nil, fmt.Errorf("settings repo: get: %w", err)
	}
	return workspaceSettingsToEntity(&rec)
}

// WithLock locks the singleton row with SELECT ... FOR UPDATE for the
// duration of a transaction, invokes fn with the current row, and persists
// whatever fn returns (or writes nothing if fn returns a nil row). The lock
// serializes concurrent callers so a read-modify-write from one caller can't
// be silently overwritten by another that read its snapshot just before —
// see settingsdom.Repository.WithLock's doc comment.
func (r *SettingsRepository) WithLock(ctx context.Context, fn func(*settingsdom.WorkspaceSettings) (*settingsdom.WorkspaceSettings, error)) (*settingsdom.WorkspaceSettings, error) {
	var result *settingsdom.WorkspaceSettings
	err := WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		var rec workspaceSettingsRecord
		err := tx.GetContext(ctx, &rec, `SELECT `+settingsColumns+` FROM workspace_settings WHERE id = true FOR UPDATE`)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("settings repo: with lock: workspace_settings row missing")
		}
		if err != nil {
			return fmt.Errorf("settings repo: with lock: %w", err)
		}
		ws, err := workspaceSettingsToEntity(&rec)
		if err != nil {
			return err
		}

		updated, err := fn(ws)
		if err != nil {
			return err
		}
		if updated == nil {
			result = ws
			return nil
		}

		if err := updateRow(ctx, tx, updated); err != nil {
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

// updateRow persists s, overwriting the singleton row. Takes a *sqlx.Tx so
// WithLock's write happens inside the same transaction as its lock.
func updateRow(ctx context.Context, tx *sqlx.Tx, s *settingsdom.WorkspaceSettings) error {
	var updatedBy *string
	if s.UpdatedBy != nil {
		id := s.UpdatedBy.String()
		updatedBy = &id
	}
	currency, factor := s.CostCurrency, s.CostUSDFactor
	if !currency.Valid() {
		currency = settingsdom.CostCurrencyUSD
	}
	if !settingsdom.CostUSDFactorInRange(factor) {
		// The column's CHECK would refuse this and surface an unhandled 500.
		// Only reachable if a caller built an entity without reading the row
		// first (every real mutation goes through WithLock's read), so fall back
		// to the neutral 1 rather than trusting the bogus value.
		factor = 1
	}
	maxFile, maxTurn := s.AttachmentMaxFileBytes, s.AttachmentMaxTurnBytes
	maxFiles := s.AttachmentMaxFilesPerTurn
	if !settingsdom.AttachmentFileBytesInRange(maxFile) {
		maxFile = settingsdom.DefaultAttachmentMaxFileBytes
	}
	if !settingsdom.AttachmentFilesPerTurnInRange(maxFiles) {
		maxFiles = settingsdom.DefaultAttachmentMaxFilesPerTurn
	}
	if !settingsdom.AttachmentTurnBytesInRange(maxTurn) {
		maxTurn = settingsdom.DefaultAttachmentMaxTurnBytes
	}
	presignedEnabled := s.AttachmentPresignedEnabled
	presignedBytes := s.AttachmentPresignedMaxFileBytes
	if !settingsdom.AttachmentPresignedFileBytesInRange(presignedBytes) {
		// Same reason as the three above: the column's CHECK would turn a stale
		// entity into an unhandled 500 on an unrelated save.
		presignedBytes = settingsdom.MaxAttachmentPresignedFileBytes
	}
	_, err := tx.ExecContext(ctx, `UPDATE workspace_settings SET logo_key = $1, logo_thumb_key = $2, favicon_key = $3, favicon_thumb_key = $4, primary_color_light = $5, primary_color_dark = $6, brand_name = $7, feedback_enabled = $8, cost_currency = $9, cost_usd_factor = $10, cost_rub_per_usd = $11, attachment_blocked_extensions = $12, attachment_max_file_bytes = $13, attachment_max_files_per_turn = $14, attachment_max_turn_bytes = $15, attachment_presigned_enabled = $16, attachment_presigned_max_file_bytes = $17, updated_at = $18, updated_by = $19 WHERE id = true`,
		s.LogoKey, s.LogoThumbKey, s.FaviconKey, s.FaviconThumbKey, s.PrimaryColorLight, s.PrimaryColorDark, s.BrandName, s.FeedbackEnabled,
		string(currency), factor, s.CostRubPerUSD,
		settingsdom.FormatBlockedExtensions(s.AttachmentBlockedExtensions), maxFile, maxFiles, maxTurn,
		presignedEnabled, presignedBytes,
		s.UpdatedAt, updatedBy,
	)
	if err != nil {
		return fmt.Errorf("settings repo: update: %w", err)
	}
	return nil
}
