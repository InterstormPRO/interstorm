// Package llmcatalog defines the instance-wide LLM provider catalog and the
// administrator overrides that control which providers and models are offered
// for new agent configurations.
package llmcatalog

import (
	"time"

	"github.com/google/uuid"
)

// Provider is a provider in the compiled-in default catalog.
type Provider struct {
	Key     string
	BaseURL string
	Models  []string
}

// Catalog is the complete default catalog, keyed by canonical provider key.
type Catalog map[string]Provider

// Overrides is the singleton database row. Empty overrides mean every default
// provider and model is enabled.
type Overrides struct {
	DisabledProviders []string
	ModelOverrides    map[string][]string
	UpdatedAt         time.Time
	UpdatedBy         *uuid.UUID
}

// UpdateInput replaces the complete override set.
type UpdateInput struct {
	DisabledProviders []string
	ModelOverrides    map[string][]string
}

// EffectiveProvider is a provider offered to users creating or updating agent
// selections. Existing agents are not migrated when an option disappears.
type EffectiveProvider struct {
	Models  []string
	BaseURL string
}

// EffectiveCatalog preserves the agent-runner's provider-keyed response shape.
type EffectiveCatalog map[string]EffectiveProvider

// AdminProvider combines the immutable defaults with the current active model
// list and availability flag for the superadmin settings screen.
type AdminProvider struct {
	Key           string
	BaseURL       string
	Enabled       bool
	Models        []string
	DefaultModels []string
}

// AdminCatalog is the complete superadmin view, including disabled providers.
type AdminCatalog struct {
	Providers []AdminProvider
	UpdatedAt time.Time
	UpdatedBy *uuid.UUID
}
