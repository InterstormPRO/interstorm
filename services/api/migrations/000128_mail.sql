-- 000128_mail.sql
-- Mail service desk inside a project: a team mailbox (support@, sales@)
-- connected over plain IMAP/SMTP, its letters threaded into requests with their
-- own triage status, replies sent back from the same mailbox, and a letter that
-- needs real work linked to a task.
--
-- * mail_mailboxes — one connection, one mailbox. The shape follows the
--   connectors of 000102/000104/000113/000115: a nullable project_id where NULL
--   keeps the row workspace-wide, the credential sealed by
--   internal/platform/secret, and no foreign key to projects (a dangling owner
--   id is harmless; the row is read by the settings screen, never joined by a
--   project's own tables). There is one row per mailbox rather than a connector
--   plus mailboxes: an IMAP credential is per address — each mailbox has its own
--   login and its own token — so there is no tenant-level secret to share.
--   uidvalidity, last_uid, next_attempt_at and consecutive_failures are the
--   worker's cursor and backoff, kept on the row so a restarted process resumes
--   where it stopped instead of re-walking the folder.
--
-- * mail_threads — the request. The status is triage, not the state of work: a
--   thread closed because its linked task was completed records
--   resolution_reason 'task_done', which is what lets a reopened task roll that
--   thread back without touching the ones a person closed by hand. The link to a
--   task is one-directional: nothing in mail ever changes a task.
--
-- * mail_messages — one letter. Headers are always stored; the body is stored
--   only inside the mailbox's activity window (body_state 'full') or for a thread
--   being worked on, and everything older stays 'headers_only' until it is
--   opened, which fetches it lazily. direction 'out' is what the service writes
--   after a successful SMTP send, so a reply lives in the same list as the letter
--   it answers.
--
-- * mail_attachments — the bytes of one letter, in object storage under the
--   mail/ prefix. attachment_id links the copy that was attached to a task, and
--   part_name is the dedup key of a re-synced message: the same part twice is one
--   row, not two.
--
-- * mail_outbox — the send ledger, in the shape of automation_api_calls: one row
--   per (mailbox, idempotency key), so a repeated click cannot mail twice and
--   "who wrote to whom" stays answerable after the fact.

BEGIN;

-- Mailboxes ------------------------------------------------------------------

CREATE TABLE IF NOT EXISTS mail_mailboxes (
    id            UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    -- NULL keeps the mailbox workspace-wide; a project id scopes it to that
    -- project. Slice 1 only creates project-owned rows, the column is here so
    -- the workspace-wide case needs no migration later.
    project_id    UUID,
    -- No CHECK on provider: the set of providers is this build's business (the
    -- repository refuses a provider it cannot speak with a message that names
    -- the row), and a CHECK would turn a downgrade into a stuck migration.
    provider      TEXT        NOT NULL,
    email         TEXT        NOT NULL,
    -- The name shown in replies ("Support Team"); empty falls back to email.
    display_name  TEXT        NOT NULL DEFAULT '',
    auth_kind     TEXT        NOT NULL,
    -- Empty means "use the provider preset"; a manual host overrides it.
    imap_host     TEXT        NOT NULL DEFAULT '',
    imap_port     INTEGER     NOT NULL DEFAULT 993,
    smtp_host     TEXT        NOT NULL DEFAULT '',
    smtp_port     INTEGER     NOT NULL DEFAULT 587,
    -- The login the provider authenticates: usually the address itself, but
    -- some tenants authenticate with a different principal.
    username      TEXT        NOT NULL DEFAULT '',
    -- Ciphertext from internal/platform/secret, or plaintext when the deployment
    -- runs without ENCRYPTION_KEY. Empty is legitimate: an oauth mailbox is
    -- created before its consent round trip fills it in.
    credential_secret TEXT    NOT NULL DEFAULT '',
    token_expires_at  TIMESTAMPTZ,
    -- The folders this mailbox reads; INBOX only by default, because a support
    -- account's Sent and Archives are noise for triage. JSONB and not a Postgres
    -- array because the driver in use (pgx v5 through database/sql) hands an
    -- array column over as a plain string, and every other list in this schema
    -- is already stored as JSONB.
    folders       JSONB       NOT NULL DEFAULT '["INBOX"]',
    -- Days back whose bodies are stored in full. 0 means headers only, which is
    -- the "context without a copy" case.
    body_window_days INTEGER  NOT NULL DEFAULT 90,
    -- A mailbox read for context only: its letters appear, but nothing is sent
    -- from it.
    allow_send    BOOLEAN     NOT NULL DEFAULT TRUE,
    status        TEXT        NOT NULL DEFAULT 'active',
    -- The IMAP folder's validity counter and the last UID seen in it: together
    -- they answer "does my cursor still describe this folder?" — a reset UIDVALIDITY
    -- means the whole folder must be re-walked from the beginning.
    uidvalidity   BIGINT      NOT NULL DEFAULT 0,
    last_uid      BIGINT      NOT NULL DEFAULT 0,
    highest_modseq BIGINT     NOT NULL DEFAULT 0,
    last_sync_at  TIMESTAMPTZ,
    next_attempt_at TIMESTAMPTZ,
    consecutive_failures INTEGER NOT NULL DEFAULT 0,
    -- Why the last pass failed; empty while healthy. Shown in the settings block,
    -- because "no mail arrives" without a reason turns into support tickets.
    last_error    TEXT        NOT NULL DEFAULT '',
    created_by    UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT ck_mail_mailboxes_auth_kind
        CHECK (auth_kind IN ('oauth', 'app_password')),
    -- revoked is kept rather than deleted: a thread that mentions the mailbox has
    -- to say "access revoked" instead of "not found".
    CONSTRAINT ck_mail_mailboxes_status
        CHECK (status IN ('active', 'frozen', 'revoked')),
    CONSTRAINT ck_mail_mailboxes_body_window
        CHECK (body_window_days >= 0),
    CONSTRAINT ck_mail_mailboxes_failures
        CHECK (consecutive_failures >= 0),
    CONSTRAINT ck_mail_mailboxes_imap_port
        CHECK (imap_port > 0 AND imap_port <= 65535),
    CONSTRAINT ck_mail_mailboxes_smtp_port
        CHECK (smtp_port > 0 AND smtp_port <= 65535)
);

