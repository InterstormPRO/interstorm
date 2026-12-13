package embedding

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode"

	embeddingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/embedding"
)

// Config is a provider configuration the service has already validated
// against the catalog (provider exists, model exists, dimension is the
// catalog's, base_url/API key requirements satisfied).
type Config struct {
	Provider  embeddingdom.Provider
	BaseURL   string
	Model     string
	Dimension int
	// APIKey is the plaintext key; empty for providers that need none.
	APIKey string
}

// Embedder turns texts into vectors whose width is Config.Dimension.
// Implementations return one vector per input, in input order.
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// httpTimeout bounds a single provider round-trip. Ingestion batches are at
// most 64 chunks, which a local Ollama answers well inside this; a hosted
// endpoint that needs longer is, for our purposes, broken.
const httpTimeout = 60 * time.Second

// New returns the embedder described by cfg.
func New(cfg Config) (Embedder, error) {
	switch cfg.Provider {
	case embeddingdom.ProviderNative:
		if cfg.Dimension <= 0 {
			return nil, fmt.Errorf("embedding: native provider needs a positive dimension, got %d", cfg.Dimension)
		}
		return nativeEmbedder{dim: cfg.Dimension}, nil
	case embeddingdom.ProviderOllama, embeddingdom.ProviderOpenAICompatible:
		if cfg.BaseURL == "" {
			return nil, fmt.Errorf("embedding: provider %q needs a base url", cfg.Provider)
		}
		return &httpEmbedder{cfg: cfg, client: &http.Client{Timeout: httpTimeout}}, nil
	}
	return nil, fmt.Errorf("embedding: unsupported provider %q", cfg.Provider)
}

// nativeEmbedder is the built-in offline vectoriser: signed feature hashing of
// word unigrams and bigrams, L2-normalised. Two texts that share vocabulary
// get a cosine similarity proportional to that overlap, which is enough for
// keyword-ish retrieval with no model, no key, and no network. It is
// deliberately not presented as a semantic model — the settings page labels it
// "Interstorm PRO lexical", and the docs say to switch to a real model for quality.
type nativeEmbedder struct {
	dim int
}

func (n nativeEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i] = n.vector(t)
	}
	return out, nil
}

func (n nativeEmbedder) vector(text string) []float32 {
	vec := make([]float32, n.dim)
	tokens := tokenize(text)
	for i, tok := range tokens {
		addTerm(vec, tok, 1)
		// Bigrams carry a little of the word order; 0.5 keeps unigrams dominant.
		if i > 0 {
			addTerm(vec, tokens[i-1]+" "+tok, 0.5)
		}
	}
	var sumSquares float64
	for _, v := range vec {
		sumSquares += float64(v) * float64(v)
	}
	if sumSquares == 0 {
		// Empty/punctuation-only text: a zero vector. Cosine distance against
		// it is undefined, so the search falls back to ILIKE for such queries.
		return vec
	}
	norm := float32(math.Sqrt(sumSquares))
	for i := range vec {
		vec[i] /= norm
	}
	return vec
}

// addTerm hashes term into one bucket of vec, with a sign taken from the hash's
// top bit so colliding terms cancel about as often as they reinforce instead of
// always accumulating.
func addTerm(vec []float32, term string, weight float32) {
	h := fnv.New64a()
	_, _ = h.Write([]byte(term))
	sum := h.Sum64()
	idx := int(sum % uint64(len(vec)))
	if sum&(1<<63) != 0 {
		weight = -weight
	}
	vec[idx] += weight
}

// tokenize lowercases text into runs of letters/digits. It is Unicode-aware so
// Cyrillic and other non-Latin scripts (which the customer's documents are full
// of) are tokenised as words rather than being dropped.
func tokenize(text string) []string {
	var (
		tokens []string
		b      strings.Builder
	)
	flush := func() {
		if b.Len() > 0 {
			tokens = append(tokens, b.String())
			b.Reset()
		}
	}
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToLower(r))
			continue
		}
		flush()
	}
	flush()
	return tokens
}

// httpEmbedder serves both HTTP providers; only the request/response shapes
// differ (see embedOpenAI / embedOllama).
type httpEmbedder struct {
	cfg    Config
	client *http.Client
}

func (h *httpEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	var (
		vecs [][]float32
		err  error
	)
	if h.cfg.Provider == embeddingdom.ProviderOllama {
		vecs, err = h.embedOllama(ctx, texts)
	} else {
		vecs, err = h.embedOpenAI(ctx, texts)
	}
	if err != nil {
		return nil, err
	}
	if len(vecs) != len(texts) {
		return nil, fmt.Errorf("embedding: %s returned %d vectors for %d texts", h.cfg.Provider, len(vecs), len(texts))
	}
	for i, v := range vecs {
		if len(v) != h.cfg.Dimension {
			return nil, fmt.Errorf("%w: model %q returned %d dims for text %d, catalog says %d",
				embeddingdom.ErrDimensionMismatch, h.cfg.Model, len(v), i, h.cfg.Dimension)
		}
	}
	return vecs, nil
}

