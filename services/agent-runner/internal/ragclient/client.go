// Package ragclient asks services/api's agent self-service knowledge endpoint
// (POST /api/v1/agents/me/rag/search) for passages the agent's bound knowledge
// bases hold for a turn.
//
// The search itself lives in services/api (internal/service/rag): that service
// owns the embedding provider and kb-db's kb_reader credentials, and it is
// where the "an agent never reads a base it is not bound to" rule is enforced.
// agent-runner holds nothing but the agent's own API key, so routing the
// lookup through the API keeps that one enforcement point — there is no second
// copy of the binding filter, and the vector database's read credentials never
// leave the API process.
package ragclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
)

// KeyIssuer provides the API key an agent acts with — the same contract as
// chatloop.AgentKeyIssuer/executor.AgentKeyIssuer, so *postgres.AgentKeyRepository
// satisfies it.
type KeyIssuer interface {
	APIKeyFor(ctx context.Context, agentID uuid.UUID) (string, error)
}

// DefaultTopK is the spec's default for a knowledge search (5 fragments).
const DefaultTopK = 5

// Fragment is one passage the search returned, together with what a citation
// needs: which base and document it came from, the heading it sits under, and
// its relevance score.
type Fragment struct {
	ChunkID    string  `json:"chunk_id"`
	DocumentID string  `json:"document_id"`
	KBID       string  `json:"kb_id"`
	KBName     string  `json:"kb_name"`
	SourceName string  `json:"source_name"`
	SourceURL  string  `json:"source_url"`
	Heading    string  `json:"heading"`
	ChunkIndex int     `json:"chunk_index"`
	Content    string  `json:"content"`
	Score      float64 `json:"score"`
}

// Client calls the API as one agent at a time: the agent's own API key scopes
// every search to the bases that agent is bound to, so nothing else needs to
// be passed.
type Client struct {
	baseURL    string
	keys       KeyIssuer
	httpClient *http.Client
}

// NewClient returns a Client that calls services/api at baseURL — the value of
// INTERSTORM_API_URL (e.g. "http://api:8080", no trailing /api/v1) — acting with
// each agent's own key from keys.
func NewClient(baseURL string, keys KeyIssuer) *Client {
	return &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		keys:       keys,
		httpClient: &http.Client{Timeout: 15 * time.Second},
	}
}

type searchRequest struct {
	Query string `json:"query"`
	TopK  int    `json:"top_k"`
}

type searchResponse struct {
	Data struct {
		Items []Fragment `json:"items"`
		TopK  int        `json:"top_k"`
	} `json:"data"`
}

// Search returns up to topK passages relevant to query across every knowledge
// base bound to agentID. An agent with no bindings gets an empty result, never
// an error: 'auto' mode with nothing to search is a normal, free state.
func (c *Client) Search(ctx context.Context, agentID uuid.UUID, query string, topK int) ([]Fragment, error) {
	if c == nil || c.baseURL == "" || c.keys == nil {
		return nil, errors.New("ragclient: not configured (InterstormAPIURL and an agent key issuer are required)")
	}
	if topK <= 0 {
		topK = DefaultTopK
	}
	key, err := c.keys.APIKeyFor(ctx, agentID)
	if err != nil {
		return nil, fmt.Errorf("ragclient: agent %s api key: %w", agentID, err)
	}
	body, err := json.Marshal(searchRequest{Query: query, TopK: topK})
	if err != nil {
		return nil, fmt.Errorf("ragclient: encode search request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/v1/agents/me/rag/search", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("ragclient: build search request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", key)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ragclient: search: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("ragclient: search failed with status %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	var out searchResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return nil, fmt.Errorf("ragclient: decode search response: %w", err)
	}
	return out.Data.Items, nil
}
