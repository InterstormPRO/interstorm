-- 000134_site_lead_intake.sql
-- Sites lead intake (slice D of the Astro Sites architecture plan): a lead
-- is a task. The site's form POSTs to the site's webhook node
-- (POST /api/v1/webhooks/automations/{nodeId}), and a provisioned
-- automation walks the event into a create_task block under the site's
-- "Leads" inbox task. This migration gives the sites row the two pointers
-- the intake needs: the automation that owns the webhook node (ingest_node_id
-- itself landed with 000132) and the webhook token, sealed with the same
-- secret encryptor the publish targets use — the plaintext is decryptable by
-- the API layer only, never persisted.
--
-- Both columns stay NULL until the first leads read (or token request)
-- provisions the automation; a site without one simply has no intake yet.

BEGIN;

ALTER TABLE sites
    ADD COLUMN IF NOT EXISTS lead_automation_id UUID,
    ADD COLUMN IF NOT EXISTS lead_sealed_token TEXT;

COMMIT;