// Package llmcatalogsvc merges the compiled-in default LLM catalog with the
// administrator's persisted overrides.
package llmcatalogsvc

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	llmcatalogdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/llmcatalog"
	platformcatalog "github.com/InterstormPRO/interstorm/services/api/internal/platform/llmcatalog"
)

const (
	// MaxModelIDLength bounds a single model identifier in bytes.
	MaxModelIDLength = 200
	// MaxModelsPerProvider bounds the complete active list for one provider.
	MaxModelsPerProvider = 500
)

// Service implements llmcatalogdom.Service.
type Service struct {
	repo     llmcatalogdom.Repository
	defaults llmcatalogdom.Catalog
}

// New loads the embedded default catalog and returns a configured service. A
// malformed embedded file is a programming error and fails startup.
func New(repo llmcatalogdom.Repository) (*Service, error) {
	defaults, err := platformcatalog.Catalog()
	if err != nil {
		return nil, err
	}
	return &Service{repo: repo, defaults: defaults}, nil
}

// Effective returns only enabled providers with their active model lists.
func (s *Service) Effective(ctx context.Context) (llmcatalogdom.EffectiveCatalog, error) {
	overrides, err := s.repo.Get(ctx)
	if err != nil {
		return nil, err
	}
	return s.effective(overrides), nil
}

// GetAdmin returns every default provider, including disabled providers and
// their immutable default model lists.
func (s *Service) GetAdmin(ctx context.Context) (*llmcatalogdom.AdminCatalog, error) {
	overrides, err := s.repo.Get(ctx)
	if err != nil {
		return nil, err
	}
	return s.adminView(overrides), nil
}

// Update validates and replaces the complete override set under the singleton
// row lock, then returns the resulting admin view.
func (s *Service) Update(ctx context.Context, input llmcatalogdom.UpdateInput, updatedBy uuid.UUID) (*llmcatalogdom.AdminCatalog, error) {
	normalized, err := s.normalize(input)
	if err != nil {
		return nil, err
	}
	saved, err := s.repo.WithLock(ctx, func(current *llmcatalogdom.Overrides) (*llmcatalogdom.Overrides, error) {
		current.DisabledProviders = append([]string(nil), normalized.DisabledProviders...)
		current.ModelOverrides = cloneModelOverrides(normalized.ModelOverrides)
		current.UpdatedAt = time.Now().UTC()
		current.UpdatedBy = &updatedBy
		return current, nil
	})
	if err != nil {
		return nil, err
	}
	return s.adminView(saved), nil
}

func (s *Service) effective(overrides *llmcatalogdom.Overrides) llmcatalogdom.EffectiveCatalog {
	disabled := providerSet(overrides.DisabledProviders)
	out := make(llmcatalogdom.EffectiveCatalog)
	for key, provider := range s.defaults {
		if _, ok := disabled[key]; ok {
			continue
		}
		models := provider.Models
		if override, ok := overrides.ModelOverrides[key]; ok {
			models = override
		}
		out[key] = llmcatalogdom.EffectiveProvider{
			Models:  append([]string(nil), models...),
			BaseURL: provider.BaseURL,
		}
	}
	return out
}

func (s *Service) adminView(overrides *llmcatalogdom.Overrides) *llmcatalogdom.AdminCatalog {
	disabled := providerSet(overrides.DisabledProviders)
	keys := make([]string, 0, len(s.defaults))
	for key := range s.defaults {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		left, right := strings.ToLower(keys[i]), strings.ToLower(keys[j])
		if left == right {
			return keys[i] < keys[j]
		}
		return left < right
	})

	providers := make([]llmcatalogdom.AdminProvider, 0, len(keys))
	for _, key := range keys {
		provider := s.defaults[key]
		models := provider.Models
		if override, ok := overrides.ModelOverrides[key]; ok {
			models = override
		}
		_, isDisabled := disabled[key]
		providers = append(providers, llmcatalogdom.AdminProvider{
			Key:           key,
			BaseURL:       provider.BaseURL,
			Enabled:       !isDisabled,
			Models:        append([]string{}, models...),
			DefaultModels: append([]string{}, provider.Models...),
		})
	}
	return &llmcatalogdom.AdminCatalog{
		Providers: providers,
		UpdatedAt: overrides.UpdatedAt,
		UpdatedBy: overrides.UpdatedBy,
	}
}

func (s *Service) normalize(input llmcatalogdom.UpdateInput) (*llmcatalogdom.Overrides, error) {
	canonical := make(map[string]string, len(s.defaults))
	for key := range s.defaults {
		canonical[strings.ToLower(key)] = key
	}

	disabled := make([]string, 0, len(input.DisabledProviders))
	disabledSeen := make(map[string]struct{}, len(input.DisabledProviders))
	for _, raw := range input.DisabledProviders {
		key, err := canonicalProvider(raw, canonical)
		if err != nil {
			return nil, err
		}
		if _, ok := disabledSeen[key]; ok {
			return nil, invalidf("disabled provider %q is duplicated", key)
		}
		disabledSeen[key] = struct{}{}
		disabled = append(disabled, key)
	}
	sort.Strings(disabled)

	models := make(map[string][]string, len(input.ModelOverrides))
	keys := make([]string, 0, len(input.ModelOverrides))
	for key := range input.ModelOverrides {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, raw := range keys {
		key, err := canonicalProvider(raw, canonical)
		if err != nil {
			return nil, err
		}
		if _, ok := models[key]; ok {
			return nil, invalidf("model override for provider %q is duplicated", key)
		}
		rawModels := input.ModelOverrides[raw]
		if len(rawModels) > MaxModelsPerProvider {
			return nil, invalidf("provider %q has %d models; maximum is %d", key, len(rawModels), MaxModelsPerProvider)
		}
		active := make([]string, 0, len(rawModels))
		seen := make(map[string]struct{}, len(rawModels))
		for _, rawModel := range rawModels {
			model := strings.TrimSpace(rawModel)
			if model == "" {
				return nil, invalidf("provider %q contains an empty model ID", key)
			}
			if len(model) > MaxModelIDLength {
				return nil, invalidf("provider %q contains a model ID longer than %d bytes", key, MaxModelIDLength)
			}
			if _, ok := seen[model]; ok {
				return nil, invalidf("provider %q contains duplicate model %q", key, model)
			}
			seen[model] = struct{}{}
			active = append(active, model)
		}
		models[key] = active
	}

	enabled := 0
	for key := range s.defaults {
		if _, ok := disabledSeen[key]; ok {
			continue
		}
		enabled++
		active := s.defaults[key].Models
		if override, ok := models[key]; ok {
			active = override
		}
		if len(active) == 0 {
			return nil, invalidf("enabled provider %q must have at least one model", key)
		}
	}
	if enabled == 0 {
		return nil, invalidf("at least one provider must remain enabled")
	}

	return &llmcatalogdom.Overrides{
		DisabledProviders: disabled,
		ModelOverrides:    models,
	}, nil
}

func canonicalProvider(raw string, canonical map[string]string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	key, ok := canonical[strings.ToLower(trimmed)]
	if !ok {
		return "", invalidf("unknown provider %q", raw)
	}
	return key, nil
}

func providerSet(keys []string) map[string]struct{} {
	out := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		out[key] = struct{}{}
	}
	return out
}

func cloneModelOverrides(in map[string][]string) map[string][]string {
	out := make(map[string][]string, len(in))
	for key, models := range in {
		out[key] = append([]string{}, models...)
	}
	return out
}

func invalidf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", llmcatalogdom.ErrInvalidOverrides, fmt.Sprintf(format, args...))
}
