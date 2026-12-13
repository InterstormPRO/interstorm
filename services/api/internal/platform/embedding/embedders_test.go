package embedding

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	embeddingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/embedding"
)

func TestCatalogCarriesTheRequiredModels(t *testing.T) {
	cat, err := Catalog()
	if err != nil {
		t.Fatalf("Catalog: %v", err)
	}
	// The minimal set the spec names, plus the built-in model the seeded
	// settings row points at: losing any of these would silently strand an
	// existing configuration.
	required := []struct {
		provider embeddingdom.Provider
		model    string
		dim      int
	}{
		{embeddingdom.ProviderNative, "interstorm-hash-v1", 1536},
		{embeddingdom.ProviderOllama, "nomic-embed-text", 768},
		{embeddingdom.ProviderOllama, "bge-m3", 1024},
		{embeddingdom.ProviderOpenAICompatible, "text-embedding-3-small", 1536},
	}
	for _, want := range required {
		m, prov, ok := cat.Model(want.provider, want.model)
		if !ok {
			t.Fatalf("catalog is missing %s/%s", want.provider, want.model)
		}
		if m.Dimension != want.dim {
			t.Errorf("%s/%s dimension = %d, want %d", want.provider, want.model, m.Dimension, want.dim)
		}
		switch want.provider {
		case embeddingdom.ProviderNative:
			if prov.BaseURLRequired || prov.APIKeyRequired {
				t.Errorf("native provider must not require a base url or key")
			}
		case embeddingdom.ProviderOllama:
			if !prov.BaseURLRequired || prov.APIKeyRequired {
				t.Errorf("ollama: base_url_required=%v api_key_required=%v, want true/false", prov.BaseURLRequired, prov.APIKeyRequired)
			}
		case embeddingdom.ProviderOpenAICompatible:
			if !prov.BaseURLRequired || !prov.APIKeyRequired {
				t.Errorf("openai_compatible must require a base url and a key")
			}
		}
	}
}

func TestCatalogRejectsUnknownModel(t *testing.T) {
	cat, err := Catalog()
	if err != nil {
		t.Fatalf("Catalog: %v", err)
	}
	if _, _, ok := cat.Model(embeddingdom.ProviderNative, "text-embedding-3-small"); ok {
		t.Fatal("native provider must not advertise a hosted model")
	}
}

func TestNativeEmbedderIsDeterministicNormalisedAndLexical(t *testing.T) {
	ctx := context.Background()
	emb := nativeEmbedder{dim: 256}
	texts := []string{
		"Квартальный отчёт по продажам за март",
		"Квартальный отчёт по продажам за март",
		"Правила оформления командировок",
	}
	vecs, err := emb.Embed(ctx, texts)
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if len(vecs) != len(texts) {
		t.Fatalf("got %d vectors for %d texts", len(vecs), len(texts))
	}
	for i, v := range vecs {
		if len(v) != 256 {
			t.Fatalf("vector %d has %d dims, want 256", i, len(v))
		}
		if got := norm(v); math.Abs(got-1) > 1e-4 {
			t.Errorf("vector %d norm = %v, want 1", i, got)
		}
	}
	if cosine(vecs[0], vecs[1]) < 0.999 {
		t.Errorf("identical texts produced different vectors (cosine %v)", cosine(vecs[0], vecs[1]))
	}
	if sim := cosine(vecs[0], vecs[2]); sim > 0.5 {
		t.Errorf("unrelated texts look similar (cosine %v)", sim)
	}
}

func TestNativeEmbedderEmptyTextYieldsZeroVector(t *testing.T) {
	vecs, err := (nativeEmbedder{dim: 32}).Embed(context.Background(), []string{"!!! ..."})
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	for i, c := range vecs[0] {
		if c != 0 || math.IsNaN(float64(c)) {
			t.Fatalf("component %d = %v, want 0", i, c)
		}
	}
}

