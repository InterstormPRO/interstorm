package meetingsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/config"
	activitydom "github.com/InterstormPRO/interstorm/services/api/internal/domain/activity"
	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	meetingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/meeting"
	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
)

type meetingRepoStub struct {
	meetingdom.Repository
	meeting          *meetingdom.Meeting
	participants     []*meetingdom.MeetingParticipant
	invites          []*meetingdom.MeetingInvite
	attachments      map[[2]uuid.UUID]*meetingdom.ProtocolAttachment
	updates          int
	upserts          int
	webhookNew       bool
	forgotten        string
	attachment       meetingdom.AttachmentStatus
	recordingFileID  *uuid.UUID
	recordingEndedAt *time.Time
	left             []uuid.UUID
	created          *meetingdom.Meeting
}

func (r *meetingRepoStub) FindByID(context.Context, uuid.UUID, uuid.UUID) (*meetingdom.Meeting, error) {
	return r.meeting, nil
}
func (r *meetingRepoStub) FindByIDUnscoped(context.Context, uuid.UUID) (*meetingdom.Meeting, error) {
	return r.meeting, nil
}
func (r *meetingRepoStub) Update(context.Context, *meetingdom.Meeting) error {
	r.updates++
	return nil
}
func (r *meetingRepoStub) Create(_ context.Context, m *meetingdom.Meeting) error {
	r.created = m
	return nil
}
func (r *meetingRepoStub) UpsertParticipant(_ context.Context, p *meetingdom.MeetingParticipant) (*meetingdom.MeetingParticipant, error) {
	r.upserts++
	// A reserved guest seat is refreshed through the (meeting, guest_session)
	// conflict target, so a join never takes a second seat.
	if p.GuestSessionID != nil {
		for _, existing := range r.participants {
			if existing.GuestSessionID != nil && *existing.GuestSessionID == *p.GuestSessionID {
				existing.DisplayName = p.DisplayName
				existing.JoinedAt = p.JoinedAt
				existing.LeftAt = nil
				return existing, nil
			}
		}
		r.participants = append(r.participants, p)
		return p, nil
	}
	p.ID = uuid.New()
	r.participants = append(r.participants, p)
	return p, nil
}
func (r *meetingRepoStub) SetParticipantLeft(_ context.Context, participantID uuid.UUID, at time.Time) error {
	r.left = append(r.left, participantID)
	for _, p := range r.participants {
		if p.ID == participantID {
			p.LeftAt = &at
		}
	}
	return nil
}
func (r *meetingRepoStub) ListParticipants(context.Context, uuid.UUID) ([]*meetingdom.MeetingParticipant, error) {
	return r.participants, nil
}
func (r *meetingRepoStub) CreateInvite(_ context.Context, invite *meetingdom.MeetingInvite) error {
	r.invites = append(r.invites, invite)
	return nil
}
func (r *meetingRepoStub) ListInvites(context.Context, uuid.UUID) ([]*meetingdom.MeetingInvite, error) {
	return r.invites, nil
}
func (r *meetingRepoStub) FindGuestInviteByTokenHash(_ context.Context, hash string) (*meetingdom.MeetingInvite, error) {
	for _, invite := range r.invites {
		if invite.TokenHash != nil && *invite.TokenHash == hash {
			return invite, nil
		}
	}
	return nil, meetingdom.ErrInviteInvalid
}
func (r *meetingRepoStub) UpdateInvite(context.Context, *meetingdom.MeetingInvite) error { return nil }

// activeSeatCount mirrors the online-seat query: participants of one shared
// link whose guest session has not left.
func (r *meetingRepoStub) activeSeatCount(inviteID uuid.UUID) int {
	active := 0
	for _, p := range r.participants {
		if p.InviteID != nil && *p.InviteID == inviteID && p.GuestSessionID != nil && p.LeftAt == nil {
			active++
		}
	}
	return active
}

