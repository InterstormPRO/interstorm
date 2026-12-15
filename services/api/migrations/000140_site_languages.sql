-- 000140_site_languages.sql
-- Multilingual sites (growth-plan slice L, decision 15): one site can serve
-- several languages. Astro's own i18n routing does the serving; the site row
-- records what the user chose, so the CMS can offer its language pickers and
-- the workspace can be configured to match:
--
--   locales        — JSONB array of language tags in display order, e.g.
--                    ["en","ru"]. [] means a single-language site, which is
--                    every site that predates this migration.
--   default_locale — the language a new entry starts in and the one Astro
--                    serves without a URL prefix; '' when the site is
--                    single-language.
--
-- Unlike lead_tags the array has a meaningful order (the first tag is the
-- default a new entry picks), so it is stored exactly as validated and never
-- sorted by the repository.

BEGIN;

ALTER TABLE sites
    ADD COLUMN IF NOT EXISTS locales JSONB NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS default_locale TEXT NOT NULL DEFAULT '';

COMMIT;
