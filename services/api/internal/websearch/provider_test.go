package websearch

// Tests for the shared provider helpers: how an engine's raw hit becomes a
// citable result, and which row shape maps to which provider. The provider files
// have their own tests; the guarded transport has transport_test.go.

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	websearchdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/websearch"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/netguard"
)

// fixtureTransport points a transport at a local httptest server.
//
// Production dials through netguard, which refuses loopback on purpose — and a
// fixture is loopback by definition. The guard's own behaviour is exercised
// against the real client in transport_test.go, so the provider tests take the
// client the fixture server hands out and exercise only the parsing and the
// status decisions.
func fixtureTransport(t *testing.T, srv *httptest.Server) *transport {
	t.Helper()
	return &transport{client: srv.Client(), allowed: nil, userAgent: defaultUserAgent}
}

// settingsFor is a resolved row with just the provider, enabled, as the service
// hands one to the engine.
func settingsFor(provider string) *websearchdom.Settings {
	return &websearchdom.Settings{Enabled: true, Provider: provider}
}

func TestResultURL(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"plain", "https://example.com/a", "https://example.com/a"},
		{"surrounding space", "  https://example.com/a ", "https://example.com/a"},
		{"entity encoded", "https://example.com/a?x=1&amp;y=2", "https://example.com/a?x=1&y=2"},
		{"duckduckgo redirect", "https://duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.org%2Fpage&rut=ab", "https://example.org/page"},
		{"protocol relative redirect", "//duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.org%2Fx", "https://example.org/x"},
		{"protocol relative link", "//example.org/doc", "https://example.org/doc"},
		{"path only is dropped", "/search?q=x", ""},
		{"empty", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := resultURL(c.in); got != c.want {
				t.Errorf("resultURL(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestKeepURL(t *testing.T) {
	for _, raw := range []string{"https://example.com", "http://example.com/a"} {
		if !keepURL(raw) {
			t.Errorf("keepURL(%q) = false, want true", raw)
		}
	}
	for _, raw := range []string{"", "javascript:alert(1)", "data:text/html,x", "file:///etc/passwd", "/just/a/path", "example.com/no/scheme"} {
		if keepURL(raw) {
			t.Errorf("keepURL(%q) = true, want false", raw)
		}
	}
}

// TestFinishResults is the budget contract every provider shares: the engine's
// order survives, junk links are dropped before the cap is applied, a duplicate
// of the same page is not a second citation, and a snippet never arrives longer
// than the model is allowed to read.
func TestFinishResults(t *testing.T) {
	long := strings.Repeat("дол", 300) // 900 runes of Cyrillic.
	in := []websearchdom.Result{
		{Title: "Ad", URL: "javascript:alert(1)"},
		{Title: "", URL: "https://example.com/a", Snippet: long},
		{Title: "A again", URL: "https://example.com/a/"}, // same page, trailing slash.
		{Title: "B", URL: "https://example.com/b", Snippet: "short"},
		{Title: "C", URL: "https://example.com/c"},
	}
	got := finishResults(in, 2)
	if len(got) != 2 {
		t.Fatalf("got %d results, want the requested 2: %+v", len(got), got)
	}
	if got[0].URL != "https://example.com/a" || got[1].URL != "https://example.com/b" {
		t.Errorf("unexpected order or duplicates: %s, %s", got[0].URL, got[1].URL)
	}
	if got[0].Title != "https://example.com/a" {
		t.Errorf("an empty title should fall back to the address, got %q", got[0].Title)
	}
	runes := []rune(got[0].Snippet)
	if len(runes) != websearchdom.MaxSnippetRunes+1 || runes[len(runes)-1] != '…' {
		t.Errorf("snippet was not clipped to %d runes plus the ellipsis: %d runes", websearchdom.MaxSnippetRunes, len(runes))
	}
	if runes[len(runes)-2] != 'л' {
		t.Errorf("clipping must land on a rune boundary, got %q at the cut", string(runes[len(runes)-3:len(runes)-1]))
	}
	// The cap is applied after the filter, so asking for more than exists is fine.
	if all := finishResults(in, websearchdom.MaxResults); len(all) != 3 {
		t.Errorf("got %d results for a wide cap, want the 3 pages that exist", len(all))
	}
}

func TestLimitResultCount(t *testing.T) {
	cases := map[int]int{
		-5:                             websearchdom.DefaultResults,
		0:                              websearchdom.DefaultResults,
		3:                              3,
		websearchdom.MaxResults:        websearchdom.MaxResults,
		websearchdom.MaxResults + 1000: websearchdom.MaxResults,
	}
	for in, want := range cases {
		if got := limitResultCount(in); got != want {
			t.Errorf("limitResultCount(%d) = %d, want %d", in, got, want)
		}
	}
}

func TestClipRunes(t *testing.T) {
	if got, cut := clipRunes("abc", 5); got != "abc" || cut {
		t.Errorf("clipRunes(abc, 5) = %q, %v", got, cut)
	}
	// A Cyrillic page clipped at a rune boundary stays readable, which a byte cut
	// would not guarantee.
	got, cut := clipRunes("привет мир", 6)
	if !cut || got != "привет…" {
		t.Errorf("clipRunes = %q, %v; want привет…, true", got, cut)
	}
}

func TestCleanHTML(t *testing.T) {
	got := cleanHTML("  <mark>Ключ</mark>&nbsp;слов&nbsp;<br>ище ")
	if !strings.Contains(got, "Ключ") || strings.Contains(got, "<") || strings.Contains(got, "mark") {
		t.Errorf("cleanHTML left markup in: %q", got)
	}
	if cleanHTML("a\x00b") != "ab" {
		t.Error("a NUL byte must not survive into a tool result")
	}
}

// TestClassifyStatus pins the distinction the whole feature is built on: refused
// is not down, and down is not empty.
func TestClassifyStatus(t *testing.T) {
	blocked := []int{http.StatusTooManyRequests, http.StatusForbidden, http.StatusUnauthorized}
	for _, code := range blocked {
		resp := &http.Response{StatusCode: code, Status: http.StatusText(code)}
		err := classifyStatus(resp)
		if !errors.Is(err, websearchdom.ErrBlocked) {
			t.Errorf("status %d: got %v, want ErrBlocked", code, err)
		}
		if !IsBlocked(err) {
			t.Errorf("status %d: IsBlocked(%v) = false, so the opt-in fallback would not fire", code, err)
		}
	}
	for _, code := range []int{http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable} {
		resp := &http.Response{StatusCode: code, Status: http.StatusText(code)}
		err := classifyStatus(resp)
		if err == nil || errors.Is(err, websearchdom.ErrBlocked) || errors.Is(err, websearchdom.ErrEmpty) {
			t.Errorf("status %d: got %v, want a provider-side failure", code, err)
		}
		if IsBlocked(err) {
			t.Errorf("status %d: an engine outage must not read as a refusal of us", code)
		}
	}
}

// TestIsBlockedCoversTheGuardsOwnRefusal: a dial netguard stopped is the same
// status for the caller as an engine that answered 403, and it is the one case
// the opt-in fallback is allowed to route around.
func TestIsBlockedCoversTheGuardsOwnRefusal(t *testing.T) {
	// This is the error shape netguard produces when it stops a dial, reproduced
	// rather than dialed so the test does not depend on the sandbox's network.
	guarded := fmt.Errorf("%w: %q resolves to private/internal IP address: 169.254.169.254", netguard.ErrBlocked, "metadata")
	if !IsBlocked(guarded) {
		t.Errorf("IsBlocked(%v) = false, want true", guarded)
	}
	if IsBlocked(websearchdom.ErrEmpty) || IsBlocked(nil) {
		t.Error("an empty answer and a nil error are not refusals")
	}
}

func TestProviderOf(t *testing.T) {
	if got := ProviderOf(nil); got != websearchdom.ProviderDDG {
		t.Errorf("a missing row must read as the install default, got %q", got)
	}
	if got := ProviderOf(&websearchdom.Settings{}); got != websearchdom.ProviderDDG {
		t.Errorf("an empty provider column must read as the install default, got %q", got)
	}
	if got := ProviderOf(settingsFor(" searxng ")); got != websearchdom.ProviderSearXNG {
		t.Errorf("ProviderOf(%q) = %q, want the trimmed name", " searxng ", got)
	}
	row := settingsFor(websearchdom.ProviderYandex)
	if probe := row.WithProvider(websearchdom.ProviderDDG); probe.Provider != websearchdom.ProviderDDG || row.Provider != websearchdom.ProviderYandex {
		t.Error("WithProvider must rename the copy and leave the row alone")
	}
}

// TestBuildSearcher is the settings-row-to-provider mapping the resolver depends
// on, including the two ways a row can be unusable and the leniency a typed-in
// host without a scheme gets.
func TestBuildSearcher(t *testing.T) {
	tr := &transport{client: http.DefaultClient, userAgent: defaultUserAgent}

	if s, err := buildSearcher(tr, nil, ""); err != nil || s == nil {
		t.Fatalf("a nil row must build the default provider, got %v, %v", s, err)
	}
	ddg, err := buildSearcher(tr, settingsFor(websearchdom.ProviderDDG), "")
	if err != nil {
		t.Fatalf("ddg: %v", err)
	}
	if got := ddg.(*duckDuckGo).endpoint; got != ddgEndpoint {
		t.Errorf("ddg endpoint = %q, want the production constant", got)
	}

	// SearXNG needs an address, and nothing else: it is the keyless option.
	if _, err := buildSearcher(tr, settingsFor(websearchdom.ProviderSearXNG), ""); !errors.Is(err, websearchdom.ErrNotConfigured) {
		t.Errorf("searxng without a base URL: got %v, want ErrNotConfigured", err)
	}
	if _, err := buildSearcher(tr, settingsFor(websearchdom.ProviderSearXNG), "some-key"); !errors.Is(err, websearchdom.ErrNotConfigured) {
		t.Errorf("a key must not substitute for the instance address: got %v", err)
	}
	naked, err := buildSearcher(tr, &websearchdom.Settings{Provider: websearchdom.ProviderSearXNG, SearXNGBaseURL: "  searxng.corp:8080/ "}, "")
	if err != nil {
		t.Fatalf("a host typed without a scheme should still work: %v", err)
	}
	if got := naked.(*searXNG).baseURL; got != "http://searxng.corp:8080" {
		t.Errorf("baseURL = %q, want the scheme filled in and the slashes trimmed", got)
	}
	for _, bad := range []string{"ftp://searxng.corp", "searxng.corp/path?q=1//", "/not/a/url", "http://searxng.corp/#copy"} {
		if _, err := buildSearcher(tr, &websearchdom.Settings{Provider: websearchdom.ProviderSearXNG, SearXNGBaseURL: bad}, ""); err == nil {
			t.Errorf("base URL %q: expected a refusal", bad)
		}
	}
	// An instance mounted under a path is an ordinary deployment, and a pasted
	// results URL is not: the provider appends its own /search?q=… to this value.
	prefixed, err := buildSearcher(tr, &websearchdom.Settings{Provider: websearchdom.ProviderSearXNG, SearXNGBaseURL: "https://corp.example/searx"}, "")
	if err != nil {
		t.Fatalf("a path-prefixed instance must build: %v", err)
	}
	if got := prefixed.(*searXNG).baseURL; got != "https://corp.example/searx" {
		t.Errorf("baseURL = %q, want the mount point preserved", got)
	}
	// An internal address is not refused here: netguard judges at dial time, which
	// is what makes a SearXNG inside the perimeter possible at all.
	if _, err := buildSearcher(tr, &websearchdom.Settings{Provider: websearchdom.ProviderSearXNG, SearXNGBaseURL: "http://10.0.0.9:8080"}, ""); err != nil {
		t.Errorf("a private engine address must survive the shape check: %v", err)
	}

	if _, err := buildSearcher(tr, settingsFor(websearchdom.ProviderYandex), "  "); !errors.Is(err, websearchdom.ErrNotConfigured) {
		t.Errorf("yandex without a key: got %v, want ErrNotConfigured", err)
	}
	ya, err := buildSearcher(tr, &websearchdom.Settings{Provider: websearchdom.ProviderYandex, YandexFolderID: " folder "}, " key ")
	if err != nil {
		t.Fatalf("yandex: %v", err)
	}
	if got := ya.(*yandexSearch); got.apiKey != "key" || got.folderID != "folder" || got.endpoint != yandexEndpoint {
		t.Errorf("yandex built from untrimmed fields: %+v", got)
	}

	if _, err := buildSearcher(tr, settingsFor("google"), ""); err == nil {
		t.Error("a provider outside the registry must be refused, not silently defaulted")
	}
}

func TestHTTPScheme(t *testing.T) {
	if got := httpScheme("searxng.corp:8080"); got != "http://searxng.corp:8080" {
		t.Errorf("httpScheme = %q", got)
	}
	for _, raw := range []string{"http://a", "https://a"} {
		if got := httpScheme(raw); got != raw {
			t.Errorf("httpScheme(%q) = %q, want it unchanged", raw, got)
		}
	}
}
