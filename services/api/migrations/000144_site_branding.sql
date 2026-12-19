-- 000144_site_branding.sql
-- Site branding, themes and favicon: the per-site identity the branding panel
-- edits — the same source-of-truth pattern as languages (000140): the site row
-- records what the user chose, and marker-guarded node scripts apply it into
-- the workspace (public/paca-brand.css, public/paca-theme.js, the favicon
-- files and the head injection in src/**) when the site is ready, and before
-- the first commit during provisioning.
--
--   branding        — JSONB {background, surface, text, brand, brand_secondary},
--                     hex "#rrggbb" values; '{}' means no colors were set.
--   themes_enabled  — the site offers the auto/light/dark theme switch.
--   favicon_key     — the canonical favicon bytes live in object storage (the
--                     platform favicon's model, 000035), NOT in the workspace:
--                     the workspace copy is what brand.mjs writes, and the row
--                     key is what the GET route serves. favicon_name/favicon_mime
--                     describe the stored file.

BEGIN;

ALTER TABLE sites
    ADD COLUMN IF NOT EXISTS branding JSONB NOT NULL DEFAULT '{}'::jsonb,
    ADD COLUMN IF NOT EXISTS themes_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS favicon_key TEXT,
    ADD COLUMN IF NOT EXISTS favicon_name TEXT,
    ADD COLUMN IF NOT EXISTS favicon_mime TEXT;

COMMIT;