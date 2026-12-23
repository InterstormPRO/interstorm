-- 000152_site_forms.sql
-- Named lead forms (sites-kit plan, slice 2).
--
-- A site used to have exactly one lead intake, held on the sites row
-- (ingest_node_id, lead_automation_id, lead_sealed_token, lead_project_id,
-- lead_tags, lead_assignee_id). The Sites panel and the agent manage a list
-- of named forms instead: every form has its own slug (the name
-- <LeadForm form="slug"> renders), its own fields, its own submit label and
-- success text, and its own destination -- either a lead task inside Paca
-- (the provisioned api_trigger -> honeypot -> timing -> create_task -> notify
-- graph) or a webhook node of one of the project's automations.
--
-- The sites columns stay. They are the legacy intake the /leads endpoints
-- keep serving, and the backfill below hands an existing intake to the form
-- 'main', so a site that already collects leads keeps collecting them through
-- the new path with the same automation, node and token.
--
--   destination_kind -- 'lead_task' (a task in Paca) or 'automation' (a
--                      webhook node of one of the project's automations).
--   automation_id / node_id / sealed_token -- the form's intake pointers: the
--                      provisioned graph for 'lead_task', the chosen
--                      automation's webhook node for 'automation'. The token
--                      is sealed through the platform secret, like a publish
--                      target's secret, and never leaves the service in
--                      plaintext except through the form's own write.
--   fields -- JSONB array of {key,label,type,required,placeholder,options}.

BEGIN;

CREATE TABLE IF NOT EXISTS site_forms (
    id               UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    site_id          UUID        NOT NULL REFERENCES sites (id) ON DELETE CASCADE,
    slug             TEXT        NOT NULL,
    name             TEXT        NOT NULL DEFAULT '',
    fields           JSONB       NOT NULL DEFAULT '[]'::jsonb,
    submit_label     TEXT        NOT NULL DEFAULT '',
    success_text     TEXT        NOT NULL DEFAULT '',
    destination_kind TEXT        NOT NULL DEFAULT 'lead_task',
    lead_project_id  UUID,
    lead_tags        JSONB,
    lead_assignee_id UUID,
    automation_id    UUID,
    node_id          UUID,
    sealed_token     TEXT,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- The slug is what a page names (<LeadForm form="slug">) and what the kit
    -- writes into forms.json, so one site cannot carry two of a kind.
    CONSTRAINT uq_site_forms_site_slug UNIQUE (site_id, slug),
    CONSTRAINT ck_site_forms_destination CHECK (destination_kind IN ('lead_task', 'automation')),
    CONSTRAINT ck_site_forms_fields CHECK (jsonb_typeof(fields) = 'array')
);

-- The panel's list and the kit pass: one site's forms, in creation order.
CREATE INDEX IF NOT EXISTS idx_site_forms_site
    ON site_forms (site_id, created_at);

-- The backfill: every live site that already has a lead intake keeps it as
-- the form 'main', with the fields the copyable snippet has always rendered.
-- Idempotent by the unique constraint, so a restart never duplicates it.
INSERT INTO site_forms (site_id, slug, name, fields, destination_kind,
                        lead_project_id, lead_tags, lead_assignee_id,
                        automation_id, node_id, sealed_token)
SELECT s.id,
       'main',
       '',
       -- The cast wraps the whole concatenation: applied to the last
       -- literal alone it would parse "…}]` as a bare object and fail.
       ('[{"key":"name","label":"Name","type":"text","required":true},' ||
        '{"key":"email","label":"Email","type":"email"},' ||
        '{"key":"message","label":"Message","type":"textarea"}]'
       )::jsonb,
       'lead_task',
       s.lead_project_id,
       s.lead_tags,
       s.lead_assignee_id,
       s.lead_automation_id,
       s.ingest_node_id,
       s.lead_sealed_token
FROM sites s
WHERE s.deleted_at IS NULL
  AND s.lead_automation_id IS NOT NULL
  AND s.ingest_node_id IS NOT NULL
ON CONFLICT (site_id, slug) DO NOTHING;

COMMIT;