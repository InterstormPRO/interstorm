-- 000115_drive.sql
-- Cloud-drive connector for the automation builder: the "Files from a folder"
-- block (drive_folder_files) walks a Yandex Disk folder and attaches every file
-- it has not seen before to the task the automation runs on.
--
-- * drive_connections — a drive account a project or the whole workspace reads
--   with. The shape is the one sql_connections/onec_connections use (000102,
--   000104, 000113): a nullable project_id where NULL keeps the row
--   workspace-wide, the name unique per scope, and the credential sealed by
--   internal/platform/secret. As in 000113 there is no foreign key to projects:
--   a dangling owner id is harmless and the connector is read by the admin UI,
--   never by the project's own tables.
--
-- * drive_user_accounts — the same for one member ("Мой Яндекс"). A folder
--   shared with a single person is readable only as that person, so the block's
--   personal mode reads through this row, and only its owner may see or delete
--   it. It dies with its account, which is what "revoked" cannot do on its own.
--
-- * automation_drive_files — the per-node ledger: one row per file the block has
--   ever seen, keyed (node_id, provider_file_id, checksum). A changed file is a
--   new row, which is what makes "files added or changed since the last run"
--   answerable without asking the provider about every file again. The status
--   column walks:
--     queued    — known, waiting for a run to claim it;
--     running   — claimed by run_id; a row left running with run_id NULL (the
--                 process died mid-run) is claimable again by the next run;
--     processed — downloaded and attached; task_attachment_id names the row on
--                 the task;
--     failed    — attempts are spent; the panel's retry moves it back to queued;
--     skipped   — deliberately not attached: already there without backfill,
--                 gone from the provider, above the size cap, or filtered out.
--                 last_error says which.
--
-- * automation_drive_states — one row per node: the last poll, the consecutive
--   failure count the scheduler backs off on, and the pause (reason and when).
--   A missing row is a node that never ran, not an error, so nothing is
--   backfilled here.
--
-- There is no row in automation_block_settings: a missing row means "enabled"
-- (000112) and the block ships enabled.

BEGIN;

-- Connectors -----------------------------------------------------------------

CREATE TABLE IF NOT EXISTS drive_connections (
    id                UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    -- NULL keeps the connector workspace-wide; a project id scopes it to that
    -- project's members holding connections:write.
    project_id        UUID,
    -- No CHECK on provider: the set of providers is the build's business (the
    -- repository refuses a provider this build does not speak, with a message
    -- that names the row), and a CHECK would turn a downgrade into a stuck
    -- migration rather than a readable error.
    provider          TEXT        NOT NULL,
    name              TEXT        NOT NULL,
    credential_kind   TEXT        NOT NULL,
    -- Ciphertext from internal/platform/secret, or plaintext when the
    -- deployment runs without ENCRYPTION_KEY. Empty is legitimate: an oauth
    -- connector is created before its consent round trip fills it in.
    credential_secret TEXT        NOT NULL DEFAULT '',
    -- The provider's label for the account ("ivan.petrov"); empty until the
    -- credential was verified once.
    account_login     TEXT        NOT NULL DEFAULT '',
    token_expires_at  TIMESTAMPTZ,
    status            TEXT        NOT NULL DEFAULT 'active',
    created_by        UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT ck_drive_connections_credential_kind
        CHECK (credential_kind IN ('oauth', 'token')),
    -- A revoked connector is kept: the node using it has to say "access
    -- revoked" rather than "not found".
    CONSTRAINT ck_drive_connections_status
        CHECK (status IN ('active', 'revoked'))
);

-- Names are unique per scope, case-insensitively, exactly like the SQL and 1C
-- connectors: a project may reuse a workspace name, two projects may each have
-- their own "Inbox", and the settings screen picks by name.
CREATE UNIQUE INDEX IF NOT EXISTS uq_drive_connections_workspace_name_lower
    ON drive_connections (lower(name)) WHERE project_id IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS uq_drive_connections_project_name_lower
    ON drive_connections (project_id, lower(name)) WHERE project_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_drive_connections_project_id
    ON drive_connections (project_id) WHERE project_id IS NOT NULL;

-- Member accounts ------------------------------------------------------------

