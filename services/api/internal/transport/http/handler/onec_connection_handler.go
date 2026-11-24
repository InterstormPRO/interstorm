package handler

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	onecdom "github.com/Paca-AI/api/internal/domain/onec"
	"github.com/Paca-AI/api/internal/transport/http/dto"
	"github.com/Paca-AI/api/internal/transport/http/middleware"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
)

// OnecConnectionHandler serves the workspace's 1C connections (phase 5, task
// 5.4), the per-agent bindings of the agent settings' "Знания и данные" tab
// (task 5.5), and the read-only tool surface an agent reaches with its own API
// key.
//
// Management is admin territory, exactly like the SQL connectors: the router
// gates every write — including the connection test, which calls an
// administrator-chosen address — on settings:write. Reading the list is open to
// any signed-in member, because the agent settings form draws its binding
// checkboxes from it; binding takes agents:write on that agent.
//
// The /agents/me/onec/* routes are the opposite: the calling agent's API key is
// the whole authorization, and the only publications it can read are the ones
// bound to it and enabled. Every one of those routes is a GET; there is no
// write verb anywhere in this handler, which is the 1C connector's read-only
// promise made at the transport layer.
type OnecConnectionHandler struct {
	svc onecdom.Service
}

// NewOnecConnectionHandler returns a handler wired to the 1C connection
// service.
func NewOnecConnectionHandler(svc onecdom.Service) *OnecConnectionHandler {
	return &OnecConnectionHandler{svc: svc}
}

// List handles GET /onec-connections.
func (h *OnecConnectionHandler) List(w http.ResponseWriter, r *http.Request) {
	connections, err := h.svc.List(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.OnecConnectionsResponse{Items: dto.OnecConnectionsFromEntities(connections)})
}

// Get handles GET /onec-connections/{connectionId}.
func (h *OnecConnectionHandler) Get(w http.ResponseWriter, r *http.Request) {
	connectionID, err := parseOnecConnectionID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	connection, err := h.svc.Get(r.Context(), connectionID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.OnecConnectionFromEntity(connection))
}

// Create handles POST /onec-connections.
func (h *OnecConnectionHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req dto.CreateOnecConnectionRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	creatorID, ok := requireAccountID(w, r)
	if !ok {
		return
	}

	connection, err := h.svc.Create(r.Context(), onecdom.CreateInput{
		Name:      req.Name,
		URL:       req.URL,
		Database:  req.Database,
		Username:  req.Username,
		Password:  req.Password,
		CreatedBy: &creatorID,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.OnecConnectionFromEntity(connection))
}

// Update handles PATCH /onec-connections/{connectionId}.
func (h *OnecConnectionHandler) Update(w http.ResponseWriter, r *http.Request) {
	connectionID, err := parseOnecConnectionID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.UpdateOnecConnectionRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	connection, err := h.svc.Update(r.Context(), connectionID, onecdom.UpdateInput{
		Name:     req.Name,
		URL:      req.URL,
		Database: req.Database,
		Username: req.Username,
		Password: req.Password,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.OnecConnectionFromEntity(connection))
}

// Delete handles DELETE /onec-connections/{connectionId}. Bindings follow by
// ON DELETE CASCADE.
func (h *OnecConnectionHandler) Delete(w http.ResponseWriter, r *http.Request) {
	connectionID, err := parseOnecConnectionID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.Delete(r.Context(), connectionID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

// Test handles POST /onec-connections/{connectionId}/test: read the stored
// publication's $metadata and report what answered. A refusal is a 200 with
// ok=false and the diagnostic.
func (h *OnecConnectionHandler) Test(w http.ResponseWriter, r *http.Request) {
	connectionID, err := parseOnecConnectionID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	result, err := h.svc.Test(r.Context(), connectionID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.OnecConnectionTestFromDomain(result))
}

// MyConnections handles GET /agents/me/onec/connections: the publications the
// calling agent may read. Disabled bindings are left out.
func (h *OnecConnectionHandler) MyConnections(w http.ResponseWriter, r *http.Request) {
	agentID, ok := requireCallerAgent(w, r)
	if !ok {
		return
	}
	bindings, err := h.svc.Bindings(r.Context(), agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.OnecToolConnectionsResponse{Items: dto.OnecToolConnectionsFromBindings(bindings)})
}

// MyEntities handles GET /agents/me/onec/{connectionId}/entities.
func (h *OnecConnectionHandler) MyEntities(w http.ResponseWriter, r *http.Request) {
	agentID, ok := requireCallerAgent(w, r)
	if !ok {
		return
	}
	connectionID, err := parseOnecConnectionID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	entities, err := h.svc.ListEntities(r.Context(), agentID, connectionID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.OnecEntitiesResponse{Items: dto.OnecEntitiesFromEntities(entities)})
}

// MyEntityData handles GET
// /agents/me/onec/{connectionId}/entities/{entity}/data?filter=&top=&skip=.
// A GET, not a POST: the 1C connector reads and nothing else, and the verb says
// so to anyone reading the route table.
func (h *OnecConnectionHandler) MyEntityData(w http.ResponseWriter, r *http.Request) {
	agentID, ok := requireCallerAgent(w, r)
	if !ok {
		return
	}
	connectionID, err := parseOnecConnectionID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	entity := strings.TrimSpace(chi.URLParam(r, "entity"))
	if entity == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid entity name"))
		return
	}

	query := r.URL.Query()
	top, err := parseOnecWindow(query.Get("top"), "top")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	skip, err := parseOnecWindow(query.Get("skip"), "skip")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	page, err := h.svc.EntityData(r.Context(), agentID, connectionID, entity, query.Get("filter"), top, skip)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.OnecDataFromDomain(page))
}

// ListBindings handles GET on both agent paths: the connections the agent is
// bound to, enabled or not.
func (h *OnecConnectionHandler) ListBindings(w http.ResponseWriter, r *http.Request) {
	agentID, err := parseAgentID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	bindings, err := h.svc.Bindings(r.Context(), agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.OnecBindingsResponse{Items: dto.OnecBindingsFromEntities(bindings)})
}

// SetBindings handles PUT on both agent paths: the body's connection_ids
// become the agent's exact binding set.
func (h *OnecConnectionHandler) SetBindings(w http.ResponseWriter, r *http.Request) {
	agentID, err := parseAgentID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.SetOnecBindingsRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	bindings, err := h.svc.SetBindings(r.Context(), agentID, req.ConnectionIDs)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.OnecBindingsResponse{Items: dto.OnecBindingsFromEntities(bindings)})
}

// parseOnecConnectionID reads {connectionId} from the path.
func parseOnecConnectionID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "connectionId"))
	if err != nil {
		return uuid.Nil, apierr.New(apierr.CodeBadRequest, "invalid onec connection id")
	}
	return id, nil
}

// parseOnecWindow reads an integer window parameter; an empty value is zero,
// which the service fills with its default.
func parseOnecWindow(raw, name string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 0 {
		return 0, apierr.New(apierr.CodeBadRequest, `the "`+name+`" query parameter must be a non-negative integer`)
	}
	return value, nil
}
