package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

// ConversationRepository mirrors services/ai-agent's
// repositories/conversation_repository.py — direct writes to
// agent_conversations/agent_conversation_events, matching what that
// service already does today (despite docs/architecture/service-
// boundaries.md's Boundary Rule reading as "ai-agent doesn't write to the
// DB" — the actual Python code writes directly; this mirrors reality, not
// the doc).
type ConversationRepository struct {
	db *sqlx.DB
}

// NewConversationRepository builds a ConversationRepository backed by db.
func NewConversationRepository(db *sqlx.DB) *ConversationRepository {
	return &ConversationRepository{db: db}
}

// UpdateStatus mirrors update_conversation_status, always overwriting
// error_message (to NULL when errorMessage is nil) rather than leaving a
// prior value in place — a "paused" status can now carry one too (a
// classified, retryable provider error — see acp.ClassifyProviderError),
// so the next turn's "running" transition must actually clear it, not just
// every status besides "failed" happening to never have set one before.
func (r *ConversationRepository) UpdateStatus(ctx context.Context, id uuid.UUID, status string, errorMessage *string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE agent_conversations SET status = $1, error_message = $2, updated_at = now() WHERE id = $3`,
		status, errorMessage, id)
	if err != nil {
		return fmt.Errorf("postgres: update conversation %s status: %w", id, err)
	}
	return nil
}

// RunningConversation is one agent_conversations row still marked "running",
// with just the fields agent-runner's startup reconciliation needs to decide
// whether the row is a leftover from a previous process or a turn some live
// replica is actually running — see ListRunningConversations.
type RunningConversation struct {
	ID uuid.UUID `db:"id"`
	// AgentID/AgentType come from the owning agent; AgentType gates the
	// check (only llm-type turns get a per-conversation sandbox at all —
	// acp and provider_cli turns run inside a daemon or a static
	// environment).
	AgentID     uuid.UUID     `db:"agent_id"`
	AgentType   string        `db:"agent_type"`
	ProjectID   uuid.NullUUID `db:"project_id"`
	Environment uuid.NullUUID `db:"environment_id"`
	UpdatedAt   time.Time     `db:"updated_at"`
}

// ListRunningConversations returns every conversation currently marked
// "running", across agents and projects — the input to agent-runner's
// startup reconciliation (see cmd/agent-runner's
// reconcileRunningConversationsOnStartup). Unfiltered on purpose: which of
// these are genuinely orphaned is a decision the caller makes against the
// sandbox backend's own live set, not something this query can know.
func (r *ConversationRepository) ListRunningConversations(ctx context.Context) ([]RunningConversation, error) {
	var rows []RunningConversation
	err := r.db.SelectContext(ctx, &rows, `
		SELECT c.id, c.agent_id, a.agent_type, c.project_id, c.environment_id, c.updated_at
		FROM agent_conversations c
		JOIN agents a ON a.id = c.agent_id
		WHERE c.status = 'running' AND c.deleted_at IS NULL
		ORDER BY c.updated_at
	`)
	if err != nil {
		return nil, fmt.Errorf("postgres: list running conversations: %w", err)
	}
	return rows, nil
}

// HasOtherRunningConversations reports whether any conversation other than
// exceptID is currently "running" on the given static environment — the
// busy/idle guard on agent-runner's GOOSE_PROVIDER re-bake (see
// sandbox.EnvironmentConfig.HasActiveTurn). "running" only, not "paused": a
// paused conversation is waiting for the user and has no live stream to cut.
func (r *ConversationRepository) HasOtherRunningConversations(ctx context.Context, environmentID, exceptID uuid.UUID) (bool, error) {
	var found bool
	err := r.db.GetContext(ctx, &found, `
		SELECT EXISTS (
			SELECT 1 FROM agent_conversations
			WHERE environment_id = $1 AND status = 'running' AND id <> $2 AND deleted_at IS NULL
		)
	`, environmentID, exceptID)
	if err != nil {
		return false, fmt.Errorf("postgres: check running conversations on environment %s: %w", environmentID, err)
	}
	return found, nil
}

// FailIfNotTerminal mirrors fail_if_not_terminal: atomically marks a
// conversation failed unless it already reached a terminal status or was
// paused (an idle conversation waiting for the user, not a stuck turn).
// Race-safe against a legitimate terminal status landing concurrently —
// see the Python docstring this mirrors for the watchdog use case this
// exists for.
func (r *ConversationRepository) FailIfNotTerminal(ctx context.Context, id uuid.UUID, errorMessage string) (bool, error) {
	result, err := r.db.ExecContext(ctx, `
		UPDATE agent_conversations
		SET status = 'failed', error_message = $1, updated_at = now()
		WHERE id = $2 AND status NOT IN ('finished', 'failed', 'stopped', 'paused')
	`, errorMessage, id)
	if err != nil {
		return false, fmt.Errorf("postgres: fail-if-not-terminal conversation %s: %w", id, err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("postgres: fail-if-not-terminal conversation %s: rows affected: %w", id, err)
	}
	return n == 1, nil
}

// NextEventIndex mirrors get_next_event_index: event_index is unique per
// conversation and spans its entire lifetime (not just the current turn),
// so a resumed chat conversation's next turn must continue numbering from
// where the previous one left off.
func (r *ConversationRepository) NextEventIndex(ctx context.Context, conversationID uuid.UUID) (int, error) {
	var next int
	err := r.db.GetContext(ctx, &next,
		`SELECT COALESCE(MAX(event_index), -1) + 1 FROM agent_conversation_events WHERE conversation_id = $1`,
		conversationID)
	if err != nil {
		return 0, fmt.Errorf("postgres: next event index for conversation %s: %w", conversationID, err)
	}
	return next, nil
}

// GetConversationAgentType mirrors get_conversation_agent_type: returns the
// owning agent's ID and agent_type for conversationID. Used by
// handler.Handler.HandleControl to decide whether a stop/pause control
// message should interrupt an in-process llm-type run or forward through
// the ACP bridge dispatch channel instead — see internal/acpbridge.
func (r *ConversationRepository) GetConversationAgentType(ctx context.Context, conversationID uuid.UUID) (agentID uuid.UUID, agentType string, err error) {
	var row struct {
		AgentID   uuid.UUID `db:"agent_id"`
		AgentType string    `db:"agent_type"`
	}
	err = r.db.GetContext(ctx, &row, `
		SELECT a.id AS agent_id, a.agent_type
		FROM agent_conversations c
		JOIN agents a ON a.id = c.agent_id
		WHERE c.id = $1
	`, conversationID)
	if err != nil {
		return uuid.Nil, "", fmt.Errorf("postgres: get agent type for conversation %s: %w", conversationID, err)
	}
	return row.AgentID, row.AgentType, nil
}

// GetConversationRealtimeContext mirrors get_conversation_realtime_context:
// returns (project_id, owner_account_id) for routing a realtime event about
// conversationID. owner_account_id is the account whose private room should receive
// the event — the chat-session owner's account id for a project chat (resolved
// chat_session_id → member_id → account_id), or actor_account_id for a global chat;
// it is nil for a sessionless (project-shared) conversation, which has no
// single owner. Used by the ACP bridge's WebSocket relay
// (internal/acpbridge/server.go), which handles events/turn_status for
// whichever conversation_id the local daemon reports — unlike a normal
// llm-type turn, which already has this on the in-memory Trigger it's
// running, the bridge needs a fresh per-conversation lookup since one
// bridge session (a global-scope ACP agent) can relay conversations with
// different project contexts, or none.
func (r *ConversationRepository) GetConversationRealtimeContext(ctx context.Context, conversationID uuid.UUID) (projectID uuid.UUID, ownerAccountID *uuid.UUID, err error) {
	var row struct {
		ProjectID      uuid.NullUUID `db:"project_id"`
		OwnerAccountID uuid.NullUUID `db:"owner_account_id"`
	}
	err = r.db.GetContext(ctx, &row,
		`SELECT c.project_id,
		        COALESCE(pm.account_id, c.actor_account_id) AS owner_account_id
		 FROM agent_conversations c
		 LEFT JOIN agent_chat_sessions s ON s.id = c.chat_session_id
		 LEFT JOIN project_members pm ON pm.id = s.member_id
		 WHERE c.id = $1`, conversationID)
	if err != nil {
		return uuid.Nil, nil, fmt.Errorf("postgres: get realtime context for conversation %s: %w", conversationID, err)
	}
	if row.OwnerAccountID.Valid {
		ownerAccountID = &row.OwnerAccountID.UUID
	}
	return row.ProjectID.UUID, ownerAccountID, nil
}

// InsertEvent mirrors insert_conversation_event. payload must already be
// valid JSON text (the acp package's Event.Raw is exactly that — a
// json.RawMessage, passed straight through with no re-encoding).
//
// id/createdAt are generated by the caller (not by this query, unlike an
// earlier version that used gen_random_uuid()/now()) specifically so the
// same values can also go out over the realtime Pub/Sub payload — the
// frontend needs a stable id and timestamp to construct the exact same
// AgentConversationEvent client-side that a later GET .../events call
// would return, so it can append the live event directly instead of
// re-fetching. See messaging.Publisher.PublishRealtime's doc comment.
func (r *ConversationRepository) InsertEvent(ctx context.Context, id, conversationID uuid.UUID, eventType, eventSource string, eventIndex int, payload []byte, createdAt time.Time) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO agent_conversation_events
			(id, conversation_id, event_type, event_source, event_index, payload, created_at)
		VALUES
			($1, $2, $3, $4, $5, $6::jsonb, $7)
		ON CONFLICT DO NOTHING
	`, id, conversationID, eventType, eventSource, eventIndex, string(jsonbSafeEventPayload(payload)), createdAt)
	if err != nil {
		return fmt.Errorf("postgres: insert event for conversation %s: %w", conversationID, err)
	}
	return nil
}

