-- 000132_sites.sql
-- Sites: Astro-powered websites managed inside a project. Paca is the CMS
-- and backend, Astro is the frontend build engine: the site's content lives
-- as structured files in its Astro Git project, the build and preview run in
-- a static environment, and publishing ships the built dist/ to external
-- targets.
--
-- * sites — one website. The shape follows the project-scoped entities
--   (environments, git_repositories): a NOT NULL project_id with a foreign
--   key, a per-project slug, soft delete. environment_id points at the
--   static environment the Astro project is built and previewed in; it is
--   SET NULL on environment deletion so the site row (and its deploy
--   history) survives the loss of its workspace — the Git repository is the
--   source of truth, the environment is disposable (see the
--   environments.volume persistence model). repository_id links the site's
--   Git repository through the existing Git integration; it is nullable so
--   a site can be scaffolded before a repository is linked, and SET NULL so
--   unlinking a repository never destroys the site. ingest_node_id names the
--   automation webhook trigger node that receives the site's form
--   submissions (leads); it is a bare uuid without a foreign key because the
--   node belongs to the automation engine's own tables and may be recreated
--   independently of the site.
--
-- * site_publish_targets — where a built site is published. The shape
--   follows the connectors of 000102/000104/000113/000115 and mail_mailboxes:
--   a nullable project_id where NULL keeps the row workspace-wide, and no
--   foreign key to projects (a dangling owner id is harmless; the row is read
--   by the publish screens, never joined by a project's own tables). The
--   non-secret configuration (host, port, user, path, url, method, headers)
--   is the config JSONB; the credential (an SSH private key or password for
--   kind 'ssh', a bearer token for kind 'http') is the secret column, sealed
--   by internal/platform/secret and never returned through DTOs.
--
-- * site_deploys — the publish ledger, one row per publish attempt: which
--   site went to which target, at which commit, with which outcome. It is
--   append-only history — nothing updates a row after it reaches a terminal
--   status, so "what is live and since when" stays answerable.

BEGIN;

-- Sites ---------------------------------------------------------------------

CREATE TABLE IF NOT EXISTS sites (
    id         UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id UUID        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    name       TEXT        NOT NULL,
    -- The user-facing identifier, unique per project among live rows
    -- (uq_sites_project_slug). Mirrors environments.slug's convention.
    slug       TEXT        NOT NULL,
    -- The Astro starter the site was scaffolded from ("minimal", "blog",
    -- "portfolio", "marks", ...). Informational after scaffolding: the
    -- project itself is plain Astro from then on.
    starter    TEXT        NOT NULL DEFAULT 'minimal',
    -- SET NULL on repository deletion: unlinking keeps the site and its
    -- deploy history, the repository link is what goes away.
    repository_id  UUID REFERENCES git_repositories (id) ON DELETE SET NULL,
    -- SET NULL on environment deletion: the Git repository is the source of
    -- truth, the environment is a disposable workspace.
    environment_id UUID REFERENCES environments (id) ON DELETE SET NULL,
    -- Mirrored exactly by the Go constants in internal/domain/site: every
    -- repository INSERT passes status explicitly, so a zero value would be
    -- rejected here rather than silently stored. 'provisioning' is the
    -- worker's lease state — a site claimed by ClaimSiteForProvisioning; a
    -- replica crash mid-lease leaves it here until the stale reclaim in the
    -- same claim statement picks it up again.
    status    TEXT        NOT NULL DEFAULT 'creating',
    -- The automation webhook trigger node that receives this site's form
    -- submissions (leads). Bare uuid on purpose — see the header comment.
    ingest_node_id UUID,
    error_message TEXT,
    created_by  UUID,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at  TIMESTAMPTZ,
    CONSTRAINT ck_sites_status CHECK (status IN ('creating', 'provisioning', 'ready', 'error'))
);

-- A slug is unique per project among live rows only: a soft-deleted site
-- frees its slug for reuse, the same convention environments follow.
CREATE UNIQUE INDEX IF NOT EXISTS uq_sites_project_slug
    ON sites (project_id, lower(slug)) WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_sites_project
    ON sites (project_id, created_at DESC);

-- Publish targets -------------------------------------------------------------

CREATE TABLE IF NOT EXISTS site_publish_targets (
    id         UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    -- NULL keeps the target workspace-wide; a project id scopes it to that
    -- project. No foreign key to projects, the connector convention.
    project_id UUID,
    name       TEXT        NOT NULL,
    -- 'ssh' publishes by placing dist/ on a server over SSH; 'http' POSTs
    -- it to an arbitrary endpoint (an object store's ingest, a deploy
    -- receiver). The set is this build's business; a CHECK would turn a
    -- downgrade into a stuck migration.
    kind       TEXT        NOT NULL,
    -- The non-secret half of the configuration: host/port/user/path for
    -- 'ssh', method/url/headers for 'http'. Validated in the service layer,
    -- which refuses a config its kind cannot speak with.
    config     JSONB       NOT NULL DEFAULT '{}'::jsonb,
    -- The sealed credential: an SSH private key or password ('ssh'), a
    -- bearer token ('http'). Sealed by internal/platform/secret; empty means
    -- "no credential" (key-based SSH without a password, an open endpoint).
    -- Never returned through DTOs.
    secret     TEXT        NOT NULL DEFAULT '',
    created_by UUID,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at TIMESTAMPTZ,
    CONSTRAINT ck_site_publish_targets_kind CHECK (kind IN ('ssh', 'http'))
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_site_publish_targets_project_name
    ON site_publish_targets (COALESCE(project_id, '00000000-0000-0000-0000-000000000000'::uuid), lower(name))
    WHERE deleted_at IS NULL;

-- Deploys -----------------------------------------------------------------------

CREATE TABLE IF NOT EXISTS site_deploys (
    id         UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    site_id    UUID        NOT NULL REFERENCES sites (id) ON DELETE CASCADE,
    -- SET NULL: the history of "what was published where" outlives the
    -- target row's deletion.
    target_id  UUID REFERENCES site_publish_targets (id) ON DELETE SET NULL,
    -- The repository commit that was built and shipped; empty when the
    -- publish ran against uncommitted working-tree state.
    commit_sha TEXT        NOT NULL DEFAULT '',
    -- Mirrored exactly by the Go constants in internal/domain/site.
    status     TEXT        NOT NULL DEFAULT 'pending',
    error_message TEXT,
    created_by UUID,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT ck_site_deploys_status CHECK (status IN ('pending', 'running', 'success', 'failed'))
);

-- The site page's deploy history: newest first.
CREATE INDEX IF NOT EXISTS idx_site_deploys_site
    ON site_deploys (site_id, created_at DESC);

COMMIT;