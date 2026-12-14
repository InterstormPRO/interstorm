package agentsvc

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	agentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/agent"
	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/messaging"
)

// Regenerate: replaying a conversation's last user turn. What the service owes
// the caller is three things and nothing else — a refusal when there is no
// finished turn to replay, exactly one boundary event naming where that turn
// starts, and a trigger carrying the original turn's own data with the
// regenerate flag set (agent-runner then writes no second user_message). These
// tests pin all three for both scopes; the HTTP shape lives in the handler
// tests (see agent_handler_test.go).

func nopLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// regenerateFixture is a conversation the service can be pointed at, plus the
// transcript and status it reports. lastUserMessage is nil for "the transcript
// holds no user_message", which is a real shape: task- and automation-triggered
// dialogs never record one.
type regenerateFixture struct {
	conversation    *agentdom.AgentConversation
	lastUserMessage *agentdom.AgentConversationEvent
	nextEventIndex  int
}

// newRegenerateService wires the fixture to a service whose publisher writes to
// miniredis, so the published trigger can be read back like a worker would.
// Appended events and status claims are collected for assertions.
func newRegenerateService(t *testing.T, f regenerateFixture) (svc *Service, client *redis.Client, appended *[]*agentdom.AgentConversationEvent, claims *[][3]string) {
	t.Helper()

	conv := f.conversation
	if conv == nil {
		t.Fatal("regenerate fixture needs a conversation")
	}
	last := f.lastUserMessage
	appendedEvents := []*agentdom.AgentConversationEvent{}
	claimCalls := [][3]string{}
	nextIndex := f.nextEventIndex

	mr := miniredis.RunT(t)
	client = redis.NewClient(&redis.Options{Addr: mr.Addr()})

	repo := &mockAgentRepo{
		findAgentByID: func(_ context.Context, id uuid.UUID) (*agentdom.Agent, error) {
			return &agentdom.Agent{ID: id}, nil
		},
		findConversationByID: func(_ context.Context, id uuid.UUID) (*agentdom.AgentConversation, error) {
			if id != conv.ID {
				return nil, agentdom.ErrConversationNotFound
			}
			return conv, nil
		},
		claimConversationStatus: func(_ context.Context, id uuid.UUID, fromStatus, toStatus string) (bool, error) {
			claimCalls = append(claimCalls, [3]string{id.String(), fromStatus, toStatus})
			return true, nil
		},
		findLastConversationEventOfType: func(_ context.Context, id uuid.UUID, eventType string) (*agentdom.AgentConversationEvent, bool, error) {
			if eventType != agentdom.EventUserMessage || last == nil || id != conv.ID {
				return nil, false, nil
			}
			return last, true, nil
		},
		nextConversationEventIndex: func(_ context.Context, id uuid.UUID) (int, error) {
			if id != conv.ID {
				return 0, agentdom.ErrConversationNotFound
			}
			return nextIndex, nil
		},
		createConversationEvent: func(_ context.Context, ev *agentdom.AgentConversationEvent) error {
			appendedEvents = append(appendedEvents, ev)
			return nil
		},
	}

	// The only attachment method regenerate reaches is the re-validation of the
	// ids the original turn named (putAttachmentIDs), so the resolver below
	// stands in for the whole service.
	svc = New(repo, &mockProjectRepo{}, messaging.NewPublisher(client, nopLogger()), &mockPluginRepo{}).
		WithTurnAttachments(&attachResolver{})
	return svc, client, &appendedEvents, &claimCalls
}

// userMessageEvent is the transcript row regenerate reads back: agent-runner
// writes the person's text under content.text, and the context items and
// attachment ids the turn carried alongside it.
func userMessageEvent(conversationID uuid.UUID, index int, text string, contextItems, attachmentIDs []any) *agentdom.AgentConversationEvent {
	payload := map[string]any{
		"content": map[string]any{"type": "text", "text": text},
	}
	if contextItems != nil {
		payload["context_items"] = contextItems
	}
	if attachmentIDs != nil {
		payload["attachment_ids"] = attachmentIDs
	}
	return &agentdom.AgentConversationEvent{
		ID:             uuid.New(),
		ConversationID: conversationID,
		EventIndex:     index,
		EventType:      agentdom.EventUserMessage,
		EventSource:    "user",
		Payload:        payload,
	}
}

