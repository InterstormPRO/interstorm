// Package meetingsvc implements project meeting lifecycle and integrations.
package meetingsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/config"
	activitydom "github.com/InterstormPRO/interstorm/services/api/internal/domain/activity"
	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	meetingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/meeting"
	notificationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/notification"
	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
)

// LiveKit is the server-side meeting transport used by the service.
type LiveKit interface {
	IssueAccessToken(identity, displayName, roomName string) (string, error)
	EnsureRoom(ctx context.Context, roomName string) error
	EndRoom(ctx context.Context, roomName string) error
	StartAudioRecording(ctx context.Context, roomName, objectKey string) (string, error)
	StopAudioRecording(ctx context.Context, egressID string) error
}

// Artifacts is the existing-file/task-attachment subset needed by meetings.
type Artifacts interface {
	OpenExistingObject(ctx context.Context, fileID uuid.UUID) (io.ReadCloser, int64, error)
	FinalizeRecordingObject(ctx context.Context, sourceKey, destinationKey string) error
	RegisterExistingFile(ctx context.Context, actorID uuid.UUID, fileName, contentType, storageKey string, fileSize int64) (*attachmentdom.File, error)
	AttachExistingFile(ctx context.Context, projectID, taskID, actorID, fileID uuid.UUID) (*attachmentdom.TaskAttachment, error)
	CreateExistingObject(ctx context.Context, actorID uuid.UUID, fileName, contentType, storageKey string, data []byte) (*attachmentdom.File, error)
	UpdateExistingObject(ctx context.Context, fileID uuid.UUID, contentType string, data []byte) error
	ExistingObjectDownloadURL(ctx context.Context, fileID uuid.UUID, fileName string) (string, error)
	DeleteExistingObject(ctx context.Context, fileID uuid.UUID) error
	DeleteMeetingArtifact(ctx context.Context, fileID uuid.UUID) error
}

type TaskRepository interface {
	FindTaskByID(ctx context.Context, id uuid.UUID) (*taskdom.Task, error)
}

type MemberRepository interface {
	FindMember(ctx context.Context, projectID, accountID uuid.UUID) (*projectdom.ProjectMember, error)
	FindMemberByID(ctx context.Context, memberID uuid.UUID) (*projectdom.ProjectMember, error)
}

type NotificationService interface {
	NotifyMeetingInvite(ctx context.Context, in notificationdom.NotifyMeetingInviteInput) error
}

type TaskActivity interface {
	RecordSystemCommentWithID(ctx context.Context, in taskdom.RecordActivityInput) (*activitydom.Activity, error)
	UpdateSystemComment(ctx context.Context, id, projectID uuid.UUID, content json.RawMessage) (*activitydom.Activity, error)
}

// Config contains meeting limits. LiveKit and STT credentials stay in their
// respective adapters and are never copied into API responses.
type Config struct {
	Meetings config.MeetingsConfig
}

// Shared guest links are bounded so one URL can never fill the room with an
// unknown audience.
const (
	defaultSharedLinkUses = 20
	maxSharedLinkUses     = 500
)

// Service implements meetingdom.Service.
type Service struct {
	repo          meetingdom.Repository
	livekit       LiveKit
	artifacts     Artifacts
	tasks         TaskRepository
	members       MemberRepository
	notifications NotificationService
	activity      TaskActivity
	publisher     events.RealtimeSink
	cfg           Config
	// providers resolves the admin-managed STT/LLM settings. It is nil in
	// tests and when the provider wiring is absent; every use degrades to
	// "not configured" then.
	providers *ProviderService
}

func New(repo meetingdom.Repository, livekit LiveKit, artifacts Artifacts, tasks TaskRepository, members MemberRepository, notifications NotificationService, activity TaskActivity, publisher events.RealtimeSink, cfg Config) *Service {
	return &Service{repo: repo, livekit: livekit, artifacts: artifacts, tasks: tasks, members: members, notifications: notifications, activity: activity, publisher: publisher, cfg: cfg}
}

// WithProviders attaches the admin-managed provider resolver.
func (s *Service) WithProviders(p *ProviderService) *Service {
	s.providers = p
	return s
}

func (s *Service) enabled() error {
	if !s.cfg.Meetings.Enabled {
		return meetingdom.ErrMeetingsDisabled
	}
	return nil
}

func (s *Service) Capabilities(ctx context.Context, _ uuid.UUID, _ uuid.UUID) (meetingdom.Capabilities, error) {
	// Without the provider resolver both flags stay false, which is exactly
	// what the pages need to explain a disabled button.
	sttReady, llmReady := false, false
	if s.providers != nil {
		sttReady, llmReady = s.providers.STTReady(ctx), s.providers.LLMReady(ctx)
	}
	return meetingdom.Capabilities{
		Enabled: s.cfg.Meetings.Enabled, RecordingEnabled: s.cfg.Meetings.Enabled,
		TranscriptionEnabled: s.cfg.Meetings.Enabled,
		STTReady:             sttReady, LLMReady: llmReady,
	}, nil
}

func (s *Service) Create(ctx context.Context, in meetingdom.CreateMeetingInput) (*meetingdom.Meeting, error) {
	if err := s.enabled(); err != nil {
		return nil, err
	}
	title := strings.TrimSpace(in.Title)
	if title == "" || len(title) > 200 {
		return nil, meetingdom.ErrInvalidMeeting
	}
	duration := in.DurationMinutes
	if duration == 0 {
		duration = 60
	}
	if duration < 5 || duration > s.cfg.Meetings.MaxDurationMinutes {
		return nil, meetingdom.ErrInvalidMeeting
	}
	if in.SourceTaskID != nil {
		task, err := s.tasks.FindTaskByID(ctx, *in.SourceTaskID)
		if err != nil || task.ProjectID != in.ProjectID {
			return nil, meetingdom.ErrSourceTaskInvalid
		}
	}
	now := time.Now()
	scheduled := now
	if in.ScheduledAt != nil {
		scheduled = in.ScheduledAt.UTC()
	}
	m := &meetingdom.Meeting{
		ID: uuid.New(), ProjectID: in.ProjectID, Title: title, Description: strings.TrimSpace(in.Description),
		ScheduledAt: scheduled, DurationMinutes: duration, SourceTaskID: in.SourceTaskID, CreatedBy: &in.ActorID,
		RoomName: "meeting-" + uuid.NewString(), Status: meetingdom.MeetingScheduled,
		RecordingStatus: meetingdom.RecordingIdle, TranscriptionStatus: meetingdom.TranscriptionPending,
		ProtocolAttachmentStatus: meetingdom.AttachmentPending,
		// No protocol was asked for yet: the column is NOT NULL behind a check
		// constraint that only accepts the enumerated states, so an empty
		// string fails the insert.
		ProtocolGenerationStatus: meetingdom.ProtocolGenerationNone,
		TranscriptSegments:       []meetingdom.TranscriptSegment{},
		CreatedAt:                now, UpdatedAt: now,
	}
	if err := s.repo.Create(ctx, m); err != nil {
		return nil, err
	}
	s.addOrganizerInvite(ctx, m, in.ActorID)
	s.publish(ctx, m, events.TopicMeetingCreated, in.ActorID, nil)
	return m, nil
}