func TestOpenAICompatibleEmbedderReordersByIndex(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" {
			t.Errorf("path = %q, want /v1/embeddings", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer sk-test" {
			t.Errorf("Authorization = %q", got)
		}
		var body struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if body.Model != "text-embedding-3-small" || len(body.Input) != 2 {
			t.Errorf("model=%q inputs=%d", body.Model, len(body.Input))
		}
		// Deliberately out of order: index is authoritative.
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"index": 1, "embedding": []float32{0, 0, 1}},
				{"index": 0, "embedding": []float32{1, 0, 0}},
			},
		})
	}))
	defer srv.Close()

	emb, err := New(Config{
		Provider:  embeddingdom.ProviderOpenAICompatible,
		BaseURL:   srv.URL + "/v1/",
		Model:     "text-embedding-3-small",
		Dimension: 3,
		APIKey:    "sk-test",
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	vecs, err := emb.Embed(context.Background(), []string{"a", "b"})
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if vecs[0][0] != 1 || vecs[1][2] != 1 {
		t.Fatalf("vectors not ordered by index: %v", vecs)
	}
}

func TestOpenAICompatibleEmbedderReportsDimensionMismatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"index": 0, "embedding": []float32{1, 0}}},
		})
	}))
	defer srv.Close()

	emb, err := New(Config{
		Provider:  embeddingdom.ProviderOpenAICompatible,
		BaseURL:   srv.URL,
		Model:     "text-embedding-3-small",
		Dimension: 1536,
		APIKey:    "sk-test",
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	_, err = emb.Embed(context.Background(), []string{"a"})
	if err == nil {
		t.Fatal("expected a dimension mismatch error")
	}
	if !errors.Is(err, embeddingdom.ErrDimensionMismatch) {
		t.Fatalf("error = %v, want ErrDimensionMismatch", err)
	}
}

func TestOllamaUsesBatchEndpoint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/embed" {
			t.Errorf("path = %q, want /api/embed", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"embeddings": [][]float32{{1, 0}, {0, 1}},
		})
	}))
	defer srv.Close()

	// A base_url that already ends in /api must still hit /api/embed once.
	emb, err := New(Config{
		Provider:  embeddingdom.ProviderOllama,
		BaseURL:   srv.URL + "/api",
		Model:     "nomic-embed-text",
		Dimension: 2,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	vecs, err := emb.Embed(context.Background(), []string{"a", "b"})
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if len(vecs) != 2 {
		t.Fatalf("got %d vectors, want 2", len(vecs))
	}
}

func TestOllamaFallsBackToLegacyEndpoint(t *testing.T) {
	var legacyCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/embed":
			http.NotFound(w, r)
		case "/api/embeddings":
			legacyCalls++
			_ = json.NewEncoder(w).Encode(map[string]any{"embedding": []float32{1, 2}})
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
		}
	}))
	defer srv.Close()

	emb, err := New(Config{
		Provider:  embeddingdom.ProviderOllama,
		BaseURL:   srv.URL,
		Model:     "nomic-embed-text",
		Dimension: 2,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := emb.Embed(context.Background(), []string{"a", "b"}); err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if legacyCalls != 2 {
		t.Fatalf("legacy endpoint called %d times, want 2 (once per text)", legacyCalls)
	}
}

func TestOpenAICompatibleSurfacesProviderError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":{"message":"invalid api key"}}`, http.StatusUnauthorized)
	}))
	defer srv.Close()

	emb, err := New(Config{
		Provider:  embeddingdom.ProviderOpenAICompatible,
		BaseURL:   srv.URL,
		Model:     "text-embedding-3-small",
		Dimension: 1536,
		APIKey:    "wrong",
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	_, err = emb.Embed(context.Background(), []string{"a"})
	if err == nil {
		t.Fatal("expected an error for 401")
	}
	var se *statusError
	if !errors.As(err, &se) || se.status != http.StatusUnauthorized {
		t.Fatalf("error = %v, want a 401 statusError", err)
	}
	if !strings.Contains(err.Error(), "invalid api key") {
		t.Fatalf("provider body not surfaced: %v", err)
	}
}

func norm(v []float32) float64 {
	var s float64
	for _, c := range v {
		s += float64(c) * float64(c)
	}
	return math.Sqrt(s)
}

func cosine(a, b []float32) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}
