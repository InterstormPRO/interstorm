-- 000142_site_interstorm_hosting.sql
-- The built-in site hosting is the instance's own ("Интершторм"), not a
-- separate product: the hosting_mode value 'paca' becomes 'interstorm', and a
-- site's address {slug}.<base domain> becomes an instance-wide resource — the
-- base domain is one per deployment, so a slug may no longer repeat across
-- projects.
--
--   hosting_mode  'paca' → 'interstorm' (the ck_sites_hosting_mode set is
--               rebuilt around the new spelling; no alias is kept — the API,
--               the web client and this value move together).
--   uq_sites_slug_live replaces uq_sites_project_slug: uniqueness over
--               lower(slug) across every LIVE site of the instance, because
--               two projects minting the same subdomain would collide on the
--               hostname and on the hosting volume's dist/<slug> directory.
--
-- Live rows that already share a slug are renamed here — the earliest row
-- keeps the slug, the later ones get a deterministic '-<short id>' suffix
-- (grown until it is unique) so the new index can be created. Renaming a slug
-- moves the site's address and its dist/<slug> directory: the served tree is
-- re-placed and the gateway entry re-pointed by the next publish, so a site
-- that is never republished keeps its old directory until then.

BEGIN;

-- The constraint is dropped before the data moves, not after: while the old
-- set still lists ('paca', 'external'), the UPDATE below writes a row the
-- database refuses, and the whole migration aborts on any install that has a
-- site on the built-in hosting. An empty sites table hides that ordering, so
-- it only shows up on real data.
ALTER TABLE sites DROP CONSTRAINT IF EXISTS ck_sites_hosting_mode;

UPDATE sites SET hosting_mode = 'interstorm' WHERE hosting_mode = 'paca';

ALTER TABLE sites
    ADD CONSTRAINT ck_sites_hosting_mode CHECK (hosting_mode IN ('interstorm', 'external'));

-- Slug collisions: keep the oldest live row per lower(slug) and rename the
-- rest. The suffix comes from the row's own id, so a re-run of this file on an
-- already-renamed database finds nothing to do.
DO $$
DECLARE
    r         RECORD;
    id_hex    TEXT;
    candidate TEXT;
    width     INT;
    taken     BOOLEAN;
BEGIN
    FOR r IN
        WITH ranked AS (
            SELECT id, row_number() OVER (
                       PARTITION BY lower(slug) ORDER BY created_at, id
                   ) AS rn
            FROM sites
            WHERE deleted_at IS NULL
        )
        SELECT s.id, s.slug
        FROM sites s
        JOIN ranked k ON k.id = s.id
        WHERE k.rn > 1
        ORDER BY s.id
    LOOP
        id_hex := replace(r.id::text, '-', '');
        -- Widen the id-derived suffix until the candidate is free; the slug
        -- head shrinks by the same amount so the whole candidate stays inside
        -- DNS's 63-character label limit.
        FOREACH width IN ARRAY ARRAY[8, 12, 16, 24, 32] LOOP
            candidate := rtrim(left(r.slug, 62 - width), '-') || '-' || left(id_hex, width);
            SELECT EXISTS (
                SELECT 1 FROM sites
                WHERE deleted_at IS NULL AND lower(slug) = lower(candidate) AND id <> r.id
            ) INTO taken;
            EXIT WHEN NOT taken;
        END LOOP;
        -- Even a full id collided with a real slug: a random tail is the last
        -- resort — what the index needs is a free name, not a derivable one.
        WHILE taken LOOP
            candidate := rtrim(left(r.slug, 54), '-') || '-' || substr(md5(random()::text), 1, 8);
            SELECT EXISTS (
                SELECT 1 FROM sites
                WHERE deleted_at IS NULL AND lower(slug) = lower(candidate) AND id <> r.id
            ) INTO taken;
        END LOOP;
        UPDATE sites SET slug = candidate, updated_at = NOW() WHERE id = r.id;
    END LOOP;
END $$;

DROP INDEX IF EXISTS uq_sites_project_slug;
CREATE UNIQUE INDEX IF NOT EXISTS uq_sites_slug_live
    ON sites (lower(slug)) WHERE deleted_at IS NULL;

COMMIT;
