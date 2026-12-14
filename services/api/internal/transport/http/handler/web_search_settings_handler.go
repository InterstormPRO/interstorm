package handler

import (
	"net/http"

	websearchdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/websearch"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// WebSearchSettingsHandler serves the admin form that decides which search engine
// the agents' web tools ask, its credentials, and the live probe that proves the
// provider answers before the row is saved.
//
// Every route is gated by settings.llm:write in the router — the same privilege as
// the LLM catalog and the document-automation provider, because this row sends
// outbound traffic to an administrator-chosen endpoint. A lower-privileged writer
// who could set a base URL could turn the API process into an SSRF pivot, which is
// exactly the reason SearXNG's address is a platform setting and never an agent's
// or a project's.
type WebSearchSettingsHandler struct {
	svc websearchdom.Admin
}

// NewWebSearchSettingsHandler returns the handler over the settings resolver.
func NewWebSearchSettingsHandler(svc websearchdom.Admin) *WebSearchSettingsHandler {
	return &WebSearchSettingsHandler{svc: svc}
}

// GetSettings handles GET /admin/settings/web-search.
//
// The row is read through the same resolver the tools use, so what the form shows
// is what a search will actually do — including a provider that only the
// environment names.
func (h *WebSearchSettingsHandler) GetSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := h.svc.Settings(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.WebSearchSettingsFromEntity(settings))
}

// UpdateSettings handles PUT /admin/settings/web-search.
func (h *WebSearchSettingsHandler) UpdateSettings(w http.ResponseWriter, r *http.Request) {
	accountID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	var req dto.UpdateWebSearchSettingsRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	settings, err := h.svc.UpdateSettings(r.Context(), req.ToInput(), accountID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.WebSearchSettingsFromEntity(settings))
}

// TestSettings handles POST /admin/settings/web-search/test.
//
// An engine's refusal is reported as 200 {ok: false, status, detail}: the form
// shows the answer next to the field that caused it, which is the only way an
// administrator learns the difference between a bad key and a blocked address. A
// malformed form stays a 400 through the presenter.
func (h *WebSearchSettingsHandler) TestSettings(w http.ResponseWriter, r *http.Request) {
	var req dto.UpdateWebSearchSettingsRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	result, err := h.svc.TestSettings(r.Context(), req.ToInput())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.WebSearchTestFromEntity(result))
}
