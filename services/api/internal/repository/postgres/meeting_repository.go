package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	meetingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/meeting"
)

type meetingRecord struct {
	ID                       string     `db:"id"`
	ProjectID                string     `db:"project_id"`
	Title                    string     `db:"title"`
	Description              string     `db:"description"`
	ScheduledAt              time.Time  `db:"scheduled_at"`
	DurationMinutes          int        `db:"duration_minutes"`
	SourceTaskID             *string    `db:"source_task_id"`
	CreatedBy                *string    `db:"created_by"`
	RoomName                 string     `db:"room_name"`
	Status                   string     `db:"status"`
	RecordingStatus          string     `db:"recording_status"`
	TranscriptionStatus      string     `db:"transcription_status"`
	ProtocolAttachmentStatus string     `db:"protocol_attachment_status"`
	EgressID                 *string    `db:"egress_id"`
	RecordingFileID          *string    `db:"recording_file_id"`
	ProtocolFileID           *string    `db:"protocol_file_id"`
	TranscriptText           *string    `db:"transcript_text"`
	TranscriptSegments       []byte     `db:"transcript_segments"`
	ProtocolMarkdown         *string    `db:"protocol_markdown"`
	ProtocolTemplateID       *string    `db:"protocol_template_id"`
	ProtocolGenerationStatus string     `db:"protocol_generation_status"`
	ProtocolGenerationNotice string     `db:"protocol_generation_notice"`
	ProtocolGenerationTries  int        `db:"protocol_generation_attempts"`
	ProtocolRequestedBy      *string    `db:"protocol_requested_by"`
	ActualStartedAt          *time.Time `db:"actual_started_at"`
	ActualEndedAt            *time.Time `db:"actual_ended_at"`
	RecordingStartedBy       *string    `db:"recording_started_by"`
	RecordingStartedAt       *time.Time `db:"recording_started_at"`
	RecordingEndedAt         *time.Time `db:"recording_ended_at"`
	ProcessingAttempts       int        `db:"processing_attempts"`
	ProcessingStartedAt      *time.Time `db:"processing_started_at"`
	NextAttemptAt            *time.Time `db:"next_attempt_at"`
	LastError                *string    `db:"last_error"`
	CreatedAt                time.Time  `db:"created_at"`
	UpdatedAt                time.Time  `db:"updated_at"`
	DeletedAt                *time.Time `db:"deleted_at"`
}

type meetingInviteRecord struct {
	ID          string     `db:"id"`
	MeetingID   string     `db:"meeting_id"`
	Kind        string     `db:"kind"`
	MemberID    *string    `db:"member_id"`
	GuestName   *string    `db:"guest_name"`
	GuestEmail  *string    `db:"guest_email"`
	TokenHash   *string    `db:"token_hash"`
	Status      string     `db:"status"`
	ExpiresAt   *time.Time `db:"expires_at"`
	RespondedAt *time.Time `db:"responded_at"`
	CreatedBy   *string    `db:"created_by"`
	CreatedAt   time.Time  `db:"created_at"`
	Label       string     `db:"label"`
	MaxUses     *int       `db:"max_uses"`
	UsedCount   int        `db:"used_count"`
}

type meetingParticipantRecord struct {
	ID             string     `db:"id"`
	MeetingID      string     `db:"meeting_id"`
	AccountID      *string    `db:"account_id"`
	InviteID       *string    `db:"invite_id"`
	GuestSessionID *string    `db:"guest_session_id"`
	DisplayName    string     `db:"display_name"`
	Role           string     `db:"role"`
	JoinedAt       *time.Time `db:"joined_at"`
	LeftAt         *time.Time `db:"left_at"`
	CreatedAt      time.Time  `db:"created_at"`
	UpdatedAt      time.Time  `db:"updated_at"`
}

type protocolAttachmentRecord struct {
	ID             string    `db:"id"`
	MeetingID      string    `db:"meeting_id"`
	ProjectID      string    `db:"project_id"`
	TaskID         string    `db:"task_id"`
	ProtocolFileID string    `db:"protocol_file_id"`
	AudioFileID    *string   `db:"audio_file_id"`
	CommentID      *string   `db:"comment_id"`
	AttachedBy     *string   `db:"attached_by"`
	CreatedAt      time.Time `db:"created_at"`
	UpdatedAt      time.Time `db:"updated_at"`
	Created        bool      `db:"created"`
}

// MeetingRepository is the sqlx implementation of meetingdom.Repository.
type MeetingRepository struct{ db *sqlx.DB }

func NewMeetingRepository(db *sqlx.DB) *MeetingRepository { return &MeetingRepository{db: db} }

const meetingColumns = `id, project_id, title, description, scheduled_at, duration_minutes,
source_task_id, created_by, room_name, status, recording_status, transcription_status,
protocol_attachment_status, egress_id, recording_file_id, protocol_file_id, transcript_text,
transcript_segments, protocol_markdown, protocol_template_id, protocol_generation_status,
protocol_generation_notice, protocol_generation_attempts, protocol_requested_by,
actual_started_at, actual_ended_at, recording_started_by, recording_started_at,
recording_ended_at, processing_attempts, processing_started_at, next_attempt_at, last_error,
created_at, updated_at, deleted_at`

