package caddy

// Slice F — the gateway admin API client: the config round-trip and the
// per-site route this package publishes inside the gateway's public server.
// The stub stands in for Caddy's admin endpoints (GET /config/, POST /load).

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// adminStub is a minimal Caddy admin API stand-in: GET /config/ answers the
// stored config, POST /load stores the body it receives (202, like the real
// endpoint) and counts the calls.
type adminStub struct {
	config   json.RawMessage
	lastLoad json.RawMessage
	loads    int
	loadErr  int // non-zero: answer this status instead of 202
}

func (s *adminStub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/config/":
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(s.config)
	case "/load":
		s.loads++
		if s.loadErr != 0 {
			w.WriteHeader(s.loadErr)
			_, _ = w.Write([]byte(`{"error":"bad config"}`))
			return
		}
		buf := new(bytes.Buffer)
		_, _ = buf.ReadFrom(r.Body)
		s.lastLoad = json.RawMessage(buf.String())
		w.WriteHeader(http.StatusAccepted)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// gatewayConfig is a realistic-shaped gateway config: the public server the
// Caddyfile generates for SITE_ADDRESS (its own routes, port 80) and the
// internal :8080 listener the MCP server and agent-runner fetch bundles
// through. A site belongs in the first one only.
const gatewayConfig = `{
	"apps": {
		"http": {
			"servers": {
				"srv0": {
					"listen": [":80"],
					"routes": [
						{"match": [{"path": ["/api/*"]}], "handle": [{"handler": "reverse_proxy", "upstreams": [{"dial": "api:8080"}]}]},
						{"handle": [{"handler": "subroute", "routes": []}]}
					],
					"automatic_https": {"disable": true}
				},
				"internal": {
					"listen": [":8080"],
					"routes": [{"handle": [{"handler": "file_server", "root": "/var/www/plugins-mcp"}]}]
				}
			},
			"protocols": ["h1", "h2"]
		}
	}
}`

func newStubClient(t *testing.T, config string) (*Client, *adminStub) {
	t.Helper()
	stub := &adminStub{config: json.RawMessage(config)}
	srv := httptest.NewServer(stub)
	t.Cleanup(srv.Close)
	return New(srv.URL), stub
}

func TestGetConfig(t *testing.T) {
	client, _ := newStubClient(t, gatewayConfig)
	got, err := client.GetConfig(context.Background())
	if err != nil {
		t.Fatalf("GetConfig: %v", err)
	}
	if string(got) != gatewayConfig {
		t.Fatalf("GetConfig returned %s", got)
	}
}

func TestGetConfigErrorStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		_, _ = w.Write([]byte("boom"))
	}))
	defer srv.Close()
	client := New(srv.URL)
	if _, err := client.GetConfig(context.Background()); err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("GetConfig err = %v, want the status", err)
	}
}

// loadedServers digs apps.http.servers out of the config the client pushed.
func loadedServers(t *testing.T, stub *adminStub) map[string]json.RawMessage {
	t.Helper()
	var loaded map[string]json.RawMessage
	if err := json.Unmarshal(stub.lastLoad, &loaded); err != nil {
		t.Fatalf("loaded config is not valid JSON: %v", err)
	}
	var apps map[string]json.RawMessage
	if err := json.Unmarshal(loaded["apps"], &apps); err != nil {
		t.Fatal(err)
	}
	var httpApp map[string]json.RawMessage
	if err := json.Unmarshal(apps["http"], &httpApp); err != nil {
		t.Fatal(err)
	}
	var servers map[string]json.RawMessage
	if err := json.Unmarshal(httpApp["servers"], &servers); err != nil {
		t.Fatal(err)
	}
	return servers
}

// serverRoutes digs one server's route list out of a loaded config.
func serverRoutes(t *testing.T, servers map[string]json.RawMessage, name string) []map[string]any {
	t.Helper()
	var server map[string]json.RawMessage
	if err := json.Unmarshal(servers[name], &server); err != nil {
		t.Fatalf("server %q did not survive the round-trip: %v", name, err)
	}
	raw, ok := server["routes"]
	if !ok {
		return nil
	}
	var routes []map[string]any
	if err := json.Unmarshal(raw, &routes); err != nil {
		t.Fatalf("server %q routes: %v", name, err)
	}
	return routes
}