-- Addresses are unique per scope, case-insensitively, exactly like the drive and
-- SQL connectors: two projects may each read support@ of different tenants.
CREATE UNIQUE INDEX IF NOT EXISTS uq_mail_mailboxes_workspace_email_lower
    ON mail_mailboxes (lower(email)) WHERE project_id IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS uq_mail_mailboxes_project_email_lower
    ON mail_mailboxes (project_id, lower(email)) WHERE project_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_mail_mailboxes_project_id
    ON mail_mailboxes (project_id) WHERE project_id IS NOT NULL;
-- The worker's queue: what is due now. Frozen and revoked rows are not scanned.
CREATE INDEX IF NOT EXISTS idx_mail_mailboxes_due
    ON mail_mailboxes (next_attempt_at) WHERE status = 'active';

-- Threads --------------------------------------------------------------------

CREATE TABLE IF NOT EXISTS mail_threads (
    id          UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    mailbox_id  UUID        NOT NULL REFERENCES mail_mailboxes(id) ON DELETE CASCADE,
    -- Denormalised from the mailbox so a project's thread list is one query.
    -- Nullable for the workspace-wide case; slice 1 always fills it.
    project_id  UUID,
    subject     TEXT        NOT NULL DEFAULT '',
    -- The subject with Re:/Fwd:/Ответ:/RE: prefixes and whitespace folded out:
    -- the key the fallback matcher uses when a letter carries no References.
    subject_norm TEXT       NOT NULL DEFAULT '',
    -- One task per thread. SET NULL, not CASCADE: deleting a task must not
    -- delete the letters that produced it.
    task_id     UUID        REFERENCES tasks(id) ON DELETE SET NULL,
    triage_status TEXT      NOT NULL DEFAULT 'new',
    -- Why the thread is resolved, so a derivation can be undone without undoing
    -- a human decision.
    resolution_reason TEXT  NOT NULL DEFAULT 'none',
    assignee_account_id UUID REFERENCES accounts(id) ON DELETE SET NULL,
    first_message_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_message_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    unread_count  INTEGER   NOT NULL DEFAULT 0,
    message_count INTEGER   NOT NULL DEFAULT 0,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT ck_mail_threads_status
        CHECK (triage_status IN ('new', 'in_progress', 'resolved', 'skipped')),
    CONSTRAINT ck_mail_threads_resolution_reason
        CHECK (resolution_reason IN ('none', 'manual', 'answered', 'task_done', 'final')),
    CONSTRAINT ck_mail_threads_unread
        CHECK (unread_count >= 0),
    CONSTRAINT ck_mail_threads_message_count
        CHECK (message_count >= 0)
);

