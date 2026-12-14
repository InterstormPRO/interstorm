-- 000113_project_data_sources.sql
-- Project-owned data connectors: a SQL connection or a 1C publication may now
-- belong to one project instead of the workspace.
--
-- Until now both tables described workspace-level entities created with
-- settings:write, which is a superadmin/ADMIN tier. Project administrators
-- need to connect their own project's databases and 1C publications, so a
-- nullable project_id was added: NULL keeps the workspace-wide meaning and
-- every existing row, a non-NULL value makes the row project-owned and
-- manageable by that project's members holding connections:write.
--
-- Name uniqueness moves from "one namespace per table" to "one namespace per
-- scope": workspace names stay unique among workspace rows, project names
-- among that project's rows. A project may therefore reuse a workspace name,
-- which is what an operator copying a connection into a project expects.
--
-- There is no foreign key to projects: the connectors are read by agents and
-- by the admin UI, projects are deleted rarely, and a dangling owner id is
-- harmless (the row is simply not visible in any project). The knowledge
-- database has the same rule for its own project references.

BEGIN;

ALTER TABLE sql_connections ADD COLUMN IF NOT EXISTS project_id UUID;
ALTER TABLE onec_connections ADD COLUMN IF NOT EXISTS project_id UUID;

DROP INDEX IF EXISTS uq_sql_connections_name_lower;
CREATE UNIQUE INDEX IF NOT EXISTS uq_sql_connections_workspace_name_lower
    ON sql_connections (lower(name)) WHERE project_id IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS uq_sql_connections_project_name_lower
    ON sql_connections (project_id, lower(name)) WHERE project_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_sql_connections_project_id
    ON sql_connections (project_id) WHERE project_id IS NOT NULL;

DROP INDEX IF EXISTS uq_onec_connections_name_lower;
CREATE UNIQUE INDEX IF NOT EXISTS uq_onec_connections_workspace_name_lower
    ON onec_connections (lower(name)) WHERE project_id IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS uq_onec_connections_project_name_lower
    ON onec_connections (project_id, lower(name)) WHERE project_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_onec_connections_project_id
    ON onec_connections (project_id) WHERE project_id IS NOT NULL;

COMMIT;
