package chatloop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/acp"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/agent"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/ragclient"
)

// fakeSearcher stands in for *ragclient.Client. It records what it was asked
// so a test can assert the search ran for this turn's agent, message and top-K
// — and that it did not run at all when the mode is off.
type fakeSearcher struct {
	fragments []ragclient.Fragment
	err       error
	calls     int

	gotAgentID uuid.UUID
	gotQuery   string
	gotTopK    int
}

func (f *fakeSearcher) Search(_ context.Context, agentID uuid.UUID, query string, topK int) ([]ragclient.Fragment, error) {
	f.calls++
	f.gotAgentID = agentID
	f.gotQuery = query
	f.gotTopK = topK
	return f.fragments, f.err
}

// runnerWithRetrieval builds a Runner whose only service dependency is the
// knowledge searcher.
func runnerWithRetrieval(t *testing.T, provider Provider, searcher RAGSearcher) (*Runner, string) {
	t.Helper()
	encryptedKey, encryptor := encryptedTestKey(t)
	r := New(fakeHistory{}, Options{Encryptor: encryptor, Retrieval: searcher}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	r.providerFactory = func(string) Provider { return provider }
	r.openTools = func(context.Context, agent.Config, agent.Trigger) Toolset { return &fakeToolset{} }
	return r, encryptedKey
}

func TestRenderSourcesIsEmptyWithoutFragments(t *testing.T) {
	if got := renderSources(nil); got != "" {
		t.Fatalf("renderSources(nil) = %q, want empty", got)
	}
}

func TestRenderSourcesNumbersCitationsAndNamesTheirOrigin(t *testing.T) {
	section := renderSources([]ragclient.Fragment{
		{
			KBName:     "Engineering Handbook",
			SourceName: "deploys.md",
			SourceURL:  "https://example.test/deploys",
			Heading:    "Friday releases",
			Content:    "Deploys run on Fridays.",
		},
		{KBName: "Architecture", SourceName: "rag.md", Content: "The reader role is SELECT-only."},
	})

	for _, want := range []string{
		"[1] Engineering Handbook / deploys.md (https://example.test/deploys)",
		"Friday releases",
		"Deploys run on Fridays.",
		"[2] Architecture / rag.md",
		"The reader role is SELECT-only.",
		"outranks them",
	} {
		if !strings.Contains(section, want) {
			t.Fatalf("section is missing %q:\n%s", want, section)
		}
	}
}

func TestRenderSourcesStopsAtTheCharBudget(t *testing.T) {
	big := strings.Repeat("x", sourceFragmentCharBudget*2)
	section := renderSources([]ragclient.Fragment{
		{Content: big},
		{Content: big},
		{Content: big},
		{Content: "this one no longer fits"},
	})
	if strings.Contains(section, "this one no longer fits") {
		t.Fatalf("section exceeded the char budget:\n%s", section)
	}
}

func TestRunSearchesKnowledgeInAutoMode(t *testing.T) {
	provider := &scriptedProvider{responses: []scriptedResponse{{text: "Fridays [1]."}}}
	searcher := &fakeSearcher{fragments: []ragclient.Fragment{{
		KBName:     "Engineering Handbook",
		SourceName: "deploys.md",
		Content:    "Deploys run on Fridays.",
		Score:      0.91,
	}}}
	runner, key := runnerWithRetrieval(t, provider, searcher)

	cfg := chatConfig(key)
	cfg.RagMode = agent.RagModeAuto
	trigger := chatTrigger()
	trigger.Message = "When do deploys run?"

	if _, err := runner.Run(context.Background(), cfg, trigger, func(acp.Event) {}, func() {}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// The search runs once, for this turn's agent and message, with the
	// spec's default top-K.
	if searcher.calls != 1 {
		t.Fatalf("searched %d times, want once", searcher.calls)
	}
	if searcher.gotAgentID != cfg.ID {
		t.Fatalf("searched for agent %s, want %s", searcher.gotAgentID, cfg.ID)
	}
	if searcher.gotQuery != trigger.Message {
		t.Fatalf("search query = %q, want this turn's message", searcher.gotQuery)
	}
	if searcher.gotTopK != sourceTopK {
		t.Fatalf("search top_k = %d, want %d", searcher.gotTopK, sourceTopK)
	}

	system := provider.lastRequest().System
	for _, want := range []string{"## Sources", "Deploys run on Fridays.", "[1] Engineering Handbook / deploys.md"} {
		if !strings.Contains(system, want) {
			t.Fatalf("system prompt is missing %q:\n%s", want, system)
		}
	}
}

func TestRunSkipsKnowledgeSearchWhenModeIsOff(t *testing.T) {
	provider := &scriptedProvider{responses: []scriptedResponse{{text: "ok"}}}
	searcher := &fakeSearcher{fragments: []ragclient.Fragment{{Content: "Deploys run on Fridays."}}}
	runner, key := runnerWithRetrieval(t, provider, searcher)

	cfg := chatConfig(key) // RagMode "" — an agent that never opted in.
	var events []collectedEvent
	if _, err := runner.Run(context.Background(), cfg, chatTrigger(), collect(&events), func() {}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if searcher.calls != 0 {
		t.Fatalf("searched %d times with the mode off, want 0", searcher.calls)
	}
	if strings.Contains(provider.lastRequest().System, "## Sources") {
		t.Fatal("the Sources section must not appear when the mode is off")
	}
	for _, e := range events {
		if e.kind == string(acp.UpdateRAGSources) {
			t.Fatalf("emitted a %s event with the mode off", e.kind)
		}
	}
}

func TestRunSurvivesAFailedKnowledgeSearch(t *testing.T) {
	provider := &scriptedProvider{responses: []scriptedResponse{{text: "still fine"}}}
	searcher := &fakeSearcher{err: errors.New("kb_reader: connection refused")}
	runner, key := runnerWithRetrieval(t, provider, searcher)

	cfg := chatConfig(key)
	cfg.RagMode = agent.RagModeAuto
	var events []collectedEvent
	if _, err := runner.Run(context.Background(), cfg, chatTrigger(), collect(&events), func() {}); err != nil {
		t.Fatalf("a failed search must not fail the turn: %v", err)
	}
	if !strings.Contains(provider.lastRequest().System, "Be terse.") {
		t.Fatal("the persona is still in the prompt after a failed search")
	}
	if got := textsOf(events, string(acp.UpdateAgentMessageChunk)); !strings.Contains(strings.Join(got, ""), "still fine") {
		t.Fatalf("reply = %q, want the model's answer", got)
	}
}

func TestRunEmitsRAGSourcesNumberedLikeThePrompt(t *testing.T) {
	provider := &scriptedProvider{responses: []scriptedResponse{{text: "Fridays [1]."}}}
	searcher := &fakeSearcher{fragments: []ragclient.Fragment{
		{
			ChunkID:    "chunk-1",
			DocumentID: "doc-1",
			KBID:       "kb-1",
			KBName:     "Engineering Handbook",
			SourceName: "deploys.md",
			SourceURL:  "https://example.test/deploys",
			Heading:    "Friday releases",
			ChunkIndex: 3,
			Score:      0.91,
			Content:    "  Deploys run on Fridays.  ",
		},
		{ChunkID: "blank", Content: "   "}, // dropped: nothing to cite
		{ChunkID: "chunk-2", SourceName: "rag.md", Score: 0.42, Content: "The reader role is SELECT-only."},
	}}
	runner, key := runnerWithRetrieval(t, provider, searcher)

	cfg := chatConfig(key)
	cfg.RagMode = agent.RagModeAuto
	trigger := chatTrigger()
	trigger.Message = "  When do deploys run?  "

	var events []collectedEvent
	if _, err := runner.Run(context.Background(), cfg, trigger, collect(&events), func() {}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Exactly one sources event, and it precedes the first reply chunk so the
	// thread can render the block above the answer.
	sourcesAt, replyAt := -1, -1
	for i, e := range events {
		switch e.kind {
		case string(acp.UpdateRAGSources):
			if sourcesAt == -1 {
				sourcesAt = i
			}
		case string(acp.UpdateAgentMessageChunk):
			if replyAt == -1 {
				replyAt = i
			}
		}
	}
	if sourcesAt == -1 {
		t.Fatal("no rag_sources event was emitted")
	}
	if counts := len(textsOf(events, string(acp.UpdateRAGSources))); counts != 1 {
		t.Fatalf("emitted %d rag_sources events, want 1", counts)
	}
	if replyAt != -1 && sourcesAt > replyAt {
		t.Fatal("rag_sources was emitted after the reply began")
	}

	var payload RAGSourcesEvent
	raw, _ := json.Marshal(events[sourcesAt].raw)
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("decode rag_sources: %v", err)
	}
	if payload.Query != "When do deploys run?" {
		t.Fatalf("query = %q, want the trimmed user message", payload.Query)
	}
	if len(payload.Fragments) != 2 {
		t.Fatalf("got %d fragments, want the 2 non-empty ones", len(payload.Fragments))
	}
	first := payload.Fragments[0]
	if first.Index != 1 || first.ChunkID != "chunk-1" || first.DocumentID != "doc-1" || first.KBID != "kb-1" {
		t.Fatalf("first fragment lost its identity: %+v", first)
	}
	if first.KBName != "Engineering Handbook" || first.SourceName != "deploys.md" || first.Heading != "Friday releases" {
		t.Fatalf("first fragment lost its citation labels: %+v", first)
	}
	if first.ChunkIndex != 3 || first.Score != 0.91 || first.SourceURL != "https://example.test/deploys" {
		t.Fatalf("first fragment lost its score or location: %+v", first)
	}
	if first.Content != "Deploys run on Fridays." {
		t.Fatalf("first fragment content = %q, want it trimmed", first.Content)
	}
	if second := payload.Fragments[1]; second.Index != 2 || second.ChunkID != "chunk-2" {
		t.Fatalf("second fragment = %+v, want the surviving passage renumbered to 2", second)
	}

	// The numbers in the event are the numbers the model was told to cite.
	if !strings.Contains(provider.lastRequest().System, "[1] Engineering Handbook / deploys.md") ||
		!strings.Contains(provider.lastRequest().System, "[2] knowledge base / rag.md") {
		t.Fatalf("prompt numbering disagrees with the event:\n%s", provider.lastRequest().System)
	}
}

func TestRunEmitsNoSourcesEventWhenNothingWasFound(t *testing.T) {
	provider := &scriptedProvider{responses: []scriptedResponse{{text: "No idea."}}}
	searcher := &fakeSearcher{} // a search that found nothing
	runner, key := runnerWithRetrieval(t, provider, searcher)

	cfg := chatConfig(key)
	cfg.RagMode = agent.RagModeAuto
	var events []collectedEvent
	if _, err := runner.Run(context.Background(), cfg, chatTrigger(), collect(&events), func() {}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := textsOf(events, string(acp.UpdateRAGSources)); len(got) != 0 {
		t.Fatalf("emitted %d rag_sources events for an empty search, want 0", len(got))
	}
}

func TestRunSkipsKnowledgeSearchWithoutAnEmptyMessage(t *testing.T) {
	provider := &scriptedProvider{responses: []scriptedResponse{{text: "ok"}}}
	searcher := &fakeSearcher{}
	runner, key := runnerWithRetrieval(t, provider, searcher)

	cfg := chatConfig(key)
	cfg.RagMode = agent.RagModeAuto
	trigger := chatTrigger()
	trigger.Message = "   "
	if _, err := runner.Run(context.Background(), cfg, trigger, func(acp.Event) {}, func() {}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if searcher.calls != 0 {
		t.Fatalf("searched %d times for a blank message, want 0", searcher.calls)
	}
}
