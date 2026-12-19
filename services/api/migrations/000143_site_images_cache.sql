-- 000143_site_images_cache.sql
-- Sites image library cache: the library listing (public/images plus the
-- .metadata.json details) is produced by a node script run inside the site's
-- environment, which costs an HTTP hop to the runner, a container exec and a
-- directory walk — seconds, for an answer that is almost always the one the
-- previous request got. One row per site holds the last listing, so a young
-- cache answers the read outright and a stale one answers it while the refresh
-- runs behind the response (stale-while-revalidate).
--
-- The dump JSONB is the array of SiteImage objects the listing script returned
-- verbatim — {"name","url","size","alt","focalPoint","crop"} — and the API
-- layer owns its shape, exactly like site_content_schemas.collections.
--
-- Every mutation of the library (upload, AI generation, metadata edit, delete,
-- an import that landed a picture) deletes the row instead of rewriting it: the
-- environment is the source of truth, and a row that can only be young or
-- absent can never claim a picture is missing that the user just uploaded.

BEGIN;

CREATE TABLE IF NOT EXISTS site_images_cache (
    site_id    UUID        PRIMARY KEY REFERENCES sites (id) ON DELETE CASCADE,
    -- The listed images — see the header comment.
    dump       JSONB       NOT NULL DEFAULT '[]'::jsonb,
    -- When the listing ran; the read path's freshness window compares against
    -- this, not against updated_at, so a re-write of unchanged bytes still
    -- counts as fresh.
    dumped_at  TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

COMMIT;
