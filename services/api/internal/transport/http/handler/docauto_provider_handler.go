package handler

import (
	"net/http"

	docautodom "github.com/Paca-AI/api/internal/domain/docauto"
	"github.com/Paca-AI/api/internal/transport/http/dto"
	"github.com/Paca-AI/api/internal/transport/http/middleware"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
)

// DocautoProviderHandler serves the admin tab that decides where the document
// blocks' extraction model comes from, its connection probe, and the read-only
// recognition diagnostics. Every route is gated by settings.llm:write in the
// router — the same privilege as the LLM catalog, because this row sends work to
// a paid endpoint just like that one does, and the base URL is administrator-
// supplied, so a lower-privileged writer could turn it into an SSRF pivot.
type DocautoProviderHandler struct {
	svc docautodom.ProviderAdmin
}

// NewDocautoProviderHandler returns the handler over the provider resolver.
func NewDocautoProviderHandler(svc docautodom.ProviderAdmin) *DocautoProviderHandler {
	return &DocautoProviderHandler{svc: svc}
}

// GetSettings handles GET /admin/settings/docauto-providers.
func (h *DocautoProviderHandler) GetSettings(w http.ResponseWriter, r *http.Request) {
	stored, err := h.svc.Settings(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DocautoProviderSettingsFromEntity(stored, h.svc.RecognitionStatus(r.Context())))
}

// UpdateSettings handles PUT /admin/settings/docauto-providers.
func (h *DocautoProviderHandler) UpdateSettings(w http.ResponseWriter, r *http.Request) {
	accountID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	var req dto.UpdateDocautoProviderSettingsRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	stored, err := h.svc.UpdateSettings(r.Context(), req.ToInput(), accountID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DocautoProviderSettingsFromEntity(stored, h.svc.RecognitionStatus(r.Context())))
}

// TestSettings handles POST /admin/settings/docauto-providers/test.
//
// A provider refusal is reported as 200 {ok: false, detail}: the form shows the
// diagnostic inline, next to the field that caused it. A malformed form (bad URL
// shape, unknown source) stays a 400 through the presenter.
func (h *DocautoProviderHandler) TestSettings(w http.ResponseWriter, r *http.Request) {
	var req dto.UpdateDocautoProviderSettingsRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	result, err := h.svc.TestSettings(r.Context(), req.ToInput())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DocautoProviderTestFromEntity(result))
}
