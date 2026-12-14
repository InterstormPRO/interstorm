package websearchsvc

// The service layer of the agents' web tools.
//
// Three things happen here that no provider can do: the settings row is resolved
// against the environment, the caller is checked against two switches (the
// deployment's and its own), and the answer is shaped so that "nothing found",
// "not configured" and "refused" stay three different sentences.
//
// Everything outbound goes through this process. Agent code — the chat loop, a
// Goose sandbox, a provider CLI — never reaches a search engine by itself: that
// is what makes the rate limit, the cache and the address guard apply to every
// agent alike instead of being a suggestion.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/config"
	knowledgedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/knowledge"
	websearchdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/websearch"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/secret"
	"github.com/InterstormPRO/interstorm/services/api/internal/websearch"
)

// Engine is the provider-facing half, narrowed to an interface so a test can
// answer a search without a network. *websearch.Engine satisfies it.
type Engine interface {
	Search(ctx context.Context, q websearch.Query) ([]websearchdom.Result, string, error)
	SearchWith(ctx context.Context, provider, query string, limit int, settings *websearchdom.Settings, apiKey string) ([]websearchdom.Result, error)
}

// PageFetcher reads one page's text. webfetch.Fetcher satisfies it, and so does
// the knowledge service's own fetcher, which means a saved page and a fetched
// page are read by the same code under the same rules.
type PageFetcher interface {
	Fetch(ctx context.Context, rawURL string) (knowledgedom.Page, error)
}

// LinkSaver is the knowledge base's own ingest of a web page.
type LinkSaver interface {
	AddLink(ctx context.Context, kbID uuid.UUID, rawURL string, addedBy *uuid.UUID) (*knowledgedom.Document, bool, error)
}

// Service answers the three agent tools and the admin settings tab.
type Service struct {
	repo    websearchdom.Repository
	enc     *secret.Encryptor
	env     config.WebSearchConfig
	engine  Engine
	fetcher PageFetcher
	saver   LinkSaver
	binds   websearchdom.Binder
	gate    websearchdom.AgentGate
	store   websearchdom.Store
	cache   *queryCache
	log     *slog.Logger
	now     func() time.Time
	// newEngine builds a provider client for the settings page's live test, so
	// an unsaved base URL can be probed without touching the running client.
	newEngine func(privateHosts []string, proxyURL string) (Engine, error)
}

// New returns a service over the settings row and the operator's environment.
// A nil repo reads as "no row exists", which resolves to the environment and
// then to DuckDuckGo — the same answer a fresh installation gets.
func New(engine Engine, repo websearchdom.Repository, env config.WebSearchConfig, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{
		repo:   repo,
		env:    env,
		engine: engine,
		cache:  newQueryCache(websearchdom.CacheMaxEntries, websearchdom.CacheTTL),
		log:    log,
		now:    time.Now,
		newEngine: func(privateHosts []string, proxyURL string) (Engine, error) {
			e, err := websearch.NewEngine(websearch.Options{
				PrivateHosts: privateHosts,
				ProxyURL:     proxyURL,
				UserAgent:    env.UserAgent,
			})
			if err != nil {
				return nil, err
			}
			return e, nil
		},
	}
}

// WithEngineFactory replaces the constructor the settings probe uses. It exists
// for tests; production builds the real guarded client.
func (s *Service) WithEngineFactory(f func(privateHosts []string, proxyURL string) (Engine, error)) *Service {
	if f != nil {
		s.newEngine = f
	}
	return s
}

// WithSecrets wires the encryptor that opens a stored provider key. Without it a
// stored key reads as "not configured" rather than as a crash.
func (s *Service) WithSecrets(enc *secret.Encryptor) *Service { s.enc = enc; return s }

// WithPages wires the page reader that backs web_fetch and a search's fetch_top.
// Without it both degrade: a search still answers with snippets.
func (s *Service) WithPages(f PageFetcher) *Service { s.fetcher = f; return s }

// WithKnowledge wires save_page_to_knowledge: the ingest call and the binding
// reader that decides which bases this agent may write into.
func (s *Service) WithKnowledge(saver LinkSaver, binds websearchdom.Binder) *Service {
	s.saver, s.binds = saver, binds
	return s
}

