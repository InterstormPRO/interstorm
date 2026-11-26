package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestChatSendsTheConfiguredRequestAndReturnsTheAssistantText(t *testing.T) {
	var (
		path    string
		auth    string
		payload struct {
			Model       string    `json:"model"`
			Messages    []Message `json:"messages"`
			MaxTokens   int       `json:"max_tokens"`
			Temperature float64   `json:"temperature"`
		}
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, auth = r.URL.Path, r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode request: %v", err)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"## Decisions\nShip it."}}]}`))
	}))
	defer server.Close()

	client := New(Config{BaseURL: server.URL + "/v1/", APIKey: "sk-test", Model: "gpt-test"})
	reply, err := client.Chat(context.Background(), []Message{
		{Role: "system", Content: "be brief"},
		{Role: "user", Content: "summarize"},
	}, 32)
	if err != nil {
		t.Fatalf("Chat error = %v", err)
	}
	if reply != "## Decisions\nShip it." {
		t.Fatalf("reply = %q", reply)
	}
	// The trailing slash in the base URL must not double up.
	if path != "/v1/chat/completions" {
		t.Fatalf("path = %q, want /v1/chat/completions", path)
	}
	if auth != "Bearer sk-test" {
		t.Fatalf("authorization = %q", auth)
	}
	if payload.Model != "gpt-test" || payload.MaxTokens != 32 || len(payload.Messages) != 2 {
		t.Fatalf("request payload = %+v", payload)
	}
	if payload.Temperature <= 0 || payload.Temperature >= 1 {
		t.Fatalf("temperature = %v, want a low sampling value", payload.Temperature)
	}
}

func TestChatSurfacesTheProviderErrorBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":{"message":"invalid api key"}}`, http.StatusUnauthorized)
	}))
	defer server.Close()

	_, err := New(Config{BaseURL: server.URL, Model: "gpt-test"}).Chat(context.Background(), []Message{{Role: "user", Content: "hi"}}, 8)
	if err == nil {
		t.Fatal("Chat error = nil, want the provider failure")
	}
	if !strings.Contains(err.Error(), "401") || !strings.Contains(err.Error(), "invalid api key") {
		t.Fatalf("error = %v, want the status and the provider body", err)
	}
}

func TestChatRejectsAnUnusableResponse(t *testing.T) {
	for name, body := range map[string]string{
		"no choices":    `{"choices":[]}`,
		"empty content": `{"choices":[{"message":{"content":"  "}}]}`,
		"not json":      `not json`,
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(body))
			}))
			defer server.Close()
			if _, err := New(Config{BaseURL: server.URL, Model: "m"}).Chat(context.Background(), []Message{{Role: "user", Content: "hi"}}, 8); err == nil {
				t.Fatal("Chat error = nil, want a decode failure")
			}
		})
	}
}

func TestChatRequiresABaseURLAndModel(t *testing.T) {
	if _, err := New(Config{Model: "m"}).Chat(context.Background(), nil, 8); err == nil {
		t.Fatal("Chat without a base URL succeeded")
	}
	if _, err := New(Config{BaseURL: "http://example.test"}).Chat(context.Background(), nil, 8); err == nil {
		t.Fatal("Chat without a model succeeded")
	}
	if _, err := New(Config{BaseURL: "example.test", Model: "m"}).Chat(context.Background(), nil, 8); err == nil {
		t.Fatal("Chat with a relative base URL succeeded")
	}
}

func TestNewDefaultsTheTimeout(t *testing.T) {
	if got := New(Config{}).cfg.Timeout; got != 120*time.Second {
		t.Fatalf("timeout = %v, want 120s", got)
	}
	if got := New(Config{Timeout: time.Second}).cfg.Timeout; got != time.Second {
		t.Fatalf("timeout = %v, want the configured value", got)
	}
}
