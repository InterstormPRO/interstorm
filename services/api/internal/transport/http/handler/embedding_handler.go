package handler

import (
	"net/http"

	embeddingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/embedding"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// EmbeddingHandler serves the admin embedding-provider settings (phase 4,
// task 4.1): read, update, and the connection test. All three are gated by
// settings:write in the router — the provider decides how every KB document
// in the instance is vectorised, so it belongs with the other
// root-equivalent instance settings.
type EmbeddingHandler struct {
	svc embeddingdom.Service
}

// NewEmbeddingHandler returns an EmbeddingHandler wired to the embedding service.
func NewEmbeddingHandler(svc embeddingdom.Service) *EmbeddingHandler {
	return &EmbeddingHandler{svc: svc}
}

// GetSettings handles GET /admin/settings/embedding.
func (h *EmbeddingHandler) GetSettings(w http.ResponseWriter, r *http.Request) {
	stored, err := h.svc.Get(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.EmbeddingSettingsFromDomain(stored, h.svc.Catalog()))
}

// UpdateSettings handles PUT /admin/settings/embedding.
func (h *EmbeddingHandler) UpdateSettings(w http.ResponseWriter, r *http.Request) {
	id, ok := requireAccountID(w, r)
	if !ok {
		return
	}

	var req dto.UpdateEmbeddingSettingsRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	stored, err := h.svc.Update(r.Context(), embeddingdom.UpdateInput{
		Provider: embeddingdom.Provider(req.Provider),
		BaseURL:  req.BaseURL,
		Model:    req.Model,
		APIKey:   req.APIKey,
	}, id)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.EmbeddingSettingsFromDomain(stored, h.svc.Catalog()))
}

// TestSettings handles POST /admin/settings/embedding/test.
//
// Two failure shapes, deliberately different:
//   - invalid input (unknown model, missing base_url/key) is the admin's
//     request being wrong → 400 through the presenter;
//   - the provider refusing or not answering → 200 {ok: false, error}, so the
//     page can render the diagnostic ("connection refused", "401 ...") next to
//     the form instead of a generic toast.
func (h *EmbeddingHandler) TestSettings(w http.ResponseWriter, r *http.Request) {
	var override *embeddingdom.UpdateInput
	if r.ContentLength != 0 {
		var req dto.TestEmbeddingSettingsRequest
		if !middleware.BindJSON(w, r, &req) {
			return
		}
		override = &embeddingdom.UpdateInput{
			Provider: embeddingdom.Provider(req.Provider),
			BaseURL:  req.BaseURL,
			Model:    req.Model,
			APIKey:   req.APIKey,
		}
	}

	result, err := h.svc.Test(r.Context(), override)
	if err != nil {
		if embeddingdom.IsValidationError(err) {
			presenter.Error(w, r, err)
			return
		}
		presenter.OK(w, r, dto.EmbeddingTestResponse{OK: false, Error: err.Error()})
		return
	}
	presenter.OK(w, r, dto.EmbeddingTestFromDomain(result))
}
