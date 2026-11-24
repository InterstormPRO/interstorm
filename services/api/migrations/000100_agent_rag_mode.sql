-- 000100_agent_rag_mode.sql
-- Phase 4 (RAG): the chat agent's knowledge-base mode.
--
-- agents.rag_mode says whether a chat turn searches the agent's bound
-- knowledge bases by itself before answering:
--
--   'off'  — the model must call the rag_search tool to look anything up
--            (the default: an agent with no bound base pays nothing per turn,
--            and an agent whose bindings change later does not silently start
--            embedding every message).
--   'auto' — the runner searches the bound bases with the user's message
--            before the first model call and puts the top-5 fragments in the
--            prompt as a "Sources" block (task 4.4, step 3), so a
--            library-style question is answered with citations without the
--            model having to decide to search.
--
-- The bindings themselves live in kb-db (agent_kb_bindings), not here: this
-- column only says whether to look. With 'auto' and no binding the search
-- returns immediately without an embedding call (see service/rag), so the mode
-- is safe to leave on.
--
-- Read by services/agent-runner on every chat turn (agents.rag_mode ->
-- agent.Config.RagMode -> chatloop). Meaningless on other agent types;
-- CreateAgent/UpdateAgent reject it there, the same way they reject the other
-- chat-only switches.

BEGIN;

ALTER TABLE agents
    ADD COLUMN IF NOT EXISTS rag_mode TEXT NOT NULL DEFAULT 'off'
        CHECK (rag_mode IN ('off', 'auto'));

COMMIT;
