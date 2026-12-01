package chatloop

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
)

// anthropicAPIVersion is the version header Anthropic requires on every
// request — their API has no unversioned endpoint.
const anthropicAPIVersion = "2023-06-01"

// anthropicProvider speaks Anthropic's Messages streaming protocol.
type anthropicProvider struct {
	client *http.Client
}

type anthropicBlock struct {
	Type string `json:"type"`
	// Text is a text block's own content.
	Text string `json:"text,omitempty"`
	// ID/Name/Input are a tool_use block's own fields.
	ID    string          `json:"id,omitempty"`
	Name  string          `json:"name,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`
	// ToolUseID/Content are a tool_result block's own fields.
	ToolUseID string `json:"tool_use_id,omitempty"`
	Content   string `json:"content,omitempty"`
	// Source is an image block's own field: the bytes inline, since this API
	// has no upload that a conversation turn can reference.
	Source *anthropicImageSource `json:"source,omitempty"`
}

// anthropicImageSource is an image block's base64 source — Anthropic's shape
// for "the bytes are in this request".
type anthropicImageSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

type anthropicMessage struct {
	Role    string           `json:"role"`
	Content []anthropicBlock `json:"content"`
}

type anthropicTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
}

type anthropicRequest struct {
	Model     string             `json:"model"`
	System    string             `json:"system,omitempty"`
	Messages  []anthropicMessage `json:"messages"`
	Tools     []anthropicTool    `json:"tools,omitempty"`
	MaxTokens int                `json:"max_tokens"`
	Stream    bool               `json:"stream"`
}

