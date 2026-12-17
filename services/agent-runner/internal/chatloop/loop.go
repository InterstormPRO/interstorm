package chatloop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/acp"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/agent"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/ragclient"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/repository/postgres"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/secret"
)

const (
	// defaultToolTimeout bounds one tool call — a hung MCP server must not
	// consume the whole turn.
	defaultToolTimeout = 60 * time.Second
	// defaultTurnTimeout is the spec's per-conversation budget for a chat
	// turn. An agent configured with its own timeout_minutes overrides it.
	defaultTurnTimeout = 300 * time.Second
)

// AgentKeyIssuer provides the API key an agent's Interstorm PRO MCP server presents to
// services/api — the same contract as executor.AgentKeyIssuer.
type AgentKeyIssuer interface {
	APIKeyFor(ctx context.Context, agentID uuid.UUID) (string, error)
}

// Options are the service-level settings a chat turn needs, mirroring the
// subset of executor.Options it shares: the portable-encryption decryptor
// for the agent's own LLM key, and the Interstorm PRO MCP server's wiring.
type Options struct {
	// Encryptor decrypts agents.llm_api_key_secret.
	Encryptor *secret.Encryptor
	// AgentKeys/InterstormAPIURL/InterstormGatewayURL configure the built-in Interstorm PRO MCP
	// server. Leave AgentKeys nil, or InterstormAPIURL empty, to omit it.
	AgentKeys      AgentKeyIssuer
	InterstormAPIURL     string
	InterstormGatewayURL string
	// MCPDevSourceDir, when set, runs the Interstorm PRO MCP server from a local
	// apps/mcp checkout instead of the image's installed package.
	MCPDevSourceDir string

	// Memories recalls the agent's long-term memories for a turn. Nil disables
	// recall entirely (the turn still answers), which is what unit tests and a
	// deployment without migration 000095 get.
	Memories MemoryStore
	// Retrieval searches the agent's bound knowledge bases before a turn, which
	// only a Config.RagMode=="auto" agent does (see retrieveSources). Nil
	// disables it: the rag_search tool still works — it lives in the Interstorm PRO MCP
	// server — the model just has to call it. *ragclient.Client in production.
	Retrieval RAGSearcher
}

// Result is one chat turn's outcome. StopReason and Usage feed the same
// turn_end/turn_usage events the sandbox path writes.
type Result struct {
	StopReason string
	Usage      *acp.Usage
}

// HistorySource reads a conversation's persisted dialogue back —
// *postgres.ConversationRepository in production, a fake in tests. Narrow on
// purpose: the loop needs nothing else from the database, which is what
// keeps it stateless.
type HistorySource interface {
	RecentMessages(ctx context.Context, conversationID uuid.UUID, limit int) ([]postgres.ConversationMessage, error)
}

// MemoryStore recalls the facts an agent chose to remember across
// conversations — *postgres.MemoryRepository in production, a fake in tests.
// Recall is scoped to (agent, project), so nothing from one project can
// surface in another.
type MemoryStore interface {
	RecallMemories(ctx context.Context, agentID uuid.UUID, projectID *uuid.UUID, query string, limit int) ([]postgres.Memory, error)
	TouchMemories(ctx context.Context, ids []uuid.UUID) error
	// ListMemoryFiles returns every file the agent's memories hold in the same
	// scope. A chat agent has no filesystem, so this is the only way it learns a
	// template it was taught exists at all.
	ListMemoryFiles(ctx context.Context, agentID uuid.UUID, projectID *uuid.UUID) ([]postgres.MemoryFile, error)
}

// RAGSearcher finds passages in the knowledge bases bound to an agent —
// *ragclient.Client in production, a fake in tests. The production
// implementation calls services/api rather than kb-db, so the binding filter
// and the vector database's read credentials stay in the one place that
// already enforces them.
type RAGSearcher interface {
	Search(ctx context.Context, agentID uuid.UUID, query string, topK int) ([]ragclient.Fragment, error)
}

