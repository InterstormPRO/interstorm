package handler

import (
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/livekit/protocol/livekit"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	meetingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/meeting"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/authz/iam"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// MeetingHandler exposes project meetings and the token-authenticated guest room.
type MeetingHandler struct {
	svc        meetingdom.Service
	authorizer *iam.Authorizer
	webhooks   MeetingWebhookReceiver
}

// MeetingWebhookReceiver verifies and decodes LiveKit's signed webhook body.
type MeetingWebhookReceiver interface {
	ReceiveWebhook(*http.Request) (*livekit.WebhookEvent, error)
}

type MeetingHandlerOption func(*MeetingHandler)

func NewMeetingHandler(svc meetingdom.Service, opts ...MeetingHandlerOption) *MeetingHandler {
	h := &MeetingHandler{svc: svc}
	for _, opt := range opts {
		opt(h)
	}
	return h
}

func WithMeetingAuthorizer(a *iam.Authorizer) MeetingHandlerOption {
	return func(h *MeetingHandler) { h.authorizer = a }
}

func WithMeetingWebhookReceiver(receiver MeetingWebhookReceiver) MeetingHandlerOption {
	return func(h *MeetingHandler) { h.webhooks = receiver }
}

func meetingActor(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	actorID, ok := middleware.ActorIDFromContext(r.Context())
	if !ok {
		presenter.Error(w, r, apierr.New(apierr.CodeUnauthenticated, "unauthenticated"))
	}
	return actorID, ok
}

func meetingIDs(r *http.Request) (uuid.UUID, uuid.UUID, error) {
	projectID, err := parseProjectID(r)
	if err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	meetingID, err := parseParamUUID(r, "meetingId")
	if err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	return projectID, meetingID, nil
}

func (h *MeetingHandler) Capabilities(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	actorID, ok := meetingActor(w, r)
	if !ok {
		return
	}
	capabilities, err := h.svc.Capabilities(r.Context(), projectID, actorID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	capabilities.CanWrite = false
	if h.authorizer != nil {
		principal, err := middleware.IAMPrincipalFrom(r)
		if err != nil {
			presenter.Error(w, r, err)
			return
		}
		result, err := h.authorizer.Authorize(r.Context(), principal, string(iam.ActionMeetingsWrite), "project/"+projectID.String())
		if err != nil {
			presenter.Error(w, r, err)
			return
		}
		capabilities.CanWrite = result.Allowed
	}
	presenter.OK(w, r, dto.MeetingCapabilitiesResponse{
		Enabled: capabilities.Enabled, CanWrite: capabilities.CanWrite,
		RecordingEnabled: capabilities.RecordingEnabled, TranscriptionEnabled: capabilities.TranscriptionEnabled,
		STTReady: capabilities.STTReady, LLMReady: capabilities.LLMReady,
	})
}

func (h *MeetingHandler) List(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || limit <= 0 || limit > 100 {
		limit = 30
	}
	cursorAt, cursorID, err := decodeMeetingCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var sourceTaskID *uuid.UUID
	if raw := r.URL.Query().Get("source_task_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			presenter.Error(w, r, meetingdom.ErrSourceTaskInvalid)
			return
		}
		sourceTaskID = &id
	}
	meetings, err := h.svc.List(r.Context(), projectID, r.URL.Query().Get("filter"), sourceTaskID, limit, cursorAt, cursorID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	hasMore := len(meetings) > limit
	if hasMore {
		meetings = meetings[:limit]
	}
	items := make([]dto.MeetingResponse, 0, len(meetings))
	for _, m := range meetings {
		items = append(items, dto.MeetingFromEntity(m))
	}
	var nextCursor *string
	if hasMore && len(meetings) > 0 {
		last := meetings[len(meetings)-1]
		encoded := encodeMeetingCursor(last.ScheduledAt, last.ID)
		nextCursor = &encoded
	}
	presenter.OK(w, r, dto.MeetingListResponse{Items: items, NextCursor: nextCursor})
}

// myMeetingsPageSize is what the home calendar asks for: a whole 42-day month
// grid for one account comfortably fits in one request for normal use.
const myMeetingsPageSize = 200

// parseWindowBound accepts a full RFC3339 instant or a plain date, which becomes
// the start of that UTC day. The calendar sends instants so its browser-local
// day boundaries stay exact; a bare date is allowed for hand-made calls.
func parseWindowBound(raw, name string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, nil
	}
	if at, err := time.Parse(time.RFC3339, raw); err == nil {
		return at, nil
	}
	if day, err := time.Parse("2006-01-02", raw); err == nil {
		return day, nil
	}
	return time.Time{}, apierr.New(apierr.CodeBadRequest, "invalid "+name)
}

// ListForAccount serves GET /api/v1/users/me/meetings, the cross-project feed
// behind the home-page calendar. There is no project id in the path: the
// repository predicate (organizer, active member invite, or participant row) is
// what limits visibility to the caller, exactly like /users/me/tasks.
func (h *MeetingHandler) ListForAccount(w http.ResponseWriter, r *http.Request) {
	actorID, ok := meetingActor(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	from, err := parseWindowBound(query.Get("from"), "from")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	to, err := parseWindowBound(query.Get("to"), "to")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if from.IsZero() || to.IsZero() {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "from and to are required"))
		return
	}
	if !to.After(from) {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "to must be after from"))
		return
	}
	// The widest real window is a month grid plus a week of overflow; anything
	// larger would turn a page render into a table scan.
	if to.Sub(from) > 92*24*time.Hour {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "window must not exceed 92 days"))
		return
	}
	limit, err := strconv.Atoi(query.Get("page_size"))
	if err != nil || limit <= 0 {
		limit = myMeetingsPageSize
	}
	if limit > 500 {
		limit = 500
	}
	cursorAt, cursorID, err := decodeMeetingCursor(query.Get("cursor"))
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	meetings, err := h.svc.ListForAccount(r.Context(), actorID, from, to, limit, cursorAt, cursorID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	hasMore := len(meetings) > limit
	if hasMore {
		meetings = meetings[:limit]
	}
	items := make([]dto.MeetingResponse, 0, len(meetings))
	for _, m := range meetings {
		items = append(items, dto.MeetingFromEntity(m))
	}
	var nextCursor *string
	if hasMore && len(meetings) > 0 {
		last := meetings[len(meetings)-1]
		encoded := encodeMeetingCursor(last.ScheduledAt, last.ID)
		nextCursor = &encoded
	}
	// Capabilities reads config only, so the global flag costs nothing here and
	// saves the page a capabilities call per project.
	capabilities, _ := h.svc.Capabilities(r.Context(), uuid.Nil, actorID)
	presenter.OK(w, r, dto.MyMeetingListResponse{
		Items: items, PageSize: limit, NextCursor: nextCursor, Enabled: capabilities.Enabled,
	})
}

