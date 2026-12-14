// Package sqlconn holds the read-only SQL data-connector domain (phase 5,
// tasks 5.1/5.2): the workspace's connections to external databases and the
// per-agent bindings that let an agent query one with the sql_* tools.
//
// A connection is an administration entity like the embedding provider: it is
// created once and shared by every agent bound to it. For the agent side the
// binding is the whole authorization story — an agent reaches exactly the
// connections bound to it and enabled, through its own API key, with no IAM
// action of its own. That is the same contract the knowledge-base bindings
// use (see docs/architecture/knowledge-base.md), and the reason the spec's
// sql:read / sql/<id> actions are deliberately not introduced.
package sqlconn

import (
	"time"

	"github.com/google/uuid"
)

// Engine is the SQL dialect and wire protocol of a connection.
type Engine string

const (
	EnginePostgreSQL Engine = "postgresql"
	EngineMySQL      Engine = "mysql"
	EngineSQLServer  Engine = "sqlserver"
)

// Engines lists every supported engine in the order the UI offers them.
var Engines = []Engine{EnginePostgreSQL, EngineMySQL, EngineSQLServer}

// Valid reports whether e is an engine this build speaks.
func (e Engine) Valid() bool {
	switch e {
	case EnginePostgreSQL, EngineMySQL, EngineSQLServer:
		return true
	}
	return false
}

// DefaultPort is the engine's conventional TCP port, used when the form
// leaves the port empty.
func (e Engine) DefaultPort() int {
	switch e {
	case EnginePostgreSQL:
		return 5432
	case EngineMySQL:
		return 3306
	case EngineSQLServer:
		return 1433
	}
	return 0
}

// TLSMode is whether the connection is encrypted. Only two values exist on
// purpose: "disable" and "require". "require" encrypts the link without
// verifying the server certificate — this build cannot yet be given a CA
// bundle, so a "verify-full" mode would be a promise it could not keep, and
// PostgreSQL's own sslmode=require behaves the same way.
type TLSMode string

const (
	TLSDisable TLSMode = "disable"
	TLSRequire TLSMode = "require"
)

// Valid reports whether m is a supported mode.
func (m TLSMode) Valid() bool {
	switch m {
	case TLSDisable, TLSRequire:
		return true
	}
	return false
}

// Limits shared by the service and the tools.
const (
	// MaxNameLength bounds a connection's name. Names are unique across the
	// workspace, case-insensitively, so two agents cannot be given two
	// different "Warehouse" entries.
	MaxNameLength = 100
	// MaxHostLength bounds the host field; it is a host name or IP literal,
	// never a URL.
	MaxHostLength = 255
	// MaxDatabaseLength bounds the database (or, on SQL Server, instance)
	// name. MySQL itself caps database names at 64 bytes; the server answers
	// with its own error past its limit, so the column's looser bound is
	// enough here.
	MaxDatabaseLength = 128

	// MaxQueryRows caps how many rows one sql_query call returns. The
	// statement is bounded to this many rows server-side where the dialect
	// allows it (see platform/sqlguard), and the reader stops here anyway.
	MaxQueryRows = 200
	// QueryTimeout bounds one sql_query call, including the server's
	// execution time.
	QueryTimeout = 10 * time.Second
	// TestTimeout bounds the admin's "проверить" action.
	TestTimeout = 5 * time.Second
	// MaxTables and MaxColumns cap the introspection answers so a database
	// with thousands of tables cannot flood an agent's context.
	MaxTables  = 500
	MaxColumns = 500
)

// Connection is one workspace-level connection to an external database, or one
// a project owns. ProjectID is nil for a workspace-wide connection, which only
// holders of settings:write manage; a non-nil value names the project whose
// members manage it with connections:write.
type Connection struct {
	ID        uuid.UUID
	ProjectID *uuid.UUID
	Name      string
	Engine    Engine
	Host      string
	Port      int
	// Database is the database (PostgreSQL, MySQL) or instance (SQL Server)
	// to open on every connection.
	Database string
	Username string
	// PasswordSecret is the sealed password. Only the repository reads that
	// open a connection (Get, the agent tool's bound-connection load) fill
	// it; the service clears it before a value leaves the process, and API
	// responses carry HasPassword instead.
	PasswordSecret string
	// HasPassword reports whether a password is stored at all. A connection
	// with an empty password is legal (a trust/local-auth server), and the
	// difference between "none stored" and "empty" still matters to the
	// edit form.
	HasPassword bool
	TLSMode     TLSMode
	// ReadOnly is always true on a connection this build creates: the tools
	// expose SELECT/SHOW/EXPLAIN and refuse everything else, and the
	// administrator is told so in the UI rather than being given a switch
	// that would not be honoured.
	ReadOnly  bool
	CreatedBy *uuid.UUID
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Target is one connection's open parameters with the password in clear. It
// exists only between the service and the driver layer; nothing that produces
// an HTTP response ever carries one.
type Target struct {
	Engine   Engine
	Host     string
	Port     int
	Database string
	Username string
	Password string
	TLSMode  TLSMode
}

// Binding is one agent → connection grant, with the connection's name and
// engine so the agent settings tab can draw its list without a second call.
type Binding struct {
	AgentID      uuid.UUID
	ConnectionID uuid.UUID
	Name         string
	Engine       Engine
	Enabled      bool
	CreatedAt    time.Time
}

// CreateInput is the write model for a new connection. ProjectID is set by the
// project-scoped create route; nil creates a workspace-wide connection.
type CreateInput struct {
	ProjectID *uuid.UUID
	Name      string
	Engine    Engine
	Host      string
	Port      int
	Database  string
	Username  string
	Password  string
	TLSMode   TLSMode
	CreatedBy *uuid.UUID
}

// UpdateInput is a partial update: nil fields are left alone. A non-nil
// Password replaces the stored one (an empty string stores an explicitly
// empty password); nil keeps whatever is stored.
type UpdateInput struct {
	Name     *string
	Engine   *Engine
	Host     *string
	Port     *int
	Database *string
	Username *string
	Password *string
	TLSMode  *TLSMode
}

// TestResult is the answer to "проверить подключение". A target that refuses
// the connection is not an error: the admin page renders OK=false with the
// driver's diagnostic next to the form, exactly like the embedding provider's
// test does.
type TestResult struct {
	OK            bool
	LatencyMS     int64
	ServerVersion string
	Error         string
}

// TableInfo is one table or view of a connection, as sql_list_tables reports
// it. The schema is part of the identity: two databases routinely hold a
// "users" in more than one schema.
type TableInfo struct {
	Schema string
	Name   string
}

// ColumnInfo is one column of a table, as sql_table_schema reports it.
type ColumnInfo struct {
	Name     string
	DataType string
	Nullable bool
}

// QueryResult is one statement's answer. Rows are capped at MaxQueryRows and
// already stringified; a nil cell is SQL NULL, which the JSON layer renders as
// null, so an agent can tell "no value" from the empty string.
type QueryResult struct {
	Columns []string
	Rows    [][]*string
	// Truncated reports that the database had more rows than MaxQueryRows.
	Truncated bool
}
