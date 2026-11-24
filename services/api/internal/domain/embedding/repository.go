package embeddingdom

import "context"

// Repository persists the singleton embedding provider settings row (created
// and seeded by migration 000099). Like settingsdom.Repository there is no
// Create/Delete: exactly one row exists.
type Repository interface {
	// Get returns the current settings row.
	Get(ctx context.Context) (*Settings, error)
	// Update overwrites the row (including updated_at/updated_by) and returns
	// what was stored.
	Update(ctx context.Context, s *Settings) (*Settings, error)
}
