-- 000108_meeting_invite_online_limit.sql
-- A shared guest link is bounded by the number of people who are in the room
-- at the same time, not by a lifetime budget of joins. A seat is taken by an
-- active participant row and released when that participant leaves, so the
-- same link can serve more people over its lifetime than its limit.

BEGIN;

-- used_count becomes a plain "how many times the link was used" statistic, so
-- it may legitimately exceed max_uses once people start coming and going.
ALTER TABLE meeting_invites DROP CONSTRAINT IF EXISTS ck_meeting_invites_uses;
ALTER TABLE meeting_invites
    ADD CONSTRAINT ck_meeting_invites_uses CHECK (used_count >= 0);

-- The join path counts active shared-link sessions on every reservation, so
-- the count must stay cheap even on a busy meeting.
CREATE INDEX IF NOT EXISTS idx_meeting_participants_invite_active
    ON meeting_participants (invite_id)
    WHERE invite_id IS NOT NULL AND guest_session_id IS NOT NULL AND left_at IS NULL;

COMMENT ON COLUMN meeting_invites.max_uses IS
    'Shared link: maximum number of simultaneous guest sessions.';
COMMENT ON COLUMN meeting_invites.used_count IS
    'Shared link: total number of joins over the link lifetime (statistic).';

COMMIT;
