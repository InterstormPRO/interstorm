package chatloop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// These tests replay SSE fixtures — the same event shapes the two providers
// actually send — through httptest servers, so the wire parsing, the retry
// policy and the assembled StreamResult are covered without a live key.

const openAITextFixture = `data: {"choices":[{"delta":{"role":"assistant","content":"Hello"}}]}

data: {"choices":[{"delta":{"content":", world"}}]}

data: {"choices":[{"delta":{},"finish_reason":"stop"}]}

data: {"choices":[],"usage":{"prompt_tokens":11,"completion_tokens":4}}

data: [DONE]

`

const openAIToolFixture = `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_a","function":{"name":"search","arguments":"{\"q\":"}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"interstorm\"}"}}]}}]}

data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}

`

const anthropicTextFixture = `event: message_start
data: {"type":"message_start","message":{"id":"msg_1","usage":{"input_tokens":9}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hello"}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":" there"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":3}}

event: message_stop
data: {"type":"message_stop"}

`

const anthropicToolFixture = `event: message_start
data: {"type":"message_start","message":{"usage":{"input_tokens":14}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_1","name":"list_projects"}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"limit\":"}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"5}"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":8}}

`

// sseServer serves one canned response per request, recording the requests
// it received.
type sseServer struct {
	*httptest.Server
	bodies  []map[string]any
	headers []http.Header
	// requests is atomic because it is written by the handler goroutine and
	// read by the test goroutine; bodies/headers are only written before the
	// matching response, so reading them after Stream returns is ordered.
	requests atomic.Int32
}

func newSSEServer(t *testing.T, respond func(w http.ResponseWriter, r *http.Request, attempt int)) *sseServer {
	t.Helper()
	s := &sseServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempt := int(s.requests.Add(1))
		body, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(body, &decoded)
		s.bodies = append(s.bodies, decoded)
		s.headers = append(s.headers, r.Header.Clone())
		respond(w, r, attempt)
	}))
	t.Cleanup(s.Close)
	return s
}

// requestCount is how many requests the server has answered so far.
func (s *sseServer) requestCount() int {
	return int(s.requests.Load())
}

func writeSSE(t *testing.T, w http.ResponseWriter, fixture string) {
	t.Helper()
	w.Header().Set("content-type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	if _, err := io.WriteString(w, fixture); err != nil {
		// Errorf, not Fatalf: this runs on the server's handler goroutine,
		// and only the test's own goroutine may call FailNow.
		t.Errorf("write fixture: %v", err)
	}
}

func TestOpenAIProviderStreamsText(t *testing.T) {
	server := newSSEServer(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		writeSSE(t, w, openAITextFixture)
	})

	var chunks []string
	p := openAIProvider{}
	res, err := p.Stream(context.Background(), Request{
		Model:   "gpt-4o-mini",
		APIKey:  "sk-test",
		BaseURL: server.URL + "/v1",
		System:  "you are terse",
		Messages: []Message{
			{Role: roleUser, Text: "hi"},
		},
		Tools: []ToolSpec{{Name: "echo", Description: "repeat", InputSchema: json.RawMessage(`{"type":"object"}`)}},
	}, func(text string) { chunks = append(chunks, text) })
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}

	if strings.Join(chunks, "") != "Hello, world" || res.Text != "Hello, world" {
		t.Fatalf("text = %q (chunks %#v)", res.Text, chunks)
	}
	if res.StopReason != "stop" {
		t.Fatalf("stop reason = %q, want stop", res.StopReason)
	}
	if res.InputTokens != 11 || res.OutputTokens != 4 {
		t.Fatalf("usage = %d/%d, want 11/4", res.InputTokens, res.OutputTokens)
	}
	if len(res.ToolCalls) != 0 {
		t.Fatalf("tool calls = %#v, want none", res.ToolCalls)
	}

	body := server.bodies[0]
	if body["model"] != "gpt-4o-mini" || body["stream"] != true {
		t.Fatalf("request body = %#v", body)
	}
	if got := server.headers[0].Get("authorization"); got != "Bearer sk-test" {
		t.Fatalf("authorization header = %q", got)
	}
	messages, _ := body["messages"].([]any)
	if len(messages) != 2 {
		t.Fatalf("messages = %#v, want system + user", messages)
	}
	if first, _ := messages[0].(map[string]any); first["role"] != "system" || first["content"] != "you are terse" {
		t.Fatalf("first message = %#v, want the system prompt", first)
	}
	tools, _ := body["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools = %#v, want the agent's tool", tools)
	}
	if _, ok := body["max_tokens"]; !ok {
		t.Fatalf("request has no max_tokens: %#v", body)
	}
}

