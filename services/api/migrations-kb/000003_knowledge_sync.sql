-- Knowledge synchronisation (phase 4, task 4.6).
--
-- Three things land here, all of them consequences of the two-database split:
--
--   * a per-base switch that mirrors a project's BlockNote documents into the
--     base, plus the schedule a web source is re-fetched on;
--   * the two source types kb_documents already reserved ('project_doc',
--     'web') get the bookkeeping the periodic jobs need;
--   * kb_reconcile_runs, where the periodic two-database reconcile leaves its
--     report so an administrator can see what it fixed instead of reading the
--     API log.
--
-- Nothing here references the main database. The reconcile job is what closes
-- that gap from the application side.

-- knowledge_bases ---------------------------------------------------------------------------------

-- Mirrors the project named by project_id into this base. project_id was
-- already nullable for future project-scoped bases; 4.6 gives it its first
-- real meaning: the project whose documents this base follows. A base with
-- the switch off stays exactly as it was — manual uploads and links only.
ALTER TABLE knowledge_bases
	ADD COLUMN IF NOT EXISTS sync_project_docs BOOLEAN NOT NULL DEFAULT FALSE;
-- NOT VALID so the (currently empty) check does not force a scan on every
-- deployment that already has bases; new and updated rows are still checked.
DO $$
BEGIN
	IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'knowledge_bases_sync_needs_project') THEN
		ALTER TABLE knowledge_bases
			ADD CONSTRAINT knowledge_bases_sync_needs_project
			CHECK (NOT sync_project_docs OR project_id IS NOT NULL) NOT VALID;
	END IF;
END
$$;

COMMENT ON COLUMN knowledge_bases.sync_project_docs IS
	'Mirror the documents of project_id into this base (task 4.6); needs project_id.';

CREATE INDEX IF NOT EXISTS knowledge_bases_sync_project_idx
	ON knowledge_bases (project_id) WHERE sync_project_docs;

-- kb_documents ------------------------------------------------------------------------------------

-- next_refresh_at drives the web-source refresh: NULL means "never refresh",
-- which is what every upload and project-document mirror keeps. A page is due
-- once the moment passes; the job fetches it, compares the text hash and, only
-- when the text changed, re-queues the row through the normal ingest path.
ALTER TABLE kb_documents
	ADD COLUMN IF NOT EXISTS next_refresh_at TIMESTAMPTZ;
ALTER TABLE kb_documents
	ADD COLUMN IF NOT EXISTS last_refreshed_at TIMESTAMPTZ;

COMMENT ON COLUMN kb_documents.next_refresh_at IS
	'When a web source is next re-fetched; NULL for sources that are never refreshed.';

CREATE INDEX IF NOT EXISTS kb_documents_refresh_due_idx
	ON kb_documents (next_refresh_at) WHERE next_refresh_at IS NOT NULL;

-- A project-document mirror is found by (kb_id, source_type, source_ref), the
-- same key its unique index uses; the reconcile job also scans by type, so
-- give that its own cheap index.
CREATE INDEX IF NOT EXISTS kb_documents_source_type_idx
	ON kb_documents (source_type) WHERE source_type <> 'upload';

-- kb_reconcile_runs -------------------------------------------------------------------------------

-- One row per reconcile pass. The counts are what the admin screen shows; the
-- detail holds the ids, so a row the job removed can still be explained after
-- the fact. Rows are pruned by the job itself (see knowledge_sync_worker.go),
-- not by a trigger.
CREATE TABLE IF NOT EXISTS kb_reconcile_runs (
	id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
	started_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
	finished_at      TIMESTAMPTZ,
	status           TEXT NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'ok', 'failed')),
	orphan_bindings  INTEGER NOT NULL DEFAULT 0 CHECK (orphan_bindings >= 0),
	orphan_documents INTEGER NOT NULL DEFAULT 0 CHECK (orphan_documents >= 0),
	stale_base_links INTEGER NOT NULL DEFAULT 0 CHECK (stale_base_links >= 0),
	detail           JSONB NOT NULL DEFAULT '{}'::jsonb,
	error            TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS kb_reconcile_runs_started_idx
	ON kb_reconcile_runs (started_at DESC);

COMMENT ON TABLE kb_reconcile_runs IS
	'Outcome of each periodic reconcile between the main database and kb-db (task 4.6).';
