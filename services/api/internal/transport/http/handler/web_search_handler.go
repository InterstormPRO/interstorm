package handler

import (
	"errors"
	"net/http"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	websearchdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/websearch"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// WebSearchHandler serves the web tools an agent itself calls:
// web_search, web_fetch and save_page_to_knowledge.
//
// All three routes are agent self-service, exactly like the memory, rag and SQL
// tools beside them: the caller is identified by its own API key, and no human
// permission is in the path. What replaces the permission is a pair of switches —
// the deployment's and this agent's own — plus the per-minute and per-day budgets,
// all of which live in the service so that no tool can forget one.
//
// The network call happens here and nowhere else. A chat loop without a sandbox, a
// Goose container and a provider CLI all reach the engine through this process, so
// the address guard, the cache and the limits are not a suggestion an agent can
// route around.
type WebSearchHandler struct {
	svc websearchdom.Tools
}

// NewWebSearchHandler returns a handler wired to the web tools.
func NewWebSearchHandler(svc websearchdom.Tools) *WebSearchHandler {
	return &WebSearchHandler{svc: svc}
}

// Search handles POST /agents/me/web/search.
//
// An empty answer is a 200 with status "empty": the model should read it as "no
// results for these words" and try other words, not as a failed call. Only a
// malformed request or an infrastructure failure becomes an HTTP error.
func (h *WebSearchHandler) Search(w http.ResponseWriter, r *http.Request) {
	agentID, ok := middleware.AgentIDFromRequest(r)
	if !ok {
		presenter.Error(w, r, apierr.New(apierr.CodeUnauthenticated, "agent identity required"))
		return
	}
	var req dto.WebSearchRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	out, err := h.svc.Search(r.Context(), websearchdom.SearchInput{
		AgentID:  agentID,
		Query:    req.Query,
		Top:      req.Top,
		FetchTop: req.FetchTop,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.WebSearchFromEntity(out))
}

// Fetch handles POST /agents/me/web/fetch.
func (h *WebSearchHandler) Fetch(w http.ResponseWriter, r *http.Request) {
	agentID, ok := middleware.AgentIDFromRequest(r)
	if !ok {
		presenter.Error(w, r, apierr.New(apierr.CodeUnauthenticated, "agent identity required"))
		return
	}
	var req dto.WebFetchRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	out, err := h.svc.Fetch(r.Context(), websearchdom.FetchInput{AgentID: agentID, URL: req.URL})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.WebFetchFromEntity(out))
}

// SaveSource handles POST /agents/me/rag/sources.
//
// It is the knowledge base's own link ingest behind two extra walls: the base must
// be one this agent is bound to (403 otherwise, the same rule as rag search), and
// the agent's daily save budget must still have room. Nothing calls it as a side
// effect of a search — storing a page keeps it refetched forever, so it stays an
// explicit decision.
func (h *WebSearchHandler) SaveSource(w http.ResponseWriter, r *http.Request) {
	agentID, ok := middleware.AgentIDFromRequest(r)
	if !ok {
		presenter.Error(w, r, apierr.New(apierr.CodeUnauthenticated, "agent identity required"))
		return
	}
	var req dto.SaveWebPageRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	out, err := h.svc.Save(r.Context(), websearchdom.SaveInput{
		AgentID: agentID,
		KBID:    req.KBID,
		URL:     req.URL,
	})
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SaveWebPageFromEntity(out))
}

// writeError maps the service's sentinels onto the API's error codes the way the
// rag handler does: a blank query or missing kb_id is the caller's mistake (400),
// an unbound base is a refusal (403), and everything the engine itself did —
// refused, unconfigured, out of budget — stays a status in a 200 body, because a
// tool answer is prose for a model rather than an HTTP code for a client.
func (h *WebSearchHandler) writeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, websearchdom.ErrQueryRequired):
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "query is required"))
	case errors.Is(err, websearchdom.ErrURLRequired):
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "url is required"))
	case errors.Is(err, websearchdom.ErrKBRequired):
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "kb_id is required"))
	case errors.Is(err, websearchdom.ErrNotBound):
		presenter.Error(w, r, apierr.New(apierr.CodeForbidden, "the agent is not bound to this knowledge base"))
	default:
		presenter.Error(w, r, err)
	}
}