CREATE TABLE IF NOT EXISTS drive_user_accounts (
    id                UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id           UUID        NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    provider          TEXT        NOT NULL,
    name              TEXT        NOT NULL,
    credential_kind   TEXT        NOT NULL,
    credential_secret TEXT        NOT NULL DEFAULT '',
    account_login     TEXT        NOT NULL DEFAULT '',
    token_expires_at  TIMESTAMPTZ,
    status            TEXT        NOT NULL DEFAULT 'active',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT ck_drive_user_accounts_credential_kind
        CHECK (credential_kind IN ('oauth', 'token')),
    CONSTRAINT ck_drive_user_accounts_status
        CHECK (status IN ('active', 'revoked'))
);

-- One "My disk" per name per member. The lookup is always "the accounts of the
-- caller", so the index leads with user_id.
CREATE UNIQUE INDEX IF NOT EXISTS uq_drive_user_accounts_user_name_lower
    ON drive_user_accounts (user_id, lower(name));

-- File ledger ----------------------------------------------------------------

CREATE TABLE IF NOT EXISTS automation_drive_files (
    id                 UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    -- The node is the ledger's owner; deleting the automation (or its project,
    -- through automations -> projects) takes every row with it.
    node_id            UUID        NOT NULL REFERENCES automation_nodes(id) ON DELETE CASCADE,
    -- Kept beside node_id because the rows are read per project by later runs
    -- and by support queries; the cascade above is what removes them.
    project_id         UUID        NOT NULL,
    -- The provider's own identifier: a file path inside the disk ("disk:/…") or
    -- inside the published tree. Together with checksum it is the identity: the
    -- same path with a new checksum is a changed file and a new row.
    provider_file_id   TEXT        NOT NULL,
    provider_path      TEXT        NOT NULL DEFAULT '',
    file_name          TEXT        NOT NULL,
    checksum           TEXT        NOT NULL DEFAULT '',
    size_bytes         BIGINT      NOT NULL DEFAULT 0,
    status             TEXT        NOT NULL DEFAULT 'queued',
    attempts           INTEGER     NOT NULL DEFAULT 0,
    -- A claim token, not a history reference: set while a run holds the row and
    -- cleared when it lets go, so it carries no foreign key.
    run_id             UUID,
    -- SET NULL, not CASCADE: removing the attachment from a task must not make
    -- the block attach the same file again on the next run.
    task_attachment_id UUID        REFERENCES task_attachments(id) ON DELETE SET NULL,
    -- Why the row was skipped or the last attempt failed; empty while healthy.
    last_error         TEXT        NOT NULL DEFAULT '',
    first_seen_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- The ON CONFLICT target of InsertFiles: a re-walk of the same folder is
    -- allowed to see the same file again without duplicating it.
    CONSTRAINT uq_automation_drive_files_node_file
        UNIQUE (node_id, provider_file_id, checksum),
    CONSTRAINT ck_automation_drive_files_status
        CHECK (status IN ('queued', 'running', 'processed', 'failed', 'skipped')),
    CONSTRAINT ck_automation_drive_files_attempts CHECK (attempts >= 0)
);

-- The claim query, the statistics and MarkMissingSkipped all start from one
-- node's rows in one state, oldest first.
CREATE INDEX IF NOT EXISTS idx_automation_drive_files_queue
    ON automation_drive_files (node_id, status, first_seen_at);
-- ReleaseRun: "everything this run claimed but never finished".
CREATE INDEX IF NOT EXISTS idx_automation_drive_files_run
    ON automation_drive_files (run_id) WHERE run_id IS NOT NULL;
-- Support and the future "what did this task receive" view.
CREATE INDEX IF NOT EXISTS idx_automation_drive_files_attachment
    ON automation_drive_files (task_attachment_id) WHERE task_attachment_id IS NOT NULL;

-- Node state -----------------------------------------------------------------

CREATE TABLE IF NOT EXISTS automation_drive_states (
    -- One row per node: the primary key is what makes the upserts in
    -- TouchPoll/PauseNode/ClearPause single statements.
    node_id              UUID        PRIMARY KEY REFERENCES automation_nodes(id) ON DELETE CASCADE,
    last_poll_at         TIMESTAMPTZ,
    consecutive_failures INTEGER     NOT NULL DEFAULT 0,
    -- Non-empty means paused. The reason is shown in the panel, so a pause is
    -- never a silent "nothing happened".
    paused_reason        TEXT        NOT NULL DEFAULT '',
    paused_at            TIMESTAMPTZ,
    CONSTRAINT ck_automation_drive_states_failures CHECK (consecutive_failures >= 0)
);

COMMIT;
