-- 000124_web_search_settings.sql
-- Admin-managed web search: which engine the agent tools ask, and what it may
-- spend. A singleton row, exactly like docauto_provider_settings (000123) —
-- one deployment answers for every agent, so the choice of a paid index stays
-- an administrator's decision rather than something an agent can walk into.
--
-- 'ddg' is the default because it needs no credential: a fresh installation
-- gets working search out of the box. 'searxng' is the same without a key and
-- with the engine mix chosen on the operator's own instance, which is how a
-- deployment with no outbound path to foreign search engines still searches.
-- 'yandex' is the paid one and is billed per request.
--
-- api_key_ciphertext holds ciphertext only (internal/platform/secret) and is
-- never returned by the API; the settings page learns "a key is stored".

BEGIN;

CREATE TABLE IF NOT EXISTS web_search_settings (
    id                 BOOLEAN     PRIMARY KEY DEFAULT TRUE CHECK (id),
    -- The whole feature's master switch, for air-gapped and compliance stands.
    enabled            BOOLEAN     NOT NULL DEFAULT TRUE,
    -- An empty provider means "follow WEB_SEARCH_PROVIDER, and if the
    -- environment is silent too, ddg". The seeded row is therefore empty
    -- rather than 'ddg': an installation that configures its engine through
    -- deployment variables keeps working until someone opens this form.
    provider           TEXT        NOT NULL DEFAULT ''
                                       CHECK (provider IN ('','ddg','searxng','yandex')),
    -- DuckDuckGo's kl parameter: a region, not a bare language ('ru-ru').
    ddg_locale         TEXT        NOT NULL DEFAULT '',
    searxng_base_url   TEXT        NOT NULL DEFAULT '',
    searxng_languages  TEXT        NOT NULL DEFAULT '',
    yandex_index       TEXT        NOT NULL DEFAULT ''
                                       CHECK (yandex_index IN ('','ru','tr','world')),
    -- The Search API v2 bills a Yandex Cloud folder, so the key alone does not
    -- identify an account. Empty means "the key's catalog implies it".
    yandex_folder_id   TEXT        NOT NULL DEFAULT '',
    api_key_ciphertext TEXT,
    -- Per-agent budgets, because every agent shares this deployment's egress
    -- address and an unmetered tool lets one chatty conversation get the whole
    -- stand blocked at the search engine.
    search_per_minute  INT         NOT NULL DEFAULT 12 CHECK (search_per_minute BETWEEN 1 AND 120),
    fetch_per_minute   INT         NOT NULL DEFAULT 12 CHECK (fetch_per_minute BETWEEN 1 AND 120),
    -- A saved page is refetched every KB_WEB_REFRESH_INTERVAL forever, so
    -- writing into a knowledge base is the one web action capped per day.
    save_per_day       INT         NOT NULL DEFAULT 20 CHECK (save_per_day BETWEEN 0 AND 200),
    -- Asking a second engine after the first came back empty changes which
    -- provider sees the query, so it is opt-in rather than a silent chain.
    fallback_to_ddg    BOOLEAN     NOT NULL DEFAULT FALSE,
    updated_by         UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO web_search_settings (id) VALUES (TRUE) ON CONFLICT (id) DO NOTHING;

COMMIT;