// readTrigger waits for the one entry regenerate publishes and returns its
// flat fields, which is what services/agent-runner decodes (see its
// internal/messaging/decode.go).
func readTrigger(t *testing.T, client *redis.Client) map[string]any {
	t.Helper()
	entries, err := client.XRange(context.Background(), events.StreamAgentTriggers, "-", "+").Result()
	require.NoError(t, err)
	require.Len(t, entries, 1, "regenerate must publish exactly one trigger")
	return entries[0].Values
}

func TestRegenerateConversation_RunningTurnIsRefused(t *testing.T) {
	projectID, conversationID, memberID := uuid.New(), uuid.New(), uuid.New()
	svc, _, appended, claims := newRegenerateService(t, regenerateFixture{
		conversation: &agentdom.AgentConversation{
			ID: conversationID, ProjectID: projectID, AgentID: uuid.New(),
			Status: string(agentdom.ConversationStatusRunning),
		},
		// A running turn does have a user_message; refusing must be about the
		// status, not about finding the row.
		lastUserMessage: userMessageEvent(conversationID, 3, "make me a report", nil, nil),
	})

	err := svc.RegenerateConversation(context.Background(), projectID, conversationID, memberID)

	assert.ErrorIs(t, err, agentdom.ErrConversationNotRegenerable)
	assert.Empty(t, *appended, "a refusal must not draw a boundary through a turn still being written")
	assert.Empty(t, *claims, "a refusal must not move the conversation off its status")
}

func TestRegenerateConversation_QueuedTurnIsRefused(t *testing.T) {
	projectID, conversationID, memberID := uuid.New(), uuid.New(), uuid.New()
	svc, _, appended, _ := newRegenerateService(t, regenerateFixture{
		conversation: &agentdom.AgentConversation{
			ID: conversationID, ProjectID: projectID, AgentID: uuid.New(),
			Status: string(agentdom.ConversationStatusQueued),
		},
		lastUserMessage: userMessageEvent(conversationID, 1, "hello", nil, nil),
	})

	err := svc.RegenerateConversation(context.Background(), projectID, conversationID, memberID)

	assert.ErrorIs(t, err, agentdom.ErrConversationNotRegenerable)
	assert.Empty(t, *appended)
}

func TestRegenerateConversation_NoUserMessageIsRefused(t *testing.T) {
	projectID, conversationID, memberID := uuid.New(), uuid.New(), uuid.New()
	svc, client, appended, claims := newRegenerateService(t, regenerateFixture{
		conversation: &agentdom.AgentConversation{
			ID: conversationID, ProjectID: projectID, AgentID: uuid.New(),
			Status: string(agentdom.ConversationStatusFinished),
		},
		lastUserMessage: nil,
	})

	err := svc.RegenerateConversation(context.Background(), projectID, conversationID, memberID)

	assert.ErrorIs(t, err, agentdom.ErrConversationNotRegenerable)
	assert.Empty(t, *appended)
	assert.Empty(t, *claims, "nothing was replayed, so the status must stay terminal")
	entries, err := client.XRange(context.Background(), events.StreamAgentTriggers, "-", "+").Result()
	require.NoError(t, err)
	assert.Empty(t, entries, "a refusal must not queue work for the agent")
}

func TestRegenerateConversation_BlankUserMessageIsRefused(t *testing.T) {
	projectID, conversationID, memberID := uuid.New(), uuid.New(), uuid.New()
	svc, _, appended, _ := newRegenerateService(t, regenerateFixture{
		conversation: &agentdom.AgentConversation{
			ID: conversationID, ProjectID: projectID, AgentID: uuid.New(),
			Status: string(agentdom.ConversationStatusFinished),
		},
		// Shape seen in the wild: a turn whose text was stripped, leaving only
		// files. Replaying it would send an empty prompt.
		lastUserMessage: userMessageEvent(conversationID, 5, "   ", nil, nil),
	})

	err := svc.RegenerateConversation(context.Background(), projectID, conversationID, memberID)

	assert.ErrorIs(t, err, agentdom.ErrConversationNotRegenerable)
	assert.Empty(t, *appended)
}

