// Package websearchdom defines the web-search capability's types: the
// admin-managed provider row, one search result, one fetched page, and the
// ports the service and the HTTP layer talk through.
//
// Two rules shape everything below. The outbound call is made by this service
// only — never by agent code — so the address guard and the budgets apply to
// every agent alike. And a search that found nothing, a search whose provider
// is not configured and a search the engine refused are three different
// answers, because a model told "no results" stops looking while a model told
// "search is not set up" tells the human to set it up.
package websearchdom

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Provider identifiers, matching the migration's CHECK list. Adding one means
// adding a parser and a row here; the settings form reads Requirements.
const (
	// ProviderDDG scrapes DuckDuckGo's HTML endpoint. No key, the install
	// default, and the only provider that needs nothing to work.
	ProviderDDG = "ddg"
	// ProviderSearXNG asks an operator-run SearXNG instance. No key, and the
	// engines it mixes are that instance's business — which is what makes it
	// the answer for a deployment with no path to foreign search engines.
	ProviderSearXNG = "searxng"
	// ProviderYandex is the paid index: billed per request, answered in XML.
	ProviderYandex = "yandex"
)

// What a provider needs before it can be used. The settings form drives its
// fields from this instead of from a per-provider branch in the client.
const (
	RequiresNone    = "none"
	RequiresBaseURL = "base_url"
	RequiresAPIKey  = "api_key"
)

// Statuses a search or a fetch answers with. They travel in the response body
// rather than only in the HTTP code so a tool result can say "empty" without
// the model reading it as a failure.
const (
	// StatusOK — results (possibly zero of them, see StatusEmpty).
	StatusOK = "ok"
	// StatusEmpty is a successful engine answer that held nothing. It is not an
	// error: the model should rephrase and search again.
	StatusEmpty = "empty"
	// StatusBlocked is the engine refusing us — a 429, a captcha, an HTML shell
	// where results should be. Retrying now will not help; the operator must.
	StatusBlocked = "blocked"
	// StatusNotConfigured is a chosen provider with no key or URL behind it.
	// The fix is in admin settings, not in the prompt.
	StatusNotConfigured = "not_configured"
	// StatusDisabled is the feature switched off, for the deployment or for
	// this agent.
	StatusDisabled = "disabled"
	// StatusLimited is the per-agent budget running out.
	StatusLimited = "limited"
	// StatusFailed covers a page that would not load or was not a text page;
	// the reason rides along in Error.
	StatusFailed = "failed"
)

// Output budgets. Fixed in code rather than in the settings row on purpose: a
// page cap an administrator can raise is a cap that gets raised to something
// that no longer fits a model's context.
const (
	// DefaultResults is how many hits a search answers with when the caller did
	// not ask for a number.
	DefaultResults = 5
	// MaxResults bounds one search.
	MaxResults = 10
	// MaxSnippetRunes truncates an engine's snippet, which is already short.
	MaxSnippetRunes = 300
	// MaxFetchTop is how many of the top hits a search may also expand into
	// full page text in the same call.
	MaxFetchTop = 2
	// MaxPageRunes bounds one page's text in a tool response. webfetch's own
	// 5 MiB cap is about what it will download, not about what a model should
	// be handed.
	MaxPageRunes = 20000
	// CacheTTL is how long an identical query is answered from memory. One
	// conversation often searches the same fact twice; the engine should see it
	// once.
	CacheTTL = 15 * time.Minute
	// CacheMaxEntries bounds the in-process result cache.
	CacheMaxEntries = 512
	// RequestTimeout bounds one engine round trip, and MaxPageBytes/
	// PageTimeout bound one page read — the same numbers webfetch uses, restated
	// so the search client cannot be configured wider than the fetch client.
	RequestTimeout = 20 * time.Second
	MaxPageBytes   = 5 << 20
)

// ProviderRequirements is what a provider demands and how it answers.
type ProviderRequirements struct {
	Provider     string
	Requires     string
	NeedsLocales bool
	// Paid marks an engine that bills the deployment per request, which is why
	// falling back to it is never automatic.
	Paid bool
}

// Providers is the registry. It is the single place that knows which provider
// needs which credential, so the form, the validator and the resolver agree.
var Providers = []ProviderRequirements{
	{Provider: ProviderDDG, Requires: RequiresNone, NeedsLocales: true},
	{Provider: ProviderSearXNG, Requires: RequiresBaseURL, NeedsLocales: true},
	{Provider: ProviderYandex, Requires: RequiresAPIKey, NeedsLocales: false, Paid: true},
}

