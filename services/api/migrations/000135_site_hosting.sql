-- 000135_site_hosting.sql
-- Sites hosting and domain (slice F of the Astro Sites growth plan): where
-- a built site is served from and under which address. hosting_mode picks
-- the hosting path — 'paca' means the instance host serves the site (a Caddy
-- site block per site, automatic TLS, subdomain {slug}.<base domain>),
-- 'external' means a user-managed server reached through the existing SSH/HTTP
-- publish targets. domain is the site's own hostname (nullable — the Paca
-- hosting path derives one from the slug), public_url is the address the site
-- answers on (nullable until the first publish/configure).
--
-- Existing rows get 'external': they predate Paca hosting and already publish
-- to their own targets. New sites are created in 'paca' mode by the service
-- layer (the growth plan's default for a new site); the repository INSERT
-- passes the column explicitly, so the migration's DEFAULT only ever applies
-- to the backfill of pre-existing rows.

BEGIN;

ALTER TABLE sites
    ADD COLUMN IF NOT EXISTS hosting_mode TEXT NOT NULL DEFAULT 'external',
    ADD COLUMN IF NOT EXISTS domain TEXT,
    ADD COLUMN IF NOT EXISTS public_url TEXT;

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'ck_sites_hosting_mode') THEN
        ALTER TABLE sites ADD CONSTRAINT ck_sites_hosting_mode CHECK (hosting_mode IN ('paca', 'external'));
    END IF;
END $$;

COMMIT;