func (r *meetingRepoStub) ReserveInviteSeat(_ context.Context, inviteID uuid.UUID, p *meetingdom.MeetingParticipant) (*meetingdom.MeetingParticipant, error) {
	for _, invite := range r.invites {
		if invite.ID != inviteID {
			continue
		}
		if invite.Status != meetingdom.InviteInvited || (invite.ExpiresAt != nil && !invite.ExpiresAt.After(time.Now())) {
			return nil, meetingdom.ErrInviteExhausted
		}
		// The limit counts simultaneous connections, so it is the active
		// seats that decide, never the lifetime used_count.
		if invite.MaxUses != nil && r.activeSeatCount(inviteID) >= *invite.MaxUses {
			return nil, meetingdom.ErrInviteExhausted
		}
		invite.UsedCount++
		r.participants = append(r.participants, p)
		return p, nil
	}
	return nil, meetingdom.ErrInviteExhausted
}
func (r *meetingRepoStub) CancelSeatReservation(_ context.Context, inviteID, participantID uuid.UUID) error {
	for i, p := range r.participants {
		if p.ID != participantID {
			continue
		}
		r.participants = append(r.participants[:i], r.participants[i+1:]...)
		break
	}
	for _, invite := range r.invites {
		if invite.ID == inviteID && invite.UsedCount > 0 {
			invite.UsedCount--
		}
	}
	return nil
}
func (r *meetingRepoStub) CountActiveInviteParticipants(_ context.Context, inviteID uuid.UUID) (int, error) {
	return r.activeSeatCount(inviteID), nil
}
func (r *meetingRepoStub) CreateProtocolAttachment(_ context.Context, a *meetingdom.ProtocolAttachment) (*meetingdom.ProtocolAttachment, bool, error) {
	if r.attachments == nil {
		r.attachments = make(map[[2]uuid.UUID]*meetingdom.ProtocolAttachment)
	}
	key := [2]uuid.UUID{a.MeetingID, a.TaskID}
	old, created := r.attachments[key]
	if !created {
		copy := *a
		r.attachments[key] = &copy
		return &copy, true, nil
	}
	if a.AudioFileID != nil {
		old.AudioFileID = a.AudioFileID
	}
	if old.CommentID == nil && a.CommentID != nil {
		old.CommentID = a.CommentID
	}
	return old, false, nil
}
func (r *meetingRepoStub) ListProtocolAttachments(context.Context, uuid.UUID) ([]*meetingdom.ProtocolAttachment, error) {
	out := make([]*meetingdom.ProtocolAttachment, 0, len(r.attachments))
	for _, attachment := range r.attachments {
		out = append(out, attachment)
	}
	return out, nil
}
func (r *meetingRepoStub) SetAttachmentStatus(_ context.Context, _ uuid.UUID, status meetingdom.AttachmentStatus) error {
	r.attachment = status
	return nil
}
func (r *meetingRepoStub) MarkWebhookEvent(context.Context, string, string) (bool, error) {
	if r.webhookNew {
		r.webhookNew = false
		return true, nil
	}
	return false, nil
}
func (r *meetingRepoStub) ForgetWebhookEvent(_ context.Context, id string) error {
	r.forgotten = id
	return nil
}
func (r *meetingRepoStub) FindMeetingByRoom(context.Context, string) (*meetingdom.Meeting, error) {
	return r.meeting, nil
}
func (r *meetingRepoStub) FindMeetingByEgress(context.Context, string) (*meetingdom.Meeting, error) {
	return r.meeting, nil
}
func (r *meetingRepoStub) SetRecordingFile(_ context.Context, _, fileID uuid.UUID, endedAt time.Time) error {
	r.recordingFileID = &fileID
	r.recordingEndedAt = &endedAt
	return nil
}

type liveKitStub struct {
	tokens     int
	ensures    int
	starts     int
	stops      int
	ends       int
	tokenError error
	objectKey  string
	onStart    func()
	identities []string
}

func (s *liveKitStub) IssueAccessToken(identity, _, _ string) (string, error) {
	s.tokens++
	s.identities = append(s.identities, identity)
	return "room-token", s.tokenError
}
func (s *liveKitStub) EnsureRoom(context.Context, string) error { s.ensures++; return nil }
func (s *liveKitStub) EndRoom(context.Context, string) error    { s.ends++; return nil }
func (s *liveKitStub) StartAudioRecording(_ context.Context, _, objectKey string) (string, error) {
	s.starts++
	s.objectKey = objectKey
	if s.onStart != nil {
		s.onStart()
	}
	return "egress-1", nil
}
func (s *liveKitStub) StopAudioRecording(context.Context, string) error { s.stops++; return nil }

type taskRepoStub struct{ task *taskdom.Task }

func (s *taskRepoStub) FindTaskByID(context.Context, uuid.UUID) (*taskdom.Task, error) {
	return s.task, nil
}

type memberRepoStub struct{ member *projectdom.ProjectMember }

func (s *memberRepoStub) FindMember(context.Context, uuid.UUID, uuid.UUID) (*projectdom.ProjectMember, error) {
	return s.member, nil
}
func (s *memberRepoStub) FindMemberByID(context.Context, uuid.UUID) (*projectdom.ProjectMember, error) {
	return s.member, nil
}

type artifactsStub struct {
	Artifacts
	attached         []uuid.UUID
	finalizedSource  string
	finalizedTarget  string
	finalizeErr      error
	registeredName   string
	registeredKey    string
	registeredFileID uuid.UUID
}

func (s *artifactsStub) OpenExistingObject(context.Context, uuid.UUID) (io.ReadCloser, int64, error) {
	return nil, 0, nil
}
func (s *artifactsStub) AttachExistingFile(_ context.Context, _, _, _, fileID uuid.UUID) (*attachmentdom.TaskAttachment, error) {
	s.attached = append(s.attached, fileID)
	return &attachmentdom.TaskAttachment{}, nil
}
func (s *artifactsStub) FinalizeRecordingObject(_ context.Context, sourceKey, destinationKey string) error {
	s.finalizedSource = sourceKey
	s.finalizedTarget = destinationKey
	return s.finalizeErr
}
func (s *artifactsStub) RegisterExistingFile(_ context.Context, _ uuid.UUID, fileName, _, storageKey string, _ int64) (*attachmentdom.File, error) {
	s.registeredName = fileName
	s.registeredKey = storageKey
	s.registeredFileID = uuid.New()
	return &attachmentdom.File{ID: s.registeredFileID}, nil
}
func (s *artifactsStub) CreateExistingObject(context.Context, uuid.UUID, string, string, string, []byte) (*attachmentdom.File, error) {
	return &attachmentdom.File{}, nil
}
func (s *artifactsStub) UpdateExistingObject(context.Context, uuid.UUID, string, []byte) error {
	return nil
}
func (s *artifactsStub) ExistingObjectDownloadURL(context.Context, uuid.UUID, string) (string, error) {
	return "", nil
}
func (s *artifactsStub) DeleteExistingObject(context.Context, uuid.UUID) error  { return nil }
func (s *artifactsStub) DeleteMeetingArtifact(context.Context, uuid.UUID) error { return nil }

