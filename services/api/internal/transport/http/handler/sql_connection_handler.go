package handler

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	sqlconndom "github.com/Paca-AI/api/internal/domain/sqlconn"
	"github.com/Paca-AI/api/internal/transport/http/dto"
	"github.com/Paca-AI/api/internal/transport/http/middleware"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
)

// SQLConnectionHandler serves the workspace's SQL connections (phase 5, task
// 5.1), the per-agent bindings of the agent settings' "Знания и данные" tab,
// and the read-only tool surface an agent reaches with its own API key (task
// 5.2).
//
// Management is admin territory: the router gates every write — including the
// connection test, which opens an attacker-chosen address — on settings:write,
// the same root-equivalent tier as the embedding provider, because a
// connection is shared by every agent bound to it. Reading the list is open to
// any signed-in member, because the agent settings form draws its binding
// checkboxes from it; binding takes agents:write on that agent, which the
// binding routes already require.
//
// The /agents/me/sql/* routes are the opposite: the calling agent's API key is
// the whole authorization, exactly like /agents/me/memories and
// /agents/me/rag/*, and the only connections it can touch are the ones bound
// to it and enabled.
type SQLConnectionHandler struct {
	svc sqlconndom.Service
}

// NewSQLConnectionHandler returns a handler wired to the SQL connection
// service.
func NewSQLConnectionHandler(svc sqlconndom.Service) *SQLConnectionHandler {
	return &SQLConnectionHandler{svc: svc}
}

// List handles GET /sql-connections.
func (h *SQLConnectionHandler) List(w http.ResponseWriter, r *http.Request) {
	connections, err := h.svc.List(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SQLConnectionsResponse{Items: dto.SQLConnectionsFromEntities(connections)})
}

// Get handles GET /sql-connections/{connectionId}.
func (h *SQLConnectionHandler) Get(w http.ResponseWriter, r *http.Request) {
	connectionID, err := parseSQLConnectionID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	connection, err := h.svc.Get(r.Context(), connectionID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SQLConnectionFromEntity(connection))
}

// Create handles POST /sql-connections.
func (h *SQLConnectionHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req dto.CreateSQLConnectionRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	creatorID, ok := requireAccountID(w, r)
	if !ok {
		return
	}

	connection, err := h.svc.Create(r.Context(), sqlconndom.CreateInput{
		Name:      req.Name,
		Engine:    sqlconndom.Engine(req.Engine),
		Host:      req.Host,
		Port:      req.Port,
		Database:  req.Database,
		Username:  req.Username,
		Password:  req.Password,
		TLSMode:   sqlconndom.TLSMode(req.TLSMode),
		CreatedBy: &creatorID,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.SQLConnectionFromEntity(connection))
}

// Update handles PATCH /sql-connections/{connectionId}.
func (h *SQLConnectionHandler) Update(w http.ResponseWriter, r *http.Request) {
	connectionID, err := parseSQLConnectionID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.UpdateSQLConnectionRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	in := sqlconndom.UpdateInput{
		Name:     req.Name,
		Host:     req.Host,
		Port:     req.Port,
		Database: req.Database,
		Username: req.Username,
		Password: req.Password,
	}
	if req.Engine != nil {
		engine := sqlconndom.Engine(*req.Engine)
		in.Engine = &engine
	}
	if req.TLSMode != nil {
		mode := sqlconndom.TLSMode(*req.TLSMode)
		in.TLSMode = &mode
	}

	connection, err := h.svc.Update(r.Context(), connectionID, in)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SQLConnectionFromEntity(connection))
}

