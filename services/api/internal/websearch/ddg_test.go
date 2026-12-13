package websearch

// DuckDuckGo's markup rules, exercised against a fixture instead of the engine.
//
// The provider has no contract to lean on, so what it recognises is the test's
// subject: a page of results, a page of nothing, and the anomaly page that looks
// like both. Telling those three apart is the difference between an agent that
// rephrases, an agent that waits, and an agent that tells the human the topic
// does not exist.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	websearchdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/websearch"
)

// ddgResults is one page of the html.duckduckgo.com surface, shortened to what
// the parser reads: a title anchor that opens a result and a snippet anchor that
// fills it. The second block has no snippet, which is what a video card looks
// like, and the third is a duplicate of the first page.
const ddgResults = `<!doctype html><html><body>
<div class="result">
  <a rel="nofollow" class="result__a" href="https://example.com/openstax">OpenStax &mdash; Books</a>
  <a class="result__snippet" href="https://example.com/openstax">Free textbooks, peer reviewed.</a>
</div>
<div class="result">
  <a class="result__a" href="https://example.org/video">A card with no snippet</a>
</div>
<div class="result">
  <a class="result__a" href="https://example.com/openstax/">OpenStax again</a>
  <a class="result__snippet" href="https://example.com/openstax/">Same page</a>
</div>
</body></html>`

// ddgAnomaly is the page DuckDuckGo serves to an address it suspects of scraping:
// HTTP 200, no results, a challenge in the body.
const ddgAnomaly = `<!doctype html><html><body><h1>anomaly_modal</h1>
<p>If this error persists, please let us know at feedback@duckduckgo.com</p>
</body></html>`

// newDDGFixture answers one canned response and hands back the provider plus the
// request it received.
func newDDGFixture(t *testing.T, status int, body string) (*duckDuckGo, func() *http.Request) {
	t.Helper()
	var seen http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = *r.Clone(r.Context())
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return &duckDuckGo{t: fixtureTransport(t, srv), endpoint: srv.URL + "/html/"}, func() *http.Request {
		return &seen
	}
}

func TestDDGSearchParsesResultsInOneRoundTrip(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path != "/html/" {
			t.Errorf("path = %q, want the html endpoint", r.URL.Path)
		}
		if got := r.Header.Get("User-Agent"); got != defaultUserAgent {
			t.Errorf("User-Agent = %q, want the deployment's own", got)
		}
		if got := r.URL.Query().Get("q"); got != "openstax physics" {
			t.Errorf("q = %q", got)
		}
		if got := r.URL.Query().Get("kl"); got != "ru-ru" {
			t.Errorf("kl = %q, want the region form of the configured locale", got)
		}
		_, _ = w.Write([]byte(ddgResults))
	}))
	defer srv.Close()

	d := &duckDuckGo{t: fixtureTransport(t, srv), endpoint: srv.URL + "/html/"}
	results, err := d.Search(context.Background(), "openstax physics", 5, &websearchdom.Settings{
		Provider: websearchdom.ProviderDDG, DDGLocale: "ru",
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if hits != 1 {
		t.Errorf("engine round trips = %d, want 1", hits)
	}
	if len(results) != 2 {
		t.Fatalf("got %d results, want the 2 distinct pages: %+v", len(results), results)
	}
	if results[0].Title != "OpenStax — Books" {
		t.Errorf("title = %q, want entities decoded", results[0].Title)
	}
	if results[0].Snippet != "Free textbooks, peer reviewed." {
		t.Errorf("snippet = %q", results[0].Snippet)
	}
	if results[1].Snippet != "" {
		t.Errorf("a card without a snippet must stay a citable result: %+v", results[1])
	}
}

// TestDDGUnwrapsTheRedirectLink is the citation rule: a result whose href is
// DuckDuckGo's own /l/?uddg=… wrapper must be reported as the page behind it, or
// every citation in the conversation points at the engine instead.
func TestDDGUnwrapsTheRedirectLink(t *testing.T) {
	d, _ := newDDGFixture(t, http.StatusOK,
		`<a class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.org%2Fpage&rut=deadbeef">Target</a>`)
	results, err := d.Search(context.Background(), "x", 0, nil)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 1 || results[0].URL != "https://example.org/page" {
		t.Fatalf("got %+v, want the wrapped target as the citation", results)
	}
	if results[0].Title != "Target" {
		t.Errorf("title = %q", results[0].Title)
	}
}

// TestDDGKeepsTheEngineOrderAndRefusesJunkLinks: an ad slot pointing at
// javascript: is not a source, and the caller still gets the pages it asked for.
func TestDDGKeepsTheEngineOrderAndRefusesJunkLinks(t *testing.T) {
	page := `<a class="result__a" href="javascript:void(0)">Ad</a>
		<a class="result__a" href="/l/?no=uddg">Duckduckgo internal</a>
		<a class="result__a" href="https://example.com/one">One</a>
		<a class="result__a" href="https://example.com/two">Two</a>`
	d, _ := newDDGFixture(t, http.StatusOK, page)
	results, err := d.Search(context.Background(), "q", websearchdom.MaxResults, nil)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 2 || results[0].URL != "https://example.com/one" || results[1].URL != "https://example.com/two" {
		t.Fatalf("got %+v, want only the two real pages, in order", results)
	}
}

func TestDDGStatuses(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		check  func(error) bool
		hint   string
	}{
		{
			name:   "an empty answer is not a refusal",
			status: http.StatusOK,
			body:   `<!doctype html><html><body><div>No results.</div></body></html>`,
			check:  func(err error) bool { return errors.Is(err, websearchdom.ErrEmpty) },
			hint:   "ErrEmpty, so the model rephrases",
		},
		{
			name:   "a 200 anomaly page is a refusal",
			status: http.StatusOK,
			body:   ddgAnomaly,
			check:  func(err error) bool { return errors.Is(err, websearchdom.ErrBlocked) },
			hint:   "ErrBlocked, so nobody reads it as an empty web",
		},
		{
			name:   "a 403 with the challenge is a refusal",
			status: http.StatusForbidden,
			body:   `<html><body>Please confirm you are not a robot</body></html>`,
			check:  func(err error) bool { return errors.Is(err, websearchdom.ErrBlocked) },
			hint:   "ErrBlocked",
		},
		{
			name:   "a 429 is a refusal",
			status: http.StatusTooManyRequests,
			body:   `<html><body>Too Many Requests</body></html>`,
			check:  func(err error) bool { return errors.Is(err, websearchdom.ErrBlocked) },
			hint:   "ErrBlocked",
		},
		{
			name:   "a 500 is the engine's problem, not a refusal of us",
			status: http.StatusInternalServerError,
			body:   `<html><body>oops</body></html>`,
			check: func(err error) bool {
				return err != nil && !IsBlocked(err) && !errors.Is(err, websearchdom.ErrEmpty) && !errors.Is(err, websearchdom.ErrBlocked)
			},
			hint: "a provider-side failure",
		},
		{
			name:   "results are a success",
			status: http.StatusOK,
			body:   ddgResults,
			check:  func(err error) bool { return err == nil },
			hint:   "no error",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, _ := newDDGFixture(t, c.status, c.body)
			_, err := d.Search(context.Background(), "q", 5, nil)
			if !c.check(err) {
				t.Fatalf("got %v, want %s", err, c.hint)
			}
		})
	}
}

