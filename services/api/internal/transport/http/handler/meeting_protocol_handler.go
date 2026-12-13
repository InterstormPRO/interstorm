package handler

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// ListProtocolTemplates returns the built-in base template plus the project's
// own templates. The base template has a zero ID and built_in=true.
func (h *MeetingHandler) ListProtocolTemplates(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	templates, err := h.svc.ListProtocolTemplates(r.Context(), projectID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	items := make([]dto.MeetingProtocolTemplateResponse, 0, len(templates))
	for _, template := range templates {
		items = append(items, dto.MeetingProtocolTemplateFromEntity(template))
	}
	presenter.OK(w, r, dto.MeetingProtocolTemplateListResponse{Items: items})
}

func (h *MeetingHandler) CreateProtocolTemplate(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	actorID, ok := meetingActor(w, r)
	if !ok {
		return
	}
	var req dto.MeetingProtocolTemplateRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	template, err := h.svc.CreateProtocolTemplate(r.Context(), req.ToInput(projectID, uuid.Nil, actorID))
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.MeetingProtocolTemplateFromEntity(template))
}

func (h *MeetingHandler) UpdateProtocolTemplate(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	templateID, err := parseParamUUID(r, "templateId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	actorID, ok := meetingActor(w, r)
	if !ok {
		return
	}
	var req dto.MeetingProtocolTemplateRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	template, err := h.svc.UpdateProtocolTemplate(r.Context(), req.ToInput(projectID, templateID, actorID))
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.MeetingProtocolTemplateFromEntity(template))
}

func (h *MeetingHandler) DeleteProtocolTemplate(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	templateID, err := parseParamUUID(r, "templateId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteProtocolTemplate(r.Context(), projectID, templateID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

func (h *MeetingHandler) SetDefaultProtocolTemplate(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	templateID, err := parseParamUUID(r, "templateId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.SetDefaultProtocolTemplate(r.Context(), projectID, templateID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

// GenerateProtocol queues a manual protocol generation. An omitted template_id
// means "project default, then the built-in base".
func (h *MeetingHandler) GenerateProtocol(w http.ResponseWriter, r *http.Request) {
	projectID, meetingID, err := meetingIDs(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	actorID, ok := meetingActor(w, r)
	if !ok {
		return
	}
	var req dto.GenerateMeetingProtocolRequest
	// An empty body is valid: it means "use the project default".
	if r.ContentLength > 0 && !middleware.BindJSON(w, r, &req) {
		return
	}
	meeting, err := h.svc.RequestProtocol(r.Context(), projectID, meetingID, actorID, req.TemplateID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Accepted(w, r, dto.MeetingFromEntity(meeting))
}
