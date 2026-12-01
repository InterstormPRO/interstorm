// Package chatloop runs an agent_type=chat conversation: a direct,
// stateless loop against an LLM provider's own chat API instead of a goose
// sandbox. Each turn reloads its context from the conversation's persisted
// events, offers the agent's MCP servers as tools, and streams the reply
// back through the same acp.Event shapes the sandbox path produces — so
// handler.Handle's persistence, transcript buffering, realtime publishing
// and status handling are shared unchanged between both execution models.
//
// See docs/ai-agent/chat-agent.md for how this differs from a sandbox run.
package chatloop

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

// Message roles this package's own history model uses. They are mapped
// onto each provider's wire format by the provider implementations.
const (
	roleUser      = "user"
	roleAssistant = "assistant"
	roleTool      = "tool"
)

// maxToolArgumentChars caps a single tool result folded back into the
// prompt. MCP tools can return very large payloads (a whole diff, a file
// listing); the model only needs a working summary, and the stateless
// loop resends the whole history on every iteration of the turn.
const maxToolArgumentChars = 20000

// ToolCall is one tool invocation the model asked for.
type ToolCall struct {
	ID        string
	Name      string
	Arguments json.RawMessage
}

// ToolSpec is one tool advertised to the model.
type ToolSpec struct {
	Name        string
	Description string
	InputSchema json.RawMessage
}

// Image is one picture handed to a multimodal model as a content part rather
// than as text. Data is the file's bytes base64-encoded, ready for both
// providers' inline-source shape (OpenAI's data: URL, Anthropic's
// base64 source) — neither API takes an upload here, so the bytes have to
// travel in the request.
type Image struct {
	Mime string
	Data string
}

// Message is one turn of the loop's own conversation model. It is
// deliberately provider-agnostic: the provider implementations translate it
// into OpenAI's tool_calls/tool messages or Anthropic's tool_use/tool_result
// content blocks.
type Message struct {
	Role      string
	Text      string
	ToolCalls []ToolCall
	// ToolCallID is set only for Role == roleTool.
	ToolCallID string
	// Images is set only on a user turn that carries files, and only when the
	// agent's model is declared vision-capable (agents.vision_enabled) — see
	// handler.resolveChatAttachments. Every other message, and every reply the
	// loop appends, has none.
	Images []Image
}

// Request is one provider call.
type Request struct {
	// Provider selects the wire format; see newProvider.
	Provider  string
	Model     string
	APIKey    string
	BaseURL   string
	System    string
	Messages  []Message
	Tools     []ToolSpec
	MaxTokens int
}

// StreamResult is one assistant response, assembled from its stream.
type StreamResult struct {
	Text       string
	ToolCalls  []ToolCall
	StopReason string
	// InputTokens/OutputTokens are this call's usage, when the provider
	// reported it (both do, on the final stream event).
	InputTokens  int64
	OutputTokens int64
}

// Provider is one LLM API's streaming chat interface.
type Provider interface {
	// Stream sends req and calls onText for every text delta as it
	// arrives, returning the fully assembled response.
	Stream(ctx context.Context, req Request, onText func(string)) (StreamResult, error)
}

// Toolset is the model-facing tool surface for one turn — the agent's MCP
// servers, connected for the duration of the turn and closed afterwards.
type Toolset interface {
	Specs() []ToolSpec
	Call(ctx context.Context, name string, args json.RawMessage) (string, error)
	Close()
}

// newProvider picks a wire format for llm_provider. Anything that isn't
// recognizably Anthropic is spoken to as OpenAI-compatible, which is the
// de-facto shape for OpenRouter, Groq, Mistral, vLLM, LM Studio, Ollama and
// most gateway deployments — a provider this service has never heard of is
// far more likely to be one of those than a new protocol.
func newProvider(name string) Provider {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch {
	case strings.Contains(lower, "anthropic"), strings.Contains(lower, "claude"):
		return anthropicProvider{}
	default:
		return openAIProvider{}
	}
}

