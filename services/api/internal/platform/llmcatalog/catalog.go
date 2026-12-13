// Package llmcatalog owns the API's compiled-in default LLM provider catalog.
// PostgreSQL stores only administrator overrides; the complete default remains
// versioned with the application.
package llmcatalog

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	llmcatalogdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/llmcatalog"
)

//go:embed default_models.json
var defaultModelsJSON []byte

type catalogProviderFile struct {
	Models  []string `json:"models"`
	BaseURL string   `json:"base_url"`
}

var (
	defaultOnce sync.Once
	defaultVal  llmcatalogdom.Catalog
	defaultErr  error
)

// Catalog returns the default catalog compiled into the binary. The returned
// map and model slices are copies, so callers cannot mutate the cached value.
func Catalog() (llmcatalogdom.Catalog, error) {
	defaultOnce.Do(func() {
		defaultVal, defaultErr = parseCatalog(defaultModelsJSON)
	})
	if defaultErr != nil {
		return nil, defaultErr
	}
	return cloneCatalog(defaultVal), nil
}

func parseCatalog(raw []byte) (llmcatalogdom.Catalog, error) {
	var file map[string]catalogProviderFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, fmt.Errorf("llm catalog: parse: %w", err)
	}
	if len(file) == 0 {
		return nil, fmt.Errorf("llm catalog: no providers")
	}

	out := make(llmcatalogdom.Catalog, len(file))
	canonical := make(map[string]string, len(file))
	for key, p := range file {
		if strings.TrimSpace(key) == "" || key != strings.TrimSpace(key) {
			return nil, fmt.Errorf("llm catalog: invalid provider key %q", key)
		}
		lower := strings.ToLower(key)
		if other, ok := canonical[lower]; ok {
			return nil, fmt.Errorf("llm catalog: duplicate provider %q (also %q)", key, other)
		}
		canonical[lower] = key
		if strings.TrimSpace(p.BaseURL) == "" {
			return nil, fmt.Errorf("llm catalog: provider %q has no base URL", key)
		}
		if len(p.Models) == 0 {
			return nil, fmt.Errorf("llm catalog: provider %q has no models", key)
		}
		models := make([]string, len(p.Models))
		seen := make(map[string]struct{}, len(p.Models))
		for i, model := range p.Models {
			if strings.TrimSpace(model) == "" || model != strings.TrimSpace(model) {
				return nil, fmt.Errorf("llm catalog: provider %q has an invalid model %q", key, model)
			}
			if _, ok := seen[model]; ok {
				return nil, fmt.Errorf("llm catalog: provider %q has duplicate model %q", key, model)
			}
			seen[model] = struct{}{}
			models[i] = model
		}
		out[key] = llmcatalogdom.Provider{Key: key, BaseURL: p.BaseURL, Models: models}
	}
	return out, nil
}

func cloneCatalog(in llmcatalogdom.Catalog) llmcatalogdom.Catalog {
	out := make(llmcatalogdom.Catalog, len(in))
	for key, p := range in {
		p.Models = append([]string(nil), p.Models...)
		out[key] = p
	}
	return out
}
