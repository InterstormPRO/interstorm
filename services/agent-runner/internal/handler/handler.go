// Package handler wires a decoded trigger or control message to the
// executor, Postgres, and the Valkey publishers — the actual behavior
// cmd/agent-runner's main.go just constructs and hands to
// messaging.Consumer. Split out from package main so it's importable by
// tests (including test/e2e's real-infra suite) instead of only reachable
// by running the whole binary.
package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/acp"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/acpbridge"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/agent"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/artifactclient"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/bundledskills"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/chatloop"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/chatsandbox"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/config"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/convlock"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/executor"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/messaging"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/registry"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/repository/postgres"
)

// sessionInfoTimeout bounds the best-effort SessionInfo call below —
// deliberately short and independent of the turn's own ctx (which lives
// until process shutdown here, not until the turn ends: see Handle's
// caller in messaging.Consumer). Every other acp.Client call in this
// codebase is bounded by executor's turnCtx/timeoutFor for exactly the
// reason defaultTimeoutMinutes's doc comment gives — acp.Client has no
// timeout of its own, so an unresponsive goose would otherwise wedge this
// turn's goroutine (and whatever lock/semaphore slot it holds) until
// process shutdown. A metadata read like session/info should return in
// well under a second against a healthy peer; 10s is generous headroom,
// not a real turn's worth of patience — this is a naming nicety, not
// something worth blocking capacity over.
const sessionInfoTimeout = 10 * time.Second

// Handler is messaging.Handler and messaging.ControlHandler both — one
// instance shared across every trigger and control message the process
// handles. Exported (unlike the "Handler" name might suggest is needed for
// a single-binary command) specifically so tests can drive Handle/
// HandleControl directly against a real or fake backing store — see
// test/e2e/trigger_orchestration_test.go for Handle driven against real
// infrastructure.
type Handler struct {
	Gate          config.Gate
	AgentRepo     *postgres.AgentRepository
	ConvRepo      *postgres.ConversationRepository
	BundledSkills *bundledskills.Client
	Publisher     *messaging.Publisher
	Executor      *executor.Executor
	// ChatLoop runs agent_type=chat turns — an in-process model loop with
	// MCP tools instead of a goose sandbox (see Handle's branch on
	// cfg.AgentType and internal/chatloop's package doc comment). Shares
	// onEvent/onReady with Executor, so persistence, paragraph buffering,
	// realtime and turn_end/turn_usage all stay in one place.
	ChatLoop      *chatloop.Runner
	InFlight      *registry.Conversations
	ChatSandboxes *chatsandbox.Registry
	// ProviderCLIEnvClients keeps a provider_cli environment conversation's
	// *acp.Client alive across turns, the same way ChatSandboxes does for
	// ephemeral chat conversations — see keepProviderCLIClientAlive's own
	// doc comment for why this exists: docs/ai-agent/environment-management.
	// md's "no new in-memory registry" design choice holds for ordinary
	// llm/acp environment agents (goose replays its own stored history on
	// session/load regardless of which connection attaches), but not for a
	// CLI provider like claude-code, whose manages_own_context()=true opts
	// out of that replay and whose own memory lives entirely in a spawned
	// subprocess that goose's session/load handler unconditionally rebuilds
	// from scratch on every fresh connection — confirmed directly
	// (2026-09-04) against a real goose serve + claude-code instance: a
	// planted value survived two session/prompt calls on the same
	// connection, but was gone the instant a second connection resumed via
	// session/load. Reusing chatsandbox.Registry's type rather than a
	// bespoke one — its State shape (Client/SessionID/ProjectID/
	// ActorAccountID/LastActiveAt, Handle left nil) already fits exactly, and
	// avoids a second idle-cache implementation to keep in sync.
	ProviderCLIEnvClients *chatsandbox.Registry
	ACPDispatcher         *acpbridge.Dispatcher
	ACPRegistry           *acpbridge.Registry
	// EnvironmentRepo bumps last_active_at for a trigger.EnvironmentID
	// conversation's turn (see tearDownSandbox) — nil in tests/tooling that
	// never attach a conversation to an environment, which never reach the
	// code paths that read it.
	EnvironmentRepo *postgres.EnvironmentRepository
	// Artifacts uploads the files an escalated (Code Interpreter) turn left
	// behind in its sandbox and lists the ones the model attached itself
	// through the MCP tool тАФ phase 4.8's artifacts-in-chat. Nil (or
	// disabled) in a deployment without INTERSTORM_API_URL, in which case no
	// attachment events are produced at all.
	Artifacts *artifactclient.Client
	Log       *slog.Logger

	// resumeLocks serializes, per conversation_id, Handle's "register
	// in-flight then read the paused sandbox" sequence against
	// TeardownPausedChatSandbox's "check in-flight then pop the paused
	// sandbox" sequence — see resumeLock's doc comment for the race this
	// closes. Lazily built (not a constructor-only field) so every
	// existing Handler{...} struct literal — cmd/agent-runner/main.go and
	// four test/e2e files — keeps working unchanged.
	resumeLocksOnce sync.Once
	resumeLocks     *convlock.Locks
}

// resumeLock returns this Handler's per-conversation resume/teardown lock,
// building it on first use.
func (h *Handler) resumeLock() *convlock.Locks {
	h.resumeLocksOnce.Do(func() { h.resumeLocks = convlock.New() })
	return h.resumeLocks
}

// turnUserMessage is the user_message text this trigger should record, and
// whether it should record one at all.
//
// Two cases say no. A regenerate replay: services/api has already appended the
// turn_restarted boundary that hides the answer being replaced, and the original
// question is still in the transcript, so writing the message again would show
// the person's own message twice. And an empty message — the task-assigned
// fallback prompt no human ever typed (see
// prompt.buildInitialMessage's taskAssignedDefault).
func turnUserMessage(trigger agent.Trigger) (string, bool) {
	if trigger.Regenerate {
		return "", false
	}
	msg := strings.TrimSpace(trigger.Message)
	if msg == "" {
		return "", false
	}
	return msg, true
}

