package handler

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// AutomationBlockHandler serves the superadmin switch that takes built-in
// automation blocks away from the builder. Disabling a block keeps existing
// automations running; it only stops new nodes of that type from being
// created or edited, so an operator can retire a block without breaking live
// processes.
type AutomationBlockHandler struct {
	svc automationdom.BlockSettingsService
}

// NewAutomationBlockHandler returns a handler over the block registry.
func NewAutomationBlockHandler(svc automationdom.BlockSettingsService) *AutomationBlockHandler {
	return &AutomationBlockHandler{svc: svc}
}

// List handles GET /admin/automation-blocks.
func (h *AutomationBlockHandler) List(w http.ResponseWriter, r *http.Request) {
	blocks, err := h.svc.List(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := make([]dto.AutomationBlockResponse, 0, len(blocks))
	for _, b := range blocks {
		resp = append(resp, dto.AutomationBlockFromEntity(b))
	}
	presenter.OK(w, r, resp)
}

// Update handles PUT /admin/automation-blocks/{blockType}.
func (h *AutomationBlockHandler) Update(w http.ResponseWriter, r *http.Request) {
	blockType := chi.URLParam(r, "blockType")
	var req dto.UpdateAutomationBlockRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	actorID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	block, err := h.svc.Set(r.Context(), blockType, req.Enabled, actorID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.AutomationBlockFromEntity(block))
}