const siteKey = KeyPrefix + "11111111-1111-1111-1111-111111111111"

func TestUpsertSiteServerInjectsOneRouteIntoThePublicServer(t *testing.T) {
	client, stub := newStubClient(t, gatewayConfig)
	err := client.UpsertSiteServer(context.Background(), SiteServer{
		Key:    siteKey,
		Listen: []string{"landing.example.com"},
		Root:   "/var/www/sites/dist/landing",
	})
	if err != nil {
		t.Fatalf("UpsertSiteServer: %v", err)
	}
	if stub.loads != 1 {
		t.Fatalf("load calls = %d, want 1", stub.loads)
	}

	servers := loadedServers(t, stub)
	// Everything the http app holds besides the servers map travels untouched —
	// the walk never re-serialises a field through a struct it does not own.
	if !strings.Contains(string(stub.lastLoad), `"protocols":["h1","h2"]`) {
		t.Fatalf("the http app lost a field it does not own: %s", stub.lastLoad)
	}
	// A site is no longer its own server: two servers cannot share a listener,
	// so an extra entry would never see a request (and a portless one even got
	// Caddy's ephemeral "port 0" listener).
	if _, ok := servers[siteKey]; ok {
		t.Fatal("a per-site server entry was created; the site must be a route of the public server")
	}

	// The gateway's own server keeps its listeners and its automatic_https
	// block, and gains exactly one route — in front of the host-agnostic ones,
	// so a visitor on the site's hostname reaches the dist instead of the app.
	var srv0 map[string]any
	if err := json.Unmarshal(servers["srv0"], &srv0); err != nil {
		t.Fatal(err)
	}
	if listen, _ := srv0["listen"].([]any); len(listen) != 1 || listen[0] != ":80" {
		t.Fatalf("srv0 listen altered: %v", srv0["listen"])
	}
	if ah, ok := srv0["automatic_https"].(map[string]any); !ok || ah["disable"] != true {
		t.Fatalf("srv0 automatic_https altered: %v", srv0["automatic_https"])
	}
	routes := serverRoutes(t, servers, "srv0")
	if len(routes) != 3 {
		t.Fatalf("srv0 route count = %d, want the gateway's 2 plus the site's", len(routes))
	}
	own := routes[0]
	if own["group"] != siteKey {
		t.Fatalf("first route is not the site's: %v", own["group"])
	}
	if own["terminal"] != true {
		t.Fatalf("site route must be terminal, so a missing path is the site's own 404: %v", own)
	}
	body, _ := json.Marshal(own)
	for _, want := range []string{"landing.example.com", "/var/www/sites/dist/landing", "file_server", "index.html"} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("site route missing %q: %s", want, body)
		}
	}
	// The gateway's routes travel untouched behind it.
	mid, _ := json.Marshal(routes[1])
	if !strings.Contains(string(mid), "reverse_proxy") {
		t.Fatalf("the /api route was altered: %s", mid)
	}
	last, _ := json.Marshal(routes[2])
	if !strings.Contains(string(last), "subroute") {
		t.Fatalf("the catch-all route was altered: %s", last)
	}

	// The internal port never carries a site: it is compose-internal, and
	// publishing there would answer the hostname only for other containers.
	if internal := serverRoutes(t, servers, "internal"); len(internal) != 1 {
		t.Fatalf("internal server routes = %d, want its own untouched", len(internal))
	}
}

func TestUpsertSiteServerReplacesItsOwnRouteOnly(t *testing.T) {
	client, stub := newStubClient(t, gatewayConfig)
	srv := SiteServer{Key: siteKey, Listen: []string{"landing.example.com"}, Root: "/var/www/sites/dist/landing"}
	// A re-publish after a second hostname is connected must replace the site's
	// route, not stack another one in front of it.
	for _, listen := range [][]string{srv.Listen, {"landing.example.com", "www.land.example"}} {
		srv.Listen = listen
		if err := client.UpsertSiteServer(context.Background(), srv); err != nil {
			t.Fatalf("UpsertSiteServer: %v", err)
		}
	}
	routes := serverRoutes(t, loadedServers(t, stub), "srv0")
	if len(routes) != 3 {
		t.Fatalf("srv0 route count = %d, want one site route total", len(routes))
	}
	if routes[0]["group"] != siteKey {
		t.Fatalf("the replaced route is not the site's: %v", routes[0]["group"])
	}
	body, _ := json.Marshal(routes[0])
	if !strings.Contains(string(body), "www.land.example") {
		t.Fatalf("the second hostname is missing: %s", body)
	}
}

