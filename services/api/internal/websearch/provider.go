package websearch

// Providers: one interface, three implementations, one shape of answer.
//
// A provider returns its hits or one of the domain's sentinels. Deciding which
// of "answered nothing", "refused us" and "is not configured" happened is the
// whole difficulty of a keyless scraper, so the classification lives here,
// once, instead of in each caller.

import (
	"context"
	"errors"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	websearchdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/websearch"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/netguard"
)

// Searcher asks one engine for results. settings is passed per call because a
// provider's knobs (locale, index) live on the same row the choice does.
type Searcher interface {
	Search(ctx context.Context, query string, limit int, settings *websearchdom.Settings) ([]websearchdom.Result, error)
}

// buildSearcher maps a resolved row onto a provider. settings may be nil, which
// reads as "the install default": DuckDuckGo, no key.
func buildSearcher(tr *transport, settings *websearchdom.Settings, apiKey string) (Searcher, error) {
	switch ProviderOf(settings) {
	case websearchdom.ProviderDDG:
		return &duckDuckGo{t: tr, endpoint: ddgEndpoint}, nil
	case websearchdom.ProviderSearXNG:
		base := strings.TrimRight(strings.TrimSpace(settings.SearXNGBaseURL), "/")
		if base == "" {
			return nil, websearchdom.ErrNotConfigured
		}
		// An operator who typed "searxng.corp:8080" meant a URL; guessing the
		// scheme here is kinder than refusing the row.
		base = httpScheme(base)
		if err := validateEngineURL(base); err != nil {
			return nil, err
		}
		return &searXNG{t: tr, baseURL: base}, nil
	case websearchdom.ProviderYandex:
		if strings.TrimSpace(apiKey) == "" {
			return nil, websearchdom.ErrNotConfigured
		}
		return &yandexSearch{t: tr, apiKey: strings.TrimSpace(apiKey), folderID: strings.TrimSpace(settings.YandexFolderID), endpoint: yandexEndpoint}, nil
	default:
		return nil, errors.New("websearch: unknown provider " + settings.Provider)
	}
}

// validateEngineURL is the shape check a base URL has to pass before it is
// dialed. Scheme and host only: the point of a self-hosted SearXNG is that it
// may well live on a private address, and the address rule is applied at dial
// time by netguard, not here.
//
// A query or a fragment is refused, because the provider appends its own
// /search?q=… to this value: a pasted results URL would reach the instance as
// nonsense and come back as "the instance is answering something that is not its
// JSON", which is the worst possible thing to tell an administrator about a
// settings form they filled in wrongly.
func validateEngineURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("websearch: the engine base URL must be an absolute http(s) URL")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return errors.New("websearch: the engine base URL is the address of the instance, without a query")
	}
	return nil
}

// classifyStatus turns a non-success engine answer into the domain's
// distinction. A 401/403/429 is the engine saying "you, from this address, not
// now" — blocked, which no retry inside the same turn fixes. A 5xx is the
// engine's own problem, and saying so keeps "we were refused" apart from "the
// service is down" for the administrator reading the settings probe.
func classifyStatus(resp *http.Response) error {
	switch resp.StatusCode {
	case http.StatusTooManyRequests, http.StatusForbidden, http.StatusUnauthorized:
		return websearchdom.ErrBlocked
	default:
		return &engineDownError{detail: "the search engine answered " + resp.Status}
	}
}

// engineDownError is a provider-side failure that is neither a refusal of us
// nor an empty answer.
type engineDownError struct{ detail string }

func (e *engineDownError) Error() string { return e.detail }

// IsBlocked reports whether err means the engine or the guard refused this
// deployment, which is the failure the opt-in fallback may route around and the
// status the caller must not present as "nothing was found".
func IsBlocked(err error) bool {
	return errors.Is(err, websearchdom.ErrBlocked) || errors.Is(err, netguard.ErrBlocked)
}

var (
	tagRE   = regexp.MustCompile(`<[^>]*>`)
	spaceRE = regexp.MustCompile(`\s+`)
	nulRE   = regexp.MustCompile("\x00")
)

// cleanHTML turns a fragment of search-result markup into the plain text a model
// should read: tags dropped, entities decoded, whitespace collapsed.
func cleanHTML(fragment string) string {
	text := nulRE.ReplaceAllString(fragment, "")
	text = tagRE.ReplaceAllString(text, " ")
	text = html.UnescapeString(text)
	return strings.TrimSpace(spaceRE.ReplaceAllString(text, " "))
}

// decodeEntities is cleanHTML for a string that carries no tags, which is what
// a JSON or XML API's fields are.
func decodeEntities(raw string) string {
	text := html.UnescapeString(raw)
	return strings.TrimSpace(spaceRE.ReplaceAllString(text, " "))
}

// clipRunes cuts s to n runes, marking that it did. Rune-based because the
// engines answer in Cyrillic and a byte cut lands inside a letter.
func clipRunes(s string, n int) (string, bool) {
	count := 0
	for i := range s {
		if count == n {
			return s[:i] + "…", true
		}
		count++
	}
	return s, false
}

// limitResultCount applies the default and the cap, in one place.
func limitResultCount(top int) int {
	switch {
	case top <= 0:
		return websearchdom.DefaultResults
	case top > websearchdom.MaxResults:
		return websearchdom.MaxResults
	default:
		return top
	}
}

// resultURL repairs the two forms an engine hands back instead of a plain
// link: a protocol-relative "//host/path", and DuckDuckGo's redirect through
// its own /l/?uddg=… wrapper, whose target is the result the caller must cite.
func resultURL(raw string) string {
	raw = strings.TrimSpace(html.UnescapeString(raw))
	if raw == "" {
		return ""
	}
	if u, err := url.Parse(raw); err == nil {
		if v := u.Query().Get("uddg"); v != "" {
			return strings.TrimSpace(v)
		}
		if strings.HasPrefix(raw, "//") {
			return "https:" + raw
		}
		// A path-only href is a redirect on the engine's own host.
		if u.Host == "" && strings.HasPrefix(raw, "/") {
			return ""
		}
	}
	return raw
}

// keepURL reports whether a resolved result is something a caller may be given.
// Only absolute http(s) survives: a javascript: or data: target inside a search
// result is an engine artifact at best and an injection at worst.
func keepURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// httpScheme guards against a settings row that names a host without one, so a
// provider never dials a bare "10.0.0.5:8080" and gets a confusing error.
func httpScheme(raw string) string {
	if !strings.Contains(raw, "://") {
		return "http://" + raw
	}
	return raw
}

// finishResults is what every provider does with raw hits before returning
// them: resolve the link, drop anything that is not a page, clip the snippet to
// the budget a model is given, and keep the engine's order.
//
// The limit is applied after the filter rather than before it, because an
// engine's first rows often carry an ad slot or a site-link block with no URL,
// and a caller that asked for five results should get five.
func finishResults(in []websearchdom.Result, limit int) []websearchdom.Result {
	out := make([]websearchdom.Result, 0, limit)
	seen := make(map[string]struct{}, limit)
	for _, r := range in {
		target := resultURL(r.URL)
		if !keepURL(target) {
			continue
		}
		key := strings.TrimSuffix(strings.ToLower(target), "/")
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		r.URL = target
		r.Title = decodeEntities(r.Title)
		if r.Title == "" {
			r.Title = target
		}
		snippet := decodeEntities(r.Snippet)
		if clipped, _ := clipRunes(snippet, websearchdom.MaxSnippetRunes); clipped != snippet {
			snippet = clipped
		}
		r.Snippet = snippet
		out = append(out, r)
		if len(out) == limit {
			break
		}
	}
	return out
}
