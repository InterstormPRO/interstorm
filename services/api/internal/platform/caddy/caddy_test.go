package caddy

// Slice F — the gateway admin API client: the config round-trip and the
// per-site server entry replace/remove. The stub stands in for Caddy's
// admin endpoints (GET /config/, POST /load).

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

// gatewayConfig is a realistic-shaped gateway config: one untouched server
// (the gateway's own routes) under apps.http.servers.
const gatewayConfig = `{
	"apps": {
		"http": {
			"servers": {
				"srv0": {
					"listen": [":80"],
					"routes": [{"handle": [{"handler": "subroute", "routes": []}]}],
					"automatic_https": {"disable": true}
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

func TestUpsertSiteServerReplacesOnlyItsOwnEntry(t *testing.T) {
	client, stub := newStubClient(t, gatewayConfig)
	err := client.UpsertSiteServer(context.Background(), SiteServer{
		Key:    KeyPrefix + "11111111-1111-1111-1111-111111111111",
		Listen: []string{"landing.example.com"},
		Root:   "/var/www/sites/dist/landing",
	})
	if err != nil {
		t.Fatalf("UpsertSiteServer: %v", err)
	}
	if stub.loads != 1 {
		t.Fatalf("load calls = %d, want 1", stub.loads)
	}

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
	// The http app keeps everything it had besides the servers map.
	var protocols []string
	if err := json.Unmarshal(httpApp["protocols"], &protocols); err != nil || len(protocols) != 2 {
		t.Fatalf("protocols did not survive the round-trip: %v", err)
	}
	var servers map[string]json.RawMessage
	if err := json.Unmarshal(httpApp["servers"], &servers); err != nil {
		t.Fatal(err)
	}
	// The gateway's own server survives the round-trip field-complete
	// (re-marshalled compact, but nothing dropped or altered).
	var srv0 map[string]any
	if err := json.Unmarshal(servers["srv0"], &srv0); err != nil {
		t.Fatalf("srv0 did not survive the round-trip: %v", err)
	}
	if listen, _ := srv0["listen"].([]any); len(listen) != 1 || listen[0] != ":80" {
		t.Fatalf("srv0 listen altered: %v", srv0["listen"])
	}
	if ah, ok := srv0["automatic_https"].(map[string]any); !ok || ah["disable"] != true {
		t.Fatalf("srv0 automatic_https altered: %v", srv0["automatic_https"])
	}
	entry := string(servers[KeyPrefix+"11111111-1111-1111-1111-111111111111"])
	for _, want := range []string{"landing.example.com", "/var/www/sites/dist/landing", "file_server", "index.html"} {
		if !strings.Contains(entry, want) {
			t.Fatalf("site server entry missing %q: %s", want, entry)
		}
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
	config := `{
		"apps": {"http": {"servers": {
			"srv0": {"listen": [":80"]},
			"` + KeyPrefix + `22222222-2222-2222-2222-222222222222": {"listen": ["gone.example.com"]}
		}}}
	}`
	client, stub := newStubClient(t, config)
	if err := client.RemoveSiteServer(context.Background(), KeyPrefix+"22222222-2222-2222-2222-222222222222"); err != nil {
		t.Fatalf("RemoveSiteServer: %v", err)
	}
	var loaded struct {
		Apps struct {
			HTTP struct {
				Servers map[string]json.RawMessage `json:"servers"`
			} `json:"http"`
		} `json:"apps"`
	}
	if err := json.Unmarshal(stub.lastLoad, &loaded); err != nil {
		t.Fatal(err)
	}
	if _, ok := loaded.Apps.HTTP.Servers[KeyPrefix+"22222222-2222-2222-2222-222222222222"]; ok {
		t.Fatal("site server entry was not removed")
	}
	if _, ok := loaded.Apps.HTTP.Servers["srv0"]; !ok {
		t.Fatal("gateway server entry was removed")
	}
}
