package llmcatalog

import "context"

// Repository defines persistence operations for the singleton catalog
// overrides row seeded by migration 000105.
type Repository interface {
	Get(ctx context.Context) (*Overrides, error)

	// WithLock locks the singleton row for the duration of a transaction,
	// invokes fn with the current row, and persists whatever fn returns. A nil
	// row with a nil error writes nothing and returns the original row.
	WithLock(ctx context.Context, fn func(*Overrides) (*Overrides, error)) (*Overrides, error)
}