type activityStub struct{ comments int }

func (s *activityStub) RecordSystemCommentWithID(context.Context, taskdom.RecordActivityInput) (*activitydom.Activity, error) {
	s.comments++
	return &activitydom.Activity{ID: uuid.New()}, nil
}
func (s *activityStub) UpdateSystemComment(context.Context, uuid.UUID, uuid.UUID, json.RawMessage) (*activitydom.Activity, error) {
	return &activitydom.Activity{}, nil
}

func testService(repo *meetingRepoStub, livekit *liveKitStub, tasks *taskRepoStub, members *memberRepoStub, artifacts *artifactsStub, activity *activityStub) *Service {
	return New(repo, livekit, artifacts, tasks, members, nil, activity, nil, Config{Meetings: config.MeetingsConfig{
		Enabled: true, MaxDurationMinutes: 480, LiveKitPublicURL: "wss://example.test/livekit",
	}})
}

func TestCreateRejectsSourceTaskFromAnotherProject(t *testing.T) {
	projectID, taskID := uuid.New(), uuid.New()
	repo := &meetingRepoStub{}
	tasks := &taskRepoStub{task: &taskdom.Task{ID: taskID, ProjectID: uuid.New()}}
	svc := New(repo, &liveKitStub{}, &artifactsStub{}, tasks, &memberRepoStub{}, nil, &activityStub{}, nil, Config{Meetings: config.MeetingsConfig{Enabled: true, MaxDurationMinutes: 480}})
	_, err := svc.Create(context.Background(), meetingdom.CreateMeetingInput{ProjectID: projectID, SourceTaskID: &taskID, Title: "Planning"})
	if !errors.Is(err, meetingdom.ErrSourceTaskInvalid) {
		t.Fatalf("Create error = %v, want ErrSourceTaskInvalid", err)
	}
}

// A scheduled meeting can be moved to another task: only the link changes,
// nothing else on the meeting is rewritten.
func TestUpdateRelinksAMeetingToAnotherTask(t *testing.T) {
	projectID := uuid.New()
	oldTaskID, newTaskID := uuid.New(), uuid.New()
	repo := &meetingRepoStub{meeting: &meetingdom.Meeting{
		ID: uuid.New(), ProjectID: projectID, Status: meetingdom.MeetingScheduled, SourceTaskID: &oldTaskID,
	}}
	tasks := &taskRepoStub{task: &taskdom.Task{ID: newTaskID, ProjectID: projectID}}
	svc := testService(repo, &liveKitStub{}, tasks, &memberRepoStub{}, &artifactsStub{}, &activityStub{})

	relink := &newTaskID
	m, err := svc.Update(context.Background(), projectID, repo.meeting.ID, uuid.New(), meetingdom.UpdateMeetingInput{SourceTaskID: &relink})
	if err != nil {
		t.Fatalf("Update error = %v", err)
	}
	if m.SourceTaskID == nil || *m.SourceTaskID != newTaskID {
		t.Fatalf("source task = %v, want %s", m.SourceTaskID, newTaskID)
	}
	if repo.updates != 1 {
		t.Fatalf("repo updates = %d, want 1", repo.updates)
	}
}

func TestUpdateDetachesTheSourceTask(t *testing.T) {
	projectID, taskID := uuid.New(), uuid.New()
	repo := &meetingRepoStub{meeting: &meetingdom.Meeting{
		ID: uuid.New(), ProjectID: projectID, Status: meetingdom.MeetingScheduled, SourceTaskID: &taskID,
	}}
	svc := testService(repo, &liveKitStub{}, &taskRepoStub{}, &memberRepoStub{}, &artifactsStub{}, &activityStub{})

	var detach *uuid.UUID
	m, err := svc.Update(context.Background(), projectID, repo.meeting.ID, uuid.New(), meetingdom.UpdateMeetingInput{SourceTaskID: &detach})
	if err != nil {
		t.Fatalf("Update error = %v", err)
	}
	if m.SourceTaskID != nil {
		t.Fatalf("source task = %v, want nil", *m.SourceTaskID)
	}
}

// An absent source_task_id must leave the existing link alone, or every other
// field's PATCH would silently detach the meeting.
func TestUpdateLeavesTheSourceTaskAloneWhenAbsent(t *testing.T) {
	projectID, taskID := uuid.New(), uuid.New()
	repo := &meetingRepoStub{meeting: &meetingdom.Meeting{
		ID: uuid.New(), ProjectID: projectID, Status: meetingdom.MeetingScheduled, SourceTaskID: &taskID,
	}}
	svc := testService(repo, &liveKitStub{}, &taskRepoStub{}, &memberRepoStub{}, &artifactsStub{}, &activityStub{})

	title := "Renamed"
	m, err := svc.Update(context.Background(), projectID, repo.meeting.ID, uuid.New(), meetingdom.UpdateMeetingInput{Title: &title})
	if err != nil {
		t.Fatalf("Update error = %v", err)
	}
	if m.SourceTaskID == nil || *m.SourceTaskID != taskID {
		t.Fatalf("source task = %v, want %s", m.SourceTaskID, taskID)
	}
}