// RequirementsFor returns a provider's entry, or the zero value for a name the
// registry does not hold.
func RequirementsFor(provider string) (ProviderRequirements, bool) {
	for _, p := range Providers {
		if p.Provider == provider {
			return p, true
		}
	}
	return ProviderRequirements{}, false
}

// Install defaults for the settings row, mirroring migration 000124's column
// defaults. They live here so a stand that has never read a row — no migration
// applied, a database that is down, a repository that is not wired — behaves
// exactly like a fresh installation rather than like a broken one. A zero-value
// Settings would mean "1 search per minute, no saves at all", which is a
// silently disabled feature.
const (
	DefaultSearchPerMinute = 12
	DefaultFetchPerMinute  = 12
	DefaultSavePerDay      = 20
)

// NewDefaultSettings is the row an untouched installation runs on. The provider
// is deliberately empty rather than 'ddg': the resolver fills it from
// WEB_SEARCH_PROVIDER first, so a deployment that configured its engine through
// deployment variables keeps working until someone opens the settings form.
func NewDefaultSettings() *Settings {
	return &Settings{
		Enabled:         true,
		SearchPerMinute: DefaultSearchPerMinute,
		FetchPerMinute:  DefaultFetchPerMinute,
		SavePerDay:      DefaultSavePerDay,
	}
}

// Settings is the singleton admin-managed web-search row.
// APIKeyCiphertext holds ciphertext, never plaintext, and is never mapped into
// a response: the sanitised copy carries APIKeySet instead.
type Settings struct {
	Enabled          bool
	Provider         string
	DDGLocale        string
	SearXNGBaseURL   string
	SearXNGLanguages string
	YandexIndex      string
	YandexFolderID   string
	APIKeyCiphertext *string
	SearchPerMinute  int
	FetchPerMinute   int
	SavePerDay       int
	FallbackToDDG    bool
	UpdatedAt        time.Time
	UpdatedBy        *uuid.UUID
	// APIKeySet survives the step that drops the ciphertext, so a response can
	// still say "a key is stored" without carrying it.
	APIKeySet bool
}

// HasAPIKey reports whether a provider key is stored.
func (s *Settings) HasAPIKey() bool {
	return s != nil && (s.APIKeySet || s.APIKeyCiphertext != nil)
}

// WithProvider returns a copy of the row that names a different provider, and
// never mutates the original: the settings page probes a provider that is not
// the saved one, and a stale pointer back into the row would leak the test's
// choice into the next real search.
func (s *Settings) WithProvider(provider string) *Settings {
	if s == nil {
		return &Settings{Provider: provider}
	}
	out := *s
	out.Provider = provider
	return &out
}

// SettingsInput is the writable admin form. APIKey follows the embedding,
// meetings, image and docauto convention: nil keeps the stored key, "" clears
// it, anything else replaces it.
type SettingsInput struct {
	Enabled        *bool
	Provider       string
	DDGLocale      *string
	SearXNGBaseURL *string
	// SearXNGLanguages is the SearXNG `languages` parameter, a comma-separated
	// list of language codes ("ru", "ru,en").
	SearXNGLanguages *string
	YandexIndex      string
	YandexFolderID   *string
	APIKey           *string
	SearchPerMinute  *int
	FetchPerMinute   *int
	SavePerDay       *int
	FallbackToDDG    *bool
}

// TestResult is the outcome of one real query issued from the settings page.
// OK=false is a provider-side answer and is shown inline rather than becoming
// a 4xx, so the administrator can read what the engine replied.
type TestResult struct {
	OK        bool
	Status    string
	Detail    string
	LatencyMS int64
}

// Result is one hit of a search.
type Result struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
	// Page carries the fetched text when the caller asked for it with
	// fetch_top; nil means the page was not expanded.
	Page *Page `json:"page,omitempty"`
	// PageStatus says why Page is nil when a page was asked for and did not
	// arrive. One failed page never voids the rest of the search.
	PageStatus string `json:"page_status,omitempty"`
	PageError  string `json:"page_error,omitempty"`
}

// Page is one fetched page, reduced to what a model can read.
type Page struct {
	URL       string `json:"url"`
	Title     string `json:"title"`
	Text      string `json:"text"`
	Truncated bool   `json:"truncated"`
}