-- The list screen: one project's threads, newest activity first.
CREATE INDEX IF NOT EXISTS idx_mail_threads_project_recent
    ON mail_threads (project_id, last_message_at DESC);
-- The unread badge and the "what is still open in this mailbox" filter.
CREATE INDEX IF NOT EXISTS idx_mail_threads_mailbox_status
    ON mail_threads (mailbox_id, triage_status);
-- "Which threads came from this task" in the task card.
CREATE INDEX IF NOT EXISTS idx_mail_threads_task
    ON mail_threads (task_id) WHERE task_id IS NOT NULL;

-- Messages -------------------------------------------------------------------

CREATE TABLE IF NOT EXISTS mail_messages (
    id          UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    thread_id   UUID        NOT NULL REFERENCES mail_threads(id) ON DELETE CASCADE,
    mailbox_id  UUID        NOT NULL REFERENCES mail_mailboxes(id) ON DELETE CASCADE,
    -- The IMAP UID inside that mailbox's folder: the identity of the letter for
    -- the cursor, unique together with the mailbox.
    uid         BIGINT      NOT NULL,
    -- The Message-ID header, empty when the letter does not carry one.
    message_id  TEXT        NOT NULL DEFAULT '',
    direction   TEXT        NOT NULL DEFAULT 'in',
    from_addr   TEXT        NOT NULL DEFAULT '',
    from_name   TEXT        NOT NULL DEFAULT '',
    to_addrs    JSONB       NOT NULL DEFAULT '[]'::jsonb,
    cc_addrs    JSONB       NOT NULL DEFAULT '[]'::jsonb,
    subject     TEXT        NOT NULL DEFAULT '',
    sent_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    size_bytes  BIGINT      NOT NULL DEFAULT 0,
    has_attachments BOOLEAN NOT NULL DEFAULT FALSE,
    -- An auto-reply, an NDN or a list notification: it is stored and shown, but
    -- it never rolls a resolved thread back and never triggers a reply.
    is_auto_sender BOOLEAN   NOT NULL DEFAULT FALSE,
    in_reply_to TEXT        NOT NULL DEFAULT '',
    -- The References header, oldest first: the strong thread key. JSONB for the
    -- same reason as mail_mailboxes.folders; the GIN index below still answers
    -- the containment query thread matching needs.
    refs        JSONB       NOT NULL DEFAULT '[]',
    body_state  TEXT        NOT NULL DEFAULT 'headers_only',
    body_text   TEXT        NOT NULL DEFAULT '',
    body_html   TEXT        NOT NULL DEFAULT '',
    body_fetched_at TIMESTAMPTZ,
    seen        BOOLEAN     NOT NULL DEFAULT FALSE,
    flags       JSONB       NOT NULL DEFAULT '[]',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT ck_mail_messages_direction
        CHECK (direction IN ('in', 'out')),
    CONSTRAINT ck_mail_messages_body_state
        CHECK (body_state IN ('full', 'headers_only')),
    CONSTRAINT ck_mail_messages_uid
        CHECK (uid > 0),
    CONSTRAINT uq_mail_messages_mailbox_uid
        UNIQUE (mailbox_id, uid)
);