func TestUpdateRejectsSourceTaskFromAnotherProject(t *testing.T) {
	projectID, foreignTaskID := uuid.New(), uuid.New()
	repo := &meetingRepoStub{meeting: &meetingdom.Meeting{
		ID: uuid.New(), ProjectID: projectID, Status: meetingdom.MeetingScheduled,
	}}
	tasks := &taskRepoStub{task: &taskdom.Task{ID: foreignTaskID, ProjectID: uuid.New()}}
	svc := testService(repo, &liveKitStub{}, tasks, &memberRepoStub{}, &artifactsStub{}, &activityStub{})

	set := &foreignTaskID
	_, err := svc.Update(context.Background(), projectID, repo.meeting.ID, uuid.New(), meetingdom.UpdateMeetingInput{SourceTaskID: &set})
	if !errors.Is(err, meetingdom.ErrSourceTaskInvalid) {
		t.Fatalf("Update error = %v, want ErrSourceTaskInvalid", err)
	}
	if repo.updates != 0 {
		t.Fatalf("repo updates = %d, want 0", repo.updates)
	}
}

// A new meeting must be stored with the "no protocol requested" state.
// protocol_generation_status is NOT NULL behind a check constraint that only
// accepts none/queued/running/ready/failed, and the repository passes the
// value explicitly, so an empty string fails the insert (SQLSTATE 23514) and
// the create endpoint answers 500.
func TestCreateStoresANewMeetingWithoutAProtocolRequest(t *testing.T) {
	repo := &meetingRepoStub{}
	svc := testService(repo, &liveKitStub{}, &taskRepoStub{}, &memberRepoStub{}, &artifactsStub{}, &activityStub{})
	m, err := svc.Create(context.Background(), meetingdom.CreateMeetingInput{ProjectID: uuid.New(), Title: "Planning"})
	if err != nil {
		t.Fatalf("Create error = %v", err)
	}
	if m.ProtocolGenerationStatus != meetingdom.ProtocolGenerationNone {
		t.Fatalf("protocol generation status = %q, want %q", m.ProtocolGenerationStatus, meetingdom.ProtocolGenerationNone)
	}
	if repo.created != m {
		t.Fatal("meeting was not persisted")
	}
}

func TestJoinDuringRecordingIsAllowedAndReportsActive(t *testing.T) {
	projectID, actorID, meetingID := uuid.New(), uuid.New(), uuid.New()
	repo := &meetingRepoStub{meeting: &meetingdom.Meeting{ID: meetingID, ProjectID: projectID, Status: meetingdom.MeetingLive, RecordingStatus: meetingdom.RecordingRecording}}
	livekit := &liveKitStub{}
	members := &memberRepoStub{member: &projectdom.ProjectMember{AccountID: actorID, FullName: "Alice", MemberType: "human"}}
	svc := testService(repo, livekit, &taskRepoStub{}, members, &artifactsStub{}, &activityStub{})
	// Nobody opts in any more: the join succeeds and the result says the room
	// is being recorded, which is what the badge in the room is built from.
	result, err := svc.Join(context.Background(), meetingdom.JoinInput{ProjectID: projectID, MeetingID: meetingID, ActorID: actorID})
	if err != nil {
		t.Fatalf("Join during a recording: %v", err)
	}
	if !result.RecordingActive {
		t.Fatal("join result must report that a recording is running")
	}
	if livekit.tokens == 0 || repo.upserts == 0 {
		t.Fatalf("join issued no token or persisted no participant: tokens=%d upserts=%d", livekit.tokens, repo.upserts)
	}
}

func TestStartRecordingNeedsSomeoneInRoomNotTheOrganizer(t *testing.T) {
	projectID, organizerID, memberID, meetingID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	repo := &meetingRepoStub{meeting: &meetingdom.Meeting{ID: meetingID, ProjectID: projectID, CreatedBy: &organizerID, Status: meetingdom.MeetingLive, RecordingStatus: meetingdom.RecordingIdle}}
	livekit := &liveKitStub{}
	svc := testService(repo, livekit, &taskRepoStub{}, &memberRepoStub{}, &artifactsStub{}, &activityStub{})
	// An empty room only produces silence that is still transcribed and
	// summarized, so it is refused before the egress starts.
	if _, err := svc.StartRecording(context.Background(), projectID, meetingID, memberID); !errors.Is(err, meetingdom.ErrNoActiveParticipant) {
		t.Fatalf("empty-room error = %v, want ErrNoActiveParticipant", err)
	}
	if livekit.starts != 0 {
		t.Fatal("recording started on an empty room")
	}
	// The route already checked meetings:write, so a member may record too.
	repo.participants = []*meetingdom.MeetingParticipant{{ID: uuid.New()}}
	m, err := svc.StartRecording(context.Background(), projectID, meetingID, memberID)
	if err != nil {
		t.Fatalf("StartRecording as a member: %v", err)
	}
	if m.RecordingStatus != meetingdom.RecordingStarting || livekit.starts != 1 {
		t.Fatalf("recording did not start: status=%q starts=%d", m.RecordingStatus, livekit.starts)
	}
}

