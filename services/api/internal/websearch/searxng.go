package websearch

// SearXNG: a metasearch instance the operator runs, asked over its JSON API.
//
// This is the provider that makes the feature work on a stand with no path to
// foreign search engines, which is the common shape of a Russian deployment: the
// box has internet, but DuckDuckGo is either unreachable or degraded. SearXNG
// answers with a JSON document instead of markup, so the parsing is honest, and
// which engines it mixes behind that endpoint is the operator's decision rather
// than ours.
//
// Two failure modes are worth naming because they look alike from the outside.
// An instance that has not enabled the JSON format refuses the request with a
// 403, and an instance that is inside the perimeter is refused by our own
// address guard unless the operator listed its name. Both are reported as
// blocked, and both are fixed in configuration, not by the agent.

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"

	websearchdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/websearch"
)

type searXNG struct {
	t       *transport
	baseURL string
}

// searXNGLetter is the JSON document a SearXNG /search answers with. Only the
// fields a tool result needs are read; the instance's `answers` are left out on
// purpose — a fact with no page behind it cannot be cited, and an answer the
// model cannot attribute is worse than no answer.
type searXNGLetter struct {
	Results []struct {
		Title   string `json:"title"`
		URL     string `json:"url"`
		Content string `json:"content"`
	} `json:"results"`
}

func (s *searXNG) Search(ctx context.Context, query string, limit int, settings *websearchdom.Settings) ([]websearchdom.Result, error) {
	q := url.Values{}
	q.Set("q", query)
	q.Set("format", "json")
	// general is the web index. Leaving categories unset asks every plugin the
	// instance enables, which mixes images and torrents into a citation list.
	q.Set("categories", "general")
	if languages := searXNGLanguages(settings); languages != "" {
		q.Set("languages", languages)
	}
	// SearXNG pages by offset; the cap is well inside one page, so paging is not
	// needed and an unset offset keeps the instance's own default ordering.

	resp, err := s.t.get(ctx, s.baseURL+"/search?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	body, readErr := readBody(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, classifyStatus(resp)
	}
	if readErr != nil {
		return nil, readErr
	}
	if !json.Valid(body) {
		// An instance that redirects to its HTML error page, or a captive
		// portal, answers 200 with markup. Reading it as "no results" would be
		// a lie the agent then repeats.
		return nil, websearchdom.ErrBlocked
	}

	var letter searXNGLetter
	if err := json.Unmarshal(body, &letter); err != nil {
		return nil, &engineDownError{detail: "the SearXNG instance answered something that is not its JSON: " + err.Error()}
	}

	results := make([]websearchdom.Result, 0, len(letter.Results))
	for _, r := range letter.Results {
		results = append(results, websearchdom.Result{Title: r.Title, URL: r.URL, Snippet: r.Content})
	}
	if len(results) == 0 {
		return nil, websearchdom.ErrEmpty
	}
	kept := finishResults(results, limit)
	if len(kept) == 0 {
		return nil, websearchdom.ErrEmpty
	}
	return kept, nil
}

// searXNGLanguages is the instance's languages parameter. "all" and an empty
// value are the same request — do not filter by language — so both are left out
// rather than sent, because some builds reject an unknown value outright.
func searXNGLanguages(settings *websearchdom.Settings) string {
	if settings == nil {
		return ""
	}
	langs := strings.TrimSpace(settings.SearXNGLanguages)
	if langs == "" || strings.EqualFold(langs, "all") {
		return ""
	}
	return langs
}