func TestRegenerateConversation_Success_WritesBoundaryAndFlaggedTrigger(t *testing.T) {
	projectID, conversationID, agentID, memberID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	itemID := uuid.New()
	attachmentID := uuid.New()
	svc, client, appended, claims := newRegenerateService(t, regenerateFixture{
		conversation: &agentdom.AgentConversation{
			ID: conversationID, ProjectID: projectID, AgentID: agentID,
			Status: string(agentdom.ConversationStatusFinished),
		},
		lastUserMessage: userMessageEvent(conversationID, 4, "make the quarterly chart",
			[]any{map[string]any{"kind": "task", "id": itemID.String()}},
			[]any{attachmentID.String()}),
		nextEventIndex: 9,
	})

	err := svc.RegenerateConversation(context.Background(), projectID, conversationID, memberID)
	require.NoError(t, err)

	// The boundary: one event, system-sourced, at the next free index, naming
	// the question it supersedes everything after.
	require.Len(t, *appended, 1)
	marker := (*appended)[0]
	assert.Equal(t, agentdom.EventTurnRestarted, marker.EventType)
	assert.Equal(t, "system", marker.EventSource)
	assert.Equal(t, conversationID, marker.ConversationID)
	assert.Equal(t, 9, marker.EventIndex)
	assert.Equal(t, 4, marker.Payload["supersede_after"])

	// The claim is what serializes the click: from the status it was in, to
	// running, before anything is appended.
	require.Len(t, *claims, 1)
	assert.Equal(t, conversationID.String(), (*claims)[0][0])
	assert.Equal(t, string(agentdom.ConversationStatusFinished), (*claims)[0][1])
	assert.Equal(t, string(agentdom.ConversationStatusRunning), (*claims)[0][2])

	fields := readTrigger(t, client)
	assert.Equal(t, "true", fields["regenerate"], "the runner must skip the duplicated user_message")
	assert.Equal(t, "make the quarterly chart", fields["message"])
	assert.Equal(t, conversationID.String(), fields["conversation_id"])
	assert.Equal(t, projectID.String(), fields["project_id"])
	assert.Equal(t, agentID.String(), fields["agent_id"])
	assert.Equal(t, memberID.String(), fields["actor_member_id"])
	assert.Equal(t, "chat_message", fields["trigger_type"])
	assert.Contains(t, fields["context_items"], itemID.String())
	assert.Contains(t, fields["attachment_ids"], attachmentID.String())
}

func TestRegenerateConversation_OtherProjectsConversationIsNotFound(t *testing.T) {
	projectID, conversationID, memberID := uuid.New(), uuid.New(), uuid.New()
	svc, _, appended, _ := newRegenerateService(t, regenerateFixture{
		conversation: &agentdom.AgentConversation{
			ID: conversationID, ProjectID: uuid.New(), AgentID: uuid.New(),
			Status: string(agentdom.ConversationStatusFinished),
		},
		lastUserMessage: userMessageEvent(conversationID, 1, "hello", nil, nil),
	})

	err := svc.RegenerateConversation(context.Background(), projectID, conversationID, memberID)

	assert.ErrorIs(t, err, agentdom.ErrConversationNotFound)
	assert.Empty(t, *appended)
}

func TestRegenerateGlobalConversation_RunningTurnIsRefused(t *testing.T) {
	conversationID, agentID, actorAccountID := uuid.New(), uuid.New(), uuid.New()
	svc, _, appended, _ := newRegenerateService(t, regenerateFixture{
		conversation: &agentdom.AgentConversation{
			ID: conversationID, AgentID: agentID, ActorAccountID: &actorAccountID,
			Status: string(agentdom.ConversationStatusRunning),
		},
		lastUserMessage: userMessageEvent(conversationID, 2, "hello", nil, nil),
	})

	err := svc.RegenerateGlobalConversation(context.Background(), conversationID, actorAccountID)

	assert.ErrorIs(t, err, agentdom.ErrConversationNotRegenerable)
	assert.Empty(t, *appended)
}

