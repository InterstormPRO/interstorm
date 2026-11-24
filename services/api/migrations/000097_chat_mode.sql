-- 000097_chat_mode.sql
-- Phase 3 (Code Interpreter): per-conversation sandbox mode and the
-- "escalation agent" a chat conversation runs in once the mode is on.
--
-- agent_conversations.code_interpreter is the per-conversation switch the
-- composer's toggle writes (PATCH /conversations/:id). It is deliberately
-- per conversation, not per chat agent: the same agent can be used in fast
-- mode by one reader and in sandbox mode by another at the same time.
--
-- agent_conversations.escalated_agent_id records which agent this
-- conversation's turns actually run in while the switch is on. The ТЗ calls
-- this column escalated_agent_type and describes it as "TEXT"; both the
-- column's own wording ("запоминает, в какого агента эскалирована беседа")
-- and the task body ("колонка ... хранит его id") say it holds the linked
-- agent's id, so it is a real UUID with a foreign key here rather than free
-- text. A deleted sandbox agent therefore degrades to NULL instead of a
-- dangling id the runner would fail to resolve on every turn.
--
-- agents.escalation_agent_id is the link from the chat agent to the sandbox
-- (llm-type) agent created for it on the first toggle-on — see
-- agentsvc.EnsureEscalationAgent. It lives on the agent, not only on the
-- conversation, so every conversation of the same chat agent reuses one
-- cloned sandbox agent instead of creating a new one per dialog.
--
-- agents.self_verify_enabled is the per-agent switch for the bundled
-- self-verify skill (phase 3.3). Default true: an escalated sandbox checks
-- its own work unless the chat agent's settings say otherwise.
--
-- Every statement is IF NOT EXISTS so this is safe to re-run.

BEGIN;

ALTER TABLE agents
    ADD COLUMN IF NOT EXISTS escalation_agent_id UUID NULL REFERENCES agents(id) ON DELETE SET NULL;

ALTER TABLE agents
    ADD COLUMN IF NOT EXISTS self_verify_enabled BOOLEAN NOT NULL DEFAULT true;

ALTER TABLE agent_conversations
    ADD COLUMN IF NOT EXISTS code_interpreter BOOLEAN NOT NULL DEFAULT false;

ALTER TABLE agent_conversations
    ADD COLUMN IF NOT EXISTS escalated_agent_id UUID NULL REFERENCES agents(id) ON DELETE SET NULL;

-- The runner resolves a conversation's escalation mode on every chat turn
-- (GetConversationChatMode); the filter keeps the index tiny since almost
-- every row has no escalated agent.
CREATE INDEX IF NOT EXISTS idx_agent_conversations_escalated
    ON agent_conversations (escalated_agent_id)
    WHERE escalated_agent_id IS NOT NULL;

COMMIT;
