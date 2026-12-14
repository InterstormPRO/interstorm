package httpsecret

import (
	"context"

	"github.com/google/uuid"
)

// Write is the repository-level write model with the value already sealed. All
// fields are written on create; on update they are the merged result the
// service computed.
type Write struct {
	// ProjectID scopes the row; nil keeps it workspace-wide.
	ProjectID *uuid.UUID
	Name      string
	// ValueSecret is the sealed value. Nil on update keeps the stored one.
	ValueSecret *string
}

// Repository is the persistence port for http_secret_values (migration
// 000121).
type Repository interface {
	// ListValues returns every workspace-wide secret, ordered by name, without
	// the sealed value.
	ListValues(ctx context.Context) ([]*Value, error)
	// ListValuesForProject returns the workspace secrets plus the project's own,
	// without the sealed value: this is what the node's picker reads.
	ListValuesForProject(ctx context.Context, projectID uuid.UUID) ([]*Value, error)
	// GetValue returns one secret including its sealed value. It is the read the
	// worker decrypts, so it must never be reachable from a list endpoint.
	GetValue(ctx context.Context, id uuid.UUID) (*Value, error)
	// CreateValue inserts a secret. Name uniqueness is the database's
	// per-scope case-insensitive index, so two concurrent creates cannot both
	// succeed.
	CreateValue(ctx context.Context, w Write, createdBy *uuid.UUID) (*Value, error)
	// UpdateValue writes the merged row; a nil ValueSecret keeps the stored one.
	UpdateValue(ctx context.Context, id uuid.UUID, w Write) (*Value, error)
	DeleteValue(ctx context.Context, id uuid.UUID) error
}

// Service is the application service: validation, at-rest sealing, and the
// scoped resolution an automation node needs before it can build a request.
type Service interface {
	List(ctx context.Context) ([]*Value, error)
	// ListForProject returns the workspace-wide secrets and those the project
	// owns, without values.
	ListForProject(ctx context.Context, projectID uuid.UUID) ([]*Value, error)
	Get(ctx context.Context, id uuid.UUID) (*Value, error)
	Create(ctx context.Context, in CreateInput) (*Value, error)
	Update(ctx context.Context, id uuid.UUID, in UpdateInput) (*Value, error)
	Delete(ctx context.Context, id uuid.UUID) error

	// Resolve returns the plaintext value of one secret for one project. A
	// secret owned by a different project is ErrNotFound, so a node cannot
	// borrow or probe a credential it may not use. A stored value the current
	// key cannot decrypt is ErrValueUnreadable.
	Resolve(ctx context.Context, projectID, id uuid.UUID) (string, error)
	// Available answers the same scope question as Resolve without decrypting or
	// returning anything, which is what node validation needs: a graph should
	// fail when it is activated because the secret it references is not this
	// project's, not on every run with a message that names a credential the
	// reader cannot see.
	Available(ctx context.Context, projectID, id uuid.UUID) error
}