// Runner executes agent_type=chat turns. Safe to call Run concurrently for
// different conversations: it keeps no per-conversation state, which is the
// whole point of the stateless design — every turn rebuilds its context
// from agent_conversation_events.
type Runner struct {
	conv HistorySource
	opts Options
	log  *slog.Logger

	// providerFactory/openTools are seams for tests; New fills them in.
	providerFactory func(name string) Provider
	openTools       func(ctx context.Context, cfg agent.Config, trigger agent.Trigger) Toolset
}

// New builds a Runner backed by conv, sharing opts across every turn.
func New(conv HistorySource, opts Options, log *slog.Logger) *Runner {
	if log == nil {
		log = slog.Default()
	}
	r := &Runner{conv: conv, opts: opts, log: log}
	r.providerFactory = newProvider
	r.openTools = r.openToolset
	return r
}

// Run executes one chat turn for trigger, emitting the same acp.Event kinds
// the sandbox executor emits so the caller's persistence/realtime plumbing
// is shared. onReady fires immediately: there is no environment to set up.
func (r *Runner) Run(ctx context.Context, cfg agent.Config, trigger agent.Trigger, onEvent func(acp.Event), onReady func()) (Result, error) {
	if cfg.AgentType != agent.AgentTypeChat {
		return Result{}, fmt.Errorf("chatloop: agent %s is agent_type=%q, not chat", cfg.ID, cfg.AgentType)
	}
	model := strings.TrimSpace(cfg.LLMModel)
	if model == "" {
		return Result{}, fmt.Errorf("chatloop: agent %s has no llm_model", cfg.ID)
	}
	apiKey, err := r.decryptAPIKey(cfg)
	if err != nil {
		return Result{}, err
	}

	timeout := defaultTurnTimeout
	if cfg.TimeoutMinutes > 0 {
		timeout = time.Duration(cfg.TimeoutMinutes) * time.Minute
	}
	turnCtx, cancelTurn := context.WithTimeout(ctx, timeout)
	defer cancelTurn()

	if onReady != nil {
		onReady()
	}

	history, err := r.conv.RecentMessages(turnCtx, trigger.ConversationID, historyMessageLimit*4)
	if err != nil {
		return Result{}, fmt.Errorf("chatloop: load conversation history: %w", err)
	}
	messages := buildMessages(history, trigger)
	sources := r.retrieveSources(turnCtx, cfg, trigger)
	r.emitRAGSources(onEvent, trigger.Message, sources)
	recalled := r.recallMemories(turnCtx, cfg, trigger)
	systemPrompt := buildSystemPrompt(cfg, trigger) + renderMemories(recalled, r.memoryFiles(turnCtx, cfg, trigger)) +
		renderSources(sources)

	tools := r.openTools(turnCtx, cfg, trigger)
	defer tools.Close()

	provider := r.providerFactory(cfg.LLMProvider)
	maxIterations := cfg.MaxIterations
	if maxIterations <= 0 {
		maxIterations = defaultMaxIterations
	}

	var (
		usage         acp.Usage
		usageReported bool
	)
	for iteration := 0; iteration < maxIterations; iteration++ {
		assistant, err := provider.Stream(turnCtx, Request{
			Provider:  cfg.LLMProvider,
			Model:     model,
			APIKey:    apiKey,
			BaseURL:   cfg.LLMBaseURL,
			System:    systemPrompt,
			Messages:  messages,
			Tools:     tools.Specs(),
			MaxTokens: 0,
		}, func(text string) {
			r.emit(onEvent, acp.UpdateAgentMessageChunk, acp.AgentMessageChunk{Content: acp.TextBlock(text)})
		})
		if err != nil {
			return Result{}, err
		}
		if assistant.InputTokens > 0 || assistant.OutputTokens > 0 {
			usageReported = true
			usage.InputTokens += assistant.InputTokens
			usage.OutputTokens += assistant.OutputTokens
			usage.TotalTokens += assistant.InputTokens + assistant.OutputTokens
		}
		if len(assistant.ToolCalls) == 0 {
			return Result{StopReason: orDefault(assistant.StopReason, "end_turn"), Usage: usageOrNil(&usage, usageReported)}, nil
		}

		messages = append(messages, Message{Role: roleAssistant, Text: assistant.Text, ToolCalls: assistant.ToolCalls})
		for _, call := range assistant.ToolCalls {
			r.emit(onEvent, acp.UpdateToolCall, acp.ToolCall{ToolCallID: call.ID, Title: toolTitle(call)})
			output, callErr := r.callTool(turnCtx, tools, call)
			status := "completed"
			resultText := toolResultText(output)
			if callErr != nil {
				status = "failed"
				resultText = toolResultText(fmt.Sprintf("Tool error: %v\n%s", callErr, output))
			}
			r.emit(onEvent, acp.UpdateToolCallUpdate, toolCallUpdate{
				ToolCallID: call.ID,
				Status:     status,
				Content: []toolCallContent{{
					Type:    "content",
					Content: acp.TextBlock(resultText),
				}},
			})
			messages = append(messages, Message{Role: roleTool, ToolCallID: call.ID, Text: resultText})
		}
	}

	// Out of iterations with the model still asking for tools: stop here
	// and say so in the transcript rather than silently ending the turn
	// with a dangling tool call.
	note := "\n\n(Stopped after the maximum number of tool steps for one reply.)"
	r.emit(onEvent, acp.UpdateAgentMessageChunk, acp.AgentMessageChunk{Content: acp.TextBlock(note)})
	return Result{StopReason: "max_iterations", Usage: usageOrNil(&usage, usageReported)}, nil
}

