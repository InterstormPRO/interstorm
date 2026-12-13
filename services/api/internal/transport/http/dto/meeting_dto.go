package dto

import (
	"time"

	"github.com/google/uuid"

	meetingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/meeting"
)

type MeetingResponse struct {
	ID                       uuid.UUID                           `json:"id"`
	ProjectID                uuid.UUID                           `json:"project_id"`
	Title                    string                              `json:"title"`
	Description              string                              `json:"description"`
	ScheduledAt              time.Time                           `json:"scheduled_at"`
	DurationMinutes          int                                 `json:"duration_minutes"`
	SourceTaskID             *uuid.UUID                          `json:"source_task_id,omitempty"`
	CreatedBy                *uuid.UUID                          `json:"created_by,omitempty"`
	RoomName                 string                              `json:"room_name"`
	Status                   meetingdom.MeetingStatus            `json:"status"`
	RecordingStatus          meetingdom.RecordingStatus          `json:"recording_status"`
	TranscriptionStatus      meetingdom.TranscriptionStatus      `json:"transcription_status"`
	ProtocolAttachmentStatus meetingdom.AttachmentStatus         `json:"protocol_attachment_status"`
	ProtocolTemplateID       *uuid.UUID                          `json:"protocol_template_id,omitempty"`
	ProtocolGenerationStatus meetingdom.ProtocolGenerationStatus `json:"protocol_generation_status"`
	ProtocolGenerationNotice string                              `json:"protocol_generation_notice,omitempty"`
	ActualStartedAt          *time.Time                          `json:"actual_started_at,omitempty"`
	ActualEndedAt            *time.Time                          `json:"actual_ended_at,omitempty"`
	RecordingStartedAt       *time.Time                          `json:"recording_started_at,omitempty"`
	RecordingEndedAt         *time.Time                          `json:"recording_ended_at,omitempty"`
	ProcessingAttempts       int                                 `json:"processing_attempts"`
	LastError                *string                             `json:"last_error,omitempty"`
	CreatedAt                time.Time                           `json:"created_at"`
	UpdatedAt                time.Time                           `json:"updated_at"`
}

func MeetingFromEntity(m *meetingdom.Meeting) MeetingResponse {
	return MeetingResponse{
		ID: m.ID, ProjectID: m.ProjectID, Title: m.Title, Description: m.Description,
		ScheduledAt: m.ScheduledAt, DurationMinutes: m.DurationMinutes, SourceTaskID: m.SourceTaskID,
		CreatedBy: m.CreatedBy, RoomName: m.RoomName, Status: m.Status, RecordingStatus: m.RecordingStatus,
		TranscriptionStatus: m.TranscriptionStatus, ProtocolAttachmentStatus: m.ProtocolAttachmentStatus,
		ProtocolTemplateID: m.ProtocolTemplateID, ProtocolGenerationStatus: m.ProtocolGenerationStatus,
		ProtocolGenerationNotice: m.ProtocolGenerationNotice,
		ActualStartedAt:          m.ActualStartedAt, ActualEndedAt: m.ActualEndedAt,
		RecordingStartedAt: m.RecordingStartedAt, RecordingEndedAt: m.RecordingEndedAt,
		ProcessingAttempts: m.ProcessingAttempts, LastError: m.LastError, CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
	}
}

type MeetingListResponse struct {
	Items      []MeetingResponse `json:"items"`
	NextCursor *string           `json:"next_cursor,omitempty"`
}

// MyMeetingListResponse is the cross-project feed behind the home-page calendar.
// `enabled` is the global meetings flag, carried here so the page can hide the
// meetings lane without a capabilities call per project; `page_size` is what the
// server actually applied after clamping.
type MyMeetingListResponse struct {
	Items      []MeetingResponse `json:"items"`
	PageSize   int               `json:"page_size"`
	NextCursor *string           `json:"next_cursor,omitempty"`
	Enabled    bool              `json:"enabled"`
}

type CreateMeetingRequest struct {
	Title           string     `json:"title"`
	Description     string     `json:"description"`
	ScheduledAt     *time.Time `json:"scheduled_at"`
	DurationMinutes int        `json:"duration_minutes"`
	SourceTaskID    *uuid.UUID `json:"source_task_id"`
}

type UpdateMeetingRequest struct {
	Title           OptionalString `json:"title"`
	Description     OptionalString `json:"description"`
	ScheduledAt     OptionalTime   `json:"scheduled_at"`
	DurationMinutes *int           `json:"duration_minutes"`
	// SourceTaskID relinks the meeting: absent leaves the link alone, null
	// detaches it, a uuid attaches it.
	SourceTaskID OptionalUUID `json:"source_task_id"`
}

type JoinMeetingRequest struct {
	DisplayName string `json:"display_name"`
}

type MeetingCapabilitiesResponse struct {
	Enabled              bool `json:"enabled"`
	CanWrite             bool `json:"can_write"`
	RecordingEnabled     bool `json:"recording_enabled"`
	TranscriptionEnabled bool `json:"transcription_enabled"`
	// STTReady/LLMReady say whether a provider is configured, which is what
	// enables the "transcribe" and "create protocol" buttons.
	STTReady bool `json:"stt_ready"`
	LLMReady bool `json:"llm_ready"`
}