func TestOpenAIProviderAssemblesToolCallDeltas(t *testing.T) {
	server := newSSEServer(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		writeSSE(t, w, openAIToolFixture)
	})

	res, err := openAIProvider{}.Stream(context.Background(), Request{
		Model:   "gpt-4o-mini",
		BaseURL: server.URL,
		Messages: []Message{
			{Role: roleUser, Text: "find interstorm"},
		},
	}, func(string) {})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if len(res.ToolCalls) != 1 {
		t.Fatalf("tool calls = %#v, want one", res.ToolCalls)
	}
	call := res.ToolCalls[0]
	if call.ID != "call_a" || call.Name != "search" || string(call.Arguments) != `{"q":"interstorm"}` {
		t.Fatalf("tool call = %#v", call)
	}
	if res.StopReason != "tool_calls" {
		t.Fatalf("stop reason = %q, want tool_calls", res.StopReason)
	}
}

func TestOpenAIProviderRetriesRateLimits(t *testing.T) {
	server := newSSEServer(t, func(w http.ResponseWriter, _ *http.Request, attempt int) {
		if attempt == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"error":{"message":"slow down"}}`)
			return
		}
		writeSSE(t, w, openAITextFixture)
	})

	res, err := openAIProvider{}.Stream(context.Background(), Request{
		Model:    "gpt-4o-mini",
		BaseURL:  server.URL,
		Messages: []Message{{Role: roleUser, Text: "hi"}},
	}, func(string) {})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if res.Text != "Hello, world" {
		t.Fatalf("text = %q", res.Text)
	}
	if got := server.requestCount(); got != 2 {
		t.Fatalf("requests = %d, want one retry", got)
	}
}

func TestOpenAIProviderDoesNotRetryClientErrors(t *testing.T) {
	server := newSSEServer(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"message":"bad key"}}`)
	})

	_, err := openAIProvider{}.Stream(context.Background(), Request{
		Model:    "gpt-4o-mini",
		BaseURL:  server.URL,
		Messages: []Message{{Role: roleUser, Text: "hi"}},
	}, func(string) {})
	if err == nil {
		t.Fatal("Stream succeeded against a 401, want an error")
	}
	var statusErr *providerStatusError
	if !errors.As(err, &statusErr) || statusErr.Status != http.StatusUnauthorized {
		t.Fatalf("error = %v, want a 401 providerStatusError", err)
	}
	if got := server.requestCount(); got != 1 {
		t.Fatalf("requests = %d, want no retry", got)
	}
	// The handler classifies these by their text — see acp.ClassifyProviderError.
	if !strings.Contains(err.Error(), "status: 401") {
		t.Fatalf("error text = %q, want it to carry the status", err.Error())
	}
}

func TestAnthropicProviderStreamsText(t *testing.T) {
	server := newSSEServer(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		writeSSE(t, w, anthropicTextFixture)
	})

	var chunks []string
	res, err := anthropicProvider{}.Stream(context.Background(), Request{
		Provider: "anthropic",
		Model:    "claude-sonnet-4-5",
		APIKey:   "sk-ant-test",
		BaseURL:  server.URL,
		System:   "you are terse",
		Messages: []Message{{Role: roleUser, Text: "hi"}},
	}, func(text string) { chunks = append(chunks, text) })
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}

	if strings.Join(chunks, "") != "Hello there" || res.Text != "Hello there" {
		t.Fatalf("text = %q (chunks %#v)", res.Text, chunks)
	}
	if res.StopReason != "end_turn" {
		t.Fatalf("stop reason = %q", res.StopReason)
	}
	if res.InputTokens != 9 || res.OutputTokens != 3 {
		t.Fatalf("usage = %d/%d, want 9/3", res.InputTokens, res.OutputTokens)
	}
	if got := server.headers[0].Get("x-api-key"); got != "sk-ant-test" {
		t.Fatalf("x-api-key = %q", got)
	}
	if got := server.headers[0].Get("anthropic-version"); got != anthropicAPIVersion {
		t.Fatalf("anthropic-version = %q", got)
	}
	body := server.bodies[0]
	if body["system"] != "you are terse" {
		t.Fatalf("system = %#v, want the persona as a top-level field", body["system"])
	}
	if _, ok := body["max_tokens"]; !ok {
		t.Fatalf("request has no max_tokens: %#v", body)
	}
}

func TestAnthropicProviderAssemblesToolUse(t *testing.T) {
	server := newSSEServer(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		writeSSE(t, w, anthropicToolFixture)
	})

	res, err := anthropicProvider{}.Stream(context.Background(), Request{
		Provider: "anthropic",
		Model:    "claude-sonnet-4-5",
		BaseURL:  server.URL,
		Messages: []Message{{Role: roleUser, Text: "how many projects?"}},
		Tools:    []ToolSpec{{Name: "list_projects", InputSchema: json.RawMessage(`{"type":"object"}`)}},
	}, func(string) {})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if len(res.ToolCalls) != 1 {
		t.Fatalf("tool calls = %#v, want one", res.ToolCalls)
	}
	call := res.ToolCalls[0]
	if call.ID != "toolu_1" || call.Name != "list_projects" || string(call.Arguments) != `{"limit":5}` {
		t.Fatalf("tool call = %#v", call)
	}
	if res.StopReason != "tool_use" {
		t.Fatalf("stop reason = %q", res.StopReason)
	}
}