// recallMemories loads the memories worth putting in this turn's prompt, and
// marks them used. Every failure is logged and swallowed: memory is an
// enhancement, and a turn must still answer when the read fails or the table
// does not exist yet.
func (r *Runner) recallMemories(ctx context.Context, cfg agent.Config, trigger agent.Trigger) []postgres.Memory {
	if r.opts.Memories == nil {
		return nil
	}
	memories, err := r.opts.Memories.RecallMemories(ctx, cfg.ID, memoryScopeOf(trigger), trigger.Message, memoryRecallLimit)
	if err != nil {
		r.log.WarnContext(ctx, "chatloop: memory recall failed", "agent_id", cfg.ID, "error", err)
		return nil
	}
	if len(memories) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, 0, len(memories))
	for _, m := range memories {
		ids = append(ids, m.ID)
	}
	if err := r.opts.Memories.TouchMemories(ctx, ids); err != nil {
		r.log.WarnContext(ctx, "chatloop: memory touch failed", "agent_id", cfg.ID, "error", err)
	}
	return memories
}

// memoryFiles loads the files the agent's memories hold, for the same prompt
// section. Like recallMemories, every failure is logged and swallowed: a file
// the runner cannot list is one the agent simply is not told about, and a turn
// must still answer.
func (r *Runner) memoryFiles(ctx context.Context, cfg agent.Config, trigger agent.Trigger) []postgres.MemoryFile {
	if r.opts.Memories == nil {
		return nil
	}
	files, err := r.opts.Memories.ListMemoryFiles(ctx, cfg.ID, memoryScopeOf(trigger))
	if err != nil {
		r.log.WarnContext(ctx, "chatloop: memory file list failed", "agent_id", cfg.ID, "error", err)
		return nil
	}
	return files
}

// memoryScope turns a trigger's project into the scope a memory read uses:
// uuid.Nil means the global (project-less) scope, matched with IS NULL rather
// than "any project", so one project's memories never surface in another.
func memoryScopeOf(trigger agent.Trigger) *uuid.UUID {
	if trigger.ProjectID == uuid.Nil {
		return nil
	}
	id := trigger.ProjectID
	return &id
}

// retrieveSources runs the turn's automatic knowledge search for an 'auto'-mode
// agent. Every failure — and every non-'auto' mode — is a reason not to search,
// never a reason to fail the turn: the model can still call rag_search itself,
// and a library that is down must not cost the user their reply.
func (r *Runner) retrieveSources(ctx context.Context, cfg agent.Config, trigger agent.Trigger) []ragclient.Fragment {
	if cfg.RagMode != agent.RagModeAuto || r.opts.Retrieval == nil {
		return nil
	}
	query := strings.TrimSpace(trigger.Message)
	if query == "" {
		return nil
	}
	fragments, err := r.opts.Retrieval.Search(ctx, cfg.ID, query, sourceTopK)
	if err != nil {
		r.log.WarnContext(ctx, "chatloop: knowledge search failed", "agent_id", cfg.ID, "error", err)
		return nil
	}
	return fragments
}

