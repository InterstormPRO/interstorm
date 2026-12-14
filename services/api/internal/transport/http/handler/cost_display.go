package handler

import (
	"net/http"

	agentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/agent"
	settingsdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/settings"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/authz/iam"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
)

// costShaper reads the workspace cost-display modifiers once per request and
// decides whether the caller may still see the raw cost_usd (fail-closed: nil
// shaper, nil authorizer, or an authorization error → ShowRaw = false).
// Both ConversationHandler and AgentHandler carry one; wiring is optional.
type costShaper struct {
	settings   settingsdom.Service
	authorizer *iam.Authorizer
}

// WithCostDisplay attaches cost-display logic to ConversationHandler.
func (h *ConversationHandler) WithCostDisplay(svc settingsdom.Service, auth *iam.Authorizer) *ConversationHandler {
	h.costShaper = &costShaper{settings: svc, authorizer: auth}
	return h
}

// WithCostDisplay attaches cost-display logic to AgentHandler.
func (h *AgentHandler) WithCostDisplay(svc settingsdom.Service, auth *iam.Authorizer) *AgentHandler {
	h.costShaper = &costShaper{settings: svc, authorizer: auth}
	return h
}

// shape reads the settings singleton and resolves ShowRaw in one shot.
// It is designed to be called once at the top of a handler (before a loop
// that maps N conversations) so the DB round-trip is amortized.
func (cs *costShaper) shape(r *http.Request) costShape {
	if cs == nil {
		return costShape{} // zero-value: ShowRaw=false, Currency="" → DTO omits
	}
	ws, err := cs.settings.Get(r.Context())
	if err != nil {
		return costShape{} // fail-closed
	}
	showRaw := false
	if cs.authorizer != nil {
		principal, pErr := middleware.IAMPrincipalFrom(r)
		if pErr == nil {
			res, aErr := cs.authorizer.Authorize(r.Context(), principal, string(iam.ActionSettingsCostWrite), "settings")
			showRaw = aErr == nil && res.Allowed
		}
	}
	return costShape{ws: ws, showRaw: showRaw}
}

// costShape is the per-request settings snapshot that produces a
// ConversationCostView for every conversation in the response.
type costShape struct {
	ws      *settingsdom.WorkspaceSettings
	showRaw bool
}

// forConversation is the one-shot form endpoints that return a single
// conversation use; a list calls shape once and view per row instead, so two
// hundred rows cost one settings read.
func (cs *costShaper) forConversation(r *http.Request, c *agentdom.AgentConversation) dto.ConversationCostView {
	return cs.shape(r).view(c.CostUSD)
}

// view converts one conversation's raw USD cost into the caller's view.
func (s costShape) view(costUSD *float64) dto.ConversationCostView {
	if s.ws == nil {
		return dto.ConversationCostView{}
	}
	return dto.ConversationCostView{
		Currency: string(s.ws.CostCurrency),
		Display:  s.ws.DisplayCost(costUSD),
		ShowRaw:  s.showRaw,
	}
}