func TestUpsertSiteServerNeedsAPublicServer(t *testing.T) {
	// A gateway whose every listener is internal cannot serve a site at all.
	// Reporting that beats the old behaviour of pushing an entry nothing ever
	// matched and calling the publish a success.
	client, stub := newStubClient(t, `{"apps":{"http":{"servers":{"internal":{"listen":[":8080"]}}}}}`)
	err := client.UpsertSiteServer(context.Background(), SiteServer{
		Key: siteKey, Listen: []string{"a.example.com"}, Root: "/var/www/sites/dist/a",
	})
	if err == nil || !strings.Contains(err.Error(), "port 80 or 443") {
		t.Fatalf("UpsertSiteServer err = %v, want the missing public server", err)
	}
	if stub.loads != 0 {
		t.Fatalf("load calls = %d, want a rejected edit never pushed", stub.loads)
	}
}

func TestUpsertSiteServerRejectsBrokenConfig(t *testing.T) {
	client, _ := newStubClient(t, `{"admin":{"defaults":{}}}`)
	err := client.UpsertSiteServer(context.Background(), SiteServer{
		Key:    KeyPrefix + "x",
		Listen: []string{"a.example.com"},
		Root:   "/var/www/sites/dist/a",
	})
	if err == nil || !strings.Contains(err.Error(), "apps") {
		t.Fatalf("UpsertSiteServer err = %v, want the missing apps section", err)
	}
}

func TestLoadConfigErrorStatus(t *testing.T) {
	client, stub := newStubClient(t, gatewayConfig)
	stub.loadErr = 400
	err := client.LoadConfig(context.Background(), json.RawMessage(`{}`))
	if err == nil || !strings.Contains(err.Error(), "400") {
		t.Fatalf("LoadConfig err = %v, want the status", err)
	}
}

func TestRemoveSiteServer(t *testing.T) {
	// Both shapes are cleaned up: the route inside the public server, and a
	// per-site server entry left behind by the release that created one.
	config := `{
		"apps": {"http": {"servers": {
			"srv0": {"listen": [":80"], "routes": [
				{"group": "` + KeyPrefix + `22222222-2222-2222-2222-222222222222", "match": [{"host": ["gone.example.com"]}], "handle": [{"handler": "file_server"}]},
				{"handle": [{"handler": "subroute", "routes": []}]}
			]},
			"` + KeyPrefix + `22222222-2222-2222-2222-222222222222": {"listen": ["gone.example.com"]}
		}}}
	}`
	client, stub := newStubClient(t, config)
	if err := client.RemoveSiteServer(context.Background(), KeyPrefix+"22222222-2222-2222-2222-222222222222"); err != nil {
		t.Fatalf("RemoveSiteServer: %v", err)
	}
	servers := loadedServers(t, stub)
	if _, ok := servers[KeyPrefix+"22222222-2222-2222-2222-222222222222"]; ok {
		t.Fatal("the leftover site server entry was not removed")
	}
	routes := serverRoutes(t, servers, "srv0")
	if len(routes) != 1 {
		t.Fatalf("srv0 route count = %d, want the site route gone", len(routes))
	}
	body, _ := json.Marshal(routes)
	if strings.Contains(string(body), "gone.example.com") || strings.Contains(string(body), "file_server") {
		t.Fatalf("the site route survived: %s", body)
	}
	if !strings.Contains(string(body), "subroute") {
		t.Fatalf("the gateway's own route was removed: %s", body)
	}
}

func TestIsPublicListener(t *testing.T) {
	// Only the standard ports (and an address with no port at all, which Caddy
	// serves on 443) can answer for a hostname a visitor typed.
	for _, tc := range []struct {
		addr string
		want bool
	}{
		{":80", true},
		{":443", true},
		{"example.com:443", true},
		{"site.example.com", true},
		{"[::1]:80", true},
		{":8080", false},
		{"127.0.0.1:2019", false},
		{"gateway:8080", false},
	} {
		if got := isPublicListener(tc.addr); got != tc.want {
			t.Errorf("isPublicListener(%q) = %v, want %v", tc.addr, got, tc.want)
		}
	}
}
