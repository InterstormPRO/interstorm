package websearch

// Engine is the provider-facing half of the package: it owns the guarded
// client and turns "search for this" into results from whichever provider the
// settings row names.
//
// It knows nothing about agents, budgets or secrets storage. What a provider
// needs is handed to it already resolved, so the same engine can serve a
// conversation, the settings page's live probe and a test fixture without
// carrying three code paths.

import (
	"context"
	"strings"

	websearchdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/websearch"
)

// Options configures an Engine. Every field is operator-supplied: none of them
// can be set from an agent, a project or the settings form.
type Options struct {
	// PrivateHosts is the operator's allowlist of names that may resolve to an
	// RFC 1918 / fc00::/7 address, which is how a SearXNG inside the perimeter
	// is reachable at all.
	PrivateHosts []string
	// ProxyURL routes search traffic out through a proxy on stands where the
	// API container has no direct egress.
	ProxyURL string
	// UserAgent identifies the deployment to the engines.
	UserAgent string
}

// Engine performs provider round trips.
type Engine struct {
	tr *transport
}

// NewEngine builds the guarded client. The only failure is a bad operator
// setting, which must stop startup loudly rather than degrade every search.
func NewEngine(o Options) (*Engine, error) {
	tr, err := newTransport(o.PrivateHosts, o.ProxyURL, o.UserAgent)
	if err != nil {
		return nil, err
	}
	return &Engine{tr: tr}, nil
}

// Query is one provider round trip.
type Query struct {
	// Text is the user's search words, untouched: engines do their own
	// normalisation, and rewriting a query here would put a model's phrasing
	// between the human's question and the index.
	Text string
	// Limit bounds the hits asked for; 0 means the domain's default.
	Limit int
	// Settings is the resolved row. nil reads as "the install default":
	// DuckDuckGo with no key, which is what a fresh stand must fall back to.
	Settings *websearchdom.Settings
	// APIKey is the plaintext provider key. Decrypting it is the service's job:
	// this package never sees the encryptor.
	APIKey string
}

// Search runs one query and answers with its hits and the provider that
// produced them. The provider is part of the answer because a keyless fallback
// must be visible to the caller: the two engines show different things.
func (e *Engine) Search(ctx context.Context, q Query) ([]websearchdom.Result, string, error) {
	provider := ProviderOf(q.Settings)
	searcher, err := e.searcher(q.Settings, q.APIKey)
	if err != nil {
		return nil, provider, err
	}
	results, err := searcher.Search(ctx, q.Text, limitResultCount(q.Limit), q.Settings)
	if err != nil {
		return nil, provider, err
	}
	return results, provider, nil
}

// SearchWith runs the query against one named provider regardless of the row.
// It exists for the settings page — "test this provider before I save it" —
// and for the opt-in keyless fallback, and nothing else: a search that quietly
// changed engines mid-conversation is the failure this feature promised not to
// have.
func (e *Engine) SearchWith(ctx context.Context, provider, query string, limit int, settings *websearchdom.Settings, apiKey string) ([]websearchdom.Result, error) {
	searcher, err := e.searcher(settings.WithProvider(provider), apiKey)
	if err != nil {
		return nil, err
	}
	return searcher.Search(ctx, query, limitResultCount(limit), settings)
}

// searcher maps a resolved row onto a provider.
func (e *Engine) searcher(settings *websearchdom.Settings, apiKey string) (Searcher, error) {
	return buildSearcher(e.tr, settings, apiKey)
}

// ProviderOf names the provider a row selects, with DuckDuckGo as the answer
// for a missing or empty choice.
func ProviderOf(settings *websearchdom.Settings) string {
	if settings == nil {
		return websearchdom.ProviderDDG
	}
	if p := strings.TrimSpace(settings.Provider); p != "" {
		return p
	}
	return websearchdom.ProviderDDG
}
