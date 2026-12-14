-- 000111_image_provider_settings.sql
-- Admin-managed image generation provider (OpenAI-compatible
-- /images/generations protocol). A singleton row: the superadmin configures
-- the endpoint once on the settings page and every agent can generate images
-- through it. Empty base_url/model means "not configured", which is also what
-- the IMAGE_PROVIDER_* environment fallback covers.

BEGIN;

CREATE TABLE IF NOT EXISTS image_provider_settings (
    id                    BOOLEAN     PRIMARY KEY DEFAULT TRUE CHECK (id),
    base_url              TEXT        NOT NULL DEFAULT '',
    api_key_ciphertext    TEXT,
    model                 TEXT        NOT NULL DEFAULT '',
    default_size          TEXT        NOT NULL DEFAULT '1024x1024',
    updated_by            UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO image_provider_settings (id) VALUES (TRUE) ON CONFLICT (id) DO NOTHING;

COMMIT;
