package embeddingdom

import (
	"context"

	"github.com/google/uuid"
)

// Service is the embedding provider use case surface.
//
// Two consumers share it: the admin settings page (Get/Update/Test) and the
// RAG pipeline (Embed, called by ingestion and by query-time search). The API
// key is write-only across this boundary — Get returns HasAPIKey instead of
// the ciphertext, so no HTTP response can ever echo a secret back.
type Service interface {
	// Get returns the current settings.
	Get(ctx context.Context) (*Settings, error)

	// Catalog returns the compiled-in provider/model catalog the settings page
	// renders its pickers from. Static, so it takes no context and never fails.
	Catalog() Catalog

	// Update validates the input against the catalog, encrypts a new API key
	// when one is supplied, persists the row, and returns what was stored.
	Update(ctx context.Context, in UpdateInput, updatedBy uuid.UUID) (*Settings, error)

	// Test embeds a probe string and reports the measured dimension, latency,
	// and a short preview of the vector. A non-nil override tests the form's
	// values before they are saved; nil tests what is stored. Provider-side
	// failures are returned as an error for the handler to surface as
	// {ok: false, error: "..."} rather than as a failed request.
	Test(ctx context.Context, override *UpdateInput) (*TestResult, error)

	// Embed vectorises texts with the stored settings — the single entry point
	// ingestion (batches of 64) and search (one query) use, so both always run
	// against the same model and dimension.
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}