// Stream implements Provider.
func (p anthropicProvider) Stream(ctx context.Context, req Request, onText func(string)) (StreamResult, error) {
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = defaultMaxTokens
	}
	body := anthropicRequest{
		Model:     req.Model,
		System:    strings.TrimSpace(req.System),
		Messages:  toAnthropicMessages(req.Messages),
		MaxTokens: maxTokens,
		Stream:    true,
	}
	for _, t := range req.Tools {
		// Same field set as ToolSpec, only the wire tags differ.
		body.Tools = append(body.Tools, anthropicTool(t))
	}

	payload, err := json.Marshal(body)
	if err != nil {
		return StreamResult{}, fmt.Errorf("chatloop: encode anthropic request: %w", err)
	}
	client := p.client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := postJSONWithRetry(ctx, client, anthropicMessagesURL(req.BaseURL), map[string]string{
		"x-api-key":         req.APIKey,
		"anthropic-version": anthropicAPIVersion,
		"accept":            "text/event-stream",
	}, payload)
	if err != nil {
		return StreamResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	// Anthropic streams a tool_use block's arguments as a sequence of
	// input_json_delta fragments; they are collected per block index and
	// decoded once that block stops.
	type blockAcc struct {
		kind    string
		id      string
		name    string
		text    strings.Builder
		inputJS strings.Builder
	}
	blocks := map[int]*blockAcc{}
	var order []int
	var result StreamResult

	err = readSSE(resp.Body, func(data []byte) error {
		var event struct {
			Type    string `json:"type"`
			Index   int    `json:"index"`
			Message *struct {
				Usage struct {
					InputTokens int64 `json:"input_tokens"`
				} `json:"usage"`
			} `json:"message"`
			ContentBlock *struct {
				Type string `json:"type"`
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"content_block"`
			Delta *struct {
				Type        string `json:"type"`
				Text        string `json:"text"`
				PartialJSON string `json:"partial_json"`
				StopReason  string `json:"stop_reason"`
			} `json:"delta"`
			Usage *struct {
				OutputTokens int64 `json:"output_tokens"`
			} `json:"usage"`
			Error *struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(data, &event); err != nil {
			return fmt.Errorf("chatloop: decode anthropic event: %w", err)
		}
		if event.Type == "error" {
			status := http.StatusBadGateway
			if event.Error != nil && strings.Contains(event.Error.Type, "overloaded") {
				status = http.StatusServiceUnavailable
			}
			message := "anthropic stream error"
			if event.Error != nil {
				message = event.Error.Type + ": " + event.Error.Message
			}
			return &providerStatusError{Status: status, Body: message}
		}
		switch event.Type {
		case "message_start":
			if event.Message != nil {
				result.InputTokens = event.Message.Usage.InputTokens
			}
		case "content_block_start":
			if event.ContentBlock == nil {
				return nil
			}
			acc := &blockAcc{kind: event.ContentBlock.Type, id: event.ContentBlock.ID, name: event.ContentBlock.Name}
			blocks[event.Index] = acc
			order = append(order, event.Index)
		case "content_block_delta":
			acc, ok := blocks[event.Index]
			if !ok || event.Delta == nil {
				return nil
			}
			switch event.Delta.Type {
			case "text_delta":
				if event.Delta.Text != "" {
					acc.text.WriteString(event.Delta.Text)
					onText(event.Delta.Text)
				}
			case "input_json_delta":
				acc.inputJS.WriteString(event.Delta.PartialJSON)
			}
		case "message_delta":
			if event.Delta != nil && event.Delta.StopReason != "" {
				result.StopReason = event.Delta.StopReason
			}
			if event.Usage != nil {
				result.OutputTokens = event.Usage.OutputTokens
			}
		}
		return nil
	})
	if err != nil {
		return StreamResult{}, err
	}

	sort.Ints(order)
	var text strings.Builder
	for _, idx := range order {
		acc := blocks[idx]
		if acc.kind != "tool_use" {
			text.WriteString(acc.text.String())
			continue
		}
		args := json.RawMessage(strings.TrimSpace(acc.inputJS.String()))
		if len(args) == 0 || !json.Valid(args) {
			args = json.RawMessage("{}")
		}
		result.ToolCalls = append(result.ToolCalls, ToolCall{ID: acc.id, Name: acc.name, Arguments: args})
	}
	result.Text = text.String()
	if result.StopReason == "" {
		if len(result.ToolCalls) > 0 {
			result.StopReason = "tool_use"
		} else {
			result.StopReason = "end_turn"
		}
	}
	return result, nil
}

// toAnthropicMessages maps the loop's Message list onto Anthropic's
// user/assistant messages. Anthropic represents tool calls and their
// results as content blocks, and consecutive tool results must share one
// user message — hence the merge-when-same-role step.
func toAnthropicMessages(msgs []Message) []anthropicMessage {
	out := make([]anthropicMessage, 0, len(msgs))
	appendBlocks := func(role string, blocks []anthropicBlock) {
		if len(blocks) == 0 {
			return
		}
		if n := len(out); n > 0 && out[n-1].Role == role {
			out[n-1].Content = append(out[n-1].Content, blocks...)
			return
		}
		out = append(out, anthropicMessage{Role: role, Content: blocks})
	}
	for _, m := range msgs {
		switch m.Role {
		case roleAssistant:
			var blocks []anthropicBlock
			if strings.TrimSpace(m.Text) != "" {
				blocks = append(blocks, anthropicBlock{Type: "text", Text: m.Text})
			}
			for _, c := range m.ToolCalls {
				blocks = append(blocks, anthropicBlock{Type: "tool_use", ID: c.ID, Name: c.Name, Input: c.Arguments})
			}
			appendBlocks("assistant", blocks)
		case roleTool:
			appendBlocks("user", []anthropicBlock{{
				Type:      "tool_result",
				ToolUseID: m.ToolCallID,
				Content:   m.Text,
			}})
		default:
			var blocks []anthropicBlock
			// Pictures come first, then the text: the model reads the image as
			// what the message is about, and the caption (the user's own words
			// plus the extracted-file block) as the question about it.
			for _, img := range m.Images {
				mime := img.Mime
				if mime == "" {
					mime = "application/octet-stream"
				}
				blocks = append(blocks, anthropicBlock{
					Type:   "image",
					Source: &anthropicImageSource{Type: "base64", MediaType: mime, Data: img.Data},
				})
			}
			if strings.TrimSpace(m.Text) != "" || len(blocks) == 0 {
				// A turn with pictures only adds a text block when there is
				// something to say — Anthropic rejects an empty one. A text-only
				// turn emits its block unconditionally, unchanged from before
				// images existed.
				blocks = append(blocks, anthropicBlock{Type: "text", Text: m.Text})
			}
			appendBlocks("user", blocks)
		}
	}
	return out
}
