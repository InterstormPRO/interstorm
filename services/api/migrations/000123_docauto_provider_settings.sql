-- 000123_docauto_provider_settings.sql
-- Admin-managed provider for the document-automation blocks' extraction layer.
-- A singleton row, exactly like image_provider_settings (000111): the
-- superadmin chooses once where the parse block gets its model from, and every
-- automation uses that. extract_source decides which of the three answers is
-- used — 'env' keeps an installation on its DOCAUTO_LLM_* variables, 'meetings'
-- reuses the protocol provider configured under Встречи, 'own' points the
-- block at its own endpoint. 'env' is the default so an existing deployment
-- behaves precisely as it did before this table existed.
--
-- The key is stored sealed (internal/platform/secret) and never returned by the
-- API; only "a key is stored" reaches the settings page.

BEGIN;

CREATE TABLE IF NOT EXISTS docauto_provider_settings (
    id                       BOOLEAN     PRIMARY KEY DEFAULT TRUE CHECK (id),
    extract_source           TEXT        NOT NULL DEFAULT 'env'
                                           CHECK (extract_source IN ('env','meetings','own')),
    extract_base_url         TEXT        NOT NULL DEFAULT '',
    extract_model            TEXT        NOT NULL DEFAULT '',
    extract_api_key_ciphertext TEXT,
    updated_by               UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    updated_at               TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO docauto_provider_settings (id) VALUES (TRUE) ON CONFLICT (id) DO NOTHING;

COMMIT;
