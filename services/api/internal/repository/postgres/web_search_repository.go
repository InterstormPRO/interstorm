package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	websearchdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/websearch"
)

// WebSearchRepository persists the singleton web_search_settings row seeded by
// migration 000124. Like the docauto and image provider rows, it stores the key
// column exactly as the service handed it: sealing is the service's job, so the
// repository stays usable on an installation with no ENCRYPTION_KEY.
type WebSearchRepository struct {
	db *sqlx.DB
}

// NewWebSearchRepository returns a new WebSearchRepository.
func NewWebSearchRepository(db *sqlx.DB) *WebSearchRepository {
	return &WebSearchRepository{db: db}
}

// GetSettings reads the row. A missing row is empty settings rather than an
// error, and empty settings resolve to the environment and then to DuckDuckGo:
// an installation that lost the seeded row should still search, not fail every
// agent turn.
func (r *WebSearchRepository) GetSettings(ctx context.Context) (*websearchdom.Settings, error) {
	var row struct {
		Enabled          bool      `db:"enabled"`
		Provider         string    `db:"provider"`
		DDGLocale        string    `db:"ddg_locale"`
		SearXNGBaseURL   string    `db:"searxng_base_url"`
		SearXNGLanguages string    `db:"searxng_languages"`
		YandexIndex      string    `db:"yandex_index"`
		YandexFolderID   string    `db:"yandex_folder_id"`
		APIKeyCiphertext *string   `db:"api_key_ciphertext"`
		SearchPerMinute  int       `db:"search_per_minute"`
		FetchPerMinute   int       `db:"fetch_per_minute"`
		SavePerDay       int       `db:"save_per_day"`
		FallbackToDDG    bool      `db:"fallback_to_ddg"`
		UpdatedBy        *string   `db:"updated_by"`
		UpdatedAt        time.Time `db:"updated_at"`
	}
	err := r.db.GetContext(ctx, &row, `SELECT enabled, provider, ddg_locale, searxng_base_url,
		searxng_languages, yandex_index, yandex_folder_id, api_key_ciphertext,
		search_per_minute, fetch_per_minute, save_per_day, fallback_to_ddg,
		updated_by, updated_at
		FROM web_search_settings WHERE id`)
	if errors.Is(err, sql.ErrNoRows) {
		// The install defaults, provider left empty exactly as the seeded row has
		// it: naming a provider here would silence WEB_SEARCH_PROVIDER on a stand
		// whose row went missing, and zeroed budgets would silence the save tool.
		return websearchdom.NewDefaultSettings(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("web search repo: get settings: %w", err)
	}
	return &websearchdom.Settings{
		Enabled:          row.Enabled,
		Provider:         row.Provider,
		DDGLocale:        row.DDGLocale,
		SearXNGBaseURL:   row.SearXNGBaseURL,
		SearXNGLanguages: row.SearXNGLanguages,
		YandexIndex:      row.YandexIndex,
		YandexFolderID:   row.YandexFolderID,
		APIKeyCiphertext: row.APIKeyCiphertext,
		SearchPerMinute:  row.SearchPerMinute,
		FetchPerMinute:   row.FetchPerMinute,
		SavePerDay:       row.SavePerDay,
		FallbackToDDG:    row.FallbackToDDG,
		UpdatedBy:        stringPtrToUUIDPtr(row.UpdatedBy),
		UpdatedAt:        row.UpdatedAt,
	}, nil
}

// SaveSettings writes the whole singleton row. The ON CONFLICT target is the
// primary key, whose CHECK forces it to the one TRUE row, so an installation
// that somehow lost the seeded row gets it back instead of a silent no-op.
func (r *WebSearchRepository) SaveSettings(ctx context.Context, s *websearchdom.Settings) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO web_search_settings
		(id, enabled, provider, ddg_locale, searxng_base_url, searxng_languages,
		 yandex_index, yandex_folder_id, api_key_ciphertext,
		 search_per_minute, fetch_per_minute, save_per_day, fallback_to_ddg,
		 updated_by, updated_at)
		VALUES (TRUE, $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, NOW())
		ON CONFLICT (id) DO UPDATE SET
			enabled = EXCLUDED.enabled,
			provider = EXCLUDED.provider,
			ddg_locale = EXCLUDED.ddg_locale,
			searxng_base_url = EXCLUDED.searxng_base_url,
			searxng_languages = EXCLUDED.searxng_languages,
			yandex_index = EXCLUDED.yandex_index,
			yandex_folder_id = EXCLUDED.yandex_folder_id,
			api_key_ciphertext = EXCLUDED.api_key_ciphertext,
			search_per_minute = EXCLUDED.search_per_minute,
			fetch_per_minute = EXCLUDED.fetch_per_minute,
			save_per_day = EXCLUDED.save_per_day,
			fallback_to_ddg = EXCLUDED.fallback_to_ddg,
			updated_by = EXCLUDED.updated_by,
			updated_at = NOW()`,
		s.Enabled, s.Provider, s.DDGLocale, s.SearXNGBaseURL, s.SearXNGLanguages,
		s.YandexIndex, s.YandexFolderID, s.APIKeyCiphertext,
		s.SearchPerMinute, s.FetchPerMinute, s.SavePerDay, s.FallbackToDDG,
		uuidPtrToStringPtr(s.UpdatedBy))
	if err != nil {
		return fmt.Errorf("web search repo: save settings: %w", err)
	}
	return nil
}

// AgentWebGate answers the one question the web tools ask about an agent: is its
// switch still on. It is a separate query rather than a read of the agent row
// because the tools ask it on every call and the agent record is wide; a deleted
// or unknown agent reads as "no", so a revoked key cannot keep searching.
type AgentWebGate struct {
	db *sqlx.DB
}

// NewAgentWebGate returns a new AgentWebGate.
func NewAgentWebGate(db *sqlx.DB) *AgentWebGate {
	return &AgentWebGate{db: db}
}

// AgentMayUseWeb reports whether this agent still has web access. The soft-delete
// flag lives on accounts since migration 000066, so the read has to join it —
// agents has no deleted_at column of its own anymore.
func (g *AgentWebGate) AgentMayUseWeb(ctx context.Context, agentID uuid.UUID) (bool, error) {
	var enabled bool
	err := g.db.GetContext(ctx, &enabled, `
		SELECT a.web_enabled
		FROM agents a JOIN accounts ac ON ac.id = a.id
		WHERE a.id = $1 AND ac.deleted_at IS NULL`, agentID.String())
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("web search repo: read the agent's web switch: %w", err)
	}
	return enabled, nil
}
