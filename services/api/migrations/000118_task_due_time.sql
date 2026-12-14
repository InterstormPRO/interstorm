-- 000118_task_due_time.sql
-- A task's due moment can carry a time of day, so a meeting can be scheduled
-- for the same moment without inventing a separate "when" on the meeting.
--
-- due_time is deliberately TEXT 'HH:MM' and not a TIME column:
--
--   * tasks.due_date stays DATE. Everything that already reads it — the
--     due_date_after/before filters, the (due_date, created_at, id) cursors,
--     the Gantt bar geometry and the due_date_reached automation trigger — is
--     day-based and unchanged, so adding a time here cannot shift any of it.
--   * a TIME column comes back through sqlx/pgx as pgtype.Time, which would
--     have to be converted at every scan site; 'HH:MM' round-trips unchanged
--     through the database, the API and the browser.
--   * the value is a wall-clock time in the project's own frame, not an
--     instant, so it must not carry a zone.
--
-- The check keeps every writer honest: empty string, '9:00' and '24:00' are
-- all refused (see tasksvc's validation for the same rule on the Go side).

BEGIN;

ALTER TABLE tasks ADD COLUMN IF NOT EXISTS due_time TEXT;

ALTER TABLE tasks DROP CONSTRAINT IF EXISTS ck_tasks_due_time;
ALTER TABLE tasks
    ADD CONSTRAINT ck_tasks_due_time
    CHECK (due_time IS NULL OR due_time ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$');

-- A time without a date says nothing, so the pair is enforced here as well as
-- in the go service.
ALTER TABLE tasks DROP CONSTRAINT IF EXISTS ck_tasks_due_time_needs_date;
ALTER TABLE tasks
    ADD CONSTRAINT ck_tasks_due_time_needs_date
    CHECK (due_time IS NULL OR due_date IS NOT NULL);

COMMIT;
