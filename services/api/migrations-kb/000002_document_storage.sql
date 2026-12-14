-- Document source storage (phase 4, task 4.3).
--
-- Ingestion runs in a background worker, not inside the upload request, so
-- the bytes have to outlive that request. Uploads are therefore copied into
-- the object store the rest of the app already uses (attachments, avatars,
-- exports) and kb_documents keeps the object key; the worker downloads it,
-- parses, chunks and embeds. Keeping the file instead of passing bytes
-- through a queue also means a restart between upload and ingest loses no
-- work: the row is still pending with its source intact.
--
-- NULL/'' means "not stored here": a project-document mirror or a web page
-- (task 4.6) carries its content in the source itself, and the ingestion
-- pipeline refuses such a row rather than guessing where to read it.

ALTER TABLE kb_documents
	ADD COLUMN IF NOT EXISTS storage_key TEXT NOT NULL DEFAULT '';

COMMENT ON COLUMN kb_documents.storage_key IS
	'Object-store key of the uploaded source file; empty when the source is not an upload (see source_type).';