// addOrganizerInvite records the organizer as an accepted member of the meeting
// they just created. It writes a meeting_invites row and deliberately not a
// meeting_participants row: StartRecording treats any participant whose left_at
// is NULL as somebody in the room, so a pre-created participant would make every
// fresh meeting look occupied and allow recording an empty room. No notification
// is sent — that would be the organizer mailing themselves.
//
// A failure here is not fatal and is not surfaced: the meeting exists, and the
// cross-project feed still picks it up through created_by. An account that
// reaches the project through a role rather than a project_members row simply
// gets no invite row.
func (s *Service) addOrganizerInvite(ctx context.Context, m *meetingdom.Meeting, actorID uuid.UUID) {
	if s.members == nil {
		return
	}
	member, err := s.members.FindMember(ctx, m.ProjectID, actorID)
	if err != nil || member == nil || member.MemberType != "human" {
		return
	}
	now := time.Now()
	invite := &meetingdom.MeetingInvite{
		ID: uuid.New(), MeetingID: m.ID, Kind: meetingdom.InviteMember, MemberID: &member.ID,
		Status: meetingdom.InviteAccepted, RespondedAt: &now, CreatedBy: &actorID, CreatedAt: now,
	}
	_ = s.repo.CreateInvite(ctx, invite)
}

func (s *Service) Update(ctx context.Context, projectID, meetingID, actorID uuid.UUID, in meetingdom.UpdateMeetingInput) (*meetingdom.Meeting, error) {
	if err := s.enabled(); err != nil {
		return nil, err
	}
	m, err := s.repo.FindByID(ctx, projectID, meetingID)
	if err != nil {
		return nil, err
	}
	if m.Status != meetingdom.MeetingScheduled {
		return nil, meetingdom.ErrInvalidMeeting
	}
	if in.Title != nil {
		title := strings.TrimSpace(*in.Title)
		if title == "" || len(title) > 200 {
			return nil, meetingdom.ErrInvalidMeeting
		}
		m.Title = title
	}
	if in.Description != nil {
		m.Description = strings.TrimSpace(*in.Description)
	}
	if in.ScheduledAt != nil {
		m.ScheduledAt = in.ScheduledAt.UTC()
	}
	if in.DurationMinutes != nil {
		if *in.DurationMinutes < 5 || *in.DurationMinutes > s.cfg.Meetings.MaxDurationMinutes {
			return nil, meetingdom.ErrInvalidMeeting
		}
		m.DurationMinutes = *in.DurationMinutes
	}
	if in.SourceTaskID != nil {
		if *in.SourceTaskID != nil {
			// Same project check as Create: a meeting may only hang off a task
			// its own project can see.
			task, err := s.tasks.FindTaskByID(ctx, **in.SourceTaskID)
			if err != nil || task.ProjectID != projectID {
				return nil, meetingdom.ErrSourceTaskInvalid
			}
		}
		m.SourceTaskID = *in.SourceTaskID
	}
	if err := s.repo.Update(ctx, m); err != nil {
		return nil, err
	}
	s.publish(ctx, m, events.TopicMeetingUpdated, actorID, nil)
	return m, nil
}

func (s *Service) Cancel(ctx context.Context, projectID, meetingID, actorID uuid.UUID) error {
	if err := s.enabled(); err != nil {
		return err
	}
	m, err := s.repo.FindByID(ctx, projectID, meetingID)
	if err != nil {
		return err
	}
	if m.Status == meetingdom.MeetingCancelled || m.Status == meetingdom.MeetingEnded {
		return nil
	}
	if m.Status == meetingdom.MeetingLive {
		if err := s.livekit.EndRoom(ctx, m.RoomName); err != nil {
			return err
		}
	}
	m.Status = meetingdom.MeetingCancelled
	if err := s.repo.Update(ctx, m); err != nil {
		return err
	}
	s.publish(ctx, m, events.TopicMeetingUpdated, actorID, nil)
	return nil
}

func (s *Service) Get(ctx context.Context, projectID, meetingID uuid.UUID) (*meetingdom.Meeting, error) {
	return s.repo.FindByID(ctx, projectID, meetingID)
}

func (s *Service) List(ctx context.Context, projectID uuid.UUID, filter string, sourceTaskID *uuid.UUID, limit int, cursor *time.Time, cursorID *uuid.UUID) ([]*meetingdom.Meeting, error) {
	if sourceTaskID != nil {
		task, err := s.tasks.FindTaskByID(ctx, *sourceTaskID)
		if err != nil || task.ProjectID != projectID {
			return nil, meetingdom.ErrSourceTaskInvalid
		}
	}
	return s.repo.List(ctx, projectID, filter, sourceTaskID, limit, cursor, cursorID)
}

// ListForAccount is the home-page calendar feed: one query across every project
// the account belongs to, ordered forward in time inside [from, to).
func (s *Service) ListForAccount(ctx context.Context, accountID uuid.UUID, from, to time.Time, limit int, cursor *time.Time, cursorID *uuid.UUID) ([]*meetingdom.Meeting, error) {
	if !s.cfg.Meetings.Enabled {
		// Disabled meetings are an empty calendar, not an error: the home page
		// has no retry or setting the user could reach from a failure state.
		return []*meetingdom.Meeting{}, nil
	}
	if accountID == uuid.Nil || !to.After(from) {
		return nil, meetingdom.ErrInvalidMeeting
	}
	return s.repo.ListForAccount(ctx, accountID, from, to, limit, cursor, cursorID)
}

func (s *Service) ListParticipants(ctx context.Context, projectID, meetingID uuid.UUID) ([]*meetingdom.MeetingParticipant, error) {
	if _, err := s.repo.FindByID(ctx, projectID, meetingID); err != nil {
		return nil, err
	}
	return s.repo.ListParticipants(ctx, meetingID)
}