func TestRegenerateGlobalConversation_NoUserMessageIsRefused(t *testing.T) {
	conversationID, agentID, actorAccountID := uuid.New(), uuid.New(), uuid.New()
	svc, _, appended, claims := newRegenerateService(t, regenerateFixture{
		conversation: &agentdom.AgentConversation{
			ID: conversationID, AgentID: agentID, ActorAccountID: &actorAccountID,
			Status: string(agentdom.ConversationStatusFinished),
		},
	})

	err := svc.RegenerateGlobalConversation(context.Background(), conversationID, actorAccountID)

	assert.ErrorIs(t, err, agentdom.ErrConversationNotRegenerable)
	assert.Empty(t, *appended)
	assert.Empty(t, *claims)
}

func TestRegenerateGlobalConversation_WrongActorIsNotFound(t *testing.T) {
	conversationID, agentID := uuid.New(), uuid.New()
	realOwner, attacker := uuid.New(), uuid.New()
	svc, _, appended, _ := newRegenerateService(t, regenerateFixture{
		conversation: &agentdom.AgentConversation{
			ID: conversationID, AgentID: agentID, ActorAccountID: &realOwner,
			Status: string(agentdom.ConversationStatusFinished),
		},
		lastUserMessage: userMessageEvent(conversationID, 1, "hello", nil, nil),
	})

	err := svc.RegenerateGlobalConversation(context.Background(), conversationID, attacker)

	assert.ErrorIs(t, err, agentdom.ErrConversationNotFound)
	assert.Empty(t, *appended)
}

func TestRegenerateGlobalConversation_Success_WritesBoundaryAndFlaggedTrigger(t *testing.T) {
	conversationID, agentID, actorAccountID := uuid.New(), uuid.New(), uuid.New()
	svc, client, appended, claims := newRegenerateService(t, regenerateFixture{
		conversation: &agentdom.AgentConversation{
			ID: conversationID, AgentID: agentID, ActorAccountID: &actorAccountID,
			Status: string(agentdom.ConversationStatusFinished),
		},
		lastUserMessage: userMessageEvent(conversationID, 6, "summarize the deck", nil, nil),
		nextEventIndex:  11,
	})

	err := svc.RegenerateGlobalConversation(context.Background(), conversationID, actorAccountID)
	require.NoError(t, err)

	require.Len(t, *appended, 1)
	marker := (*appended)[0]
	assert.Equal(t, agentdom.EventTurnRestarted, marker.EventType)
	assert.Equal(t, "system", marker.EventSource)
	assert.Equal(t, 11, marker.EventIndex)
	assert.Equal(t, 6, marker.Payload["supersede_after"])

	require.Len(t, *claims, 1)
	assert.Equal(t, string(agentdom.ConversationStatusRunning), (*claims)[0][2])

	fields := readTrigger(t, client)
	assert.Equal(t, "true", fields["regenerate"])
	assert.Equal(t, "summarize the deck", fields["message"])
	assert.Equal(t, conversationID.String(), fields["conversation_id"])
	assert.Equal(t, agentID.String(), fields["agent_id"])
	assert.Equal(t, actorAccountID.String(), fields["actor_account_id"])
	// A workspace dialog has no project, and global chat never gathers repo tools.
	assert.NotContains(t, fields, "project_id")
	assert.NotContains(t, fields, "repo_plugin_ids")
}

// attachResolver stands in for attachmentdom.Service: regenerate only re-validates
// the attachment ids the replayed turn named, so this answers that one method and
// leaves the rest of the embedded interface nil — no test here can reach them.
type attachResolver struct {
	attachmentdom.Service
}

func (a *attachResolver) ResolveTurnAttachments(_ context.Context, _ uuid.UUID, ids []uuid.UUID) ([]*attachmentdom.ConversationAttachment, error) {
	out := make([]*attachmentdom.ConversationAttachment, 0, len(ids))
	for _, id := range ids {
		out = append(out, &attachmentdom.ConversationAttachment{ID: id})
	}
	return out, nil
}
