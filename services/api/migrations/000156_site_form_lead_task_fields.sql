-- 000156_site_form_lead_task_fields.sql
-- lead_task 2.0: task type, due date and e-mail notification on a lead form.
--
-- A lead_task destination used to carry only the receiver project, the tags
-- and the assignee. Three more columns let the provisioned graph build the
-- task the way the routing means it:
--
--   lead_task_type_id   -- the task type of the created task in the target
--                          project (nil keeps the project's default type).
--   lead_due_days       -- the due date relative to arrival: 0 is today,
--                          N is N days after the submission. NULL leaves the
--                          due date unset.
--   lead_notify_emails  -- explicit e-mail recipients of the lead
--                          notification. Non-empty makes the provisioned graph
--                          carry a mail_send node, which writes through a
--                          sendable mailbox of the target project.

BEGIN;

ALTER TABLE site_forms
    ADD COLUMN IF NOT EXISTS lead_task_type_id UUID,
    ADD COLUMN IF NOT EXISTS lead_due_days INTEGER,
    ADD COLUMN IF NOT EXISTS lead_notify_emails TEXT[];

ALTER TABLE site_forms
    DROP CONSTRAINT IF EXISTS ck_site_forms_lead_due_days;

ALTER TABLE site_forms
    ADD CONSTRAINT ck_site_forms_lead_due_days
        CHECK (lead_due_days IS NULL OR (lead_due_days >= 0 AND lead_due_days <= 365));

COMMIT;
