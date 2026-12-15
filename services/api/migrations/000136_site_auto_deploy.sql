-- 000136_site_auto_deploy.sql
-- Auto-deploy and rollback (slice G of the Astro Sites growth plan).
-- sites.auto_deploy is the per-site switch: once a site has had its first
-- successful deploy, every push into its Git repository rebuilds and ships
-- to the last successful destination (decision 4). It defaults to FALSE —
-- auto-deploy is opt-in per site, and the site card's toggle is the only
-- writer.
--
-- site_deploys.rollback_of links a rollback's ledger row to the successful
-- deploy it rolls back to (decision 5): the journal keeps the whole chain —
-- "this version was rebuilt from that commit on that deploy's request". The
-- link is SET NULL so history outlives the row it points at.

BEGIN;

ALTER TABLE sites
    ADD COLUMN IF NOT EXISTS auto_deploy BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE site_deploys
    ADD COLUMN IF NOT EXISTS rollback_of UUID REFERENCES site_deploys(id) ON DELETE SET NULL;

COMMIT;