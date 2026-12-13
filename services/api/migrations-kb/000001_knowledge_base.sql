-- Knowledge base schema (phase 4, task 4.2).
--
-- This database is deliberately not the main one: agent tools can reach the
-- main database, must never reach the vector store, and the search path must
-- not be able to write. Two roles enforce that at the grant level:
--
--   kb_app    — schema owner. Runs this migration, ingests, writes bindings.
--   kb_reader — SELECT only. Query-time search and the rag_* tools.
--
-- {{embedding_dim}} is rendered by internal/platform/kbdb from
-- embedding_settings.dimension before this file executes. pgvector stores the
-- width in the column type, so it is fixed once, at first migration, and
-- verified on every boot (kbdb.EnsureDimension) — switching the embedding
-- provider to a different width afterwards must fail loudly instead of
-- silently returning garbage similarity.

-- knowledge_bases ---------------------------------------------------------------------------------

-- workspace_id: Interstorm PRO is single-workspace today (workspace_settings is a
-- singleton, see migration 000035). The column exists so introducing real
-- workspaces later is a data migration, not a schema rebuild; every row
-- carries the zero UUID for now.
CREATE TABLE IF NOT EXISTS knowledge_bases (
	id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
	workspace_id  UUID NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
	project_id    UUID,
	name          TEXT NOT NULL,
	description   TEXT NOT NULL DEFAULT '',
	chunk_size    INTEGER NOT NULL DEFAULT 800 CHECK (chunk_size > 0),
	chunk_overlap INTEGER NOT NULL DEFAULT 150 CHECK (chunk_overlap >= 0 AND chunk_overlap < chunk_size),
	created_by    UUID,
	created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
	updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS knowledge_bases_workspace_name_uniq
	ON knowledge_bases (workspace_id, lower(name));
CREATE INDEX IF NOT EXISTS knowledge_bases_project_idx
	ON knowledge_bases (project_id) WHERE project_id IS NOT NULL;

-- kb_documents ------------------------------------------------------------------------------------

-- source_type/source_ref identify where a document came from: an uploaded
-- file (no ref), a project doc (its id in the main database), or a web page
-- (its normalised URL). The two partial unique indexes below are the dedupe
-- contract of task 4.3/4.6: re-ingesting the same thing is a no-op, never a
-- second copy. There is no foreign key to the main database — the two
-- databases have separate credentials and separate lifetimes, so references
-- are plain UUIDs and cleanup is the application's job.
CREATE TABLE IF NOT EXISTS kb_documents (
	id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
	kb_id        UUID NOT NULL REFERENCES knowledge_bases(id) ON DELETE CASCADE,
	source_name  TEXT NOT NULL,
	source_type  TEXT NOT NULL DEFAULT 'upload' CHECK (source_type IN ('upload', 'project_doc', 'web')),
	source_ref   TEXT,
	source_url   TEXT NOT NULL DEFAULT '',
	mime         TEXT NOT NULL DEFAULT '',
	bytes        BIGINT NOT NULL DEFAULT 0 CHECK (bytes >= 0),
	sha256       TEXT NOT NULL DEFAULT '',
	added_by     UUID,
	added_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
	updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
	status       TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'processing', 'ready', 'failed')),
	error        TEXT NOT NULL DEFAULT '',
	chunk_count  INTEGER NOT NULL DEFAULT 0 CHECK (chunk_count >= 0),
	processed_at TIMESTAMPTZ
);

CREATE UNIQUE INDEX IF NOT EXISTS kb_documents_source_uniq
	ON kb_documents (kb_id, source_type, source_ref) WHERE source_ref IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS kb_documents_upload_sha_uniq
	ON kb_documents (kb_id, sha256) WHERE source_ref IS NULL;
CREATE INDEX IF NOT EXISTS kb_documents_kb_added_idx
	ON kb_documents (kb_id, added_at DESC);
CREATE INDEX IF NOT EXISTS kb_documents_status_idx
	ON kb_documents (status) WHERE status <> 'ready';

