// Package embeddingsvc implements embeddingdom.Service: validation of the
// admin's provider choice against the compiled-in catalog, at-rest encryption
// of the provider key, and the single Embed entry point the RAG pipeline uses.
package embeddingsvc

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	embeddingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/embedding"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/embedding"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/secret"
)

// probeText is what the connection test embeds. It is ASCII so the result is
// comparable across providers; the native embedder is Unicode-aware anyway.
const probeText = "Interstorm PRO embedding connection probe"

// previewComponents is how many vector components the test result echoes back.
const previewComponents = 4

// Service is the concrete implementation of embeddingdom.Service.
type Service struct {
	repo    embeddingdom.Repository
	catalog embeddingdom.Catalog
	enc     *secret.Encryptor
	// newEmbedder is a seam for tests; production uses embedding.New.
	newEmbedder func(embedding.Config) (embedding.Embedder, error)
}

// New returns a configured embedding service. enc may be nil — then no API key
// can be stored, and Update explains why instead of writing plaintext
// (the built-in provider needs no key, so the feature still works).
func New(repo embeddingdom.Repository, enc *secret.Encryptor) (*Service, error) {
	catalog, err := embedding.Catalog()
	if err != nil {
		return nil, err
	}
	return &Service{repo: repo, catalog: catalog, enc: enc, newEmbedder: embedding.New}, nil
}

// Get returns the stored settings with the API key reduced to HasAPIKey.
func (s *Service) Get(ctx context.Context) (*embeddingdom.Settings, error) {
	stored, err := s.repo.Get(ctx)
	if err != nil {
		return nil, err
	}
	out := *stored
	out.APIKeyCiphertext = nil
	return &out, nil
}

// Catalog returns the compiled-in model catalog.
func (s *Service) Catalog() embeddingdom.Catalog { return s.catalog }

// Update validates the input, encrypts a new key when supplied, and persists.
func (s *Service) Update(ctx context.Context, in embeddingdom.UpdateInput, updatedBy uuid.UUID) (*embeddingdom.Settings, error) {
	stored, err := s.repo.Get(ctx)
	if err != nil {
		return nil, err
	}
	resolved, err := s.resolve(in, stored)
	if err != nil {
		return nil, err
	}
	resolved.UpdatedBy = &updatedBy

	saved, err := s.repo.Update(ctx, resolved)
	if err != nil {
		return nil, err
	}
	out := *saved
	out.APIKeyCiphertext = nil
	return &out, nil
}

// resolve turns the writable input into a full settings row: the catalog
// decides the dimension, the provider decides whether base_url and a key are
// required, and the stored row supplies whatever the admin left untouched.
//
// base_url is administrator-supplied and may legitimately point at loopback or
// a private network (an Ollama instance often runs on localhost, TEI in-cluster),
// so it is validated for shape only — requiring http(s) with a host — and never
// resolved against a private-range allowlist. The endpoint that can write it is
// gated by settings:write, a root-equivalent instance permission, so there is no
// lower-privileged caller who could use this as an SSRF pivot.
func (s *Service) resolve(in embeddingdom.UpdateInput, stored *embeddingdom.Settings) (*embeddingdom.Settings, error) {
	provider := in.Provider
	if provider == "" {
		provider = stored.Provider
	}
	if !provider.Valid() {
		return nil, fmt.Errorf("%w: %q", embeddingdom.ErrUnknownProvider, provider)
	}
	modelID := strings.TrimSpace(in.Model)
	if modelID == "" {
		modelID = stored.Model
	}
	model, prov, ok := s.catalog.Model(provider, modelID)
	if !ok {
		return nil, fmt.Errorf("%w: %s/%s", embeddingdom.ErrUnknownModel, provider, modelID)
	}

	baseURL := ""
	if prov.BaseURLRequired {
		baseURL = strings.TrimSpace(in.BaseURL)
		if baseURL == "" {
			baseURL = strings.TrimSpace(stored.BaseURL)
		}
		if baseURL == "" {
			return nil, fmt.Errorf("%w: %s", embeddingdom.ErrBaseURLRequired, provider)
		}
		if err := validateBaseURL(baseURL); err != nil {
			return nil, err
		}
		baseURL = strings.TrimRight(baseURL, "/")
	}

	// Key handling: a supplied non-empty key replaces the stored one; an empty
	// string clears it; nil keeps it — but only while the provider stays the
	// same, since a key stored for one provider is meaningless for another.
	var ciphertext *string
	switch {
	case in.APIKey != nil && *in.APIKey != "":
		if s.enc == nil {
			return nil, embeddingdom.ErrEncryptionUnavailable
		}
		enc, err := s.enc.Encrypt(strings.TrimSpace(*in.APIKey))
		if err != nil {
			return nil, fmt.Errorf("embedding: encrypt api key: %w", err)
		}
		ciphertext = &enc
	case in.APIKey != nil:
		// Explicit "" — clear.
		ciphertext = nil
	case provider == stored.Provider:
		ciphertext = stored.APIKeyCiphertext
	}

	if prov.APIKeyRequired && ciphertext == nil {
		return nil, fmt.Errorf("%w: %s", embeddingdom.ErrAPIKeyRequired, provider)
	}
	// A provider that needs no key must not keep an unused secret around.
	if !prov.APIKeyRequired {
		ciphertext = nil
	}

	return &embeddingdom.Settings{
		Provider:         provider,
		BaseURL:          baseURL,
		Model:            model.ID,
		Dimension:        model.Dimension,
		APIKeyCiphertext: ciphertext,
		HasAPIKey:        ciphertext != nil,
	}, nil
}