func (r *MeetingRepository) Create(ctx context.Context, m *meetingdom.Meeting) error {
	segments, err := meetingdom.MarshalSegments(m.TranscriptSegments)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `INSERT INTO meetings (`+meetingColumns+`)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30,$31,$32,$33,$34,$35,$36)`,
		m.ID.String(), m.ProjectID.String(), m.Title, m.Description, m.ScheduledAt, m.DurationMinutes,
		uuidPtrToStringPtr(m.SourceTaskID), uuidPtrToStringPtr(m.CreatedBy), m.RoomName,
		string(m.Status), string(m.RecordingStatus), string(m.TranscriptionStatus), string(m.ProtocolAttachmentStatus),
		m.EgressID, uuidPtrToStringPtr(m.RecordingFileID), uuidPtrToStringPtr(m.ProtocolFileID), m.TranscriptText,
		segments, m.ProtocolMarkdown, uuidPtrToStringPtr(m.ProtocolTemplateID), string(m.ProtocolGenerationStatus),
		m.ProtocolGenerationNotice, m.ProtocolGenerationAttempts, uuidPtrToStringPtr(m.ProtocolRequestedBy),
		m.ActualStartedAt, m.ActualEndedAt, uuidPtrToStringPtr(m.RecordingStartedBy),
		m.RecordingStartedAt, m.RecordingEndedAt, m.ProcessingAttempts, m.ProcessingStartedAt, m.NextAttemptAt,
		m.LastError, m.CreatedAt, m.UpdatedAt, m.DeletedAt)
	if err != nil {
		return fmt.Errorf("meeting repo: create: %w", err)
	}
	return nil
}

func (r *MeetingRepository) Update(ctx context.Context, m *meetingdom.Meeting) error {
	segments, err := meetingdom.MarshalSegments(m.TranscriptSegments)
	if err != nil {
		return err
	}
	m.UpdatedAt = time.Now()
	result, err := r.db.ExecContext(ctx, `UPDATE meetings SET title=$2, description=$3, scheduled_at=$4,
		duration_minutes=$5, source_task_id=$6, status=$7, recording_status=$8, transcription_status=$9,
		protocol_attachment_status=$10, egress_id=$11, recording_file_id=$12, protocol_file_id=$13,
		transcript_text=$14, transcript_segments=$15, protocol_markdown=$16, protocol_template_id=$17,
		protocol_generation_status=$18, protocol_generation_notice=$19, protocol_generation_attempts=$20,
		protocol_requested_by=$21, actual_started_at=$22, actual_ended_at=$23, recording_started_by=$24,
		recording_started_at=$25, recording_ended_at=$26, processing_attempts=$27, processing_started_at=$28,
		next_attempt_at=$29, last_error=$30, updated_at=$31, deleted_at=$32 WHERE id=$1 AND project_id=$33 AND deleted_at IS NULL`,
		m.ID.String(), m.Title, m.Description, m.ScheduledAt, m.DurationMinutes,
		uuidPtrToStringPtr(m.SourceTaskID), string(m.Status), string(m.RecordingStatus),
		string(m.TranscriptionStatus), string(m.ProtocolAttachmentStatus), m.EgressID,
		uuidPtrToStringPtr(m.RecordingFileID), uuidPtrToStringPtr(m.ProtocolFileID), m.TranscriptText,
		segments, m.ProtocolMarkdown, uuidPtrToStringPtr(m.ProtocolTemplateID), string(m.ProtocolGenerationStatus),
		m.ProtocolGenerationNotice, m.ProtocolGenerationAttempts, uuidPtrToStringPtr(m.ProtocolRequestedBy),
		m.ActualStartedAt, m.ActualEndedAt, uuidPtrToStringPtr(m.RecordingStartedBy),
		m.RecordingStartedAt, m.RecordingEndedAt, m.ProcessingAttempts, m.ProcessingStartedAt,
		m.NextAttemptAt, m.LastError, m.UpdatedAt, m.DeletedAt, m.ProjectID.String())
	if err != nil {
		return fmt.Errorf("meeting repo: update: %w", err)
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return meetingdom.ErrMeetingNotFound
	}
	return nil
}

func (r *MeetingRepository) FindByID(ctx context.Context, projectID, id uuid.UUID) (*meetingdom.Meeting, error) {
	var rec meetingRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+meetingColumns+` FROM meetings WHERE id=$1 AND project_id=$2 AND deleted_at IS NULL`, id.String(), projectID.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, meetingdom.ErrMeetingNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("meeting repo: find: %w", err)
	}
	return meetingFromRecord(&rec)
}

func (r *MeetingRepository) FindByIDUnscoped(ctx context.Context, id uuid.UUID) (*meetingdom.Meeting, error) {
	var rec meetingRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+meetingColumns+` FROM meetings WHERE id=$1 AND deleted_at IS NULL`, id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, meetingdom.ErrMeetingNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("meeting repo: find unscoped: %w", err)
	}
	return meetingFromRecord(&rec)
}

