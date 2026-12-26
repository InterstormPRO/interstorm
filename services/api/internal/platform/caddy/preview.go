package caddy

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// PreviewKeyPrefix tags the gateway route that exposes one environment port
// forward as an HTTPS preview host. It is deliberately a different prefix from
// KeyPrefix: a preview is not a published site, so retiring a site must never
// drop a live preview route (and vice versa) even though both live inside the
// same public server.
const PreviewKeyPrefix = "preview_"

// PreviewKey is a preview route's identity — the route group one environment
// port forward owns. Derived from the forward's own ID, so the same forward
// always maps to the same group and an update replaces exactly one route.
func PreviewKey(forwardID uuid.UUID) string {
	return PreviewKeyPrefix + forwardID.String()
}

// PreviewRoute is one port forward's gateway entry: the hostname it becomes
// reachable on and the address the gateway proxies to.
type PreviewRoute struct {
	// Key is the route group, always PreviewKey(forwardID).
	Key string
	// Host is the preview hostname (pv-<forward id>.<base domain>) — the
	// matcher, and the name Caddy's automatic HTTPS will request a certificate
	// for.
	Host string
	// Upstream is what the gateway dials: a cluster DNS name and port on
	// Kubernetes, or host.docker.internal:<published port> on Docker.
	Upstream string
}

// previewUpstreamHost is the Host header the gateway presents to a preview
// upstream. A dev server guards its own origin: Vite (and therefore Astro)
// answers 403 "Blocked request. This host ... is not allowed" for any Host it
// has not been told to expect, and the preview hostname is a gateway-side name
// the project has never heard of. Rewriting it to the loopback name — which
// every dev server allows by default — keeps the guard intact for a developer's
// own machine while letting the preview through. Nothing in a preview build
// depends on the Host: the served pages use relative asset URLs, and the HMR
// socket is proxied on the same route.
const previewUpstreamHost = "localhost"

// previewRouteJSON is the JSON shape of one preview route inside a public
// server.
//
// Two handlers, in this order: the response header first, so it is set even for
// an upstream that answers with a redirect or an error, and the reverse proxy
// second. X-Robots-Tag is the preview's only content policy — a preview is a
// dev server, and nothing should index it. The route is terminal for its host,
// which is what keeps a visitor who typed the preview hostname from falling
// through to the platform's own SPA routes.
func previewRouteJSON(route PreviewRoute) (json.RawMessage, error) {
	out, err := json.Marshal(map[string]any{
		"group":    route.Key,
		"match":    []any{map[string]any{"host": []string{route.Host}}},
		"terminal": true,
		"handle": []any{
			map[string]any{
				"handler": "headers",
				"response": map[string]any{
					"set": map[string]any{"X-Robots-Tag": []string{"noindex, nofollow"}},
				},
			},
			map[string]any{
				"handler":   "reverse_proxy",
				"upstreams": []any{map[string]any{"dial": route.Upstream}},
				"headers": map[string]any{
					"request": map[string]any{
						"set": map[string]any{"Host": []string{previewUpstreamHost}},
					},
				},
			},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("caddy admin: marshal preview route %q: %w", route.Key, err)
	}
	return out, nil
}

// UpsertPreviewRoute publishes one preview route inside the gateway's public
// server(s), ahead of the platform's own routes — the same shape
// UpsertSiteServer uses, and for the same reason: a host-matched route both
// wins dispatch for its hostname and gets picked up by Caddy's automatic HTTPS,
// so the preview is served over TLS with no extra listener, no opened port and
// no certificate of its own.
func (c *Client) UpsertPreviewRoute(ctx context.Context, route PreviewRoute) error {
	raw, err := previewRouteJSON(route)
	if err != nil {
		return err
	}
	return c.mutateServers(ctx, func(servers map[string]json.RawMessage) error {
		names, err := publicServerNames(servers)
		if err != nil {
			return err
		}
		for _, name := range names {
			updated, err := editSiteRoutes(servers[name], func(routes []json.RawMessage) []json.RawMessage {
				return append([]json.RawMessage{raw}, withoutRoute(routes, route.Key)...)
			})
			if err != nil {
				return fmt.Errorf("caddy admin: publish preview %q in server %q: %w", route.Key, name, err)
			}
			servers[name] = updated
		}
		return nil
	})
}

// RemovePreviewRoute retires a preview route from every server this package
// could have put it in. Best effort at the caller: a gateway that cannot be
// reached must not fail an environment delete, and the route is keyed by the
// forward's ID, so a forward recreated later can't collide with a ghost.
func (c *Client) RemovePreviewRoute(ctx context.Context, key string) error {
	return c.mutateServers(ctx, func(servers map[string]json.RawMessage) error {
		for name, raw := range servers {
			if strings.HasPrefix(name, KeyPrefix) || strings.HasPrefix(name, PreviewKeyPrefix) {
				continue // a leftover per-site/per-preview server entry isn't a route holder
			}
			updated, err := editSiteRoutes(raw, func(routes []json.RawMessage) []json.RawMessage {
				return withoutRoute(routes, key)
			})
			if err != nil {
				continue // a server this package cannot parse holds no route of ours
			}
			servers[name] = updated
		}
		return nil
	})
}