// TestParseDDGHTMLKeepsASnippetWithItsOwnBlock: the third block of the fixture is
// a duplicate of the first and is dropped, and its snippet must be dropped with it
// rather than landing on the video card that precedes it. A borrowed snippet puts
// one page's words under another page's citation.
func TestParseDDGHTMLKeepsASnippetWithItsOwnBlock(t *testing.T) {
	got := parseDDGHTML(ddgResults)
	if len(got) != 2 {
		t.Fatalf("parseDDGHTML = %+v, want the two distinct pages", got)
	}
	if got[0].Snippet != "Free textbooks, peer reviewed." {
		t.Errorf("first snippet = %q", got[0].Snippet)
	}
	if got[1].URL != "https://example.org/video" || got[1].Snippet != "" {
		t.Errorf("the dropped duplicate handed its snippet to a card: %+v", got[1])
	}

	// A snippet belongs to the title above it, not to the first empty one.
	adjacent := parseDDGHTML(`<a class="result__a" href="https://example.com/a">A</a>
		<a class="result__a" href="https://example.com/b">B</a>
		<a class="result__snippet" href="https://example.com/b">For B</a>`)
	if len(adjacent) != 2 || adjacent[0].Snippet != "" || adjacent[1].Snippet != "For B" {
		t.Errorf("snippet attribution = %+v", adjacent)
	}

	// A snippet with no preceding title at all has nothing to attach to.
	if stray := parseDDGHTML(`<a class="result__snippet" href="https://example.com/x">orphan</a>`); len(stray) != 0 {
		t.Errorf("stray snippet produced %+v, want nothing", stray)
	}
}

func TestDDGLocaleIsARegion(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", "ru-ru"}, // a nil locale is the install default.
		{"  ", "ru-ru"},
		{"ru", "ru-ru"},
		{"RU", "ru-ru"},
		{"en", "us-en"},
		{"tr", "tr-tr"},
		{"us-en", "us-en"},
		{"pt-br", "pt-br"},
		{"de-AT", "de-AT"},
	}
	for _, c := range cases {
		row := &websearchdom.Settings{DDGLocale: c.in}
		if got := ddgLocale(row); got != c.want {
			t.Errorf("ddgLocale(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	if got := ddgLocale(nil); got != "ru-ru" {
		t.Errorf("ddgLocale(nil) = %q, want the default", got)
	}
}

// TestDDGRespectsTheResultCap: the engine lists ten blocks, the caller asked for
// three, and the answer is three, in the engine's order.
func TestDDGRespectsTheResultCap(t *testing.T) {
	var blocks strings.Builder
	for i := 0; i < 10; i++ {
		blocks.WriteString(`<a class="result__a" href="https://example.com/p`)
		blocks.WriteByte('0' + byte(i))
		blocks.WriteString(`">Page</a>`)
	}
	d, _ := newDDGFixture(t, http.StatusOK, blocks.String())
	results, err := d.Search(context.Background(), "q", 3, nil)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 3 || results[0].URL != "https://example.com/p0" || results[2].URL != "https://example.com/p2" {
		t.Fatalf("got %d results %+v, want the first three in order", len(results), results)
	}
}