-- A second letter in the same mailbox carrying the same Message-ID is the same
-- letter (a provider may re-issue it in another folder), so the header is unique
-- too — as a partial index, because empty Message-IDs must not collide.
CREATE UNIQUE INDEX IF NOT EXISTS uq_mail_messages_mailbox_message_id
    ON mail_messages (mailbox_id, message_id) WHERE message_id <> '';
-- One thread's letters, oldest first.
CREATE INDEX IF NOT EXISTS idx_mail_messages_thread
    ON mail_messages (thread_id, sent_at);
-- The mailbox's own newest letters, for the list and the sync pass.
CREATE INDEX IF NOT EXISTS idx_mail_messages_mailbox_date
    ON mail_messages (mailbox_id, sent_at DESC);
-- Thread matching by References without reading every letter.
CREATE INDEX IF NOT EXISTS idx_mail_messages_refs
    ON mail_messages USING GIN (refs);

-- Attachments ----------------------------------------------------------------

CREATE TABLE IF NOT EXISTS mail_attachments (
    id          UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    message_id  UUID        NOT NULL REFERENCES mail_messages(id) ON DELETE CASCADE,
    -- The MIME part's identifier, which is what makes a re-synced letter idempotent.
    part_name   TEXT        NOT NULL DEFAULT '',
    file_name   TEXT        NOT NULL DEFAULT '',
    content_type TEXT       NOT NULL DEFAULT '',
    size_bytes  BIGINT      NOT NULL DEFAULT 0,
    -- The object-storage key under the mail/ prefix; empty while the bytes are
    -- not fetched (an attachment above the cap, or one nobody opened).
    storage_key TEXT        NOT NULL DEFAULT '',
    -- SET NULL: taking an attachment off a task must not make the sync fetch it
    -- again on the next pass.
    attachment_id UUID      REFERENCES task_attachments(id) ON DELETE SET NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_mail_attachments_message_part
        UNIQUE (message_id, part_name),
    CONSTRAINT ck_mail_attachments_size
        CHECK (size_bytes >= 0)
);
CREATE INDEX IF NOT EXISTS idx_mail_attachments_message
    ON mail_attachments (message_id);

-- Outbox ---------------------------------------------------------------------

CREATE TABLE IF NOT EXISTS mail_outbox (
    id          UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    mailbox_id  UUID        NOT NULL REFERENCES mail_mailboxes(id) ON DELETE CASCADE,
    -- SET NULL: the ledger of what was sent outlives the thread it belonged to.
    thread_id   UUID        REFERENCES mail_threads(id) ON DELETE SET NULL,
    account_id  UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    -- The caller's key, unique per mailbox: sending the same request twice is
    -- one send, not two.
    idempotency_key TEXT    NOT NULL,
    to_addrs    JSONB       NOT NULL DEFAULT '[]'::jsonb,
    cc_addrs    JSONB       NOT NULL DEFAULT '[]'::jsonb,
    subject     TEXT        NOT NULL DEFAULT '',
    size_bytes  BIGINT      NOT NULL DEFAULT 0,
    status      TEXT        NOT NULL DEFAULT 'queued',
    provider_message_id TEXT NOT NULL DEFAULT '',
    attempts    INTEGER     NOT NULL DEFAULT 0,
    last_error  TEXT        NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT ck_mail_outbox_status
        CHECK (status IN ('queued', 'sent', 'failed')),
    CONSTRAINT uq_mail_outbox_idempotency
        UNIQUE (mailbox_id, idempotency_key),
    CONSTRAINT ck_mail_outbox_attempts
        CHECK (attempts >= 0)
);
-- The retry sweep: what has not been sent yet.
CREATE INDEX IF NOT EXISTS idx_mail_outbox_status
    ON mail_outbox (status, created_at);

COMMIT;