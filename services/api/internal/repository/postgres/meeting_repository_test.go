package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	meetingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/meeting"
)

func seedMeeting(t *testing.T, db *sqlx.DB, projectID uuid.UUID, status meetingdom.MeetingStatus, recording meetingdom.RecordingStatus, transcription meetingdom.TranscriptionStatus) *meetingdom.Meeting {
	t.Helper()
	now := time.Now()
	next := now.Add(-time.Minute)
	m := &meetingdom.Meeting{
		ID: uuid.New(), ProjectID: projectID, Title: "Repository meeting", ScheduledAt: now,
		DurationMinutes: 60, RoomName: "room-" + uuid.NewString(), Status: status,
		RecordingStatus: recording, TranscriptionStatus: transcription,
		ProtocolAttachmentStatus: meetingdom.AttachmentPending, NextAttemptAt: &next,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := NewMeetingRepository(db).Create(context.Background(), m); err != nil {
		t.Fatalf("create meeting: %v", err)
	}
	return m
}

func seedMeetingTask(t *testing.T, db *sqlx.DB, projectID uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	pgExec(t, db, `INSERT INTO tasks (id, project_id, task_number, title) VALUES ($1, $2, 1, 'Protocol task')`, id, projectID)
	return id
}

func seedMeetingFile(t *testing.T, db *sqlx.DB, key string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	pgExec(t, db, `INSERT INTO files (id, storage_key, bucket, file_name, content_type, file_size, upload_status)
		VALUES ($1, $2, 'interstorm', 'artifact', 'application/octet-stream', 10, 'uploaded')`, id, key)
	return id
}

func TestMeetingClaimProcessingSkipsLockedRows(t *testing.T) {
	db := newIAMPGTestDB(t)
	ctx := context.Background()
	fx := newIAMFx(t, db)
	projectID := fx.project()
	first := seedMeeting(t, db, projectID, meetingdom.MeetingEnded, meetingdom.RecordingReady, meetingdom.TranscriptionPending)
	second := seedMeeting(t, db, projectID, meetingdom.MeetingEnded, meetingdom.RecordingReady, meetingdom.TranscriptionPending)

	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		t.Fatalf("begin lock transaction: %v", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SELECT id FROM meetings WHERE id=$1 FOR UPDATE`, first.ID); err != nil {
		t.Fatalf("lock first meeting: %v", err)
	}

	claimed, err := NewMeetingRepository(db).ClaimProcessing(ctx)
	if err != nil {
		t.Fatalf("ClaimProcessing: %v", err)
	}
	if claimed == nil || claimed.ID != second.ID {
		t.Fatalf("claimed = %#v, want unlocked meeting %s", claimed, second.ID)
	}
	if claimed.ProcessingAttempts != 1 || claimed.TranscriptionStatus != meetingdom.TranscriptionProcessing {
		t.Fatalf("claimed state = attempts %d/status %s", claimed.ProcessingAttempts, claimed.TranscriptionStatus)
	}
}

func TestMeetingReclaimStaleProcessingUsesBoundedRetrySchedule(t *testing.T) {
	db := newIAMPGTestDB(t)
	ctx := context.Background()
	fx := newIAMFx(t, db)
	projectID := fx.project()
	repo := NewMeetingRepository(db)

	first := seedMeeting(t, db, projectID, meetingdom.MeetingEnded, meetingdom.RecordingReady, meetingdom.TranscriptionProcessing)
	second := seedMeeting(t, db, projectID, meetingdom.MeetingEnded, meetingdom.RecordingReady, meetingdom.TranscriptionProcessing)
	stale := time.Now().Add(-time.Hour)
	pgExec(t, db, `UPDATE meetings SET processing_attempts=1, processing_started_at=$2 WHERE id=$1`, first.ID, stale)
	pgExec(t, db, `UPDATE meetings SET processing_attempts=3, processing_started_at=$2 WHERE id=$1`, second.ID, stale)

	n, err := repo.ReclaimStaleProcessing(ctx, time.Now().Add(-15*time.Minute))
	if err != nil || n != 2 {
		t.Fatalf("ReclaimStaleProcessing = %d, %v", n, err)
	}
	var attempts int
	var status string
	var next *time.Time
	if err := db.QueryRowxContext(ctx, `SELECT processing_attempts, transcription_status, next_attempt_at FROM meetings WHERE id=$1`, first.ID).Scan(&attempts, &status, &next); err != nil {
		t.Fatalf("read reclaimed meeting: %v", err)
	}
	if status != string(meetingdom.TranscriptionFailed) || next == nil {
		t.Fatalf("reclaimed state = %s, %v", status, next)
	}
	delay := time.Until(*next)
	if delay < 4*time.Minute || delay > 6*time.Minute {
		t.Fatalf("first stale retry delay = %s, want about 5m", delay)
	}
	if err := db.QueryRowxContext(ctx, `SELECT next_attempt_at FROM meetings WHERE id=$1`, second.ID).Scan(&next); err != nil {
		t.Fatalf("read exhausted meeting: %v", err)
	}
	if next != nil {
		t.Fatalf("third stale failure scheduled another automatic retry: %s", *next)
	}
}

func TestMeetingFailProcessingStopsAfterThirdAttempt(t *testing.T) {
	db := newIAMPGTestDB(t)
	projectID := newIAMFx(t, db).project()
	m := seedMeeting(t, db, projectID, meetingdom.MeetingEnded, meetingdom.RecordingReady, meetingdom.TranscriptionFailed)
	repo := NewMeetingRepository(db)
	if err := repo.FailProcessing(context.Background(), m.ID, 2, time.Now().Add(15*time.Minute), "provider error"); err != nil {
		t.Fatalf("FailProcessing second attempt: %v", err)
	}
	var next *time.Time
	if err := db.QueryRowxContext(context.Background(), `SELECT next_attempt_at FROM meetings WHERE id=$1`, m.ID).Scan(&next); err != nil {
		t.Fatalf("read retry: %v", err)
	}
	if next == nil || time.Until(*next) < 14*time.Minute || time.Until(*next) > 16*time.Minute {
		t.Fatalf("third-attempt retry = %v, want about 15m", next)
	}
	if err := repo.FailProcessing(context.Background(), m.ID, 3, time.Now().Add(15*time.Minute), "provider error"); err != nil {
		t.Fatalf("FailProcessing third attempt: %v", err)
	}
	if err := db.QueryRowxContext(context.Background(), `SELECT next_attempt_at FROM meetings WHERE id=$1`, m.ID).Scan(&next); err != nil {
		t.Fatalf("read exhausted retry: %v", err)
	}
	if next != nil {
		t.Fatalf("fourth automatic retry was scheduled: %s", *next)
	}
}

func TestMeetingProtocolAttachmentIsUniqueAndCanAddAudio(t *testing.T) {
	db := newIAMPGTestDB(t)
	ctx := context.Background()
	fx := newIAMFx(t, db)
	projectID := fx.project()
	m := seedMeeting(t, db, projectID, meetingdom.MeetingEnded, meetingdom.RecordingReady, meetingdom.TranscriptionReady)
	taskID := seedMeetingTask(t, db, projectID)
	protocolID := seedMeetingFile(t, db, "meetings/"+projectID.String()+"/"+m.ID.String()+"/protocol.md")
	audioID := seedMeetingFile(t, db, "meetings/"+projectID.String()+"/"+m.ID.String()+"/audio.ogg")
	repo := NewMeetingRepository(db)

	first, created, err := repo.CreateProtocolAttachment(ctx, &meetingdom.ProtocolAttachment{
		ID: uuid.New(), MeetingID: m.ID, ProjectID: projectID, TaskID: taskID, ProtocolFileID: protocolID, CreatedAt: time.Now(),
	})
	if err != nil || !created || first == nil {
		t.Fatalf("first attachment = %#v, created=%v, err=%v", first, created, err)
	}
	second, created, err := repo.CreateProtocolAttachment(ctx, &meetingdom.ProtocolAttachment{
		ID: uuid.New(), MeetingID: m.ID, ProjectID: projectID, TaskID: taskID, ProtocolFileID: protocolID, AudioFileID: &audioID, CreatedAt: time.Now(),
	})
	if err != nil || created || second == nil {
		t.Fatalf("second attachment = %#v, created=%v, err=%v", second, created, err)
	}
	if second.ID != first.ID || second.AudioFileID == nil || *second.AudioFileID != audioID {
		t.Fatalf("attachment was duplicated or audio was lost: %#v", second)
	}
	var count int
	if err := db.QueryRowxContext(ctx, `SELECT count(*) FROM meeting_protocol_attachments WHERE meeting_id=$1 AND task_id=$2`, m.ID, taskID).Scan(&count); err != nil {
		t.Fatalf("count attachments: %v", err)
	}
	if count != 1 {
		t.Fatalf("attachment rows = %d, want 1", count)
	}
}

func TestMeetingSharedLinkCountsConcurrentSeats(t *testing.T) {
	db := newIAMPGTestDB(t)
	ctx := context.Background()
	m := seedMeeting(t, db, newIAMFx(t, db).project(), meetingdom.MeetingScheduled, meetingdom.RecordingIdle, meetingdom.TranscriptionPending)
	repo := NewMeetingRepository(db)
	now := time.Now()
	hash, expires := "shared-"+uuid.NewString(), now.Add(time.Hour)
	invite := &meetingdom.MeetingInvite{
		ID: uuid.New(), MeetingID: m.ID, Kind: meetingdom.InviteGuestLink, TokenHash: &hash,
		Status: meetingdom.InviteInvited, ExpiresAt: &expires, CreatedAt: now, Label: "Contractor",
	}
	unbounded := *invite
	unbounded.ID = uuid.New()
	if err := repo.CreateInvite(ctx, &unbounded); err == nil {
		t.Fatal("shared link without a connection limit was accepted")
	}
	limit := 2
	invite.MaxUses = &limit
	if err := repo.CreateInvite(ctx, invite); err != nil {
		t.Fatalf("create shared link: %v", err)
	}

	// Each join takes one simultaneous-connection seat.
	seat := func(name string) (*meetingdom.MeetingParticipant, error) {
		session := uuid.New()
		return repo.ReserveInviteSeat(ctx, invite.ID, &meetingdom.MeetingParticipant{
			ID: uuid.New(), MeetingID: m.ID, InviteID: &invite.ID, GuestSessionID: &session,
			DisplayName: name, Role: meetingdom.ParticipantGuest, JoinedAt: &now, CreatedAt: now, UpdatedAt: now,
		})
	}
	ann, err := seat("Ann")
	if err != nil || ann == nil {
		t.Fatalf("first seat = %#v, %v", ann, err)
	}
	bob, err := seat("Bob")
	if err != nil || bob == nil {
		t.Fatalf("second seat = %#v, %v", bob, err)
	}
	if _, err := seat("Cara"); !errors.Is(err, meetingdom.ErrInviteExhausted) {
		t.Fatalf("seat over the limit = %v, want ErrInviteExhausted", err)
	}
	if active, err := repo.CountActiveInviteParticipants(ctx, invite.ID); err != nil || active != limit {
		t.Fatalf("active participants = %d, %v, want %d", active, err, limit)
	}

	// Leaving the room frees the seat, so the next guest gets in.
	if err := repo.SetParticipantLeft(ctx, bob.ID, time.Now()); err != nil {
		t.Fatalf("participant left: %v", err)
	}
	if active, err := repo.CountActiveInviteParticipants(ctx, invite.ID); err != nil || active != limit-1 {
		t.Fatalf("active participants after leave = %d, %v, want %d", active, err, limit-1)
	}
	cara, err := seat("Cara")
	if err != nil || cara == nil {
		t.Fatalf("seat after leave = %#v, %v", cara, err)
	}
	if _, err := seat("Dan"); !errors.Is(err, meetingdom.ErrInviteExhausted) {
		t.Fatalf("seat after refill = %v, want ErrInviteExhausted", err)
	}

	// A failed join cancels its reservation instead of burning the seat.
	if err := repo.CancelSeatReservation(ctx, invite.ID, cara.ID); err != nil {
		t.Fatalf("cancel seat reservation: %v", err)
	}
	if active, err := repo.CountActiveInviteParticipants(ctx, invite.ID); err != nil || active != limit-1 {
		t.Fatalf("active participants after cancel = %d, %v, want %d", active, err, limit-1)
	}
	if _, err := seat("Dan"); err != nil {
		t.Fatalf("seat after a cancelled reservation: %v", err)
	}

	// used_count is a lifetime statistic, not the gate: three joins were
	// accepted while the link only allows two at a time, and the cancelled
	// reservation did not count.
	var used int
	if err := db.QueryRowxContext(ctx, `SELECT used_count FROM meeting_invites WHERE id=$1`, invite.ID).Scan(&used); err != nil {
		t.Fatalf("read used_count: %v", err)
	}
	if used != 3 {
		t.Fatalf("used_count = %d, want 3 lifetime joins", used)
	}

	// Rejoining from the same guest session renames the row instead of
	// minting a second one, so it never takes a second seat.
	ann.DisplayName = "Ann B."
	if _, err := repo.UpsertParticipant(ctx, ann); err != nil {
		t.Fatalf("rejoin same session: %v", err)
	}
	var count int
	if err := db.QueryRowxContext(ctx, `SELECT count(*) FROM meeting_participants WHERE meeting_id=$1 AND invite_id=$2`, m.ID, invite.ID).Scan(&count); err != nil {
		t.Fatalf("count participants: %v", err)
	}
	if count != 3 {
		t.Fatalf("participant rows = %d, want 3 (one per guest session, Dan was cancelled)", count)
	}
	var name string
	if err := db.QueryRowxContext(ctx, `SELECT display_name FROM meeting_participants WHERE meeting_id=$1 AND guest_session_id=$2`, m.ID, *ann.GuestSessionID).Scan(&name); err != nil {
		t.Fatalf("read first participant: %v", err)
	}
	if name != "Ann B." {
		t.Fatalf("display name = %q, want the rejoin rename", name)
	}
}

func TestMeetingMigrationRejectsCrossProjectSourceTask(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	projectID, otherProjectID := fx.project(), fx.project()
	taskID := seedMeetingTask(t, db, otherProjectID)
	now := time.Now()
	m := &meetingdom.Meeting{
		ID: uuid.New(), ProjectID: projectID, Title: "Invalid source", ScheduledAt: now,
		DurationMinutes: 60, SourceTaskID: &taskID, RoomName: "room-" + uuid.NewString(),
		Status: meetingdom.MeetingScheduled, RecordingStatus: meetingdom.RecordingIdle,
		TranscriptionStatus: meetingdom.TranscriptionPending, ProtocolAttachmentStatus: meetingdom.AttachmentPending,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := NewMeetingRepository(db).Create(context.Background(), m); err == nil {
		t.Fatal("cross-project source task was accepted")
	}
}
