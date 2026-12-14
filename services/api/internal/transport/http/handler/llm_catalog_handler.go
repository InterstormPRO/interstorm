package handler

import (
	"net/http"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	llmcatalogdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/llmcatalog"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/httpx"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// LLMCatalogHandler serves the superadmin catalog settings and the effective
// provider-keyed catalog consumed by every agent configuration form.
type LLMCatalogHandler struct {
	svc llmcatalogdom.Service
}

// NewLLMCatalogHandler returns a handler wired to the catalog service.
func NewLLMCatalogHandler(svc llmcatalogdom.Service) *LLMCatalogHandler {
	return &LLMCatalogHandler{svc: svc}
}

// GetAdmin handles GET /admin/settings/llm-catalog.
func (h *LLMCatalogHandler) GetAdmin(w http.ResponseWriter, r *http.Request) {
	catalog, err := h.svc.GetAdmin(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.LLMCatalogFromDomain(catalog))
}

// Update handles PUT /admin/settings/llm-catalog.
func (h *LLMCatalogHandler) Update(w http.ResponseWriter, r *http.Request) {
	id, ok := requireAccountID(w, r)
	if !ok {
		return
	}

	var req *dto.UpdateLLMCatalogRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if req == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "request body must be a JSON object"))
		return
	}

	catalog, err := h.svc.Update(r.Context(), llmcatalogdom.UpdateInput{
		DisabledProviders: req.DisabledProviders,
		ModelOverrides:    req.ModelOverrides,
	}, id)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.LLMCatalogFromDomain(catalog))
}

// GetEffective handles GET /agents/llm-models. It deliberately writes the raw
// provider map rather than the standard success envelope: existing agent forms
// and the agent-runner proxy fallback already consume this exact shape.
func (h *LLMCatalogHandler) GetEffective(w http.ResponseWriter, r *http.Request) {
	catalog, err := h.svc.Effective(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, dto.EffectiveLLMCatalogFromDomain(catalog))
}