// Handle runs one conversation turn for trigger, dispatching to the ACP
// bridge instead when the trigger's agent is an acp-type agent.
func (h *Handler) Handle(ctx context.Context, trigger agent.Trigger) error {
	if !h.Gate.Allowed(trigger.AgentID) {
		// Not ours to run — ack (via returning nil) and drop it. agent-runner
		// is the only consumer of interstorm:agent:triggers now, so a
		// disallowed agent's trigger is simply never processed by anyone —
		// see config.Gate's doc comment on what AllowedAgentIDs is actually
		// for now that it's no longer coordinating against a second
		// service. Applies uniformly to llm- and acp-type triggers alike.
		return nil
	}

	// Chat conversations are owner-private: their realtime events must route
	// to the owner's user room, not the project room. Resolve the owner user
	// id once here (sessionless triggers have ChatSessionID == nil and keep a
	// nil ActorAccountID, staying project-shared) so both the llm path and the
	// acp dispatch path below publish the right room.
	if trigger.ChatSessionID != nil {
		_, ownerAccountID, err := h.ConvRepo.GetConversationRealtimeContext(ctx, trigger.ConversationID)
		if err != nil {
			return fmt.Errorf("resolve realtime owner for conversation %s: %w", trigger.ConversationID, err)
		}
		trigger.ActorAccountID = ownerAccountID
	}

	cfg, err := h.AgentRepo.FindByID(ctx, trigger.AgentID)
	if err != nil {
		if errors.Is(err, postgres.ErrNotLLMAgent) {
			// Not an llm-type agent — dispatch_acp_trigger's job instead of
			// run_conversation's, mirrors worker.py's _process_trigger
			// branching on agent_config.agent_type.
			return h.dispatchACP(ctx, trigger)
		}
		// Anything else (DB down, agent genuinely missing) — leave the
		// message unacknowledged so it's retried once the transient
		// condition (if it is one) clears, matching Handler's contract.
		return fmt.Errorf("resolve agent %s: %w", trigger.AgentID, err)
	}

	// Marked "running" before loading bundled skills below, not after —
	// mirrors run_conversation's own ordering (it wrote RUNNING before
	// loading default skills) so a load failure is caught by this
	// function's own error handling and surfaced as a visible "failed"
	// status, rather than leaving the conversation's status untouched at
	// whatever it was pre-trigger. Without this ordering, a transient
	// services/api outage during BundledSkills.Load left conversations
	// stuck indefinitely with no visible error and no retry — this
	// service's Valkey consumer has no XCLAIM/XAUTOCLAIM reclaim logic, so
	// a message left unacknowledged on error is never actually redelivered.
	if err := h.ConvRepo.UpdateStatus(ctx, trigger.ConversationID, "running", nil); err != nil {
		return fmt.Errorf("mark conversation %s running: %w", trigger.ConversationID, err)
	}

	// Bundled skills (e.g. `interstorm`, `interstorm-do`) are always-active scaffolding
	// that mirrors services/ai-agent's builder.load_default_skills() —
	// without it, an agent has no instructions telling it a linked repo
	// exists or how to reach it (list_repositories/clone_repository), and
	// silently starts working against an empty sandbox. Prepended ahead of
	// cfg.Skills so per-agent customizations still render after it. Nil
	// only in tooling that doesn't wire a INTERSTORM_API_URL (see test/e2e's
	// Handler construction) — real deployments always set it.
	var bundledSkills []agent.Skill
	if h.BundledSkills != nil {
		bundled, err := h.BundledSkills.Load(ctx)
		if err != nil {
			errMsg := fmt.Sprintf("failed to load bundled skills: %v", err)
			if statusErr := h.ConvRepo.UpdateStatus(ctx, trigger.ConversationID, "failed", &errMsg); statusErr != nil {
				h.Log.Warn("agent-runner: failed to record failure status after a bundled-skills load error",
					"conversation_id", trigger.ConversationID, "error", statusErr)
			}
			h.publishTerminalStatus(ctx, trigger.ProjectID, trigger.ConversationID, trigger.ActorAccountID, "failed", "agent.conversation.failed")
			h.Log.Error("agent-runner: failed to load bundled skills",
				"conversation_id", trigger.ConversationID, "agent_id", trigger.AgentID, "error", err)
			// The failure is already recorded and visible, so ack (return
			// nil) rather than leave it stuck redelivering forever — same
			// contract every other terminal failure in this function uses.
			return nil
		}
		bundledSkills = bundled
	}

	h.Log.Info("agent-runner: running conversation",
		"conversation_id", trigger.ConversationID, "agent_id", trigger.AgentID)

	// isChat gates every piece of continuity behavior below — mirrors
	// executor.py's is_chat, computed once at the top of run_conversation
	// for the same reason. Only an *ephemeral* chat_message conversation
	// ever pauses between turns (see the isChat branch below); every other
	// trigger type, and a chat_message conversation attached to a static
	// environment, is torn down after its one turn exactly as before this
	// feature existed.
	isChat := trigger.TriggerType == agent.TriggerChatMessage

	// Code Interpreter (phase 3): a chat conversation whose composer toggle
	// is on runs each turn through its llm-type twin's sandbox instead of
	// the in-process chat loop — see migration 000097_chat_mode.sql and
	// escalationConfig's doc comment. isChat stays true either way, so the
	// turn still ends "paused" with its sandbox kept alive between replies;
	// escalation changes *where* a turn executes, not the conversation's
	// chat lifecycle.
	escalatedCfg, err := h.escalationConfig(ctx, trigger, cfg)
	if err != nil {
		return fmt.Errorf("resolve code interpreter escalation for conversation %s: %w", trigger.ConversationID, err)
	}

	// The bundled self-verify skill is only meaningful inside an escalated
	// sandbox: it tells the agent to prove a code answer before replying,
	// which the chat loop (no sandbox, no tools) cannot do at all. Offered
	// only when the chat agent's own switch allows it — read from cfg, the
	// *chat* agent, so toggling it in settings takes effect on the twin's
	// very next turn.
	if escalatedCfg == nil || !cfg.SelfVerifyEnabled {
		bundledSkills = withoutSkillNamed(bundledSkills, selfVerifySkillName)
	}

	// artifact-builder (phase 4.8) is the "plan, build, check, attach"
	// instruction for turning a request into a real file. It only means
	// something where files can be written - the chat loop has neither a
	// filesystem nor tools - so a plain chat turn drops it, while an
	// escalated turn and every llm-type agent's own conversation keep it.
	if isChat && escalatedCfg == nil {
		bundledSkills = withoutSkillNamed(bundledSkills, artifactBuilderSkillName)
	}

	// Prepended ahead of each agent's own skills so per-agent
	// customizations still render after the bundled scaffolding. The twin
	// already carries copies of the chat agent's own skills (services/api's
	// EnsureEscalationAgent), so it gets the same bundled prefix the chat
	// loop would have seen.
	cfg.Skills = append(bundledSkills, cfg.Skills...)
	if escalatedCfg != nil {
		escalatedCfg.Skills = append(bundledSkills, escalatedCfg.Skills...)
	}

	// Derived, cancellable independently of ctx (the consumer's own
	// lifetime context) so HandleControl can interrupt just this one
	// conversation's turn via InFlight.Interrupt — see registry.Conversations.
	//
	// Registered *before* the ChatSandboxes.Get below, not after: this is
	// what makes this conversation visible as in-flight (InFlight.IsRegistered)
	// to a concurrent TeardownPausedChatSandbox call (the idle reaper or a
	// stop control message) before this turn reads — and starts relying on
	// — a reference to the paused sandbox. Registering afterward left a
	// window where a concurrent teardown could see IsRegistered==false and
	// stop/pop the very sandbox this turn had already read a handle to.
	runCtx, cancelRun := context.WithCancel(ctx)

	// Register-then-Get itself still isn't safe on its own: IsRegistered and
	// Pop in TeardownPausedChatSandbox are two separate operations too (see
	// that function's own comment), so a concurrent stop control message or
	// idle-reaper tick could observe IsRegistered==false *before* the
	// Register call below runs, decide to proceed, and then Pop (and tear
	// down) the very sandbox this turn reads a handle to via Get —
	// regardless of Register having already happened by the time Get runs.
	// resumeLock closes that gap by making "Register+Get" and
	// TeardownPausedChatSandbox's "IsRegistered-check+Pop" mutually
	// exclusive for this conversation_id: whichever side gets there first
	// completes its whole sequence before the other can begin, so they can
	// no longer interleave into a torn-down-mid-use sandbox. Held only
	// across these two fast, in-memory-map calls — not the rest of this
	// turn — so it doesn't stand between a stop message and an
	// already-in-flight turn the way the per-conversation trigger lock in
	// messaging.Consumer deliberately doesn't either.
	var resume *chatsandbox.State
	regToken := func() uint64 {
		unlock := h.resumeLock().Lock(trigger.ConversationID)
		defer unlock()

		tok := h.InFlight.Register(trigger.ConversationID, cancelRun)
		switch {
		case escalatedCfg != nil:
			// A code_interpreter turn runs goose in a real sandbox even
			// though the triggered agent is chat-type, so its continuity
			// lives in ChatSandboxes exactly like an ordinary llm chat
			// turn — checked before the chat case below, whose "nothing to
			// resume" would otherwise shadow it. A Get, not Pop, for the
			// same reason that case's own comment gives.
			resume, _ = h.ChatSandboxes.Get(trigger.ConversationID)
		case cfg.AgentType == agent.AgentTypeChat:
			// Nothing to resume: a chat-type turn keeps no in-memory state
			// at all — every turn rebuilds its context from
			// agent_conversation_events (see chatloop's package doc
			// comment), so there is no client, session or sandbox handle to
			// carry over. Checked first so isChat below can't match it.
		case cfg.AgentType == agent.AgentTypeProviderCLI:
			// Checked before isChat below, not after: a provider_cli agent
			// is always environment-attached (Run's own guard enforces
			// this), but its trigger_type can still be chat_message —
			// exactly the same trigger a chat-sandbox conversation uses —
			// so isChat alone can't distinguish them. A provider_cli
			// conversation is never registered in ChatSandboxes in the
			// first place (keepSandboxAlive's own EnvironmentID guard), so
			// falling into that case here would always find nothing and
			// silently cold-start every single turn — exactly the bug this
			// registry exists to fix. Same Get-not-Pop reasoning as isChat
			// below, against the separate ProviderCLIEnvClients registry
			// instead — see that field's own doc comment for why
			// provider_cli environment conversations need this at all when
			// ordinary environment conversations don't.
			resume, _ = h.ProviderCLIEnvClients.Get(trigger.ConversationID)
		case isChat:
			// A plain Get, not Pop — the entry (if any) stays live in the
			// registry for this turn's *entire* duration, not just until
			// the run starts, so a heartbeat control message arriving
			// mid-turn can still find and refresh it (see HandleControl's
			// ControlHeartbeat case). Mirrors run_conversation's
			// resume_state = chat_sandboxes.get(...).
			resume, _ = h.ChatSandboxes.Get(trigger.ConversationID)
		}
		return tok
	}()

	defer func() {
		h.InFlight.Unregister(trigger.ConversationID, regToken)
		cancelRun()
	}()

	// First escalated turn: the twin's sandbox has never seen this
	// conversation, so carry the chat transcript into it — rendered to a
	// file by executor.coldStart and pointed at by the first prompt (see
	// executor/conversation_context.go). Only when there is no resumed
	// sandbox: one that already ran an escalated turn has both the file and
	// goose's own session history, and resending either would duplicate it.
	if escalatedCfg != nil && resume == nil {
		msgs, err := h.ConvRepo.RecentMessages(ctx, trigger.ConversationID, conversationContextMessageLimit)
		if err != nil {
			return fmt.Errorf("load conversation history for escalation of %s: %w", trigger.ConversationID, err)
		}
		trigger.ConversationContext = renderConversationContext(msgs)
	}

	// Seeded from existing history, not always 0 — event_index is unique for
	// a conversation's entire lifetime, not just this turn. Only matters
	// once a conversation can span multiple turns (chat continuity), but
	// getting it right now avoids a silent duplicate-index bug the day that
	// lands. Mirrors executor.py's _AtomicCounter, seeded from
	// get_next_event_index.
	eventIndex, err := h.ConvRepo.NextEventIndex(ctx, trigger.ConversationID)
	if err != nil {
		return fmt.Errorf("get next event index for conversation %s: %w", trigger.ConversationID, err)
	}

	// persistAndPublish writes one durable conversation_events row and
	// broadcasts it in full over realtime — the common path for the user's
	// own message, each paragraph of the agent's reply, tool calls, and
	// tool call updates. id/createdAt are generated once here (not left to
	// InsertEvent's own defaults) specifically so the exact same identity
	// goes out over realtime too — see InsertEvent's doc comment on why
	// that matters: without it, the frontend has no way to construct the
	// same AgentConversationEvent client-side that a later GET
	// .../events call would return, and has to re-fetch instead of
	// appending the live event directly.
	persistAndPublish := func(eventType, eventSource string, payload []byte) {
		id := uuid.New()
		createdAt := time.Now().UTC()
		// The durable record read back by services/api's
		// ListConversationEvents (agent_repository.go) — the frontend's
		// conversation history on page load/reload. Mirrors executor.py's
		// persist_conversation_event, which writes here directly rather
		// than via any stream (nothing consumes interstorm:agent:events for this
		// purpose — see PublishEvent's own doc comment). Without this call,
		// a conversation run by this service has no history to show once
		// nobody is watching it live.
		if err := h.ConvRepo.InsertEvent(
			ctx, id, trigger.ConversationID, eventType, eventSource, eventIndex, payload, createdAt,
		); err != nil {
			h.Log.Warn("agent-runner: failed to persist event",
				"conversation_id", trigger.ConversationID, "error", err)
		}
		if pubErr := h.Publisher.PublishEvent(
			ctx, trigger.ConversationID, trigger.ProjectID,
			eventType, eventSource, eventIndex, payload, "running",
		); pubErr != nil {
			h.Log.Warn("agent-runner: failed to publish event",
				"conversation_id", trigger.ConversationID, "error", pubErr)
		}
		// The actual live-UI-update path — see PublishEvent's doc comment
		// on why that call alone doesn't reach the frontend. Carries the
		// full row (id/event_type/event_source/payload/created_at), not
		// just event_index, so the frontend can append it directly to its
		// local event list instead of treating this as a mere "something
		// changed, go re-fetch" signal — that used to mean one HTTP GET per
		// realtime message, which added up fast across a whole streamed
		// reply. See apps/web/src/hooks/use-project-realtime.ts.
		if pubErr := h.Publisher.PublishRealtime(
			ctx, trigger.ProjectID, trigger.ConversationID,
			"agent."+strings.ToLower(eventType),
			map[string]any{
				"id":           id.String(),
				"event_index":  eventIndex,
				"event_type":   eventType,
				"event_source": eventSource,
				"payload":      json.RawMessage(payload),
				"created_at":   createdAt.Format(time.RFC3339Nano),
			},
			trigger.ActorAccountID,
		); pubErr != nil {
			h.Log.Warn("agent-runner: failed to publish realtime event",
				"conversation_id", trigger.ConversationID, "error", pubErr)
		}
		eventIndex++
	}

	// Records the user's own message as a conversation event before the
	// agent's reply starts. services/ai-agent's OpenHands SDK did this
	// automatically — every conversation.send_message call generated its
	// own MessageEvent; ACP has no equivalent (session/prompt is one-way,
	// so Goose never echoes back what it was asked), so this service has
	// to record it explicitly or a chat conversation's history never shows
	// what the user actually said. Every trigger type with real message
	// text gets one, not just chat_message — the empty-message default a
	// bare task-assignment trigger falls back to (see
	// prompt.buildInitialMessage's taskAssignedDefault) is deliberately
	// NOT recorded here, since no human actually said anything in that
	// case.
	// A regenerate is the exception: services/api already appended its
	// turn_restarted boundary above this turn's question and told the transcript
	// to hide the answer that follows it, so writing the message again would put
	// the person's own question in the thread twice. The prompt still carries the
	// text (buildInitialMessage reads trigger.Message unchanged) — only the
	// duplicate row is skipped.
	if msg, record := turnUserMessage(trigger); record {
		fields := map[string]any{"content": map[string]any{"type": "text", "text": msg}}
		if len(trigger.ContextItems) > 0 {
			fields["context_items"] = trigger.ContextItems
		}
		if len(trigger.AttachmentIDs) > 0 {
			// Ids only: the bytes live in the API's object store and the thread's
			// own attachment cards read names back from the conversation's
			// attachment list. Putting a file in a transcript row would be the
			// megabyte-in-the-queue mistake the trigger payload deliberately avoids.
			fields["attachment_ids"] = trigger.AttachmentIDs
		}
		userPayload, _ := json.Marshal(fields)
		persistAndPublish("user_message", "user", userPayload)
	}

	// Buffers an in-progress reply's text across the many small ACP
	// notifications Goose streams it as, and only persists/broadcasts it a
	// paragraph at a time — see flushChunkBuf and onEvent below for where
	// a paragraph boundary is decided. Persisting (and, worse, broadcasting
	// over realtime) every individual chunk produced dozens of rows and
	// realtime messages for what a user experiences as one continuous
	// reply; this collapses them back down without losing anything, since
	// eventsToThreadMessages already concatenates consecutive
	// agent_message_chunk parts into one block regardless of how many rows
	// they came from.
	var chunkBuf strings.Builder
	// The turn's reply text, kept only as a tail: artifact reporting needs to know
	// whether the reply promised a file (claimsFile), and a long answer's earlier
	// paragraphs say nothing about the file it ended up naming. Bounded so a turn
	// never holds a second copy of its own output.
	var replyTail strings.Builder
	appendReply := func(s string) {
		if s == "" {
			return
		}
		replyTail.WriteString(s)
		const replyTailLimit = 8 << 10
		if replyTail.Len() > replyTailLimit {
			all := replyTail.String()
			tail := all[len(all)-replyTailLimit:]
			// Trim to a rune boundary — a cut mid-sequence would put U+FFFD in
			// the middle of a word claimsFile is matching on.
			for len(tail) > 0 && tail[0]&0xC0 == 0x80 {
				tail = tail[1:]
			}
			replyTail.Reset()
			replyTail.WriteString(tail)
		}
	}
	flushChunkBuf := func() {
		if chunkBuf.Len() == 0 {
			return
		}
		text := chunkBuf.String()
		chunkBuf.Reset()
		payload, _ := json.Marshal(map[string]any{
			"content": map[string]any{"type": "text", "text": text},
		})
		persistAndPublish("agent_message_chunk", "agent", payload)
	}
	// Set on every event the turn produces (a reply chunk or a tool call) —
	// used below to detect a turn that ends with no runErr and stopReason
	// "end_turn" but zero visible content. That combination is reachable:
	// goose can exhaust its own internal retries against a failing LLM
	// provider (observed live: an OpenRouter account out of credits) and
	// still answer session/prompt as an ordinary successful, empty turn
	// with no ACP-level error to catch — see acp.ClassifyProviderError's
	// doc comment for the error-carrying case this doesn't cover. Without
	// this check, such a turn leaves the conversation looking like the
	// agent simply never replied, with no error surfaced anywhere in the UI.
	producedOutput := false
	// Captured from the last UpdateUsage notification seen during the turn
	// (there's normally at most one, near the turn's end) — see acp.
	// UpdateUsage's doc comment on why this is already the session's
	// cumulative cost, not a per-turn delta that needs summing the way
	// result.Usage's token counts do below.
	var latestCostUSD *float64
	onEvent := func(e acp.Event) {
		if e.Kind == acp.UpdateUsage {
			// Not routed through persistAndPublish: a usage snapshot has no
			// place in the chat transcript, and isn't itself the "turn
			// produced output" signal producedOutput exists to track (see
			// its own doc comment above) — recorded, but this must return
			// before that flag is set.
			var u acp.UsageUpdate
			if err := json.Unmarshal(e.Raw, &u); err != nil {
				h.Log.Warn("agent-runner: failed to decode usage_update",
					"conversation_id", trigger.ConversationID, "error", err)
				return
			}
			if u.Cost != nil {
				cost := u.Cost.Amount
				latestCostUSD = &cost
			}
			return
		}
		if e.Kind == acp.UpdateRAGSources {
			// The passages 'auto' mode retrieved are metadata about the turn,
			// like usage: they belong in the transcript (the thread's sources
			// block and its [n] markers are built from this event) but are not
			// the agent's own output, so this must return before
			// producedOutput is set — a turn that only retrieved and then
			// failed to answer must still surface the empty-reply notice below.
			flushChunkBuf()
			persistAndPublish(string(e.Kind), "agent", e.Raw)
			return
		}
		producedOutput = true
		if e.Kind == acp.UpdateAgentMessageChunk {
			var chunk acp.AgentMessageChunk
			if err := json.Unmarshal(e.Raw, &chunk); err != nil {
				h.Log.Warn("agent-runner: failed to decode agent_message_chunk",
					"conversation_id", trigger.ConversationID, "error", err)
				return
			}
			chunkBuf.WriteString(chunk.Content.Text)
			appendReply(chunk.Content.Text)
			// "\n\n" is the paragraph boundary — the same one Markdown
			// itself uses to separate blocks, so this lines up with how
			// the reply actually reads once rendered, not an arbitrary
			// chunk-count or byte-length cutoff.
			if strings.Contains(chunk.Content.Text, "\n\n") {
				flushChunkBuf()
			}
			return
		}
		// A tool call (or any other event type) interrupts whatever
		// paragraph of reply text was accumulating — flush it first so
		// event_index ordering in the persisted history matches the order
		// things actually happened in.
		flushChunkBuf()
		persistAndPublish(string(e.Kind), "agent", e.Raw)
	}

	// Marks the point the frontend should stop showing "setting up your
	// environment" and switch to "thinking" — see executor.Run's onReady
	// doc comment. Persisted (not just published) like any other event so
	// it survives a page reload and stays visible even once older turns'
	// events page out of the frontend's loaded window.
	onReady := func() {
		persistAndPublish("environment_ready", "system", []byte("{}"))
	}

	// An escalated turn executes against the twin's config (agent_type=llm,
	// so runTurn dispatches to Executor instead of the chat loop) while
	// every status/teardown decision below keeps reading the chat agent's
	// own cfg — the conversation's lifecycle is still a chat one.
	runCfg := *cfg
	if escalatedCfg != nil {
		runCfg = *escalatedCfg
	}
	// Marks the start of the turn for artifact collection below: only files
	// this turn wrote are its artifacts, not everything already in the
	// workspace.
	turnStartedAt := time.Now().UTC()
	result, runErr := h.runTurn(runCtx, runCfg, trigger, resume, onEvent, onReady)
	// Whatever's still buffered when the turn ends — successfully,
	// interrupted, or failed — is a genuine partial reply, not scratch
	// state to discard; flush it unconditionally before any of the
	// branches below run, so it's never silently lost.
	flushChunkBuf()
	// Artifacts (phase 4.8): a turn can have produced files on either path — a
	// sandbox or environment turn through its workspace, a fast chat turn through
	// the model's own MCP tools (attach_conversation_file, generate_image).
	// result.Handle is nil for the chat loop and for a conversation attached to a
	// static environment; the collector resolves the real target from the trigger
	// either way, which is what makes an environment-backed turn's files get
	// collected at all. Runs on a failed turn too — a turn that died halfway may
	// still have left a finished file behind — and it runs before any teardown
	// below and before turn_end is recorded, keeping the thread's last event the
	// turn boundary.
	//
	// An interrupted turn is the exception, and it is skipped rather than
	// reported: runCtx is already canceled, so nothing could be collected or
	// uploaded anyway, and a person who pressed Stop was never promised a file.
	if !errors.Is(runErr, context.Canceled) {
		h.publishTurnArtifacts(runCtx, trigger, runCfg.ID, result.Handle, turnStartedAt, runErr != nil, replyTail.String(), persistAndPublish)
	}
	if runErr != nil {
		// A canceled runCtx means HandleControl's Interrupt actually fired
		// for this conversation (agent.stop/agent.pause — see registry.
		// Conversations) or the process itself is shutting down (ctx, which
		// runCtx derives from) — either way that's an intentional
		// interruption, not a failure.
		//
		// A DeadlineExceeded runCtx is executor.go's own turn timeout (see
		// defaultTimeoutMinutes) — deliberately marked "failed" here rather
		// than mirroring executor.py's _post_turn_status, which maps an
		// analogous polling timeout to a *successful* "finished" status.
		// That read as more confusing than useful to carry forward: a
		// timed-out turn that never actually completed looks identical to
		// one that did, from the conversation's own status field.
		if errors.Is(runErr, context.Canceled) {
			// Which control message actually fired — see registry.
			// Conversations.TakeReason. Must be read before InFlight.
			// Unregister (deferred above) clears it; "not found" (e.g. ctx
			// itself was canceled by process shutdown, not a control
			// message) fails safe to a full stop rather than assuming a
			// pause and leaving a container no one will ever reattach to.
			reason, ok := h.InFlight.TakeReason(trigger.ConversationID)
			if !ok {
				reason = registry.ReasonStop
			}

			if isChat && trigger.EnvironmentID == nil && reason == registry.ReasonPause {
				// Interrupt-only pause — mirrors _keep_sandbox_alive's
				// is_chat && !errored && !shutdown case (a pause is never
				// "errored" or "shutdown"): keep the sandbox alive for the
				// conversation's next reply instead of tearing it down.
				//
				// Scoped to EnvironmentID == nil like the natural-finish
				// branch below: a chat conversation attached to a static
				// environment must still end this turn in a terminal status
				// (see that branch's own doc comment), so an interrupt for
				// one of these falls through to the full stop below instead.
				h.keepSandboxAlive(trigger, result)
				if err := h.ConvRepo.UpdateStatus(ctx, trigger.ConversationID, "paused", nil); err != nil {
					h.Log.Warn("agent-runner: failed to record paused status",
						"conversation_id", trigger.ConversationID, "error", err)
				}
				h.publishNonTerminalStatus(ctx, trigger, "agent.conversation.paused")
				h.Log.Info("agent-runner: conversation paused (chat sandbox kept alive)",
					"conversation_id", trigger.ConversationID)
				return nil
			}

			h.tearDownSandbox(ctx, trigger, result)
			if err := h.ConvRepo.UpdateStatus(ctx, trigger.ConversationID, "stopped", nil); err != nil {
				h.Log.Warn("agent-runner: failed to record stopped status",
					"conversation_id", trigger.ConversationID, "error", err)
			}
			h.publishTerminalStatus(ctx, trigger.ProjectID, trigger.ConversationID, trigger.ActorAccountID, "stopped", "agent.conversation.stopped")
			h.Log.Info("agent-runner: conversation stopped",
				"conversation_id", trigger.ConversationID)
			return nil
		}

		h.tearDownSandbox(ctx, trigger, result)
		errMsg := runErr.Error()
		// A rate-limit or out-of-credits response from the LLM provider
		// reads, in its raw wrapped form, as an unhelpful blob of relayed
		// HTTP status/JSON (see acp.ClassifyProviderError's doc comment) —
		// swap it for a plain-language message so the user sees what
		// actually happened instead of a generic failure. The raw error is
		// still captured below via h.Log.Error for debugging.
		kind, classified := acp.ClassifyProviderError(runErr)
		if classified {
			errMsg = kind.FriendlyMessage()
		}

		// A classified provider error is something the user can fix outside
		// this conversation (top up billing, wait out a rate limit) and
		// then just retry — unlike an unrecognized failure, it shouldn't
		// dead-end the conversation the way "failed" does (canReply goes
		// false once a conversation is terminal). Left "paused" instead, the
		// same non-terminal status a normal successful turn ends on, so the
		// composer stays enabled; the next message cold-starts a fresh
		// sandbox exactly like a brand new conversation would, since this
		// turn's (broken) sandbox was already torn down above and never
		// registered in ChatSandboxes. Scoped to isChat: "paused" and
		// canReply are chat-specific concepts (see the natural-finish
		// branch below) — a task-triggered conversation has no retry path
		// through the UI regardless of status.
		//
		// Also scoped to EnvironmentID == nil, same as the natural-finish
		// branch below: canReplyToConversation already treats every
		// environment-attached conversation as always replyable regardless
		// of status (see its own doc comment), so "paused" buys nothing
		// there and would only break the "ends every turn in a terminal
		// status" invariant those conversations otherwise hold.
		if classified && isChat && trigger.EnvironmentID == nil {
			if err := h.ConvRepo.UpdateStatus(ctx, trigger.ConversationID, "paused", &errMsg); err != nil {
				h.Log.Warn("agent-runner: failed to record paused-after-provider-error status",
					"conversation_id", trigger.ConversationID, "error", err)
			}
			h.publishNonTerminalStatus(ctx, trigger, "agent.conversation.paused")
			h.Log.Warn("agent-runner: conversation turn hit a recoverable provider error, left paused for retry",
				"conversation_id", trigger.ConversationID, "kind", kind, "error", runErr)
			return nil
		}

		if err := h.ConvRepo.UpdateStatus(ctx, trigger.ConversationID, "failed", &errMsg); err != nil {
			h.Log.Warn("agent-runner: failed to record failure status",
				"conversation_id", trigger.ConversationID, "error", err)
		}
		h.publishTerminalStatus(ctx, trigger.ProjectID, trigger.ConversationID, trigger.ActorAccountID, "failed", "agent.conversation.failed")
		// The run itself failing isn't a transient infra condition to
		// retry — the failure is already recorded, so ack (return nil)
		// rather than leave it stuck redelivering forever.
		h.Log.Error("agent-runner: conversation failed",
			"conversation_id", trigger.ConversationID, "error", runErr)
		return nil
	}

	// Carried into the UpdateStatus calls below (paused/finished) instead of
	// being persisted as a conversation_events row: it used to render as an
	// ordinary chat bubble, which looked inconsistent with a classified
	// provider error (see acp.ClassifyProviderError) — the exact same "out
	// of tokens/credits" cause renders as a plain message here but as a
	// distinct ConversationErrorBox there, purely because goose swallowed
	// this one internally instead of surfacing it as an ACP error. Routing
	// both through conversation.error_message unifies the presentation.
	var noOutputMsg *string
	if !producedOutput {
		msg := "I wasn't able to generate a reply for this message. This can happen if the LLM provider was rate-limited, out of credits, or had a temporary outage. Please try again in a moment."
		noOutputMsg = &msg
	}

	stopReasonJSON, _ := json.Marshal(map[string]string{"stopReason": result.StopReason})
	if err := h.ConvRepo.InsertEvent(
		ctx, uuid.New(), trigger.ConversationID, "turn_end", "system", eventIndex, stopReasonJSON, time.Now().UTC(),
	); err != nil {
		h.Log.Warn("agent-runner: failed to persist turn_end event",
			"conversation_id", trigger.ConversationID, "error", err)
	}
	if pubErr := h.Publisher.PublishEvent(
		ctx, trigger.ConversationID, trigger.ProjectID,
		"turn_end", "system", eventIndex, stopReasonJSON, "finished",
	); pubErr != nil {
		h.Log.Warn("agent-runner: failed to publish turn_end event",
			"conversation_id", trigger.ConversationID, "error", pubErr)
	}

	// A separate row from turn_end (not folded into its payload) so
	// services/api's conversationCols can sum input_tokens/output_tokens/
	// total_tokens and read the latest cost_usd across every turn via a
	// plain `event_type = 'turn_usage'` filter — mirrors iteration_count's
	// own live-computed-from-events pattern (see migration
	// 000026_drop_conversation_iteration_count.sql) rather than a stored,
	// incrementally-updated column on agent_conversations that could drift
	// out of sync the same way that dropped column did. Never published over
	// PublishRealtime — like turn_end, this has no place in the live chat
	// transcript.
	if result.Usage != nil || latestCostUSD != nil {
		eventIndex++
		usagePayload := map[string]any{}
		if result.Usage != nil {
			usagePayload["input_tokens"] = result.Usage.InputTokens
			usagePayload["output_tokens"] = result.Usage.OutputTokens
			usagePayload["total_tokens"] = result.Usage.TotalTokens
		}
		if latestCostUSD != nil {
			usagePayload["cost_usd"] = *latestCostUSD
		}
		usageJSON, _ := json.Marshal(usagePayload)
		if err := h.ConvRepo.InsertEvent(
			ctx, uuid.New(), trigger.ConversationID, "turn_usage", "system", eventIndex, usageJSON, time.Now().UTC(),
		); err != nil {
			h.Log.Warn("agent-runner: failed to persist turn_usage event",
				"conversation_id", trigger.ConversationID, "error", err)
		}
		if pubErr := h.Publisher.PublishEvent(
			ctx, trigger.ConversationID, trigger.ProjectID,
			"turn_usage", "system", eventIndex, usageJSON, "finished",
		); pubErr != nil {
			h.Log.Warn("agent-runner: failed to publish turn_usage event",
				"conversation_id", trigger.ConversationID, "error", pubErr)
		}
	}

	// Best-effort: copy goose's own current session title onto the
	// conversation, so the Conversations list (apps/web) can show a real
	// name instead of falling back to the agent's name. Never fails the
	// turn — a naming enhancement, not a correctness requirement — and
	// UpdateTitleFromGoose's own WHERE clause already no-ops once the user
	// has renamed the conversation directly, so no check is needed here.
	// GooseNewSessionDefaultTitle is goose's own placeholder for "nothing
	// has named this session yet" (see its doc comment) — skip persisting
	// that, so a still-unnamed conversation keeps using the frontend's
	// existing agent-name fallback instead of literally showing "New Chat".
	sessionInfoCtx, cancelSessionInfo := context.WithTimeout(ctx, sessionInfoTimeout)
	// Only a goose-backed turn has a session to read a title from — a
	// chat-type turn's result.Client is nil, and infoErr stays nil so the
	// whole block below falls through with no title to copy.
	var title string
	var infoErr error
	if result.Client != nil {
		title, infoErr = result.Client.SessionInfo(sessionInfoCtx, result.SessionID)
	}
	cancelSessionInfo()
	if infoErr != nil {
		h.Log.Warn("agent-runner: session/info failed, skipping title update",
			"conversation_id", trigger.ConversationID, "error", infoErr)
	} else if title != "" && title != acp.GooseNewSessionDefaultTitle {
		if err := h.ConvRepo.UpdateTitleFromGoose(ctx, trigger.ConversationID, title); err != nil {
			h.Log.Warn("agent-runner: failed to update conversation title from goose",
				"conversation_id", trigger.ConversationID, "error", err)
		}
	}

	if isChat && trigger.EnvironmentID == nil {
		// A natural finish for an ephemeral chat conversation pauses rather
		// than ends — mirrors _keep_sandbox_alive: is_chat && !errored &&
		// !shutdown is also true for an ordinary successful turn, not just
		// an interrupt-only pause.
		//
		// A chat conversation attached to a static environment skips this
		// and falls through to the finished/tearDownSandbox tail below
		// instead, exactly like an ACP conversation — which never reaches
		// "paused" at all (see SendChatMessage's own doc comment in
		// services/api). keepSandboxAlive's own EnvironmentID guard already
		// makes it a no-op for one of these regardless (there's no
		// in-memory resume handle to keep: every reply just re-attaches
		// fresh against the still-running container via
		// executor.coldStartEnvironment), so "paused" bought nothing here
		// but an extra, redundant non-terminal status hop before the user
		// could reply again.
		h.keepSandboxAlive(trigger, result)
		if err := h.ConvRepo.UpdateStatus(ctx, trigger.ConversationID, "paused", noOutputMsg); err != nil {
			return fmt.Errorf("mark conversation %s paused: %w", trigger.ConversationID, err)
		}
		h.publishNonTerminalStatus(ctx, trigger, "agent.conversation.paused")
		h.Log.Info("agent-runner: conversation paused (chat sandbox kept alive)",
			"conversation_id", trigger.ConversationID, "stop_reason", result.StopReason)
		return nil
	}

	// provider_cli keeps its ACP client alive across turns instead of
	// tearing it down here, same status outcome either way ("finished") —
	// see ProviderCLIEnvClients' own doc comment on why this is the one
	// agent type that needs it. Every other environment-attached agent type
	// (llm, acp) still tears down and reattaches fresh next turn, exactly as
	// before: their own provider replays history correctly on session/load
	// regardless of connection reuse, so a persistent connection would only
	// add complexity for no behavioral gain.
	if cfg.AgentType == agent.AgentTypeProviderCLI {
		h.keepProviderCLIClientAlive(ctx, trigger, result)
	} else {
		h.tearDownSandbox(ctx, trigger, result)
	}
	if err := h.ConvRepo.UpdateStatus(ctx, trigger.ConversationID, "finished", noOutputMsg); err != nil {
		return fmt.Errorf("mark conversation %s finished: %w", trigger.ConversationID, err)
	}
	h.publishTerminalStatus(ctx, trigger.ProjectID, trigger.ConversationID, trigger.ActorAccountID, "finished", "agent.conversation.finished")

	h.Log.Info("agent-runner: conversation finished",
		"conversation_id", trigger.ConversationID, "stop_reason", result.StopReason)
	return nil
}

