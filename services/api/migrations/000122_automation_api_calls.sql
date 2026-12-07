-- 000122_automation_api_calls.sql
-- Outbound-call ledger: the idempotency guard for call_api and
-- docauto_send_document, and the request journal they did not have.
--
-- Two separate problems live here, and neither is what the engine's existing
-- "visited" logic already solves. Within one run a node is never executed
-- twice: walk seeds its visited map from the run's recorded steps, and a
-- resumed walk does the same (worker/automation_consumer.go). The duplicates
-- come from OUTSIDE the graph — the trigger stream is delivered at-least-once,
-- and several consumer exit paths leave a message unacknowledged so
-- processPending replays it, which starts a whole new run of the same graph.
-- A second run means a new run_id, and a payment request that has no business
-- identity attached to it goes out a second time.
--
-- So the row's identity is (node_id, dedup_key) where dedup_key is whatever
-- the node's author declared identifies the business case — {{task.id}},
-- {{task.custom_field.order_no}}, {{event.delivery_id}} — and it falls back to
-- the run id when the node sets no key, which keeps today's behaviour and
-- still stops the replay-the-same-run case.
--
-- The window is enforced by expires_at read at claim time, NOT by a partial
-- unique index: Postgres rejects a non-immutable predicate such as
-- WHERE expires_at > now(), so "expired means replaceable" has to be a
-- condition of the upsert rather than a property of the index.
--
-- status records what is honestly known. 'unknown' is the state after the
-- request was handed to the transport and the connection died: the callee may
-- or may not have applied it, so no automatic retry is allowed and a human
-- resets the row. That distinction is the whole point of the ledger — a
-- 'failed' row can be retried freely, an 'unknown' row must not.
--
-- response_body is opt-in per node (ActionConfig.SaveResponse) because the
-- answer of a 1C or МИС call carries personal data, and it is read through
-- connections:read while the metadata of the row is read through
-- workflows:read. body_expires_at bounds how long that copy is kept.
--
-- project_id carries no foreign key, same reasoning as the drive ledger in
-- 000115: rows are read per project by the journal screen, and node/automation
-- cascades are what actually remove them.
--
-- Every statement is IF NOT EXISTS so this is safe to re-run.

BEGIN;

CREATE TABLE IF NOT EXISTS automation_api_calls (
    id              UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id      UUID        NOT NULL,
    automation_id   UUID        NOT NULL REFERENCES automations(id) ON DELETE CASCADE,
    -- The node owns the row: deleting the node or the automation takes its
    -- ledger with it, exactly like automation_drive_files.
    node_id         UUID        NOT NULL REFERENCES automation_nodes(id) ON DELETE CASCADE,
    -- Which block wrote the row, so the journal can label it.
    kind            TEXT        NOT NULL
                        CHECK (kind IN ('call_api', 'docauto_send')),
    -- The rendered business key. UNIQUE with node_id: the identity of "this
    -- same call" is the node's choice, not a hash of its request.
    dedup_key       TEXT        NOT NULL,
    -- The run currently holding the row. Nullable and without a foreign key:
    -- it is a claim token, and automation_runs may be cleaned up first.
    run_id          UUID,
    status          TEXT        NOT NULL
                        CHECK (status IN ('pending', 'sent', 'failed', 'unknown')),
    -- Claims made, so the journal can say "sent on the 3rd try".
    attempts        INTEGER     NOT NULL DEFAULT 0
                        CHECK (attempts >= 0),
    -- Runs this row suppressed. A counter on the winning row rather than its
    -- own rows: (node_id, dedup_key) is unique, and a suppressed call must
    -- never overwrite the record of the call that actually went out. This is
    -- the number that shows the ledger earning its keep.
    duplicate_count INTEGER     NOT NULL DEFAULT 0
                        CHECK (duplicate_count >= 0),
    -- Where it went, minus the query string: a token in a query parameter is
    -- a legitimate configuration, so the journal must not reproduce the URL.
    method          TEXT        NOT NULL DEFAULT '',
    host            TEXT        NOT NULL DEFAULT '',
    path            TEXT        NOT NULL DEFAULT '',
    response_status INTEGER,
    -- Only present when the node asked for it. '' means "not stored".
    response_body   TEXT        NOT NULL DEFAULT '',
    -- Why the last attempt failed or is still unknown; shown in the journal.
    last_error      TEXT        NOT NULL DEFAULT '',
    -- Past this moment the row no longer suppresses a repeat call.
    expires_at      TIMESTAMPTZ NOT NULL,
    -- When response_body stops being kept. NULL when nothing was stored.
    body_expires_at TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_automation_api_calls_node_key UNIQUE (node_id, dedup_key)
);

-- The journal screen reads one automation's rows newest-first; the claim path
-- starts from (node, key).
CREATE INDEX IF NOT EXISTS idx_automation_api_calls_automation
    ON automation_api_calls (automation_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_automation_api_calls_node
    ON automation_api_calls (node_id, status, created_at DESC);
-- "What did this run send" and the retention sweep.
CREATE INDEX IF NOT EXISTS idx_automation_api_calls_run
    ON automation_api_calls (run_id) WHERE run_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_automation_api_calls_expiry
    ON automation_api_calls (expires_at);
CREATE INDEX IF NOT EXISTS idx_automation_api_calls_body_expiry
    ON automation_api_calls (body_expires_at) WHERE body_expires_at IS NOT NULL;

COMMIT;
