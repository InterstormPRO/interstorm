-- 000107_meeting_shared_links.sql
-- Shared guest links: one URL that several people from the same company can
-- use, bounded by an explicit connection limit. A personal guest link stays
-- one-named-person; a shared link has no guest name and counts its uses.

BEGIN;

ALTER TABLE meeting_invites DROP CONSTRAINT IF EXISTS meeting_invites_kind_check;
ALTER TABLE meeting_invites
    ADD CONSTRAINT meeting_invites_kind_check
    CHECK (kind IN ('member', 'guest', 'guest_link'));

ALTER TABLE meeting_invites
    ADD COLUMN IF NOT EXISTS label      TEXT    NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS max_uses   INTEGER,
    ADD COLUMN IF NOT EXISTS used_count INTEGER NOT NULL DEFAULT 0;

-- A shared link has no named subject: it is identified by its token and its
-- connection budget, so guest_name stays NULL for it.
ALTER TABLE meeting_invites DROP CONSTRAINT IF EXISTS ck_meeting_invites_subject;
ALTER TABLE meeting_invites
    ADD CONSTRAINT ck_meeting_invites_subject CHECK (
        (kind = 'member' AND member_id IS NOT NULL AND guest_name IS NULL
            AND token_hash IS NULL AND max_uses IS NULL)
        OR
        (kind = 'guest' AND member_id IS NULL AND guest_name IS NOT NULL
            AND token_hash IS NOT NULL AND expires_at IS NOT NULL AND max_uses IS NULL)
        OR
        (kind = 'guest_link' AND member_id IS NULL AND guest_name IS NULL
            AND token_hash IS NOT NULL AND expires_at IS NOT NULL AND max_uses IS NOT NULL)
    );

ALTER TABLE meeting_invites DROP CONSTRAINT IF EXISTS ck_meeting_invites_uses;
ALTER TABLE meeting_invites
    ADD CONSTRAINT ck_meeting_invites_uses CHECK (
        used_count >= 0
        AND (max_uses IS NULL OR (max_uses BETWEEN 1 AND 500 AND used_count <= max_uses))
    );

-- Two people opening the same shared link are two participants, so the invite
-- uniqueness only applies to personal links. Shared sessions are keyed by their
-- own UUID, which is also what LiveKit sees in the participant identity.
ALTER TABLE meeting_participants
    ADD COLUMN IF NOT EXISTS guest_session_id UUID;

ALTER TABLE meeting_participants DROP CONSTRAINT IF EXISTS ck_meeting_participants_subject;
ALTER TABLE meeting_participants
    ADD CONSTRAINT ck_meeting_participants_subject CHECK (
        (account_id IS NOT NULL AND invite_id IS NULL AND guest_session_id IS NULL)
        OR (account_id IS NULL AND invite_id IS NOT NULL AND guest_session_id IS NULL)
        OR (account_id IS NULL AND invite_id IS NOT NULL AND guest_session_id IS NOT NULL)
    );

DROP INDEX IF EXISTS uq_meeting_participants_invite;
CREATE UNIQUE INDEX IF NOT EXISTS uq_meeting_participants_invite
    ON meeting_participants (meeting_id, invite_id)
    WHERE invite_id IS NOT NULL AND guest_session_id IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS uq_meeting_participants_guest_session
    ON meeting_participants (meeting_id, guest_session_id)
    WHERE guest_session_id IS NOT NULL;

COMMIT;