// WithAgentGate wires the per-agent switch.
func (s *Service) WithAgentGate(g websearchdom.AgentGate) *Service { s.gate = g; return s }

// WithStore wires the budget keeper (rate limit and daily save quota).
func (s *Service) WithStore(store websearchdom.Store) *Service { s.store = store; return s }

// resolve reads the row and merges the environment into it. It answers the
// effective settings and the plaintext provider key, which is never part of the
// settings value so it cannot reach a response by accident.
func (s *Service) resolve(ctx context.Context) (*websearchdom.Settings, string, error) {
	stored := websearchdom.NewDefaultSettings()
	if s.repo != nil {
		row, err := s.repo.GetSettings(ctx)
		if err != nil {
			return nil, "", err
		}
		if row != nil {
			stored = row
		}
	}
	out := *stored
	// An empty column means "the operator decided in the environment, not here".
	// The order is the one the row's own comment promises: database, environment,
	// DuckDuckGo — so a deployment that has never opened the settings page keeps
	// the behaviour its .env describes.
	if strings.TrimSpace(out.Provider) == "" {
		out.Provider = s.env.Provider
	}
	if out.Provider == "" {
		out.Provider = websearchdom.ProviderDDG
	}
	if strings.TrimSpace(out.DDGLocale) == "" {
		out.DDGLocale = s.env.DDGLocale
	}
	if strings.TrimSpace(out.SearXNGBaseURL) == "" {
		out.SearXNGBaseURL = s.env.SearXNGBaseURL
	}
	if strings.TrimSpace(out.SearXNGLanguages) == "" {
		out.SearXNGLanguages = s.env.SearXNGLanguages
	}
	if strings.TrimSpace(out.YandexIndex) == "" {
		out.YandexIndex = s.env.YandexIndex
	}
	if strings.TrimSpace(out.YandexFolderID) == "" {
		out.YandexFolderID = s.env.YandexFolderID
	}
	// The environment can only ever switch the feature off. A row that says
	// "enabled" must not be able to reopen an air-gapped stand.
	if s.env.Disabled {
		out.Enabled = false
	}

	apiKey := strings.TrimSpace(s.env.YandexAPIKey)
	if out.APIKeyCiphertext != nil && strings.TrimSpace(*out.APIKeyCiphertext) != "" {
		if s.enc == nil {
			// A stored key this instance cannot open is a broken installation,
			// not an unconfigured one: say which, because the difference is the
			// administrator's whole debugging path.
			return &out, "", fmt.Errorf("%w: a provider key is stored, but this instance has no ENCRYPTION_KEY to read it", websearchdom.ErrNotConfigured)
		}
		plain, err := s.enc.Decrypt(*out.APIKeyCiphertext)
		if err != nil {
			return &out, "", fmt.Errorf("websearch: decrypt the stored provider key: %w", err)
		}
		apiKey = strings.TrimSpace(plain)
	}
	return &out, apiKey, nil
}

// mayUse answers the two switches in one place, so no tool can forget one.
func (s *Service) mayUse(ctx context.Context, agentID uuid.UUID, settings *websearchdom.Settings) (string, string) {
	if settings != nil && !settings.Enabled {
		return websearchdom.StatusDisabled, "web access is switched off for this deployment"
	}
	if s.gate == nil {
		// No gate wired means no per-agent record to consult: the deployment
		// switch above is the only one that exists.
		return "", ""
	}
	allowed, err := s.gate.AgentMayUseWeb(ctx, agentID)
	if err != nil {
		s.log.WarnContext(ctx, "websearch: could not read the agent's web switch", "agent_id", agentID.String(), "error", err)
		// A database that cannot answer the question is not permission to
		// proceed: the tools are a grant, and a grant nobody can read is off.
		return websearchdom.StatusDisabled, "web access could not be verified for this agent"
	}
	if !allowed {
		return websearchdom.StatusDisabled, "web access is switched off for this agent"
	}
	return "", ""
}

