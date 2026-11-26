-- 000103_meetings.sql
-- Project video meetings, invitations, audio recording, transcription and
-- task protocol attachments. The bytes live in the shared files registry and
-- object store; meetings only own their lifecycle metadata.

BEGIN;

-- Composite keys let the database enforce that a source task and a protocol
-- attachment belong to the same project as their meeting.
CREATE UNIQUE INDEX IF NOT EXISTS uq_tasks_id_project ON tasks (id, project_id);

CREATE TABLE IF NOT EXISTS meetings (
    id                       UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id               UUID        NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    title                    TEXT        NOT NULL,
    description              TEXT        NOT NULL DEFAULT '',
    scheduled_at             TIMESTAMPTZ NOT NULL,
    duration_minutes         INTEGER     NOT NULL DEFAULT 60,
    source_task_id           UUID        REFERENCES tasks(id) ON DELETE SET NULL,
    created_by               UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    room_name                TEXT        NOT NULL UNIQUE,
    status                   TEXT        NOT NULL DEFAULT 'scheduled'
                                 CHECK (status IN ('scheduled', 'live', 'ended', 'cancelled')),
    recording_status         TEXT        NOT NULL DEFAULT 'idle'
                                 CHECK (recording_status IN ('idle', 'starting', 'recording', 'processing', 'ready', 'failed', 'expired')),
    transcription_status     TEXT        NOT NULL DEFAULT 'pending'
                                 CHECK (transcription_status IN ('pending', 'processing', 'ready', 'failed')),
    protocol_attachment_status TEXT      NOT NULL DEFAULT 'pending'
                                 CHECK (protocol_attachment_status IN ('pending', 'ready', 'failed', 'not_needed')),
    egress_id                TEXT,
    recording_file_id        UUID        REFERENCES files(id) ON DELETE SET NULL,
    protocol_file_id         UUID        REFERENCES files(id) ON DELETE SET NULL,
    transcript_text          TEXT,
    transcript_segments      JSONB,
    protocol_markdown        TEXT,
    actual_started_at        TIMESTAMPTZ,
    actual_ended_at          TIMESTAMPTZ,
    recording_started_by     UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    recording_started_at     TIMESTAMPTZ,
    recording_ended_at       TIMESTAMPTZ,
    processing_attempts      INTEGER     NOT NULL DEFAULT 0,
    processing_started_at    TIMESTAMPTZ,
    next_attempt_at          TIMESTAMPTZ,
    last_error               TEXT,
    created_at               TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at               TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at               TIMESTAMPTZ,
    CONSTRAINT uq_meetings_id_project UNIQUE (id, project_id),
    CONSTRAINT fk_meetings_source_task_project
        FOREIGN KEY (source_task_id, project_id) REFERENCES tasks (id, project_id) ON DELETE NO ACTION,
    CONSTRAINT ck_meetings_duration CHECK (duration_minutes BETWEEN 5 AND 480),
    CONSTRAINT ck_meetings_title CHECK (length(btrim(title)) BETWEEN 1 AND 200)
);

CREATE INDEX IF NOT EXISTS idx_meetings_project_scheduled
    ON meetings (project_id, scheduled_at DESC, id DESC) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_meetings_project_status
    ON meetings (project_id, status, scheduled_at) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_meetings_source_task
    ON meetings (source_task_id) WHERE source_task_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_meetings_processing
    ON meetings (next_attempt_at, id)
    WHERE deleted_at IS NULL AND recording_status = 'ready'
      AND transcription_status IN ('pending', 'failed');
CREATE INDEX IF NOT EXISTS idx_meetings_audio_retention
    ON meetings (recording_ended_at, id)
    WHERE recording_file_id IS NOT NULL AND recording_status = 'ready';