func (r *MeetingRepository) List(ctx context.Context, projectID uuid.UUID, filter string, sourceTaskID *uuid.UUID, limit int, cursor *time.Time, cursorID *uuid.UUID) ([]*meetingdom.Meeting, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	where := `project_id=$1 AND deleted_at IS NULL`
	args := []any{projectID.String()}
	if sourceTaskID != nil {
		args = append(args, sourceTaskID.String())
		where += fmt.Sprintf(` AND source_task_id=$%d`, len(args))
	}
	switch filter {
	case "upcoming":
		where += ` AND status='scheduled' AND scheduled_at > NOW()`
	case "live":
		where += ` AND status='live'`
	case "past":
		where += ` AND (status='ended' OR (status='scheduled' AND scheduled_at <= NOW()))`
	case "cancelled":
		where += ` AND status='cancelled'`
	case "", "all":
	default:
		return nil, meetingdom.ErrInvalidMeeting
	}
	if cursor != nil && cursorID != nil {
		args = append(args, *cursor, cursorID.String())
		where += fmt.Sprintf(` AND (scheduled_at, id) < ($%d, $%d::uuid)`, len(args)-1, len(args))
	}
	args = append(args, limit+1)
	var records []meetingRecord
	if err := r.db.SelectContext(ctx, &records, `SELECT `+meetingColumns+` FROM meetings WHERE `+where+
		` ORDER BY scheduled_at DESC, id DESC LIMIT $`+fmt.Sprint(len(args)), args...); err != nil {
		return nil, fmt.Errorf("meeting repo: list: %w", err)
	}
	out := make([]*meetingdom.Meeting, 0, len(records))
	for i := range records {
		m, err := meetingFromRecord(&records[i])
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

// ListForAccount returns one account's meetings across every project inside
// [from, to), oldest first. A meeting is "mine" when I created it, when I hold
// an active member invite, or when I have a participant row: Service.Create
// records only created_by, so the first clause is what makes a fresh meeting
// show up on its organizer's calendar.
//
// deleted_at IS NULL is not redundant with the status filter — SoftDelete writes
// status='cancelled' together with deleted_at, and cancelled rows are excluded
// anyway, but keeping the predicate explicit means a future status change cannot
// silently leak deleted meetings into the feed.
func (r *MeetingRepository) ListForAccount(ctx context.Context, accountID uuid.UUID, from, to time.Time, limit int, cursor *time.Time, cursorID *uuid.UUID) ([]*meetingdom.Meeting, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	args := []any{accountID.String(), from, to}
	where := `deleted_at IS NULL AND status IN ('scheduled','live','ended')
		AND scheduled_at >= $2 AND scheduled_at < $3
		AND (created_by = $1
			OR EXISTS (SELECT 1 FROM meeting_invites mi JOIN project_members pm ON pm.id = mi.member_id
				WHERE mi.meeting_id = meetings.id AND mi.kind = 'member' AND mi.status <> 'revoked'
					AND pm.deleted_at IS NULL AND pm.account_id = $1)
			OR EXISTS (SELECT 1 FROM meeting_participants mp
				WHERE mp.meeting_id = meetings.id AND mp.account_id = $1))`
	if cursor != nil && cursorID != nil {
		args = append(args, *cursor, cursorID.String())
		where += fmt.Sprintf(` AND (scheduled_at, id) > ($%d, $%d::uuid)`, len(args)-1, len(args))
	}
	args = append(args, limit+1)
	var records []meetingRecord
	// ASC order (unlike List's DESC) so the calendar can walk a window forward
	// from `from`; the keyset stays on (scheduled_at, id) either way.
	if err := r.db.SelectContext(ctx, &records, `SELECT `+meetingColumns+` FROM meetings WHERE `+where+
		` ORDER BY scheduled_at ASC, id ASC LIMIT $`+fmt.Sprint(len(args)), args...); err != nil {
		return nil, fmt.Errorf("meeting repo: list for account: %w", err)
	}
	out := make([]*meetingdom.Meeting, 0, len(records))
	for i := range records {
		m, err := meetingFromRecord(&records[i])
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

func (r *MeetingRepository) SoftDelete(ctx context.Context, projectID, id uuid.UUID) error {
	result, err := r.db.ExecContext(ctx, `UPDATE meetings SET deleted_at=NOW(), updated_at=NOW(), status='cancelled',
			egress_id=NULL, recording_file_id=NULL, protocol_file_id=NULL, transcript_text=NULL,
			transcript_segments=NULL, protocol_markdown=NULL, next_attempt_at=NULL
			WHERE id=$1 AND project_id=$2 AND deleted_at IS NULL`, id.String(), projectID.String())
	if err != nil {
		return fmt.Errorf("meeting repo: delete: %w", err)
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return meetingdom.ErrMeetingNotFound
	}
	return nil
}

func (r *MeetingRepository) CreateInvite(ctx context.Context, invite *meetingdom.MeetingInvite) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO meeting_invites
		(id, meeting_id, kind, member_id, guest_name, guest_email, token_hash, status, expires_at, responded_at, created_by, created_at, label, max_uses, used_count)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`, invite.ID.String(), invite.MeetingID.String(),
		string(invite.Kind), uuidPtrToStringPtr(invite.MemberID), invite.GuestName, invite.GuestEmail,
		invite.TokenHash, string(invite.Status), invite.ExpiresAt, invite.RespondedAt,
		uuidPtrToStringPtr(invite.CreatedBy), invite.CreatedAt, invite.Label, invite.MaxUses, invite.UsedCount)
	if err != nil {
		return fmt.Errorf("meeting repo: create invite: %w", err)
	}
	return nil
}

const inviteColumns = `id, meeting_id, kind, member_id, guest_name, guest_email, token_hash, status, expires_at, responded_at, created_by, created_at, label, max_uses, used_count`

func (r *MeetingRepository) ListInvites(ctx context.Context, meetingID uuid.UUID) ([]*meetingdom.MeetingInvite, error) {
	var rows []meetingInviteRecord
	if err := r.db.SelectContext(ctx, &rows, `SELECT `+inviteColumns+` FROM meeting_invites WHERE meeting_id=$1 ORDER BY created_at, id`, meetingID.String()); err != nil {
		return nil, fmt.Errorf("meeting repo: list invites: %w", err)
	}
	out := make([]*meetingdom.MeetingInvite, 0, len(rows))
	for i := range rows {
		out = append(out, inviteFromRecord(&rows[i]))
	}
	return out, nil
}

func (r *MeetingRepository) FindInviteByID(ctx context.Context, meetingID, inviteID uuid.UUID) (*meetingdom.MeetingInvite, error) {
	var row meetingInviteRecord
	err := r.db.GetContext(ctx, &row, `SELECT `+inviteColumns+` FROM meeting_invites WHERE meeting_id=$1 AND id=$2`, meetingID.String(), inviteID.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, meetingdom.ErrInviteNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("meeting repo: find invite: %w", err)
	}
	return inviteFromRecord(&row), nil
}

func (r *MeetingRepository) FindGuestInviteByTokenHash(ctx context.Context, tokenHash string) (*meetingdom.MeetingInvite, error) {
	var row meetingInviteRecord
	err := r.db.GetContext(ctx, &row, `SELECT `+inviteColumns+` FROM meeting_invites WHERE token_hash=$1 AND kind IN ('guest', 'guest_link')`, tokenHash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, meetingdom.ErrInviteInvalid
	}
	if err != nil {
		return nil, fmt.Errorf("meeting repo: find guest invite: %w", err)
	}
	return inviteFromRecord(&row), nil
}

func (r *MeetingRepository) UpdateInvite(ctx context.Context, invite *meetingdom.MeetingInvite) error {
	result, err := r.db.ExecContext(ctx, `UPDATE meeting_invites SET status=$2, responded_at=$3 WHERE id=$1`,
		invite.ID.String(), string(invite.Status), invite.RespondedAt)
	if err != nil {
		return fmt.Errorf("meeting repo: update invite: %w", err)
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return meetingdom.ErrInviteNotFound
	}
	return nil
}

// ReserveInviteSeat takes one simultaneous-connection seat on a shared link.
//
// The invite row is locked FOR UPDATE, the active sessions on the link are
// counted, and the participant row is inserted inside the same transaction:
// holding the row lock across the insert is what makes two simultaneous joins
// unable to both take the last seat. used_count is incremented as a lifetime
// statistic only — it never gates the join.
func (r *MeetingRepository) ReserveInviteSeat(ctx context.Context, inviteID uuid.UUID, p *meetingdom.MeetingParticipant) (*meetingdom.MeetingParticipant, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var invite meetingInviteRecord
	err = tx.GetContext(ctx, &invite, `SELECT `+inviteColumns+` FROM meeting_invites
		WHERE id=$1 AND kind='guest_link' AND status='invited'
		  AND (expires_at IS NULL OR expires_at > NOW())
		FOR UPDATE`, inviteID.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, meetingdom.ErrInviteExhausted
	}
	if err != nil {
		return nil, fmt.Errorf("meeting repo: lock invite: %w", err)
	}
	if invite.MaxUses != nil {
		var active int
		if err := tx.GetContext(ctx, &active, `SELECT COUNT(*) FROM meeting_participants
			WHERE invite_id=$1 AND guest_session_id IS NOT NULL AND left_at IS NULL`, inviteID.String()); err != nil {
			return nil, fmt.Errorf("meeting repo: count active invite participants: %w", err)
		}
		if active >= *invite.MaxUses {
			return nil, meetingdom.ErrInviteExhausted
		}
	}

	if p.CreatedAt.IsZero() {
		p.CreatedAt = time.Now()
	}
	p.UpdatedAt = p.CreatedAt
	var row meetingParticipantRecord
	if err := tx.GetContext(ctx, &row, `INSERT INTO meeting_participants
		(id, meeting_id, account_id, invite_id, guest_session_id, display_name, role, joined_at, left_at, created_at, updated_at)
		VALUES ($1,$2,NULL,$3,$4,$5,$6,$7,NULL,$8,$8)
		RETURNING `+participantColumns, p.ID.String(), p.MeetingID.String(), inviteID.String(), uuidPtrToStringPtr(p.GuestSessionID),
		p.DisplayName, string(p.Role), p.JoinedAt, p.CreatedAt); err != nil {
		return nil, fmt.Errorf("meeting repo: reserve invite seat: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE meeting_invites SET used_count = used_count + 1 WHERE id=$1`, inviteID.String()); err != nil {
		return nil, fmt.Errorf("meeting repo: count invite use: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return participantFromRecord(&row), nil
}

// CancelSeatReservation undoes ReserveInviteSeat when the join itself failed
// after the seat was taken (LiveKit unreachable, token refused).
func (r *MeetingRepository) CancelSeatReservation(ctx context.Context, inviteID, participantID uuid.UUID) error {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM meeting_participants WHERE id=$1 AND invite_id=$2`, participantID.String(), inviteID.String()); err != nil {
		return fmt.Errorf("meeting repo: cancel seat reservation: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE meeting_invites SET used_count = GREATEST(used_count - 1, 0) WHERE id=$1 AND kind='guest_link'`, inviteID.String()); err != nil {
		return fmt.Errorf("meeting repo: cancel invite use: %w", err)
	}
	return tx.Commit()
}

func (r *MeetingRepository) CountActiveInviteParticipants(ctx context.Context, inviteID uuid.UUID) (int, error) {
	var active int
	err := r.db.GetContext(ctx, &active, `SELECT COUNT(*) FROM meeting_participants
		WHERE invite_id=$1 AND guest_session_id IS NOT NULL AND left_at IS NULL`, inviteID.String())
	if err != nil {
		return 0, fmt.Errorf("meeting repo: count active invite participants: %w", err)
	}
	return active, nil
}

const participantColumns = `id, meeting_id, account_id, invite_id, guest_session_id, display_name, role, joined_at, left_at, created_at, updated_at`

func (r *MeetingRepository) UpsertParticipant(ctx context.Context, p *meetingdom.MeetingParticipant) (*meetingdom.MeetingParticipant, error) {
	var row meetingParticipantRecord
	var err error
	if p.AccountID != nil {
		err = r.db.GetContext(ctx, &row, `INSERT INTO meeting_participants
			(id, meeting_id, account_id, invite_id, guest_session_id, display_name, role, joined_at, left_at, created_at, updated_at)
			VALUES ($1,$2,$3,NULL,NULL,$4,$5,$6,NULL,$7,$7)
			ON CONFLICT (meeting_id, account_id) WHERE account_id IS NOT NULL DO UPDATE SET
			display_name=EXCLUDED.display_name, joined_at=COALESCE(meeting_participants.joined_at, EXCLUDED.joined_at),
			left_at=NULL, updated_at=NOW()
			RETURNING `+participantColumns, p.ID.String(), p.MeetingID.String(), p.AccountID.String(),
			p.DisplayName, string(p.Role), p.JoinedAt, p.CreatedAt)
	} else if p.InviteID != nil && p.GuestSessionID != nil {
		err = r.db.GetContext(ctx, &row, `INSERT INTO meeting_participants
			(id, meeting_id, account_id, invite_id, guest_session_id, display_name, role, joined_at, left_at, created_at, updated_at)
			VALUES ($1,$2,NULL,$3,$4,$5,$6,$7,NULL,$8,$8)
			ON CONFLICT (meeting_id, guest_session_id) WHERE guest_session_id IS NOT NULL DO UPDATE SET
			display_name=EXCLUDED.display_name, joined_at=COALESCE(meeting_participants.joined_at, EXCLUDED.joined_at),
			left_at=NULL, updated_at=NOW()
			RETURNING `+participantColumns, p.ID.String(), p.MeetingID.String(), p.InviteID.String(), p.GuestSessionID.String(),
			p.DisplayName, string(p.Role), p.JoinedAt, p.CreatedAt)
	} else if p.InviteID != nil {
		err = r.db.GetContext(ctx, &row, `INSERT INTO meeting_participants
			(id, meeting_id, account_id, invite_id, guest_session_id, display_name, role, joined_at, left_at, created_at, updated_at)
			VALUES ($1,$2,NULL,$3,NULL,$4,$5,$6,NULL,$7,$7)
			ON CONFLICT (meeting_id, invite_id) WHERE invite_id IS NOT NULL AND guest_session_id IS NULL DO UPDATE SET
			display_name=EXCLUDED.display_name, joined_at=COALESCE(meeting_participants.joined_at, EXCLUDED.joined_at),
			left_at=NULL, updated_at=NOW()
			RETURNING `+participantColumns, p.ID.String(), p.MeetingID.String(), p.InviteID.String(),
			p.DisplayName, string(p.Role), p.JoinedAt, p.CreatedAt)
	} else {
		return nil, meetingdom.ErrInvalidMeeting
	}
	if err != nil {
		return nil, fmt.Errorf("meeting repo: upsert participant: %w", err)
	}
	return participantFromRecord(&row), nil
}

func (r *MeetingRepository) FindParticipant(ctx context.Context, meetingID uuid.UUID, accountID, inviteID *uuid.UUID) (*meetingdom.MeetingParticipant, error) {
	var row meetingParticipantRecord
	var err error
	if accountID != nil {
		err = r.db.GetContext(ctx, &row, `SELECT `+participantColumns+` FROM meeting_participants WHERE meeting_id=$1 AND account_id=$2`, meetingID.String(), accountID.String())
	} else if inviteID != nil {
		err = r.db.GetContext(ctx, &row, `SELECT `+participantColumns+` FROM meeting_participants WHERE meeting_id=$1 AND invite_id=$2`, meetingID.String(), inviteID.String())
	} else {
		return nil, meetingdom.ErrInvalidMeeting
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, meetingdom.ErrMeetingNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("meeting repo: find participant: %w", err)
	}
	return participantFromRecord(&row), nil
}

func (r *MeetingRepository) ListParticipants(ctx context.Context, meetingID uuid.UUID) ([]*meetingdom.MeetingParticipant, error) {
	var rows []meetingParticipantRecord
	if err := r.db.SelectContext(ctx, &rows, `SELECT `+participantColumns+` FROM meeting_participants WHERE meeting_id=$1 ORDER BY created_at, id`, meetingID.String()); err != nil {
		return nil, fmt.Errorf("meeting repo: list participants: %w", err)
	}
	out := make([]*meetingdom.MeetingParticipant, 0, len(rows))
	for i := range rows {
		out = append(out, participantFromRecord(&rows[i]))
	}
	return out, nil
}

func (r *MeetingRepository) SetParticipantLeft(ctx context.Context, participantID uuid.UUID, at time.Time) error {
	_, err := r.db.ExecContext(ctx, `UPDATE meeting_participants SET left_at=$2, updated_at=NOW() WHERE id=$1`, participantID.String(), at)
	return err
}

func (r *MeetingRepository) ClaimProcessing(ctx context.Context) (*meetingdom.Meeting, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var row meetingRecord
	err = tx.GetContext(ctx, &row, `SELECT `+meetingColumns+` FROM meetings
		WHERE deleted_at IS NULL AND recording_status='ready' AND transcription_status IN ('pending','failed')
		AND next_attempt_at <= NOW() ORDER BY next_attempt_at, id
		FOR UPDATE SKIP LOCKED LIMIT 1`)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("meeting repo: claim processing: %w", err)
	}
	_, err = tx.ExecContext(ctx, `UPDATE meetings SET transcription_status='processing', processing_attempts=processing_attempts+1,
		processing_started_at=NOW(), next_attempt_at=NULL, last_error=NULL, updated_at=NOW() WHERE id=$1`, row.ID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	m, err := meetingFromRecord(&row)
	if err != nil {
		return nil, err
	}
	m.TranscriptionStatus = meetingdom.TranscriptionProcessing
	m.ProcessingAttempts++
	m.ProcessingStartedAt = ptrTime(time.Now())
	return m, nil
}

func (r *MeetingRepository) ClaimProtocolAttachmentRetry(ctx context.Context) (*meetingdom.Meeting, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var row meetingRecord
	err = tx.GetContext(ctx, &row, `SELECT `+meetingColumns+` FROM meetings
		WHERE deleted_at IS NULL AND source_task_id IS NOT NULL AND transcription_status='ready'
		AND protocol_markdown IS NOT NULL
		AND protocol_attachment_status='failed' AND (next_attempt_at IS NULL OR next_attempt_at <= NOW())
		FOR UPDATE SKIP LOCKED LIMIT 1`)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("meeting repo: claim protocol attachment retry: %w", err)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE meetings SET protocol_attachment_status='pending', processing_started_at=NOW(), next_attempt_at=NULL, updated_at=NOW() WHERE id=$1`, row.ID); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	m, err := meetingFromRecord(&row)
	if err != nil {
		return nil, err
	}
	m.ProtocolAttachmentStatus = meetingdom.AttachmentPending
	return m, nil
}

func (r *MeetingRepository) ReclaimStaleProcessing(ctx context.Context, staleBefore time.Time) (int64, error) {
	result, err := r.db.ExecContext(ctx, `UPDATE meetings SET transcription_status='failed', processing_started_at=NULL,
		next_attempt_at=CASE processing_attempts
			WHEN 1 THEN NOW() + INTERVAL '5 minutes'
			WHEN 2 THEN NOW() + INTERVAL '15 minutes'
			ELSE NULL END,
		last_error='processing worker stalled', updated_at=NOW()
		WHERE transcription_status='processing' AND processing_started_at < $1`, staleBefore)
	if err != nil {
		return 0, err
	}
	n, _ := result.RowsAffected()
	return n, nil
}

func (r *MeetingRepository) CompleteProcessing(ctx context.Context, meetingID uuid.UUID, transcript string, segments []meetingdom.TranscriptSegment, protocol string) error {
	data, err := meetingdom.MarshalSegments(segments)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `UPDATE meetings SET transcript_text=$2, transcript_segments=$3,
		protocol_markdown=NULLIF($4, ''),
		transcription_status='ready', processing_started_at=NULL, next_attempt_at=NULL, last_error=NULL, updated_at=NOW() WHERE id=$1`,
		meetingID.String(), transcript, data, protocol)
	return err
}

func (r *MeetingRepository) FailProcessing(ctx context.Context, meetingID uuid.UUID, attempts int, nextAttempt time.Time, reason string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE meetings SET transcription_status='failed', processing_started_at=NULL,
		next_attempt_at=CASE WHEN $2 < 3 THEN $3::timestamptz ELSE NULL END, last_error=$4, updated_at=NOW() WHERE id=$1`, meetingID.String(), attempts, nextAttempt, reason)
	return err
}

func (r *MeetingRepository) RetryProcessing(ctx context.Context, meetingID uuid.UUID) error {
	result, err := r.db.ExecContext(ctx, `UPDATE meetings SET transcription_status='pending', processing_attempts=0,
		processing_started_at=NULL, next_attempt_at=NOW(), last_error=NULL, updated_at=NOW()
		WHERE id=$1 AND deleted_at IS NULL AND recording_status='ready' AND transcription_status='failed'`, meetingID.String())
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return meetingdom.ErrProtocolNotReady
	}
	return nil
}

func (r *MeetingRepository) SetRecordingFile(ctx context.Context, meetingID, fileID uuid.UUID, endedAt time.Time) error {
	_, err := r.db.ExecContext(ctx, `UPDATE meetings SET recording_file_id=$2, recording_status='ready', recording_ended_at=COALESCE(recording_ended_at,$3),
		transcription_status='pending', next_attempt_at=NOW(), updated_at=NOW() WHERE id=$1`, meetingID.String(), fileID.String(), endedAt)
	return err
}

func (r *MeetingRepository) ClaimExpiredAudio(ctx context.Context, before time.Time, limit int) ([]*meetingdom.Meeting, error) {
	if limit <= 0 {
		limit = 100
	}
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var rows []meetingRecord
	if err := tx.SelectContext(ctx, &rows, `SELECT `+meetingColumns+` FROM meetings WHERE recording_file_id IS NOT NULL
		AND recording_status='ready' AND recording_ended_at <= $1 ORDER BY recording_ended_at, id LIMIT $2
		FOR UPDATE SKIP LOCKED`, before, limit); err != nil {
		return nil, err
	}
	for i := range rows {
		if _, err := tx.ExecContext(ctx, `UPDATE meetings SET recording_status='processing', updated_at=NOW() WHERE id=$1`, rows[i].ID); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	out := make([]*meetingdom.Meeting, 0, len(rows))
	for i := range rows {
		m, err := meetingFromRecord(&rows[i])
		if err != nil {
			return nil, err
		}
		m.RecordingStatus = meetingdom.RecordingProcessing
		out = append(out, m)
	}
	return out, nil
}

func (r *MeetingRepository) ReleaseAudioRetention(ctx context.Context, meetingID uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `UPDATE meetings SET recording_status='ready', updated_at=NOW()
		WHERE id=$1 AND recording_status='processing' AND recording_file_id IS NOT NULL`, meetingID.String())
	return err
}

func (r *MeetingRepository) ReclaimStaleAudioRetention(ctx context.Context, staleBefore time.Time) (int64, error) {
	result, err := r.db.ExecContext(ctx, `UPDATE meetings SET recording_status='ready', updated_at=NOW()
		WHERE recording_status='processing' AND recording_file_id IS NOT NULL AND updated_at < $1`, staleBefore)
	if err != nil {
		return 0, err
	}
	n, _ := result.RowsAffected()
	return n, nil
}

func (r *MeetingRepository) MarkAudioExpired(ctx context.Context, meetingID uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `UPDATE meetings SET recording_status='expired', recording_file_id=NULL, updated_at=NOW() WHERE id=$1`, meetingID.String())
	return err
}

