-- 000116_docauto_markup.sql
-- Visual template markup for document automation.
--
-- Until now a form's uploaded template was only a file the filler filled: the
-- editor could not show where a field lands, and a JSON form carried no
-- template at all (its output was a flat map). This migration gives a form
-- everything the markup editor needs to survive an edit round trip:
--
-- * source_file_id keeps the file the user uploaded, byte for byte. Marking up
--   writes {{tokens}} into the document body, so the marked template
--   (template_file_id) drifts from the original; "reset markup" restores from
--   here without asking the user to upload again.
-- * json_template keeps a JSON form's uploaded structure. The output repeats
--   its keys, nesting and order, so it has to be stored as a structure rather
--   than as a flat key list.
-- * coverage_threshold is the per-form fill percentage at which reading is
--   considered good enough. It is only *configured* here: the escalation that
--   executes it belongs to the OCR/parse automation nodes and lands in a later
--   slice. Defaulting to 100 means "every field must be read", which is the
--   current behaviour, so nothing changes for existing forms.
-- * ocr_trace records which reading tiers ran for a document (worker, paid
--   engine, vision model) and what each said. The column arrives now so that
--   slice needs no second migration; today it stays null.
--
-- Field-level metadata (path, anchor, repeat) lives inside the existing
-- fields JSONB and needs no columns: a field is the same object either way.

BEGIN;

ALTER TABLE docauto_forms
    ADD COLUMN IF NOT EXISTS source_file_id      UUID REFERENCES files(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS json_template       JSONB,
    ADD COLUMN IF NOT EXISTS coverage_threshold  INTEGER NOT NULL DEFAULT 100;

ALTER TABLE docauto_forms DROP CONSTRAINT IF EXISTS docauto_forms_coverage_threshold_check;
ALTER TABLE docauto_forms ADD CONSTRAINT docauto_forms_coverage_threshold_check
    CHECK (coverage_threshold BETWEEN 0 AND 100);

ALTER TABLE docauto_form_versions
    ADD COLUMN IF NOT EXISTS json_template       JSONB,
    ADD COLUMN IF NOT EXISTS coverage_threshold  INTEGER NOT NULL DEFAULT 100;

ALTER TABLE docauto_form_versions DROP CONSTRAINT IF EXISTS docauto_form_versions_coverage_threshold_check;
ALTER TABLE docauto_form_versions ADD CONSTRAINT docauto_form_versions_coverage_threshold_check
    CHECK (coverage_threshold BETWEEN 0 AND 100);

ALTER TABLE docauto_documents
    ADD COLUMN IF NOT EXISTS ocr_trace   JSONB,
    ADD COLUMN IF NOT EXISTS repeat_rows JSONB;

-- Existing forms: the marked template and the original are the same file,
-- because nothing could have changed it. A later "reset markup" on such a form
-- still works: it restores the same bytes.
UPDATE docauto_forms
   SET source_file_id = template_file_id
 WHERE source_file_id IS NULL
   AND template_file_id IS NOT NULL;

COMMIT;
