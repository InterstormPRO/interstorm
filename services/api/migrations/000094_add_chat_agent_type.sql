-- 000094_add_chat_agent_type.sql
-- Adds agent_type = 'chat': an agent whose turns run as a direct LLM loop in
-- agent-runner (services/agent-runner/internal/chatloop) — no Docker
-- sandbox, no goose/ACP, no local CLI. It still has MCP servers and skills,
-- so its rows live in the exact same agent_mcp_servers/agent_skills tables
-- as every other type; only the executor differs.
--
-- Two constraints need widening, the same way 000049 widened them for
-- provider_cli (a CHECK can only be replaced by drop + add):
--
-- 1. agents_agent_type_check — the type enum itself.
-- 2. ck_agents_acp_requires_provider — the per-type provider requirement.
--    A chat agent carries its provider in llm_provider, like an llm agent.
--
-- Plus one new shape constraint: a chat agent must be fully configured for
-- its own LLM call (llm_provider, llm_model, llm_api_key_secret and
-- llm_base_url all set) and must never carry sandbox/ACP/CLI configuration —
-- CreateAgent/UpdateAgent reject those combinations at the API layer; this
-- constraint is the database-level backstop for rows written by anything
-- else (migrations, fixtures, direct SQL).
--
-- IF EXISTS / IF NOT EXISTS keep this safe to re-run.

BEGIN;

ALTER TABLE agents DROP CONSTRAINT IF EXISTS agents_agent_type_check;
ALTER TABLE agents ADD CONSTRAINT agents_agent_type_check
    CHECK (agent_type IN ('llm', 'acp', 'provider_cli', 'chat'));

ALTER TABLE agents DROP CONSTRAINT IF EXISTS ck_agents_acp_requires_provider;
ALTER TABLE agents ADD CONSTRAINT ck_agents_acp_requires_provider
    CHECK (
        agent_type IN ('llm', 'chat')
        OR (agent_type = 'acp' AND acp_provider IS NOT NULL)
        OR (agent_type = 'provider_cli' AND cli_provider IS NOT NULL)
    );

ALTER TABLE agents DROP CONSTRAINT IF EXISTS ck_agents_chat_shape;
ALTER TABLE agents ADD CONSTRAINT ck_agents_chat_shape
    CHECK (
        agent_type <> 'chat'
        OR (
            llm_provider <> ''
            AND llm_model <> ''
            AND llm_api_key_secret <> ''
            AND llm_base_url <> ''
            AND default_environment_id IS NULL
            AND default_folder_id IS NULL
            AND docker_enabled = false
            AND acp_provider IS NULL
            AND cli_provider IS NULL
        )
    ) NOT VALID;

ALTER TABLE agents VALIDATE CONSTRAINT ck_agents_chat_shape;

COMMIT;
