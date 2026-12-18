package caddy

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"strings"
)

// SiteServer is one Interstorm-hosted site's gateway entry: the hostnames the
// site answers on and the dist directory the gateway serves from them.
type SiteServer struct {
	// Key is the entry's identity — always KeyPrefix + the site's ID. It is
	// now the route group this site's route carries, which is how an update
	// replaces exactly one route and a delete retires it, without ever
	// touching the gateway's own routes or another site's.
	Key string
	// Listen is the hostnames the site answers on: {slug}.<base domain> is
	// always in there, and a custom domain joins it — both keep serving, and
	// nothing redirects from one to the other.
	Listen []string
	// Root is the site's dist directory as the gateway sees it (the hosting
	// volume's path inside the gateway container).
	Root string
}

// A site is a route of the gateway's public server, not a server of its own.
//
// Caddy only dispatches by Host *inside* one server: with raw JSON (what the
// admin API speaks) a server's `listen` entries are binding addresses, and two
// servers cannot share one. So an extra server per site is a dead entry
// whatever it listens on — a bare hostname even gets Caddy's "port 0"
// listener, an ephemeral port bound to the name's resolved address, so the
// request never reaches it and the platform's own catch-all answers with the
// web app instead of the site. The Caddyfile adapter avoids this by merging
// every site block of one port into a single server with host matchers, and
// that merged shape is what this package has to produce through /load.
//
// Injecting a host-matched route also feeds Caddy's automatic HTTPS: the names
// in a server's route matchers are managed the same way the Caddyfile's site
// addresses are, so a custom domain that resolves here gets a Let's Encrypt
// certificate and a plain-HTTP gateway (the compose default, a bare `:80`)
// keeps serving the site over HTTP without any redirect.