func (h *MeetingHandler) Create(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	actorID, ok := meetingActor(w, r)
	if !ok {
		return
	}
	var req dto.CreateMeetingRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	meeting, err := h.svc.Create(r.Context(), meetingdom.CreateMeetingInput{
		ProjectID: projectID, Title: req.Title, Description: req.Description, ScheduledAt: req.ScheduledAt,
		DurationMinutes: req.DurationMinutes, SourceTaskID: req.SourceTaskID, ActorID: actorID,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.MeetingFromEntity(meeting))
}

func (h *MeetingHandler) Get(w http.ResponseWriter, r *http.Request) {
	projectID, meetingID, err := meetingIDs(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	meeting, err := h.svc.Get(r.Context(), projectID, meetingID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.MeetingFromEntity(meeting))
}

func (h *MeetingHandler) Update(w http.ResponseWriter, r *http.Request) {
	projectID, meetingID, err := meetingIDs(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	actorID, ok := meetingActor(w, r)
	if !ok {
		return
	}
	var req dto.UpdateMeetingRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	meeting, err := h.svc.Update(r.Context(), projectID, meetingID, actorID, meetingdom.UpdateMeetingInput{
		Title:           req.Title.Value,
		Description:     req.Description.Value,
		ScheduledAt:     req.ScheduledAt.Value,
		DurationMinutes: req.DurationMinutes,
		SourceTaskID:    req.SourceTaskID.Ptr(),
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.MeetingFromEntity(meeting))
}

func (h *MeetingHandler) Cancel(w http.ResponseWriter, r *http.Request) {
	projectID, meetingID, err := meetingIDs(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	actorID, ok := meetingActor(w, r)
	if !ok {
		return
	}
	if err := h.svc.Cancel(r.Context(), projectID, meetingID, actorID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

func (h *MeetingHandler) Delete(w http.ResponseWriter, r *http.Request) {
	projectID, meetingID, err := meetingIDs(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	actorID, ok := meetingActor(w, r)
	if !ok {
		return
	}
	if err := h.svc.Delete(r.Context(), projectID, meetingID, actorID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

func (h *MeetingHandler) Join(w http.ResponseWriter, r *http.Request) {
	projectID, meetingID, err := meetingIDs(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	actorID, ok := meetingActor(w, r)
	if !ok {
		return
	}
	var req dto.JoinMeetingRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	result, err := h.svc.Join(r.Context(), meetingdom.JoinInput{
		ProjectID: projectID, MeetingID: meetingID, ActorID: actorID, DisplayName: req.DisplayName,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, result)
}

func (h *MeetingHandler) End(w http.ResponseWriter, r *http.Request) {
	projectID, meetingID, err := meetingIDs(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	actorID, ok := meetingActor(w, r)
	if !ok {
		return
	}
	if err := h.svc.End(r.Context(), projectID, meetingID, actorID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

func (h *MeetingHandler) StartRecording(w http.ResponseWriter, r *http.Request) {
	h.recordingAction(w, r, true)
}

func (h *MeetingHandler) StopRecording(w http.ResponseWriter, r *http.Request) {
	h.recordingAction(w, r, false)
}

func (h *MeetingHandler) recordingAction(w http.ResponseWriter, r *http.Request, start bool) {
	projectID, meetingID, err := meetingIDs(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	actorID, ok := meetingActor(w, r)
	if !ok {
		return
	}
	var meeting *meetingdom.Meeting
	if start {
		meeting, err = h.svc.StartRecording(r.Context(), projectID, meetingID, actorID)
	} else {
		meeting, err = h.svc.StopRecording(r.Context(), projectID, meetingID, actorID)
	}
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.MeetingFromEntity(meeting))
}

func (h *MeetingHandler) Participants(w http.ResponseWriter, r *http.Request) {
	projectID, meetingID, err := meetingIDs(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	participants, err := h.svc.ListParticipants(r.Context(), projectID, meetingID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	items := make([]dto.MeetingParticipantResponse, 0, len(participants))
	for _, participant := range participants {
		items = append(items, dto.MeetingParticipantFromEntity(participant))
	}
	presenter.OK(w, r, map[string]any{"items": items})
}

func (h *MeetingHandler) ProtocolAttachments(w http.ResponseWriter, r *http.Request) {
	projectID, meetingID, err := meetingIDs(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	attachments, err := h.svc.ListProtocolAttachments(r.Context(), projectID, meetingID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	items := make([]dto.MeetingProtocolAttachmentResponse, 0, len(attachments))
	for _, attachment := range attachments {
		items = append(items, dto.MeetingProtocolAttachmentFromEntity(attachment))
	}
	presenter.OK(w, r, map[string]any{"items": items})
}

func (h *MeetingHandler) Transcript(w http.ResponseWriter, r *http.Request) {
	projectID, meetingID, err := meetingIDs(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	text, segments, err := h.svc.GetTranscript(r.Context(), projectID, meetingID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if segments == nil {
		segments = []meetingdom.TranscriptSegment{}
	}
	presenter.OK(w, r, dto.MeetingTranscriptResponse{Text: text, Segments: segments})
}

func (h *MeetingHandler) RetryTranscription(w http.ResponseWriter, r *http.Request) {
	projectID, meetingID, err := meetingIDs(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	actorID, ok := meetingActor(w, r)
	if !ok {
		return
	}
	if err := h.svc.RetryTranscription(r.Context(), projectID, meetingID, actorID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

// Protocol returns the protocol panel state. A meeting without a protocol is
// not an error: the panel needs the generation status to offer the button.
func (h *MeetingHandler) Protocol(w http.ResponseWriter, r *http.Request) {
	projectID, meetingID, err := meetingIDs(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	view, err := h.svc.ProtocolView(r.Context(), projectID, meetingID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.MeetingProtocolFromView(view))
}

func (h *MeetingHandler) UpdateProtocol(w http.ResponseWriter, r *http.Request) {
	projectID, meetingID, err := meetingIDs(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	actorID, ok := meetingActor(w, r)
	if !ok {
		return
	}
	var req dto.UpdateMeetingProtocolRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	meeting, err := h.svc.UpdateProtocol(r.Context(), projectID, meetingID, actorID, req.Markdown)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.MeetingFromEntity(meeting))
}

func (h *MeetingHandler) AttachToTask(w http.ResponseWriter, r *http.Request) {
	projectID, meetingID, err := meetingIDs(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	actorID, ok := meetingActor(w, r)
	if !ok {
		return
	}
	var req dto.AttachMeetingProtocolRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	attachment, err := h.svc.AttachToTask(r.Context(), meetingdom.AttachInput{
		ProjectID: projectID, MeetingID: meetingID, TaskID: req.TaskID, ActorID: actorID, WithAudio: req.WithAudio,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.MeetingProtocolAttachmentFromEntity(attachment))
}

func (h *MeetingHandler) ArtifactDownloadURL(w http.ResponseWriter, r *http.Request) {
	projectID, meetingID, err := meetingIDs(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	kind := chi.URLParam(r, "kind")
	if kind != "audio" && kind != "protocol" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "kind must be audio or protocol"))
		return
	}
	url, err := h.svc.ArtifactDownloadURL(r.Context(), projectID, meetingID, kind)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.MeetingArtifactResponse{URL: url})
}

func (h *MeetingHandler) Invites(w http.ResponseWriter, r *http.Request) {
	projectID, meetingID, err := meetingIDs(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	actorID, ok := meetingActor(w, r)
	if !ok {
		return
	}
	invites, err := h.svc.ListInvites(r.Context(), projectID, meetingID, actorID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	items := make([]dto.MeetingInviteResponse, 0, len(invites))
	for _, invite := range invites {
		items = append(items, dto.MeetingInviteFromEntity(invite))
	}
	presenter.OK(w, r, map[string]any{"items": items})
}

func (h *MeetingHandler) CreateInvite(w http.ResponseWriter, r *http.Request) {
	projectID, meetingID, err := meetingIDs(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	actorID, ok := meetingActor(w, r)
	if !ok {
		return
	}
	var req dto.CreateMeetingInviteRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	invite, err := h.svc.CreateInvite(r.Context(), meetingdom.CreateInviteInput{
		ProjectID: projectID, MeetingID: meetingID, ActorID: actorID, Kind: req.Kind,
		MemberID: req.MemberID, GuestName: req.GuestName, GuestEmail: req.GuestEmail,
		Label: req.Label, MaxUses: req.MaxUses,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.MeetingInviteFromEntity(invite))
}

func (h *MeetingHandler) RevokeInvite(w http.ResponseWriter, r *http.Request) {
	projectID, meetingID, err := meetingIDs(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	actorID, ok := meetingActor(w, r)
	if !ok {
		return
	}
	inviteID, err := parseParamUUID(r, "inviteId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.RevokeInvite(r.Context(), projectID, meetingID, inviteID, actorID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

func (h *MeetingHandler) RespondToInvite(w http.ResponseWriter, r *http.Request) {
	projectID, meetingID, err := meetingIDs(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	actorID, ok := meetingActor(w, r)
	if !ok {
		return
	}
	inviteID, err := parseParamUUID(r, "inviteId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.RespondMeetingInviteRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if err := h.svc.RespondToInvite(r.Context(), projectID, meetingID, inviteID, actorID, req.Accept); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

func (h *MeetingHandler) GetGuestInvite(w http.ResponseWriter, r *http.Request) {
	view, err := h.svc.GetGuestInvite(r.Context(), chi.URLParam(r, "token"))
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.GuestMeetingInviteFromEntity(view))
}

func (h *MeetingHandler) JoinGuest(w http.ResponseWriter, r *http.Request) {
	var req dto.JoinMeetingRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	result, err := h.svc.Join(r.Context(), meetingdom.JoinInput{
		DisplayName: req.DisplayName, InviteToken: chi.URLParam(r, "token"),
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, result)
}

func (h *MeetingHandler) LiveKitWebhook(w http.ResponseWriter, r *http.Request) {
	if h.webhooks == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeMeetingsDisabled, "meeting webhooks are not configured"))
		return
	}
	event, err := h.webhooks.ReceiveWebhook(r)
	if err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeUnauthenticated, "invalid LiveKit webhook signature"))
		return
	}
	mapped := meetingdom.WebhookEvent{ID: event.GetId(), Type: event.GetEvent(), RoomName: event.GetRoom().GetName()}
	if event.GetParticipant() != nil {
		mapped.ParticipantIdentity = event.GetParticipant().GetIdentity()
	}
	if egress := event.GetEgressInfo(); egress != nil {
		mapped.EgressID = egress.GetEgressId()
		mapped.Error = egress.GetError()
		if mapped.RoomName == "" {
			mapped.RoomName = egress.GetRoomName()
		}
		mapped.StartedAt = unixNanosPtr(egress.GetStartedAt())
		mapped.EndedAt = unixNanosPtr(egress.GetEndedAt())
		if len(egress.GetFileResults()) > 0 {
			file := egress.GetFileResults()[0]
			mapped.ObjectKey = file.GetFilename()
			mapped.FileName = file.GetFilename()
			mapped.FileSize = file.GetSize()
			if mapped.StartedAt == nil {
				mapped.StartedAt = unixNanosPtr(file.GetStartedAt())
			}
			if mapped.EndedAt == nil {
				mapped.EndedAt = unixNanosPtr(file.GetEndedAt())
			}
		}
	}
	if err := h.svc.HandleWebhook(r.Context(), mapped); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

func encodeMeetingCursor(at time.Time, id uuid.UUID) string {
	return base64.RawURLEncoding.EncodeToString([]byte(at.UTC().Format(time.RFC3339Nano) + "|" + id.String()))
}

func decodeMeetingCursor(raw string) (*time.Time, *uuid.UUID, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil, nil
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, nil, apierr.New(apierr.CodeBadRequest, "invalid meeting cursor")
	}
	parts := strings.SplitN(string(decoded), "|", 2)
	if len(parts) != 2 {
		return nil, nil, apierr.New(apierr.CodeBadRequest, "invalid meeting cursor")
	}
	at, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return nil, nil, apierr.New(apierr.CodeBadRequest, "invalid meeting cursor")
	}
	id, err := uuid.Parse(parts[1])
	if err != nil {
		return nil, nil, apierr.New(apierr.CodeBadRequest, "invalid meeting cursor")
	}
	return &at, &id, nil
}

func unixNanosPtr(nanoseconds int64) *time.Time {
	if nanoseconds <= 0 {
		return nil
	}
	value := time.Unix(0, nanoseconds).UTC()
	return &value
}