// dispatchACP hands trigger off to its acp-type agent's connected local
// bridge — mirrors worker.py's _process_trigger branching to
// dispatch_acp_trigger. Returns nil (not found) the same way the caller's
// prior ErrNotLLMAgent no-op did if trigger.AgentID turns out not to name
// an acp-type agent either (a routing bug upstream, not something to
// surface as a retryable failure).
func (h *Handler) dispatchACP(ctx context.Context, trigger agent.Trigger) error {
	cfg, err := h.AgentRepo.FindACPByID(ctx, trigger.AgentID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return fmt.Errorf("resolve acp agent %s: %w", trigger.AgentID, err)
	}
	return h.ACPDispatcher.DispatchTrigger(ctx, trigger, cfg)
}

// dispatchACPControl forwards a stop_turn/pause_turn control message to
// conversationID's owning agent's bridge, if that agent turns out to be
// acp-type — mirrors worker.py's _handle_control checking
// get_conversation_agent_type before falling through to
// acp_bridge.dispatch. Returns false (nothing dispatched) for an llm-type
// or unresolvable conversation, letting HandleControl's caller continue to
// its own next fallback.
func (h *Handler) dispatchACPControl(ctx context.Context, conversationID uuid.UUID, messageType string) bool {
	agentID, agentType, err := h.ConvRepo.GetConversationAgentType(ctx, conversationID)
	if err != nil {
		return false
	}
	if agentType != "acp" {
		return false
	}
	dispatched, err := h.ACPRegistry.Dispatch(ctx, agentID, map[string]any{
		"type":            messageType,
		"conversation_id": conversationID.String(),
	})
	if err != nil {
		h.Log.Warn("agent-runner: failed to dispatch control message to acp bridge",
			"conversation_id", conversationID, "agent_id", agentID, "type", messageType, "error", err)
		return false
	}
	return dispatched
}

