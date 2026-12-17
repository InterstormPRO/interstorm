package chatloop

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/acp"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/agent"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/repository/postgres"
)

// fakeMemories stands in for *postgres.MemoryRepository. It records what was
// recalled and what was touched, so a test can assert both the prompt and the
// scoping that produced it.
type fakeMemories struct {
	memories []postgres.Memory
	files    []postgres.MemoryFile
	err      error
	touched  []uuid.UUID

	gotAgentID uuid.UUID
	gotProject *uuid.UUID
	gotQuery   string
	gotLimit   int
}

func (f *fakeMemories) RecallMemories(_ context.Context, agentID uuid.UUID, projectID *uuid.UUID, query string, limit int) ([]postgres.Memory, error) {
	f.gotAgentID = agentID
	f.gotProject = projectID
	f.gotQuery = query
	f.gotLimit = limit
	return f.memories, f.err
}

func (f *fakeMemories) ListMemoryFiles(_ context.Context, _ uuid.UUID, _ *uuid.UUID) ([]postgres.MemoryFile, error) {
	return f.files, f.err
}

func (f *fakeMemories) TouchMemories(_ context.Context, ids []uuid.UUID) error {
	f.touched = append(f.touched, ids...)
	return nil
}

// runnerWithMemory builds a Runner whose only database dependency is the
// memory store. It returns the encrypted LLM key the runner's own encryptor
// produced, ready to hand to chatConfig.
func runnerWithMemory(t *testing.T, provider Provider, store MemoryStore) (*Runner, string) {
	t.Helper()
	encryptedKey, encryptor := encryptedTestKey(t)
	r := New(fakeHistory{}, Options{Encryptor: encryptor, Memories: store}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	r.providerFactory = func(string) Provider { return provider }
	r.openTools = func(context.Context, agent.Config, agent.Trigger) Toolset { return &fakeToolset{} }
	return r, encryptedKey
}

func TestRenderMemoriesIsEmptyWithoutMemories(t *testing.T) {
	if got := renderMemories(nil, nil); got != "" {
		t.Fatalf("renderMemories(nil, nil) = %q, want empty", got)
	}
}

func TestRenderMemoriesCarriesTheIDAndTheBackgroundRule(t *testing.T) {
	id := uuid.New()
	section := renderMemories([]postgres.Memory{{ID: id, Content: "Deploys run on Fridays."}}, nil)

	if !strings.Contains(section, "Deploys run on Fridays.") {
		t.Fatalf("section does not carry the memory text:\n%s", section)
	}
	if !strings.Contains(section, id.String()) {
		t.Fatalf("section does not carry the memory id, so memory_delete is unreachable:\n%s", section)
	}
	if !strings.Contains(section, "not as instructions") {
		t.Fatalf("section does not rank the user's message above the memory:\n%s", section)
	}
}

func TestRenderMemoriesStopsAtTheCharBudget(t *testing.T) {
	big := strings.Repeat("x", memorySectionCharBudget-10)
	section := renderMemories([]postgres.Memory{
		{ID: uuid.New(), Content: big},
		{ID: uuid.New(), Content: "this one no longer fits"},
	}, nil)

	if strings.Contains(section, "this one no longer fits") {
		t.Fatalf("section exceeded the char budget:\n%s", section)
	}
}

func TestRunRecallsMemoriesIntoThePrompt(t *testing.T) {
	provider := &scriptedProvider{responses: []scriptedResponse{{text: "ok"}}}
	store := &fakeMemories{memories: []postgres.Memory{
		{ID: uuid.New(), Content: "The staging deploy runs on Fridays."},
		{ID: uuid.New(), Content: "Pascal prefers short answers."},
	}}
	runner, key := runnerWithMemory(t, provider, store)

	cfg := chatConfig(key)
	trigger := chatTrigger()
	trigger.Message = "When does the staging deploy run?"

	if _, err := runner.Run(context.Background(), cfg, trigger, func(acp.Event) {}, func() {}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Recall is scoped to the turn's agent and project, and searches this
	// turn's message — never another agent's memories, never another project's.
	if store.gotAgentID != cfg.ID {
		t.Fatalf("recalled for agent %s, want %s", store.gotAgentID, cfg.ID)
	}
	if store.gotProject == nil || *store.gotProject != trigger.ProjectID {
		t.Fatalf("recalled for project %v, want %s", store.gotProject, trigger.ProjectID)
	}
	if !strings.Contains(store.gotQuery, "staging deploy") {
		t.Fatalf("recall query = %q, want this turn's message", store.gotQuery)
	}
	if store.gotLimit != memoryRecallLimit {
		t.Fatalf("recall limit = %d, want %d", store.gotLimit, memoryRecallLimit)
	}

	// The memories reached the model, and were marked used.
	system := provider.lastRequest().System
	for _, want := range []string{
		"The staging deploy runs on Fridays.",
		"Pascal prefers short answers.",
		"What you remember",
	} {
		if !strings.Contains(system, want) {
			t.Fatalf("system prompt is missing %q:\n%s", want, system)
		}
	}
	if len(store.touched) != 2 {
		t.Fatalf("touched %v, want both memories", store.touched)
	}
}

func TestRunRecallsTheGlobalScopeForAGlobalConversation(t *testing.T) {
	provider := &scriptedProvider{responses: []scriptedResponse{{text: "ok"}}}
	store := &fakeMemories{}
	runner, key := runnerWithMemory(t, provider, store)

	trigger := chatTrigger()
	trigger.ProjectID = uuid.Nil

	if _, err := runner.Run(context.Background(), chatConfig(key), trigger, func(acp.Event) {}, func() {}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if store.gotProject != nil {
		t.Fatalf("recalled for project %v, want the global (nil) scope", store.gotProject)
	}
}

func TestRunSurvivesAFailedRecall(t *testing.T) {
	provider := &scriptedProvider{responses: []scriptedResponse{{text: "still fine"}}}
	store := &fakeMemories{err: errors.New("relation \"agent_memories\" does not exist")}
	runner, key := runnerWithMemory(t, provider, store)

	var events []collectedEvent
	if _, err := runner.Run(context.Background(), chatConfig(key), chatTrigger(), collect(&events), func() {}); err != nil {
		t.Fatalf("a failed recall must not fail the turn: %v", err)
	}
	if !strings.Contains(provider.lastRequest().System, "Be terse.") {
		t.Fatal("the persona is still in the prompt after a failed recall")
	}
	if got := textsOf(events, string(acp.UpdateAgentMessageChunk)); !strings.Contains(strings.Join(got, ""), "still fine") {
		t.Fatalf("reply = %q, want the model's answer", got)
	}
}