func TestStartRecordingPreservesWebhookTransition(t *testing.T) {
	projectID, organizerID, meetingID := uuid.New(), uuid.New(), uuid.New()
	repo := &meetingRepoStub{
		meeting:      &meetingdom.Meeting{ID: meetingID, ProjectID: projectID, CreatedBy: &organizerID, Status: meetingdom.MeetingLive, RecordingStatus: meetingdom.RecordingIdle},
		participants: []*meetingdom.MeetingParticipant{{ID: uuid.New()}},
	}
	livekit := &liveKitStub{onStart: func() {
		current := *repo.meeting
		current.RecordingStatus = meetingdom.RecordingRecording
		egressID := "egress-1"
		current.EgressID = &egressID
		repo.meeting = &current
	}}
	svc := testService(repo, livekit, &taskRepoStub{}, &memberRepoStub{}, &artifactsStub{}, &activityStub{})

	got, err := svc.StartRecording(context.Background(), projectID, meetingID, organizerID)
	if err != nil {
		t.Fatalf("StartRecording: %v", err)
	}
	if got.RecordingStatus != meetingdom.RecordingRecording {
		t.Fatalf("recording status = %q, want webhook transition to survive", got.RecordingStatus)
	}
	if got.EgressID == nil || *got.EgressID != "egress-1" {
		t.Fatalf("egress ID = %v, want egress-1", got.EgressID)
	}
}

func TestStartRecordingUsesUniqueStagingObjectKey(t *testing.T) {
	projectID, organizerID, meetingID := uuid.New(), uuid.New(), uuid.New()
	repo := &meetingRepoStub{
		meeting:      &meetingdom.Meeting{ID: meetingID, ProjectID: projectID, CreatedBy: &organizerID, Status: meetingdom.MeetingLive, RecordingStatus: meetingdom.RecordingIdle},
		participants: []*meetingdom.MeetingParticipant{{ID: uuid.New()}},
	}
	livekit := &liveKitStub{}
	svc := testService(repo, livekit, &taskRepoStub{}, &memberRepoStub{}, &artifactsStub{}, &activityStub{})

	if _, err := svc.StartRecording(context.Background(), projectID, meetingID, organizerID); err != nil {
		t.Fatalf("StartRecording: %v", err)
	}
	prefix := fmt.Sprintf("meetings/%s/%s/recording-", projectID, meetingID)
	if !strings.HasPrefix(livekit.objectKey, prefix) || !strings.HasSuffix(livekit.objectKey, ".ogg") || strings.Contains(livekit.objectKey, "{") {
		t.Fatalf("staging object key = %q", livekit.objectKey)
	}
	stagingID := strings.TrimSuffix(strings.TrimPrefix(livekit.objectKey, prefix), ".ogg")
	if _, err := uuid.Parse(stagingID); err != nil {
		t.Fatalf("staging key suffix = %q, want UUID: %v", stagingID, err)
	}
}

func TestEgressEndedFinalizesRecordingUnderEgressID(t *testing.T) {
	projectID, meetingID := uuid.New(), uuid.New()
	repo := &meetingRepoStub{
		meeting:    &meetingdom.Meeting{ID: meetingID, ProjectID: projectID, Status: meetingdom.MeetingLive, RecordingStatus: meetingdom.RecordingProcessing},
		webhookNew: true,
	}
	artifacts := &artifactsStub{}
	svc := testService(repo, &liveKitStub{}, &taskRepoStub{}, &memberRepoStub{}, artifacts, &activityStub{})
	stagingKey := fmt.Sprintf("meetings/%s/%s/recording-staging.ogg", projectID, meetingID)
	finalKey := fmt.Sprintf("meetings/%s/%s/EG_123.ogg", projectID, meetingID)
	ended := time.Date(2026, time.November, 25, 8, 37, 25, 159_311_747, time.UTC)

	if err := svc.HandleWebhook(context.Background(), meetingdom.WebhookEvent{
		ID: "egress-ended-1", Type: "egress_ended", EgressID: "EG_123", ObjectKey: stagingKey, FileSize: 287372, EndedAt: &ended,
	}); err != nil {
		t.Fatalf("HandleWebhook: %v", err)
	}
	if artifacts.finalizedSource != stagingKey || artifacts.finalizedTarget != finalKey {
		t.Fatalf("finalization = %q -> %q", artifacts.finalizedSource, artifacts.finalizedTarget)
	}
	if artifacts.registeredKey != finalKey || artifacts.registeredName != "EG_123.ogg" {
		t.Fatalf("registered recording = %q (%q)", artifacts.registeredKey, artifacts.registeredName)
	}
	if repo.recordingFileID == nil || *repo.recordingFileID != artifacts.registeredFileID || repo.recordingEndedAt == nil || !repo.recordingEndedAt.Equal(ended) {
		t.Fatalf("recording file/end = %v / %v", repo.recordingFileID, repo.recordingEndedAt)
	}
	if repo.meeting.RecordingStatus != meetingdom.RecordingReady {
		t.Fatalf("recording status = %q", repo.meeting.RecordingStatus)
	}
}