// Search runs one agent search.
func (s *Service) Search(ctx context.Context, in websearchdom.SearchInput) (*websearchdom.SearchOutput, error) {
	query := strings.TrimSpace(in.Query)
	if query == "" {
		return nil, websearchdom.ErrQueryRequired
	}
	settings, apiKey, err := s.resolve(ctx)
	if err != nil {
		// A stand whose provider cannot be used answers in the body, the same way
		// an engine that says so does: a model reading "the administrator must set
		// the key" tells the human, while an HTTP 500 from a tool just disappears
		// into the conversation. A database that would not answer is different, and
		// stays an error.
		if status, detail := statusFor(err); settings != nil && status == websearchdom.StatusNotConfigured {
			return &websearchdom.SearchOutput{
				Status: status, Provider: websearch.ProviderOf(settings), Results: []websearchdom.Result{}, Error: detail,
			}, nil
		}
		return nil, err
	}
	if status, detail := s.mayUse(ctx, in.AgentID, settings); status != "" {
		return &websearchdom.SearchOutput{Status: status, Error: detail, Provider: settings.Provider}, nil
	}
	top := clamp(in.Top, websearchdom.DefaultResults, websearchdom.MaxResults)
	fetchTop := clampNonNegative(in.FetchTop, websearchdom.MaxFetchTop)

	if !s.allow(ctx, "search", in.AgentID, settings.SearchPerMinute) {
		return &websearchdom.SearchOutput{
			Status: websearchdom.StatusLimited, Provider: settings.Provider,
			Error: fmt.Sprintf("this agent may make %d searches per minute; try again shortly", settings.SearchPerMinute),
		}, nil
	}

	key := cacheKey(settings, query, top, fetchTop)
	var results []websearchdom.Result
	// answeredBy names the engine whose traffic this answer is, which the row
	// alone cannot say once the opt-in fallback has run.
	answeredBy := settings.Provider
	if cached, ok := s.cache.get(key); ok {
		results = cached
		answeredBy = websearch.ProviderOf(settings)
	} else {
		answered, provider, searchErr := s.engine.Search(ctx, websearch.Query{
			Text: query, Limit: top, Settings: settings, APIKey: apiKey,
		})
		if searchErr != nil {
			// The opt-in fallback is the only automatic engine change allowed, and
			// it fires on a refusal rather than on an empty answer: an engine that
			// found nothing is a real answer, and asking a second one costs the
			// deployment a different provider seeing the query.
			if provider != websearchdom.ProviderDDG && settings.FallbackToDDG && websearch.IsBlocked(searchErr) {
				if fallback, fallbackErr := s.engine.SearchWith(ctx, websearchdom.ProviderDDG, query, top, settings, ""); fallbackErr == nil {
					answered, provider, searchErr = fallback, websearchdom.ProviderDDG, nil
				}
			}
			if searchErr != nil {
				status, detail := statusFor(searchErr)
				return &websearchdom.SearchOutput{Status: status, Provider: provider, Error: detail}, nil
			}
		}
		results = answered
		answeredBy = provider
		s.cache.set(key, results)
	}

	out := &websearchdom.SearchOutput{Status: websearchdom.StatusOK, Results: results, Provider: firstSet(answeredBy, settings.Provider)}
	if len(results) == 0 {
		out.Status = websearchdom.StatusEmpty
		out.Results = []websearchdom.Result{}
		return out, nil
	}
	// Expanding the top hits into page text is optional and per-page failures are
	// not fatal: a search whose third page timed out still has two pages of text
	// and five citations to answer with.
	for i := 0; i < fetchTop && i < len(out.Results); i++ {
		s.attachPage(ctx, &out.Results[i], in.AgentID, settings)
	}
	return out, nil
}

// attachPage fetches one result's page into the result it belongs to.
func (s *Service) attachPage(ctx context.Context, r *websearchdom.Result, agentID uuid.UUID, settings *websearchdom.Settings) {
	if s.fetcher == nil {
		r.PageStatus = websearchdom.StatusNotConfigured
		r.PageError = "this deployment has no page reader"
		return
	}
	if !s.allow(ctx, "fetch", agentID, settings.FetchPerMinute) {
		r.PageStatus = websearchdom.StatusLimited
		r.PageError = "the agent's per-minute page budget is used up"
		return
	}
	page, err := s.fetcher.Fetch(ctx, r.URL)
	if err != nil {
		r.PageStatus, r.PageError = pageStatusFor(err)
		return
	}
	text, truncated := clipRunes(page.Text, websearchdom.MaxPageRunes)
	title := strings.TrimSpace(page.Title)
	if title == "" {
		title = r.Title
	}
	r.Page = &websearchdom.Page{URL: page.URL, Title: title, Text: text, Truncated: truncated}
}

