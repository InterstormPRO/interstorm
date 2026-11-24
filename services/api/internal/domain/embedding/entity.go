// Package embeddingdom defines the embedding provider that turns knowledge
// base text into vectors: its settings entity, the model catalog served to the
// admin UI, and the service/repository contracts consumed by the RAG
// ingestion and search paths.
package embeddingdom

import (
	"time"

	"github.com/google/uuid"
)

// Provider identifies how vectors are computed.
type Provider string

// Provider values. The strings are stored in embedding_settings.provider and
// appear verbatim in embedding_models.json and in API payloads.
const (
	// ProviderNative is the embedder built into the API: a deterministic,
	// offline lexical vector (see platform/embedding). It needs no endpoint
	// and no key, which is what makes a fresh instance usable without any
	// external service.
	ProviderNative Provider = "native"
	// ProviderOllama talks to an Ollama instance's embedding endpoint.
	ProviderOllama Provider = "ollama"
	// ProviderOpenAICompatible talks to any /v1/embeddings endpoint that
	// follows the OpenAI request/response shape (OpenAI itself, vLLM,
	// LM Studio, TEI, Azure-style gateways, ...).
	ProviderOpenAICompatible Provider = "openai_compatible"
)

// Valid reports whether p is one of the known providers.
func (p Provider) Valid() bool {
	switch p {
	case ProviderNative, ProviderOllama, ProviderOpenAICompatible:
		return true
	}
	return false
}

// Settings is the singleton embedding provider configuration.
type Settings struct {
	Provider Provider
	BaseURL  string
	Model    string
	// Dimension is the vector width produced by Model. It is derived from the
	// catalog, never taken from the client.
	Dimension int
	// APIKeyCiphertext is the encrypted provider key, nil when the provider
	// needs none (native, most local Ollama setups) or none was supplied.
	// Repository/service-internal: the HTTP layer exposes only HasAPIKey.
	APIKeyCiphertext *string
	HasAPIKey        bool
	UpdatedAt        time.Time
	UpdatedBy        *uuid.UUID
}

// Catalog provider/model entries are static metadata shipped with the binary
// (platform/embedding/embedding_models.json) and served to the settings page
// so it can render pickers and derive the dimension without hardcoding
// anything.
type Catalog struct {
	Version   string
	Providers []CatalogProvider
}

// CatalogProvider is one provider entry of the catalog.
type CatalogProvider struct {
	Provider        Provider
	Label           string
	BaseURLRequired bool
	APIKeyRequired  bool
	// DefaultBaseURL is prefilled in the settings form; empty for native.
	DefaultBaseURL string
	Models         []CatalogModel
}

// CatalogModel is one model entry of the catalog.
type CatalogModel struct {
	ID        string
	Label     string
	Dimension int
}

// Model returns the catalog entry for p/model, if both exist.
func (c Catalog) Model(p Provider, model string) (CatalogModel, CatalogProvider, bool) {
	for _, prov := range c.Providers {
		if prov.Provider != p {
			continue
		}
		for _, m := range prov.Models {
			if m.ID == model {
				return m, prov, true
			}
		}
		return CatalogModel{}, prov, false
	}
	return CatalogModel{}, CatalogProvider{}, false
}

// UpdateInput is the writable part of Settings.
type UpdateInput struct {
	Provider Provider
	BaseURL  string
	Model    string
	// APIKey: nil keeps the stored key untouched, a pointer to "" clears it,
	// any other value replaces it (encrypted before it reaches the database).
	APIKey *string
}

// TestResult is what the connection test reports back to the settings page.
type TestResult struct {
	Provider          Provider
	Model             string
	Dimension         int
	ExpectedDimension int
	// LatencyMS is the wall-clock time of the probe request, useful when the
	// admin is comparing a local Ollama against a hosted endpoint.
	LatencyMS int64
	// Preview holds the first few components of the probe vector, rounded, so
	// the UI can show that real numbers came back rather than just "OK".
	Preview []float64
}
