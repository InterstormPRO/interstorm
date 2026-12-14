-- 000093_chat_conversations.sql
-- Adds the provenance channel to agent_conversations so the "Диалоги" tab
-- can keep its own list without duplicating (or hiding) existing task/chat
-- conversations.
--
-- source_channel values:
--   task — every conversation created before this migration, and every
--          task/comment/automation-triggered run (the default, so existing
--          rows backfill without a data migration).
--   chat — conversations started from the new "Диалоги" tab. A project-level
--          chat has project_id set and no chat_session_id/actor_account_id,
--          so the generated audience column makes it project-shared; a
--          workspace-level chat has project_id NULL and actor_account_id
--          set, so it stays owner-private.
--   api — reserved for service-account/API-started conversations.
--
-- project_id is already nullable (000031) and title/title_set_by_user
-- already exist (000058), so this migration deliberately does not re-add
-- them.
--
-- The two indexes target the new tab's list queries: one for a workspace
-- user's own dialogs (agent_id + updated_at), one for a project's shared
-- dialogs (project_id + updated_at, partial because workspace dialogs have
-- project_id NULL). The existing cursor-pagination index on
-- (project_id, created_at DESC, id DESC) stays untouched.
--
-- IF NOT EXISTS / a pg_constraint guard keep this safe to re-run.

BEGIN;

ALTER TABLE agent_conversations
    ADD COLUMN IF NOT EXISTS source_channel TEXT NOT NULL DEFAULT 'task';

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'agent_conversations_source_channel_check'
    ) THEN
        ALTER TABLE agent_conversations
            ADD CONSTRAINT agent_conversations_source_channel_check
            CHECK (source_channel IN ('task', 'chat', 'api')) NOT VALID;
    END IF;
END $$;

ALTER TABLE agent_conversations
    VALIDATE CONSTRAINT agent_conversations_source_channel_check;

CREATE INDEX IF NOT EXISTS idx_agent_conversations_agent_updated
    ON agent_conversations (agent_id, updated_at DESC);

CREATE INDEX IF NOT EXISTS idx_agent_conversations_project_updated
    ON agent_conversations (project_id, updated_at DESC)
    WHERE project_id IS NOT NULL;

COMMIT;