func TestEgressEndedStorageFailureRemainsRetryable(t *testing.T) {
	projectID, meetingID := uuid.New(), uuid.New()
	repo := &meetingRepoStub{
		meeting:    &meetingdom.Meeting{ID: meetingID, ProjectID: projectID, Status: meetingdom.MeetingLive, RecordingStatus: meetingdom.RecordingProcessing},
		webhookNew: true,
	}
	storageErr := errors.New("storage unavailable")
	artifacts := &artifactsStub{finalizeErr: storageErr}
	svc := testService(repo, &liveKitStub{}, &taskRepoStub{}, &memberRepoStub{}, artifacts, &activityStub{})
	event := meetingdom.WebhookEvent{
		ID: "egress-ended-1", Type: "egress_ended", EgressID: "EG_123",
		ObjectKey: fmt.Sprintf("meetings/%s/%s/recording-staging.ogg", projectID, meetingID), FileSize: 287372,
	}

	if err := svc.HandleWebhook(context.Background(), event); !errors.Is(err, storageErr) {
		t.Fatalf("HandleWebhook error = %v, want storage error", err)
	}
	if repo.forgotten != event.ID {
		t.Fatalf("forgotten webhook = %q, want %q", repo.forgotten, event.ID)
	}
	if repo.meeting.RecordingStatus != meetingdom.RecordingFailed || artifacts.registeredKey != "" {
		t.Fatalf("status/key = %q / %q", repo.meeting.RecordingStatus, artifacts.registeredKey)
	}
}

func TestGuestInviteTokenIsHashedAndExpiryEnforced(t *testing.T) {
	projectID, organizerID, meetingID := uuid.New(), uuid.New(), uuid.New()
	repo := &meetingRepoStub{meeting: &meetingdom.Meeting{ID: meetingID, ProjectID: projectID, CreatedBy: &organizerID, Title: "Guest call", ScheduledAt: time.Now(), DurationMinutes: 60}}
	members := &memberRepoStub{member: &projectdom.ProjectMember{AccountID: organizerID, FullName: "Organizer", MemberType: "human"}}
	svc := testService(repo, &liveKitStub{}, &taskRepoStub{}, members, &artifactsStub{}, &activityStub{})
	invite, err := svc.CreateInvite(context.Background(), meetingdom.CreateInviteInput{ProjectID: projectID, MeetingID: meetingID, ActorID: organizerID, Kind: meetingdom.InviteGuest, GuestName: "Guest"})
	if err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	if invite.Token == "" || invite.TokenHash == nil || *invite.TokenHash != hashToken(invite.Token) || invite.Token == *invite.TokenHash {
		t.Fatal("guest token was not stored as a SHA-256 hash")
	}
	view, err := svc.GetGuestInvite(context.Background(), invite.Token)
	if err != nil || view.Title != "Guest call" {
		t.Fatalf("GetGuestInvite = %#v, %v", view, err)
	}
	// The guest page needs the real meeting state: a scheduled meeting is not
	// "unavailable", and an ended one is not the same as a revoked link.
	repo.meeting.Status = meetingdom.MeetingScheduled
	if view, err = svc.GetGuestInvite(context.Background(), invite.Token); err != nil || view.MeetingStatus != string(meetingdom.MeetingScheduled) || view.Live {
		t.Fatalf("scheduled view = %#v, %v", view, err)
	}
	repo.meeting.Status = meetingdom.MeetingEnded
	if view, err = svc.GetGuestInvite(context.Background(), invite.Token); err != nil || view.MeetingStatus != string(meetingdom.MeetingEnded) || view.Live {
		t.Fatalf("ended view = %#v, %v", view, err)
	}
	repo.meeting.Status = meetingdom.MeetingScheduled
	past := time.Now().Add(-time.Hour)
	invite.ExpiresAt = &past
	if view, err = svc.GetGuestInvite(context.Background(), invite.Token); err != nil || view.ExpiresAt == nil || view.ExpiresAt.After(time.Now()) {
		t.Fatalf("expired view = %#v, %v", view, err)
	}
	invite.ExpiresAt = nil
	invite.Status = meetingdom.InviteRevoked
	if view, err = svc.GetGuestInvite(context.Background(), invite.Token); err != nil || view.Status != string(meetingdom.InviteRevoked) {
		t.Fatalf("revoked view = %#v, %v", view, err)
	}
	if _, err := svc.Join(context.Background(), meetingdom.JoinInput{InviteToken: invite.Token, DisplayName: "Guest"}); !errors.Is(err, meetingdom.ErrInviteInvalid) {
		t.Fatalf("join with revoked invite = %v, want ErrInviteInvalid", err)
	}
}

