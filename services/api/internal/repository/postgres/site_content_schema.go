package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// contentSchemaRecord is the sqlx view of site_content_schemas
// (migration 000133_site_content_schemas.sql).
type contentSchemaRecord struct {
	Collections json.RawMessage `db:"collections"`
	DumpedAt    time.Time       `db:"dumped_at"`
}

// GetContentSchema returns the site's cached content-schema dump;
// sitedom.ErrContentSchemaMissing when the site has never been dumped.
func (r *SiteRepository) GetContentSchema(ctx context.Context, siteID uuid.UUID) (*sitedom.ContentSchemaDump, error) {
	var rec contentSchemaRecord
	err := r.db.GetContext(ctx, &rec, `SELECT collections, dumped_at FROM site_content_schemas WHERE site_id = $1`, siteID.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sitedom.ErrContentSchemaMissing
		}
		return nil, err
	}
	collections := rec.Collections
	if len(collections) == 0 {
		collections = json.RawMessage(`[]`)
	}
	var out []sitedom.ContentCollection
	if err := json.Unmarshal(collections, &out); err != nil {
		return nil, err
	}
	return &sitedom.ContentSchemaDump{Collections: out, DumpedAt: rec.DumpedAt}, nil
}

// PutContentSchema upserts the site's cached dump — one row per site, the
// latest dump wins (the plan's "обновление при сохранении/публикации").
func (r *SiteRepository) PutContentSchema(ctx context.Context, siteID uuid.UUID, dump *sitedom.ContentSchemaDump) error {
	collections, err := json.Marshal(dump.Collections)
	if err != nil {
		return err
	}
	if len(dump.Collections) == 0 {
		collections = json.RawMessage(`[]`)
	}
	_, err = r.db.ExecContext(ctx, `
		INSERT INTO site_content_schemas (site_id, collections, dumped_at)
		VALUES ($1, $2::jsonb, $3)
		ON CONFLICT (site_id) DO UPDATE
		SET collections = EXCLUDED.collections, dumped_at = EXCLUDED.dumped_at, updated_at = NOW()`,
		siteID.String(), string(collections), dump.DumpedAt,
	)
	return err
}
