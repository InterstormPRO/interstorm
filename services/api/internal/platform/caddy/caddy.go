// Package caddy is the API's client for the gateway Caddy's admin API —
// the hot-reload surface the Interstorm site hosting (growth plan slice F,
// variant A) pushes site server entries through. The admin endpoint listens
// on the compose-internal network only (the gateway's Caddyfile enables it
// with the `admin` global option; the port is never published to the host),
// so every call here is deployment-internal traffic.
//
// The config is handled as raw JSON throughout: the gateway's whole config
// (the public routes, the internal MCP port, ...) travels untouched except
// for the server entries this package owns — identified by a "site_" key
// prefix — which are replaced wholesale. Re-marshalling the rest through
// Go structs would drop fields the adapter generates and this package
// knows nothing about.
package caddy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// KeyPrefix marks the gateway entries this package owns: it is the group tag of
// the route a site contributes to the public server, and — for configs written
// by the release that published one server per site — the name of that leftover
// server entry. Both shapes are cleaned up on every write, so a replace touches
// only this site's entry and never the gateway's own routes.
const KeyPrefix = "site_"

// Client talks to one Caddy admin endpoint.
type Client struct {
	baseURL string
	http    *http.Client
}

// New returns a client for the admin API at baseURL (e.g.
// "http://gateway:2019"). The URL is operator/deployment configuration —
// the same trust domain an SSH publish target's host is.
func New(baseURL string) *Client {
	return &Client{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		http:    &http.Client{Timeout: 30 * time.Second},
	}
}

// GetConfig returns the gateway's current JSON config verbatim.
func (c *Client) GetConfig(ctx context.Context) (json.RawMessage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/config/", nil)
	if err != nil {
		return nil, fmt.Errorf("caddy admin: build config request: %w", err)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("caddy admin: unreachable: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, fmt.Errorf("caddy admin: read config: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("caddy admin: get config answered %d: %s", resp.StatusCode, tailString(body))
	}
	return body, nil
}

// LoadConfig pushes a full JSON config through the admin API's /load —
// Caddy validates it and hot-swaps the running config; a rejected config
// leaves the previous one serving.
func (c *Client) LoadConfig(ctx context.Context, config json.RawMessage) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/load", bytes.NewReader(config))
	if err != nil {
		return fmt.Errorf("caddy admin: build load request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("caddy admin: unreachable: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("caddy admin: load config answered %d: %s", resp.StatusCode, tailString(body))
	}
	return nil
}

// tailString trims a response body down to what belongs in an error message.
func tailString(body []byte) string {
	const max = 500
	s := strings.TrimSpace(string(body))
	if len(s) > max {
		return s[len(s)-max:]
	}
	return s
}
