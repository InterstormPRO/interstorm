BEGIN;

CREATE TABLE IF NOT EXISTS llm_catalog_settings (
    id                 BOOLEAN     PRIMARY KEY DEFAULT TRUE CHECK (id),
    disabled_providers JSONB       NOT NULL DEFAULT '[]'::jsonb,
    model_overrides    JSONB       NOT NULL DEFAULT '{}'::jsonb,
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_by         UUID        REFERENCES users(id) ON DELETE SET NULL,
    CONSTRAINT ck_llm_catalog_disabled_providers_array
        CHECK (jsonb_typeof(disabled_providers) = 'array'),
    CONSTRAINT ck_llm_catalog_model_overrides_object
        CHECK (jsonb_typeof(model_overrides) = 'object')
);

INSERT INTO llm_catalog_settings (id) VALUES (TRUE) ON CONFLICT (id) DO NOTHING;

COMMIT;
