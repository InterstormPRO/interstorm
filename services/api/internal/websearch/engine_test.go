package websearch

// The engine's job is to pick a provider from the resolved row and report what
// happened, including which provider happened. A keyless fallback has to be
// visible in the answer, and a row that cannot work must be refused before a
// socket is opened rather than after.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	websearchdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/websearch"
)

// fixtureEngine is an Engine whose client talks to a local server. The guard is
// tested in transport_test.go against a real dial; here the subject is which
// provider a row selects and what the engine reports back.
func fixtureEngine(t *testing.T, handler http.HandlerFunc) (*Engine, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return &Engine{tr: fixtureTransport(t, srv)}, srv
}

func TestEngineSearchAnswersFromTheRowsProvider(t *testing.T) {
	var hits int32
	e, srv := fixtureEngine(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		if r.URL.Path != "/search" {
			t.Errorf("path = %q, want the SearXNG search method", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(searXNGOneResult))
	})
	results, provider, err := e.Search(context.Background(), Query{
		Text:  "открытые учебники",
		Limit: 3,
		Settings: &websearchdom.Settings{
			Enabled: true, Provider: websearchdom.ProviderSearXNG, SearXNGBaseURL: srv.URL,
		},
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if provider != websearchdom.ProviderSearXNG {
		t.Errorf("provider = %q", provider)
	}
	if len(results) != 1 || results[0].Title != "Страница" {
		t.Fatalf("results = %+v", results)
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Errorf("round trips = %d, want 1", got)
	}
}

// TestEngineSearchWithRunsTheNamedProviderRegardlessOfTheRow is the fallback's
// contract: the settings page probes an engine it has not saved, and the service's
// opt-in fallback asks DuckDuckGo after a paid index refused. Both must go to the
// named provider and still read their knobs from the row.
func TestEngineSearchWithRunsTheNamedProviderRegardlessOfTheRow(t *testing.T) {
	var path, host string
	e, srv := fixtureEngine(t, func(w http.ResponseWriter, r *http.Request) {
		path, host = r.URL.Path, r.Host
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(searXNGOneResult))
	})
	// The row says Yandex; the caller asks for the self-hosted instance.
	row := &websearchdom.Settings{
		Enabled: true, Provider: websearchdom.ProviderYandex, SearXNGBaseURL: srv.URL,
	}
	results, err := e.SearchWith(context.Background(), websearchdom.ProviderSearXNG, "q", 2, row, "")
	if err != nil {
		t.Fatalf("SearchWith: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("results = %+v", results)
	}
	if path != "/search" || host == "" {
		t.Errorf("the named provider was not queried: path %q host %q", path, host)
	}
	if row.Provider != websearchdom.ProviderYandex {
		t.Error("SearchWith must not rewrite the caller's row")
	}
}

func TestEngineRefusesAnUnworkableRowBeforeDialing(t *testing.T) {
	var hits int32
	e, _ := fixtureEngine(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
	})
	cases := []struct {
		name     string
		settings *websearchdom.Settings
		apiKey   string
		provider string
	}{
		{"searxng without an address", settingsFor(websearchdom.ProviderSearXNG), "", websearchdom.ProviderSearXNG},
		{"yandex without a key", settingsFor(websearchdom.ProviderYandex), "   ", websearchdom.ProviderYandex},
		{"a provider outside the registry", settingsFor("google"), "key", "google"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, provider, err := e.Search(context.Background(), Query{Text: "q", Settings: c.settings, APIKey: c.apiKey})
			if provider != c.provider {
				t.Errorf("provider = %q, want %q", provider, c.provider)
			}
			if c.name == "a provider outside the registry" {
				if err == nil {
					t.Fatal("an unknown provider must fail, not search with the default")
				}
				return
			}
			if !errors.Is(err, websearchdom.ErrNotConfigured) {
				t.Fatalf("got %v, want ErrNotConfigured", err)
			}
		})
	}
	if got := atomic.LoadInt32(&hits); got != 0 {
		t.Errorf("round trips = %d, want an unusable row to send nothing", got)
	}
}

// TestEngineCarriesTheProvidersStatuses: the three distinctions survive the
// engine, which is what lets the service map them to three different sentences.
func TestEngineCarriesTheProvidersStatuses(t *testing.T) {
	e, srv := fixtureEngine(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("q") {
		case "refused":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"results":[]}`))
		case "empty":
			_, _ = w.Write([]byte(`{"results":[]}`))
		default:
			_, _ = w.Write([]byte(searXNGOneResult))
		}
	})
	row := &websearchdom.Settings{Provider: websearchdom.ProviderSearXNG, SearXNGBaseURL: srv.URL}
	ctx := context.Background()

	if _, _, err := e.Search(ctx, Query{Text: "refused", Settings: row}); !errors.Is(err, websearchdom.ErrBlocked) {
		t.Errorf("refused: got %v, want ErrBlocked", err)
	}
	if _, _, err := e.Search(ctx, Query{Text: "empty", Settings: row}); !errors.Is(err, websearchdom.ErrEmpty) {
		t.Errorf("empty: got %v, want ErrEmpty", err)
	}
	if results, _, err := e.Search(ctx, Query{Text: "answered", Settings: row}); err != nil || len(results) != 1 {
		t.Errorf("answered: got %d results, %v", len(results), err)
	}
}

func TestNewEngineReportsBadOperatorSettings(t *testing.T) {
	if _, err := NewEngine(Options{ProxyURL: "socks5://proxy.corp:1080"}); err == nil {
		t.Error("a proxy this client cannot dial must stop startup")
	}
	if _, err := NewEngine(Options{PrivateHosts: []string{"http://searxng.corp"}}); err == nil {
		t.Error("a URL in the allowlist must stop startup, not be ignored")
	}
	e, err := NewEngine(Options{UserAgent: "Stand/1.0"})
	if err != nil {
		t.Fatalf("a valid configuration must build: %v", err)
	}
	if e.tr.userAgent != "Stand/1.0" {
		t.Errorf("userAgent = %q, want the operator's", e.tr.userAgent)
	}
}