-- kb_chunks ---------------------------------------------------------------------------------------

-- embedding is nullable: a chunk exists from the moment it is split (and is
-- findable through the ILIKE fallback) before its batched embedding call
-- finishes, and stays null forever if that call failed.
--
-- HNSW is built as a partial index on "has an embedding" rather than the
-- spec's "WHERE status = 'ready'": a partial index predicate may only
-- reference its own table, and status lives on kb_documents. Readiness is
-- enforced by joining kb_documents on status = 'ready' in the search query,
-- which then uses this index exactly as the spec intends.
CREATE TABLE IF NOT EXISTS kb_chunks (
	id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
	document_id UUID NOT NULL REFERENCES kb_documents(id) ON DELETE CASCADE,
	kb_id       UUID NOT NULL REFERENCES knowledge_bases(id) ON DELETE CASCADE,
	chunk_index INTEGER NOT NULL CHECK (chunk_index >= 0),
	heading     TEXT NOT NULL DEFAULT '',
	content     TEXT NOT NULL,
	token_count INTEGER NOT NULL DEFAULT 0 CHECK (token_count >= 0),
	embedding   vector({{embedding_dim}}),
	created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS kb_chunks_document_idx
	ON kb_chunks (document_id, chunk_index);
CREATE INDEX IF NOT EXISTS kb_chunks_kb_idx
	ON kb_chunks (kb_id);
-- ILIKE fallback when no embedding provider is configured or the query is
-- purely lexical (task 4.7 is skipped, but the spec's fallback stays).
CREATE INDEX IF NOT EXISTS kb_chunks_content_trgm_idx
	ON kb_chunks USING gin (content gin_trgm_ops);
CREATE INDEX IF NOT EXISTS kb_chunks_embedding_hnsw_idx
	ON kb_chunks USING hnsw (embedding vector_cosine_ops) WITH (m = 16, ef_construction = 64)
	WHERE embedding IS NOT NULL;

-- agent_kb_bindings -------------------------------------------------------------------------------

-- Which agent may search which knowledge base. Lives here, not in the main
-- database, and deliberately has no foreign key to agents: it is written by
-- the API through kb_app and cleaned up when an agent is deleted (see
-- service/agent's binding cleaner), so a stale row can never block a delete.
CREATE TABLE IF NOT EXISTS agent_kb_bindings (
	id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
	agent_id   UUID NOT NULL,
	kb_id      UUID NOT NULL REFERENCES knowledge_bases(id) ON DELETE CASCADE,
	enabled    BOOLEAN NOT NULL DEFAULT TRUE,
	created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
	UNIQUE (agent_id, kb_id)
);

CREATE INDEX IF NOT EXISTS agent_kb_bindings_agent_idx
	ON agent_kb_bindings (agent_id);
CREATE INDEX IF NOT EXISTS agent_kb_bindings_kb_idx
	ON agent_kb_bindings (kb_id);

-- kb_meta -----------------------------------------------------------------------------------------

-- Small key/value store for facts about this database itself. Today only
-- embedding_dim, the width the tables above were created with.
CREATE TABLE IF NOT EXISTS kb_meta (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

-- Grants ------------------------------------------------------------------------------------------

-- kb_app owns everything above (it ran this migration), so it needs nothing
-- extra. kb_reader gets read-only access and nothing else. The role is
-- created by deploy/kb/init-kb-db.sh, outside this transaction (roles are
-- cluster-wide), so a missing role here is not an error — a deployment that
-- skipped the init script simply has no reader until it is fixed, and
-- kbdb.VerifyReader refuses to start rather than silently searching as
-- kb_app.
DO $$
BEGIN
	IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'kb_reader') THEN
		EXECUTE 'GRANT USAGE ON SCHEMA public TO kb_reader';
		EXECUTE 'GRANT SELECT ON ALL TABLES IN SCHEMA public TO kb_reader';
		EXECUTE 'ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT ON TABLES TO kb_reader';
	END IF;
END
$$;