type MeetingParticipantResponse struct {
	ID          uuid.UUID                  `json:"id"`
	AccountID   *uuid.UUID                 `json:"account_id,omitempty"`
	InviteID    *uuid.UUID                 `json:"invite_id,omitempty"`
	DisplayName string                     `json:"display_name"`
	Role        meetingdom.ParticipantRole `json:"role"`
	JoinedAt    *time.Time                 `json:"joined_at,omitempty"`
	LeftAt      *time.Time                 `json:"left_at,omitempty"`
}

func MeetingParticipantFromEntity(p *meetingdom.MeetingParticipant) MeetingParticipantResponse {
	return MeetingParticipantResponse{
		ID: p.ID, AccountID: p.AccountID, InviteID: p.InviteID, DisplayName: p.DisplayName,
		Role: p.Role, JoinedAt: p.JoinedAt, LeftAt: p.LeftAt,
	}
}

type MeetingInviteResponse struct {
	ID         uuid.UUID             `json:"id"`
	Kind       meetingdom.InviteKind `json:"kind"`
	MemberID   *uuid.UUID            `json:"member_id,omitempty"`
	MemberName string                `json:"member_name,omitempty"`
	CanRespond bool                  `json:"can_respond,omitempty"`
	GuestName  *string               `json:"guest_name,omitempty"`
	GuestEmail *string               `json:"guest_email,omitempty"`
	Label      string                `json:"label,omitempty"`
	MaxUses    *int                  `json:"max_uses,omitempty"`
	UsedCount  int                   `json:"used_count,omitempty"`
	// ActiveCount is the number of shared-link sessions in the room right now;
	// the connection limit applies to this number.
	ActiveCount int                     `json:"active_count,omitempty"`
	Status      meetingdom.InviteStatus `json:"status"`
	ExpiresAt   *time.Time              `json:"expires_at,omitempty"`
	RespondedAt *time.Time              `json:"responded_at,omitempty"`
	CreatedAt   time.Time               `json:"created_at"`
	Token       string                  `json:"token,omitempty"`
}

func MeetingInviteFromEntity(i *meetingdom.MeetingInvite) MeetingInviteResponse {
	return MeetingInviteResponse{
		ID: i.ID, Kind: i.Kind, MemberID: i.MemberID, MemberName: i.MemberName, CanRespond: i.CanRespond,
		GuestName: i.GuestName, GuestEmail: i.GuestEmail,
		Label: i.Label, MaxUses: i.MaxUses, UsedCount: i.UsedCount, ActiveCount: i.ActiveCount,
		Status: i.Status, ExpiresAt: i.ExpiresAt, RespondedAt: i.RespondedAt, CreatedAt: i.CreatedAt, Token: i.Token,
	}
}

type CreateMeetingInviteRequest struct {
	Kind       meetingdom.InviteKind `json:"kind"`
	MemberID   *uuid.UUID            `json:"member_id"`
	GuestName  string                `json:"guest_name"`
	GuestEmail string                `json:"guest_email"`
	Label      string                `json:"label"`
	MaxUses    int                   `json:"max_uses"`
}

type RespondMeetingInviteRequest struct {
	Accept bool `json:"accept"`
}

type MeetingTranscriptResponse struct {
	Text     string                         `json:"text"`
	Segments []meetingdom.TranscriptSegment `json:"segments"`
}

type UpdateMeetingProtocolRequest struct {
	Markdown string `json:"markdown"`
}

type AttachMeetingProtocolRequest struct {
	TaskID    uuid.UUID `json:"task_id"`
	WithAudio bool      `json:"with_audio"`
}

type MeetingProtocolAttachmentResponse struct {
	ID             uuid.UUID  `json:"id"`
	TaskID         uuid.UUID  `json:"task_id"`
	ProtocolFileID uuid.UUID  `json:"protocol_file_id"`
	AudioFileID    *uuid.UUID `json:"audio_file_id,omitempty"`
	CommentID      *uuid.UUID `json:"comment_id,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

func MeetingProtocolAttachmentFromEntity(a *meetingdom.ProtocolAttachment) MeetingProtocolAttachmentResponse {
	return MeetingProtocolAttachmentResponse{
		ID: a.ID, TaskID: a.TaskID, ProtocolFileID: a.ProtocolFileID, AudioFileID: a.AudioFileID,
		CommentID: a.CommentID, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt,
	}
}

type MeetingArtifactResponse struct {
	URL string `json:"url"`
}

type GuestMeetingInviteResponse struct {
	Title           string     `json:"title"`
	ScheduledAt     time.Time  `json:"scheduled_at"`
	Duration        int        `json:"duration_minutes"`
	Organizer       string     `json:"organizer"`
	GuestName       string     `json:"guest_name"`
	Status          string     `json:"status"`
	MeetingStatus   string     `json:"meeting_status"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	Live            bool       `json:"live"`
	RecordingActive bool       `json:"recording_active"`
	IsShared        bool       `json:"is_shared"`
	UsesLeft        *int       `json:"uses_left,omitempty"`
}

func GuestMeetingInviteFromEntity(v *meetingdom.GuestInviteView) GuestMeetingInviteResponse {
	return GuestMeetingInviteResponse{
		Title: v.Title, ScheduledAt: v.ScheduledAt, Duration: v.Duration, Organizer: v.Organizer,
		GuestName: v.GuestName, Status: v.Status, MeetingStatus: v.MeetingStatus, ExpiresAt: v.ExpiresAt, Live: v.Live,
		RecordingActive: v.RecordingActive, IsShared: v.IsShared, UsesLeft: v.UsesLeft,
	}
}