// embedOpenAI speaks POST {base_url}/embeddings — OpenAI's documented shape,
// also served by vLLM, LM Studio, TEI, and most gateways. base_url must include
// the version prefix ("https://api.openai.com/v1").
func (h *httpEmbedder) embedOpenAI(ctx context.Context, texts []string) ([][]float32, error) {
	url := strings.TrimRight(h.cfg.BaseURL, "/") + "/embeddings"
	var resp struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
			Index     int       `json:"index"`
		} `json:"data"`
	}
	headers := map[string]string{}
	if h.cfg.APIKey != "" {
		headers["Authorization"] = "Bearer " + h.cfg.APIKey
	}
	body := map[string]any{"model": h.cfg.Model, "input": texts}
	if err := h.post(ctx, url, headers, body, &resp); err != nil {
		return nil, err
	}
	if len(resp.Data) != len(texts) {
		return nil, fmt.Errorf("embedding: openai_compatible returned %d vectors for %d texts", len(resp.Data), len(texts))
	}
	// index is authoritative: some gateways do not preserve input order.
	out := make([][]float32, len(texts))
	for _, d := range resp.Data {
		if d.Index < 0 || d.Index >= len(texts) {
			return nil, fmt.Errorf("embedding: openai_compatible returned index %d, want 0..%d", d.Index, len(texts)-1)
		}
		out[d.Index] = d.Embedding
	}
	for i, v := range out {
		if v == nil {
			return nil, fmt.Errorf("embedding: openai_compatible response is missing text %d", i)
		}
	}
	return out, nil
}

// embedOllama prefers the batch endpoint POST {base}/api/embed and falls back
// to the legacy single-prompt POST {base}/api/embeddings when the server
// predates it (404/405). A base_url that already ends in "/api" is tolerated so
// an obvious operator slip does not turn into /api/api/embed.
func (h *httpEmbedder) embedOllama(ctx context.Context, texts []string) ([][]float32, error) {
	base := strings.TrimSuffix(strings.TrimRight(h.cfg.BaseURL, "/"), "/api")

	var batch struct {
		Embeddings [][]float32 `json:"embeddings"`
	}
	err := h.post(ctx, base+"/api/embed", nil, map[string]any{"model": h.cfg.Model, "input": texts}, &batch)
	if err == nil {
		if len(batch.Embeddings) != len(texts) {
			return nil, fmt.Errorf("embedding: ollama returned %d vectors for %d texts", len(batch.Embeddings), len(texts))
		}
		return batch.Embeddings, nil
	}
	var se *statusError
	if !errors.As(err, &se) || (se.status != http.StatusNotFound && se.status != http.StatusMethodNotAllowed) {
		return nil, err
	}

	out := make([][]float32, len(texts))
	for i, t := range texts {
		var one struct {
			Embedding []float32 `json:"embedding"`
		}
		if err := h.post(ctx, base+"/api/embeddings", nil, map[string]any{"model": h.cfg.Model, "prompt": t}, &one); err != nil {
			return nil, err
		}
		out[i] = one.Embedding
	}
	return out, nil
}

// statusError is a non-2xx provider response, kept typed so embedOllama can
// distinguish "endpoint absent" from a real failure.
type statusError struct {
	provider string
	url      string
	status   int
	body     string
}

func (e *statusError) Error() string {
	body := strings.TrimSpace(e.body)
	if len(body) > 400 {
		body = body[:400] + "…"
	}
	return fmt.Sprintf("embedding: %s: %s returned %d: %s", e.provider, e.url, e.status, body)
}

// post marshals body, POSTs it with the given headers, and decodes a 2xx JSON
// response into out.
func (h *httpEmbedder) post(ctx context.Context, url string, headers map[string]string, body, out any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("embedding: encode request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("embedding: build request to %s: %w", url, err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := h.client.Do(req)
	if err != nil {
		return fmt.Errorf("embedding: %s: request to %s failed: %w", h.cfg.Provider, url, err)
	}
	defer func() { _ = resp.Body.Close() }()

	// 32 MiB covers 64 chunks of a 3072-dim model with room to spare; the cap
	// only exists so a misconfigured endpoint cannot exhaust memory.
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return fmt.Errorf("embedding: %s: read response from %s: %w", h.cfg.Provider, url, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &statusError{provider: string(h.cfg.Provider), url: url, status: resp.StatusCode, body: string(raw)}
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("embedding: %s: decode response from %s: %w", h.cfg.Provider, url, err)
	}
	return nil
}
