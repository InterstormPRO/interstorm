package chatloop

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
)

// defaultMaxTokens bounds a single provider call's reply length. Providers
// require a positive value in different ways (OpenAI defaults it, Anthropic
// requires it outright), so the loop always sends one explicitly.
const defaultMaxTokens = 4096

// openAIProvider speaks the OpenAI chat-completions streaming protocol,
// which is also what OpenRouter, Groq, Mistral, vLLM, LM Studio and Ollama
// expose.
type openAIProvider struct {
	client *http.Client
}

// openAIMessage/openAIToolCall/openAITool render the loop's provider-
// agnostic Message/ToolSpec model into OpenAI's wire shape.
type openAIMessage struct {
	Role string `json:"role"`
	// Content is a plain string for a text-only message and an array of typed
	// parts for one carrying images — the field is genuinely both shapes in the
	// chat-completions API, so `any` here is the wire format, not a shortcut.
	Content    any              `json:"content,omitempty"`
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
}

// openAIContentPart is one entry of a multimodal message's content array.
type openAIContentPart struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	// ImageURL is set only on an "image_url" part.
	ImageURL *openAIImageURL `json:"image_url,omitempty"`
}

type openAIImageURL struct {
	URL string `json:"url"`
}

// messageContent renders one message's text and pictures into OpenAI's content
// field. A message without images keeps the plain-string form, which is what
// every text-only deployment (and every tool call) sends today; only a message
// that actually carries a picture switches to the parts array, so nothing about
// an existing conversation's request changes.
func messageContent(m Message) any {
	if len(m.Images) == 0 {
		return m.Text
	}
	parts := make([]openAIContentPart, 0, len(m.Images)+1)
	if strings.TrimSpace(m.Text) != "" {
		parts = append(parts, openAIContentPart{Type: "text", Text: m.Text})
	}
	for _, img := range m.Images {
		mime := img.Mime
		if mime == "" {
			mime = "application/octet-stream"
		}
		parts = append(parts, openAIContentPart{
			Type:     "image_url",
			ImageURL: &openAIImageURL{URL: "data:" + mime + ";base64," + img.Data},
		})
	}
	return parts
}

type openAIToolCall struct {
	ID       string         `json:"id"`
	Type     string         `json:"type"`
	Function openAIFunction `json:"function"`
}

type openAIFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type openAITool struct {
	Type     string         `json:"type"`
	Function openAIToolSpec `json:"function"`
}

type openAIToolSpec struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

type openAIRequest struct {
	Model         string          `json:"model"`
	Messages      []openAIMessage `json:"messages"`
	Tools         []openAITool    `json:"tools,omitempty"`
	Stream        bool            `json:"stream"`
	StreamOptions *struct {
		IncludeUsage bool `json:"include_usage"`
	} `json:"stream_options,omitempty"`
	MaxTokens int `json:"max_tokens,omitempty"`
}

// openAIChunk is one streamed chunk. Tool-call deltas arrive without an id
// on every chunk (only the first carries it), so they are assembled by
// their index — see Stream.
type openAIChunk struct {
	Choices []struct {
		Delta struct {
			Content   string `json:"content"`
			ToolCalls []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int64 `json:"prompt_tokens"`
		CompletionTokens int64 `json:"completion_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// Stream implements Provider.
func (p openAIProvider) Stream(ctx context.Context, req Request, onText func(string)) (StreamResult, error) {
	body := openAIRequest{
		Model:  req.Model,
		Stream: true,
		MaxTokens: func() int {
			if req.MaxTokens > 0 {
				return req.MaxTokens
			}
			return defaultMaxTokens
		}(),
		Messages: make([]openAIMessage, 0, len(req.Messages)+1),
	}
	body.StreamOptions = &struct {
		IncludeUsage bool `json:"include_usage"`
	}{IncludeUsage: true}
	if strings.TrimSpace(req.System) != "" {
		body.Messages = append(body.Messages, openAIMessage{Role: "system", Content: req.System})
	}
	for _, m := range req.Messages {
		body.Messages = append(body.Messages, openAIMessage{
			Role:       m.Role,
			Content:    messageContent(m),
			ToolCalls:  toOpenAIToolCalls(m.ToolCalls),
			ToolCallID: m.ToolCallID,
		})
	}
	for _, t := range req.Tools {
		body.Tools = append(body.Tools, openAITool{
			Type: "function",
			Function: openAIToolSpec{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  t.InputSchema,
			},
		})
	}

	payload, err := json.Marshal(body)
	if err != nil {
		return StreamResult{}, fmt.Errorf("chatloop: encode openai request: %w", err)
	}
	client := p.client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := postJSONWithRetry(ctx, client, chatCompletionsURL(req.BaseURL), map[string]string{
		"authorization": "Bearer " + req.APIKey,
		"accept":        "text/event-stream",
	}, payload)
	if err != nil {
		return StreamResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	var (
		text      strings.Builder
		calls     = map[int]*openAIToolCall{}
		callOrder []int
		result    StreamResult
	)
	err = readSSE(resp.Body, func(data []byte) error {
		var chunk openAIChunk
		if err := json.Unmarshal(data, &chunk); err != nil {
			return fmt.Errorf("chatloop: decode openai chunk: %w", err)
		}
		if chunk.Error != nil {
			return &providerStatusError{Status: http.StatusBadGateway, Body: chunk.Error.Message}
		}
		if chunk.Usage != nil {
			result.InputTokens = chunk.Usage.PromptTokens
			result.OutputTokens = chunk.Usage.CompletionTokens
		}
		for _, choice := range chunk.Choices {
			if choice.Delta.Content != "" {
				text.WriteString(choice.Delta.Content)
				onText(choice.Delta.Content)
			}
			if choice.FinishReason != "" {
				result.StopReason = choice.FinishReason
			}
			for _, delta := range choice.Delta.ToolCalls {
				call, ok := calls[delta.Index]
				if !ok {
					call = &openAIToolCall{Type: "function"}
					calls[delta.Index] = call
					callOrder = append(callOrder, delta.Index)
				}
				if delta.ID != "" {
					call.ID = delta.ID
				}
				call.Function.Name += delta.Function.Name
				call.Function.Arguments += delta.Function.Arguments
			}
		}
		return nil
	})
	if err != nil {
		return StreamResult{}, err
	}

	result.Text = text.String()
	sort.Ints(callOrder)
	for i, idx := range callOrder {
		call := calls[idx]
		id := call.ID
		if id == "" {
			// Some OpenAI-compatible servers omit ids entirely; the loop
			// only needs something stable to correlate the result with.
			id = fmt.Sprintf("call_%d_%d", i, idx)
		}
		args := json.RawMessage(strings.TrimSpace(call.Function.Arguments))
		if len(args) == 0 || !json.Valid(args) {
			args = json.RawMessage("{}")
		}
		result.ToolCalls = append(result.ToolCalls, ToolCall{
			ID:        id,
			Name:      call.Function.Name,
			Arguments: args,
		})
	}
	if result.StopReason == "" {
		if len(result.ToolCalls) > 0 {
			result.StopReason = "tool_calls"
		} else {
			result.StopReason = "end_turn"
		}
	}
	return result, nil
}

func toOpenAIToolCalls(calls []ToolCall) []openAIToolCall {
	if len(calls) == 0 {
		return nil
	}
	out := make([]openAIToolCall, 0, len(calls))
	for _, c := range calls {
		out = append(out, openAIToolCall{
			ID:       c.ID,
			Type:     "function",
			Function: openAIFunction{Name: c.Name, Arguments: string(c.Arguments)},
		})
	}
	return out
}