func (s *Service) ListProtocolAttachments(ctx context.Context, projectID, meetingID uuid.UUID) ([]*meetingdom.ProtocolAttachment, error) {
	if _, err := s.repo.FindByID(ctx, projectID, meetingID); err != nil {
		return nil, err
	}
	return s.repo.ListProtocolAttachments(ctx, meetingID)
}

func (s *Service) Delete(ctx context.Context, projectID, meetingID, actorID uuid.UUID) error {
	if err := s.enabled(); err != nil {
		return err
	}
	m, err := s.repo.FindByID(ctx, projectID, meetingID)
	if err != nil {
		return err
	}
	if err := s.requireOrganizer(m, actorID); err != nil {
		return err
	}
	if m.Status == meetingdom.MeetingLive {
		if m.EgressID != nil && (m.RecordingStatus == meetingdom.RecordingRecording || m.RecordingStatus == meetingdom.RecordingStarting) {
			_ = s.livekit.StopAudioRecording(ctx, *m.EgressID)
		}
		_ = s.livekit.EndRoom(ctx, m.RoomName)
	}
	if m.ProtocolFileID != nil {
		if err := s.artifacts.DeleteMeetingArtifact(ctx, *m.ProtocolFileID); err != nil {
			return err
		}
	}
	if m.RecordingFileID != nil {
		if err := s.artifacts.DeleteMeetingArtifact(ctx, *m.RecordingFileID); err != nil {
			return err
		}
	}
	if err := s.repo.SoftDelete(ctx, projectID, meetingID); err != nil {
		return err
	}
	s.publish(ctx, m, events.TopicMeetingUpdated, actorID, nil)
	return nil
}

