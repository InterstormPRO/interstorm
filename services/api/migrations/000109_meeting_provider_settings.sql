-- 000109_meeting_provider_settings.sql
-- Admin-managed transcription (STT) and protocol (LLM) providers for video
-- meetings. Both blocks live in one singleton row: the superadmin configures
-- them on a single settings tab, and each block is saved on its own so saving
-- one never blanks the other. Environment variables stay as a fallback for
-- installations that configured meetings before this table existed.

BEGIN;

CREATE TABLE IF NOT EXISTS meeting_provider_settings (
    id                    BOOLEAN     PRIMARY KEY DEFAULT TRUE CHECK (id),
    stt_base_url          TEXT        NOT NULL DEFAULT '',
    stt_api_key_ciphertext TEXT,
    stt_model             TEXT        NOT NULL DEFAULT '',
    stt_language          TEXT        NOT NULL DEFAULT '',
    llm_base_url          TEXT        NOT NULL DEFAULT '',
    llm_api_key_ciphertext TEXT,
    llm_model             TEXT        NOT NULL DEFAULT '',
    updated_by            UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO meeting_provider_settings (id) VALUES (TRUE) ON CONFLICT (id) DO NOTHING;

COMMIT;