CREATE TABLE IF NOT EXISTS meeting_invites (
    id           UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    meeting_id   UUID        NOT NULL REFERENCES meetings(id) ON DELETE CASCADE,
    kind         TEXT        NOT NULL CHECK (kind IN ('member', 'guest')),
    member_id    UUID        REFERENCES project_members(id) ON DELETE CASCADE,
    guest_name   TEXT,
    guest_email  TEXT,
    token_hash   TEXT,
    status       TEXT        NOT NULL DEFAULT 'invited'
                         CHECK (status IN ('invited', 'accepted', 'declined', 'revoked')),
    expires_at   TIMESTAMPTZ,
    responded_at TIMESTAMPTZ,
    created_by   UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT ck_meeting_invites_subject CHECK (
        (kind = 'member' AND member_id IS NOT NULL AND guest_name IS NULL AND token_hash IS NULL)
        OR
        (kind = 'guest' AND member_id IS NULL AND guest_name IS NOT NULL AND token_hash IS NOT NULL AND expires_at IS NOT NULL)
    )
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_meeting_invites_active_member
    ON meeting_invites (meeting_id, member_id)
    WHERE kind = 'member' AND status <> 'revoked';
CREATE UNIQUE INDEX IF NOT EXISTS uq_meeting_invites_active_guest
    ON meeting_invites (meeting_id, (lower(guest_email)))
    WHERE kind = 'guest' AND status <> 'revoked' AND guest_email IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS uq_meeting_invites_token_hash
    ON meeting_invites (token_hash) WHERE token_hash IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_meeting_invites_meeting
    ON meeting_invites (meeting_id, created_at, id);
CREATE INDEX IF NOT EXISTS idx_meeting_invites_member
    ON meeting_invites (member_id, status) WHERE member_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS meeting_participants (
    id                   UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    meeting_id           UUID        NOT NULL REFERENCES meetings(id) ON DELETE CASCADE,
    account_id           UUID        REFERENCES accounts(id) ON DELETE CASCADE,
    invite_id            UUID        REFERENCES meeting_invites(id) ON DELETE CASCADE,
    display_name         TEXT        NOT NULL,
    role                 TEXT        NOT NULL DEFAULT 'participant'
                             CHECK (role IN ('host', 'participant', 'guest')),
    joined_at            TIMESTAMPTZ,
    left_at              TIMESTAMPTZ,
    recording_consent_at TIMESTAMPTZ,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT ck_meeting_participants_subject CHECK (
        (account_id IS NOT NULL AND invite_id IS NULL)
        OR (account_id IS NULL AND invite_id IS NOT NULL)
    )
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_meeting_participants_account
    ON meeting_participants (meeting_id, account_id) WHERE account_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS uq_meeting_participants_invite
    ON meeting_participants (meeting_id, invite_id) WHERE invite_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_meeting_participants_meeting
    ON meeting_participants (meeting_id, joined_at, id);

CREATE TABLE IF NOT EXISTS meeting_protocol_attachments (
    id              UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    meeting_id      UUID        NOT NULL,
    project_id      UUID        NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    task_id         UUID        NOT NULL,
    protocol_file_id UUID       NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    audio_file_id   UUID        REFERENCES files(id) ON DELETE SET NULL,
    comment_id      UUID        REFERENCES activities(id) ON DELETE SET NULL,
    attached_by     UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_meeting_protocol_task UNIQUE (meeting_id, task_id),
    CONSTRAINT fk_meeting_protocol_meeting_project
        FOREIGN KEY (meeting_id, project_id) REFERENCES meetings (id, project_id) ON DELETE CASCADE,
    CONSTRAINT fk_meeting_protocol_task_project
        FOREIGN KEY (task_id, project_id) REFERENCES tasks (id, project_id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_meeting_protocol_task
    ON meeting_protocol_attachments (task_id, created_at, id);
CREATE INDEX IF NOT EXISTS idx_meeting_protocol_meeting
    ON meeting_protocol_attachments (meeting_id, created_at, id);

-- LiveKit webhooks are at-least-once. Persisting the event id makes applying
-- room/egress transitions idempotent across retries and API replicas.
CREATE TABLE IF NOT EXISTS meeting_webhook_events (
    event_id     TEXT        PRIMARY KEY,
    event_type   TEXT        NOT NULL,
    received_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Meeting invitations use the existing in-app notification inbox. External
-- guests deliberately receive no notification row because they have no account.
ALTER TABLE notifications
    ADD COLUMN IF NOT EXISTS meeting_id UUID REFERENCES meetings(id) ON DELETE CASCADE;
ALTER TABLE notifications DROP CONSTRAINT IF EXISTS notifications_type_check;
ALTER TABLE notifications
    ADD CONSTRAINT notifications_type_check
    CHECK (type = ANY (ARRAY['assigned'::text, 'mentioned'::text, 'question'::text, 'automation'::text, 'meeting_invite'::text]));
CREATE INDEX IF NOT EXISTS idx_notifications_meeting_id
    ON notifications (meeting_id) WHERE meeting_id IS NOT NULL;

-- Existing project roles are instantiated from policies and are not re-seeded.
-- Add meeting management to the built-in writer roles without touching custom
-- roles. Admin/* already has full access; the explicit statement also covers
-- older migrated policies that do not use a wildcard.
UPDATE roles
SET policy = jsonb_set(
        policy,
        '{statements}',
        COALESCE(policy->'statements', '[]'::jsonb) || jsonb_build_array(jsonb_build_object(
            'sid', 'ManageMeetings',
            'effect', 'Allow',
            'actions', jsonb_build_array('meetings:write'),
            'resources', CASE WHEN project_id IS NULL
                             THEN jsonb_build_array('project/*')
                             ELSE jsonb_build_array('project/' || project_id, 'project/' || project_id || '/*')
                        END
        ))
    ),
    updated_at = NOW()
WHERE name IN ('Admin', 'Editor', 'Owner', 'Manager', 'PROJECT_OWNER', 'PROJECT_MANAGER')
  AND NOT policy @> jsonb_build_object('statements', jsonb_build_array(jsonb_build_object(
      'actions', jsonb_build_array('meetings:write')
  )));

COMMIT;
