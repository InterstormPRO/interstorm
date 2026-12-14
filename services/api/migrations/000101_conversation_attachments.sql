-- 000101_conversation_attachments.sql
-- Phase 4.8 (artifacts in chat): files an agent produces for a conversation.
--
-- A conversation attachment is the same generic files-table row task
-- attachments already use (000001_init.sql), joined to an agent conversation.
-- Keeping the bytes in the shared files registry means a file can be attached
-- to a conversation and to a task without duplicating storage, and reuses the
-- existing object-store plumbing in domain/attachment.
--
-- Why a join table instead of a column on files: a file is an entity of its
-- own (it may be referenced by tasks or documents too), and the conversation
-- side needs its own audit columns (who attached it, when). ON DELETE CASCADE
-- on both sides means deleting either the conversation or the file record
-- removes the association; the underlying object is left to the existing
-- file-cleanup path, exactly like a deleted task attachment.
--
-- Every statement is IF NOT EXISTS so this is safe to re-run.

BEGIN;

CREATE TABLE IF NOT EXISTS conversation_attachments (
    id              UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    conversation_id UUID        NOT NULL REFERENCES agent_conversations(id) ON DELETE CASCADE,
    file_id         UUID        NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    created_by      UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_conversation_attachments_conversation_file UNIQUE (conversation_id, file_id)
);

-- The thread reads a conversation's attachments in attachment order; the
-- composite index serves both that list and the unique constraint's lookup.
CREATE INDEX IF NOT EXISTS idx_conversation_attachments_conversation_id
    ON conversation_attachments (conversation_id, created_at, id);

-- Reverse lookup for "which conversations reference this file" cleanup and
-- for the ON DELETE CASCADE from files.
CREATE INDEX IF NOT EXISTS idx_conversation_attachments_file_id
    ON conversation_attachments (file_id);

COMMIT;