func TestSharedLinkReservesOneSeatPerJoin(t *testing.T) {
	projectID, organizerID, meetingID := uuid.New(), uuid.New(), uuid.New()
	repo := &meetingRepoStub{meeting: &meetingdom.Meeting{ID: meetingID, ProjectID: projectID, CreatedBy: &organizerID, Title: "Vendor call", Status: meetingdom.MeetingScheduled, ScheduledAt: time.Now().Add(time.Hour), DurationMinutes: 60}}
	members := &memberRepoStub{member: &projectdom.ProjectMember{AccountID: organizerID, FullName: "Organizer", MemberType: "human"}}
	livekit := &liveKitStub{}
	svc := testService(repo, livekit, &taskRepoStub{}, members, &artifactsStub{}, &activityStub{})

	invite, err := svc.CreateInvite(context.Background(), meetingdom.CreateInviteInput{
		ProjectID: projectID, MeetingID: meetingID, ActorID: organizerID, Kind: meetingdom.InviteGuestLink, Label: "Contractor", MaxUses: 2,
	})
	if err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	if invite.Kind != meetingdom.InviteGuestLink || invite.GuestName != nil || invite.MaxUses == nil || *invite.MaxUses != 2 || invite.Token == "" {
		t.Fatalf("shared invite = %#v", invite)
	}
	view, err := svc.GetGuestInvite(context.Background(), invite.Token)
	if err != nil || !view.IsShared || view.UsesLeft == nil || *view.UsesLeft != 2 || view.GuestName != "" {
		t.Fatalf("shared view = %#v, %v", view, err)
	}
	// A shared link has no invited name, so joining without one is rejected
	// and must not burn a seat.
	if _, err := svc.Join(context.Background(), meetingdom.JoinInput{InviteToken: invite.Token}); !errors.Is(err, meetingdom.ErrInvalidMeeting) {
		t.Fatalf("nameless join = %v, want ErrInvalidMeeting", err)
	}
	if invite.UsedCount != 0 {
		t.Fatalf("used count after rejected join = %d", invite.UsedCount)
	}
	for _, name := range []string{"Ann", "Bob"} {
		if _, err := svc.Join(context.Background(), meetingdom.JoinInput{InviteToken: invite.Token, DisplayName: name}); err != nil {
			t.Fatalf("join %s: %v", name, err)
		}
	}
	if invite.UsedCount != 2 {
		t.Fatalf("used count = %d, want 2", invite.UsedCount)
	}
	// Two guests through one link must not share a LiveKit identity: the
	// second one would kick the first out of the room.
	if len(livekit.identities) != 2 || livekit.identities[0] == livekit.identities[1] || !strings.HasPrefix(livekit.identities[0], "guest-") {
		t.Fatalf("identities = %v", livekit.identities)
	}
	if repo.participants[0].GuestSessionID == nil || repo.participants[1].GuestSessionID == nil || *repo.participants[0].GuestSessionID == *repo.participants[1].GuestSessionID {
		t.Fatalf("guest sessions = %v / %v", repo.participants[0].GuestSessionID, repo.participants[1].GuestSessionID)
	}
	if _, err := svc.Join(context.Background(), meetingdom.JoinInput{InviteToken: invite.Token, DisplayName: "Cid"}); !errors.Is(err, meetingdom.ErrInviteExhausted) {
		t.Fatalf("join over the limit = %v, want ErrInviteExhausted", err)
	}
	if view, err = svc.GetGuestInvite(context.Background(), invite.Token); err != nil || view.UsesLeft == nil || *view.UsesLeft != 0 {
		t.Fatalf("exhausted view = %#v, %v", view, err)
	}
}

func TestSharedLinkReturnsSeatWhenJoinFails(t *testing.T) {
	projectID, organizerID, meetingID := uuid.New(), uuid.New(), uuid.New()
	repo := &meetingRepoStub{meeting: &meetingdom.Meeting{ID: meetingID, ProjectID: projectID, CreatedBy: &organizerID, Title: "Vendor call", Status: meetingdom.MeetingScheduled, ScheduledAt: time.Now().Add(time.Hour), DurationMinutes: 60}}
	members := &memberRepoStub{member: &projectdom.ProjectMember{AccountID: organizerID, FullName: "Organizer", MemberType: "human"}}
	livekit := &liveKitStub{tokenError: errors.New("livekit unavailable")}
	svc := testService(repo, livekit, &taskRepoStub{}, members, &artifactsStub{}, &activityStub{})
	invite, err := svc.CreateInvite(context.Background(), meetingdom.CreateInviteInput{
		ProjectID: projectID, MeetingID: meetingID, ActorID: organizerID, Kind: meetingdom.InviteGuestLink, MaxUses: 5,
	})
	if err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	if _, err := svc.Join(context.Background(), meetingdom.JoinInput{InviteToken: invite.Token, DisplayName: "Ann"}); err == nil {
		t.Fatal("join succeeded without a LiveKit token")
	}
	if invite.UsedCount != 0 {
		t.Fatalf("used count after failed join = %d, want the seat returned", invite.UsedCount)
	}
	livekit.tokenError = nil
	if _, err := svc.Join(context.Background(), meetingdom.JoinInput{InviteToken: invite.Token, DisplayName: "Ann"}); err != nil {
		t.Fatalf("retry join: %v", err)
	}
	if invite.UsedCount != 1 {
		t.Fatalf("used count after retry = %d, want 1", invite.UsedCount)
	}
}

