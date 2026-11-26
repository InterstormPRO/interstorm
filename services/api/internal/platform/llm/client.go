// Package llm implements a minimal OpenAI-compatible chat completion client.
// It exists for server-side features that need a model but must not depend on
// the agent runtime (the meeting protocol builder), so it only covers the
// single request shape those features use.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Config contains server-only protocol provider settings.
type Config struct {
	BaseURL string
	APIKey  string
	Model   string
	// Timeout bounds one completion. Protocol requests carry a whole
	// transcript, so this is deliberately generous.
	Timeout time.Duration
}

// Message is one chat message.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Client issues chat completions against {BaseURL}/chat/completions.
type Client struct {
	cfg  Config
	http *http.Client
}

// New creates a chat client. An omitted Timeout falls back to 120 seconds.
func New(cfg Config) *Client {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 120 * time.Second
	}
	return &Client{cfg: cfg, http: &http.Client{Timeout: cfg.Timeout}}
}

// Chat sends messages and returns the assistant text. Provider failures carry
// the provider's own error body so the settings page and the protocol notice
// can show what actually went wrong (wrong model, revoked key, ...).
func (c *Client) Chat(ctx context.Context, messages []Message, maxTokens int) (string, error) {
	if strings.TrimSpace(c.cfg.BaseURL) == "" || strings.TrimSpace(c.cfg.Model) == "" {
		return "", fmt.Errorf("llm: base URL and model are required")
	}
	endpoint, err := url.Parse(strings.TrimRight(c.cfg.BaseURL, "/") + "/chat/completions")
	if err != nil || endpoint.Scheme == "" || endpoint.Host == "" {
		return "", fmt.Errorf("llm: invalid base URL")
	}
	if maxTokens <= 0 {
		maxTokens = 4000
	}
	payload, err := json.Marshal(map[string]any{
		"model":       c.cfg.Model,
		"messages":    messages,
		"max_tokens":  maxTokens,
		"temperature": 0.2,
		"stream":      false,
	})
	if err != nil {
		return "", fmt.Errorf("llm: encode request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(payload))
	if err != nil {
		return "", fmt.Errorf("llm: create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("llm: request failed: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024+1))
	if err != nil {
		return "", fmt.Errorf("llm: read response: %w", err)
	}
	if len(data) > 4*1024*1024 {
		return "", fmt.Errorf("llm: provider response exceeds 4 MiB")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("llm: provider returned %s: %s", resp.Status, truncate(strings.TrimSpace(string(data)), 2000))
	}
	var body struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		return "", fmt.Errorf("llm: decode response: %w", err)
	}
	if len(body.Choices) == 0 {
		return "", fmt.Errorf("llm: provider returned no choices")
	}
	text := strings.TrimSpace(body.Choices[0].Message.Content)
	if text == "" {
		return "", fmt.Errorf("llm: provider returned empty content")
	}
	return text, nil
}

func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return s[:limit] + "…"
}