// runTurn dispatches one turn to whichever execution path the agent's type
// calls for: an in-process chatloop for agent_type=chat, goose-over-ACP (in
// a sandbox, or attached to a static environment) for everything else.
//
// The two Results are deliberately shaped alike — a chat turn simply never
// has a Handle, Client or SessionID, since nothing here spins up a sandbox
// or an ACP session — so every status/teardown decision in Handle stays
// written once, for both paths.
func (h *Handler) runTurn(ctx context.Context, cfg agent.Config, trigger agent.Trigger, resume *chatsandbox.State, onEvent func(acp.Event), onReady func()) (executor.Result, error) {
	if cfg.AgentType != agent.AgentTypeChat {
		return h.Executor.Run(ctx, cfg, trigger, resume, onEvent, onReady)
	}
	if h.ChatLoop == nil {
		return executor.Result{}, fmt.Errorf("agent %s is agent_type=chat but no chat loop is configured", cfg.ID)
	}
	trigger.Attachments = h.resolveChatAttachments(ctx, cfg, trigger)
	chatResult, err := h.ChatLoop.Run(ctx, cfg, trigger, onEvent, onReady)
	return executor.Result{StopReason: chatResult.StopReason, Usage: chatResult.Usage}, err
}

// resolveChatAttachments reads the conversation's files for a turn that runs
// with no sandbox at all — a chat-loop turn has nowhere to put bytes on disk, so
// what the model gets instead is the text services/api extracted from each file
// at upload time, plus the original image as a content part when the agent is
// flagged vision-capable.
//
// The whole conversation is listed, not just this message's files: an earlier
// turn's file is still something the user expects the agent to remember the
// contents of, and its transcript is cheap to carry.
//
// Best-effort by design. A chat agent must still answer when the API can't be
// reached — the person already sees the file card in the thread, and "I couldn't
// open that file" is a better outcome than a failed turn.
func (h *Handler) resolveChatAttachments(ctx context.Context, cfg agent.Config, trigger agent.Trigger) []agent.AttachedFile {
	if h.Artifacts == nil || !h.Artifacts.Enabled() {
		return nil
	}
	current := make(map[uuid.UUID]bool, len(trigger.AttachmentIDs))
	for _, id := range trigger.AttachmentIDs {
		current[id] = true
	}
	files, err := h.Artifacts.Resolve(ctx, cfg.ID, trigger.ConversationID, nil, func(f agent.AttachedFile) bool {
		// Only this turn's images, and only when the model is declared
		// vision-capable: an older file's picture is already represented by its
		// transcript, and a model that can't see would reject the part outright.
		return cfg.LLMVisionEnabled && current[f.ID] && artifactclient.IsImage(f.ContentType, f.FileName)
	})
	if err != nil {
		h.Log.Warn("agent-runner: failed to read conversation attachments",
			"conversation_id", trigger.ConversationID, "error", err)
	}
	return files
}

