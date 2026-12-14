package handler

import (
	"errors"
	"net/http"

	meetingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/meeting"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// MeetingProviderHandler serves the admin meeting-provider settings: the
// transcription (STT) and protocol (LLM) blocks plus their connection probes.
// Every route is gated by settings:write in the router, exactly like the
// embedding provider: the base URLs are administrator-supplied, so only a
// root-equivalent instance permission may point them anywhere.
type MeetingProviderHandler struct {
	svc meetingdom.Service
}

// NewMeetingProviderHandler returns the handler over the meetings service.
func NewMeetingProviderHandler(svc meetingdom.Service) *MeetingProviderHandler {
	return &MeetingProviderHandler{svc: svc}
}

// GetSettings handles GET /admin/settings/meetings.
func (h *MeetingProviderHandler) GetSettings(w http.ResponseWriter, r *http.Request) {
	stored, err := h.svc.ProviderSettings(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.MeetingProviderSettingsFromEntity(stored))
}

// UpdateSTTSettings handles PUT /admin/settings/meetings/stt. The protocol
// block is untouched, so the two forms never overwrite each other.
func (h *MeetingProviderHandler) UpdateSTTSettings(w http.ResponseWriter, r *http.Request) {
	accountID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	var req dto.UpdateMeetingSTTSettingsRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	stored, err := h.svc.UpdateSTTSettings(r.Context(), req.ToInput(), accountID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.MeetingProviderSettingsFromEntity(stored))
}

// TestSTTSettings handles POST /admin/settings/meetings/stt/test.
//
// A provider refusal is reported as 200 {ok: false, detail}: the form shows
// the diagnostic inline. A malformed request (bad URL shape, no model) stays a
// 400 through the presenter.
func (h *MeetingProviderHandler) TestSTTSettings(w http.ResponseWriter, r *http.Request) {
	var req dto.UpdateMeetingSTTSettingsRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	result, err := h.svc.TestSTTSettings(r.Context(), req.ToInput())
	if err != nil {
		if isValidationError(err) {
			presenter.Error(w, r, err)
			return
		}
		presenter.OK(w, r, dto.MeetingProviderTestResponse{OK: false, Detail: err.Error()})
		return
	}
	presenter.OK(w, r, dto.MeetingProviderTestFromEntity(result))
}

// UpdateLLMSettings handles PUT /admin/settings/meetings/llm.
func (h *MeetingProviderHandler) UpdateLLMSettings(w http.ResponseWriter, r *http.Request) {
	accountID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	var req dto.UpdateMeetingLLMSettingsRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	stored, err := h.svc.UpdateLLMSettings(r.Context(), req.ToInput(), accountID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.MeetingProviderSettingsFromEntity(stored))
}

// TestLLMSettings handles POST /admin/settings/meetings/llm/test.
func (h *MeetingProviderHandler) TestLLMSettings(w http.ResponseWriter, r *http.Request) {
	var req dto.UpdateMeetingLLMSettingsRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	result, err := h.svc.TestLLMSettings(r.Context(), req.ToInput())
	if err != nil {
		if isValidationError(err) {
			presenter.Error(w, r, err)
			return
		}
		presenter.OK(w, r, dto.MeetingProviderTestResponse{OK: false, Detail: err.Error()})
		return
	}
	presenter.OK(w, r, dto.MeetingProviderTestFromEntity(result))
}

// isValidationError reports whether err is a rejected request body rather than
// a provider-side failure.
func isValidationError(err error) bool {
	return errors.Is(err, meetingdom.ErrInvalidProviderSettings) || errors.Is(err, meetingdom.ErrProviderEncryptionUnavailable)
}