// validateBaseURL checks shape only — see resolve's comment for why private
// addresses are allowed.
func validateBaseURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("%w: %q", embeddingdom.ErrInvalidBaseURL, raw)
	}
	return nil
}

// Test embeds the probe text with either the form's values (override) or the
// stored ones and reports the measured width, latency, and a rounded preview.
func (s *Service) Test(ctx context.Context, override *embeddingdom.UpdateInput) (*embeddingdom.TestResult, error) {
	stored, err := s.repo.Get(ctx)
	if err != nil {
		return nil, err
	}
	in := embeddingdom.UpdateInput{Provider: stored.Provider, BaseURL: stored.BaseURL, Model: stored.Model}
	if override != nil {
		if override.Provider != "" {
			in.Provider = override.Provider
		}
		if override.BaseURL != "" {
			in.BaseURL = override.BaseURL
		}
		if override.Model != "" {
			in.Model = override.Model
		}
		in.APIKey = override.APIKey
	}
	resolved, err := s.resolve(in, stored)
	if err != nil {
		return nil, err
	}

	cfg := embedding.Config{
		Provider:  resolved.Provider,
		BaseURL:   resolved.BaseURL,
		Model:     resolved.Model,
		Dimension: resolved.Dimension,
	}
	cfg.APIKey, err = s.decryptKey(resolved)
	if err != nil {
		return nil, err
	}
	emb, err := s.newEmbedder(cfg)
	if err != nil {
		return nil, err
	}

	started := time.Now()
	vecs, err := emb.Embed(ctx, []string{probeText})
	latency := time.Since(started).Milliseconds()
	if err != nil {
		return nil, err
	}
	if len(vecs) != 1 || len(vecs[0]) == 0 {
		return nil, fmt.Errorf("embedding: provider returned no vector for the probe text")
	}
	return &embeddingdom.TestResult{
		Provider:          resolved.Provider,
		Model:             resolved.Model,
		Dimension:         len(vecs[0]),
		ExpectedDimension: resolved.Dimension,
		LatencyMS:         latency,
		Preview:           preview(vecs[0]),
	}, nil
}

// Embed vectorises texts with the stored settings.
func (s *Service) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, embeddingdom.ErrEmptyInput
	}
	stored, err := s.repo.Get(ctx)
	if err != nil {
		return nil, err
	}
	apiKey, err := s.decryptKey(stored)
	if err != nil {
		return nil, err
	}
	emb, err := s.newEmbedder(embedding.Config{
		Provider:  stored.Provider,
		BaseURL:   stored.BaseURL,
		Model:     stored.Model,
		Dimension: stored.Dimension,
		APIKey:    apiKey,
	})
	if err != nil {
		return nil, err
	}
	return emb.Embed(ctx, texts)
}

// decryptKey returns the plaintext provider key, empty when none is stored.
// A decryption failure means ENCRYPTION_KEY was rotated or lost after the key
// was saved; that is an error for the embedding callers (ingestion, search,
// test) and must not be papered over with an empty key, which would surface as
// a confusing 401 from the provider. Get deliberately never decrypts, so a
// rotation problem cannot break the settings page itself.
func (s *Service) decryptKey(stored *embeddingdom.Settings) (string, error) {
	if stored.APIKeyCiphertext == nil || s.enc == nil {
		return "", nil
	}
	plain, err := s.enc.Decrypt(*stored.APIKeyCiphertext)
	if err != nil {
		return "", fmt.Errorf("embedding: decrypt stored api key: %w", err)
	}
	return plain, nil
}

// preview rounds the first components for display; a full 1536-dim vector has no
// business in an admin form. Component order is preserved so the numbers are a
// stable fingerprint of the model's output.
func preview(vec []float32) []float64 {
	n := previewComponents
	if len(vec) < n {
		n = len(vec)
	}
	out := make([]float64, 0, n)
	for _, v := range vec[:n] {
		out = append(out, math.Round(float64(v)*10000)/10000)
	}
	return out
}
