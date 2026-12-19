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

// siteImagesCacheRecord is the sqlx view of site_images_cache
// (migration 000143_site_images_cache.sql).
type siteImagesCacheRecord struct {
	Dump     json.RawMessage `db:"dump"`
	DumpedAt time.Time       `db:"dumped_at"`
}

// GetSiteImagesCache returns the site's cached library listing;
// sitedom.ErrSiteImagesCacheMissing when nothing is cached (never listed, or a
// mutation dropped the row).
func (r *SiteRepository) GetSiteImagesCache(ctx context.Context, siteID uuid.UUID) (*sitedom.SiteImagesDump, error) {
	var rec siteImagesCacheRecord
	err := r.db.GetContext(ctx, &rec, `SELECT dump, dumped_at FROM site_images_cache WHERE site_id = $1`, siteID.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sitedom.ErrSiteImagesCacheMissing
		}
		return nil, err
	}
	images := rec.Dump
	if len(images) == 0 {
		images = json.RawMessage(`[]`)
	}
	var out []sitedom.SiteImage
	if err := json.Unmarshal(images, &out); err != nil {
		return nil, err
	}
	return &sitedom.SiteImagesDump{Images: out, DumpedAt: rec.DumpedAt}, nil
}

// PutSiteImagesCache upserts the cached listing — one row per site, the latest
// walk of public/images wins.
func (r *SiteRepository) PutSiteImagesCache(ctx context.Context, siteID uuid.UUID, dump *sitedom.SiteImagesDump) error {
	images, err := json.Marshal(dump.Images)
	if err != nil {
		return err
	}
	if len(dump.Images) == 0 {
		images = json.RawMessage(`[]`)
	}
	_, err = r.db.ExecContext(ctx, `
		INSERT INTO site_images_cache (site_id, dump, dumped_at)
		VALUES ($1, $2::jsonb, $3)
		ON CONFLICT (site_id) DO UPDATE
		SET dump = EXCLUDED.dump, dumped_at = EXCLUDED.dumped_at, updated_at = NOW()`,
		siteID.String(), string(images), dump.DumpedAt,
	)
	return err
}

// DeleteSiteImagesCache drops the cached listing so the next read walks the
// library again. Missing row is not an error: every library mutation calls this,
// including the ones on a site that was never listed.
func (r *SiteRepository) DeleteSiteImagesCache(ctx context.Context, siteID uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM site_images_cache WHERE site_id = $1`, siteID.String())
	return err
}