// selfVerifySkillName is the bundled skill (services/api's
// platform/bundledskills catalog) that tells a sandboxed agent to prove a
// code-shaped answer before replying. Prepended like every other bundled
// skill, but dropped per-run unless the turn actually runs in a sandbox and
// the chat agent's own switch allows it — see Handle's own comment.
const selfVerifySkillName = "self-verify"

// artifactBuilderSkillName is the bundled skill (services/api's
// platform/bundledskills catalog) that turns "write me a report" into a
// planned, checked file in the sandbox - see Handle's own comment on when it
// is dropped.
const artifactBuilderSkillName = "artifact-builder"

// conversationContextMessageLimit bounds how much of the chat transcript an
// escalated conversation carries into its sandbox on the first escalated
// turn. Mirrors chatloop's historyMessageLimit so the two execution paths
// see the same amount of history; see conversationContextCharBudget for the
// second bound (a few long replies can outweigh a lot of short ones).
const conversationContextMessageLimit = 40

// conversationContextCharBudget is the character backstop for
// conversationContextMessageLimit — chatloop's historyCharBudget, applied
// here because a transcript is written to a file the model is told to read
// in full rather than resent as (already-trimmed) context messages.
const conversationContextCharBudget = 60000

// escalationConfig resolves the llm-type twin a chat conversation's turns
// must run through when its composer's Code Interpreter toggle is on — see
// migration 000097_chat_mode.sql, services/api's
// Service.UpdateConversationChatMode (which sets the flag) and
// EnsureEscalationAgent (which owns the twin's lifecycle; the runner only
// reads the id it left behind).
//
// Returns nil — meaning "run this turn the way it always ran" — for every
// trigger that isn't a chat-type agent's chat turn, and for a chat
// conversation whose toggle is off. A chat agent attached to a static
// environment can't be escalated either: escalation's whole point is
// spinning up the disposable sandbox the chat tab otherwise lacks, and
// coexistence with an environment's own attach path would need a second
// continuity model for it (ChatSandboxes holds a *chat* sandbox handle).
//
// The twin carries copies of the chat agent's provider/model/MCP/skills and
// env vars (EnsureEscalationAgent), so nothing here needs to merge two
// configs: the escalated turn uses the twin's config as-is, plus the bundled
// skills Handle prepends to both.
func (h *Handler) escalationConfig(ctx context.Context, trigger agent.Trigger, cfg *agent.Config) (*agent.Config, error) {
	if cfg.AgentType != agent.AgentTypeChat || trigger.TriggerType != agent.TriggerChatMessage {
		return nil, nil
	}
	if trigger.EnvironmentID != nil {
		return nil, nil
	}
	enabled, escalatedID, err := h.ConvRepo.GetConversationChatMode(ctx, trigger.ConversationID)
	if err != nil {
		return nil, fmt.Errorf("read code interpreter mode: %w", err)
	}
	if !enabled {
		return nil, nil
	}
	if escalatedID == nil {
		// The toggle can only be turned on together with a twin (services/api
		// writes both in one statement, after EnsureEscalationAgent), so this
		// is a hand-edited or half-migrated row rather than a state the
		// product produces. Fall back to the chat loop — a reply the user
		// can act on still beats a dead-end failure — but say so loudly.
		h.Log.Warn("agent-runner: code interpreter is on but the conversation has no escalation agent; running the chat loop",
			"conversation_id", trigger.ConversationID, "agent_id", cfg.ID)
		return nil, nil
	}
	twin, err := h.AgentRepo.FindByID(ctx, *escalatedID)
	if err != nil {
		return nil, fmt.Errorf("resolve escalation agent %s: %w", *escalatedID, err)
	}
	return twin, nil
}