// SearchOutput is one answered search.
type SearchOutput struct {
	Status  string   `json:"status"`
	Results []Result `json:"results"`
	// Provider names which engine answered, so a caller can tell a keyless
	// fallback from the configured provider without guessing.
	Provider string `json:"provider"`
	// Error is a short reason for a non-ok status. English prose; the tools
	// relay it to the model, the UI localises around the status.
	Error string `json:"error,omitempty"`
}

// FetchOutput is one answered page read.
type FetchOutput struct {
	Status string `json:"status"`
	Page   *Page  `json:"page,omitempty"`
	Error  string `json:"error,omitempty"`
}

// SearchInput is one agent tool call. AgentID comes from the agent's own API
// key, never from the conversation's user.
type SearchInput struct {
	AgentID uuid.UUID
	Query   string
	// Top bounds the result count; 0 means DefaultResults.
	Top int
	// FetchTop expands this many of the top hits into page text; 0 means none.
	FetchTop int
}

// FetchInput is one web_fetch call.
type FetchInput struct {
	AgentID uuid.UUID
	URL     string
}

// SaveInput is one save_page_to_knowledge call.
type SaveInput struct {
	AgentID uuid.UUID
	KBID    uuid.UUID
	URL     string
}

// SaveOutput is the answer of a save: the document the page became, and
// whether new work was queued at all.
type SaveOutput struct {
	Status    string    `json:"status"`
	Document  *Document `json:"document,omitempty"`
	Changed   bool      `json:"changed"`
	Remaining int       `json:"remaining"`
	Error     string    `json:"error,omitempty"`
}

// Document is the caller-visible part of the knowledge-base document a saved
// page became.
type Document struct {
	ID         uuid.UUID `json:"id"`
	KBID       uuid.UUID `json:"kb_id"`
	SourceName string    `json:"source_name"`
	SourceURL  string    `json:"source_url"`
	Status     string    `json:"status"`
	ChunkCount int       `json:"chunk_count"`
}

// Repository persists the singleton row. Implemented by
// repository/postgres/web_search_settings.go.
type Repository interface {
	GetSettings(ctx context.Context) (*Settings, error)
	SaveSettings(ctx context.Context, s *Settings) error
}

// Store counts an agent's saves against its daily budget. Counting lives
// behind a port rather than in the service so a deployment without a cache
// still gets a truthful number.
type Store interface {
	// Allow consumes one unit of the agent's per-minute budget and reports
	// whether the call may proceed.
	Allow(ctx context.Context, key string, perMinute int) bool
	// SavesToday is how many pages the agent has stored into knowledge bases
	// since UTC midnight.
	SavesToday(ctx context.Context, agentID uuid.UUID) (int, error)
	// RecordSave adds one to that count.
	RecordSave(ctx context.Context, agentID uuid.UUID) error
}

// AgentGate is the slice of the agent store the web tools need: whether this
// agent still has internet access. A missing or deleted agent reads as
// "no", so a revoked key cannot keep searching.
type AgentGate interface {
	AgentMayUseWeb(ctx context.Context, agentID uuid.UUID) (bool, error)
}

// Binder answers which knowledge bases an agent may write into. It is the same
// kb-db binding the rag tools read, so a page an agent saves is exactly a page
// it can already search.
type Binder interface {
	BoundKnowledgeBaseIDs(ctx context.Context, agentID uuid.UUID) ([]uuid.UUID, error)
}

// PageSaver is the knowledge-base side of save_page_to_knowledge: fetch the
// page and queue it as a web source of the base. Implemented by
// service/knowledge's AddLink, whose own signature the service package adapts.
type PageSaver interface {
	SaveLink(ctx context.Context, kbID uuid.UUID, rawURL string, agentID uuid.UUID) (*Document, bool, error)
}

// Tools is what the agent-facing routes depend on: the three calls an agent
// makes with its own API key. Declared as a port rather than reached through the
// concrete service so the HTTP layer can be built and routed even on a
// deployment that has no search engine wired.
type Tools interface {
	Search(ctx context.Context, in SearchInput) (*SearchOutput, error)
	Fetch(ctx context.Context, in FetchInput) (*FetchOutput, error)
	Save(ctx context.Context, in SaveInput) (*SaveOutput, error)
}

// Admin is what the HTTP layer depends on for the settings tab.
type Admin interface {
	Settings(ctx context.Context) (*Settings, error)
	UpdateSettings(ctx context.Context, in SettingsInput, actorID uuid.UUID) (*Settings, error)
	TestSettings(ctx context.Context, in SettingsInput) (*TestResult, error)
}