// GetACPSessionID returns conversationID's stored goose ACP sessionId, if
// any — see agent_conversations.acp_session_id's own doc comment
// (migrations/000043_add_conversation_acp_session_id.sql). Empty string,
// not an error, when the column is NULL: this conversation's first
// environment-attached turn hasn't run yet, so executor.Executor.
// attachEnvironmentSession falls back to a fresh session/new.
func (r *ConversationRepository) GetACPSessionID(ctx context.Context, conversationID uuid.UUID) (string, error) {
	var sessionID sql.NullString
	if err := r.db.GetContext(ctx, &sessionID,
		`SELECT acp_session_id FROM agent_conversations WHERE id = $1`, conversationID); err != nil {
		return "", fmt.Errorf("postgres: get acp session id for conversation %s: %w", conversationID, err)
	}
	return sessionID.String, nil
}

// SetACPSessionID persists conversationID's goose ACP sessionId — called
// once per conversation after its first environment-attached turn creates
// one via session/new, so every later turn's GetACPSessionID can find it
// and resume via session/load instead.
func (r *ConversationRepository) SetACPSessionID(ctx context.Context, conversationID uuid.UUID, sessionID string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE agent_conversations SET acp_session_id = $1, updated_at = now() WHERE id = $2`,
		sessionID, conversationID)
	if err != nil {
		return fmt.Errorf("postgres: set acp session id for conversation %s: %w", conversationID, err)
	}
	return nil
}

// GetConversationChatMode reads a conversation's Code Interpreter state:
// the composer toggle and the llm-type twin a sandboxed turn runs in (see
// migration 000097_chat_mode.sql). services/api writes both together, so a
// nil id means "never escalated" and the caller simply runs the chat loop;
// the two are returned as stored rather than collapsed into one boolean so
// the decision stays visible to the caller.
func (r *ConversationRepository) GetConversationChatMode(ctx context.Context, id uuid.UUID) (bool, *uuid.UUID, error) {
	var row struct {
		CodeInterpreter  bool          `db:"code_interpreter"`
		EscalatedAgentID uuid.NullUUID `db:"escalated_agent_id"`
	}
	err := r.db.GetContext(ctx, &row,
		`SELECT code_interpreter, escalated_agent_id FROM agent_conversations WHERE id = $1`, id)
	if err != nil {
		return false, nil, fmt.Errorf("postgres: get chat mode for conversation %s: %w", id, err)
	}
	if !row.EscalatedAgentID.Valid {
		return row.CodeInterpreter, nil, nil
	}
	escalated := row.EscalatedAgentID.UUID
	return row.CodeInterpreter, &escalated, nil
}

// ConversationMessage is one reconstructed chat turn — a user message or
// the agent's reply text — read back from agent_conversation_events. Tool
// calls, usage and status events are not represented: the chat loop resends
// the plain dialogue to the model, and the tools are re-offered fresh on
// every turn.
type ConversationMessage struct {
	// Role is "user" or "assistant".
	Role string
	Text string
}

// RecentMessages returns up to limit of conversationID's most recent
// dialogue turns, oldest first. This is what makes the chat loop stateless:
// nothing survives in memory between turns, so every turn rebuilds its
// context from what was persisted (see chatloop's package doc comment).
// agent_message_chunk rows are concatenated back into one reply, and
// turn_end marks a reply's end — the same folding the frontend's
// eventsToThreadMessages performs.
func (r *ConversationRepository) RecentMessages(ctx context.Context, conversationID uuid.UUID, limit int) ([]ConversationMessage, error) {
	if limit <= 0 {
		return nil, nil
	}
	// Read newest-first so the SQL LIMIT keeps the *latest* turns; each
	// turn is several rows (a reply is persisted a paragraph at a time),
	// so the row limit is generously above the message limit.
	var rows []struct {
		EventType string          `db:"event_type"`
		Payload   json.RawMessage `db:"payload"`
	}
	err := r.db.SelectContext(ctx, &rows, `
		SELECT event_type, payload
		FROM agent_conversation_events
		WHERE conversation_id = $1
		  AND event_type IN ('user_message', 'agent_message_chunk', 'turn_end')
		ORDER BY event_index DESC
		LIMIT $2
	`, conversationID, limit*20)
	if err != nil {
		return nil, fmt.Errorf("postgres: recent messages for conversation %s: %w", conversationID, err)
	}

	type payloadContent struct {
		Content struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	var (
		desc []ConversationMessage
		// parts holds one reply's paragraphs in reverse order: rows come
		// newest-first, so every paragraph appended here is earlier than
		// the one before it.
		parts []string
	)
	flushReply := func() {
		if len(parts) == 0 {
			return
		}
		var b strings.Builder
		for i := len(parts) - 1; i >= 0; i-- {
			b.WriteString(parts[i])
		}
		desc = append(desc, ConversationMessage{Role: "assistant", Text: b.String()})
		parts = parts[:0]
	}
	for _, row := range rows {
		var p payloadContent
		_ = json.Unmarshal(row.Payload, &p)
		switch row.EventType {
		case "agent_message_chunk":
			if text := p.Content.Text; text != "" {
				parts = append(parts, text)
			}
		case "user_message":
			flushReply()
			if text := p.Content.Text; text != "" {
				desc = append(desc, ConversationMessage{Role: "user", Text: text})
			}
		case "turn_end":
			flushReply()
		}
	}
	flushReply()

	out := make([]ConversationMessage, 0, len(desc))
	for i := len(desc) - 1; i >= 0; i-- {
		out = append(out, desc[i])
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}

// UpdateTitleFromGoose best-effort copies goose's own current session title
// (see acp.Client.SessionInfo) onto conversationID — called after every
// turn, not just the first, since goose may not settle on a real title
// until a few messages in. Self-guarding: title_set_by_user = false in the
// WHERE clause means a user's own rename (services/api's
// UpdateConversationTitle, which sets that flag) is never clobbered by a
// later turn's copy, with no read-before-write needed. Silently affects
// zero rows (not an error) once a user has renamed, or if the conversation
// was deleted out from under an in-flight turn.
func (r *ConversationRepository) UpdateTitleFromGoose(ctx context.Context, conversationID uuid.UUID, title string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE agent_conversations SET title = $1, updated_at = now()
		 WHERE id = $2 AND title_set_by_user = false AND deleted_at IS NULL`,
		title, conversationID)
	if err != nil {
		return fmt.Errorf("postgres: update title from goose for conversation %s: %w", conversationID, err)
	}
	return nil
}
