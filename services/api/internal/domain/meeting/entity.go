// Package meetingdom defines project meetings and their lifecycle contracts.
package meetingdom

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

type MeetingStatus string

const (
	MeetingScheduled MeetingStatus = "scheduled"
	MeetingLive      MeetingStatus = "live"
	MeetingEnded     MeetingStatus = "ended"
	MeetingCancelled MeetingStatus = "cancelled"
)

type RecordingStatus string

const (
	RecordingIdle       RecordingStatus = "idle"
	RecordingStarting   RecordingStatus = "starting"
	RecordingRecording  RecordingStatus = "recording"
	RecordingProcessing RecordingStatus = "processing"
	RecordingReady      RecordingStatus = "ready"
	RecordingFailed     RecordingStatus = "failed"
	RecordingExpired    RecordingStatus = "expired"
)

type TranscriptionStatus string

const (
	TranscriptionPending    TranscriptionStatus = "pending"
	TranscriptionProcessing TranscriptionStatus = "processing"
	TranscriptionReady      TranscriptionStatus = "ready"
	TranscriptionFailed     TranscriptionStatus = "failed"
)

type AttachmentStatus string

const (
	AttachmentPending   AttachmentStatus = "pending"
	AttachmentReady     AttachmentStatus = "ready"
	AttachmentFailed    AttachmentStatus = "failed"
	AttachmentNotNeeded AttachmentStatus = "not_needed"
)

// ProtocolGenerationStatus tracks the on-demand protocol builder.
type ProtocolGenerationStatus string

const (
	ProtocolGenerationNone    ProtocolGenerationStatus = "none"
	ProtocolGenerationQueued  ProtocolGenerationStatus = "queued"
	ProtocolGenerationRunning ProtocolGenerationStatus = "running"
	ProtocolGenerationReady   ProtocolGenerationStatus = "ready"
	ProtocolGenerationFailed  ProtocolGenerationStatus = "failed"
)

type InviteKind string

const (
	InviteMember InviteKind = "member"
	InviteGuest  InviteKind = "guest"
	// InviteGuestLink is a shared link without a named person. Each join
	// consumes one of MaxUses connections.
	InviteGuestLink InviteKind = "guest_link"
)

type InviteStatus string

const (
	InviteInvited  InviteStatus = "invited"
	InviteAccepted InviteStatus = "accepted"
	InviteDeclined InviteStatus = "declined"
	InviteRevoked  InviteStatus = "revoked"
)

type ParticipantRole string

const (
	ParticipantHost     ParticipantRole = "host"
	ParticipantAttendee ParticipantRole = "participant"
	ParticipantGuest    ParticipantRole = "guest"
)

type Meeting struct {
	ID                       uuid.UUID
	ProjectID                uuid.UUID
	Title                    string
	Description              string
	ScheduledAt              time.Time
	DurationMinutes          int
	SourceTaskID             *uuid.UUID
	CreatedBy                *uuid.UUID
	RoomName                 string
	Status                   MeetingStatus
	RecordingStatus          RecordingStatus
	TranscriptionStatus      TranscriptionStatus
	ProtocolAttachmentStatus AttachmentStatus
	EgressID                 *string
	RecordingFileID          *uuid.UUID
	ProtocolFileID           *uuid.UUID
	TranscriptText           *string
	TranscriptSegments       []TranscriptSegment
	ProtocolMarkdown         *string
	// ProtocolTemplateID is the template the protocol was generated with;
	// nil means the deterministic built-in protocol (or no protocol yet).
	ProtocolTemplateID         *uuid.UUID
	ProtocolGenerationStatus   ProtocolGenerationStatus
	ProtocolGenerationNotice   string
	ProtocolGenerationAttempts int
	ProtocolRequestedBy        *uuid.UUID
	ActualStartedAt            *time.Time
	ActualEndedAt              *time.Time
	RecordingStartedBy         *uuid.UUID
	RecordingStartedAt         *time.Time
	RecordingEndedAt           *time.Time
	ProcessingAttempts         int
	ProcessingStartedAt        *time.Time
	NextAttemptAt              *time.Time
	LastError                  *string
	CreatedAt                  time.Time
	UpdatedAt                  time.Time
	DeletedAt                  *time.Time
}

type TranscriptSegment struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	Text  string  `json:"text"`
}