func (s *Service) Join(ctx context.Context, in meetingdom.JoinInput) (*meetingdom.JoinResult, error) {
	if err := s.enabled(); err != nil {
		return nil, err
	}
	if in.InviteToken != "" {
		return s.joinGuest(ctx, in)
	}
	m, err := s.repo.FindByID(ctx, in.ProjectID, in.MeetingID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureJoinable(m); err != nil {
		return nil, err
	}
	member, err := s.members.FindMember(ctx, in.ProjectID, in.ActorID)
	if err != nil {
		return nil, err
	}
	displayName := strings.TrimSpace(in.DisplayName)
	if displayName == "" {
		displayName = member.DisplayName()
	}
	accountID := in.ActorID
	return s.joinRoom(ctx, m, &meetingdom.MeetingParticipant{
		ID: uuid.New(), MeetingID: m.ID, AccountID: &accountID,
		Role: meetingdom.ParticipantRole(memberRole(m, in.ActorID)),
	}, displayName)
}

func (s *Service) joinGuest(ctx context.Context, in meetingdom.JoinInput) (*meetingdom.JoinResult, error) {
	invite, err := s.guestInvite(ctx, in.InviteToken)
	if err != nil {
		return nil, err
	}
	m, err := s.repo.FindByIDUnscoped(ctx, invite.MeetingID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureJoinable(m); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.DisplayName)
	if invite.Kind == meetingdom.InviteGuestLink {
		// A shared link has no invited name, so each guest types their own.
		if name == "" || len(name) > 120 {
			return nil, meetingdom.ErrInvalidMeeting
		}
		// The seat is an online slot: it is taken together with the participant
		// row, so two simultaneous joins cannot overshoot the limit, and it is
		// freed when the participant_left webhook sets left_at.
		session := uuid.New()
		participantID := uuid.New()
		now := time.Now()
		seat, err := s.repo.ReserveInviteSeat(ctx, invite.ID, &meetingdom.MeetingParticipant{
			ID: participantID, MeetingID: m.ID, InviteID: &invite.ID, GuestSessionID: &session,
			DisplayName: name, Role: meetingdom.ParticipantGuest, JoinedAt: &now, CreatedAt: now, UpdatedAt: now,
		})
		if err != nil {
			return nil, err
		}
		result, err := s.joinRoom(ctx, m, seat, name)
		if err != nil {
			// The seat is only worth keeping if the guest actually joined.
			_ = s.repo.CancelSeatReservation(ctx, invite.ID, seat.ID)
			return nil, err
		}
		return result, nil
	}
	if name == "" && invite.GuestName != nil {
		name = *invite.GuestName
	}
	if name == "" || len(name) > 120 {
		return nil, meetingdom.ErrInvalidMeeting
	}
	result, err := s.joinRoom(ctx, m, &meetingdom.MeetingParticipant{
		ID: uuid.New(), MeetingID: m.ID, InviteID: &invite.ID, DisplayName: name,
		Role: meetingdom.ParticipantGuest, JoinedAt: timePtr(time.Now()),
	}, name)
	if err != nil {
		return nil, err
	}
	if invite.Status != meetingdom.InviteAccepted {
		invite.Status = meetingdom.InviteAccepted
		invite.RespondedAt = timePtr(time.Now())
		if err := s.repo.UpdateInvite(ctx, invite); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// joinRoom issues the LiveKit token for an already-reserved participant. A
// participant whose row is nil (project members) is upserted here; a guest
// seat was inserted by ReserveInviteSeat before the token is minted. Joining a
// meeting whose recording is already running is allowed: the room shows the
// recording badge, and that is the notice.
func (s *Service) joinRoom(ctx context.Context, m *meetingdom.Meeting, participant *meetingdom.MeetingParticipant, displayName string) (*meetingdom.JoinResult, error) {
	recording := m.RecordingStatus == meetingdom.RecordingStarting || m.RecordingStatus == meetingdom.RecordingRecording
	now := time.Now()
	identity := "guest-" + participant.ID.String()
	if participant.AccountID != nil {
		identity = participant.AccountID.String()
	} else if participant.GuestSessionID != nil {
		// Reusing the invite id would disconnect every guest who came
		// through the same shared link, so each session gets its own.
		identity = "guest-" + participant.GuestSessionID.String()
	} else if participant.InviteID != nil {
		identity = "guest-" + participant.InviteID.String()
	}
	if err := s.livekit.EnsureRoom(ctx, m.RoomName); err != nil {
		return nil, err
	}
	token, err := s.livekit.IssueAccessToken(identity, displayName, m.RoomName)
	if err != nil {
		return nil, err
	}
	participant.DisplayName = displayName
	participant.JoinedAt = &now
	if participant.CreatedAt.IsZero() {
		participant.CreatedAt = now
	}
	participant.UpdatedAt = now
	// Upserting a reserved seat refreshes the same row (the guest-session
	// conflict target), which keeps the seat count unchanged.
	if _, err := s.repo.UpsertParticipant(ctx, participant); err != nil {
		return nil, err
	}
	if m.Status != meetingdom.MeetingLive {
		m.Status = meetingdom.MeetingLive
		m.ActualStartedAt = &now
		if err := s.repo.Update(ctx, m); err != nil {
			return nil, err
		}
		s.publish(ctx, m, events.TopicMeetingUpdated, uuid.Nil, nil)
	}
	return &meetingdom.JoinResult{Token: token, ServerURL: s.cfg.Meetings.LiveKitPublicURL, RoomName: m.RoomName, RecordingActive: recording}, nil
}

func (s *Service) End(ctx context.Context, projectID, meetingID, actorID uuid.UUID) error {
	if err := s.enabled(); err != nil {
		return err
	}
	m, err := s.repo.FindByID(ctx, projectID, meetingID)
	if err != nil {
		return err
	}
	if err := s.requireOrganizer(m, actorID); err != nil {
		return err
	}
	return s.endMeeting(ctx, m, actorID)
}

func (s *Service) endMeeting(ctx context.Context, m *meetingdom.Meeting, actorID uuid.UUID) error {
	if m.Status == meetingdom.MeetingEnded || m.Status == meetingdom.MeetingCancelled {
		return nil
	}
	var stopErr error
	if m.EgressID != nil && (m.RecordingStatus == meetingdom.RecordingRecording || m.RecordingStatus == meetingdom.RecordingStarting) {
		m.RecordingStatus = meetingdom.RecordingProcessing
		if err := s.repo.Update(ctx, m); err != nil {
			return err
		}
		stopErr = s.livekit.StopAudioRecording(ctx, *m.EgressID)
	}
	now := time.Now()
	m.Status = meetingdom.MeetingEnded
	m.ActualEndedAt = &now
	if err := s.repo.Update(ctx, m); err != nil {
		return err
	}
	roomErr := s.livekit.EndRoom(ctx, m.RoomName)
	s.publish(ctx, m, events.TopicMeetingEnded, actorID, nil)
	return errors.Join(stopErr, roomErr)
}

// StartRecording opens an audio egress for the room. Anyone the project lets
// manage meetings may start it — the route already requires meetings:write —
// so recording is not the organizer's private decision.
func (s *Service) StartRecording(ctx context.Context, projectID, meetingID, actorID uuid.UUID) (*meetingdom.Meeting, error) {
	if err := s.enabled(); err != nil {
		return nil, err
	}
	m, err := s.repo.FindByID(ctx, projectID, meetingID)
	if err != nil {
		return nil, err
	}
	if m.Status != meetingdom.MeetingLive {
		return nil, meetingdom.ErrMeetingNotLive
	}
	if m.RecordingStatus != meetingdom.RecordingIdle && m.RecordingStatus != meetingdom.RecordingFailed {
		return nil, meetingdom.ErrInvalidMeeting
	}
	participants, err := s.repo.ListParticipants(ctx, m.ID)
	if err != nil {
		return nil, err
	}
	// An empty room still produces audio, a transcription and a protocol, so
	// it is refused before the spend rather than after it.
	inRoom := false
	for _, p := range participants {
		if p.LeftAt == nil {
			inRoom = true
			break
		}
	}
	if !inRoom {
		return nil, meetingdom.ErrNoActiveParticipant
	}
	now := time.Now()
	m.RecordingStatus = meetingdom.RecordingStarting
	m.RecordingStartedBy = &actorID
	m.RecordingStartedAt = &now
	m.LastError = nil
	if err := s.repo.Update(ctx, m); err != nil {
		return nil, err
	}
	// Egress v1.15 cannot expand an egress-ID placeholder. Upload to a unique
	// staging key and finalize it under the server-assigned Egress ID when the
	// signed egress_ended webhook arrives.
	objectKey := fmt.Sprintf("meetings/%s/%s/recording-%s.ogg", m.ProjectID, m.ID, uuid.NewString())
	egressID, err := s.livekit.StartAudioRecording(ctx, m.RoomName, objectKey)
	if err != nil {
		m.RecordingStatus = meetingdom.RecordingFailed
		reason := err.Error()
		m.LastError = &reason
		_ = s.repo.Update(ctx, m)
		s.publish(ctx, m, events.TopicMeetingRecording, actorID, nil)
		return nil, err
	}
	// Egress webhooks may arrive before StartRoomCompositeEgress returns. Reload
	// before persisting the ID so the request cannot overwrite a newer webhook
	// transition (for example recording or failed) with its stale starting state.
	m, err = s.repo.FindByID(ctx, projectID, meetingID)
	if err != nil {
		_ = s.livekit.StopAudioRecording(ctx, egressID)
		return nil, err
	}
	if m.EgressID == nil {
		m.EgressID = &egressID
	}
	if err := s.repo.Update(ctx, m); err != nil {
		_ = s.livekit.StopAudioRecording(ctx, egressID)
		return nil, err
	}
	s.publish(ctx, m, events.TopicMeetingRecording, actorID, nil)
	return m, nil
}

func (s *Service) StopRecording(ctx context.Context, projectID, meetingID, actorID uuid.UUID) (*meetingdom.Meeting, error) {
	if err := s.enabled(); err != nil {
		return nil, err
	}
	m, err := s.repo.FindByID(ctx, projectID, meetingID)
	if err != nil {
		return nil, err
	}
	if m.EgressID == nil || (m.RecordingStatus != meetingdom.RecordingStarting && m.RecordingStatus != meetingdom.RecordingRecording) {
		return nil, meetingdom.ErrRecordingNotActive
	}
	m.RecordingStatus = meetingdom.RecordingProcessing
	if err := s.repo.Update(ctx, m); err != nil {
		return nil, err
	}
	if err := s.livekit.StopAudioRecording(ctx, *m.EgressID); err != nil {
		m.RecordingStatus = meetingdom.RecordingFailed
		reason := err.Error()
		m.LastError = &reason
		_ = s.repo.Update(ctx, m)
		s.publish(ctx, m, events.TopicMeetingRecording, actorID, nil)
		return nil, err
	}
	s.publish(ctx, m, events.TopicMeetingRecording, actorID, nil)
	return m, nil
}

func (s *Service) GetTranscript(ctx context.Context, projectID, meetingID uuid.UUID) (string, []meetingdom.TranscriptSegment, error) {
	m, err := s.repo.FindByID(ctx, projectID, meetingID)
	if err != nil {
		return "", nil, err
	}
	if m.TranscriptionStatus != meetingdom.TranscriptionReady || m.TranscriptText == nil {
		return "", nil, meetingdom.ErrProtocolNotReady
	}
	return *m.TranscriptText, m.TranscriptSegments, nil
}

func (s *Service) GetProtocol(ctx context.Context, projectID, meetingID uuid.UUID) (string, error) {
	m, err := s.repo.FindByID(ctx, projectID, meetingID)
	if err != nil {
		return "", err
	}
	if m.ProtocolMarkdown == nil {
		return "", meetingdom.ErrProtocolNotReady
	}
	return *m.ProtocolMarkdown, nil
}

func (s *Service) UpdateProtocol(ctx context.Context, projectID, meetingID, actorID uuid.UUID, markdown string) (*meetingdom.Meeting, error) {
	if err := s.enabled(); err != nil {
		return nil, err
	}
	markdown = strings.TrimSpace(markdown)
	if markdown == "" || len(markdown) > 2*1024*1024 {
		return nil, meetingdom.ErrProtocolNotReady
	}
	m, err := s.repo.FindByID(ctx, projectID, meetingID)
	if err != nil {
		return nil, err
	}
	if m.TranscriptionStatus != meetingdom.TranscriptionReady {
		return nil, meetingdom.ErrProtocolNotReady
	}
	if err := s.ensureProtocolFile(ctx, m, markdown, actorID); err != nil {
		return nil, err
	}
	m.ProtocolMarkdown = &markdown
	if err := s.repo.Update(ctx, m); err != nil {
		return nil, err
	}
	attachments, err := s.repo.ListProtocolAttachments(ctx, m.ID)
	if err != nil {
		return nil, err
	}
	content, _ := json.Marshal(map[string]any{"text": protocolCommentText(m, markdown)})
	for _, a := range attachments {
		if a.CommentID == nil {
			continue
		}
		if _, err := s.activity.UpdateSystemComment(ctx, *a.CommentID, projectID, content); err != nil {
			return nil, err
		}
	}
	s.publish(ctx, m, events.TopicMeetingUpdated, actorID, nil)
	return m, nil
}

func (s *Service) ensureProtocolFile(ctx context.Context, m *meetingdom.Meeting, markdown string, actorID uuid.UUID) error {
	data := []byte(markdown)
	if m.ProtocolFileID != nil {
		return s.artifacts.UpdateExistingObject(ctx, *m.ProtocolFileID, "text/markdown; charset=utf-8", data)
	}
	key := fmt.Sprintf("meetings/%s/%s/protocol.md", m.ProjectID, m.ID)
	file, err := s.artifacts.CreateExistingObject(ctx, actorID, "meeting-protocol.md", "text/markdown; charset=utf-8", key, data)
	if err != nil {
		return err
	}
	if err := s.repo.SetProtocolFile(ctx, m.ID, file.ID); err != nil {
		return err
	}
	m.ProtocolFileID = &file.ID
	return nil
}

func (s *Service) AttachToTask(ctx context.Context, in meetingdom.AttachInput) (*meetingdom.ProtocolAttachment, error) {
	if err := s.enabled(); err != nil {
		return nil, err
	}
	m, err := s.repo.FindByID(ctx, in.ProjectID, in.MeetingID)
	if err != nil {
		return nil, err
	}
	if m.ProtocolMarkdown == nil || m.ProtocolFileID == nil {
		return nil, meetingdom.ErrProtocolNotReady
	}
	task, err := s.tasks.FindTaskByID(ctx, in.TaskID)
	if err != nil {
		return nil, err
	}
	if task.ProjectID != in.ProjectID {
		return nil, meetingdom.ErrSourceTaskInvalid
	}
	audioID := m.RecordingFileID
	if !in.WithAudio {
		audioID = nil
	}
	now := time.Now()
	attachment, created, err := s.repo.CreateProtocolAttachment(ctx, &meetingdom.ProtocolAttachment{
		ID: uuid.New(), MeetingID: m.ID, ProjectID: m.ProjectID, TaskID: in.TaskID,
		ProtocolFileID: *m.ProtocolFileID, AudioFileID: audioID, AttachedBy: &in.ActorID, CreatedAt: now,
	})
	if err != nil {
		return nil, err
	}
	if !created && attachment.CommentID != nil && !in.WithAudio {
		if err := s.repo.SetAttachmentStatus(ctx, m.ID, meetingdom.AttachmentReady); err != nil {
			return nil, err
		}
		m.ProtocolAttachmentStatus = meetingdom.AttachmentReady
		s.publish(ctx, m, events.TopicMeetingProtocolAttached, in.ActorID, &in.TaskID)
		return attachment, nil
	}
	if _, err := s.artifacts.AttachExistingFile(ctx, in.ProjectID, in.TaskID, in.ActorID, *m.ProtocolFileID); err != nil {
		return nil, err
	}
	if audioID != nil {
		if _, err := s.artifacts.AttachExistingFile(ctx, in.ProjectID, in.TaskID, in.ActorID, *audioID); err != nil {
			return nil, err
		}
	}
	if attachment.CommentID == nil {
		content, _ := json.Marshal(map[string]any{"text": protocolCommentText(m, *m.ProtocolMarkdown)})
		comment, err := s.activity.RecordSystemCommentWithID(ctx, taskdom.RecordActivityInput{
			TaskID: in.TaskID, ProjectID: in.ProjectID, Origin: taskdom.OriginSystem, Content: content,
		})
		if err != nil {
			return nil, err
		}
		attachment.CommentID = &comment.ID
	}
	// Persist audio/comment additions even when the meeting/task row already
	// existed; the unique key keeps repeated attachment calls idempotent.
	attachment, _, err = s.repo.CreateProtocolAttachment(ctx, attachment)
	if err != nil {
		return nil, err
	}
	if err := s.repo.SetAttachmentStatus(ctx, m.ID, meetingdom.AttachmentReady); err != nil {
		return nil, err
	}
	s.publish(ctx, m, events.TopicMeetingProtocolAttached, in.ActorID, &in.TaskID)
	return attachment, nil
}

func (s *Service) ArtifactDownloadURL(ctx context.Context, projectID, meetingID uuid.UUID, kind string) (string, error) {
	m, err := s.repo.FindByID(ctx, projectID, meetingID)
	if err != nil {
		return "", err
	}
	var fileID *uuid.UUID
	var name string
	switch kind {
	case "audio":
		fileID, name = m.RecordingFileID, "meeting-audio.ogg"
	case "protocol":
		fileID, name = m.ProtocolFileID, "meeting-protocol.md"
	default:
		return "", meetingdom.ErrInvalidMeeting
	}
	if fileID == nil {
		return "", meetingdom.ErrProtocolNotReady
	}
	return s.artifacts.ExistingObjectDownloadURL(ctx, *fileID, name)
}

func (s *Service) ListInvites(ctx context.Context, projectID, meetingID, actorID uuid.UUID) ([]*meetingdom.MeetingInvite, error) {
	if _, err := s.repo.FindByID(ctx, projectID, meetingID); err != nil {
		return nil, err
	}
	invites, err := s.repo.ListInvites(ctx, meetingID)
	if err != nil {
		return nil, err
	}
	for _, invite := range invites {
		if invite.Kind == meetingdom.InviteGuestLink {
			// ActiveCount is what the connection limit applies to, so the
			// invite list shows live occupancy rather than lifetime joins.
			active, err := s.repo.CountActiveInviteParticipants(ctx, invite.ID)
			if err != nil {
				return nil, err
			}
			invite.ActiveCount = active
			continue
		}
		if invite.Kind != meetingdom.InviteMember || invite.MemberID == nil {
			continue
		}
		member, err := s.members.FindMemberByID(ctx, *invite.MemberID)
		if err != nil {
			continue
		}
		invite.MemberName = member.FullName
		if invite.MemberName == "" {
			invite.MemberName = member.Username
		}
		invite.CanRespond = member.AccountID == actorID && invite.Status != meetingdom.InviteRevoked
	}
	return invites, nil
}

func (s *Service) CreateInvite(ctx context.Context, in meetingdom.CreateInviteInput) (*meetingdom.MeetingInvite, error) {
	if err := s.enabled(); err != nil {
		return nil, err
	}
	m, err := s.repo.FindByID(ctx, in.ProjectID, in.MeetingID)
	if err != nil {
		return nil, err
	}
	if m.Status == meetingdom.MeetingEnded || m.Status == meetingdom.MeetingCancelled {
		return nil, meetingdom.ErrMeetingEnded
	}
	now := time.Now()
	invite := &meetingdom.MeetingInvite{ID: uuid.New(), MeetingID: m.ID, Kind: in.Kind, Status: meetingdom.InviteInvited, CreatedBy: &in.ActorID, CreatedAt: now}
	switch in.Kind {
	case meetingdom.InviteMember:
		if in.MemberID == nil {
			return nil, meetingdom.ErrInvalidMeeting
		}
		member, err := s.members.FindMemberByID(ctx, *in.MemberID)
		if err != nil || member.ProjectID != in.ProjectID || member.MemberType != "human" {
			return nil, meetingdom.ErrInvalidMeeting
		}
		invite.MemberID = in.MemberID
	case meetingdom.InviteGuest:
		name := strings.TrimSpace(in.GuestName)
		if name == "" || len(name) > 120 {
			return nil, meetingdom.ErrInvalidMeeting
		}
		token, err := newGuestToken()
		if err != nil {
			return nil, err
		}
		hash := hashToken(token)
		expires := guestLinkExpiry(now, m)
		invite.GuestName, invite.TokenHash, invite.ExpiresAt, invite.Token = &name, &hash, &expires, token
		if email := strings.TrimSpace(in.GuestEmail); email != "" {
			invite.GuestEmail = &email
		}
	case meetingdom.InviteGuestLink:
		label := strings.TrimSpace(in.Label)
		if len(label) > 120 {
			return nil, meetingdom.ErrInvalidMeeting
		}
		maxUses := in.MaxUses
		if maxUses == 0 {
			maxUses = defaultSharedLinkUses
		}
		if maxUses < 1 || maxUses > maxSharedLinkUses {
			return nil, meetingdom.ErrInvalidMeeting
		}
		token, err := newGuestToken()
		if err != nil {
			return nil, err
		}
		hash := hashToken(token)
		expires := guestLinkExpiry(now, m)
		invite.Label, invite.TokenHash, invite.MaxUses, invite.ExpiresAt, invite.Token = label, &hash, &maxUses, &expires, token
	default:
		return nil, meetingdom.ErrInvalidMeeting
	}
	existing, err := s.repo.ListInvites(ctx, m.ID)
	if err != nil {
		return nil, err
	}
	for _, old := range existing {
		if old.Status == meetingdom.InviteRevoked {
			continue
		}
		if invite.MemberID != nil && old.MemberID != nil && *old.MemberID == *invite.MemberID {
			return nil, meetingdom.ErrInvalidMeeting
		}
		if invite.GuestEmail != nil && old.GuestEmail != nil && strings.EqualFold(*invite.GuestEmail, *old.GuestEmail) {
			return nil, meetingdom.ErrInvalidMeeting
		}
	}
	if err := s.repo.CreateInvite(ctx, invite); err != nil {
		return nil, err
	}
	if invite.Kind == meetingdom.InviteMember && s.notifications != nil {
		if err := s.notifications.NotifyMeetingInvite(ctx, notificationdom.NotifyMeetingInviteInput{
			MeetingID: m.ID, ProjectID: in.ProjectID, RecipientMemberID: *invite.MemberID, ActorID: in.ActorID,
		}); err != nil {
			return nil, err
		}
	}
	return invite, nil
}

func (s *Service) RevokeInvite(ctx context.Context, projectID, meetingID, inviteID, actorID uuid.UUID) error {
	if err := s.enabled(); err != nil {
		return err
	}
	if _, err := s.repo.FindByID(ctx, projectID, meetingID); err != nil {
		return err
	}
	invite, err := s.repo.FindInviteByID(ctx, meetingID, inviteID)
	if err != nil {
		return err
	}
	invite.Status = meetingdom.InviteRevoked
	invite.RespondedAt = timePtr(time.Now())
	return s.repo.UpdateInvite(ctx, invite)
}

func (s *Service) RespondToInvite(ctx context.Context, projectID, meetingID, inviteID, actorID uuid.UUID, accept bool) error {
	if err := s.enabled(); err != nil {
		return err
	}
	m, err := s.repo.FindByID(ctx, projectID, meetingID)
	if err != nil {
		return err
	}
	invite, err := s.repo.FindInviteByID(ctx, meetingID, inviteID)
	if err != nil {
		return err
	}
	if invite.Kind != meetingdom.InviteMember || invite.MemberID == nil {
		return meetingdom.ErrInviteInvalid
	}
	member, err := s.members.FindMemberByID(ctx, *invite.MemberID)
	if err != nil || member.AccountID != actorID || member.ProjectID != projectID {
		return meetingdom.ErrInviteInvalid
	}
	if invite.Status == meetingdom.InviteRevoked {
		return meetingdom.ErrInviteInvalid
	}
	invite.Status = meetingdom.InviteDeclined
	if accept {
		invite.Status = meetingdom.InviteAccepted
	}
	invite.RespondedAt = timePtr(time.Now())
	if err := s.repo.UpdateInvite(ctx, invite); err != nil {
		return err
	}
	s.publish(ctx, m, events.TopicMeetingInviteResponse, actorID, nil)
	return nil
}

func (s *Service) GetGuestInvite(ctx context.Context, token string) (*meetingdom.GuestInviteView, error) {
	if strings.TrimSpace(token) == "" {
		return nil, meetingdom.ErrInviteInvalid
	}
	// The guest page owns this link, so an expired, revoked, or declined
	// invitation must describe its own state instead of collapsing into one
	// "not valid" error. Unknown tokens still fail closed.
	invite, err := s.repo.FindGuestInviteByTokenHash(ctx, hashToken(token))
	if err != nil {
		return nil, meetingdom.ErrInviteInvalid
	}
	m, err := s.repo.FindByIDUnscoped(ctx, invite.MeetingID)
	if err != nil {
		return nil, err
	}
	organizer := "Organizer"
	if m.CreatedBy != nil {
		if member, err := s.members.FindMember(ctx, m.ProjectID, *m.CreatedBy); err == nil && member != nil {
			organizer = member.DisplayName()
		}
	}
	name := ""
	if invite.GuestName != nil {
		name = *invite.GuestName
	}
	view := &meetingdom.GuestInviteView{Title: m.Title, ScheduledAt: m.ScheduledAt, Duration: m.DurationMinutes, Organizer: organizer, GuestName: name, Status: string(invite.Status), MeetingStatus: string(m.Status), ExpiresAt: invite.ExpiresAt, Live: m.Status == meetingdom.MeetingLive, RecordingActive: m.RecordingStatus == meetingdom.RecordingStarting || m.RecordingStatus == meetingdom.RecordingRecording}
	if invite.Kind == meetingdom.InviteGuestLink {
		// The limit counts simultaneous connections, so the guest page shows
		// the seats free right now, not the lifetime join statistic.
		left := 0
		if invite.MaxUses != nil {
			occupied := invite.UsedCount
			if active, err := s.repo.CountActiveInviteParticipants(ctx, invite.ID); err == nil {
				occupied = active
			}
			left = max(*invite.MaxUses-occupied, 0)
		}
		view.IsShared, view.UsesLeft = true, &left
	}
	return view, nil
}

func (s *Service) HandleWebhook(ctx context.Context, event meetingdom.WebhookEvent) (err error) {
	if event.ID == "" {
		return meetingdom.ErrInvalidMeeting
	}
	created, err := s.repo.MarkWebhookEvent(ctx, event.ID, event.Type)
	if err != nil {
		return err
	}
	if !created {
		return nil
	}
	// A transient storage/database failure must not turn a retryable webhook
	// into a permanently handled no-op. Successful transitions keep the row.
	defer func() {
		if err != nil {
			_ = s.repo.ForgetWebhookEvent(ctx, event.ID)
		}
	}()
	var m *meetingdom.Meeting
	if strings.HasPrefix(event.Type, "egress_") && event.EgressID != "" {
		m, err = s.repo.FindMeetingByEgress(ctx, event.EgressID)
		if errors.Is(err, meetingdom.ErrMeetingNotFound) && event.RoomName != "" {
			m, err = s.repo.FindMeetingByRoom(ctx, event.RoomName)
		}
	} else {
		m, err = s.repo.FindMeetingByRoom(ctx, event.RoomName)
	}
	if err != nil {
		return err
	}
	switch event.Type {
	case "room_started":
		if m.Status == meetingdom.MeetingScheduled {
			m.Status = meetingdom.MeetingLive
			now := time.Now()
			m.ActualStartedAt = &now
			if err := s.repo.Update(ctx, m); err != nil {
				return err
			}
			s.publish(ctx, m, events.TopicMeetingUpdated, uuid.Nil, nil)
		}
	case "room_finished":
		return s.endMeeting(ctx, m, uuid.Nil)
	case "participant_joined", "participant_left":
		participants, listErr := s.repo.ListParticipants(ctx, m.ID)
		if listErr != nil {
			return listErr
		}
		for _, p := range participants {
			if participantIdentity(p) != event.ParticipantIdentity {
				continue
			}
			if event.Type == "participant_left" {
				at := time.Now()
				if event.EndedAt != nil {
					at = *event.EndedAt
				}
				return s.repo.SetParticipantLeft(ctx, p.ID, at)
			}
			return nil
		}
	case "egress_started":
		m.RecordingStatus = meetingdom.RecordingRecording
		if event.EgressID != "" {
			m.EgressID = &event.EgressID
		}
		if event.StartedAt != nil {
			m.RecordingStartedAt = event.StartedAt
		}
		if err := s.repo.Update(ctx, m); err != nil {
			return err
		}
		s.publish(ctx, m, events.TopicMeetingRecording, uuid.Nil, nil)
	case "egress_ended":
		egressID := event.EgressID
		if egressID == "" && m.EgressID != nil {
			egressID = *m.EgressID
		}
		key := strings.TrimSpace(event.ObjectKey)
		if key == "" {
			key = strings.TrimSpace(event.FileName)
		}
		prefix := fmt.Sprintf("meetings/%s/%s/", m.ProjectID, m.ID)
		if egressID == "" || egressID == "." || egressID == ".." || strings.ContainsAny(egressID, `/\`) ||
			!strings.HasPrefix(key, prefix) || path.Clean(key) != key || event.FileSize <= 0 {
			return s.failRecording(ctx, m, "recording output is missing or invalid")
		}
		finalKey := fmt.Sprintf("%s%s.ogg", prefix, egressID)
		if key != finalKey {
			if err := s.artifacts.FinalizeRecordingObject(ctx, key, finalKey); err != nil {
				_ = s.failRecording(ctx, m, err.Error())
				return err
			}
		}
		fileName := path.Base(finalKey)
		file, err := s.artifacts.RegisterExistingFile(ctx, actorOrCreator(m), fileName, "audio/ogg", finalKey, event.FileSize)
		if err != nil {
			_ = s.failRecording(ctx, m, err.Error())
			return err
		}
		ended := time.Now()
		if event.EndedAt != nil {
			ended = *event.EndedAt
		}
		if err := s.repo.SetRecordingFile(ctx, m.ID, file.ID, ended); err != nil {
			return err
		}
		m.RecordingFileID, m.RecordingStatus, m.RecordingEndedAt = &file.ID, meetingdom.RecordingReady, &ended
		s.publish(ctx, m, events.TopicMeetingRecording, uuid.Nil, nil)
	case "egress_failed":
		return s.failRecording(ctx, m, event.Error)
	}
	return nil
}

// CompleteTranscription stores a finished transcript. The protocol is no
// longer built here: it is generated on request (RequestProtocol), so a
// completed transcription leaves the meeting without one and, for a meeting
// created from a task, keeps the attachment pending until a protocol exists.
func (s *Service) CompleteTranscription(ctx context.Context, meetingID uuid.UUID, transcript string, segments []meetingdom.TranscriptSegment, protocol string) error {
	m, err := s.repo.FindByIDUnscoped(ctx, meetingID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(protocol) != "" {
		if err := s.ensureProtocolFile(ctx, m, protocol, actorOrCreator(m)); err != nil {
			return err
		}
	}
	if err := s.repo.CompleteProcessing(ctx, m.ID, transcript, segments, protocol); err != nil {
		return err
	}
	m.TranscriptText, m.TranscriptSegments = &transcript, segments
	if strings.TrimSpace(protocol) != "" {
		m.ProtocolMarkdown = &protocol
	}
	m.TranscriptionStatus = meetingdom.TranscriptionReady
	s.publish(ctx, m, events.TopicMeetingTranscriptReady, uuid.Nil, nil)
	if m.SourceTaskID == nil {
		return s.repo.SetAttachmentStatus(ctx, m.ID, meetingdom.AttachmentNotNeeded)
	}
	return nil
}

func (s *Service) RetryTranscription(ctx context.Context, projectID, meetingID, actorID uuid.UUID) error {
	if err := s.enabled(); err != nil {
		return err
	}
	m, err := s.repo.FindByID(ctx, projectID, meetingID)
	if err != nil {
		return err
	}
	if err := s.requireOrganizer(m, actorID); err != nil {
		return err
	}
	if err := s.repo.RetryProcessing(ctx, meetingID); err != nil {
		return err
	}
	m.TranscriptionStatus = meetingdom.TranscriptionPending
	m.ProcessingAttempts = 0
	m.ProcessingStartedAt = nil
	m.NextAttemptAt = timePtr(time.Now())
	m.LastError = nil
	s.publish(ctx, m, events.TopicMeetingRecording, actorID, nil)
	return nil
}

func (s *Service) RetryProtocolAttachment(ctx context.Context, meetingID uuid.UUID) error {
	m, err := s.repo.FindByIDUnscoped(ctx, meetingID)
	if err != nil {
		return err
	}
	if m.SourceTaskID == nil || m.TranscriptText == nil || m.ProtocolMarkdown == nil {
		return meetingdom.ErrProtocolNotReady
	}
	_, err = s.AttachToTask(ctx, meetingdom.AttachInput{
		ProjectID: m.ProjectID, MeetingID: m.ID, TaskID: *m.SourceTaskID, ActorID: actorOrCreator(m),
	})
	return err
}

func (s *Service) failRecording(ctx context.Context, m *meetingdom.Meeting, reason string) error {
	if strings.TrimSpace(reason) == "" {
		reason = "recording failed"
	}
	m.RecordingStatus = meetingdom.RecordingFailed
	m.LastError = &reason
	if err := s.repo.Update(ctx, m); err != nil {
		return err
	}
	s.publish(ctx, m, events.TopicMeetingRecording, uuid.Nil, nil)
	return nil
}

func (s *Service) guestInvite(ctx context.Context, token string) (*meetingdom.MeetingInvite, error) {
	if strings.TrimSpace(token) == "" {
		return nil, meetingdom.ErrInviteInvalid
	}
	invite, err := s.repo.FindGuestInviteByTokenHash(ctx, hashToken(token))
	if err != nil {
		return nil, err
	}
	if invite.Status == meetingdom.InviteRevoked || invite.Status == meetingdom.InviteDeclined || (invite.ExpiresAt != nil && !invite.ExpiresAt.After(time.Now())) {
		return nil, meetingdom.ErrInviteInvalid
	}
	return invite, nil
}

// guestLinkExpiry keeps a guest link usable until the meeting is over plus a
// day of grace, matching what the organizer sees in the invite list.
func guestLinkExpiry(now time.Time, m *meetingdom.Meeting) time.Time {
	if m.ScheduledAt.After(now) {
		return m.ScheduledAt.Add(time.Duration(m.DurationMinutes+24*60) * time.Minute)
	}
	return now.Add(24 * time.Hour)
}

// participantIdentity mirrors the LiveKit identity chosen in joinRoom.
func participantIdentity(p *meetingdom.MeetingParticipant) string {
	switch {
	case p.AccountID != nil:
		return p.AccountID.String()
	case p.GuestSessionID != nil:
		return "guest-" + p.GuestSessionID.String()
	case p.InviteID != nil:
		return "guest-" + p.InviteID.String()
	default:
		return "guest-" + p.ID.String()
	}
}

func (s *Service) ensureJoinable(m *meetingdom.Meeting) error {
	if m.Status == meetingdom.MeetingEnded || m.Status == meetingdom.MeetingCancelled {
		return meetingdom.ErrMeetingEnded
	}
	return nil
}

func (s *Service) requireOrganizer(m *meetingdom.Meeting, actorID uuid.UUID) error {
	if m.CreatedBy == nil || *m.CreatedBy != actorID {
		return meetingdom.ErrNotOrganizer
	}
	return nil
}

func (s *Service) publish(ctx context.Context, m *meetingdom.Meeting, topic string, actorID uuid.UUID, taskID *uuid.UUID) {
	var actor *uuid.UUID
	if actorID != uuid.Nil {
		actor = &actorID
	}
	events.PublishRealtime(ctx, s.publisher, events.Event{
		Topic: topic, ProjectID: m.ProjectID, EntityType: events.EntityType("meeting"), EntityID: &m.ID,
		TaskID: taskID, ActorID: actor, Origin: events.OriginSystem,
		Payload: map[string]any{"project_id": m.ProjectID, "meeting_id": m.ID, "task_id": taskID, "status": m.Status, "recording_status": m.RecordingStatus, "transcription_status": m.TranscriptionStatus, "protocol_attachment_status": m.ProtocolAttachmentStatus},
	})
}