const attachmentColumns = `id, meeting_id, project_id, task_id, protocol_file_id, audio_file_id, comment_id, attached_by, created_at, updated_at`

func (r *MeetingRepository) CreateProtocolAttachment(ctx context.Context, a *meetingdom.ProtocolAttachment) (*meetingdom.ProtocolAttachment, bool, error) {
	var row protocolAttachmentRecord
	err := r.db.GetContext(ctx, &row, `INSERT INTO meeting_protocol_attachments (`+attachmentColumns+`)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$9)
		ON CONFLICT (meeting_id, task_id) DO UPDATE SET audio_file_id=COALESCE(EXCLUDED.audio_file_id, meeting_protocol_attachments.audio_file_id),
		comment_id=COALESCE(EXCLUDED.comment_id, meeting_protocol_attachments.comment_id), updated_at=NOW()
		RETURNING `+attachmentColumns+`, (xmax = 0) AS created`,
		a.ID.String(), a.MeetingID.String(), a.ProjectID.String(), a.TaskID.String(),
		a.ProtocolFileID.String(), uuidPtrToStringPtr(a.AudioFileID), uuidPtrToStringPtr(a.CommentID),
		uuidPtrToStringPtr(a.AttachedBy), a.CreatedAt)
	if err != nil {
		return nil, false, fmt.Errorf("meeting repo: attach protocol: %w", err)
	}
	return protocolAttachmentFromRecord(&row), row.Created, nil
}

