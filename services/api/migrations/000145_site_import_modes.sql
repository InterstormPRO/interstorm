-- 000145_site_import_modes.sql
-- Import modes (growth-plan follow-up): the ledger row records which kind of
-- import the user asked for, because the two write different things into the
-- workspace:
--
--   'content' — the original behaviour: pages become entries of a content
--               collection (texts, pictures, structure), the starter's design
--               stays.
--   'html'    — pages are mirrored as raw HTML with their scripts: same-origin
--               assets are localized into public/paca-imported/<host>/... and
--               the page lands at its own route (src/pages/<path>.html), so the
--               published site keeps running the source's JavaScript.
--
-- mode mirrors the Go constants in internal/domain/site: the repository INSERT
-- passes mode explicitly, so a zero value would be rejected here rather than
-- silently stored.

BEGIN;

ALTER TABLE site_imports
    ADD COLUMN IF NOT EXISTS mode TEXT NOT NULL DEFAULT 'content';

ALTER TABLE site_imports
    ADD CONSTRAINT ck_site_imports_mode CHECK (mode IN ('content', 'html'));

COMMIT;