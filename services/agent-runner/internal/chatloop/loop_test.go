package chatloop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/acp"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/agent"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/repository/postgres"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/secret"
)

// The loop's own tests drive Run with a scripted provider and a fake
// toolset, which is exactly the "mock-провайдер" the spec asks for: no HTTP
// and no database are involved, so each scenario states only what the model
// said and what the tool answered.

// ─── fixtures ───────────────────────────────────────────────────────────────

type fakeHistory struct {
	messages []postgres.ConversationMessage
	err      error
}

func (f fakeHistory) RecentMessages(context.Context, uuid.UUID, int) ([]postgres.ConversationMessage, error) {
	return f.messages, f.err
}

// scriptedResponse is one provider round-trip's canned answer.
type scriptedResponse struct {
	text      string
	toolCalls []ToolCall
	stop      string
	in, out   int64
	err       error
	// block makes Stream wait for cancellation and return ctx.Err(),
	// standing in for a provider that is still working when the user hits
	// stop.
	block bool
}

type scriptedProvider struct {
	mu        sync.Mutex
	responses []scriptedResponse
	requests  []Request
	calls     int
}

func (p *scriptedProvider) Stream(ctx context.Context, req Request, onText func(string)) (StreamResult, error) {
	p.mu.Lock()
	p.requests = append(p.requests, req)
	p.calls++
	var res scriptedResponse
	if len(p.responses) > 0 {
		res = p.responses[0]
		p.responses = p.responses[1:]
	}
	p.mu.Unlock()

	if res.block {
		<-ctx.Done()
		return StreamResult{}, ctx.Err()
	}
	if res.err != nil {
		return StreamResult{}, res.err
	}
	if res.text != "" && onText != nil {
		onText(res.text)
	}
	stop := res.stop
	if stop == "" {
		if len(res.toolCalls) > 0 {
			stop = "tool_calls"
		} else {
			stop = "end_turn"
		}
	}
	return StreamResult{
		Text:         res.text,
		ToolCalls:    res.toolCalls,
		StopReason:   stop,
		InputTokens:  res.in,
		OutputTokens: res.out,
	}, nil
}

func (p *scriptedProvider) requestCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func (p *scriptedProvider) lastRequest() Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.requests[len(p.requests)-1]
}

type toolCallRecord struct {
	name string
	args string
}

type fakeToolset struct {
	specs  []ToolSpec
	result string
	err    error
	closed bool
	calls  []toolCallRecord
}

func (t *fakeToolset) Specs() []ToolSpec { return t.specs }

func (t *fakeToolset) Call(_ context.Context, name string, args json.RawMessage) (string, error) {
	t.calls = append(t.calls, toolCallRecord{name: name, args: string(args)})
	if t.err != nil {
		return "", t.err
	}
	return t.result, nil
}

func (t *fakeToolset) Close() { t.closed = true }

// chatConfig is a minimal agent_type=chat agent, with the encrypted key
// supplied by the caller's encryptor.
func chatConfig(encryptedKey string) agent.Config {
	return agent.Config{
		ID:              uuid.New(),
		Name:            "Quick",
		Handle:          "quick",
		AgentType:       agent.AgentTypeChat,
		LLMProvider:     "openai",
		LLMModel:        "gpt-4o-mini",
		LLMAPIKeySecret: encryptedKey,
		SystemPrompt:    "Be terse.",
	}
}

func chatTrigger() agent.Trigger {
	return agent.Trigger{
		ConversationID: uuid.New(),
		ProjectID:      uuid.New(),
		AgentID:        uuid.New(),
		TriggerType:    agent.TriggerChatMessage,
		Message:        "Hello there",
	}
}

// encryptedTestKey builds an encryptor and returns an encrypted "sk-test".
func encryptedTestKey(t *testing.T) (string, *secret.Encryptor) {
	t.Helper()
	encryptor, err := secret.NewEncryptor(make([]byte, 32))
	if err != nil {
		t.Fatalf("build encryptor: %v", err)
	}
	key, err := encryptor.Encrypt("sk-test")
	if err != nil {
		t.Fatalf("encrypt key: %v", err)
	}
	return key, encryptor
}