// withoutSkillNamed returns skills minus any entry with the given name. Used
// to drop the bundled self-verify skill from turns that don't actually run
// in a sandbox — the chat loop has no filesystem and no tools, so the skill's
// "run it and check" instruction would only produce an answer the model
// cannot back up. Builds a new slice rather than filtering in place: the
// bundled set may be shared with other in-flight turns.
func withoutSkillNamed(skills []agent.Skill, name string) []agent.Skill {
	out := make([]agent.Skill, 0, len(skills))
	for _, s := range skills {
		if s.SkillName == name {
			continue
		}
		out = append(out, s)
	}
	return out
}

// renderConversationContext renders a chat conversation's transcript as
// Markdown for executor.coldStart to write into the sandbox (see
// executor/conversation_context.go for why this is a file and not a
// prompt/hints section). msgs arrive oldest first (RecentMessages).
//
// Returns "" for an empty transcript so the caller can leave
// trigger.ConversationContext unset and the cold start skips the write
// entirely.
func renderConversationContext(msgs []postgres.ConversationMessage) string {
	if len(msgs) == 0 {
		return ""
	}
	// Everything but the newest messages are droppable — mirrors
	// chatloop.trimHistory, which also keeps the tail. Applied to messages
	// rather than bytes so a reply is never cut mid-sentence.
	total := 0
	for _, m := range msgs {
		total += len(m.Text)
	}
	for len(msgs) > 1 && total > conversationContextCharBudget {
		total -= len(msgs[0].Text)
		msgs = msgs[1:]
	}

	var b strings.Builder
	b.WriteString("# Conversation history\n\n")
	b.WriteString("This conversation started in Interstorm PRO's chat tab. Below is what has been said so far, " +
		"oldest first — continue it, and treat the latest user message as the one you are answering now.\n")
	for _, m := range msgs {
		label := "User"
		if m.Role == "assistant" {
			label = "Assistant"
		}
		fmt.Fprintf(&b, "\n**%s:**\n\n%s\n", label, strings.TrimSpace(m.Text))
	}
	return b.String()
}

