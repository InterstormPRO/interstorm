-- 000127_automation_external_run.sql
-- A business key on the run row, so an external activation that arrives twice
-- starts one run instead of two.
--
-- The trigger stream is delivered at-least-once and several consumer exit paths
-- leave a message unacknowledged so processPending replays it (the reasoning
-- recorded in 000122). The outbound-call ledger solves that for a single node;
-- it cannot solve it for a whole graph, because a replayed webhook call starts a
-- second run that then re-runs every step whose node declares no dedup key.
-- Once an activation can carry fields, an integrator's retry is no longer
-- cosmetic — it is a second invoice, a second customer message.
--
-- So the claim lives on the run itself: (trigger_node_id, external_key) is
-- unique while the window is open, and the entry point that loses that race gets
-- the existing run's id back and publishes nothing.
--
-- The window is enforced by external_key_expires_at read at claim time, not by
-- the index — Postgres rejects a non-immutable predicate such as
-- WHERE expires_at > now(), so "expired means replaceable" is a condition of the
-- statement rather than a property of the index. Same reasoning, and the same
-- consequence, as automation_api_calls: an expired claim is released (set back to
-- NULL) inside the claiming transaction, because the index would otherwise block
-- the same business case forever after one day.
--
-- external_key is NULL for every run started by any other trigger and for an
-- api_trigger call that sent no key. Postgres treats NULLs as distinct in a
-- unique index, so those runs never collide with each other — an unkeyed call
-- behaves exactly as it does today.
--
-- Every statement is IF NOT EXISTS so this is safe to re-run.

BEGIN;

ALTER TABLE automation_runs
    ADD COLUMN IF NOT EXISTS external_key TEXT,
    ADD COLUMN IF NOT EXISTS external_key_expires_at TIMESTAMPTZ;

-- The claim lookup and the guard at the same time: "has this node already
-- started a run for this case?" is answered by whether the insert is allowed.
CREATE UNIQUE INDEX IF NOT EXISTS uq_automation_runs_external_key
    ON automation_runs (trigger_node_id, external_key)
    WHERE external_key IS NOT NULL;

COMMIT;
