package onec

import (
	"context"

	"github.com/google/uuid"
)

// Write is the repository-level write model: every column a caller can set,
// with the password already sealed. All fields are written on create; on
// update they are the merged result the service computed.
type Write struct {
	// ProjectID is the owning project; nil keeps the connection workspace-wide.
	ProjectID *uuid.UUID
	Name      string
	URL       string
	Database  string
	Username  string
	// PasswordSecret is the sealed password. Nil on update keeps the stored
	// one; an empty string is a password the admin explicitly cleared.
	PasswordSecret *string
}

// Repository is the workspace-side persistence port: the connections and the
// per-agent bindings. Both tables live in the main database (migration
// 000104), so deleting an agent drops its bindings through ON DELETE CASCADE.
type Repository interface {
	// ListConnections returns every workspace-wide connection, ordered by name,
	// without the sealed passwords (HasPassword says whether one is stored).
	ListConnections(ctx context.Context) ([]*Connection, error)
	// ListConnectionsForProject returns the connections a project may use: the
	// workspace-wide ones and its own.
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
	// ReplaceAgentBindings makes connectionIDs the agent's exact binding set.
	// A connection id that does not exist is ErrUnknownConnection.
	ReplaceAgentBindings(ctx context.Context, agentID uuid.UUID, connectionIDs []uuid.UUID) error
	// GetBoundConnection returns the connection only when it is bound to the
	// agent and the binding is enabled; every other case is ErrNotBound. It
	// carries the sealed password because calling the publication is exactly
	// what comes next.
	GetBoundConnection(ctx context.Context, agentID, connectionID uuid.UUID) (*Connection, error)
}

// Service is the 1C data-connector application service: validation, at-rest
// sealing of the password, the connection test, the metadata cache, and the
// read-only tool surface an agent reaches through its bindings.
type Service interface {
	List(ctx context.Context) ([]*Connection, error)
	// ListForProject returns the workspace-wide connections and those the
	// project owns.
	ListForProject(ctx context.Context, projectID uuid.UUID) ([]*Connection, error)
	Get(ctx context.Context, id uuid.UUID) (*Connection, error)
	Create(ctx context.Context, in CreateInput) (*Connection, error)
	Update(ctx context.Context, id uuid.UUID, in UpdateInput) (*Connection, error)
	Delete(ctx context.Context, id uuid.UUID) error
	// Test opens the stored publication and reports how many entities its
	// $metadata lists. A publication that refuses is a TestResult with
	// OK=false, not an error.
	Test(ctx context.Context, id uuid.UUID) (*TestResult, error)

	Bindings(ctx context.Context, agentID uuid.UUID) ([]*Binding, error)
	SetBindings(ctx context.Context, agentID uuid.UUID, connectionIDs []uuid.UUID) ([]*Binding, error)

	// ListEntities returns the entity sets of a bound publication, from the
	// 24-hour metadata cache.
	ListEntities(ctx context.Context, agentID, connectionID uuid.UUID) ([]*Entity, error)
	// EntityData reads one page of one entity set of a bound publication.
	// filter is the caller's $filter expression, passed through URL-encoded;
	// top and skip select the window. Only entity sets present in the
	// publication's metadata are requested.
	EntityData(ctx context.Context, agentID, connectionID uuid.UUID, entity, filter string, top, skip int) (*Page, error)
}
