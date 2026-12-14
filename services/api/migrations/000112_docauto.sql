-- 000112_docauto.sql
-- Document automation blocks for the automation builder.
--
-- A *form* is the reusable resource the two docauto blocks reference: the
-- output format, the field mapping (what to pull out of the scan), the rules
-- (what makes a value acceptable) and, for docx/xlsx, the user's own template
-- file. Publishing freezes an immutable *version*; automations always point at
-- a version, so a later edit to the draft never changes a live process.
--
-- *Documents* are the per-scan results: extracted values, issues and evidence.
-- They are domain records (values under review), not an execution queue — the
-- automation engine's own Run/RunStep still tracks runs.
--
-- *automation_block_settings* is the superadmin's block registry: which blocks
-- the automation builder offers. A missing row means "enabled", so new blocks
-- ship without a backfill.

BEGIN;

CREATE TABLE IF NOT EXISTS docauto_forms (
    id               UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id       UUID        NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name             TEXT        NOT NULL,
    description      TEXT        NOT NULL DEFAULT '',
    output_format    TEXT        NOT NULL CHECK (output_format IN ('docx', 'xlsx', 'json')),
    parent_form_id   UUID        REFERENCES docauto_forms(id) ON DELETE SET NULL,
    status           TEXT        NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'published')),
    template_file_id UUID        REFERENCES files(id) ON DELETE SET NULL,
    fields           JSONB       NOT NULL DEFAULT '[]'::jsonb,
    rules            JSONB       NOT NULL DEFAULT '[]'::jsonb,
    created_by       UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_docauto_forms_project ON docauto_forms (project_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_docauto_forms_project_name
    ON docauto_forms (project_id, lower(name));

CREATE TABLE IF NOT EXISTS docauto_form_versions (
    id               UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    form_id          UUID        NOT NULL REFERENCES docauto_forms(id) ON DELETE CASCADE,
    version          INTEGER     NOT NULL,
    output_format    TEXT        NOT NULL CHECK (output_format IN ('docx', 'xlsx', 'json')),
    template_file_id UUID        REFERENCES files(id) ON DELETE SET NULL,
    fields           JSONB       NOT NULL DEFAULT '[]'::jsonb,
    rules            JSONB       NOT NULL DEFAULT '[]'::jsonb,
    published_by     UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    published_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (form_id, version)
);

CREATE TABLE IF NOT EXISTS docauto_documents (
    id               UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id       UUID        NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    form_version_id  UUID        NOT NULL REFERENCES docauto_form_versions(id) ON DELETE CASCADE,
    task_id          UUID        REFERENCES tasks(id) ON DELETE SET NULL,
    source_file_id   UUID        REFERENCES files(id) ON DELETE SET NULL,
    values           JSONB       NOT NULL DEFAULT '{}'::jsonb,
    issues           JSONB       NOT NULL DEFAULT '[]'::jsonb,
    evidence         JSONB       NOT NULL DEFAULT '{}'::jsonb,
    confidence       JSONB       NOT NULL DEFAULT '{}'::jsonb,
    status           TEXT        NOT NULL DEFAULT 'parsed'
                         CHECK (status IN ('parsed', 'review_required', 'approved', 'filled', 'failed')),
    output_file_id   UUID        REFERENCES files(id) ON DELETE SET NULL,
    approved_by      UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    approved_at      TIMESTAMPTZ,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_docauto_documents_task
    ON docauto_documents (project_id, task_id, created_at DESC);

CREATE TABLE IF NOT EXISTS automation_block_settings (
    block_type TEXT        PRIMARY KEY,
    enabled    BOOLEAN     NOT NULL DEFAULT TRUE,
    updated_by UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO automation_block_settings (block_type, enabled) VALUES
    ('docauto_parse_scan', TRUE),
    ('docauto_fill_form', TRUE)
ON CONFLICT (block_type) DO NOTHING;

COMMIT;