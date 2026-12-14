package dto

import (
	"time"

	"github.com/google/uuid"

	sqlconndom "github.com/InterstormPRO/interstorm/services/api/internal/domain/sqlconn"
)

// SQLConnectionResponse is one connection in the admin "Подключения" screen.
// The password is never part of it: HasPassword tells the form whether a
// stored one exists, and only a new value replaces it.
type SQLConnectionResponse struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	// ProjectID is the owning project; nil means workspace-wide, which a
	// project-scoped screen shows read-only.
	ProjectID *uuid.UUID `json:"project_id"`
	// Engine is postgresql, mysql or sqlserver.
	Engine   string `json:"engine"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Database string `json:"database"`
	Username string `json:"username"`
	// HasPassword reports whether a password is stored. False on a server
	// that accepts password-less access.
	HasPassword bool   `json:"has_password"`
	TLSMode     string `json:"tls_mode"`
	// ReadOnly is always true: the agent tools refuse anything but
	// SELECT/SHOW/EXPLAIN, and the UI says so instead of offering a switch.
	ReadOnly  bool      `json:"read_only"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// SQLConnectionsResponse is the connection list.
type SQLConnectionsResponse struct {
	Items []SQLConnectionResponse `json:"items"`
}

// CreateSQLConnectionRequest is the body of POST /sql-connections. An empty
// port takes the engine's default; an empty tls_mode means "disable".
type CreateSQLConnectionRequest struct {
	Name     string `json:"name"`
	Engine   string `json:"engine"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Database string `json:"database"`
	Username string `json:"username"`
	Password string `json:"password"`
	TLSMode  string `json:"tls_mode"`
}

// UpdateSQLConnectionRequest is a partial update: nil fields are left alone.
// A nil password keeps the stored one; an empty string clears it.
type UpdateSQLConnectionRequest struct {
	Name     *string `json:"name"`
	Engine   *string `json:"engine"`
	Host     *string `json:"host"`
	Port     *int    `json:"port"`
	Database *string `json:"database"`
	Username *string `json:"username"`
	Password *string `json:"password"`
	TLSMode  *string `json:"tls_mode"`
}

// SQLConnectionTestResponse is the answer to "проверить подключение". A server
// that refused is a 200 with ok=false and the driver's message, so the form
// can show the diagnostic instead of a generic error toast.
type SQLConnectionTestResponse struct {
	OK            bool   `json:"ok"`
	LatencyMS     int64  `json:"latency_ms"`
	ServerVersion string `json:"server_version"`
	Error         string `json:"error,omitempty"`
}

// SQLBindingResponse is one agent → connection grant, with the connection's
// name and engine so the agent settings tab can draw its list without a
// second call.
type SQLBindingResponse struct {
	AgentID      uuid.UUID `json:"agent_id"`
	ConnectionID uuid.UUID `json:"connection_id"`
	Name         string    `json:"name"`
	Engine       string    `json:"engine"`
	Enabled      bool      `json:"enabled"`
	CreatedAt    time.Time `json:"created_at"`
}

// SQLBindingsResponse is an agent's binding set.
type SQLBindingsResponse struct {
	Items []SQLBindingResponse `json:"items"`
}

// SetSQLBindingsRequest replaces an agent's binding set: every listed
// connection is bound, everything else is unbound. Duplicates are ignored.
type SetSQLBindingsRequest struct {
	ConnectionIDs []uuid.UUID `json:"connection_ids"`
}

// SQLConnectionFromEntity maps one connection to its response.
func SQLConnectionFromEntity(c *sqlconndom.Connection) SQLConnectionResponse {
	return SQLConnectionResponse{
		ID:          c.ID,
		Name:        c.Name,
		ProjectID:   c.ProjectID,
		Engine:      string(c.Engine),
		Host:        c.Host,
		Port:        c.Port,
		Database:    c.Database,
		Username:    c.Username,
		HasPassword: c.HasPassword,
		TLSMode:     string(c.TLSMode),
		ReadOnly:    c.ReadOnly,
		CreatedAt:   c.CreatedAt,
		UpdatedAt:   c.UpdatedAt,
	}
}

// SQLConnectionsFromEntities maps a list of connections.
func SQLConnectionsFromEntities(connections []*sqlconndom.Connection) []SQLConnectionResponse {
	out := make([]SQLConnectionResponse, 0, len(connections))
	for _, c := range connections {
		out = append(out, SQLConnectionFromEntity(c))
	}
	return out
}

// SQLBindingsFromEntities maps a list of bindings.
func SQLBindingsFromEntities(bindings []*sqlconndom.Binding) []SQLBindingResponse {
	out := make([]SQLBindingResponse, 0, len(bindings))
	for _, b := range bindings {
		out = append(out, SQLBindingResponse{
			AgentID:      b.AgentID,
			ConnectionID: b.ConnectionID,
			Name:         b.Name,
			Engine:       string(b.Engine),
			Enabled:      b.Enabled,
			CreatedAt:    b.CreatedAt,
		})
	}
	return out
}

// SQLConnectionTestFromDomain maps a probe result.
func SQLConnectionTestFromDomain(res *sqlconndom.TestResult) SQLConnectionTestResponse {
	if res == nil {
		return SQLConnectionTestResponse{}
	}
	return SQLConnectionTestResponse{
		OK:            res.OK,
		LatencyMS:     res.LatencyMS,
		ServerVersion: res.ServerVersion,
		Error:         res.Error,
	}
}

// --- Agent tools (phase 5, task 5.2) ---------------------------------------

// SQLToolConnectionResponse is one connection as an agent sees it: the id to
// pass back, the name to show itself, the engine to pick a dialect — and no
// host, port or user, because none of that is needed to query it.
type SQLToolConnectionResponse struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Engine string    `json:"engine"`
}

// SQLToolConnectionsResponse is the agent's queryable connection list.
type SQLToolConnectionsResponse struct {
	Items []SQLToolConnectionResponse `json:"items"`
}

// SQLTableResponse is one table or view of a connection.
type SQLTableResponse struct {
	Schema string `json:"schema"`
	Name   string `json:"name"`
}

// SQLTablesResponse is one connection's catalog.
type SQLTablesResponse struct {
	Items []SQLTableResponse `json:"items"`
}

// SQLColumnResponse is one column of a table.
type SQLColumnResponse struct {
	Name     string `json:"name"`
	DataType string `json:"data_type"`
	Nullable bool   `json:"nullable"`
}

// SQLColumnsResponse is one table's column list.
type SQLColumnsResponse struct {
	Items []SQLColumnResponse `json:"items"`
}

// SQLQueryRequest is the body of POST /agents/me/sql/{connectionId}/query.
type SQLQueryRequest struct {
	Query string `json:"query"`
}

// SQLQueryResponse is one statement's answer. A cell is null for SQL NULL, so
// the agent can tell "no value" from the empty string; truncated says the
// database had more rows than row_limit.
type SQLQueryResponse struct {
	Columns   []string    `json:"columns"`
	Rows      [][]*string `json:"rows"`
	Truncated bool        `json:"truncated"`
	RowLimit  int         `json:"row_limit"`
}

// SQLToolConnectionsFromBindings maps the agent's bindings to the tool list,
// skipping disabled ones: a disabled binding is not a connection the agent may
// query, so it must not appear in a list the agent chooses from.
func SQLToolConnectionsFromBindings(bindings []*sqlconndom.Binding) []SQLToolConnectionResponse {
	out := make([]SQLToolConnectionResponse, 0, len(bindings))
	for _, b := range bindings {
		if !b.Enabled {
			continue
		}
		out = append(out, SQLToolConnectionResponse{
			ID:     b.ConnectionID,
			Name:   b.Name,
			Engine: string(b.Engine),
		})
	}
	return out
}

// SQLTablesFromEntities maps a catalog listing.
func SQLTablesFromEntities(tables []*sqlconndom.TableInfo) []SQLTableResponse {
	out := make([]SQLTableResponse, 0, len(tables))
	for _, t := range tables {
		out = append(out, SQLTableResponse{Schema: t.Schema, Name: t.Name})
	}
	return out
}

// SQLColumnsFromEntities maps a column listing.
func SQLColumnsFromEntities(columns []*sqlconndom.ColumnInfo) []SQLColumnResponse {
	out := make([]SQLColumnResponse, 0, len(columns))
	for _, c := range columns {
		out = append(out, SQLColumnResponse{Name: c.Name, DataType: c.DataType, Nullable: c.Nullable})
	}
	return out
}

// SQLQueryFromDomain maps a statement's answer, stating the cap that was
// applied so the agent can explain a short answer to itself.
func SQLQueryFromDomain(res *sqlconndom.QueryResult) SQLQueryResponse {
	if res == nil {
		return SQLQueryResponse{Columns: []string{}, Rows: [][]*string{}, RowLimit: sqlconndom.MaxQueryRows}
	}
	columns := res.Columns
	if columns == nil {
		columns = []string{}
	}
	rows := res.Rows
	if rows == nil {
		rows = [][]*string{}
	}
	return SQLQueryResponse{
		Columns:   columns,
		Rows:      rows,
		Truncated: res.Truncated,
		RowLimit:  sqlconndom.MaxQueryRows,
	}
}
