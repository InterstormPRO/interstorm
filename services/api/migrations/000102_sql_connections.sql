-- 000102_sql_connections.sql
-- Phase 5.1 (data connectors): read-only SQL connections, created by an
-- administrator on the workspace, plus the per-agent bindings that say which
-- of them an agent may query.
--
-- A connection is a workspace-wide entity, like a knowledge base: agents do
-- not own it, they opt in through agent_sql_bindings, and it is the binding —
-- not the connection — that an agent's tools are filtered by. The password is
-- stored the way every other at-rest secret in this codebase is
-- (internal/platform/secret, AES-256-GCM under ENCRYPTION_KEY); a deployment
-- without the key stores it in plaintext, exactly like agent environment
-- variables and environment secrets.
--
-- read_only has no switch in the UI (phase 5.3 renders it checked and
-- disabled): it records the product decision that these connectors are
-- read-only by contract. The query layer enforces that independently — see
-- internal/platform/sqlguard.
--
-- Every statement is IF NOT EXISTS so this is safe to re-run.

BEGIN;

CREATE TABLE IF NOT EXISTS sql_connections (
    id              UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    name            TEXT        NOT NULL,
    engine          TEXT        NOT NULL,
    host            TEXT        NOT NULL,
    port            INTEGER     NOT NULL,
    database_name   TEXT        NOT NULL,
    username        TEXT        NOT NULL,
    -- Ciphertext from internal/platform/secret, or plaintext when the
    -- deployment runs without ENCRYPTION_KEY.
    password_secret TEXT        NOT NULL,
    tls_mode        TEXT        NOT NULL DEFAULT 'disable',
    read_only       BOOLEAN     NOT NULL DEFAULT TRUE,
    created_by      UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT ck_sql_connections_engine CHECK (engine IN ('postgresql', 'mysql', 'sqlserver')),
    CONSTRAINT ck_sql_connections_tls_mode CHECK (tls_mode IN ('disable', 'require')),
    CONSTRAINT ck_sql_connections_port CHECK (port BETWEEN 1 AND 65535)
);

-- Names are unique across the workspace, case-insensitively: the settings
-- screen is where a connection is picked from, and two rows called "Billing"
-- and "billing" would be indistinguishable there. An index, rather than a
-- column constraint, is what makes the comparison case-insensitive.
CREATE UNIQUE INDEX IF NOT EXISTS uq_sql_connections_name_lower
    ON sql_connections (lower(name));

-- agent_sql_bindings -------------------------------------------------------------------------------

-- Which agent may query which connection. The composite primary key's
-- UNIQUE constraint is the binding set: PUT /agents/{id}/sql-bindings
-- replaces it wholesale, like the knowledge-base bindings already do.
-- ON DELETE CASCADE on both sides means deleting an agent or a connection
-- takes its bindings with it, so neither can be blocked by a stale grant.
CREATE TABLE IF NOT EXISTS agent_sql_bindings (
    id            UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    agent_id      UUID        NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    connection_id UUID        NOT NULL REFERENCES sql_connections(id) ON DELETE CASCADE,
    enabled       BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_agent_sql_bindings_agent_connection UNIQUE (agent_id, connection_id)
);

CREATE INDEX IF NOT EXISTS idx_agent_sql_bindings_agent_id
    ON agent_sql_bindings (agent_id);

-- Reverse lookup: the settings screen marks which agents hold a connection,
-- and the ON DELETE CASCADE from sql_connections walks this side.
CREATE INDEX IF NOT EXISTS idx_agent_sql_bindings_connection_id
    ON agent_sql_bindings (connection_id);

COMMIT;
