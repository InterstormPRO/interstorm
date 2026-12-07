-- 000121_http_secret_values.sql
-- Named secret values for the outbound automation blocks.
--
-- Before this, a call_api or docauto_send_document node kept its Authorization
-- header (and any token in its URL or body) inside automation_nodes.config.
-- That config is served to the automation builder verbatim — dto.AutomationNodeResponse
-- passes it through as json.RawMessage — so anyone who can read the automation
-- can read the credential. The fix cannot be masking on output, because the
-- builder needs to render the node it just loaded; the credential has to stop
-- living in the config at all. Hence this table: a node references a row by id
-- and the plaintext value never leaves the service that decrypts it.
--
-- The shape is the data-connector shape on purpose (onec_connections 000104,
-- sql_connections 000102, drive_connections 000115): a nullable project_id
-- where NULL means the workspace owns the row and a non-NULL value scopes it
-- to one project, names unique per scope rather than globally, and
-- connections:read / connections:write as the permission keys. So a secret is
-- a fourth sibling of the existing connectors, not a new subsystem.
--
-- A row holds a VALUE only, not a header name: "Authorization" is not a
-- secret, and keeping the name in the node config means one value can be sent
-- under whichever header the receiving system expects.
--
-- There is no foreign key to projects, same reasoning as 000113: the rows are
-- read by the worker and by the settings screen, projects are deleted rarely,
-- and a dangling owner id is harmless.
--
-- value_secret holds ciphertext from internal/platform/secret. A deployment
-- without ENCRYPTION_KEY stores plaintext here, exactly like every other
-- at-rest secret in this schema.
--
-- Every statement is IF NOT EXISTS so this is safe to re-run.

BEGIN;

CREATE TABLE IF NOT EXISTS http_secret_values (
    id           UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    -- NULL makes the row workspace-wide; a value scopes it to one project.
    project_id   UUID,
    -- The label shown in the node's picker. Unique within its scope.
    name         TEXT        NOT NULL,
    -- Ciphertext from internal/platform/secret, or plaintext when the
    -- deployment runs without ENCRYPTION_KEY. Never returned by any endpoint.
    value_secret TEXT        NOT NULL,
    created_by   UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Scope-split name uniqueness, the 000113 pattern: a project may reuse a
-- workspace name, which is what copying a connection into a project expects.
DROP INDEX IF EXISTS uq_http_secret_values_name_lower;
CREATE UNIQUE INDEX IF NOT EXISTS uq_http_secret_values_workspace_name_lower
    ON http_secret_values (lower(name)) WHERE project_id IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS uq_http_secret_values_project_name_lower
    ON http_secret_values (project_id, lower(name)) WHERE project_id IS NOT NULL;

-- The node picker and the settings list both read one scope's rows by name.
CREATE INDEX IF NOT EXISTS idx_http_secret_values_project_id
    ON http_secret_values (project_id) WHERE project_id IS NOT NULL;

COMMIT;