// siteRouteJSON is the JSON shape of one site's route inside a public server:
// it answers on the site's hostnames only, and its file_server is terminal so
// a missing path is the site's own 404 rather than the web app's SPA fallback.
func siteRouteJSON(srv SiteServer) (json.RawMessage, error) {
	route, err := json.Marshal(map[string]any{
		"group":    srv.Key,
		"match":    []any{map[string]any{"host": srv.Listen}},
		"terminal": true,
		"handle": []any{
			map[string]any{
				"handler":     "file_server",
				"root":        srv.Root,
				"index_names": []string{"index.html"},
			},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("caddy admin: marshal site route %q: %w", srv.Key, err)
	}
	return route, nil
}

// publicServerNames picks the servers a site's route belongs in: the ones that
// can actually carry public traffic, i.e. listen on the standard HTTP/HTTPS
// ports (or on no port, which Caddy reads as 443). Entries this package owns
// are skipped — a leftover per-site server from an earlier release must not
// collect routes — and so is every internal port (the gateway's :8080 MCP
// listener, the admin endpoint), because a site published there would be
// reachable by hostname from inside the deployment network only.
//
// The result is sorted: the config is re-pushed on every publish and a
// map-iteration order would make two identical pushes differ.
func publicServerNames(servers map[string]json.RawMessage) ([]string, error) {
	var names []string
	for name, raw := range servers {
		if strings.HasPrefix(name, KeyPrefix) {
			continue
		}
		var entry struct {
			Listen []string `json:"listen"`
		}
		if err := json.Unmarshal(raw, &entry); err != nil {
			return nil, fmt.Errorf("caddy admin: parse server %q: %w", name, err)
		}
		for _, addr := range entry.Listen {
			if isPublicListener(addr) {
				names = append(names, name)
				break
			}
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return nil, fmt.Errorf("caddy admin: the gateway config has no server listening on port 80 or 443, so there is nowhere to publish a site (SITE_ADDRESS is the gateway's public address — see deploy/caddy/Caddyfile)")
	}
	return names, nil
}

// isPublicListener reports whether one Caddy listen address can carry site
// traffic. An address with no port at all counts: Caddy serves it on 443.
func isPublicListener(addr string) bool {
	_, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return true
	}
	switch port {
	case "", "80", "443":
		return true
	}
	return false
}

// editSiteRoutes applies edit to one server's route list, leaving every other
// field of the server (its listeners, headers, logs, the gateway's own routes)
// untouched: the list is walked as json.RawMessage so nothing this package
// does not own is ever re-serialised through a struct.
func editSiteRoutes(raw json.RawMessage, edit func(routes []json.RawMessage) []json.RawMessage) (json.RawMessage, error) {
	var server map[string]json.RawMessage
	if err := json.Unmarshal(raw, &server); err != nil {
		return nil, fmt.Errorf("caddy admin: parse server: %w", err)
	}
	routes, err := serverRouteList(server)
	if err != nil {
		return nil, err
	}
	updated := edit(routes)
	if len(updated) == 0 {
		delete(server, "routes")
	} else {
		server["routes"], err = json.Marshal(updated)
		if err != nil {
			return nil, fmt.Errorf("caddy admin: marshal server routes: %w", err)
		}
	}
	out, err := json.Marshal(server)
	if err != nil {
		return nil, fmt.Errorf("caddy admin: marshal server: %w", err)
	}
	return out, nil
}

// serverRouteList reads a server's routes; a server without the key simply has
// no routes yet, which is an empty list rather than an error.
func serverRouteList(server map[string]json.RawMessage) ([]json.RawMessage, error) {
	raw, ok := server["routes"]
	if !ok || len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var routes []json.RawMessage
	if err := json.Unmarshal(raw, &routes); err != nil {
		return nil, fmt.Errorf("caddy admin: parse server routes: %w", err)
	}
	return routes, nil
}

// routeGroup is the group tag of one route, "" when it has none (the gateway's
// own routes are Caddyfile-generated and either carry a "groupN" tag this
// package never writes or no tag at all).
func routeGroup(raw json.RawMessage) string {
	var route struct {
		Group string `json:"group"`
	}
	if err := json.Unmarshal(raw, &route); err != nil {
		return ""
	}
	return route.Group
}

// withoutRoute drops every route tagged with key.
func withoutRoute(routes []json.RawMessage, key string) []json.RawMessage {
	kept := make([]json.RawMessage, 0, len(routes))
	for _, route := range routes {
		if routeGroup(route) == key {
			continue
		}
		kept = append(kept, route)
	}
	return kept
}

// UpsertSiteServer publishes one site inside the gateway's public server(s):
// fetch the current config, replace the site's own route (matched by its group
// tag) at the front of each public server's route list, and drop any leftover
// per-site server entry so an instance upgraded from the release that created
// one server per site converges on the working shape. Every other field of the
// gateway config travels as raw JSON, untouched.
//
// The route goes first, not last: Caddy sorts a server's routes by matcher
// specificity and keeps the written order for equal specificity, so ahead of
// the host-agnostic routes means a visitor who typed the site's own hostname
// gets the site even for a path the platform also serves (/api/...).
func (c *Client) UpsertSiteServer(ctx context.Context, srv SiteServer) error {
	route, err := siteRouteJSON(srv)
	if err != nil {
		return err
	}
	return c.mutateServers(ctx, func(servers map[string]json.RawMessage) error {
		// Resolved first: a gateway whose config cannot carry a site at all is
		// a configuration error worth reporting, not a publish that silently
		// leaves the site unreachable behind the web app.
		names, err := publicServerNames(servers)
		if err != nil {
			return err
		}
		delete(servers, srv.Key) // retire a leftover per-site server entry
		for _, name := range names {
			updated, err := editSiteRoutes(servers[name], func(routes []json.RawMessage) []json.RawMessage {
				return append([]json.RawMessage{route}, withoutRoute(routes, srv.Key)...)
			})
			if err != nil {
				return fmt.Errorf("caddy admin: publish site %q in server %q: %w", srv.Key, name, err)
			}
			servers[name] = updated
		}
		return nil
	})
}

// RemoveSiteServer retires a site's gateway entry — on deletion, so an address
// no longer serves, and on a move to 'external' hosting, so the instance stops
// answering for a domain the user's own server now owns. Both shapes are
// cleaned up: the route inside the public server and a leftover per-site
// server entry. Best effort: a gateway that cannot be reached never fails the
// caller's write, and a site recreated later re-registers its entry on the
// next publish.
func (c *Client) RemoveSiteServer(ctx context.Context, key string) error {
	return c.mutateServers(ctx, func(servers map[string]json.RawMessage) error {
		delete(servers, key)
		for name, raw := range servers {
			if strings.HasPrefix(name, KeyPrefix) {
				continue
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

// mutateServers runs one edit of the gateway config's server map and pushes
// the result back. An edit that fails aborts the push, so the gateway keeps
// serving the config it already had. The walk stays on json.RawMessage all the
// way down so no field of the gateway's own servers is ever re-serialised
// through a struct.
func (c *Client) mutateServers(ctx context.Context, edit func(servers map[string]json.RawMessage) error) error {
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

	if err := edit(servers); err != nil {
		return err
	}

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