// runnerFor builds a Runner over the given fakes, using key's encryptor.
func runnerFor(t *testing.T, encryptor *secret.Encryptor, provider Provider, tools Toolset, history []postgres.ConversationMessage) *Runner {
	t.Helper()
	r := New(fakeHistory{messages: history}, Options{Encryptor: encryptor}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	r.providerFactory = func(string) Provider { return provider }
	r.openTools = func(context.Context, agent.Config, agent.Trigger) Toolset { return tools }
	return r
}

// collectedEvent is one acp.Event the loop emitted, decoded for assertions.
type collectedEvent struct {
	kind string
	text string
	raw  map[string]any
}

func collect(events *[]collectedEvent) func(acp.Event) {
	return func(e acp.Event) {
		item := collectedEvent{kind: string(e.Kind)}
		var payload map[string]any
		_ = json.Unmarshal(e.Raw, &payload)
		item.raw = payload
		if content, ok := payload["content"].(map[string]any); ok {
			if text, ok := content["text"].(string); ok {
				item.text = text
			}
		}
		*events = append(*events, item)
	}
}

func textsOf(events []collectedEvent, kind string) []string {
	var out []string
	for _, e := range events {
		if e.kind == kind {
			out = append(out, e.text)
		}
	}
	return out
}

// ─── scenarios ──────────────────────────────────────────────────────────────

func TestRunSimpleReply(t *testing.T) {
	key, encryptor := encryptedTestKey(t)
	provider := &scriptedProvider{responses: []scriptedResponse{{text: "Hi! How can I help?", in: 12, out: 7}}}
	tools := &fakeToolset{}
	r := runnerFor(t, encryptor, provider, tools, nil)

	var events []collectedEvent
	res, err := r.Run(context.Background(), chatConfig(key), chatTrigger(), collect(&events), nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if got := textsOf(events, string(acp.UpdateAgentMessageChunk)); len(got) != 1 || got[0] != "Hi! How can I help?" {
		t.Fatalf("agent_message_chunk events = %#v, want the reply", got)
	}
	if res.StopReason != "end_turn" {
		t.Fatalf("stop reason = %q, want end_turn", res.StopReason)
	}
	if res.Usage == nil || res.Usage.TotalTokens != 19 {
		t.Fatalf("usage = %#v, want 19 total tokens", res.Usage)
	}
	if !tools.closed {
		t.Fatal("the toolset was not closed when the turn ended")
	}
	if provider.requestCount() != 1 {
		t.Fatalf("provider calls = %d, want 1", provider.requestCount())
	}
	req := provider.lastRequest()
	if req.Model != "gpt-4o-mini" || req.APIKey != "sk-test" {
		t.Fatalf("request model/key = %q/%q, want the agent's own", req.Model, req.APIKey)
	}
	if !strings.Contains(req.System, "Be terse.") {
		t.Fatalf("system prompt = %q, want the agent's persona", req.System)
	}
	if last := req.Messages[len(req.Messages)-1]; last.Role != roleUser || last.Text != "Hello there" {
		t.Fatalf("last message = %#v, want this turn's user message", last)
	}
}

func TestRunOneToolCall(t *testing.T) {
	key, encryptor := encryptedTestKey(t)
	provider := &scriptedProvider{responses: []scriptedResponse{
		{
			toolCalls: []ToolCall{{ID: "call-1", Name: "echo", Arguments: json.RawMessage(`{"value":"ping"}`)}},
			in:        20, out: 5,
		},
		{text: "The tool said ping.", in: 30, out: 6},
	}}
	tools := &fakeToolset{
		specs:  []ToolSpec{{Name: "echo", Description: "repeat", InputSchema: json.RawMessage(`{"type":"object"}`)}},
		result: "ping",
	}
	r := runnerFor(t, encryptor, provider, tools, nil)

	var events []collectedEvent
	res, err := r.Run(context.Background(), chatConfig(key), chatTrigger(), collect(&events), nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if len(tools.calls) != 1 || tools.calls[0].name != "echo" || tools.calls[0].args != `{"value":"ping"}` {
		t.Fatalf("tool calls = %#v, want one echo call", tools.calls)
	}
	// Both the announce and the completion must reach the transcript — the
	// frontend renders the pair as one tool-call row.
	if got := events[0]; got.kind != string(acp.UpdateToolCall) || got.raw["toolCallId"] != "call-1" {
		t.Fatalf("first event = %#v, want a tool_call for call-1", got)
	}
	if got := textsOf(events, string(acp.UpdateAgentMessageChunk)); len(got) != 1 || got[0] != "The tool said ping." {
		t.Fatalf("agent_message_chunk events = %#v", got)
	}
	var update map[string]any
	for _, e := range events {
		if e.kind == string(acp.UpdateToolCallUpdate) {
			update = e.raw
		}
	}
	if update == nil || update["status"] != "completed" {
		t.Fatalf("tool_call_update = %#v, want status completed", update)
	}
	// The second request must carry the assistant's tool call and the
	// tool's own result back to the model.
	req := provider.lastRequest()
	if len(req.Messages) != 3 {
		t.Fatalf("second request has %d messages, want 3 (user, assistant, tool)", len(req.Messages))
	}
	if req.Messages[1].Role != roleAssistant || len(req.Messages[1].ToolCalls) != 1 {
		t.Fatalf("assistant message = %#v, want the requested tool call", req.Messages[1])
	}
	if req.Messages[2].Role != roleTool || req.Messages[2].ToolCallID != "call-1" || req.Messages[2].Text != "ping" {
		t.Fatalf("tool message = %#v, want call-1's result", req.Messages[2])
	}
	if res.StopReason != "end_turn" {
		t.Fatalf("stop reason = %q", res.StopReason)
	}
	if res.Usage == nil || res.Usage.InputTokens != 50 || res.Usage.OutputTokens != 11 || res.Usage.TotalTokens != 61 {
		t.Fatalf("usage = %#v, want both calls summed", res.Usage)
	}
}

func TestRunSequentialToolCalls(t *testing.T) {
	key, encryptor := encryptedTestKey(t)
	provider := &scriptedProvider{responses: []scriptedResponse{
		{toolCalls: []ToolCall{{ID: "call-1", Name: "first", Arguments: json.RawMessage(`{}`)}}},
		{toolCalls: []ToolCall{{ID: "call-2", Name: "second", Arguments: json.RawMessage(`{}`)}}},
		{text: "Done after two tools."},
	}}
	tools := &fakeToolset{result: "ok"}
	r := runnerFor(t, encryptor, provider, tools, nil)

	res, err := r.Run(context.Background(), chatConfig(key), chatTrigger(), nil, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(tools.calls) != 2 || tools.calls[0].name != "first" || tools.calls[1].name != "second" {
		t.Fatalf("tool calls = %#v, want first then second", tools.calls)
	}
	if provider.requestCount() != 3 {
		t.Fatalf("provider calls = %d, want 3", provider.requestCount())
	}
	if res.StopReason != "end_turn" {
		t.Fatalf("stop reason = %q", res.StopReason)
	}
}

func TestRunToolFailureIsReportedToTheModel(t *testing.T) {
	key, encryptor := encryptedTestKey(t)
	provider := &scriptedProvider{responses: []scriptedResponse{
		{toolCalls: []ToolCall{{ID: "call-1", Name: "broken", Arguments: json.RawMessage(`{}`)}}},
		{text: "Sorry, that tool failed."},
	}}
	tools := &fakeToolset{err: errors.New("connection refused")}
	r := runnerFor(t, encryptor, provider, tools, nil)

	var events []collectedEvent
	if _, err := r.Run(context.Background(), chatConfig(key), chatTrigger(), collect(&events), nil); err != nil {
		t.Fatalf("Run: %v", err)
	}

	req := provider.lastRequest()
	toolMsg := req.Messages[len(req.Messages)-1]
	if toolMsg.Role != roleTool {
		t.Fatalf("last message role = %q, want tool", toolMsg.Role)
	}
	if !strings.Contains(toolMsg.Text, "Tool error:") || !strings.Contains(toolMsg.Text, "connection refused") {
		t.Fatalf("tool message = %q, want the failure text folded into context", toolMsg.Text)
	}
	var sawFailed bool
	for _, e := range events {
		if e.kind == string(acp.UpdateToolCallUpdate) && e.raw["status"] == "failed" {
			sawFailed = true
		}
	}
	if !sawFailed {
		t.Fatalf("no failed tool_call_update in %#v", events)
	}
}

func TestRunIterationLimit(t *testing.T) {
	key, encryptor := encryptedTestKey(t)
	// Always asks for a tool — the loop must stop at MaxIterations rather
	// than run until the turn timeout.
	provider := &scriptedProvider{responses: []scriptedResponse{
		{toolCalls: []ToolCall{{ID: "call-1", Name: "loop", Arguments: json.RawMessage(`{}`)}}},
		{toolCalls: []ToolCall{{ID: "call-2", Name: "loop", Arguments: json.RawMessage(`{}`)}}},
		{toolCalls: []ToolCall{{ID: "call-3", Name: "loop", Arguments: json.RawMessage(`{}`)}}},
	}}
	tools := &fakeToolset{result: "ok"}
	r := runnerFor(t, encryptor, provider, tools, nil)

	cfg := chatConfig(key)
	cfg.MaxIterations = 2
	var events []collectedEvent
	res, err := r.Run(context.Background(), cfg, chatTrigger(), collect(&events), nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if provider.requestCount() != 2 {
		t.Fatalf("provider calls = %d, want the configured limit of 2", provider.requestCount())
	}
	if res.StopReason != "max_iterations" {
		t.Fatalf("stop reason = %q, want max_iterations", res.StopReason)
	}
	chunks := textsOf(events, string(acp.UpdateAgentMessageChunk))
	if len(chunks) != 1 || !strings.Contains(chunks[0], "maximum number of tool steps") {
		t.Fatalf("chunks = %#v, want the limit note", chunks)
	}
}

func TestRunCancellation(t *testing.T) {
	key, encryptor := encryptedTestKey(t)
	provider := &scriptedProvider{responses: []scriptedResponse{{block: true}}}
	r := runnerFor(t, encryptor, provider, &fakeToolset{}, nil)

	ctx, cancel := context.WithCancel(context.Background())
	go cancel()

	_, err := r.Run(ctx, chatConfig(key), chatTrigger(), nil, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run error = %v, want context.Canceled", err)
	}
}

func TestRunRejectsNonChatAgents(t *testing.T) {
	key, encryptor := encryptedTestKey(t)
	r := runnerFor(t, encryptor, &scriptedProvider{}, &fakeToolset{}, nil)

	cfg := chatConfig(key)
	cfg.AgentType = agent.AgentTypeLLM
	if _, err := r.Run(context.Background(), cfg, chatTrigger(), nil, nil); err == nil {
		t.Fatal("Run accepted an llm agent, want an error")
	}

	cfg = chatConfig(key)
	cfg.LLMModel = "  "
	if _, err := r.Run(context.Background(), cfg, chatTrigger(), nil, nil); err == nil {
		t.Fatal("Run accepted an agent without a model, want an error")
	}

	cfg = chatConfig(key)
	cfg.LLMAPIKeySecret = ""
	if _, err := r.Run(context.Background(), cfg, chatTrigger(), nil, nil); err == nil {
		t.Fatal("Run accepted an agent without an api key, want an error")
	}
}

func TestRunCallsOnReadyBeforeTheFirstProviderRequest(t *testing.T) {
	key, encryptor := encryptedTestKey(t)
	provider := &scriptedProvider{responses: []scriptedResponse{{text: "hi"}}}
	r := runnerFor(t, encryptor, provider, &fakeToolset{}, nil)

	readyAt := -1
	onReady := func() { readyAt = provider.requestCount() }

	if _, err := r.Run(context.Background(), chatConfig(key), chatTrigger(), nil, onReady); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if readyAt != 0 {
		t.Fatalf("onReady fired after %d provider calls, want before the first", readyAt)
	}
}