func TestAnthropicProviderSurfacesStreamErrors(t *testing.T) {
	server := newSSEServer(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		writeSSE(t, w, `event: error
data: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}

`)
	})

	_, err := anthropicProvider{}.Stream(context.Background(), Request{
		Model:    "claude-sonnet-4-5",
		BaseURL:  server.URL,
		Messages: []Message{{Role: roleUser, Text: "hi"}},
	}, func(string) {})
	if err == nil {
		t.Fatal("Stream succeeded on a stream error, want an error")
	}
	var statusErr *providerStatusError
	if !errors.As(err, &statusErr) || statusErr.Status != http.StatusServiceUnavailable {
		t.Fatalf("error = %v, want a 503 providerStatusError", err)
	}
}

func TestNewProviderPicksAWireFormat(t *testing.T) {
	cases := map[string]string{
		"anthropic":        "chatloop.anthropicProvider",
		"claude":           "chatloop.anthropicProvider",
		"Anthropic-Claude": "chatloop.anthropicProvider",
		"openai":           "chatloop.openAIProvider",
		"openrouter":       "chatloop.openAIProvider",
		"ollama":           "chatloop.openAIProvider",
		"":                 "chatloop.openAIProvider",
	}
	for provider, want := range cases {
		if got := typeName(newProvider(provider)); got != want {
			t.Errorf("newProvider(%q) = %s, want %s", provider, got, want)
		}
	}
}

// typeName renders a provider's concrete type without importing reflect in
// the assertion above. newProvider returns values, not pointers, so neither
// name carries a leading "*".
func typeName(p Provider) string {
	switch p.(type) {
	case anthropicProvider:
		return "chatloop.anthropicProvider"
	case openAIProvider:
		return "chatloop.openAIProvider"
	default:
		return "unknown"
	}
}

func TestToAnthropicMessagesMergesConsecutiveToolResults(t *testing.T) {
	msgs := []Message{
		{Role: roleUser, Text: "do two things"},
		{Role: roleAssistant, ToolCalls: []ToolCall{
			{ID: "a", Name: "one", Arguments: json.RawMessage(`{}`)},
			{ID: "b", Name: "two", Arguments: json.RawMessage(`{}`)},
		}},
		{Role: roleTool, ToolCallID: "a", Text: "first"},
		{Role: roleTool, ToolCallID: "b", Text: "second"},
	}
	out := toAnthropicMessages(msgs)
	if len(out) != 3 {
		t.Fatalf("messages = %#v, want user, assistant, one merged user", out)
	}
	if out[2].Role != "user" || len(out[2].Content) != 2 {
		t.Fatalf("merged message = %#v, want both tool results in one user turn", out[2])
	}
	if out[1].Content[0].Type != "tool_use" || len(out[1].Content) != 2 {
		t.Fatalf("assistant message = %#v, want two tool_use blocks", out[1])
	}
}

func TestURLHelpers(t *testing.T) {
	if got := chatCompletionsURL("https://api.openai.com/v1/"); got != "https://api.openai.com/v1/chat/completions" {
		t.Fatalf("chatCompletionsURL = %q", got)
	}
	if got := chatCompletionsURL("https://host/v1/chat/completions"); got != "https://host/v1/chat/completions" {
		t.Fatalf("chatCompletionsURL = %q", got)
	}
	if got := anthropicMessagesURL("https://api.anthropic.com"); got != "https://api.anthropic.com/v1/messages" {
		t.Fatalf("anthropicMessagesURL = %q", got)
	}
	if got := anthropicMessagesURL("https://api.anthropic.com/v1"); got != "https://api.anthropic.com/v1/messages" {
		t.Fatalf("anthropicMessagesURL = %q", got)
	}
	if got := anthropicMessagesURL("https://host/v1/messages"); got != "https://host/v1/messages" {
		t.Fatalf("anthropicMessagesURL = %q", got)
	}
}

func TestToolResultText(t *testing.T) {
	if got := toolResultText("  "); got != "(tool returned no content)" {
		t.Fatalf("empty result = %q", got)
	}
	long := strings.Repeat("x", maxToolArgumentChars+10)
	if got := toolResultText(long); len(got) != maxToolArgumentChars+len("…") {
		t.Fatalf("long result length = %d, want it capped", len(got))
	}
}
