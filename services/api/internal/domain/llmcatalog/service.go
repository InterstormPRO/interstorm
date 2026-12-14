package llmcatalog

import (
	"context"

	"github.com/google/uuid"
)

// Service defines the effective-catalog read and superadmin management use
// cases. Authorization is enforced by the HTTP route gates, not this service.
type Service interface {
	Effective(ctx context.Context) (EffectiveCatalog, error)
	GetAdmin(ctx context.Context) (*AdminCatalog, error)
	Update(ctx context.Context, input UpdateInput, updatedBy uuid.UUID) (*AdminCatalog, error)
}
