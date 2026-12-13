package websearch

// DuckDuckGo's HTML endpoint: no key, no account, no contract. It is the
// install default because a deployment should be able to search the moment it
// starts, and it is the fallback the opt-in switch names because it is the only
// provider that can be reached without an administrator having done anything.
//
// The cost of no contract is that the answer is a web page. What a refusal
// looks like has to be recognised from markup: DuckDuckGo answers a rate-limited
// or flagged address with an HTTP 200 anomaly page instead of results, and
// treating that as "the web has nothing about this" would teach every agent on
// the stand that the topic does not exist.

import (
	"context"
	"net/url"
	"regexp"
	"strings"

	websearchdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/websearch"
)

const (
	// ddgEndpoint is the un-JavaScript search surface. The lite endpoint is
	// smaller but drops snippets, which are most of what a tool result needs.
	ddgEndpoint = "https://html.duckduckgo.com/html/"
	// ddgDefaultLocale is a region code, not a language: DuckDuckGo's kl takes
	// "ru-ru", and a bare "ru" is silently ignored.
	ddgDefaultLocale = "ru-ru"
)

// ddgLinkRE matches the two anchors one result block carries: result__a is the
// title and link, result__snippet is the text under it. Matching both in one
// pattern keeps their document order, which is how they are paired below.
var ddgLinkRE = regexp.MustCompile(`(?is)<a[^>]*class="[^"]*result__(a|snippet)[^"]*"[^>]*href="([^"]*)"[^>]*>(.*?)</a>`)

// ddgRefusalMarkers identify the page DuckDuckGo serves instead of results when
// it decides this address is asking too much.
var ddgRefusalMarkers = []string{
	"anomaly", "challenge", "If this error persists", "not a robot", "feedback@duckduckgo.com",
}

type duckDuckGo struct {
	t *transport
	// endpoint is the HTML search surface to query. buildSearcher passes the
	// production constant; a fixture passes its own address, which is the only
	// way the markup rules below can be tested without the internet. It is not
	// an operator or agent setting — nothing outside this package sets it.
	endpoint string
}

func (d *duckDuckGo) Search(ctx context.Context, query string, limit int, settings *websearchdom.Settings) ([]websearchdom.Result, error) {
	q := url.Values{}
	q.Set("q", query)
	q.Set("kl", ddgLocale(settings))

	resp, err := d.t.get(ctx, d.endpoint+"?"+q.Encode(), map[string]string{"Referer": d.endpoint})
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	body, readErr := readBody(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		// A 403 with the anomaly marker in the body is the same refusal as a
		// 200 with it, and both have to read as blocked rather than empty.
		if containsAnyFold(string(body), ddgRefusalMarkers) {
			return nil, websearchdom.ErrBlocked
		}
		return nil, classifyStatus(resp)
	}
	if readErr != nil {
		return nil, readErr
	}

	results := parseDDGHTML(string(body))
	if len(results) == 0 {
		if containsFold(string(body), "anomaly") || containsFold(string(body), "challenge") {
			return nil, websearchdom.ErrBlocked
		}
		return nil, websearchdom.ErrEmpty
	}
	return finishResults(results, limit), nil
}

// parseDDGHTML walks the result anchors in document order. An engine block is
// "<a class=result__a>Title</a> … <a class=result__snippet>text</a>", so every
// title opens a result and the snippet that follows fills it. A block with no
// snippet — a video or news card — stays a result with only a title, which is
// still citable.
//
// A snippet belongs to the title that precedes it and to no other: an ad slot or
// a duplicate page that was dropped must not hand its text to the previous
// result, which is what a "fill the last empty snippet" rule would do.
func parseDDGHTML(page string) []websearchdom.Result {
	var (
		out     []websearchdom.Result
		seen    = map[string]struct{}{}
		pending = -1 // index in out of the result awaiting its snippet.
	)
	for _, m := range ddgLinkRE.FindAllStringSubmatch(page, -1) {
		kind, href, inner := m[1], m[2], m[3]
		target := resultURL(href)
		switch strings.ToLower(kind) {
		case "a":
			pending = -1
			if !keepURL(target) {
				continue
			}
			key := strings.TrimSuffix(strings.ToLower(target), "/")
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, websearchdom.Result{Title: cleanHTML(inner), URL: target})
			pending = len(out) - 1
		case "snippet":
			if pending < 0 {
				continue
			}
			out[pending].Snippet = cleanHTML(inner)
			pending = -1
		}
	}
	return out
}

// ddgLocale is the region parameter, defaulted and repaired: "ru" arrives from
// a form that reuses the language list, and DuckDuckGo wants "ru-ru".
func ddgLocale(settings *websearchdom.Settings) string {
	locale := ddgDefaultLocale
	if settings != nil && strings.TrimSpace(settings.DDGLocale) != "" {
		locale = strings.TrimSpace(settings.DDGLocale)
	}
	if !strings.Contains(locale, "-") {
		lower := strings.ToLower(locale)
		if lower == "en" {
			return "us-en"
		}
		return lower + "-" + lower
	}
	return locale
}

func containsFold(haystack, needle string) bool {
	return strings.Contains(strings.ToLower(haystack), strings.ToLower(needle))
}

func containsAnyFold(haystack string, needles []string) bool {
	lowered := strings.ToLower(haystack)
	for _, n := range needles {
		if strings.Contains(lowered, strings.ToLower(n)) {
			return true
		}
	}
	return false
}