// Fetch reads one page for web_fetch.
func (s *Service) Fetch(ctx context.Context, in websearchdom.FetchInput) (*websearchdom.FetchOutput, error) {
	if strings.TrimSpace(in.URL) == "" {
		return nil, websearchdom.ErrURLRequired
	}
	settings, _, err := s.resolve(ctx)
	if err != nil {
		if status, detail := statusFor(err); settings != nil && status == websearchdom.StatusNotConfigured {
			return &websearchdom.FetchOutput{Status: status, Error: detail}, nil
		}
		return nil, err
	}
	if status, detail := s.mayUse(ctx, in.AgentID, settings); status != "" {
		return &websearchdom.FetchOutput{Status: status, Error: detail}, nil
	}
	if s.fetcher == nil {
		return &websearchdom.FetchOutput{Status: websearchdom.StatusNotConfigured, Error: "this deployment has no page reader"}, nil
	}
	if !s.allow(ctx, "fetch", in.AgentID, settings.FetchPerMinute) {
		return &websearchdom.FetchOutput{
			Status: websearchdom.StatusLimited,
			Error:  fmt.Sprintf("this agent may read %d pages per minute; try again shortly", settings.FetchPerMinute),
		}, nil
	}
	target, err := normalizePageURL(in.URL)
	if err != nil {
		return nil, err
	}
	page, err := s.fetcher.Fetch(ctx, target)
	if err != nil {
		status, detail := pageStatusFor(err)
		return &websearchdom.FetchOutput{Status: status, Error: detail}, nil
	}
	text, truncated := clipRunes(page.Text, websearchdom.MaxPageRunes)
	return &websearchdom.FetchOutput{
		Status: websearchdom.StatusOK,
		Page:   &websearchdom.Page{URL: page.URL, Title: page.Title, Text: text, Truncated: truncated},
	}, nil
}

// Save stores one page as a source of a knowledge base the agent is bound to.
// Nothing calls it automatically: a saved page is refetched forever, so it is a
// decision the agent states and a human reverses.
func (s *Service) Save(ctx context.Context, in websearchdom.SaveInput) (*websearchdom.SaveOutput, error) {
	if strings.TrimSpace(in.URL) == "" {
		return nil, websearchdom.ErrURLRequired
	}
	if in.KBID == uuid.Nil {
		return nil, websearchdom.ErrKBRequired
	}
	settings, _, err := s.resolve(ctx)
	if err != nil {
		if status, detail := statusFor(err); settings != nil && status == websearchdom.StatusNotConfigured {
			return &websearchdom.SaveOutput{Status: status, Error: detail}, nil
		}
		return nil, err
	}
	if status, detail := s.mayUse(ctx, in.AgentID, settings); status != "" {
		return &websearchdom.SaveOutput{Status: status, Error: detail}, nil
	}
	if s.saver == nil || s.binds == nil {
		return &websearchdom.SaveOutput{Status: websearchdom.StatusNotConfigured, Error: "the knowledge base is not available on this deployment"}, nil
	}
	bound, err := s.binds.BoundKnowledgeBaseIDs(ctx, in.AgentID)
	if err != nil {
		return nil, err
	}
	if !containsUUID(bound, in.KBID) {
		return nil, websearchdom.ErrNotBound
	}
	used := 0
	if s.store != nil {
		// Without a store the count cannot be kept across replicas, so only the
		// hard "no saves at all" case is enforced rather than a number nobody can
		// hold.
		today, err := s.store.SavesToday(ctx, in.AgentID)
		if err != nil {
			return nil, err
		}
		used = today
	}
	if settings.SavePerDay <= 0 || used >= settings.SavePerDay {
		return &websearchdom.SaveOutput{
			Status: websearchdom.StatusLimited, Remaining: 0,
			Error: fmt.Sprintf("this agent may store %d pages per day and has already stored %d", settings.SavePerDay, used),
		}, nil
	}
	target, err := normalizePageURL(in.URL)
	if err != nil {
		return nil, err
	}
	doc, changed, err := s.saver.AddLink(ctx, in.KBID, target, &in.AgentID)
	if err != nil {
		status, detail := pageStatusFor(err)
		return &websearchdom.SaveOutput{Status: status, Error: detail}, nil
	}
	if changed {
		if err := s.store.RecordSave(ctx, in.AgentID); err != nil {
			s.log.WarnContext(ctx, "websearch: could not record the save against the daily budget", "error", err)
		}
	}
	out := &websearchdom.SaveOutput{
		Status: websearchdom.StatusOK, Changed: changed,
		Remaining: settings.SavePerDay - used - boolToInt(changed),
	}
	if doc != nil {
		out.Document = &websearchdom.Document{
			ID: doc.ID, KBID: doc.KBID, SourceName: doc.SourceName,
			SourceURL: doc.SourceURL, Status: string(doc.Status), ChunkCount: doc.ChunkCount,
		}
	}
	return out, nil
}

