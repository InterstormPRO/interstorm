-- 000120_drop_meeting_recording_consent.sql
-- Starting a recording no longer waits for every participant to opt in. The
-- room carries a live "recording in progress" badge instead, so the consent
-- column had nothing left to record.
--
-- recording_consent_at was read by exactly two gates, and both disappear with
-- this change: joining a meeting whose recording is already running, and
-- starting a recording. Dropping the column instead of leaving it NULL keeps
-- the participant read path honest, because nothing can then claim a consent
-- record that no writer produces.

BEGIN;

ALTER TABLE meeting_participants DROP COLUMN IF EXISTS recording_consent_at;

COMMIT;