// Delete handles DELETE /sql-connections/{connectionId}. Bindings follow by
// ON DELETE CASCADE.
func (h *SQLConnectionHandler) Delete(w http.ResponseWriter, r *http.Request) {
	connectionID, err := parseSQLConnectionID(r)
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

// Test handles POST /sql-connections/{connectionId}/test: open the stored
// connection and report what answered. A refusal is a 200 with ok=false and
// the driver's message — the page shows it next to the form.
func (h *SQLConnectionHandler) Test(w http.ResponseWriter, r *http.Request) {
	connectionID, err := parseSQLConnectionID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	result, err := h.svc.Test(r.Context(), connectionID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SQLConnectionTestFromDomain(result))
}

// MyConnections handles GET /agents/me/sql/connections: the connections the
// calling agent may query. Disabled bindings are left out — a connection the
// agent cannot use has no place in a list it chooses from.
func (h *SQLConnectionHandler) MyConnections(w http.ResponseWriter, r *http.Request) {
	agentID, ok := requireCallerAgent(w, r)
	if !ok {
		return
	}
	bindings, err := h.svc.Bindings(r.Context(), agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SQLToolConnectionsResponse{Items: dto.SQLToolConnectionsFromBindings(bindings)})
}

// MyTables handles GET /agents/me/sql/{connectionId}/tables.
func (h *SQLConnectionHandler) MyTables(w http.ResponseWriter, r *http.Request) {
	agentID, ok := requireCallerAgent(w, r)
	if !ok {
		return
	}
	connectionID, err := parseSQLConnectionID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	tables, err := h.svc.ListTables(r.Context(), agentID, connectionID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SQLTablesResponse{Items: dto.SQLTablesFromEntities(tables)})
}

// MyTableSchema handles GET
// /agents/me/sql/{connectionId}/columns?schema=&table=.
func (h *SQLConnectionHandler) MyTableSchema(w http.ResponseWriter, r *http.Request) {
	agentID, ok := requireCallerAgent(w, r)
	if !ok {
		return
	}
	connectionID, err := parseSQLConnectionID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	schema := strings.TrimSpace(r.URL.Query().Get("schema"))
	table := strings.TrimSpace(r.URL.Query().Get("table"))
	if schema == "" || table == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, `the "schema" and "table" query parameters are required`))
		return
	}
	columns, err := h.svc.TableSchema(r.Context(), agentID, connectionID, schema, table)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SQLColumnsResponse{Items: dto.SQLColumnsFromEntities(columns)})
}

// MyQuery handles POST /agents/me/sql/{connectionId}/query. The statement is
// checked by platform/sqlguard before the server is opened, and the answer is
// capped, so a mistake costs one refused call rather than a table dump.
func (h *SQLConnectionHandler) MyQuery(w http.ResponseWriter, r *http.Request) {
	agentID, ok := requireCallerAgent(w, r)
	if !ok {
		return
	}
	connectionID, err := parseSQLConnectionID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.SQLQueryRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	result, err := h.svc.Query(r.Context(), agentID, connectionID, req.Query)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SQLQueryFromDomain(result))
}

// ListBindings handles GET on both agent paths: the connections the agent is
// bound to, enabled or not.
func (h *SQLConnectionHandler) ListBindings(w http.ResponseWriter, r *http.Request) {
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
	presenter.OK(w, r, dto.SQLBindingsResponse{Items: dto.SQLBindingsFromEntities(bindings)})
}

// SetBindings handles PUT on both agent paths: the body's connection_ids
// become the agent's exact binding set.
func (h *SQLConnectionHandler) SetBindings(w http.ResponseWriter, r *http.Request) {
	agentID, err := parseAgentID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.SetSQLBindingsRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	bindings, err := h.svc.SetBindings(r.Context(), agentID, req.ConnectionIDs)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.SQLBindingsResponse{Items: dto.SQLBindingsFromEntities(bindings)})
}

// parseSQLConnectionID reads {connectionId} from the path.
func parseSQLConnectionID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "connectionId"))
	if err != nil {
		return uuid.Nil, apierr.New(apierr.CodeBadRequest, "invalid sql connection id")
	}
	return id, nil
}

// requireCallerAgent resolves the calling agent from its API key and answers
// 401 when the request carries no agent identity. These routes deliberately
// take no human permission: an agent has none, and the binding check inside
// the service is what limits it to the connections it was given.
func requireCallerAgent(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	agentID, ok := middleware.AgentIDFromRequest(r)
	if !ok {
		presenter.Error(w, r, apierr.New(apierr.CodeUnauthenticated, "agent identity required"))
		return uuid.Nil, false
	}
	return agentID, true
}
