-- 000131_mail_waits.sql
-- A graph walk that stops to wait for a customer's answer has to survive an API
-- restart, because the answer arrives on somebody else's schedule — hours later,
-- often the next working day.
--
-- automation_pending_agent_waits (000033) is the same device for a different
-- thing and cannot be reused: it is unique on conversation_id, because one agent
-- conversation is the object exactly one node visit waits on. A letter is not a
-- conversation — several automations in one project may be waiting on the same
-- request, and one of them may wait twice in a row, so the identity of a mail
-- pause is the pair (run, request), which is what the unique index below says.
--
-- resume_at is the deadline rather than a "check me later" hint. A run paused on
-- a letter nobody answers would otherwise stay open forever, holding the run's
-- history in a state the board cannot explain: the wait scheduler takes the
-- node's "timeout" handle once it passes, so every pause ends one of two ways.
--
-- context is the walk's identifiers at the moment it paused
-- (automationdom.WalkContext, including mail_thread_id and the triggering
-- letter's own {{mail.*}} placeholders) — one JSONB blob rather than a column per
-- context type, exactly as in 000033, so a future context type costs a struct
-- field and not a migration.

BEGIN;

CREATE TABLE IF NOT EXISTS automation_pending_mail_waits (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    run_id        UUID NOT NULL REFERENCES automation_runs(id) ON DELETE CASCADE,
    node_id       UUID NOT NULL REFERENCES automation_nodes(id) ON DELETE CASCADE,
    automation_id UUID NOT NULL REFERENCES automations(id) ON DELETE CASCADE,
    project_id    UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    -- Deleting the request releases the walks waiting on it: there is nothing
    -- left to answer, and a row that outlived its thread would resume a graph
    -- onto a thread id no read can resolve.
    thread_id     UUID NOT NULL REFERENCES mail_threads(id) ON DELETE CASCADE,
    context       JSONB NOT NULL DEFAULT '{}'::jsonb,
    resume_at     TIMESTAMPTZ NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- One pause per (run, request). The engine deletes a row once its walk resumes,
-- so a repeat here is a graph that paused twice on the same thread: one arriving
-- letter would then resume it twice.
CREATE UNIQUE INDEX IF NOT EXISTS uq_automation_pending_mail_waits_run_thread
    ON automation_pending_mail_waits (run_id, thread_id);
-- Hot lookup: "which walks is this arriving letter the answer to" — read on every
-- incoming letter by worker.handleMailActivity.
CREATE INDEX IF NOT EXISTS idx_automation_pending_mail_waits_thread
    ON automation_pending_mail_waits (thread_id);
-- Hot lookup: "which pauses are past their deadline" — scanned by WaitScheduler
-- on every tick, alongside automation_pending_delays.
CREATE INDEX IF NOT EXISTS idx_automation_pending_mail_waits_resume_at
    ON automation_pending_mail_waits (resume_at);

COMMIT;
