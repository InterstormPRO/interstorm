-- 000099_embedding_settings.sql
-- Embedding provider for the RAG knowledge base (phase 4, task 4.1).
--
-- A singleton row, using the same id-boolean trick as workspace_settings
-- (migration 000035), holding the instance-wide provider that vectorises KB
-- chunks and search queries:
--
--   provider           - native (built into the API, offline), ollama, or
--                        openai_compatible;
--   base_url           - endpoint of the two HTTP providers, empty for native;
--   model              - model id from embedding_models.json;
--   dimension          - vector width the model produces. It is NOT free-form
--                        input: the service copies it from the catalog on every
--                        update, and the kb-db schema is created with it
--                        (services/api/migrations-kb/000001_knowledge_base.sql,
--                        rendered by the runner);
--   api_key_ciphertext - AES-256-GCM ciphertext from internal/platform/secret,
--                        never returned by the API.
--
-- The seed row selects the built-in provider, so a fresh instance can ingest
-- and search without any external service, key, or ENCRYPTION_KEY set.

BEGIN;

CREATE TABLE IF NOT EXISTS embedding_settings (
	id BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (id),
	provider TEXT NOT NULL DEFAULT 'native'
		CHECK (provider IN ('native', 'ollama', 'openai_compatible')),
	base_url TEXT NOT NULL DEFAULT '',
	model TEXT NOT NULL DEFAULT 'interstorm-hash-v1',
	dimension INTEGER NOT NULL DEFAULT 1536 CHECK (dimension > 0),
	api_key_ciphertext TEXT,
	updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
	updated_by UUID REFERENCES users(id) ON DELETE SET NULL
);

INSERT INTO embedding_settings (id) VALUES (TRUE) ON CONFLICT (id) DO NOTHING;

COMMIT;
