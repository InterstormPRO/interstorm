package websearch

// SearXNG's JSON contract, against a fixture instance.
//
// This is the provider that makes the tools work where DuckDuckGo cannot be
// reached, so its tests are mostly about the two ways an instance answers
// wrongly: the JSON format switched off, and a page served under a 200. Both have
// to read as "refused", because an agent told "no results" stops looking and the
// instance was never broken — the deployment's relationship with it was.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	websearchdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/websearch"
)

// searXNGFixture runs a stand-in instance. handler sees the request the provider
// made; the returned provider points at it.
func searXNGFixture(t *testing.T, handler http.HandlerFunc) *searXNG {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return &searXNG{t: fixtureTransport(t, srv), baseURL: srv.URL}
}

func jsonAnswer(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}
}

func TestSearXNGSearchParsesItsJSONAndAsksForTheWebIndex(t *testing.T) {
	var got *http.Request
	s := searXNGFixture(t, func(w http.ResponseWriter, r *http.Request) {
		got = r.Clone(r.Context())
		jsonAnswer(`{"results":[
			{"title":"Первая","url":"https://example.com/1","content":"Кратко"},
			{"title":"Вторая","url":"https://example.com/2","content":""},
			{"title":"Без адреса","url":"","content":"нельзя процитировать"}
		]}`)(w, r)
	})
	results, err := s.Search(context.Background(), "открытые учебники", 2, &websearchdom.Settings{
		Provider: websearchdom.ProviderSearXNG, SearXNGLanguages: "ru,en",
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if got == nil {
		t.Fatal("the instance never saw a request")
	}
	if got.URL.Path != "/search" {
		t.Errorf("path = %q, want /search", got.URL.Path)
	}
	q := got.URL.Query()
	if q.Get("format") != "json" {
		t.Errorf("format = %q, want json: without it the instance answers with markup", q.Get("format"))
	}
	if q.Get("categories") != "general" {
		t.Errorf("categories = %q, want general: otherwise images and torrents join a citation list", q.Get("categories"))
	}
	if q.Get("languages") != "ru,en" {
		t.Errorf("languages = %q", q.Get("languages"))
	}
	if q.Get("q") != "открытые учебники" {
		t.Errorf("q = %q", q.Get("q"))
	}
	if len(results) != 2 {
		t.Fatalf("got %d results, want the 2 that have an address: %+v", len(results), results)
	}
	if results[0].Title != "Первая" || results[0].URL != "https://example.com/1" || results[0].Snippet != "Кратко" {
		t.Errorf("first result = %+v", results[0])
	}
	if results[1].Snippet != "" {
		t.Errorf("second result = %+v", results[1])
	}
}

// TestSearXNGOmitsTheLanguageFilterForAll: some builds refuse an unknown value
// outright, so "all" is expressed by sending nothing.
func TestSearXNGOmitsTheLanguageFilterForAll(t *testing.T) {
	for _, in := range []string{"all", "ALL", "", "   "} {
		var raw string
		s := searXNGFixture(t, func(w http.ResponseWriter, r *http.Request) {
			raw = r.URL.RawQuery
			jsonAnswer(`{"results":[{"title":"a","url":"https://example.com/a"}]}`)(w, r)
		})
		if _, err := s.Search(context.Background(), "x", 1, &websearchdom.Settings{SearXNGLanguages: in}); err != nil {
			t.Fatalf("languages %q: %v", in, err)
		}
		if strings.Contains(raw, "languages=") {
			t.Errorf("languages %q: sent %q, want the parameter left out", in, raw)
		}
	}
}

func TestSearXNGStatuses(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		check  func(error) bool
		hint   string
	}{
		{
			name:   "a 403 means the JSON format is off",
			status: http.StatusForbidden,
			body:   `<html>Access denied</html>`,
			check:  func(err error) bool { return errors.Is(err, websearchdom.ErrBlocked) },
			hint:   "ErrBlocked",
		},
		{
			name:   "a 200 that is not JSON is not an empty web",
			status: http.StatusOK,
			body:   `<!doctype html><html><body><div class="results">markup</div></body></html>`,
			check:  func(err error) bool { return errors.Is(err, websearchdom.ErrBlocked) },
			hint:   "ErrBlocked: an instance answering HTML has no JSON enabled",
		},
		{
			name:   "an empty results array is a real answer",
			status: http.StatusOK,
			body:   `{"results":[]}`,
			check:  func(err error) bool { return errors.Is(err, websearchdom.ErrEmpty) },
			hint:   "ErrEmpty",
		},
		{
			name:   "results whose links are all unusable are an empty answer",
			status: http.StatusOK,
			body:   `{"results":[{"title":"no url","url":""}]}`,
			check:  func(err error) bool { return errors.Is(err, websearchdom.ErrEmpty) },
			hint:   "ErrEmpty",
		},
		{
			name:   "JSON of the wrong shape is the instance's problem",
			status: http.StatusOK,
			body:   `{"results":"not a list"}`,
			check: func(err error) bool {
				return err != nil && !errors.Is(err, websearchdom.ErrEmpty) && !IsBlocked(err)
			},
			hint: "a provider-side failure naming the payload",
		},
		{
			name:   "a 502 is the instance being down, not refusing us",
			status: http.StatusBadGateway,
			body:   `bad gateway`,
			check: func(err error) bool {
				return err != nil && !IsBlocked(err) && !errors.Is(err, websearchdom.ErrEmpty)
			},
			hint: "a provider-side failure",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := searXNGFixture(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			})
			_, err := s.Search(context.Background(), "q", 5, nil)
			if !c.check(err) {
				t.Fatalf("got %v, want %s", err, c.hint)
			}
		})
	}
}

func TestSearXNGTrimsTheBaseURLSlash(t *testing.T) {
	// buildSearcher trims the trailing slash so the request lands on /search and
	// not //search, which some reverse proxies answer with a redirect.
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		jsonAnswer(`{"results":[{"title":"a","url":"https://example.com/a"}]}`)(w, r)
	}))
	defer srv.Close()

	tr := fixtureTransport(t, srv)
	searcher, err := buildSearcher(tr, &websearchdom.Settings{
		Provider: websearchdom.ProviderSearXNG, SearXNGBaseURL: srv.URL + "/",
	}, "")
	if err != nil {
		t.Fatalf("buildSearcher: %v", err)
	}
	if _, err := searcher.Search(context.Background(), "q", 1, settingsFor(websearchdom.ProviderSearXNG)); err != nil {
		t.Fatalf("Search: %v", err)
	}
	if path != "/search" {
		t.Errorf("path = %q, want /search", path)
	}
}
