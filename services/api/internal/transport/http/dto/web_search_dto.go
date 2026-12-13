package dto

import (
	"time"

	"github.com/google/uuid"

	websearchdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/websearch"
)

// ---------------------------------------------------------------------------
// Agent self-service: the bodies of POST /agents/me/web/* and
// /agents/me/rag/sources — the calls the web_search, web_fetch and
// save_page_to_knowledge MCP tools make.
//
// Every tool answer carries a `status` rather than only an HTTP code, because the
// consumer is a model: "empty" (search again, with other words), "not_configured"
// (tell the human to set a provider up) and "blocked" (stop retrying) have to stay
// three different sentences on the wire. A budget or switch refusal is also a
// status, so a tool result reads as prose instead of as a failed call.
// ---------------------------------------------------------------------------

// WebSearchRequest is the body of POST /agents/me/web/search.
type WebSearchRequest struct {
	Query string `json:"query"`
	// Top bounds the hit count; 0 or omitted means the server's default, and it
	// is clamped to the ceiling the model's context can hold.
	Top int `json:"top"`
	// FetchTop expands this many of the leading hits into full page text in the
	// same call; 0 means snippets only. Clamped to websearchdom.MaxFetchTop.
	FetchTop int `json:"fetch_top"`
}

// WebPageResponse is one fetched page, reduced to readable text. Truncated tells
// the caller the text was cut at the server's cap rather than that the page ends
// there, which is the difference between citing it and asking for the rest.
type WebPageResponse struct {
	URL       string `json:"url"`
	Title     string `json:"title"`
	Text      string `json:"text"`
	Truncated bool   `json:"truncated"`
}

// WebSearchResultResponse is one hit. Page is present when fetch_top covered this
// result; PageStatus explains why it is not, when a page was asked for and did not
// arrive — one failed page never voids the rest of the search.
type WebSearchResultResponse struct {
	Title      string           `json:"title"`
	URL        string           `json:"url"`
	Snippet    string           `json:"snippet"`
	Page       *WebPageResponse `json:"page,omitempty"`
	PageStatus string           `json:"page_status,omitempty"`
	PageError  string           `json:"page_error,omitempty"`
}

// WebSearchResponse is the web_search answer. Provider names the engine that
// answered, so a caller can see a fallback happen instead of guessing from the
// quality of the results.
type WebSearchResponse struct {
	Status   string                    `json:"status"`
	Provider string                    `json:"provider,omitempty"`
	Results  []WebSearchResultResponse `json:"results"`
	// PagesFailed counts the fetch_top pages that did not arrive, so a tool can
	// say "2 of 3 pages could not be read" without walking the list.
	PagesFailed int    `json:"pages_failed,omitempty"`
	Error       string `json:"error,omitempty"`
}

func WebSearchFromEntity(o *websearchdom.SearchOutput) WebSearchResponse {
	if o == nil {
		return WebSearchResponse{Results: []WebSearchResultResponse{}}
	}
	out := WebSearchResponse{
		Status:   o.Status,
		Provider: o.Provider,
		Error:    o.Error,
		Results:  make([]WebSearchResultResponse, 0, len(o.Results)),
	}
	for _, r := range o.Results {
		item := WebSearchResultResponse{
			Title:      r.Title,
			URL:        r.URL,
			Snippet:    r.Snippet,
			PageStatus: r.PageStatus,
			PageError:  r.PageError,
		}
		if r.Page != nil {
			item.Page = WebPageFromEntity(r.Page)
		} else if r.PageStatus != "" && r.PageStatus != websearchdom.StatusOK {
			out.PagesFailed++
		}
		out.Results = append(out.Results, item)
	}
	return out
}

func WebPageFromEntity(p *websearchdom.Page) *WebPageResponse {
	if p == nil {
		return nil
	}
	return &WebPageResponse{URL: p.URL, Title: p.Title, Text: p.Text, Truncated: p.Truncated}
}

// WebFetchRequest is the body of POST /agents/me/web/fetch.
type WebFetchRequest struct {
	URL string `json:"url"`
}

// WebFetchResponse is the web_fetch answer, flattened: a page read is one page, so
// nesting it under "page" only costs the caller a level.
type WebFetchResponse struct {
	Status    string `json:"status"`
	URL       string `json:"url,omitempty"`
	Title     string `json:"title,omitempty"`
	Text      string `json:"text,omitempty"`
	Truncated bool   `json:"truncated"`
	Error     string `json:"error,omitempty"`
}

