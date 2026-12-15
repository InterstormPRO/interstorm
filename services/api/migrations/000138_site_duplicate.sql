-- 000138_site_duplicate.sql
-- Site duplication (growth-plan slice L, decision 12): a site can be copied
-- into a new site — the same Astro project files and content, a NEW
-- environment, and deliberately no inheritance of the original's public
-- address or lead intake (a duplicate must never steal where the original's
-- traffic goes).
--
--   clone_from_site_id — the site whose workspace the provisioning worker
--                        copies instead of scaffolding a starter. NULL on
--                        every regular site. SET NULL so deleting the source
--                        later never damages the copy's row; the copy has
--                        already been provisioned by then, and provenance is
--                        informational after that.
--
-- The repository the copy pushes to is the existing sites.repository_id
-- (migration 000132): the Git provider SPI cannot create repositories, so
-- the user pre-creates an empty one and links it in the same request.

BEGIN;

ALTER TABLE sites
    ADD COLUMN IF NOT EXISTS clone_from_site_id UUID REFERENCES sites(id) ON DELETE SET NULL;

COMMIT;