type MeetingInvite struct {
	ID          uuid.UUID
	MeetingID   uuid.UUID
	Kind        InviteKind
	MemberID    *uuid.UUID
	MemberName  string
	CanRespond  bool
	GuestName   *string
	GuestEmail  *string
	TokenHash   *string
	Status      InviteStatus
	ExpiresAt   *time.Time
	RespondedAt *time.Time
	CreatedBy   *uuid.UUID
	CreatedAt   time.Time
	// Label is the organizer-facing name of a shared link.
	Label     string
	MaxUses   *int
	UsedCount int
	// ActiveCount is how many shared-link sessions are in the room right now.
	// The connection limit applies to this number, not to UsedCount.
	ActiveCount int
	// Token is populated only in the response that creates a guest invitation.
	Token string `json:"-"`
}

type MeetingParticipant struct {
	ID        uuid.UUID
	MeetingID uuid.UUID
	AccountID *uuid.UUID
	InviteID  *uuid.UUID
	// GuestSessionID distinguishes several people who joined through one
	// shared link; it is also the LiveKit identity suffix for them.
	GuestSessionID *uuid.UUID
	DisplayName    string
	Role           ParticipantRole
	JoinedAt       *time.Time
	LeftAt         *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type ProtocolAttachment struct {
	ID             uuid.UUID
	MeetingID      uuid.UUID
	ProjectID      uuid.UUID
	TaskID         uuid.UUID
	ProtocolFileID uuid.UUID
	AudioFileID    *uuid.UUID
	CommentID      *uuid.UUID
	AttachedBy     *uuid.UUID
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type Capabilities struct {
	Enabled              bool `json:"enabled"`
	CanWrite             bool `json:"can_write"`
	RecordingEnabled     bool `json:"recording_enabled"`
	TranscriptionEnabled bool `json:"transcription_enabled"`
	// STTReady reports whether a transcription provider is configured (admin
	// settings first, then environment); LLMReady does the same for protocols.
	STTReady bool `json:"stt_ready"`
	LLMReady bool `json:"llm_ready"`
}

type CreateMeetingInput struct {
	ProjectID       uuid.UUID
	Title           string
	Description     string
	ScheduledAt     *time.Time
	DurationMinutes int
	SourceTaskID    *uuid.UUID
	ActorID         uuid.UUID
}

type UpdateMeetingInput struct {
	Title           *string
	Description     *string
	ScheduledAt     *time.Time
	DurationMinutes *int
	// SourceTaskID relinks the meeting to a task: nil leaves the existing
	// link alone, &nil detaches it, and a value attaches it after checking
	// the task belongs to the same project. Only a scheduled meeting can be
	// relinked — by the time it has a protocol it has ended, and Update
	// refuses then, so no protocol attachment is ever left pointing at the
	// previous task.
	SourceTaskID **uuid.UUID
}

type CreateInviteInput struct {
	ProjectID  uuid.UUID
	MeetingID  uuid.UUID
	ActorID    uuid.UUID
	Kind       InviteKind
	MemberID   *uuid.UUID
	GuestName  string
	GuestEmail string
	// Label and MaxUses apply to shared guest links only.
	Label   string
	MaxUses int
}

type JoinInput struct {
	ProjectID   uuid.UUID
	MeetingID   uuid.UUID
	ActorID     uuid.UUID
	DisplayName string
	InviteToken string
}

type AttachInput struct {
	ProjectID uuid.UUID
	MeetingID uuid.UUID
	TaskID    uuid.UUID
	ActorID   uuid.UUID
	WithAudio bool
}

var (
	ErrMeetingNotFound       = errors.New("meeting not found")
	ErrInviteNotFound        = errors.New("meeting invitation not found")
	ErrInviteInvalid         = errors.New("meeting invitation is invalid or expired")
	ErrInviteExhausted       = errors.New("meeting invitation has no connections left")
	ErrMeetingNotLive        = errors.New("meeting is not live")
	ErrMeetingEnded          = errors.New("meeting has ended")
	ErrNotOrganizer          = errors.New("only the meeting organizer may perform this action")
	ErrNoActiveParticipant   = errors.New("no participant is in the meeting room")
	ErrInvalidMeeting        = errors.New("invalid meeting")
	ErrProtocolNotReady      = errors.New("meeting protocol is not ready")
	ErrSourceTaskInvalid     = errors.New("source task must belong to the meeting project")
	ErrRecordingNotActive    = errors.New("recording is not active")
	ErrWebhookAlreadyHandled = errors.New("webhook already handled")
	ErrMeetingsDisabled      = errors.New("meetings are disabled")
	// ErrProtocolBusy means a generation for this meeting is already queued or
	// running; a second request would duplicate LLM spend and file writes.
	ErrProtocolBusy             = errors.New("meeting protocol generation is already in progress")
	ErrProtocolTemplateNotFound = errors.New("meeting protocol template not found")
	// ErrProtocolTemplateNameTaken is a duplicate name inside one project;
	// names are unique case-insensitively.
	ErrProtocolTemplateNameTaken = errors.New("meeting protocol template name is already used")
	// ErrSTTNotConfigured/ErrLLMNotConfigured mean neither admin settings nor
	// environment supply a usable provider.
	ErrSTTNotConfigured = errors.New("transcription provider is not configured")
	ErrLLMNotConfigured = errors.New("protocol provider is not configured")
	// ErrInvalidProviderSettings is a rejected admin input (base URL shape,
	// missing model); ErrProviderEncryptionUnavailable means a key was supplied
	// but ENCRYPTION_KEY is not configured so it cannot be stored safely.
	ErrInvalidProviderSettings       = errors.New("invalid meeting provider settings")
	ErrProviderEncryptionUnavailable = errors.New("encryption key not configured")
)

// Repository is the persistence boundary for meetings and their aggregates.
type Repository interface {
	Create(ctx context.Context, m *Meeting) error
	Update(ctx context.Context, m *Meeting) error
	FindByID(ctx context.Context, projectID, id uuid.UUID) (*Meeting, error)
	FindByIDUnscoped(ctx context.Context, id uuid.UUID) (*Meeting, error)
	List(ctx context.Context, projectID uuid.UUID, filter string, sourceTaskID *uuid.UUID, limit int, cursor *time.Time, cursorID *uuid.UUID) ([]*Meeting, error)
	// ListForAccount returns one account's meetings across every project inside
	// [from, to): the organizer, an account with an active member invite, or an
	// account with a participant row. Cancelled and soft-deleted meetings are
	// never returned. The home-page calendar has no project context to fan out
	// over, so this is the single cross-project read path.
	ListForAccount(ctx context.Context, accountID uuid.UUID, from, to time.Time, limit int, cursor *time.Time, cursorID *uuid.UUID) ([]*Meeting, error)
	SoftDelete(ctx context.Context, projectID, id uuid.UUID) error
	CreateInvite(ctx context.Context, invite *MeetingInvite) error
	ListInvites(ctx context.Context, meetingID uuid.UUID) ([]*MeetingInvite, error)
	FindInviteByID(ctx context.Context, meetingID, inviteID uuid.UUID) (*MeetingInvite, error)
	FindGuestInviteByTokenHash(ctx context.Context, tokenHash string) (*MeetingInvite, error)
	UpdateInvite(ctx context.Context, invite *MeetingInvite) error
	// ReserveInviteSeat takes one simultaneous-connection seat on a shared link
	// and inserts the guest participant inside the same transaction, so two
	// simultaneous joins cannot overshoot MaxUses. CancelSeatReservation
	// removes the participant and the counted use when the join itself fails.
	ReserveInviteSeat(ctx context.Context, inviteID uuid.UUID, p *MeetingParticipant) (*MeetingParticipant, error)
	CancelSeatReservation(ctx context.Context, inviteID, participantID uuid.UUID) error
	CountActiveInviteParticipants(ctx context.Context, inviteID uuid.UUID) (int, error)
	UpsertParticipant(ctx context.Context, p *MeetingParticipant) (*MeetingParticipant, error)
	FindParticipant(ctx context.Context, meetingID uuid.UUID, accountID, inviteID *uuid.UUID) (*MeetingParticipant, error)
	ListParticipants(ctx context.Context, meetingID uuid.UUID) ([]*MeetingParticipant, error)
	SetParticipantLeft(ctx context.Context, participantID uuid.UUID, at time.Time) error
	ClaimProcessing(ctx context.Context) (*Meeting, error)
	ClaimProtocolAttachmentRetry(ctx context.Context) (*Meeting, error)
	ReclaimStaleProcessing(ctx context.Context, staleBefore time.Time) (int64, error)
	CompleteProcessing(ctx context.Context, meetingID uuid.UUID, transcript string, segments []TranscriptSegment, protocol string) error
	FailProcessing(ctx context.Context, meetingID uuid.UUID, attempts int, nextAttempt time.Time, reason string) error
	RetryProcessing(ctx context.Context, meetingID uuid.UUID) error
	SetRecordingFile(ctx context.Context, meetingID, fileID uuid.UUID, endedAt time.Time) error
	ClaimExpiredAudio(ctx context.Context, before time.Time, limit int) ([]*Meeting, error)
	ReleaseAudioRetention(ctx context.Context, meetingID uuid.UUID) error
	ReclaimStaleAudioRetention(ctx context.Context, staleBefore time.Time) (int64, error)
	MarkAudioExpired(ctx context.Context, meetingID uuid.UUID) error
	CreateProtocolAttachment(ctx context.Context, a *ProtocolAttachment) (*ProtocolAttachment, bool, error)
	FindProtocolAttachment(ctx context.Context, meetingID, taskID uuid.UUID) (*ProtocolAttachment, error)
	ListProtocolAttachments(ctx context.Context, meetingID uuid.UUID) ([]*ProtocolAttachment, error)
	MarkWebhookEvent(ctx context.Context, eventID, eventType string) (bool, error)
	ForgetWebhookEvent(ctx context.Context, eventID string) error
	FindMeetingByRoom(ctx context.Context, roomName string) (*Meeting, error)
	FindMeetingByEgress(ctx context.Context, egressID string) (*Meeting, error)
	SetProtocolFile(ctx context.Context, meetingID, fileID uuid.UUID) error
	SetAttachmentStatus(ctx context.Context, meetingID uuid.UUID, status AttachmentStatus) error
	DeferProtocolAttachment(ctx context.Context, meetingID uuid.UUID, nextAttempt time.Time) error

	// On-demand protocol generation.
	QueueProtocolGeneration(ctx context.Context, meetingID uuid.UUID, templateID *uuid.UUID, actorID uuid.UUID) error
	ClaimProtocolGeneration(ctx context.Context) (*Meeting, error)
	ReclaimStaleProtocolGeneration(ctx context.Context, staleBefore time.Time) (int64, error)
	SetProtocolGenerationResult(ctx context.Context, meetingID uuid.UUID, templateID *uuid.UUID, markdown, notice string) error
	FailProtocolGeneration(ctx context.Context, meetingID uuid.UUID, reason string) error

	// Project protocol templates.
	ListProtocolTemplates(ctx context.Context, projectID uuid.UUID) ([]*ProtocolTemplate, error)
	FindProtocolTemplate(ctx context.Context, projectID, id uuid.UUID) (*ProtocolTemplate, error)
	FindDefaultProtocolTemplate(ctx context.Context, projectID uuid.UUID) (*ProtocolTemplate, error)
	CreateProtocolTemplate(ctx context.Context, t *ProtocolTemplate) error
	UpdateProtocolTemplate(ctx context.Context, t *ProtocolTemplate) error
	DeleteProtocolTemplate(ctx context.Context, projectID, id uuid.UUID) error
	SetDefaultProtocolTemplate(ctx context.Context, projectID, id uuid.UUID) error

	// Meeting provider settings (admin-managed STT and protocol LLM).
	GetMeetingProviderSettings(ctx context.Context) (*ProviderSettings, error)
	SaveMeetingSTTSettings(ctx context.Context, s *ProviderSettings) error
	SaveMeetingLLMSettings(ctx context.Context, s *ProviderSettings) error
}

// Service defines meeting use-cases used by HTTP handlers and workers.
type Service interface {
	Capabilities(ctx context.Context, projectID, actorID uuid.UUID) (Capabilities, error)
	Create(ctx context.Context, in CreateMeetingInput) (*Meeting, error)
	Update(ctx context.Context, projectID, meetingID, actorID uuid.UUID, in UpdateMeetingInput) (*Meeting, error)
	Cancel(ctx context.Context, projectID, meetingID, actorID uuid.UUID) error
	Get(ctx context.Context, projectID, meetingID uuid.UUID) (*Meeting, error)
	ListParticipants(ctx context.Context, projectID, meetingID uuid.UUID) ([]*MeetingParticipant, error)
	ListProtocolAttachments(ctx context.Context, projectID, meetingID uuid.UUID) ([]*ProtocolAttachment, error)
	List(ctx context.Context, projectID uuid.UUID, filter string, sourceTaskID *uuid.UUID, limit int, cursor *time.Time, cursorID *uuid.UUID) ([]*Meeting, error)
	// ListForAccount backs the home-page calendar. When meetings are disabled it
	// returns an empty slice rather than ErrMeetingsDisabled, because the home
	// page must not show an error state for a feature the workspace switched off.
	ListForAccount(ctx context.Context, accountID uuid.UUID, from, to time.Time, limit int, cursor *time.Time, cursorID *uuid.UUID) ([]*Meeting, error)
	Delete(ctx context.Context, projectID, meetingID, actorID uuid.UUID) error
	Join(ctx context.Context, in JoinInput) (*JoinResult, error)
	End(ctx context.Context, projectID, meetingID, actorID uuid.UUID) error
	StartRecording(ctx context.Context, projectID, meetingID, actorID uuid.UUID) (*Meeting, error)
	StopRecording(ctx context.Context, projectID, meetingID, actorID uuid.UUID) (*Meeting, error)
	GetTranscript(ctx context.Context, projectID, meetingID uuid.UUID) (string, []TranscriptSegment, error)
	GetProtocol(ctx context.Context, projectID, meetingID uuid.UUID) (string, error)
	UpdateProtocol(ctx context.Context, projectID, meetingID, actorID uuid.UUID, markdown string) (*Meeting, error)
	AttachToTask(ctx context.Context, in AttachInput) (*ProtocolAttachment, error)
	ArtifactDownloadURL(ctx context.Context, projectID, meetingID uuid.UUID, kind string) (string, error)
	ListInvites(ctx context.Context, projectID, meetingID, actorID uuid.UUID) ([]*MeetingInvite, error)
	CreateInvite(ctx context.Context, in CreateInviteInput) (*MeetingInvite, error)
	RevokeInvite(ctx context.Context, projectID, meetingID, inviteID, actorID uuid.UUID) error
	RespondToInvite(ctx context.Context, projectID, meetingID, inviteID, actorID uuid.UUID, accept bool) error
	GetGuestInvite(ctx context.Context, token string) (*GuestInviteView, error)
	HandleWebhook(ctx context.Context, event WebhookEvent) error
	CompleteTranscription(ctx context.Context, meetingID uuid.UUID, transcript string, segments []TranscriptSegment, protocol string) error
	RetryTranscription(ctx context.Context, projectID, meetingID, actorID uuid.UUID) error
	RetryProtocolAttachment(ctx context.Context, meetingID uuid.UUID) error
	RequestProtocol(ctx context.Context, projectID, meetingID, actorID uuid.UUID, templateID *uuid.UUID) (*Meeting, error)
	GenerateProtocol(ctx context.Context, m *Meeting) error
	ProtocolView(ctx context.Context, projectID, meetingID uuid.UUID) (*ProtocolView, error)
	ListProtocolTemplates(ctx context.Context, projectID uuid.UUID) ([]*ProtocolTemplate, error)
	CreateProtocolTemplate(ctx context.Context, in ProtocolTemplateInput) (*ProtocolTemplate, error)
	UpdateProtocolTemplate(ctx context.Context, in ProtocolTemplateInput) (*ProtocolTemplate, error)
	DeleteProtocolTemplate(ctx context.Context, projectID, id uuid.UUID) error
	SetDefaultProtocolTemplate(ctx context.Context, projectID, id uuid.UUID) error
	ProviderSettings(ctx context.Context) (*ProviderSettings, error)
	UpdateSTTSettings(ctx context.Context, in STTProviderInput, actorID uuid.UUID) (*ProviderSettings, error)
	UpdateLLMSettings(ctx context.Context, in LLMProviderInput, actorID uuid.UUID) (*ProviderSettings, error)
	TestSTTSettings(ctx context.Context, in STTProviderInput) (*ProviderTestResult, error)
	TestLLMSettings(ctx context.Context, in LLMProviderInput) (*ProviderTestResult, error)
}

type JoinResult struct {
	Token           string `json:"token"`
	ServerURL       string `json:"server_url"`
	RoomName        string `json:"room_name"`
	RecordingActive bool   `json:"recording_active"`
}

// ProtocolView is everything the meeting page needs to render the protocol
// panel: the generated text, which template produced it, and how the last
// generation ended. An empty TemplateName means the built-in base protocol.
type ProtocolView struct {
	Markdown         string                   `json:"markdown"`
	TemplateID       *uuid.UUID               `json:"template_id,omitempty"`
	TemplateName     string                   `json:"template_name"`
	GenerationStatus ProtocolGenerationStatus `json:"generation_status"`
	Notice           string                   `json:"notice"`
	UpdatedAt        time.Time                `json:"updated_at"`
}

type GuestInviteView struct {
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
	// IsShared marks a link without a named person; UsesLeft is its remaining
	// connection budget (nil for personal links).
	IsShared bool `json:"is_shared"`
	UsesLeft *int `json:"uses_left,omitempty"`
}

type WebhookEvent struct {
	ID                  string
	Type                string
	RoomName            string
	EgressID            string
	Error               string
	StartedAt           *time.Time
	EndedAt             *time.Time
	ObjectKey           string
	FileName            string
	FileSize            int64
	ParticipantIdentity string
}

// MarshalSegments encodes an empty list as [] rather than null for stable JSONB.
func MarshalSegments(segments []TranscriptSegment) ([]byte, error) {
	if segments == nil {
		segments = []TranscriptSegment{}
	}
	return json.Marshal(segments)
}