func WebFetchFromEntity(o *websearchdom.FetchOutput) WebFetchResponse {
	if o == nil {
		return WebFetchResponse{Status: websearchdom.StatusFailed}
	}
	out := WebFetchResponse{Status: o.Status, Error: o.Error}
	if o.Page != nil {
		out.URL = o.Page.URL
		out.Title = o.Page.Title
		out.Text = o.Page.Text
		out.Truncated = o.Page.Truncated
	}
	return out
}

// SaveWebPageRequest is the body of POST /agents/me/rag/sources — the
// save_page_to_knowledge call. kb_id must be a base the agent is bound to; the
// route answers 403 for any other one.
type SaveWebPageRequest struct {
	KBID uuid.UUID `json:"kb_id"`
	URL  string    `json:"url"`
}

// SaveWebPageResponse is that call's answer. DocumentID is the source the page
// became; Changed says whether the base already held this URL, and Remaining is
// the agent's daily save budget after this call.
type SaveWebPageResponse struct {
	Status     string     `json:"status"`
	DocumentID *uuid.UUID `json:"document_id,omitempty"`
	KBID       *uuid.UUID `json:"kb_id,omitempty"`
	SourceName string     `json:"source_name,omitempty"`
	SourceURL  string     `json:"source_url,omitempty"`
	DocStatus  string     `json:"document_status,omitempty"`
	ChunkCount int        `json:"chunk_count,omitempty"`
	Changed    bool       `json:"changed"`
	Remaining  int        `json:"remaining"`
	Error      string     `json:"error,omitempty"`
}

func SaveWebPageFromEntity(o *websearchdom.SaveOutput) SaveWebPageResponse {
	if o == nil {
		return SaveWebPageResponse{Status: websearchdom.StatusFailed}
	}
	out := SaveWebPageResponse{
		Status:    o.Status,
		Changed:   o.Changed,
		Remaining: o.Remaining,
		Error:     o.Error,
	}
	if o.Document != nil {
		id, kb := o.Document.ID, o.Document.KBID
		out.DocumentID, out.KBID = &id, &kb
		out.SourceName = o.Document.SourceName
		out.SourceURL = o.Document.SourceURL
		out.DocStatus = o.Document.Status
		out.ChunkCount = o.Document.ChunkCount
	}
	return out
}

// ---------------------------------------------------------------------------
// Admin settings: the form under the admin LLM section.
// ---------------------------------------------------------------------------

// WebSearchProviderResponse is one entry of the provider registry, so the form
// renders its fields from what a provider requires rather than from a per-provider
// branch that would drift from the server's validator.
type WebSearchProviderResponse struct {
	Name         string `json:"name"`
	Requires     string `json:"requires"`
	NeedsLocales bool   `json:"needs_locales"`
	Paid         bool   `json:"paid"`
}

// WebSearchSettingsResponse is the admin form. The stored key is never returned:
// has_api_key tells the form one is there, and the field then offers "replace" and
// "remove" instead of an input holding a secret.
type WebSearchSettingsResponse struct {
	Enabled bool `json:"enabled"`
	// Provider is the effective choice — the row's value, or the environment's
	// under it — which is what the form has to show to be an honest read.
	Provider         string                      `json:"provider"`
	Providers        []WebSearchProviderResponse `json:"providers"`
	DDGLocale        string                      `json:"ddg_locale"`
	SearXNGBaseURL   string                      `json:"searxng_base_url"`
	SearXNGLanguages string                      `json:"searxng_languages"`
	YandexIndex      string                      `json:"yandex_index"`
	YandexFolderID   string                      `json:"yandex_folder_id"`
	HasAPIKey        bool                        `json:"has_api_key"`
	SearchPerMinute  int                         `json:"search_per_minute"`
	FetchPerMinute   int                         `json:"fetch_per_minute"`
	SavePerDay       int                         `json:"save_per_day"`
	FallbackToDDG    bool                        `json:"fallback_to_ddg"`
	Limits           WebSearchLimitsResponse     `json:"limits"`
	UpdatedAt        time.Time                   `json:"updated_at"`
	UpdatedBy        *uuid.UUID                  `json:"updated_by,omitempty"`
}

