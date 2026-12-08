-- 000126_docauto_recognition_providers.sql
-- The first layer of document automation — how a scan gets read at all — was
-- deployment-only: DOC_WORKER_*, DOCAUTO_OCR_* and DOCAUTO_VISION_MODEL are read
-- once at startup, so nothing could switch a tier off, point one at another
-- account, or tell an administrator why a photo of a form was refused. The three
-- tiers become providers on the singleton row the extraction model already uses
-- (000123). Every source defaults to 'env', so an installation that never opens
-- the tab reads scans exactly as it did before this file ran.
--
-- worker_source and ocr_source choose between the environment ('env'), an endpoint
-- written in this row ('own') and 'off'. vision adds 'extraction': it borrows the
-- base URL and key of the extraction provider and differs only in the model, which
-- is what a self-hosted OpenAI-compatible gateway usually needs.
--
-- A timeout of 0 means "not set — keep the environment value", the same way the
-- source columns keep an untouched row behaviour-identical. Keys are sealed with
-- internal/platform/secret and returned by nothing; the API answers whether one is
-- stored.
--
-- The three thresholds are the escalation gate: a reading whose average word
-- confidence falls under min_avg_confidence, whose share of unsure words goes over
-- max_low_confidence_share, or which found fewer than min_word_count words is
-- handed to the next tier instead of being taken at its word. They are global on
-- purpose — a scanner's quality does not depend on which form is being filled —
-- while coverage stays a per-form property, on docauto_forms and its versions.

BEGIN;

ALTER TABLE docauto_provider_settings
    ADD COLUMN IF NOT EXISTS worker_source            TEXT        NOT NULL DEFAULT 'env'
                                                      CHECK (worker_source IN ('env','own','off')),
    ADD COLUMN IF NOT EXISTS worker_url               TEXT        NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS worker_token_ciphertext  TEXT,
    ADD COLUMN IF NOT EXISTS ocr_source               TEXT        NOT NULL DEFAULT 'env'
                                                      CHECK (ocr_source IN ('env','own','off')),
    ADD COLUMN IF NOT EXISTS ocr_endpoint             TEXT        NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS ocr_api_key_ciphertext   TEXT,
    ADD COLUMN IF NOT EXISTS ocr_folder_id            TEXT        NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS ocr_model                TEXT        NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS vision_source            TEXT        NOT NULL DEFAULT 'env'
                                                      CHECK (vision_source IN ('env','extraction','own','off')),
    ADD COLUMN IF NOT EXISTS vision_base_url          TEXT        NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS vision_api_key_ciphertext TEXT,
    ADD COLUMN IF NOT EXISTS vision_model             TEXT        NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS extract_timeout_seconds  INTEGER     NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS worker_timeout_seconds   INTEGER     NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS ocr_timeout_seconds      INTEGER     NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS vision_timeout_seconds   INTEGER     NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS min_avg_confidence       NUMERIC(4,3) NOT NULL DEFAULT 0.600,
    ADD COLUMN IF NOT EXISTS max_low_confidence_share NUMERIC(4,3) NOT NULL DEFAULT 0.350,
    ADD COLUMN IF NOT EXISTS min_word_count           INTEGER      NOT NULL DEFAULT 8;

COMMIT;
