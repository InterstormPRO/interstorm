-- 000104_onec_connections.sql
-- Phase 5.4 (data connectors): read-only 1C connections over OData, created by
-- an administrator on the workspace, plus the per-agent bindings that say
-- which of them an agent may read.
--
-- The shape mirrors sql_connections (000102) on purpose: a 1C connection is a
-- workspace-wide entity like a knowledge base or a SQL connection, agents opt
-- in through agent_onec_bindings, and it is the binding — not the connection —
-- that limits an agent's onec_* tools. The password is sealed the same way
-- (internal/platform/secret under ENCRYPTION_KEY), and a deployment without the
-- key stores it in plaintext, exactly as every other at-rest secret here does.
--
-- url is the publication's OData base URL, e.g.
-- https://1c.example.com/buh/odata/standard.odata; database_name is the
-- infobase or publication name shown in the UI next to it (1C itself has no
-- database name in the OData URL).
--
-- read_only has no switch in the UI (phase 5.5 renders it as a warning): the
-- connector only ever issues GET requests, which the service and the client
-- enforce independently — there is no code path that could POST to 1C.
--
-- Every statement is IF NOT EXISTS so this is safe to re-run.

BEGIN;

CREATE TABLE IF NOT EXISTS onec_connections (
    id              UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    name            TEXT        NOT NULL,
    -- Base URL of the OData publication, without a trailing slash.
    url             TEXT        NOT NULL,
    -- The infobase/publication label; may be empty when the URL says it all.
    database_name   TEXT        NOT NULL DEFAULT '',
    username        TEXT        NOT NULL,
    -- Ciphertext from internal/platform/secret, or plaintext when the
    -- deployment runs without ENCRYPTION_KEY.
    password_secret TEXT        NOT NULL,
    read_only       BOOLEAN     NOT NULL DEFAULT TRUE,
    created_by      UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT ck_onec_connections_url CHECK (url ~* '^https?://')
);

-- Names are unique across the workspace, case-insensitively, like the SQL
-- connections: the settings screen is where a connection is picked from.
CREATE UNIQUE INDEX IF NOT EXISTS uq_onec_connections_name_lower
    ON onec_connections (lower(name));

-- agent_onec_bindings ------------------------------------------------------------------------------

-- Which agent may read which 1C publication. The UNIQUE constraint is the
-- binding set: PUT /agents/{id}/onec-bindings replaces it wholesale, like the
-- SQL and knowledge-base bindings already do. ON DELETE CASCADE on both sides
-- means deleting an agent or a connection takes its bindings with it.
CREATE TABLE IF NOT EXISTS agent_onec_bindings (
    id            UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    agent_id      UUID        NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    connection_id UUID        NOT NULL REFERENCES onec_connections(id) ON DELETE CASCADE,
    enabled       BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_agent_onec_bindings_agent_connection UNIQUE (agent_id, connection_id)
);

CREATE INDEX IF NOT EXISTS idx_agent_onec_bindings_agent_id
    ON agent_onec_bindings (agent_id);

CREATE INDEX IF NOT EXISTS idx_agent_onec_bindings_connection_id
    ON agent_onec_bindings (connection_id);

COMMIT;
