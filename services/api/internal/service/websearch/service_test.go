package websearchsvc

// The service layer's contract: three tools, seven statuses, two switches, one
// cache and two budgets.
//
// These tests are written around the engine as a double, because the engine's own
// behaviour is covered in internal/websearch. What matters here is the ordering of
// the decisions — a switch is read before a socket is opened, a budget before an
// engine is asked, an engine's failure before a fallback is considered — and that
// "nothing found", "not configured" and "refused" never collapse into one another.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/config"
	knowledgedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/knowledge"
	websearchdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/websearch"
	"github.com/InterstormPRO/interstorm/services/api/internal/websearch"
)

// --- doubles -------------------------------------------------------------------------------

type fakeEngine struct {
	results []websearchdom.Result
	err     error
	calls   int
	last    websearch.Query

	withCalls    int
	withProvider string
	withResults  []websearchdom.Result
	withErr      error
}

func (f *fakeEngine) Search(_ context.Context, q websearch.Query) ([]websearchdom.Result, string, error) {
	f.calls++
	f.last = q
	if f.err != nil {
		return nil, websearch.ProviderOf(q.Settings), f.err
	}
	return f.results, websearch.ProviderOf(q.Settings), nil
}

func (f *fakeEngine) SearchWith(_ context.Context, provider, _ string, _ int, _ *websearchdom.Settings, _ string) ([]websearchdom.Result, error) {
	f.withCalls++
	f.withProvider = provider
	if f.withErr != nil {
		return nil, f.withErr
	}
	return f.withResults, nil
}

type fakeRepo struct {
	row     *websearchdom.Settings
	saved   *websearchdom.Settings
	getErr  error
	saveErr error
}

func (r *fakeRepo) GetSettings(context.Context) (*websearchdom.Settings, error) {
	// A real row is readable after it is written, and the service re-reads it to
	// answer the form with the effective values. A repo that kept serving the
	// old row would hide every bug in that step.
	if r.saved != nil {
		return r.saved, nil
	}
	return r.row, r.getErr
}
func (r *fakeRepo) SaveSettings(_ context.Context, s *websearchdom.Settings) error {
	copied := *s
	r.saved = &copied
	return r.saveErr
}

type fakeGate struct {
	allowed bool
	err     error
	calls   int
}

func (g *fakeGate) AgentMayUseWeb(context.Context, uuid.UUID) (bool, error) {
	g.calls++
	return g.allowed, g.err
}

type fakeBinder struct {
	ids []uuid.UUID
	err error
}

func (b *fakeBinder) BoundKnowledgeBaseIDs(context.Context, uuid.UUID) ([]uuid.UUID, error) {
	return b.ids, b.err
}

type fakeSaver struct {
	doc     *knowledgedom.Document
	changed bool
	err     error
	urls    []string
	kbIDs   []uuid.UUID
}

func (s *fakeSaver) AddLink(_ context.Context, kbID uuid.UUID, rawURL string, _ *uuid.UUID) (*knowledgedom.Document, bool, error) {
	s.urls = append(s.urls, rawURL)
	s.kbIDs = append(s.kbIDs, kbID)
	if s.err != nil {
		return nil, false, s.err
	}
	if s.doc == nil {
		s.doc = &knowledgedom.Document{ID: uuid.New(), KBID: kbID, SourceURL: rawURL, SourceName: rawURL}
	}
	return s.doc, s.changed, nil
}

type fakeFetcher struct {
	pages map[string]knowledgedom.Page
	err   error
	calls []string
}

func (f *fakeFetcher) Fetch(_ context.Context, rawURL string) (knowledgedom.Page, error) {
	f.calls = append(f.calls, rawURL)
	if f.err != nil {
		return knowledgedom.Page{}, f.err
	}
	if page, ok := f.pages[rawURL]; ok {
		return page, nil
	}
	return knowledgedom.Page{URL: rawURL, Title: "Untitled page", Text: "default page text"}, nil
}

// row is a settings row that permits everything the tests are not about.
func row(provider string) *websearchdom.Settings {
	return &websearchdom.Settings{
		Enabled: true, Provider: provider,
		SearchPerMinute: 60, FetchPerMinute: 60, SavePerDay: 20,
	}
}

func results(n int) []websearchdom.Result {
	out := make([]websearchdom.Result, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, websearchdom.Result{
			Title:   "Page " + string(rune('a'+i)),
			URL:     "https://example.com/" + string(rune('a'+i)),
			Snippet: "snippet",
		})
	}
	return out
}

// --- the switches --------------------------------------------------------------------------

