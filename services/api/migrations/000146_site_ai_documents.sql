-- 000146_site_ai_documents.sql
-- Site AI documents: the materials a user uploads to a site (Word, PDF, ...)
-- that the site's AI editing can receive as conversation attachments. The
-- canonical bytes live in object storage under sites/<siteId>/ai-documents/
-- (the memory-file model); the row holds the metadata, the extraction status
-- and the extracted text the preview shows — so listing and previewing never
-- touch storage, and the attach step copies the bytes into the conversation's
-- attachment via the attachment service.
--
--   extract_status — 'extracted' (text is on the row), 'skipped' (the file type
--                    carries no text worth extracting), 'failed' (the extractor
--                    refused or errored; extract_error says why).
--   extracted_text — the prompt-side text, capped at the API layer.

BEGIN;

CREATE TABLE IF NOT EXISTS site_ai_documents (
    id         UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    site_id    UUID        NOT NULL REFERENCES sites (id) ON DELETE CASCADE,
    name       TEXT        NOT NULL,
    content_type TEXT      NOT NULL DEFAULT '',
    size_bytes BIGINT      NOT NULL DEFAULT 0,
    storage_key TEXT       NOT NULL,
    -- Mirrored exactly by the Go constants in internal/domain/site: the
    -- repository INSERT passes extract_status explicitly, so a zero value
    -- would be rejected here rather than silently stored.
    extract_status TEXT    NOT NULL DEFAULT 'skipped',
    extract_error TEXT,
    extracted_text TEXT,
    created_by UUID,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT ck_site_ai_documents_extract_status CHECK (extract_status IN ('extracted', 'skipped', 'failed'))
);

-- The panel's list: one site's documents, newest first.
CREATE INDEX IF NOT EXISTS idx_site_ai_documents_site
    ON site_ai_documents (site_id, created_at DESC);

COMMIT;