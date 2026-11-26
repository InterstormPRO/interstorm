-- 000110_meeting_protocol_templates.sql
-- Project-scoped protocol templates and on-demand protocol generation.
-- A template is an instruction for the LLM plus an ordered set of sections
-- the generated markdown must contain. The built-in base protocol is not
-- stored here: a meeting with protocol_template_id = NULL was produced by
-- the deterministic builder from helpers.go.

BEGIN;

CREATE TABLE IF NOT EXISTS meeting_protocol_templates (
    id          UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id  UUID        NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name        TEXT        NOT NULL,
    description TEXT        NOT NULL DEFAULT '',
    instruction TEXT        NOT NULL,
    sections    JSONB       NOT NULL DEFAULT '[]'::jsonb,
    is_default  BOOLEAN     NOT NULL DEFAULT FALSE,
    created_by  UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT ck_meeting_protocol_templates_name CHECK (length(btrim(name)) BETWEEN 1 AND 120),
    CONSTRAINT ck_meeting_protocol_templates_sections CHECK (jsonb_typeof(sections) = 'array')
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_meeting_protocol_templates_name
    ON meeting_protocol_templates (project_id, lower(name));
CREATE UNIQUE INDEX IF NOT EXISTS uq_meeting_protocol_templates_default
    ON meeting_protocol_templates (project_id) WHERE is_default;
CREATE INDEX IF NOT EXISTS idx_meeting_protocol_templates_project
    ON meeting_protocol_templates (project_id, name);

ALTER TABLE meetings
    ADD COLUMN IF NOT EXISTS protocol_template_id UUID
        REFERENCES meeting_protocol_templates(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS protocol_generation_status TEXT NOT NULL DEFAULT 'none'
        CHECK (protocol_generation_status IN ('none', 'queued', 'running', 'ready', 'failed')),
    ADD COLUMN IF NOT EXISTS protocol_generation_notice TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS protocol_generation_attempts INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS protocol_requested_by UUID
        REFERENCES accounts(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS idx_meetings_protocol_queue
    ON meetings (protocol_generation_status, updated_at, id)
    WHERE protocol_generation_status = 'queued';

COMMIT;