// keepSandboxAlive registers result's sandbox in ChatSandboxes so the next
// reply in this chat conversation can reattach to it instead of cold-
// starting — call only for a chat trigger reaching a natural finish or an
// interrupt-only pause (never on error or a full stop).
func (h *Handler) keepSandboxAlive(trigger agent.Trigger, result executor.Result) {
	if result.Client == nil {
		// A chat-type turn has no sandbox or ACP client at all — there is
		// nothing to keep warm, and its next reply rebuilds everything from
		// the persisted transcript instead (see chatloop). Mirrors the
		// environment branch below: returning early just leaves the
		// conversation's own status as the only continuity state.
		return
	}
	if trigger.EnvironmentID != nil {
		// Static environments have no in-memory resume registry — every
		// turn re-attaches fresh via executor.coldStartEnvironment against
		// the still-running container instead (see that method's doc
		// comment and docs/ai-agent/environment-management.md's "no new
		// in-memory registry" design choice). Registering here would also
		// be wrong on its own terms: result.Handle is nil for this path
		// (coldStartEnvironment returns no sandbox.Handle), so a later
		// TeardownPausedChatSandbox popping this entry would call
		// Executor.StopSandbox(nil) against the shared container's
		// identity, not a real per-conversation one.
		return
	}
	h.ChatSandboxes.Set(trigger.ConversationID, &chatsandbox.State{
		Handle:         result.Handle,
		Client:         result.Client,
		SessionID:      result.SessionID,
		ProjectID:      trigger.ProjectID,
		ActorAccountID: trigger.ActorAccountID,
		LastActiveAt:   time.Now(),
	})
}

// keepProviderCLIClientAlive registers result's ACP client in
// ProviderCLIEnvClients so this conversation's next turn can reattach to it
// with a plain session/prompt instead of a fresh connection's session/load
// — see that field's own doc comment for why a provider_cli environment
// conversation needs this when an ordinary llm/acp one doesn't. Call only
// on a turn's natural finish, mirroring keepSandboxAlive's own scoping
// (never on error or an interrupt — see tearDownSandbox, still used for
// those paths even for a provider_cli conversation, which also pops any
// entry this function previously registered).
//
// Handle is deliberately left nil (same reasoning as keepSandboxAlive's own
// EnvironmentID-guarded case): the shared environment container is never
// this registry's to stop, only the local *acp.Client connection is.
func (h *Handler) keepProviderCLIClientAlive(ctx context.Context, trigger agent.Trigger, result executor.Result) {
	h.ProviderCLIEnvClients.Set(trigger.ConversationID, &chatsandbox.State{
		Client:         result.Client,
		SessionID:      result.SessionID,
		ProjectID:      trigger.ProjectID,
		ActorAccountID: trigger.ActorAccountID,
		LastActiveAt:   time.Now(),
	})
	// tearDownSandbox's own environment branch normally does this bump —
	// bypassed here since this path calls neither it nor that branch, but a
	// kept-alive turn is exactly as much "activity" for the idle-environment
	// reaper's purposes as a torn-down one.
	if h.EnvironmentRepo != nil && trigger.EnvironmentID != nil {
		if err := h.EnvironmentRepo.TouchEnvironment(context.WithoutCancel(ctx), *trigger.EnvironmentID); err != nil {
			h.Log.Warn("agent-runner: failed to touch environment after turn",
				"conversation_id", trigger.ConversationID, "environment_id", *trigger.EnvironmentID, "error", err)
		}
	}
}

// tearDownSandbox stops the sandbox in result (if any was actually reached)
// and removes any ChatSandboxes/ProviderCLIEnvClients entry for this
// conversation — both Pops are harmless no-ops for a trigger/agent type that
// never registers in that particular registry, so this is safe to call
// unconditionally on every non-keep-alive path (error, full stop, or an
// ordinary finish for an agent type that doesn't keep its client alive).
func (h *Handler) tearDownSandbox(ctx context.Context, trigger agent.Trigger, result executor.Result) {
	h.ChatSandboxes.Pop(trigger.ConversationID)
	h.ProviderCLIEnvClients.Pop(trigger.ConversationID)
	if result.Client != nil {
		// Nil for a chat-type turn, which never opened an ACP client.
		result.Client.Close()
	}

	if trigger.EnvironmentID != nil {
		// Static environments are never torn down as a side effect of a
		// conversation turn ending — see
		// docs/ai-agent/environment-management.md's "Conversation attach
		// path": stopping the shared container is exclusively the idle
		// reaper's job (cmd/agent-runner/main.go's reapIdleEnvironments) or
		// an explicit user Stop action via services/api's internal
		// endpoint, never a per-turn or per-conversation-end side effect
		// here. All this does is close the local client connection (above)
		// and bump last_active_at so the idle reaper's clock reflects this
		// turn having just happened.
		//
		// TeardownPausedChatSandbox has no equivalent branch to add: it
		// only ever tears down a ChatSandboxes-registered entry, and
		// keepSandboxAlive's own EnvironmentID guard means a static
		// environment's conversation is never registered there in the
		// first place — so that function already naturally never touches
		// an environment's shared container, with nothing further needed.
		if h.EnvironmentRepo != nil {
			if err := h.EnvironmentRepo.TouchEnvironment(context.WithoutCancel(ctx), *trigger.EnvironmentID); err != nil {
				h.Log.Warn("agent-runner: failed to touch environment after turn",
					"conversation_id", trigger.ConversationID, "environment_id", *trigger.EnvironmentID, "error", err)
			}
		}
		return
	}

	if result.Handle == nil {
		return
	}
	if err := h.Executor.StopSandbox(context.WithoutCancel(ctx), result.Handle); err != nil {
		h.Log.Warn("agent-runner: failed to stop sandbox",
			"conversation_id", trigger.ConversationID, "error", err)
	}
}

