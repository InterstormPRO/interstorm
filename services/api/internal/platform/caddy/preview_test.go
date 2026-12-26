package caddy

// The preview half of the gateway client: one route per environment port
// forward, inside the public server, so a dev server is reachable over the
// hostname Caddy already terminates with TLS.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
)

var previewForwardID = uuid.MustParse("33333333-3333-3333-3333-333333333333")

func TestPreviewKeyIsScopedApartFromASiteKey(t *testing.T) {
	key := PreviewKey(previewForwardID)
	if !strings.HasPrefix(key, PreviewKeyPrefix) {
		t.Fatalf("PreviewKey = %q, want the %q prefix", key, PreviewKeyPrefix)
	}
	// A preview is not a published site: retiring one must never be able to match
	// the other's key, or a site delete would drop a live preview route.
	if strings.HasPrefix(key, KeyPrefix) {
		t.Errorf("a preview key collides with the site key namespace: %q", key)
	}
	if PreviewKey(previewForwardID) != key || PreviewKey(uuid.New()) == key {
		t.Error("PreviewKey must be stable per forward and unique across forwards")
	}
}

func TestUpsertPreviewRouteShape(t *testing.T) {
	client, stub := newStubClient(t, gatewayConfig)
	route := PreviewRoute{
		Key:      PreviewKey(previewForwardID),
		Host:     "pv-333333333333.interstorm.site",
		Upstream: "host.docker.internal:2301",
	}
	if err := client.UpsertPreviewRoute(context.Background(), route); err != nil {
		t.Fatalf("UpsertPreviewRoute: %v", err)
	}
	if stub.loads != 1 {
		t.Fatalf("load calls = %d, want 1", stub.loads)
	}

	servers := loadedServers(t, stub)
	if _, ok := servers[route.Key]; ok {
		t.Fatal("a per-preview server entry was created; a preview is a route of the public server")
	}
	// The gateway's own listeners and its automatic_https block survive: the
	// preview is served by the listener that already answers for the platform.
	var srv0 map[string]any
	if err := json.Unmarshal(servers["srv0"], &srv0); err != nil {
		t.Fatal(err)
	}
	if listen, _ := srv0["listen"].([]any); len(listen) != 1 || listen[0] != ":80" {
		t.Fatalf("srv0 listen altered: %v", srv0["listen"])
	}

	routes := serverRoutes(t, servers, "srv0")
	if len(routes) != 3 {
		t.Fatalf("srv0 route count = %d, want the gateway's 2 plus the preview's", len(routes))
	}
	got := routes[0]
	if got["group"] != route.Key {
		t.Fatalf("the preview route is not first, so the platform's routes would win its host: %v", got["group"])
	}
	if got["terminal"] != true {
		t.Fatalf("a preview route must be terminal, or its host falls through to the SPA: %v", got)
	}
	match, _ := got["match"].([]any)
	if len(match) != 1 {
		t.Fatalf("preview route match = %v, want one host matcher", got["match"])
	}
	if hosts, _ := match[0].(map[string]any)["host"].([]any); len(hosts) != 1 || hosts[0] != route.Host {
		t.Fatalf("preview route hosts = %v, want %q", match[0], route.Host)
	}

	body, _ := json.Marshal(got)
	text := string(body)
	for _, want := range []string{"X-Robots-Tag", "noindex, nofollow", "reverse_proxy", `"dial":"host.docker.internal:2301"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("preview route missing %q: %s", want, text)
		}
	}
	// The header goes before the proxy: a dev server that answers with a redirect
	// or an error still must not be indexed.
	handles, _ := got["handle"].([]any)
	if len(handles) != 2 {
		t.Fatalf("preview route handlers = %d, want the header then the proxy", len(handles))
	}
	if first, _ := handles[0].(map[string]any)["handler"].(string); first != "headers" {
		t.Fatalf("first handler = %q, want headers before the proxy", first)
	}
	// The proxy answers for the loopback name: Vite's host guard 403s any Host it
	// was not told to expect, and the preview hostname is a gateway-side name the
	// site has never seen. Without this the preview is a blank frame in prod.
	proxy, _ := handles[1].(map[string]any)
	hostSet := proxy["headers"].(map[string]any)["request"].(map[string]any)["set"].(map[string]any)["Host"].([]any)
	if len(hostSet) != 1 || hostSet[0] != "localhost" {
		t.Fatalf("upstream Host rewrite = %v, want [localhost]", hostSet)
	}

	// The internal listener never carries a preview: nothing outside the compose
	// network resolves the hostname there.
	if internal := serverRoutes(t, servers, "internal"); len(internal) != 1 {
		t.Fatalf("internal server routes = %d, want its own untouched", len(internal))
	}
	if !strings.Contains(string(stub.lastLoad), `"protocols":["h1","h2"]`) {
		t.Fatalf("the http app lost a field it does not own: %s", stub.lastLoad)
	}
}

// The studio polls EnsurePreview while a dev server boots, and each /load is a
// gateway reload — so a repeat must replace the one route it owns rather than
// stacking a second matcher for the same hostname.
func TestUpsertPreviewRouteReplacesItsOwnGroupOnly(t *testing.T) {
	client, stub := newStubClient(t, gatewayConfig)
	// Every upsert reads the gateway's current config, so the stub has to keep
	// what the last load wrote — otherwise the test would prove that a route is
	// not duplicated rather than that it is replaced.
	applyLoads := func() { stub.config = stub.lastLoad }
	route := PreviewRoute{Key: PreviewKey(previewForwardID), Host: "pv-a.interstorm.site", Upstream: "host.docker.internal:2301"}
	if err := client.UpsertPreviewRoute(context.Background(), route); err != nil {
		t.Fatalf("UpsertPreviewRoute: %v", err)
	}
	applyLoads()
	route.Host = "pv-b.interstorm.site"
	route.Upstream = "interstorm-env-1.envs.svc.cluster.local:4321"
	if err := client.UpsertPreviewRoute(context.Background(), route); err != nil {
		t.Fatalf("UpsertPreviewRoute (update): %v", err)
	}

	routes := serverRoutes(t, loadedServers(t, stub), "srv0")
	if len(routes) != 3 {
		t.Fatalf("srv0 route count = %d, want one preview route total", len(routes))
	}
	body, _ := json.Marshal(routes[0])
	text := string(body)
	if !strings.Contains(text, route.Host) || !strings.Contains(text, route.Upstream) {
		t.Fatalf("the updated preview route is missing: %s", text)
	}
	if strings.Contains(text, "pv-a.interstorm.site") {
		t.Fatalf("the superseded hostname is still matched: %s", text)
	}
	// A second forward is a second route, untouched by the first's update.
	applyLoads()
	other := PreviewRoute{Key: PreviewKey(uuid.New()), Host: "pv-c.interstorm.site", Upstream: "host.docker.internal:2302"}
	if err := client.UpsertPreviewRoute(context.Background(), other); err != nil {
		t.Fatalf("UpsertPreviewRoute (second forward): %v", err)
	}
	routes = serverRoutes(t, loadedServers(t, stub), "srv0")
	if len(routes) != 4 {
		t.Fatalf("srv0 route count = %d, want both forwards", len(routes))
	}
	if routes[1]["group"] != route.Key {
		t.Fatalf("the first forward's route was dropped: %v", routes[1]["group"])
	}
}

func TestUpsertPreviewRouteNeedsAPublicServer(t *testing.T) {
	client, stub := newStubClient(t, `{"apps":{"http":{"servers":{"internal":{"listen":[":8080"]}}}}}`)
	err := client.UpsertPreviewRoute(context.Background(), PreviewRoute{
		Key: PreviewKey(previewForwardID), Host: "pv-a.interstorm.site", Upstream: "host.docker.internal:2301",
	})
	if err == nil || !strings.Contains(err.Error(), "port 80 or 443") {
		t.Fatalf("UpsertPreviewRoute err = %v, want the missing public server", err)
	}
	if stub.loads != 0 {
		t.Fatalf("load calls = %d, want a rejected edit never pushed", stub.loads)
	}
}

func TestRemovePreviewRoute(t *testing.T) {
	key := PreviewKey(previewForwardID)
	config := `{
		"apps": {"http": {"servers": {
			"srv0": {"listen": [":80"], "routes": [
				{"group": "` + key + `", "match": [{"host": ["pv-a.interstorm.site"]}], "terminal": true, "handle": [{"handler": "reverse_proxy"}]},
				{"group": "` + siteKey + `", "match": [{"host": ["landing.example.com"]}], "handle": [{"handler": "file_server"}]},
				{"handle": [{"handler": "subroute", "routes": []}]}
			]}
		}}}
	}`
	client, stub := newStubClient(t, config)
	if err := client.RemovePreviewRoute(context.Background(), key); err != nil {
		t.Fatalf("RemovePreviewRoute: %v", err)
	}
	routes := serverRoutes(t, loadedServers(t, stub), "srv0")
	if len(routes) != 2 {
		t.Fatalf("srv0 route count = %d, want the preview route gone", len(routes))
	}
	body, _ := json.Marshal(routes)
	if strings.Contains(string(body), "pv-a.interstorm.site") {
		t.Fatalf("the preview route survived: %s", body)
	}
	// A site's route and the gateway's own catch-all are not this call's business:
	// a preview and a published site are separate lifecycles.
	if !strings.Contains(string(body), siteKey) || !strings.Contains(string(body), "subroute") {
		t.Fatalf("routes that are not the preview's were removed: %s", body)
	}
}

// Removing a route that is not there is not an error — the cleanup runs from
// environment deletes, where failing on "already gone" would make an environment
// undeletable.
func TestRemovePreviewRouteIsIdempotent(t *testing.T) {
	client, stub := newStubClient(t, gatewayConfig)
	if err := client.RemovePreviewRoute(context.Background(), PreviewKey(uuid.New())); err != nil {
		t.Fatalf("RemovePreviewRoute: %v", err)
	}
	if stub.loads != 1 {
		t.Fatalf("load calls = %d, want the unchanged config pushed once", stub.loads)
	}
	if routes := serverRoutes(t, loadedServers(t, stub), "srv0"); len(routes) != 2 {
		t.Fatalf("srv0 route count = %d, want the gateway's own routes untouched", len(routes))
	}
}
