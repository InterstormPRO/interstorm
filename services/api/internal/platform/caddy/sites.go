package caddy

import (
	"context"
	"encoding/json"
	"fmt"
)

// SiteServer is one Interstorm-hosted site's gateway server entry: the hostnames
// the site answers on and the dist directory the gateway serves from it.
type SiteServer struct {
	// Key is the server-map key — always caddy.KeyPrefix + the site's ID, so
	// a replace touches exactly one site's entry and never the gateway's own
	// routes or another site's.
	Key string
	// Listen is the hostnames the server answers on: {slug}.<base domain> is
	// always in there, and a custom domain joins it — both keep
	// serving, and nothing redirects from one to the other.
	Listen []string
	// Root is the site's dist directory as the gateway sees it (the hosting
	// volume's path inside the gateway container).
	Root string
}

// serverEntryJSON is the JSON shape of one static site server. A domain
// listen address gets Caddy's automatic HTTPS — a Let's Encrypt certificate
// is requested and renewed per host, and the site stays unreachable ("awaits
// DNS") until the domain resolves to the instance, which is exactly the
// connect-domain wizard's expected state.
func serverEntryJSON(srv SiteServer) json.RawMessage {
	entry := map[string]any{
		"listen": srv.Listen,
		"routes": []any{
			map[string]any{
				"handle": []any{
					map[string]any{
						"handler":     "file_server",
						"root":        srv.Root,
						"index_names": []string{"index.html"},
					},
				},
			},
		},
	}
	out, err := json.Marshal(entry)
	if err != nil {
		// Only unreachable inputs (the Listen slice is plain strings).
		return nil
	}
	return out
}

// UpsertSiteServer replaces one site's server entry in the gateway config:
// fetch the current config, drop the entry under the site's key, insert the
// new one, push the whole config back through /load. Every other server —
// the gateway's public routes, the internal MCP port, other sites' entries —
// travels as raw JSON, untouched.
func (c *Client) UpsertSiteServer(ctx context.Context, srv SiteServer) error {
	entry := serverEntryJSON(srv)
	if entry == nil {
		return fmt.Errorf("caddy admin: marshal site server %q", srv.Key)
	}
	return c.mutateServers(ctx, func(servers map[string]json.RawMessage) {
		servers[srv.Key] = entry
	})
}

// RemoveSiteServer drops one site's server entry — the site-deletion path
// (growth plan decision 11) frees the domain's block the same way.
func (c *Client) RemoveSiteServer(ctx context.Context, key string) error {
	return c.mutateServers(ctx, func(servers map[string]json.RawMessage) {
		delete(servers, key)
	})
}

// mutateServers runs one edit of the gateway config's server map and pushes
// the result back. The walk stays on json.RawMessage all the way down so no
// field of the gateway's own servers is ever re-serialised through a struct.
func (c *Client) mutateServers(ctx context.Context, edit func(servers map[string]json.RawMessage)) error {
	current, err := c.GetConfig(ctx)
	if err != nil {
		return err
	}

	var cfg map[string]json.RawMessage
	if err := json.Unmarshal(current, &cfg); err != nil {
		return fmt.Errorf("caddy admin: parse config: %w", err)
	}
	httpApp, ok := cfg["apps"]
	if !ok {
		return fmt.Errorf("caddy admin: config has no apps section")
	}
	var apps map[string]json.RawMessage
	if err := json.Unmarshal(httpApp, &apps); err != nil {
		return fmt.Errorf("caddy admin: parse apps: %w", err)
	}
	httpRaw, ok := apps["http"]
	if !ok {
		return fmt.Errorf("caddy admin: config has no http app")
	}
	var httpAppFull map[string]json.RawMessage
	if err := json.Unmarshal(httpRaw, &httpAppFull); err != nil {
		return fmt.Errorf("caddy admin: parse http app: %w", err)
	}

	serversRaw, ok := httpAppFull["servers"]
	if !ok {
		// A config with no servers at all: start the map from scratch.
		serversRaw = json.RawMessage("{}")
	}
	var servers map[string]json.RawMessage
	if err := json.Unmarshal(serversRaw, &servers); err != nil {
		return fmt.Errorf("caddy admin: parse servers: %w", err)
	}

	edit(servers)

	serversRaw, err = json.Marshal(servers)
	if err != nil {
		return fmt.Errorf("caddy admin: marshal servers: %w", err)
	}
	httpAppFull["servers"] = serversRaw
	httpRaw, err = json.Marshal(httpAppFull)
	if err != nil {
		return fmt.Errorf("caddy admin: marshal http app: %w", err)
	}
	apps["http"] = httpRaw
	cfg["apps"], err = json.Marshal(apps)
	if err != nil {
		return fmt.Errorf("caddy admin: marshal apps: %w", err)
	}
	out, err := json.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("caddy admin: marshal config: %w", err)
	}
	return c.LoadConfig(ctx, out)
}
