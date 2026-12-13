package dto

import (
	"time"

	"github.com/google/uuid"

	llmcatalogdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/llmcatalog"
)

// LLMCatalogProviderResponse is one provider in the superadmin catalog view.
type LLMCatalogProviderResponse struct {
	Key           string   `json:"key"`
	BaseURL       string   `json:"base_url"`
	Enabled       bool     `json:"enabled"`
	Models        []string `json:"models"`
	DefaultModels []string `json:"default_models"`
}

// LLMCatalogResponse is the body for GET/PUT /admin/settings/llm-catalog.
type LLMCatalogResponse struct {
	Providers []LLMCatalogProviderResponse `json:"providers"`
	UpdatedAt time.Time                    `json:"updated_at"`
	UpdatedBy *uuid.UUID                   `json:"updated_by"`
}

// UpdateLLMCatalogRequest replaces the complete set of administrator overrides.
type UpdateLLMCatalogRequest struct {
	DisabledProviders []string            `json:"disabled_providers"`
	ModelOverrides    map[string][]string `json:"model_overrides"`
}

// EffectiveLLMProviderResponse preserves the agent-runner's provider payload.
type EffectiveLLMProviderResponse struct {
	Models  []string `json:"models"`
	BaseURL string   `json:"base_url"`
}

// EffectiveLLMCatalogResponse preserves the raw provider-keyed llm-models shape.
type EffectiveLLMCatalogResponse map[string]EffectiveLLMProviderResponse

// LLMCatalogFromDomain maps the complete administrator view to its response.
func LLMCatalogFromDomain(catalog *llmcatalogdom.AdminCatalog) LLMCatalogResponse {
	resp := LLMCatalogResponse{
		Providers: make([]LLMCatalogProviderResponse, 0, len(catalog.Providers)),
		UpdatedAt: catalog.UpdatedAt,
		UpdatedBy: catalog.UpdatedBy,
	}
	for _, provider := range catalog.Providers {
		resp.Providers = append(resp.Providers, LLMCatalogProviderResponse{
			Key:           provider.Key,
			BaseURL:       provider.BaseURL,
			Enabled:       provider.Enabled,
			Models:        provider.Models,
			DefaultModels: provider.DefaultModels,
		})
	}
	return resp
}

// EffectiveLLMCatalogFromDomain maps the effective catalog without an envelope.
func EffectiveLLMCatalogFromDomain(catalog llmcatalogdom.EffectiveCatalog) EffectiveLLMCatalogResponse {
	resp := make(EffectiveLLMCatalogResponse, len(catalog))
	for key, provider := range catalog {
		resp[key] = EffectiveLLMProviderResponse{
			Models:  provider.Models,
			BaseURL: provider.BaseURL,
		}
	}
	return resp
}
