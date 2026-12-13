// Package embedding implements the vectorisers behind embeddingdom.Service:
// a built-in deterministic lexical embedder ("native"), Ollama, and any
// OpenAI-compatible /embeddings endpoint. It also owns the model catalog
// (embedding_models.json) that the settings page renders its pickers from.
//
// The package is transport-only: it never reads the database or the settings
// row. Callers hand it a fully validated Config and get vectors back; deciding
// which Config is active, and validating it against the catalog, is the
// service's job.
package embedding

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sync"

	embeddingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/embedding"
)

//go:embed embedding_models.json
var catalogJSON []byte

// catalogFile mirrors embedding_models.json. It is a separate shape from the
// domain Catalog because the domain type deliberately carries no JSON tags —
// the wire format of a compiled-in file is this package's concern.
type catalogFile struct {
	Version   string               `json:"version"`
	Providers []catalogProviderRow `json:"providers"`
}

type catalogProviderRow struct {
	ID              string            `json:"id"`
	Label           string            `json:"label"`
	BaseURLRequired bool              `json:"base_url_required"`
	APIKeyRequired  bool              `json:"api_key_required"`
	DefaultBaseURL  string            `json:"default_base_url"`
	Models          []catalogModelRow `json:"models"`
}

type catalogModelRow struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Dimension int    `json:"dimension"`
}

var (
	catalogOnce sync.Once
	catalogVal  embeddingdom.Catalog
	catalogErr  error
)

// Catalog returns the model catalog compiled into the binary. Parsed once;
// a malformed file is a programming error that surfaces on first use (the
// service constructor and the settings page both go through here).
func Catalog() (embeddingdom.Catalog, error) {
	catalogOnce.Do(func() {
		catalogVal, catalogErr = parseCatalog(catalogJSON)
	})
	return catalogVal, catalogErr
}

func parseCatalog(raw []byte) (embeddingdom.Catalog, error) {
	var file catalogFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return embeddingdom.Catalog{}, fmt.Errorf("embedding catalog: parse: %w", err)
	}
	if len(file.Providers) == 0 {
		return embeddingdom.Catalog{}, fmt.Errorf("embedding catalog: no providers")
	}
	out := embeddingdom.Catalog{Version: file.Version}
	for _, p := range file.Providers {
		prov := embeddingdom.Provider(p.ID)
		if !prov.Valid() {
			return embeddingdom.Catalog{}, fmt.Errorf("embedding catalog: unknown provider %q", p.ID)
		}
		if len(p.Models) == 0 {
			return embeddingdom.Catalog{}, fmt.Errorf("embedding catalog: provider %q has no models", p.ID)
		}
		cp := embeddingdom.CatalogProvider{
			Provider:        prov,
			Label:           p.Label,
			BaseURLRequired: p.BaseURLRequired,
			APIKeyRequired:  p.APIKeyRequired,
			DefaultBaseURL:  p.DefaultBaseURL,
		}
		for _, m := range p.Models {
			if m.ID == "" || m.Dimension <= 0 {
				return embeddingdom.Catalog{}, fmt.Errorf("embedding catalog: provider %q has an invalid model %q (dimension %d)", p.ID, m.ID, m.Dimension)
			}
			cp.Models = append(cp.Models, embeddingdom.CatalogModel{ID: m.ID, Label: m.Label, Dimension: m.Dimension})
		}
		out.Providers = append(out.Providers, cp)
	}
	return out, nil
}
