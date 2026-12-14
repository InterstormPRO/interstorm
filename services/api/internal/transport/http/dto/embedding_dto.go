package dto

import (
	"time"

	embeddingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/embedding"
)

// EmbeddingModelResponse is one catalog model row.
type EmbeddingModelResponse struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Dimension int    `json:"dimension"`
}

// EmbeddingProviderResponse is one catalog provider row with its models. The
// catalog ships inside EmbeddingSettingsResponse so the settings page renders
// both pickers in one round-trip (the same approach GET /agents/llm-models
// takes for chat models).
type EmbeddingProviderResponse struct {
	ID              string                   `json:"id"`
	Label           string                   `json:"label"`
	BaseURLRequired bool                     `json:"base_url_required"`
	APIKeyRequired  bool                     `json:"api_key_required"`
	DefaultBaseURL  string                   `json:"default_base_url,omitempty"`
	Models          []EmbeddingModelResponse `json:"models"`
}

// EmbeddingSettingsResponse is the body for GET/PUT /admin/settings/embedding.
// The provider key is represented by api_key_set only — the ciphertext, let
// alone the plaintext, never leaves the server.
type EmbeddingSettingsResponse struct {
	Provider       string                      `json:"provider"`
	BaseURL        string                      `json:"base_url"`
	Model          string                      `json:"model"`
	Dimension      int                         `json:"dimension"`
	APIKeySet      bool                        `json:"api_key_set"`
	UpdatedAt      time.Time                   `json:"updated_at"`
	Providers      []EmbeddingProviderResponse `json:"providers"`
	CatalogVersion string                      `json:"catalog_version"`
}

// UpdateEmbeddingSettingsRequest is the body for PUT /admin/settings/embedding.
// Dimension is deliberately absent: it is derived from the catalog model.
// api_key: null/omitted keeps the stored key, "" clears it, anything else
// replaces it.
type UpdateEmbeddingSettingsRequest struct {
	Provider string  `json:"provider"`
	BaseURL  string  `json:"base_url"`
	Model    string  `json:"model"`
	APIKey   *string `json:"api_key"`
}

// TestEmbeddingSettingsRequest is the body for POST
// /admin/settings/embedding/test. Every field is optional — whatever is omitted
// is taken from the stored settings, so the page can test a half-filled form
// before saving it. An empty body tests what is stored.
type TestEmbeddingSettingsRequest struct {
	Provider string  `json:"provider"`
	BaseURL  string  `json:"base_url"`
	Model    string  `json:"model"`
	APIKey   *string `json:"api_key"`
}

// EmbeddingTestResponse is the body for POST /admin/settings/embedding/test.
// A provider-side failure is reported as ok=false with error set and HTTP 200:
// "ollama is not reachable" is a diagnostic the page renders, not a failed
// API call.
type EmbeddingTestResponse struct {
	OK                bool      `json:"ok"`
	Error             string    `json:"error,omitempty"`
	Provider          string    `json:"provider,omitempty"`
	Model             string    `json:"model,omitempty"`
	Dimension         int       `json:"dimension,omitempty"`
	ExpectedDimension int       `json:"expected_dimension,omitempty"`
	LatencyMS         int64     `json:"latency_ms,omitempty"`
	Preview           []float64 `json:"preview,omitempty"`
}

// EmbeddingSettingsFromDomain maps the stored settings and the catalog into the
// response shape.
func EmbeddingSettingsFromDomain(s *embeddingdom.Settings, catalog embeddingdom.Catalog) EmbeddingSettingsResponse {
	resp := EmbeddingSettingsResponse{
		Provider:       string(s.Provider),
		BaseURL:        s.BaseURL,
		Model:          s.Model,
		Dimension:      s.Dimension,
		APIKeySet:      s.HasAPIKey,
		UpdatedAt:      s.UpdatedAt,
		CatalogVersion: catalog.Version,
		Providers:      make([]EmbeddingProviderResponse, 0, len(catalog.Providers)),
	}
	for _, p := range catalog.Providers {
		prov := EmbeddingProviderResponse{
			ID:              string(p.Provider),
			Label:           p.Label,
			BaseURLRequired: p.BaseURLRequired,
			APIKeyRequired:  p.APIKeyRequired,
			DefaultBaseURL:  p.DefaultBaseURL,
			Models:          make([]EmbeddingModelResponse, 0, len(p.Models)),
		}
		for _, m := range p.Models {
			prov.Models = append(prov.Models, EmbeddingModelResponse{ID: m.ID, Label: m.Label, Dimension: m.Dimension})
		}
		resp.Providers = append(resp.Providers, prov)
	}
	return resp
}

// EmbeddingTestFromDomain maps a successful probe result.
func EmbeddingTestFromDomain(r *embeddingdom.TestResult) EmbeddingTestResponse {
	return EmbeddingTestResponse{
		OK:                true,
		Provider:          string(r.Provider),
		Model:             r.Model,
		Dimension:         r.Dimension,
		ExpectedDimension: r.ExpectedDimension,
		LatencyMS:         r.LatencyMS,
		Preview:           r.Preview,
	}
}
