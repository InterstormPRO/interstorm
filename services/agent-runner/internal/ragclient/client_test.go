package ragclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// stubKeys stands in for *postgres.AgentKeyRepository: it records which agent
// the key was requested for, so a test can assert the search acts as that
// agent and nobody else.
type stubKeys struct {
	key string
	err error
	got uuid.UUID
}

func (s *stubKeys) APIKeyFor(_ context.Context, agentID uuid.UUID) (string, error) {
	s.got = agentID
	return s.key, s.err
}

func TestSearchSendsTheAgentsKeyAndDecodesFragments(t *testing.T) {
	var gotPath, gotKey, gotQuery string
	var gotTopK int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotKey = r.Header.Get("X-API-Key")
		var body struct {
			Query string `json:"query"`
			TopK  int    `json:"top_k"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		gotQuery, gotTopK = body.Query, body.TopK
		_, _ = w.Write([]byte(`{"data":{"items":[{"chunk_id":"c1","kb_id":"kb1","kb_name":"Handbook",` +
			`"source_name":"deploys.md","source_url":"https://example.test/deploys","heading":"Friday releases",` +
			`"chunk_index":2,"content":"Deploys run on Fridays.","score":0.91}],"top_k":5}}`))
	}))
	defer srv.Close()

	keys := &stubKeys{key: "agent-key"}
	agentID := uuid.New()
	// The trailing slash exercises NewClient's TrimRight: the API path must not
	// end up as "//api/v1/...".
	got, err := NewClient(srv.URL+"/", keys).Search(context.Background(), agentID, "when do deploys run?", 0)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}

	if gotPath != "/api/v1/agents/me/rag/search" {
		t.Fatalf("path = %q, want the agent self-service search endpoint", gotPath)
	}
	if gotKey != "agent-key" {
		t.Fatalf("X-API-Key = %q, want the agent's own key", gotKey)
	}
	if keys.got != agentID {
		t.Fatalf("key issued for agent %s, want %s", keys.got, agentID)
	}
	if gotQuery != "when do deploys run?" {
		t.Fatalf("query = %q, want this turn's message", gotQuery)
	}
	if gotTopK != DefaultTopK {
		t.Fatalf("top_k = %d, want the default %d when the caller passes 0", gotTopK, DefaultTopK)
	}

	if len(got) != 1 {
		t.Fatalf("got %d fragments, want 1", len(got))
	}
	f := got[0]
	if f.Content != "Deploys run on Fridays." || f.KBName != "Handbook" || f.SourceName != "deploys.md" ||
		f.SourceURL != "https://example.test/deploys" || f.Heading != "Friday releases" || f.ChunkIndex != 2 {
		t.Fatalf("fragment lost citation fields: %+v", f)
	}
	if f.Score < 0.9 {
		t.Fatalf("score = %v, want the API's 0.91", f.Score)
	}
}

func TestSearchReportsANon200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"code":"FORBIDDEN","message":"not bound"}}`))
	}))
	defer srv.Close()

	_, err := NewClient(srv.URL, &stubKeys{key: "k"}).Search(context.Background(), uuid.New(), "q", 3)
	if err == nil {
		t.Fatal("Search accepted a 403")
	}
	if !strings.Contains(err.Error(), "403") || !strings.Contains(err.Error(), "not bound") {
		t.Fatalf("error = %v, want the status and the API's message so the cause is visible in the log", err)
	}
}

// TestSearchFailsWhenTheKeyIsUnavailable covers the case a chat turn hits when
// an agent has no API key: the error must name the agent, never a secret.
func TestSearchFailsWhenTheKeyIsUnavailable(t *testing.T) {
	_, err := NewClient("http://api:8080", &stubKeys{err: errors.New("no api key")}).Search(context.Background(), uuid.New(), "q", 3)
	if err == nil || !strings.Contains(err.Error(), "no api key") {
		t.Fatalf("error = %v, want the key issuer's error", err)
	}
}

func TestSearchOnAnUnconfiguredClientFails(t *testing.T) {
	if _, err := NewClient("", &stubKeys{key: "k"}).Search(context.Background(), uuid.New(), "q", 3); err == nil {
		t.Fatal("Search succeeded without a base URL")
	}
}
