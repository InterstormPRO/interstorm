-- 000096_skill_packages.sql
-- Multi-file skills: a skill stops being a single block of text and becomes a
-- directory — skills/<name>/SKILL.md plus whatever the skill needs beside it
-- (scripts, document templates, reference data, assets) — modelled on Claude
-- Code / Codex skills.
--
-- Two tables, because the two questions are different:
--
--   skill_packages       — the workspace catalog. One row per skill, named
--                          workspace-wide, with its version, where it came
--                          from (builtin | uploaded | git) and when it was
--                          last refreshed. Browsable on its own, before any
--                          agent is involved.
--   skill_package_files  — the files themselves: one row per file, path
--                          relative to the skill's root (SKILL.md is the
--                          manifest), stored as bytes so a .docx or a .png
--                          survives the round trip.
--
-- Attaching a package to an agent is still an agent_skills row — the same row
-- an inline skill uses, so the executor, the provider-CLI sync and every
-- existing route keep working unchanged. package_id is what makes it a
-- multi-file skill: nil for an inline/marketplace skill, set for an attached
-- package. Deleting a package detaches it (SET NULL) rather than deleting the
-- agents' rows, so an agent keeps the manifest text it was configured with
-- and degrades to a single-file skill instead of silently losing its
-- instructions.
--
-- agent_skills.skill_content keeps holding SKILL.md's own content: it is the
-- manifest, the thing a chat agent (which cannot run files — see
-- docs/ai-agent/chat-agent.md) folds into its prompt, and the fallback if the
-- package is ever deleted.
--
-- IF NOT EXISTS / pg_constraint guards keep this safe to re-run.

BEGIN;

CREATE TABLE IF NOT EXISTS skill_packages (
    id          UUID         PRIMARY KEY DEFAULT gen_random_uuid(),
    name        VARCHAR(64)  NOT NULL,
    description TEXT         NOT NULL DEFAULT '',
    version     VARCHAR(32)  NOT NULL DEFAULT '1.0.0',
    -- builtin  — seeded by Interstorm PRO itself (reserved for a later phase; phase 2
    --            only ever writes uploaded/git rows).
    -- uploaded — a .zip or a folder chosen in the browser.
    -- git      — fetched from a public repository archive.
    source      VARCHAR(16)  NOT NULL,
    source_url  VARCHAR(512),
    source_ref  VARCHAR(128),
    source_path VARCHAR(512),
    created_by  UUID,
    created_at  TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_skill_packages_name UNIQUE (name),
    CONSTRAINT ck_skill_packages_source
        CHECK (source IN ('builtin', 'uploaded', 'git')),
    CONSTRAINT fk_skill_packages_created_by
        FOREIGN KEY (created_by)
        REFERENCES users(id)
        ON DELETE SET NULL
);

CREATE TABLE IF NOT EXISTS skill_package_files (
    id         UUID         PRIMARY KEY DEFAULT gen_random_uuid(),
    package_id UUID         NOT NULL,
    -- Relative to the skill's root and always slash-separated, e.g.
    -- "SKILL.md", "scripts/build.py", "templates/offer.docx". Absolute paths
    -- and ".." segments are rejected by the importer before they reach here;
    -- the CHECK is the belt to that braces.
    path       VARCHAR(512) NOT NULL,
    content    BYTEA        NOT NULL,
    -- Unix mode bits. 0644 for everything except files the importer marked
    -- executable (a script with a shebang), which get 0755 so the sandbox can
    -- run it directly.
    mode       INTEGER      NOT NULL DEFAULT 420,
    created_at TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    CONSTRAINT fk_skill_package_files_package
        FOREIGN KEY (package_id)
        REFERENCES skill_packages(id)
        ON DELETE CASCADE,
    CONSTRAINT ck_skill_package_files_path
        CHECK (path NOT LIKE '/%' AND path NOT LIKE '%..%' AND length(path) > 0)
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_skill_package_files_path
    ON skill_package_files (package_id, path);

ALTER TABLE agent_skills
    ADD COLUMN IF NOT EXISTS package_id UUID;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'fk_agent_skills_package'
    ) THEN
        ALTER TABLE agent_skills
            ADD CONSTRAINT fk_agent_skills_package
            FOREIGN KEY (package_id)
            REFERENCES skill_packages(id)
            ON DELETE SET NULL;
    END IF;
END $$;

-- "Which agents use this package" — the catalog's usages count, and the
-- detach-on-delete lookup.
CREATE INDEX IF NOT EXISTS idx_agent_skills_package
    ON agent_skills (package_id);

COMMIT;