// allow spends one unit of an agent's per-minute budget. A deployment without a
// store wired is a development one: the budget is not applied rather than being
// applied wrongly by a half-built limiter.
func (s *Service) allow(ctx context.Context, kind string, agentID uuid.UUID, perMinute int) bool {
	if s.store == nil || perMinute <= 0 {
		return true
	}
	return s.store.Allow(ctx, kind+":"+agentID.String(), perMinute)
}

// statusFor maps a provider failure onto the domain's three distinctions.
func statusFor(err error) (status, detail string) {
	switch {
	case errors.Is(err, websearchdom.ErrNotConfigured):
		// The canned sentence is the advice for the ordinary case — nobody typed a
		// key yet. When the caller wrapped a rarer reason (a stored key this
		// instance has no ENCRYPTION_KEY to open), dropping it would send the
		// administrator to the wrong field.
		detail := "the selected search provider has no key or address configured; an administrator must set it in the admin settings"
		if cause := wrappedReason(err, websearchdom.ErrNotConfigured); cause != "" {
			detail += " (" + cause + ")"
		}
		return websearchdom.StatusNotConfigured, detail
	case errors.Is(err, websearchdom.ErrEmpty):
		return websearchdom.StatusEmpty, "the search engine answered with no results for these words"
	case websearch.IsBlocked(err):
		return websearchdom.StatusBlocked, "the search engine refused this deployment (rate limit, captcha or a blocked address); retrying now will not help"
	default:
		return websearchdom.StatusFailed, "the search engine could not be reached: " + err.Error()
	}
}

// wrappedReason recovers what a caller added to a sentinel it wrapped, and says
// nothing when the sentinel travelled alone or arrived inside another sentence.
// The status is still chosen by errors.Is; this only keeps the administrator's
// diagnostic from being flattened into the generic advice.
func wrappedReason(err, sentinel error) string {
	msg := err.Error()
	if !strings.HasPrefix(msg, sentinel.Error()) {
		return ""
	}
	cause := strings.TrimSpace(strings.TrimPrefix(msg, sentinel.Error()))
	cause = strings.TrimPrefix(cause, ":")
	return strings.TrimSpace(cause)
}

// pageStatusFor does the same for a page read, whose failures come from the
// knowledge base's own vocabulary.
func pageStatusFor(err error) (status, detail string) {
	switch {
	case errors.Is(err, knowledgedom.ErrSourceInvalid):
		return websearchdom.StatusFailed, err.Error()
	case errors.Is(err, knowledgedom.ErrSourceTooLarge):
		return websearchdom.StatusFailed, "the page is too large to read"
	case errors.Is(err, knowledgedom.ErrSourceUnreachable):
		return websearchdom.StatusBlocked, err.Error()
	case errors.Is(err, websearchdom.ErrDisabled):
		return websearchdom.StatusDisabled, "web access is switched off for this deployment"
	case errors.Is(err, websearchdom.ErrLimited):
		return websearchdom.StatusLimited, "the agent's per-minute page budget is used up"
	default:
		return websearchdom.StatusFailed, err.Error()
	}
}

// clamp applies a default and a ceiling.
func clamp(v, fallback, max int) int {
	switch {
	case v <= 0:
		return fallback
	case v > max:
		return max
	default:
		return v
	}
}

func clampNonNegative(v, max int) int {
	if v > max {
		return max
	}
	if v < 0 {
		return 0
	}
	return v
}

func containsUUID(ids []uuid.UUID, want uuid.UUID) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