func TestAgentSwitchIsReadBeforeTheEngineIsCalled(t *testing.T) {
	agent := uuid.New()
	e := &fakeEngine{results: results(3)}
	gate := &fakeGate{allowed: false}
	svc := New(e, nil, config.WebSearchConfig{}, nil).WithAgentGate(gate)

	out, err := svc.Search(context.Background(), websearchdom.SearchInput{AgentID: agent, Query: "q"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if out.Status != websearchdom.StatusDisabled {
		t.Errorf("status = %q, want %q", out.Status, websearchdom.StatusDisabled)
	}
	if !strings.Contains(out.Error, "this agent") {
		t.Errorf("error = %q, want it to name whose switch was thrown", out.Error)
	}
	if e.calls != 0 || gate.calls != 1 {
		t.Errorf("engine calls = %d, gate calls = %d: a refused agent must cost the deployment nothing", e.calls, gate.calls)
	}
}

func TestDeploymentSwitchRefusesEveryAgent(t *testing.T) {
	stored := row(websearchdom.ProviderDDG)
	stored.Enabled = false
	e := &fakeEngine{results: results(3)}
	gate := &fakeGate{allowed: true}
	svc := New(e, &fakeRepo{row: stored}, config.WebSearchConfig{}, nil).WithAgentGate(gate)

	out, err := svc.Search(context.Background(), websearchdom.SearchInput{AgentID: uuid.New(), Query: "q"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if out.Status != websearchdom.StatusDisabled || e.calls != 0 {
		t.Errorf("status = %q after %d engine calls, want disabled without asking an engine", out.Status, e.calls)
	}
	if gate.calls != 0 {
		t.Error("the deployment switch is cheaper: it should be read first")
	}
}

// TestEnvironmentCanOnlyTurnTheFeatureOff is the air-gap rule: a row that says
// "enabled" must not reopen a stand whose operator disabled outbound search.
func TestEnvironmentCanOnlyTurnTheFeatureOff(t *testing.T) {
	env := config.WebSearchConfig{Disabled: true}
	stored := row(websearchdom.ProviderDDG) // Enabled: true.
	e := &fakeEngine{results: results(2)}
	svc := New(e, &fakeRepo{row: stored}, env, nil)

	out, err := svc.Search(context.Background(), websearchdom.SearchInput{AgentID: uuid.New(), Query: "q"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if out.Status != websearchdom.StatusDisabled || e.calls != 0 {
		t.Errorf("status = %q after %d engine calls, want disabled", out.Status, e.calls)
	}
	settings, err := svc.Settings(context.Background())
	if err != nil || settings.Enabled {
		t.Errorf("the settings page must show the effective value: %+v, %v", settings, err)
	}
}

// TestGateFailureIsNotPermission: a database that cannot answer whether this agent
// may search is not a yes.
func TestGateFailureIsNotPermission(t *testing.T) {
	e := &fakeEngine{results: results(2)}
	svc := New(e, nil, config.WebSearchConfig{}, nil).WithAgentGate(&fakeGate{err: errors.New("down")})
	out, err := svc.Search(context.Background(), websearchdom.SearchInput{AgentID: uuid.New(), Query: "q"})
	if err != nil {
		t.Fatalf("Search must not fail on an unreadable switch: %v", err)
	}
	if out.Status != websearchdom.StatusDisabled || e.calls != 0 {
		t.Errorf("status = %q after %d engine calls, want disabled", out.Status, e.calls)
	}
	for _, tool := range []func() error{
		func() error {
			_, err := svc.Fetch(context.Background(), websearchdom.FetchInput{URL: "https://example.com/a"})
			return err
		},
		func() error {
			_, err := svc.Save(context.Background(), websearchdom.SaveInput{KBID: uuid.New(), URL: "https://example.com/a"})
			return err
		},
	} {
		if err := tool(); err != nil {
			t.Errorf("the other tools refused instead of reporting: %v", err)
		}
	}
}

// --- statuses ------------------------------------------------------------------------------

func TestSearchStatuses(t *testing.T) {
	generic := errors.New("the engine answered something unreadable")
	cases := []struct {
		name    string
		err     error
		results []websearchdom.Result
		want    string
		// wantDetail is a fragment of the sentence the model reads.
		wantDetail string
	}{
		{name: "hits", results: results(3), want: websearchdom.StatusOK},
		// An engine that answered with nothing is a real answer, and it is the
		// "empty" status rather than "ok" or "blocked": the model has to know that
		// other words might work, which "blocked" and "failed" both deny.
		{name: "the engine found nothing", results: nil, want: websearchdom.StatusEmpty},
		{name: "empty sentinel", err: websearchdom.ErrEmpty, want: websearchdom.StatusEmpty, wantDetail: "no results"},
		{name: "blocked sentinel", err: websearchdom.ErrBlocked, want: websearchdom.StatusBlocked, wantDetail: "refused"},
		{name: "not configured sentinel", err: websearchdom.ErrNotConfigured, want: websearchdom.StatusNotConfigured, wantDetail: "administrator"},
		{name: "anything else is a failure", err: generic, want: websearchdom.StatusFailed, wantDetail: "unreadable"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := &fakeEngine{results: c.results, err: c.err}
			svc := New(e, nil, config.WebSearchConfig{}, nil)
			out, err := svc.Search(context.Background(), websearchdom.SearchInput{AgentID: uuid.New(), Query: "q"})
			if err != nil {
				t.Fatalf("Search: %v", err)
			}
			if out.Status != c.want {
				t.Errorf("status = %q, want %q (%v)", out.Status, c.want, c.err)
			}
			if c.wantDetail != "" && !strings.Contains(out.Error, c.wantDetail) {
				t.Errorf("error = %q, want it to say %q", out.Error, c.wantDetail)
			}
			if c.want == websearchdom.StatusBlocked && errors.Is(c.err, websearchdom.ErrEmpty) {
				t.Error("empty must never be reported as blocked")
			}
			if out.Provider != websearchdom.ProviderDDG {
				t.Errorf("provider = %q, want the row's engine named even on a failure", out.Provider)
			}
		})
	}
}

// TestEmptyAnswerCarriesNoResultsButSaysSo: a successful search with zero hits is
// StatusEmpty with an explicit list, so the MCP layer can tell the model to
// rephrase instead of giving up or retrying the same words.
func TestEmptyAnswerCarriesNoResultsButSaysSo(t *testing.T) {
	svc := New(&fakeEngine{results: nil}, nil, config.WebSearchConfig{}, nil)
	out, err := svc.Search(context.Background(), websearchdom.SearchInput{AgentID: uuid.New(), Query: "q"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if out.Status != websearchdom.StatusEmpty {
		t.Errorf("status = %q: a search that found nothing must be distinguishable from one that worked", out.Status)
	}
	if out.Results == nil {
		t.Error("results must be an empty list rather than null in the JSON body")
	}
	// Empty is not a failure: no error prose, and the caller still learns which
	// engine was asked.
	if out.Error != "" || out.Provider == "" {
		t.Errorf("got error %q with provider %q, want a bare empty answer", out.Error, out.Provider)
	}
}

func TestMalformedToolCallsAreErrorsNotStatuses(t *testing.T) {
	svc := New(&fakeEngine{results: results(1)}, nil, config.WebSearchConfig{}, nil)
	ctx := context.Background()
	cases := []struct {
		name string
		call func() error
		want error
	}{
		{"search without a query", func() error {
			_, err := svc.Search(ctx, websearchdom.SearchInput{Query: "   "})
			return err
		}, websearchdom.ErrQueryRequired},
		{"fetch without a url", func() error {
			_, err := svc.Fetch(ctx, websearchdom.FetchInput{})
			return err
		}, websearchdom.ErrURLRequired},
		{"save without a url", func() error {
			_, err := svc.Save(ctx, websearchdom.SaveInput{KBID: uuid.New()})
			return err
		}, websearchdom.ErrURLRequired},
		{"save without a knowledge base", func() error {
			_, err := svc.Save(ctx, websearchdom.SaveInput{URL: "https://example.com/a"})
			return err
		}, websearchdom.ErrKBRequired},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := c.call(); !errors.Is(err, c.want) {
				t.Errorf("got %v, want %v", err, c.want)
			}
		})
	}
}

// --- budgets --------------------------------------------------------------------------------

func TestSearchBudgetIsPerAgentAndPerMinute(t *testing.T) {
	stored := row(websearchdom.ProviderDDG)
	stored.SearchPerMinute = 2
	e := &fakeEngine{results: results(2)}
	svc := New(e, &fakeRepo{row: stored}, config.WebSearchConfig{}, nil).WithStore(NewMemoryStore())

	ctx := context.Background()
	first, second := uuid.New(), uuid.New()
	// Distinct words, so a count of engine calls measures the budget rather than
	// the cache: TestIdenticalQueryReachesTheEngineOnce owns the memo.
	for i := 0; i < 2; i++ {
		if out, err := svc.Search(ctx, websearchdom.SearchInput{AgentID: first, Query: "q" + string(rune('a'+i))}); err != nil || out.Status != websearchdom.StatusOK {
			t.Fatalf("call %d for the first agent: %+v, %v", i, out, err)
		}
	}
	out, err := svc.Search(ctx, websearchdom.SearchInput{AgentID: first, Query: "q third"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if out.Status != websearchdom.StatusLimited {
		t.Errorf("status = %q, want limited once the minute's budget is spent", out.Status)
	}
	if !strings.Contains(out.Error, "2") {
		t.Errorf("error = %q, want the number the agent may make", out.Error)
	}
	// One agent's burst must not spend another's budget — the reason the key is
	// per agent while the egress address is shared.
	if out, err := svc.Search(ctx, websearchdom.SearchInput{AgentID: second, Query: "q"}); err != nil || out.Status != websearchdom.StatusOK {
		t.Errorf("a different agent was affected by the first one's burst: %+v, %v", out, err)
	}
	if e.calls != 3 {
		t.Errorf("engine calls = %d, want 3: a refused call must not reach the engine", e.calls)
	}
}

// TestFetchBudgetIsSeparateFromSearch: reading pages and asking questions are
// billed apart, which is why the settings row holds two numbers.
func TestFetchBudgetIsSeparateFromSearch(t *testing.T) {
	stored := row(websearchdom.ProviderDDG)
	stored.FetchPerMinute = 1
	e := &fakeEngine{results: results(3)}
	f := &fakeFetcher{}
	svc := New(e, &fakeRepo{row: stored}, config.WebSearchConfig{}, nil).
		WithStore(NewMemoryStore()).WithPages(f)

	out, err := svc.Search(context.Background(), websearchdom.SearchInput{AgentID: uuid.New(), Query: "q", FetchTop: 3})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if out.Results[0].Page == nil {
		t.Fatal("the first page should have been read")
	}
	if out.Results[1].PageStatus != websearchdom.StatusLimited || out.Results[1].Page != nil {
		t.Errorf("second result = %+v, want the page budget refused and the citation kept", out.Results[1])
	}
	// A page that was not read still leaves the search usable.
	if out.Status != websearchdom.StatusOK || len(out.Results) != 3 {
		t.Errorf("status = %q with %d results, want the whole citation list", out.Status, len(out.Results))
	}
	if len(f.calls) != 1 {
		t.Errorf("fetcher calls = %d, want 1", len(f.calls))
	}
}

func TestFetchTopIsCappedAndPageTextIsBounded(t *testing.T) {
	e := &fakeEngine{results: results(websearchdom.MaxResults)}
	f := &fakeFetcher{pages: map[string]knowledgedom.Page{
		"https://example.com/a": {URL: "https://example.com/a", Title: "A", Text: strings.Repeat("д", websearchdom.MaxPageRunes+500)},
		"https://example.com/b": {URL: "https://example.com/b", Title: "B", Text: "short"},
	}}
	svc := New(e, nil, config.WebSearchConfig{}, nil).WithPages(f)

	out, err := svc.Search(context.Background(), websearchdom.SearchInput{AgentID: uuid.New(), Query: "q", Top: 999, FetchTop: 99})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if e.last.Limit != websearchdom.MaxResults {
		t.Errorf("engine limit = %d, want the cap of %d", e.last.Limit, websearchdom.MaxResults)
	}
	if len(f.calls) != websearchdom.MaxFetchTop {
		t.Errorf("pages fetched = %d, want the cap of %d", len(f.calls), websearchdom.MaxFetchTop)
	}
	page := out.Results[0].Page
	if page == nil {
		t.Fatal("the top hit should carry its page")
	}
	if runes := []rune(page.Text); len(runes) != websearchdom.MaxPageRunes {
		t.Errorf("page text = %d runes, want the ceiling of %d", len(runes), websearchdom.MaxPageRunes)
	}
	if !page.Truncated {
		t.Error("a clipped page must say so, or a model reads a partial page as the whole")
	}
	if out.Results[1].Page.Truncated {
		t.Error("a short page must not be reported as clipped")
	}
}

func TestOneFailedPageDoesNotVoidTheSearch(t *testing.T) {
	e := &fakeEngine{results: results(2)}
	f := &fakeFetcher{err: knowledgedom.ErrSourceUnreachable}
	svc := New(e, nil, config.WebSearchConfig{}, nil).WithPages(f)

	out, err := svc.Search(context.Background(), websearchdom.SearchInput{AgentID: uuid.New(), Query: "q", FetchTop: 2})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if out.Status != websearchdom.StatusOK || len(out.Results) != 2 {
		t.Fatalf("status = %q with %d results, want the citations to survive", out.Status, len(out.Results))
	}
	for i, r := range out.Results {
		if r.Page != nil || r.PageStatus != websearchdom.StatusBlocked {
			t.Errorf("result %d = %+v, want a blocked page and an intact citation", i, r)
		}
	}

	// A deployment with no page reader degrades instead of failing.
	bare := New(&fakeEngine{results: results(1)}, nil, config.WebSearchConfig{}, nil)
	down, err := bare.Search(context.Background(), websearchdom.SearchInput{AgentID: uuid.New(), Query: "q", FetchTop: 1})
	if err != nil {
		t.Fatalf("Search without a reader: %v", err)
	}
	if down.Results[0].PageStatus != websearchdom.StatusNotConfigured {
		t.Errorf("page status = %q, want not_configured", down.Results[0].PageStatus)
	}
}

// --- cache and fallback ----------------------------------------------------------------------

func TestIdenticalQueryReachesTheEngineOnce(t *testing.T) {
	e := &fakeEngine{results: results(2)}
	svc := New(e, nil, config.WebSearchConfig{}, nil)
	agent := uuid.New()
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		out, err := svc.Search(ctx, websearchdom.SearchInput{AgentID: agent, Query: "  OpenStax   Physics "})
		if err != nil || out.Status != websearchdom.StatusOK {
			t.Fatalf("call %d: %+v, %v", i, out, err)
		}
	}
	if e.calls != 1 {
		t.Fatalf("engine calls = %d, want 1: one conversation asks one question", e.calls)
	}
	// What the one engine call was asked, taken before the next call overwrites it.
	first := e.last
	// The same words at another size are another answer, so they are another call.
	if _, err := svc.Search(ctx, websearchdom.SearchInput{AgentID: agent, Query: "OpenStax Physics", Top: 3}); err != nil {
		t.Fatalf("Search: %v", err)
	}
	if e.calls != 2 {
		t.Errorf("engine calls = %d, want 2: top changed what the caller asked for", e.calls)
	}
	// The third way of writing the same question is the third hit on the first
	// entry: the engine has still been asked twice in total, once per answer.
	e.results = results(5)
	cached, err := svc.Search(ctx, websearchdom.SearchInput{AgentID: agent, Query: "openstax physics"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(cached.Results) != 2 || e.calls != 2 {
		t.Errorf("got %d results after %d engine calls, want the memoised pair", len(cached.Results), e.calls)
	}
	// What did reach the engine is the caller's own words, trimmed of surrounding
	// space only: rewriting a model's query puts a second author between the
	// question and the index.
	if first.Text != "OpenStax   Physics" || first.Limit != websearchdom.DefaultResults {
		t.Errorf("the one engine call was %+v, want the caller's words at the default size", first)
	}
}

func TestSavingSettingsDropsTheCachedAnswers(t *testing.T) {
	e := &fakeEngine{results: results(1)}
	repo := &fakeRepo{row: row(websearchdom.ProviderDDG)}
	svc := New(e, repo, config.WebSearchConfig{}, nil)
	ctx := context.Background()
	if _, err := svc.Search(ctx, websearchdom.SearchInput{AgentID: uuid.New(), Query: "q"}); err != nil {
		t.Fatalf("Search: %v", err)
	}
	enabled := true
	in := websearchdom.SettingsInput{Enabled: &enabled, Provider: websearchdom.ProviderSearXNG, SearXNGBaseURL: ptr("http://searxng.corp:8080")}
	if _, err := svc.UpdateSettings(ctx, in, uuid.New()); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	if _, err := svc.Search(ctx, websearchdom.SearchInput{AgentID: uuid.New(), Query: "q"}); err != nil {
		t.Fatalf("Search: %v", err)
	}
	if e.calls != 2 {
		t.Errorf("engine calls = %d, want 2: an administrator who switched engine must not be shown the old engine's answer", e.calls)
	}
}

func TestKeylessFallbackIsOptInAndOnlyOnARefusal(t *testing.T) {
	cases := []struct {
		name      string
		provider  string
		err       error
		fallback  bool
		withCalls int
		want      string
	}{
		{"refusal with the switch on", websearchdom.ProviderYandex, websearchdom.ErrBlocked, true, 1, websearchdom.StatusOK},
		{"refusal with the switch off", websearchdom.ProviderYandex, websearchdom.ErrBlocked, false, 0, websearchdom.StatusBlocked},
		{"an empty answer is not a refusal", websearchdom.ProviderYandex, websearchdom.ErrEmpty, true, 0, websearchdom.StatusEmpty},
		{"a failure is not a refusal", websearchdom.ProviderYandex, errors.New("socket died"), true, 0, websearchdom.StatusFailed},
		{"ddg has nothing to fall back to", websearchdom.ProviderDDG, websearchdom.ErrBlocked, true, 0, websearchdom.StatusBlocked},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			stored := row(c.provider)
			stored.FallbackToDDG = c.fallback
			stored.YandexIndex = "ru"
			e := &fakeEngine{err: c.err, withResults: results(2)}
			svc := New(e, &fakeRepo{row: stored}, config.WebSearchConfig{YandexAPIKey: "k"}, nil)
			out, err := svc.Search(context.Background(), websearchdom.SearchInput{AgentID: uuid.New(), Query: "q"})
			if err != nil {
				t.Fatalf("Search: %v", err)
			}
			if out.Status != c.want {
				t.Errorf("status = %q, want %q", out.Status, c.want)
			}
			if e.withCalls != c.withCalls {
				t.Errorf("fallback calls = %d, want %d", e.withCalls, c.withCalls)
			}
			if c.withCalls == 1 {
				if e.withProvider != websearchdom.ProviderDDG {
					t.Errorf("fallback provider = %q, want the keyless engine", e.withProvider)
				}
				if out.Provider != websearchdom.ProviderDDG {
					t.Errorf("provider = %q: a fallback that spent a different engine's traffic must be visible", out.Provider)
				}
			}
		})
	}
}

// --- web_fetch -------------------------------------------------------------------------------

func TestFetchTool(t *testing.T) {
	agent := uuid.New()
	pages := map[string]knowledgedom.Page{
		"https://example.com/pricing": {URL: "https://example.com/pricing", Title: "Pricing", Text: "the page"},
	}
	svc := New(&fakeEngine{}, nil, config.WebSearchConfig{}, nil).WithPages(&fakeFetcher{pages: pages})

	// The fragment is the caller's, not the page's: the same URL with and without
	// an anchor is one document.
	out, err := svc.Fetch(context.Background(), websearchdom.FetchInput{AgentID: agent, URL: "https://Example.COM/pricing#annual"})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if out.Status != websearchdom.StatusOK || out.Page == nil || out.Page.Text != "the page" {
		t.Fatalf("got %+v", out)
	}
	if out.Page.URL != "https://example.com/pricing" {
		t.Errorf("page url = %q, want the normalised form", out.Page.URL)
	}

	bare := New(&fakeEngine{}, nil, config.WebSearchConfig{}, nil)
	missing, err := bare.Fetch(context.Background(), websearchdom.FetchInput{AgentID: agent, URL: "https://example.com/a"})
	if err != nil || missing.Status != websearchdom.StatusNotConfigured {
		t.Errorf("a stand with no page reader: %+v, %v", missing, err)
	}

	bad := New(&fakeEngine{}, nil, config.WebSearchConfig{}, nil).WithPages(&fakeFetcher{})
	if _, err := bad.Fetch(context.Background(), websearchdom.FetchInput{AgentID: agent, URL: "not a url"}); err == nil {
		t.Error("a URL the reader cannot use must be an error, not a status")
	}
}

// --- save_page_to_knowledge --------------------------------------------------------------------

func TestSaveOnlyIntoABoundKnowledgeBase(t *testing.T) {
	agent, bound, other := uuid.New(), uuid.New(), uuid.New()
	saver := &fakeSaver{changed: true}
	svc := New(&fakeEngine{}, nil, config.WebSearchConfig{}, nil).
		WithKnowledge(saver, &fakeBinder{ids: []uuid.UUID{bound}}).
		WithStore(NewMemoryStore())

	if _, err := svc.Save(context.Background(), websearchdom.SaveInput{AgentID: agent, KBID: other, URL: "https://example.com/a"}); !errors.Is(err, websearchdom.ErrNotBound) {
		t.Fatalf("got %v, want ErrNotBound: a 403 the agent cannot retry around", err)
	}
	if len(saver.urls) != 0 {
		t.Errorf("the ingest ran anyway: %v", saver.urls)
	}

	out, err := svc.Save(context.Background(), websearchdom.SaveInput{AgentID: agent, KBID: bound, URL: "https://Example.COM/a#x"})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if out.Status != websearchdom.StatusOK || out.Document == nil || !out.Changed {
		t.Fatalf("got %+v", out)
	}
	if out.Remaining != 19 {
		t.Errorf("remaining = %d, want the day's budget minus this save", out.Remaining)
	}
	if len(saver.urls) != 1 || saver.urls[0] != "https://example.com/a" {
		t.Errorf("saved %v, want the normalised address", saver.urls)
	}
	if saver.kbIDs[0] != bound {
		t.Error("the save went to another base than the bound one")
	}

	// The budget is spent only when the page became new work.
	saver.changed = false
	again, err := svc.Save(context.Background(), websearchdom.SaveInput{AgentID: agent, KBID: bound, URL: "https://example.com/a"})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if again.Status != websearchdom.StatusOK || again.Changed || again.Remaining != 19 {
		t.Errorf("re-saving a known page: %+v, want no budget spent", again)
	}
}

func TestSaveDailyQuota(t *testing.T) {
	agent, kb := uuid.New(), uuid.New()
	cases := []struct {
		name       string
		savePerDay int
		used       int
		want       string
	}{
		{"zero means no saves at all", 0, 0, websearchdom.StatusLimited},
		{"budget spent", 3, 3, websearchdom.StatusLimited},
		{"budget left", 3, 2, websearchdom.StatusOK},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			stored := row(websearchdom.ProviderDDG)
			stored.SavePerDay = c.savePerDay
			store := NewMemoryStore()
			for i := 0; i < c.used; i++ {
				if err := store.RecordSave(context.Background(), agent); err != nil {
					t.Fatalf("RecordSave: %v", err)
				}
			}
			svc := New(&fakeEngine{}, &fakeRepo{row: stored}, config.WebSearchConfig{}, nil).
				WithKnowledge(&fakeSaver{changed: true}, &fakeBinder{ids: []uuid.UUID{kb}}).
				WithStore(store)
			out, err := svc.Save(context.Background(), websearchdom.SaveInput{AgentID: agent, KBID: kb, URL: "https://example.com/a"})
			if err != nil {
				t.Fatalf("Save: %v", err)
			}
			if out.Status != c.want {
				t.Errorf("status = %q, want %q", out.Status, c.want)
			}
			if out.Status == websearchdom.StatusLimited && out.Remaining != 0 {
				t.Errorf("remaining = %d on a refused save, want 0", out.Remaining)
			}
		})
	}
}

func TestSaveReportsTheIngestFailureAsAStatus(t *testing.T) {
	agent, kb := uuid.New(), uuid.New()
	svc := New(&fakeEngine{}, nil, config.WebSearchConfig{}, nil).
		WithKnowledge(&fakeSaver{err: knowledgedom.ErrSourceInvalid}, &fakeBinder{ids: []uuid.UUID{kb}})
	out, err := svc.Save(context.Background(), websearchdom.SaveInput{AgentID: agent, KBID: kb, URL: "https://example.com/a"})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if out.Status != websearchdom.StatusFailed || out.Document != nil {
		t.Errorf("got %+v, want the page's own failure reported without a document", out)
	}
}

// --- resolver and settings form -----------------------------------------------------------------

func TestSettingsResolveInOrderDatabaseEnvironmentDefault(t *testing.T) {
	env := config.WebSearchConfig{
		Provider: websearchdom.ProviderSearXNG, SearXNGBaseURL: "http://searxng.env:8080",
		SearXNGLanguages: "ru", DDGLocale: "us-en", YandexIndex: "world",
	}
	stored := &websearchdom.Settings{Enabled: true, Provider: websearchdom.ProviderYandex, SearchPerMinute: 5}
	svc := New(&fakeEngine{}, &fakeRepo{row: stored}, env, nil)

	got, err := svc.Settings(context.Background())
	if err != nil {
		t.Fatalf("Settings: %v", err)
	}
	if got.Provider != websearchdom.ProviderYandex {
		t.Errorf("provider = %q: the row outranks the environment", got.Provider)
	}
	if got.SearXNGBaseURL != "http://searxng.env:8080" || got.SearXNGLanguages != "ru" || got.DDGLocale != "us-en" {
		t.Errorf("an empty column should read as the environment's value: %+v", got)
	}
	if got.SearchPerMinute != 5 {
		t.Errorf("search_per_minute = %d, want the stored row's number", got.SearchPerMinute)
	}

	// No row at all: a fresh installation follows its .env.
	fresh := New(&fakeEngine{}, &fakeRepo{}, env, nil)
	if got, err := fresh.Settings(context.Background()); err != nil || got.Provider != websearchdom.ProviderSearXNG {
		t.Errorf("with no row: %+v, %v; want the environment's provider", got, err)
	}
	// Neither row nor environment: DuckDuckGo, so the tools work on first boot.
	bare := New(&fakeEngine{}, &fakeRepo{}, config.WebSearchConfig{}, nil)
	if got, err := bare.Settings(context.Background()); err != nil || got.Provider != websearchdom.ProviderDDG {
		t.Errorf("with nothing configured: %+v, %v; want the keyless default", got, err)
	}
}

// TestStoredKeyNeedsTheEncryptionKey: a stand that lost ENCRYPTION_KEY has a broken
// installation, and saying "not configured" would send the administrator looking at
// the wrong form.
func TestStoredKeyNeedsTheEncryptionKey(t *testing.T) {
	stored := row(websearchdom.ProviderYandex)
	sealed := "ciphertext-without-a-key"
	stored.APIKeyCiphertext = &sealed
	svc := New(&fakeEngine{}, &fakeRepo{row: stored}, config.WebSearchConfig{}, nil)

	_, _, err := svc.resolve(context.Background())
	if !errors.Is(err, websearchdom.ErrNotConfigured) || !strings.Contains(err.Error(), "ENCRYPTION_KEY") {
		t.Fatalf("got %v, want ErrNotConfigured naming the missing key", err)
	}
	// The tool still answers in its own body: a model told "the provider is not
	// configured" tells the human, while a 500 from a tool is silently dropped.
	out, err := svc.Search(context.Background(), websearchdom.SearchInput{AgentID: uuid.New(), Query: "q"})
	if err != nil {
		t.Fatalf("Search must not fail on a stand it can diagnose: %v", err)
	}
	if out.Status != websearchdom.StatusNotConfigured || !strings.Contains(out.Error, "ENCRYPTION_KEY") {
		t.Errorf("got %+v, want not_configured naming the missing key", out)
	}
	if _, err := svc.Fetch(context.Background(), websearchdom.FetchInput{AgentID: uuid.New(), URL: "https://example.com/a"}); err != nil {
		t.Errorf("Fetch: %v", err)
	}
	if _, err := svc.Save(context.Background(), websearchdom.SaveInput{AgentID: uuid.New(), KBID: uuid.New(), URL: "https://example.com/a"}); err != nil {
		t.Errorf("Save: %v", err)
	}
	// The settings page still renders, because that is where the fix is typed.
	form, err := svc.Settings(context.Background())
	if err != nil || !form.APIKeySet {
		t.Errorf("got %+v, %v; want the form to open and say a key is stored", form, err)
	}
	probe, err := svc.TestSettings(context.Background(), websearchdom.SettingsInput{})
	if err != nil || probe.OK || !strings.Contains(probe.Detail, "ENCRYPTION_KEY") {
		t.Errorf("got %+v, %v; want the probe to report the unopenable key", probe, err)
	}
}

func TestSettingsNeverCarryTheKey(t *testing.T) {
	stored := row(websearchdom.ProviderYandex)
	sealed := "top-secret-ciphertext"
	stored.APIKeyCiphertext = &sealed
	svc := New(&fakeEngine{}, &fakeRepo{row: stored}, config.WebSearchConfig{}, nil)

	got, err := svc.Settings(context.Background())
	if err != nil {
		t.Fatalf("Settings: %v", err)
	}
	if got.APIKeyCiphertext != nil {
		t.Error("the ciphertext reached the settings value that the handler renders")
	}
	if !got.APIKeySet || !got.HasAPIKey() {
		t.Error("the form needs to know a key is stored without being shown it")
	}
}

func TestUpdateSettingsRefusesAFormThatCannotWork(t *testing.T) {
	base := row(websearchdom.ProviderDDG)
	cases := []struct {
		name string
		in   websearchdom.SettingsInput
	}{
		{"an unknown provider", websearchdom.SettingsInput{Provider: "google"}},
		{"a search rate above the ceiling", websearchdom.SettingsInput{Provider: "ddg", SearchPerMinute: ptrInt(500)}},
		{"a search rate below one", websearchdom.SettingsInput{Provider: "ddg", SearchPerMinute: ptrInt(0)}},
		{"a save quota above the ceiling", websearchdom.SettingsInput{Provider: "ddg", SavePerDay: ptrInt(9999)}},
		{"searxng with no address", websearchdom.SettingsInput{Provider: websearchdom.ProviderSearXNG}},
		{"searxng with a pasted results URL", websearchdom.SettingsInput{
			Provider: websearchdom.ProviderSearXNG, SearXNGBaseURL: ptr("http://searxng.corp/search?q=hello")}},
		{"searxng with a non-address", websearchdom.SettingsInput{
			Provider: websearchdom.ProviderSearXNG, SearXNGBaseURL: ptr("searxng not a url")}},
		{"yandex with no key anywhere", websearchdom.SettingsInput{Provider: websearchdom.ProviderYandex, APIKey: ptr("")}},
		{"a locale that is not a token", websearchdom.SettingsInput{Provider: "ddg", DDGLocale: ptr("ru; DROP")}},
		{"a language list that is not codes", websearchdom.SettingsInput{Provider: "ddg", SearXNGLanguages: ptr("все!")}},
		{"an index outside the three", websearchdom.SettingsInput{Provider: "ddg", YandexIndex: "de"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			repo := &fakeRepo{row: base}
			svc := New(&fakeEngine{}, repo, config.WebSearchConfig{}, nil)
			if _, err := svc.UpdateSettings(context.Background(), c.in, uuid.New()); !errors.Is(err, websearchdom.ErrInvalidInput) {
				t.Errorf("got %v, want ErrInvalidInput so the route answers 400", err)
			}
			if repo.saved != nil {
				t.Error("an invalid form was stored anyway")
			}
		})
	}
}

func TestUpdateSettingsStoresTheRowAndSealsTheKey(t *testing.T) {
	repo := &fakeRepo{row: row(websearchdom.ProviderDDG)}
	svc := New(&fakeEngine{}, repo, config.WebSearchConfig{}, nil)
	enabled := false
	languages := "ru,en"
	in := websearchdom.SettingsInput{
		Enabled: &enabled, Provider: websearchdom.ProviderSearXNG,
		SearXNGBaseURL: ptr(" http://searxng.corp:8080/ "), SearXNGLanguages: &languages,
	}
	got, err := svc.UpdateSettings(context.Background(), in, uuid.New())
	if err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	if repo.saved == nil {
		t.Fatal("nothing was stored")
	}
	if repo.saved.SearXNGBaseURL != "http://searxng.corp:8080/" {
		t.Errorf("stored base url = %q, want the trimmed value", repo.saved.SearXNGBaseURL)
	}
	if repo.saved.UpdatedBy == nil {
		t.Error("the row must record who changed it")
	}
	// The deployment switch is stored, and the environment cannot raise it back.
	if got.Enabled {
		t.Error("the form switched web access off and the answer says it is on")
	}
}

func TestStoringAKeyNeedsAnEncryptor(t *testing.T) {
	repo := &fakeRepo{row: row(websearchdom.ProviderDDG)}
	svc := New(&fakeEngine{}, repo, config.WebSearchConfig{}, nil)
	if _, err := svc.UpdateSettings(context.Background(), websearchdom.SettingsInput{
		Provider: websearchdom.ProviderYandex, APIKey: ptr("yandex-key"), YandexFolderID: ptr("f"),
	}, uuid.New()); !errors.Is(err, websearchdom.ErrInvalidInput) {
		t.Errorf("got %v, want a refusal to store a key this instance cannot read", err)
	}
	if repo.saved != nil {
		t.Error("a key that could not be sealed was stored anyway")
	}
}

// TestProbeReportsAnEngineRefusalAsAValue: the settings page has to show what the
// engine said rather than failing the request, because the administrator's next
// move depends on which of the two it was.
func TestProbeReportsAnEngineRefusalAsAValue(t *testing.T) {
	e := &fakeEngine{err: websearchdom.ErrBlocked, results: results(1)}
	svc := New(e, &fakeRepo{row: row(websearchdom.ProviderDDG)}, config.WebSearchConfig{}, nil)
	res, err := svc.TestSettings(context.Background(), websearchdom.SettingsInput{Provider: websearchdom.ProviderDDG})
	if err != nil {
		t.Fatalf("TestSettings: %v", err)
	}
	if res.OK || res.Status != websearchdom.StatusBlocked {
		t.Errorf("got %+v, want the refusal relayed with its status", res)
	}
	if res.LatencyMS < 0 {
		t.Errorf("latency = %d", res.LatencyMS)
	}

	ok, err := New(&fakeEngine{results: results(3)}, &fakeRepo{row: row(websearchdom.ProviderDDG)}, config.WebSearchConfig{}, nil).
		TestSettings(context.Background(), websearchdom.SettingsInput{})
	if err != nil || !ok.OK || !strings.Contains(ok.Detail, "3 result") {
		t.Errorf("a working engine: %+v, %v", ok, err)
	}
}

func ptr[T any](v T) *T { return &v }

func ptrInt(v int) *int { return &v }