func TestCreateSharedLinkValidatesConnectionLimit(t *testing.T) {
	projectID, organizerID, meetingID := uuid.New(), uuid.New(), uuid.New()
	repo := &meetingRepoStub{meeting: &meetingdom.Meeting{ID: meetingID, ProjectID: projectID, CreatedBy: &organizerID, Title: "Vendor call", Status: meetingdom.MeetingScheduled, ScheduledAt: time.Now().Add(time.Hour), DurationMinutes: 60}}
	svc := testService(repo, &liveKitStub{}, &taskRepoStub{}, &memberRepoStub{}, &artifactsStub{}, &activityStub{})
	base := meetingdom.CreateInviteInput{ProjectID: projectID, MeetingID: meetingID, ActorID: organizerID, Kind: meetingdom.InviteGuestLink}
	over := base
	over.MaxUses = 501
	if _, err := svc.CreateInvite(context.Background(), over); !errors.Is(err, meetingdom.ErrInvalidMeeting) {
		t.Fatalf("limit above the cap = %v, want ErrInvalidMeeting", err)
	}
	invite, err := svc.CreateInvite(context.Background(), base)
	if err != nil {
		t.Fatalf("default limit: %v", err)
	}
	if invite.MaxUses == nil || *invite.MaxUses != defaultSharedLinkUses {
		t.Fatalf("default max uses = %v", invite.MaxUses)
	}
}

func TestSharedLinkParticipantLeftMatchesSessionIdentity(t *testing.T) {
	projectID, organizerID, meetingID := uuid.New(), uuid.New(), uuid.New()
	repo := &meetingRepoStub{meeting: &meetingdom.Meeting{ID: meetingID, ProjectID: projectID, CreatedBy: &organizerID, Title: "Vendor call", Status: meetingdom.MeetingScheduled, ScheduledAt: time.Now().Add(time.Hour), DurationMinutes: 60}}
	members := &memberRepoStub{member: &projectdom.ProjectMember{AccountID: organizerID, FullName: "Organizer", MemberType: "human"}}
	livekit := &liveKitStub{}
	svc := testService(repo, livekit, &taskRepoStub{}, members, &artifactsStub{}, &activityStub{})
	invite, err := svc.CreateInvite(context.Background(), meetingdom.CreateInviteInput{
		ProjectID: projectID, MeetingID: meetingID, ActorID: organizerID, Kind: meetingdom.InviteGuestLink, MaxUses: 5,
	})
	if err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	for _, name := range []string{"Ann", "Bob"} {
		if _, err := svc.Join(context.Background(), meetingdom.JoinInput{InviteToken: invite.Token, DisplayName: name}); err != nil {
			t.Fatalf("join %s: %v", name, err)
		}
	}
	repo.webhookNew = true
	if err := svc.HandleWebhook(context.Background(), meetingdom.WebhookEvent{
		ID: "left-1", Type: "participant_left", RoomName: repo.meeting.RoomName, ParticipantIdentity: livekit.identities[1],
	}); err != nil {
		t.Fatalf("HandleWebhook: %v", err)
	}
	if len(repo.left) != 1 || repo.left[0] != repo.participants[1].ID {
		t.Fatalf("left participants = %v, want only the second session", repo.left)
	}
}

func TestAttachToTaskIsIdempotentAndAddsAudioLater(t *testing.T) {
	projectID, taskID, protocolID, audioID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	markdown := "# Protocol\n\nHello"
	repo := &meetingRepoStub{meeting: &meetingdom.Meeting{ID: uuid.New(), ProjectID: projectID, ProtocolFileID: &protocolID, ProtocolMarkdown: &markdown}}
	artifacts := &artifactsStub{}
	activity := &activityStub{}
	svc := testService(repo, &liveKitStub{}, &taskRepoStub{task: &taskdom.Task{ID: taskID, ProjectID: projectID}}, &memberRepoStub{}, artifacts, activity)
	input := meetingdom.AttachInput{ProjectID: projectID, MeetingID: repo.meeting.ID, TaskID: taskID, ActorID: uuid.New()}
	if _, err := svc.AttachToTask(context.Background(), input); err != nil {
		t.Fatalf("first AttachToTask: %v", err)
	}
	repo.meeting.RecordingFileID = &audioID
	input.WithAudio = true
	attachment, err := svc.AttachToTask(context.Background(), input)
	if err != nil {
		t.Fatalf("second AttachToTask: %v", err)
	}
	if len(repo.attachments) != 1 || activity.comments != 1 {
		t.Fatalf("attachment duplicated: rows=%d comments=%d", len(repo.attachments), activity.comments)
	}
	if attachment.AudioFileID == nil || *attachment.AudioFileID != audioID || attachment.CommentID == nil {
		t.Fatalf("audio/comment additions were not persisted: %#v", attachment)
	}
	if repo.attachment != meetingdom.AttachmentReady {
		t.Fatalf("attachment status = %q", repo.attachment)
	}
}

func TestWebhookIsIdempotent(t *testing.T) {
	repo := &meetingRepoStub{meeting: &meetingdom.Meeting{Status: meetingdom.MeetingScheduled}, webhookNew: true}
	svc := testService(repo, &liveKitStub{}, &taskRepoStub{}, &memberRepoStub{}, &artifactsStub{}, &activityStub{})
	event := meetingdom.WebhookEvent{ID: "event-1", Type: "room_started", RoomName: "room-1"}
	if err := svc.HandleWebhook(context.Background(), event); err != nil {
		t.Fatalf("first webhook: %v", err)
	}
	if err := svc.HandleWebhook(context.Background(), event); err != nil {
		t.Fatalf("duplicate webhook: %v", err)
	}
	if repo.updates != 1 {
		t.Fatalf("room transition applied %d times, want once", repo.updates)
	}
}
