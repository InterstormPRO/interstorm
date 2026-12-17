-- 000141_agent_memory_files.sql
-- Files an agent keeps in its memory, alongside the text memories of 000095.
--
-- A memory was plain text until now, and text is the wrong shape for the things
-- an agent most often needs to keep: a corporate presentation template, a logo,
-- a brand book, a reference spreadsheet. Those are only usable as the original
-- bytes — a sandbox agent opens the .pptx with python-pptx and builds on it,
-- which no amount of extracted prose can substitute for. So a memory may now
-- carry files, and the bytes live in the same shared files registry (and object
-- store) task attachments and conversation artifacts already use.
--
-- Why a join table instead of a column on files: a file is an entity of its own
-- (it may be referenced by tasks, documents or conversations too), and the
-- memory side needs its own audit columns — which memory it belongs to, whose
-- memory it is, and the text extraction the upload performed. ON DELETE CASCADE
-- on both sides means deleting the memory forgets its files, and deleting the
-- file record removes the association; the stored object is left to the existing
-- file-cleanup path, exactly like a deleted conversation attachment.
--
-- agent_id and project_id are denormalised from the memory row rather than
-- joined through it, because the one query that matters — "every file this
-- agent remembers in this scope", run at sandbox cold start — must not pay for a
-- join and a scope check on every conversation's first turn. They are kept in
-- step by the service, which writes both from the memory it just created.
--
-- extract_status mirrors the conversation attachment's outcomes (000101's
-- sibling feature) so one vocabulary covers "was this file's text read":
--   none      nothing was attempted
--   ready     ExtractText holds the file's text
--   failed    an extraction step ran and errored
--   skipped   no extractor is configured for this format
--   too_large above the inline-read ceiling, so it is on disk only
--
-- Every statement is guarded so this migration is safe to re-run.

BEGIN;

-- A memory may now be a file with no prose at all ("the corporate deck
-- template — always build presentations from this"). The blank-content check
-- of 000095 forbade exactly that, so it goes; the rule "a memory is either
-- text or a file, never neither" moves into the service, which is the only
-- place that knows whether files are coming with the row.
ALTER TABLE agent_memories DROP CONSTRAINT IF EXISTS agent_memories_content_not_blank;

CREATE TABLE IF NOT EXISTS agent_memory_files (
    id             UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    memory_id      UUID        NOT NULL,
    agent_id       UUID        NOT NULL,
    project_id     UUID,
    account_id     UUID,
    file_id        UUID        NOT NULL,
    extract_status TEXT        NOT NULL DEFAULT 'none',
    extract_text   TEXT        NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT fk_agent_memory_files_memory
        FOREIGN KEY (memory_id)
        REFERENCES agent_memories(id)
        ON DELETE CASCADE,
    CONSTRAINT fk_agent_memory_files_agent
        FOREIGN KEY (agent_id)
        REFERENCES agents(id)
        ON DELETE CASCADE,
    CONSTRAINT fk_agent_memory_files_project
        FOREIGN KEY (project_id)
        REFERENCES projects(id)
        ON DELETE CASCADE,
    -- account_id points at users, as it does on agent_memories: attribution of
    -- a human who put the file there, NULL for something the agent stored on
    -- its own initiative.
    CONSTRAINT fk_agent_memory_files_account
        FOREIGN KEY (account_id)
        REFERENCES users(id)
        ON DELETE SET NULL,
    CONSTRAINT fk_agent_memory_files_file
        FOREIGN KEY (file_id)
        REFERENCES files(id)
        ON DELETE CASCADE,
    -- The same object cannot be listed twice under one memory.
    CONSTRAINT uq_agent_memory_files_memory_file UNIQUE (memory_id, file_id),
    CONSTRAINT agent_memory_files_extract_status
        CHECK (extract_status IN ('none', 'ready', 'failed', 'skipped', 'too_large'))
);

-- The cold-start delivery query: one agent's whole file set in one scope.
CREATE INDEX IF NOT EXISTS idx_agent_memory_files_agent_project_created
    ON agent_memory_files (agent_id, project_id, created_at DESC);

-- "Which memories carry this file" — cleanup, and the ON DELETE CASCADE from
-- files.
CREATE INDEX IF NOT EXISTS idx_agent_memory_files_file_id
    ON agent_memory_files (file_id);

-- The memory tab of an agent's settings lists one memory's files.
CREATE INDEX IF NOT EXISTS idx_agent_memory_files_memory_id
    ON agent_memory_files (memory_id);

COMMIT;
