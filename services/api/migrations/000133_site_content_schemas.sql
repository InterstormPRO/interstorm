-- 000133_site_content_schemas.sql
-- Sites content (slice B of the Astro Sites architecture plan): the cache
-- of the content-schema dump. A node script run inside the site's
-- environment (ExecInEnvironment) walks the Astro project's content
-- collections — bootstrapping one when the starter ships none — and dumps
-- every collection's Zod schema (in JSON-Schema form) plus the list of its
-- entry files. The dump lands here, one row per site, and the CMS editor
-- renders its forms from the cached schemas; the cache refreshes on every
-- save (and on the explicit refresh endpoint), so a schema edit in the
-- code shows up in the forms without a manual sync.
--
-- The collections JSONB is an array of
--   {"name": ..., "schema": <JSON Schema>, "entry_paths": [...]}
-- written by the dump script verbatim; the API layer owns its shape.

BEGIN;

CREATE TABLE IF NOT EXISTS site_content_schemas (
    site_id   UUID        PRIMARY KEY REFERENCES sites (id) ON DELETE CASCADE,
    -- The dumped collections — see the header comment.
    collections JSONB     NOT NULL DEFAULT '[]'::jsonb,
    -- When the dump ran; a stale cache is a UX detail, never correctness
    -- (every save refreshes it), so the editor may show it as "updated at".
    dumped_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

COMMIT;