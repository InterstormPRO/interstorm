package sqlconn

import (
	"context"

	"github.com/google/uuid"
)

// Write is the repository-level write model: every column a caller can set,
// with the password already sealed. All fields are written on create; on
// update they are the merged result the service computed, so a partial
// UpdateInput never reaches the repository.
type Write struct {
	// ProjectID is the owning project; nil keeps the connection workspace-wide.
	// A create sets it once and an update leaves it alone (ownership never
	// moves between scopes).
	ProjectID *uuid.UUID
	Name      string
	Engine    Engine
	Host      string
	Port      int
	Database  string
	Username  string
	// PasswordSecret is the sealed password. Nil on update keeps the stored
	// one (the form's "leave the password unchanged"); an empty string is a
	// password the admin explicitly cleared.
	PasswordSecret *string
	TLSMode        TLSMode
}

// Repository is the workspace-side persistence port: the connections and the
// per-agent bindings. Both tables live in the main database (migration
// 000102), so deleting an agent drops its bindings through ON DELETE CASCADE
// and nothing has to call in from the agent service.
type Repository interface {
	// ListConnections returns every workspace-wide connection, ordered by
	// name, without the sealed passwords (HasPassword says whether one is
	// stored). Project-owned connections are left out: their metadata belongs
	// to that project.
	ListConnections(ctx context.Context) ([]*Connection, error)
	// ListConnectionsForProject returns the connections a project may use:
	// the workspace-wide ones (read-only for the project) plus the project's
	// own, ordered by name.
	ListConnectionsForProject(ctx context.Context, projectID uuid.UUID) ([]*Connection, error)
	// GetConnection returns one connection including its sealed password; it
	// is the read the "test" action and the agent tools decrypt.
	GetConnection(ctx context.Context, id uuid.UUID) (*Connection, error)
	CreateConnection(ctx context.Context, w Write, createdBy *uuid.UUID) (*Connection, error)
	UpdateConnection(ctx context.Context, id uuid.UUID, w Write) (*Connection, error)
	// DeleteConnection removes the connection and, by ON DELETE CASCADE, its
	// bindings.
	DeleteConnection(ctx context.Context, id uuid.UUID) error

	// ListAgentBindings returns every connection the agent is bound to,
	// enabled or not, with names for the UI.
	ListAgentBindings(ctx context.Context, agentID uuid.UUID) ([]*Binding, error)
	// ReplaceAgentBindings makes connectionIDs the agent's exact binding set:
	// existing bindings are kept, new ones added, and anything not listed is
	// removed. A connection id that does not exist is ErrUnknownConnection
	// (the foreign key's violation).
	ReplaceAgentBindings(ctx context.Context, agentID uuid.UUID, connectionIDs []uuid.UUID) error
	// BoundConnectionIDs lists the enabled connections an agent may query —
	// the filter every sql_* tool applies.
	BoundConnectionIDs(ctx context.Context, agentID uuid.UUID) ([]uuid.UUID, error)
	// GetBoundConnection returns the connection only when it is bound to the
	// agent and the binding is enabled; every other case is ErrNotBound. It
	// is the one read the agent tools use, and it carries the sealed password
	// because opening the connection is exactly what comes next.
	GetBoundConnection(ctx context.Context, agentID, connectionID uuid.UUID) (*Connection, error)
}

// Service is the data-connector application service: validation, at-rest
// sealing of the password, the connection test, and the binding rules.
type Service interface {
	List(ctx context.Context) ([]*Connection, error)
	// ListForProject returns the workspace connections plus the project's own.
	ListForProject(ctx context.Context, projectID uuid.UUID) ([]*Connection, error)
	Get(ctx context.Context, id uuid.UUID) (*Connection, error)
	Create(ctx context.Context, in CreateInput) (*Connection, error)
	Update(ctx context.Context, id uuid.UUID, in UpdateInput) (*Connection, error)
	Delete(ctx context.Context, id uuid.UUID) error
	// Test opens the stored connection and reports the server's version. A
	// server that refuses is a TestResult with OK=false, not an error.
	Test(ctx context.Context, id uuid.UUID) (*TestResult, error)

	Bindings(ctx context.Context, agentID uuid.UUID) ([]*Binding, error)
	SetBindings(ctx context.Context, agentID uuid.UUID, connectionIDs []uuid.UUID) ([]*Binding, error)
	// BoundConnectionIDs is what the agent tools filter on: the enabled
	// connections of the calling agent, nothing else.
	BoundConnectionIDs(ctx context.Context, agentID uuid.UUID) ([]uuid.UUID, error)

	// ListTables returns the tables and views of a connection bound to the
	// agent, capped at MaxTables.
	ListTables(ctx context.Context, agentID, connectionID uuid.UUID) ([]*TableInfo, error)
	// TableSchema returns the columns of one table of a bound connection,
	// capped at MaxColumns.
	TableSchema(ctx context.Context, agentID, connectionID uuid.UUID, schema, table string) ([]*ColumnInfo, error)
	// Query validates and runs one read-only statement against a bound
	// connection. A statement the guard refuses is ErrQueryRejected; a
	// statement the database refuses is ErrQueryFailed. Both wrap the
	// explanation the agent needs.
	Query(ctx context.Context, agentID, connectionID uuid.UUID, query string) (*QueryResult, error)
}
