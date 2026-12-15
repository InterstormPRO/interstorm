-- 000139_site_imports.sql
-- Import by URL (growth-plan slice L, decision 13): pages of an existing
-- public site migrate into this site's content collections as editable
-- entries — texts, images and structure, never a clone of the source's
-- markup or styling. The scenario is "we moved off the old site": the
-- content arrives, the design is the starter's.
--
-- site_imports is the import ledger, one row per import request, shaped
-- exactly like site_deploys: the row is written on the request path and the
-- crawl-plus-write runs off it, so the wizard polls progress instead of
-- holding one connection open for a crawl that can take minutes.
--
--   source_url      — the site the pages are imported from (the URL the
--                     user typed, normalised to its origin)
--   collection      — the content collection the entries were written into;
--                     empty until the run resolves one
--   status          — pending -> running -> success | failed
--   total_count     — how many pages the request selected
--   imported_count  — how many of them became content entries
--   pages           — the per-page report (source url, entry path, image
--                     count, refusal reason). JSONB on purpose: it is a
--                     report the UI renders, never a set rows are queried by.

BEGIN;

CREATE TABLE IF NOT EXISTS site_imports (
    id         UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    site_id    UUID        NOT NULL REFERENCES sites (id) ON DELETE CASCADE,
    source_url TEXT        NOT NULL,
    collection TEXT        NOT NULL DEFAULT '',
    -- Mirrored exactly by the Go constants in internal/domain/site: the
    -- repository INSERT passes status explicitly, so a zero value would be
    -- rejected here rather than silently stored.
    status     TEXT        NOT NULL DEFAULT 'pending',
    total_count    INTEGER NOT NULL DEFAULT 0,
    imported_count INTEGER NOT NULL DEFAULT 0,
    pages      JSONB       NOT NULL DEFAULT '[]'::jsonb,
    error_message TEXT,
    created_by UUID,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT ck_site_imports_status CHECK (status IN ('pending', 'running', 'success', 'failed'))
);

-- The import history of one site, newest first — the panel's list and the
-- polling read of the running row.
CREATE INDEX IF NOT EXISTS idx_site_imports_site
    ON site_imports (site_id, created_at DESC);

COMMIT;
