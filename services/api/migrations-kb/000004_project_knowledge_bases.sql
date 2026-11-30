-- 000004_project_knowledge_bases.sql
-- Project-owned knowledge bases.
--
-- knowledge_bases.project_id already existed, but it means something else: the
-- project whose documents the base MIRRORS (task 4.6). Ownership is a separate
-- fact — which project created and administers the base — so it gets its own
-- column rather than overloading the mirror setting. A base can be owned by a
-- project without mirroring anything, and a workspace base can still mirror a
-- project's documents.
--
-- Name uniqueness follows the same per-scope rule as the SQL and 1C connectors
-- (migration 000113 in the main database): workspace names stay unique among
-- workspace rows, project names among that project's rows.
--
-- owner_project_id has no foreign key for the same reason knowledge_bases
-- already keeps project_id plain: the project lives in the other database,
-- which has separate credentials and lifetime.

BEGIN;

ALTER TABLE knowledge_bases ADD COLUMN IF NOT EXISTS owner_project_id UUID;
CREATE INDEX IF NOT EXISTS knowledge_bases_owner_project_idx
    ON knowledge_bases (owner_project_id) WHERE owner_project_id IS NOT NULL;

DROP INDEX IF EXISTS knowledge_bases_workspace_name_uniq;
CREATE UNIQUE INDEX IF NOT EXISTS knowledge_bases_workspace_name_uniq
    ON knowledge_bases (workspace_id, lower(name)) WHERE owner_project_id IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS knowledge_bases_project_name_uniq
    ON knowledge_bases (workspace_id, owner_project_id, lower(name)) WHERE owner_project_id IS NOT NULL;

COMMIT;
