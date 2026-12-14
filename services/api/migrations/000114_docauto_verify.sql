-- 000114_docauto_verify.sql
-- The verification block ("Проверить заполненный документ"): after fill, check
-- that the file really contains the form's values and that each value still
-- matches the scan it was parsed from; report a протокол разногласий when not.
--
-- * source_text keeps the recognised text the values were read from. The
--   review screen shows values, not raw OCR, but verification has to compare a
--   value against what the scan actually said — and re-running OCR would charge
--   the provider again and could read a different text.
-- * disagreements holds the last verification's findings; verified_at says
--   when it ran. Both live on the document so the task screen can show
--   "checked, three disagreements" without opening an attachment.
-- * The status gains 'disputed': the file was filled, then checked, and the
--   check found at least one value that disagrees with the scan or never made
--   it into the rendered file.

BEGIN;

ALTER TABLE docauto_documents
    ADD COLUMN IF NOT EXISTS source_text   TEXT        NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS disagreements JSONB       NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS verified_at   TIMESTAMPTZ;

ALTER TABLE docauto_documents DROP CONSTRAINT IF EXISTS docauto_documents_status_check;
ALTER TABLE docauto_documents ADD CONSTRAINT docauto_documents_status_check
    CHECK (status IN ('parsed', 'review_required', 'approved', 'filled', 'failed', 'disputed'));

INSERT INTO automation_block_settings (block_type, enabled)
VALUES ('docauto_verify_document', TRUE)
ON CONFLICT (block_type) DO NOTHING;

COMMIT;
