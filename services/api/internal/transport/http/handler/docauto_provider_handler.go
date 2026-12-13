package handler

import (
	"net/http"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// DocautoProviderHandler serves the admin tab that decides where the document blocks'
// extraction model comes from and which tiers may read a scan, plus the connection
// probe of each. Every route is gated by settings.llm:write in the router — the same
// privilege as the LLM catalog, because this row sends work to a paid endpoint just
// like that one does, and the base URLs are administrator-supplied, so a
// lower-privileged writer could turn them into an SSRF pivot.
type DocautoProviderHandler struct {
	svc docautodom.ProviderAdmin
}

// NewDocautoProviderHandler returns the handler over the provider resolver.
func NewDocautoProviderHandler(svc docautodom.ProviderAdmin) *DocautoProviderHandler {
	return &DocautoProviderHandler{svc: svc}
}

// settings answers with the stored row and the tier states resolved from it. Both reads
// hit the same settings row, and a tier list the row contradicts would be worse than an
// error, so a failure of either is the response.
func (h *DocautoProviderHandler) settings(w http.ResponseWriter, r *http.Request, stored *docautodom.ProviderSettings) {
	tiers, err := h.svc.RecognitionStatus(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DocautoProviderSettingsFromEntity(stored, tiers))
}

// GetSettings handles GET /admin/settings/docauto-providers.
func (h *DocautoProviderHandler) GetSettings(w http.ResponseWriter, r *http.Request) {
	stored, err := h.svc.Settings(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	h.settings(w, r, stored)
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
	h.settings(w, r, stored)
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

// TestRecognition handles POST /admin/settings/docauto-providers/recognition-test.
//
// One tier is probed, about the values on the screen rather than the saved row: the
// worker is pinged and the two paid tiers read an image this server drew. A tier that
// cannot answer comes back ok:false with its own words, for the same reason the
// extraction probe does — the diagnostic belongs next to the field that caused it.
func (h *DocautoProviderHandler) TestRecognition(w http.ResponseWriter, r *http.Request) {
	var req dto.TestDocautoRecognitionRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	result, err := h.svc.TestRecognition(r.Context(), req.Tier, req.ToInput())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DocautoProviderTestFromEntity(result))
}