// HandleControl processes a stop/pause/heartbeat directive for a
// conversation. For stop/pause, if a turn is actually in flight on this
// replica, the real work (the "stopped"/"paused" status write and its
// publishes) happens in Handle itself once it observes runCtx cancel —
// HandleControl's job there is only to make that cancellation happen, with
// the right InterruptReason so Handle knows which one fired.
//
// Stop has a second case Handle can never see: a chat conversation *paused
// between turns*, with no turn in flight at all — mirrors worker.py's
// _handle_control falling through to teardown_paused_chat_sandbox when
// stop_events has no entry for this conversation.
func (h *Handler) HandleControl(ctx context.Context, c messaging.Control) error {
	switch c.Type {
	case messaging.ControlStop:
		if h.InFlight.InterruptWithReason(c.ConversationID, registry.ReasonStop) {
			return nil
		}
		if h.dispatchACPControl(ctx, c.ConversationID, "stop_turn") {
			return nil
		}
		if h.TeardownPausedChatSandbox(ctx, c.ConversationID) {
			h.Log.Info("agent-runner: stopped a paused chat sandbox via control message",
				"conversation_id", c.ConversationID)
			return nil
		}
		if h.TeardownIdleProviderCLIClient(c.ConversationID) {
			h.Log.Info("agent-runner: closed an idle provider_cli client via control message",
				"conversation_id", c.ConversationID)
			return nil
		}
		h.Log.Info("agent-runner: control message for a conversation not running on this replica",
			"conversation_id", c.ConversationID, "type", c.Type)

	case messaging.ControlPause:
		if h.InFlight.InterruptWithReason(c.ConversationID, registry.ReasonPause) {
			return nil
		}
		if h.dispatchACPControl(ctx, c.ConversationID, "pause_turn") {
			return nil
		}
		// No-op if nothing is running — this is the assistant-UI stop
		// button; a chat conversation already paused between turns has
		// nothing further to interrupt (mirrors worker.py's pause
		// branch, which has no teardown_paused_chat_sandbox-equivalent
		// fallback).
		h.Log.Info("agent-runner: control message for a conversation not running on this replica",
			"conversation_id", c.ConversationID, "type", c.Type)

	case messaging.ControlHeartbeat:
		// Refreshes a paused chat sandbox's idle timer — see
		// chatsandbox.Registry.Touch and the idle reaper in
		// cmd/agent-runner/main.go. A no-op (nothing to refresh) for every
		// other case: no chat sandbox for this conversation, or a mismatched
		// project_id (Touch's own cross-check).
		h.ChatSandboxes.Touch(c.ConversationID, c.ProjectID)
	}
	return nil
}

// TeardownPausedChatSandbox tears down conversationID's paused chat sandbox
// if one is registered — mirrors executor.py's teardown_paused_chat_sandbox.
// Returns false (nothing to do) if none is found, which HandleControl's
// stop case treats as "not running on this replica" the same as before this
// existed. Exported so cmd/agent-runner/main.go's idle reaper can call the
// same teardown HandleControl's stop path uses, instead of a second
// hand-copied version drifting out of sync with it.
//
// Safe against the race teardown_paused_chat_sandbox's own docstring calls
// out (a turn for this conversation starting concurrently on this replica):
// Handle registers with InFlight *before* it reads ChatSandboxes.Get (see
// Handle's own comment on that ordering), so the InFlight.IsRegistered check
// below reliably catches an in-progress turn that has already started
// relying on this sandbox and refuses to tear it down out from under it —
// callers (the idle reaper, HandleControl's stop path) get false back and
// simply treat that conversation as "not idle"/"nothing to stop" this time
// around. If no turn has registered yet, Pop still only succeeds once, so at
// most one of "a turn starts and reattaches" or "this stop tears it down"
// wins, never both partially.
//
// That "IsRegistered reliably catches it" claim only holds because the
// check and the Pop below share resumeLock with Handle's own
// Register-then-Get sequence: on its own, IsRegistered-then-Pop is just as
// much a check-then-act race as Register-then-Get is — a concurrent Handle
// call could Register and Get in the gap between this function's own check
// and its Pop, no less than this function could Pop in the gap Handle's
// comment describes. resumeLock makes the two sequences mutually exclusive
// per conversation_id instead of independently racy, so whichever of
// "resume" or "tear down" reaches the lock first is the one that actually
// happens.
func (h *Handler) TeardownPausedChatSandbox(ctx context.Context, conversationID uuid.UUID) bool {
	unlock := h.resumeLock().Lock(conversationID)
	registered := h.InFlight.IsRegistered(conversationID)
	var state *chatsandbox.State
	var ok bool
	if !registered {
		state, ok = h.ChatSandboxes.Pop(conversationID)
	}
	unlock()

	if registered || !ok {
		return false
	}
	state.Client.Close()
	if err := h.Executor.StopSandbox(context.WithoutCancel(ctx), state.Handle); err != nil {
		h.Log.Warn("agent-runner: failed to stop paused chat sandbox",
			"conversation_id", conversationID, "error", err)
	}
	if err := h.ConvRepo.UpdateStatus(ctx, conversationID, "stopped", nil); err != nil {
		h.Log.Warn("agent-runner: failed to record stopped status for paused chat sandbox",
			"conversation_id", conversationID, "error", err)
	}
	h.publishTerminalStatus(ctx, state.ProjectID, conversationID, state.ActorAccountID, "stopped", "agent.conversation.stopped")
	return true
}

// TeardownIdleProviderCLIClient closes conversationID's idle-cached ACP
// client, if one is registered — the ProviderCLIEnvClients counterpart to
// TeardownPausedChatSandbox above, called by the idle reaper
// (cmd/agent-runner/main.go's reapIdleProviderCLIClients).
//
// Deliberately much thinner than TeardownPausedChatSandbox: closing this
// client is an internal connection-pooling cleanup, invisible to the
// conversation itself — unlike a paused *chat* sandbox (whose container is
// actually running and costing resources, and whose "paused" status is
// user-visible), the underlying environment container here keeps running
// regardless (docs/ai-agent/environment-management.md's "Conversation
// attach path" — never this registry's to stop), and the conversation's own
// status is already "finished" from its last real turn. So there is no
// sandbox to stop and no status to change: the next turn just reattaches
// fresh via a plain session/new the same way it always did before this
// registry existed, exactly as if this conversation had never been kept
// warm at all — the only thing lost is the connection-reuse optimization
// this idle entry existed to provide, not any conversation-visible state.
//
// Same InFlight/resumeLock race-safety reasoning as
// TeardownPausedChatSandbox — see its own doc comment.
func (h *Handler) TeardownIdleProviderCLIClient(conversationID uuid.UUID) bool {
	unlock := h.resumeLock().Lock(conversationID)
	registered := h.InFlight.IsRegistered(conversationID)
	var state *chatsandbox.State
	var ok bool
	if !registered {
		state, ok = h.ProviderCLIEnvClients.Pop(conversationID)
	}
	unlock()

	if registered || !ok {
		return false
	}
	state.Client.Close()
	return true
}

// publishTerminalStatus mirrors run_conversation's post-turn publishing for
// a terminal (finished/failed/stopped) status: PublishRealtime so any
// connected client updates immediately, plus PublishConversationStatus so
// services/api's automation engine can durably resume a graph walk paused
// waiting on this conversation — see StreamAgentConversationStatus's doc
// comment for why that needs its own durable stream rather than reusing
// the pub/sub realtime path. Best-effort: a failure here is logged, not
// returned — the conversation's own DB status is already the source of
// truth and was written by the caller before this runs.
func (h *Handler) publishTerminalStatus(ctx context.Context, projectID, conversationID uuid.UUID, actorAccountID *uuid.UUID, status, realtimeEventType string) {
	if err := h.Publisher.PublishRealtime(
		ctx, projectID, conversationID, realtimeEventType, nil, actorAccountID,
	); err != nil {
		h.Log.Warn("agent-runner: failed to publish realtime status",
			"conversation_id", conversationID, "status", status, "error", err)
	}
	if err := h.Publisher.PublishConversationStatus(ctx, conversationID, status); err != nil {
		h.Log.Warn("agent-runner: failed to publish conversation status",
			"conversation_id", conversationID, "status", status, "error", err)
	}
}

// publishNonTerminalStatus is publishTerminalStatus's "paused" counterpart:
// PublishRealtime only, never PublishConversationStatus — "paused" isn't a
// terminal status (see agentdom.ConversationStatus.IsTerminal in
// services/api and PublishConversationStatus's own doc comment), so nothing
// should durably resume an automation graph walk on it the way a real
// terminal status does.
func (h *Handler) publishNonTerminalStatus(ctx context.Context, trigger agent.Trigger, realtimeEventType string) {
	if err := h.Publisher.PublishRealtime(
		ctx, trigger.ProjectID, trigger.ConversationID, realtimeEventType, nil, trigger.ActorAccountID,
	); err != nil {
		h.Log.Warn("agent-runner: failed to publish realtime status",
			"conversation_id", trigger.ConversationID, "event_type", realtimeEventType, "error", err)
	}
}