func (r *MeetingRepository) FindProtocolAttachment(ctx context.Context, meetingID, taskID uuid.UUID) (*meetingdom.ProtocolAttachment, error) {
	var row protocolAttachmentRecord
	err := r.db.GetContext(ctx, &row, `SELECT `+attachmentColumns+` FROM meeting_protocol_attachments WHERE meeting_id=$1 AND task_id=$2`, meetingID.String(), taskID.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return protocolAttachmentFromRecord(&row), nil
}

func (r *MeetingRepository) ListProtocolAttachments(ctx context.Context, meetingID uuid.UUID) ([]*meetingdom.ProtocolAttachment, error) {
	var rows []protocolAttachmentRecord
	if err := r.db.SelectContext(ctx, &rows, `SELECT `+attachmentColumns+` FROM meeting_protocol_attachments WHERE meeting_id=$1 ORDER BY created_at, id`, meetingID.String()); err != nil {
		return nil, err
	}
	out := make([]*meetingdom.ProtocolAttachment, 0, len(rows))
	for i := range rows {
		out = append(out, protocolAttachmentFromRecord(&rows[i]))
	}
	return out, nil
}

func (r *MeetingRepository) MarkWebhookEvent(ctx context.Context, eventID, eventType string) (bool, error) {
	result, err := r.db.ExecContext(ctx, `INSERT INTO meeting_webhook_events (event_id, event_type) VALUES ($1,$2) ON CONFLICT DO NOTHING`, eventID, eventType)
	if err != nil {
		return false, err
	}
	n, _ := result.RowsAffected()
	return n == 1, nil
}

func (r *MeetingRepository) ForgetWebhookEvent(ctx context.Context, eventID string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM meeting_webhook_events WHERE event_id=$1`, eventID)
	return err
}

func (r *MeetingRepository) FindMeetingByRoom(ctx context.Context, roomName string) (*meetingdom.Meeting, error) {
	var row meetingRecord
	err := r.db.GetContext(ctx, &row, `SELECT `+meetingColumns+` FROM meetings WHERE room_name=$1 AND deleted_at IS NULL`, roomName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, meetingdom.ErrMeetingNotFound
	}
	if err != nil {
		return nil, err
	}
	return meetingFromRecord(&row)
}

func (r *MeetingRepository) FindMeetingByEgress(ctx context.Context, egressID string) (*meetingdom.Meeting, error) {
	var row meetingRecord
	err := r.db.GetContext(ctx, &row, `SELECT `+meetingColumns+` FROM meetings WHERE egress_id=$1 AND deleted_at IS NULL`, egressID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, meetingdom.ErrMeetingNotFound
	}
	if err != nil {
		return nil, err
	}
	return meetingFromRecord(&row)
}

func (r *MeetingRepository) SetProtocolFile(ctx context.Context, meetingID, fileID uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `UPDATE meetings SET protocol_file_id=$2, updated_at=NOW() WHERE id=$1`, meetingID.String(), fileID.String())
	return err
}

func (r *MeetingRepository) SetAttachmentStatus(ctx context.Context, meetingID uuid.UUID, status meetingdom.AttachmentStatus) error {
	_, err := r.db.ExecContext(ctx, `UPDATE meetings SET protocol_attachment_status=$2, updated_at=NOW() WHERE id=$1`, meetingID.String(), string(status))
	return err
}

func (r *MeetingRepository) ReclaimStaleProtocolAttachment(ctx context.Context, staleBefore time.Time) (int64, error) {
	result, err := r.db.ExecContext(ctx, `UPDATE meetings SET protocol_attachment_status='failed', processing_started_at=NULL,
		next_attempt_at=NOW() + INTERVAL '5 minutes', updated_at=NOW()
		WHERE source_task_id IS NOT NULL AND transcription_status='ready' AND protocol_markdown IS NOT NULL
		AND protocol_attachment_status='pending' AND (processing_started_at IS NULL OR processing_started_at < $1)`, staleBefore)
	if err != nil {
		return 0, err
	}
	n, _ := result.RowsAffected()
	return n, nil
}

func (r *MeetingRepository) DeferProtocolAttachment(ctx context.Context, meetingID uuid.UUID, nextAttempt time.Time) error {
	_, err := r.db.ExecContext(ctx, `UPDATE meetings SET protocol_attachment_status='failed', processing_started_at=NULL, next_attempt_at=$2, updated_at=NOW() WHERE id=$1`, meetingID.String(), nextAttempt)
	return err
}

func ptrTime(t time.Time) *time.Time { return &t }

func meetingFromRecord(r *meetingRecord) (*meetingdom.Meeting, error) {
	var segments []meetingdom.TranscriptSegment
	if len(r.TranscriptSegments) > 0 && string(r.TranscriptSegments) != "null" {
		if err := json.Unmarshal(r.TranscriptSegments, &segments); err != nil {
			return nil, fmt.Errorf("meeting repo: decode transcript segments: %w", err)
		}
	}
	return &meetingdom.Meeting{
		ID: mustParseUUID(r.ID), ProjectID: mustParseUUID(r.ProjectID), Title: r.Title, Description: r.Description,
		ScheduledAt: r.ScheduledAt, DurationMinutes: r.DurationMinutes, SourceTaskID: stringPtrToUUIDPtr(r.SourceTaskID),
		CreatedBy: stringPtrToUUIDPtr(r.CreatedBy), RoomName: r.RoomName, Status: meetingdom.MeetingStatus(r.Status),
		RecordingStatus: meetingdom.RecordingStatus(r.RecordingStatus), TranscriptionStatus: meetingdom.TranscriptionStatus(r.TranscriptionStatus),
		ProtocolAttachmentStatus: meetingdom.AttachmentStatus(r.ProtocolAttachmentStatus), EgressID: r.EgressID,
		RecordingFileID: stringPtrToUUIDPtr(r.RecordingFileID), ProtocolFileID: stringPtrToUUIDPtr(r.ProtocolFileID),
		TranscriptText: r.TranscriptText, TranscriptSegments: segments, ProtocolMarkdown: r.ProtocolMarkdown,
		ProtocolTemplateID:       stringPtrToUUIDPtr(r.ProtocolTemplateID),
		ProtocolGenerationStatus: meetingdom.ProtocolGenerationStatus(r.ProtocolGenerationStatus),
		ProtocolGenerationNotice: r.ProtocolGenerationNotice, ProtocolGenerationAttempts: r.ProtocolGenerationTries,
		ProtocolRequestedBy: stringPtrToUUIDPtr(r.ProtocolRequestedBy),
		ActualStartedAt:     r.ActualStartedAt, ActualEndedAt: r.ActualEndedAt, RecordingStartedBy: stringPtrToUUIDPtr(r.RecordingStartedBy),
		RecordingStartedAt: r.RecordingStartedAt, RecordingEndedAt: r.RecordingEndedAt, ProcessingAttempts: r.ProcessingAttempts,
		ProcessingStartedAt: r.ProcessingStartedAt, NextAttemptAt: r.NextAttemptAt, LastError: r.LastError,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, DeletedAt: r.DeletedAt,
	}, nil
}

func inviteFromRecord(r *meetingInviteRecord) *meetingdom.MeetingInvite {
	return &meetingdom.MeetingInvite{ID: mustParseUUID(r.ID), MeetingID: mustParseUUID(r.MeetingID), Kind: meetingdom.InviteKind(r.Kind),
		MemberID: stringPtrToUUIDPtr(r.MemberID), GuestName: r.GuestName, GuestEmail: r.GuestEmail, TokenHash: r.TokenHash,
		Status: meetingdom.InviteStatus(r.Status), ExpiresAt: r.ExpiresAt, RespondedAt: r.RespondedAt,
		Label: r.Label, MaxUses: r.MaxUses, UsedCount: r.UsedCount,
		CreatedBy: stringPtrToUUIDPtr(r.CreatedBy), CreatedAt: r.CreatedAt}
}

func participantFromRecord(r *meetingParticipantRecord) *meetingdom.MeetingParticipant {
	return &meetingdom.MeetingParticipant{ID: mustParseUUID(r.ID), MeetingID: mustParseUUID(r.MeetingID),
		AccountID: stringPtrToUUIDPtr(r.AccountID), InviteID: stringPtrToUUIDPtr(r.InviteID),
		GuestSessionID: stringPtrToUUIDPtr(r.GuestSessionID), DisplayName: r.DisplayName,
		Role: meetingdom.ParticipantRole(r.Role), JoinedAt: r.JoinedAt, LeftAt: r.LeftAt,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}

func protocolAttachmentFromRecord(r *protocolAttachmentRecord) *meetingdom.ProtocolAttachment {
	return &meetingdom.ProtocolAttachment{ID: mustParseUUID(r.ID), MeetingID: mustParseUUID(r.MeetingID),
		ProjectID: mustParseUUID(r.ProjectID), TaskID: mustParseUUID(r.TaskID), ProtocolFileID: mustParseUUID(r.ProtocolFileID),
		AudioFileID: stringPtrToUUIDPtr(r.AudioFileID), CommentID: stringPtrToUUIDPtr(r.CommentID),
		AttachedBy: stringPtrToUUIDPtr(r.AttachedBy), CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}
