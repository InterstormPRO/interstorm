-- 000125_agent_web_switch.sql
-- The per-agent switch for the web tools (web_search / web_fetch /
-- save_page_to_knowledge).
--
-- It defaults to TRUE: searching and reading one page are on for every agent
-- from the first install, and this column is how an operator turns them OFF for
-- one agent — the mirror of web_search_settings.enabled, which turns them off
-- for the whole deployment. It is not a grant, so an agent nobody has touched
-- keeps working.
--
-- The check is deliberately a plain boolean rather than an enum of levels:
-- search and fetch are one capability ("this agent may reach the internet"),
-- and the difference between them is which tool the model calls.

BEGIN;

ALTER TABLE agents
    ADD COLUMN IF NOT EXISTS web_enabled BOOLEAN NOT NULL DEFAULT TRUE;

COMMIT;
