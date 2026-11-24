-- 000095_agent_memories.sql
-- Long-term memory for agents: short, self-contained facts an agent chose to
-- keep across conversations ("the staging deploy runs on Fridays", "this
-- project's API lives in services/api").
--
-- The transcript is already the short-term memory — a chat turn rebuilds its
-- context from agent_conversation_events (see
-- docs/ai-agent/chat-agent.md). This table is the other half: what survives a
-- conversation, so the user never has to repeat it.
--
-- Scoping:
--   agent_id    — whose memory it is. A memory never crosses agents.
--   project_id  — the project the memory was learned in, NULL for a global
--                 (project-less) conversation. Retrieval is exact-match on
--                 this scope, so a project's memories can never leak into
--                 another project through a global agent invited into both.
--   account_id  — who taught it, when a human was involved. Attribution
--                 only (the UI shows "remembered from <user>"); NULL for
--                 something an agent saved on its own initiative.
--
-- embedding stays nullable and is unused by phase 2: retrieval is a plain
-- case-insensitive substring match over content (top 3), which needs no
-- model call at all. The column exists so a later phase can add vector
-- search without another migration, and is only created when pgvector is
-- actually installed — the default deployment uses postgres:16-alpine, which
-- has no pgvector, and a plain ILIKE must keep working there.
--
-- ON DELETE CASCADE from agents means deleting an agent forgets everything it
-- ever remembered. IF NOT EXISTS / pg_constraint guards keep this safe to
-- re-run.

BEGIN;

CREATE TABLE IF NOT EXISTS agent_memories (
    id           UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    agent_id     UUID        NOT NULL,
    project_id   UUID,
    account_id   UUID,
    content      TEXT        NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_used_at TIMESTAMPTZ,
    CONSTRAINT fk_agent_memories_agent
        FOREIGN KEY (agent_id)
        REFERENCES agents(id)
        ON DELETE CASCADE,
    CONSTRAINT fk_agent_memories_project
        FOREIGN KEY (project_id)
        REFERENCES projects(id)
        ON DELETE CASCADE,
    CONSTRAINT fk_agent_memories_account
        FOREIGN KEY (account_id)
        REFERENCES users(id)
        ON DELETE SET NULL
);

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'agent_memories_content_not_blank'
    ) THEN
        ALTER TABLE agent_memories
            ADD CONSTRAINT agent_memories_content_not_blank
            CHECK (length(btrim(content)) > 0) NOT VALID;
    END IF;
END $$;

ALTER TABLE agent_memories
    VALIDATE CONSTRAINT agent_memories_content_not_blank;

-- Recall reads one agent's memories for one scope, newest first.
CREATE INDEX IF NOT EXISTS idx_agent_memories_agent_project_created
    ON agent_memories (agent_id, project_id, created_at DESC);

-- The "Память" settings section lists every memory of an agent, newest first.
CREATE INDEX IF NOT EXISTS idx_agent_memories_agent_created
    ON agent_memories (agent_id, created_at DESC);

-- Optional pgvector column — see the header. Added only where the extension
-- is available, so this migration behaves identically on postgres:16-alpine
-- (the default) and on an embedding-capable deployment.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_available_extensions WHERE name = 'vector') THEN
        CREATE EXTENSION IF NOT EXISTS vector;
        IF NOT EXISTS (
            SELECT 1 FROM information_schema.columns
            WHERE table_name = 'agent_memories' AND column_name = 'embedding'
        ) THEN
            ALTER TABLE agent_memories ADD COLUMN embedding vector(768);
        END IF;
    END IF;
END $$;

COMMIT;
