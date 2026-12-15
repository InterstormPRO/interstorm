-- 000137_site_lead_routing.sql
-- Sites lead routing (growth-plan slice H, decision 8): a site's form
-- submissions can be routed to another project — the intake automation is
-- provisioned there (its own webhook node and token), and the lead tasks
-- carry the routing's tags and default assignee. This migration gives the
-- sites row the routing configuration:
--
--   lead_project_id  — the receiving project; NULL keeps the site's own
--                      project (the default routing).
--   lead_tags        — JSONB array of extra tags every lead task carries
--                      alongside the "site-lead" marker; NULL = none.
--   lead_assignee_id — the account every lead task is assigned to;
--                      NULL = no default assignee.
--
-- The intake pointers (ingest_node_id, lead_automation_id,
-- lead_sealed_token — migration 000134) keep describing where the webhook
-- lives; lead_project_id records which project that is.

BEGIN;

ALTER TABLE sites
    ADD COLUMN IF NOT EXISTS lead_project_id UUID,
    ADD COLUMN IF NOT EXISTS lead_tags JSONB,
    ADD COLUMN IF NOT EXISTS lead_assignee_id UUID;

COMMIT;