// emitRAGSources records what 'auto' mode retrieved for this turn, numbered
// exactly as the Sources section numbered it, so the transcript can show the
// passage behind a reply's [n] marker. Silent when nothing was kept: an empty
// source list would only tell the user a search ran and found nothing.
func (r *Runner) emitRAGSources(onEvent func(acp.Event), query string, fragments []ragclient.Fragment) {
	picked := selectSources(fragments)
	if len(picked) == 0 {
		return
	}
	event := RAGSourcesEvent{
		Query:     strings.TrimSpace(query),
		Fragments: make([]SourceFragment, 0, len(picked)),
	}
	for i, f := range picked {
		event.Fragments = append(event.Fragments, SourceFragment{
			Index:      i + 1,
			ChunkID:    f.ChunkID,
			DocumentID: f.DocumentID,
			KBID:       f.KBID,
			KBName:     f.KBName,
			SourceName: f.SourceName,
			SourceURL:  f.SourceURL,
			Heading:    f.Heading,
			ChunkIndex: f.ChunkIndex,
			Score:      f.Score,
			Content:    f.Content,
		})
	}
	r.emit(onEvent, acp.UpdateRAGSources, event)
}

// callTool runs one tool call under its own timeout so one hung server
// can't consume the turn's budget.
func (r *Runner) callTool(ctx context.Context, tools Toolset, call ToolCall) (string, error) {
	toolCtx, cancel := context.WithTimeout(ctx, defaultToolTimeout)
	defer cancel()
	return tools.Call(toolCtx, call.Name, call.Arguments)
}

// decryptAPIKey decrypts the agent's stored LLM API key. Never logs it.
func (r *Runner) decryptAPIKey(cfg agent.Config) (string, error) {
	if strings.TrimSpace(cfg.LLMAPIKeySecret) == "" {
		return "", fmt.Errorf("chatloop: agent %s has no llm_api_key", cfg.ID)
	}
	if r.opts.Encryptor == nil {
		return "", errors.New("chatloop: no secret encryptor configured")
	}
	key, err := r.opts.Encryptor.Decrypt(cfg.LLMAPIKeySecret)
	if err != nil {
		return "", fmt.Errorf("chatloop: decrypt agent %s llm api key: %w", cfg.ID, err)
	}
	return key, nil
}

// emit marshals one event payload and hands it to the caller's sink, which
// persists and publishes it exactly as it does for a sandbox event.
func (r *Runner) emit(onEvent func(acp.Event), kind acp.SessionUpdateKind, payload any) {
	if onEvent == nil {
		return
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		r.log.Warn("chatloop: failed to encode event", "kind", kind, "error", err)
		return
	}
	onEvent(acp.Event{Kind: kind, Raw: raw})
}

// toolCallUpdate mirrors acp.ToolCallUpdate's JSON shape (that type's own
// Content field is unexported, so it can't be constructed from here).
type toolCallUpdate struct {
	ToolCallID string            `json:"toolCallId"`
	Status     string            `json:"status"`
	Content    []toolCallContent `json:"content"`
}

type toolCallContent struct {
	Type    string           `json:"type"`
	Content acp.ContentBlock `json:"content"`
}

// toolTitle is what the transcript's tool-call row shows: the tool's name,
// plus a short hint of its arguments when there are any.
func toolTitle(call ToolCall) string {
	args := strings.TrimSpace(string(call.Arguments))
	if args == "" || args == "{}" {
		return call.Name
	}
	return call.Name + " " + truncate(args, 120)
}

func orDefault(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

func usageOrNil(usage *acp.Usage, reported bool) *acp.Usage {
	if !reported {
		return nil
	}
	return usage
}