// WebSearchLimitsResponse echoes the budgets fixed in code, so the form can state
// them instead of the interface inventing numbers that the server ignores.
type WebSearchLimitsResponse struct {
	DefaultResults int `json:"default_results"`
	MaxResults     int `json:"max_results"`
	MaxFetchTop    int `json:"max_fetch_top"`
	MaxPageRunes   int `json:"max_page_runes"`
	CacheTTLSecond int `json:"cache_ttl_seconds"`
}

func WebSearchSettingsFromEntity(s *websearchdom.Settings) WebSearchSettingsResponse {
	out := WebSearchSettingsResponse{
		Providers: make([]WebSearchProviderResponse, 0, len(websearchdom.Providers)),
		Limits: WebSearchLimitsResponse{
			DefaultResults: websearchdom.DefaultResults,
			MaxResults:     websearchdom.MaxResults,
			MaxFetchTop:    websearchdom.MaxFetchTop,
			MaxPageRunes:   websearchdom.MaxPageRunes,
			CacheTTLSecond: int(websearchdom.CacheTTL / time.Second),
		},
	}
	if s == nil {
		return out
	}
	out.Enabled = s.Enabled
	out.Provider = s.Provider
	out.DDGLocale = s.DDGLocale
	out.SearXNGBaseURL = s.SearXNGBaseURL
	out.SearXNGLanguages = s.SearXNGLanguages
	out.YandexIndex = s.YandexIndex
	out.YandexFolderID = s.YandexFolderID
	out.HasAPIKey = s.HasAPIKey()
	out.SearchPerMinute = s.SearchPerMinute
	out.FetchPerMinute = s.FetchPerMinute
	out.SavePerDay = s.SavePerDay
	out.FallbackToDDG = s.FallbackToDDG
	out.UpdatedAt = s.UpdatedAt
	out.UpdatedBy = s.UpdatedBy
	for _, p := range websearchdom.Providers {
		out.Providers = append(out.Providers, WebSearchProviderResponse{
			Name:         p.Provider,
			Requires:     p.Requires,
			NeedsLocales: p.NeedsLocales,
			Paid:         p.Paid,
		})
	}
	return out
}

// UpdateWebSearchSettingsRequest saves the whole form. An omitted api_key keeps
// the stored one, "" clears it — the same convention every other provider row in
// this product uses.
type UpdateWebSearchSettingsRequest struct {
	Enabled          *bool   `json:"enabled"`
	Provider         string  `json:"provider"`
	DDGLocale        *string `json:"ddg_locale"`
	SearXNGBaseURL   *string `json:"searxng_base_url"`
	SearXNGLanguages *string `json:"searxng_languages"`
	YandexIndex      string  `json:"yandex_index"`
	YandexFolderID   *string `json:"yandex_folder_id"`
	APIKey           *string `json:"api_key"`
	SearchPerMinute  *int    `json:"search_per_minute"`
	FetchPerMinute   *int    `json:"fetch_per_minute"`
	SavePerDay       *int    `json:"save_per_day"`
	FallbackToDDG    *bool   `json:"fallback_to_ddg"`
}

func (r UpdateWebSearchSettingsRequest) ToInput() websearchdom.SettingsInput {
	return websearchdom.SettingsInput{
		Enabled:          r.Enabled,
		Provider:         r.Provider,
		DDGLocale:        r.DDGLocale,
		SearXNGBaseURL:   r.SearXNGBaseURL,
		SearXNGLanguages: r.SearXNGLanguages,
		YandexIndex:      r.YandexIndex,
		YandexFolderID:   r.YandexFolderID,
		APIKey:           r.APIKey,
		SearchPerMinute:  r.SearchPerMinute,
		FetchPerMinute:   r.FetchPerMinute,
		SavePerDay:       r.SavePerDay,
		FallbackToDDG:    r.FallbackToDDG,
	}
}

// WebSearchTestResponse is one live probe of a provider: the settings page's
// "test with a real query" button. ok=false is the engine's own refusal and is
// shown inline next to the field that caused it, so it comes back as 200.
type WebSearchTestResponse struct {
	OK        bool   `json:"ok"`
	Status    string `json:"status"`
	Detail    string `json:"detail"`
	LatencyMS int64  `json:"latency_ms"`
}

func WebSearchTestFromEntity(r *websearchdom.TestResult) WebSearchTestResponse {
	if r == nil {
		return WebSearchTestResponse{Status: websearchdom.StatusFailed, Detail: "no test was run"}
	}
	return WebSearchTestResponse{OK: r.OK, Status: r.Status, Detail: r.Detail, LatencyMS: r.LatencyMS}
}