// providerStatusError is a non-2xx provider response. Its Error() text
// carries the "status: N" shape acp.ClassifyProviderError matches, so the
// handler turns a rate limit or an exhausted account into the same
// plain-language message it shows for the sandbox path.
type providerStatusError struct {
	Status int
	Body   string
}

func (e *providerStatusError) Error() string {
	return fmt.Sprintf("llm provider returned status: %d: %s", e.Status, truncate(e.Body, 2000))
}

// retryable reports whether the request is worth repeating as-is: rate
// limits and provider-side 5xx are transient, everything else (bad key,
// bad model, malformed request) would just fail again.
func (e *providerStatusError) retryable() bool {
	return e.Status == http.StatusTooManyRequests || e.Status >= 500
}

// providerRetryAttempts bounds doWithRetry's attempts for a retryable
// status; the spec asks for three tries in total.
const providerRetryAttempts = 3

// doWithRetry issues build()'s request up to providerRetryAttempts times
// while the provider answers with a retryable status, backing off linearly.
// The response body is the caller's to close.
func doWithRetry(ctx context.Context, client *http.Client, build func(context.Context) (*http.Request, error)) (*http.Response, error) {
	var lastErr error
	for attempt := 1; attempt <= providerRetryAttempts; attempt++ {
		req, err := build(ctx)
		if err != nil {
			return nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("chatloop: provider request: %w", err)
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return resp, nil
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		statusErr := &providerStatusError{Status: resp.StatusCode, Body: string(body)}
		if !statusErr.retryable() || attempt == providerRetryAttempts {
			return nil, statusErr
		}
		lastErr = statusErr
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(attempt) * 500 * time.Millisecond):
		}
	}
	return nil, lastErr
}

// postJSONWithRetry is doWithRetry for a JSON body, setting base's headers.
func postJSONWithRetry(ctx context.Context, client *http.Client, url string, headers map[string]string, body []byte) (*http.Response, error) {
	return doWithRetry(ctx, client, func(ctx context.Context) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(string(body)))
		if err != nil {
			return nil, fmt.Errorf("chatloop: build provider request: %w", err)
		}
		req.Header.Set("content-type", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		return req, nil
	})
}

// readSSE walks an SSE stream, handing each event's data payload to handle.
// Lines are long (a whole tool-call delta per line), so the scanner's buffer
// is raised well above bufio's 64 KiB default.
func readSSE(body io.Reader, handle func(data []byte) error) error {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") || strings.HasPrefix(line, "event:") {
			// "event:" lines are only used by Anthropic, which reads the
			// type out of the data payload itself (they duplicate it).
			continue
		}
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "" || data == "[DONE]" {
			continue
		}
		if err := handle([]byte(data)); err != nil {
			return err
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("chatloop: read provider stream: %w", err)
	}
	return nil
}

// chatCompletionsURL normalizes a configured llm_base_url into OpenAI's
// chat-completions endpoint. Bases are stored as the user typed them
// (https://api.openai.com/v1), so both a bare base and an already-complete
// endpoint have to work.
func chatCompletionsURL(base string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if strings.HasSuffix(base, "/chat/completions") {
		return base
	}
	return base + "/chat/completions"
}

// anthropicMessagesURL is chatCompletionsURL's Anthropic counterpart.
// Anthropic's API is versioned in the path (/v1/messages) but its base URL
// is customarily configured without it (https://api.anthropic.com).
func anthropicMessagesURL(base string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	switch {
	case strings.HasSuffix(base, "/messages"):
		return base
	case strings.HasSuffix(base, "/v1"):
		return base + "/messages"
	default:
		return base + "/v1/messages"
	}
}

// truncate shortens s to at most n bytes, marking the cut. The cut lands on
// a rune boundary: these strings end up in prompts and transcript rows, and a
// mid-rune cut would put invalid UTF-8 into both.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// toolResultText normalizes an MCP tool result into the text folded back
// into the conversation, capped at maxToolArgumentChars.
func toolResultText(s string) string {
	if strings.TrimSpace(s) == "" {
		return "(tool returned no content)"
	}
	return truncate(s, maxToolArgumentChars)
}
