-- Indexes for two paths that had none and get slower as an instance ages.
--
-- 1. Tasks by due date within a project. Serves two queries directly:
--      * the task list sorted by due date (applyTaskSort emits
--        "due_date ASC NULLS LAST, created_at ASC, id ASC", the index tail),
--        which is also how the home calendar draws its month grid;
--      * due-date range filters - the list's DueDateAfter/DueDateBefore, and
--        the window ListAssignedTasksWindow intersects that grid with.
--    Both compare due_date against a constant from the request, which is what
--    an index can seek on. The due-date scheduler (ListDueDateCandidates)
--    keeps t.due_date bare on one side as well, so the column is indexable
--    there too, but its offset is read from the trigger node's config and the
--    planner applies that after the join, so the query still reads the
--    project's live tasks.
--    Partial on deleted_at IS NULL like idx_tasks_cursor_pagination, because
--    every one of those queries excludes soft-deleted tasks.
--
-- 2. Automation runs by start time, for the optional run-history retention
--    worker (AUTOMATION_RUN_RETENTION_DAYS), which removes the oldest finished
--    runs in batches.
--
-- Plain CREATE INDEX (not CONCURRENTLY): migrations run inside a transaction.
-- It blocks writes to the table for the duration of the build — about a second
-- per few hundred thousand rows.
CREATE INDEX IF NOT EXISTS idx_tasks_project_due_date
    ON tasks (project_id, due_date, created_at, id)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_automation_runs_started_at
    ON automation_runs (started_at);
