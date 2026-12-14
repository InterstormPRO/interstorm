package postgres

import (
	"testing"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	agentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/agent"
)

// TestListConversationEvents_HidesSupersededTurn pins what a fake cannot: that
// the transcript's strike-out rule is real SQL over the append-only events table
// — that the events between a replayed question and its `turn_restarted` marker
// disappear, that the question, the marker and everything written after the
// marker stay, and that the COUNT the frontend paginates on hides the same rows
// as the page.
//
// Two markers, so a dialog regenerated twice reads correctly and the second
// boundary cannot resurrect what the first one struck out.
func TestListConversationEvents_HidesSupersededTurn(t *testing.T) {
	db := newIAMPGTestDB(t)
	conversation := insertTranscript(t, db, []transcriptRow{
		{0, "user_message", "user", `{"content":{"type":"text","text":"first question"}}`},
		{1, "assistant_message", "agent", `{"content":{"type":"text","text":"the replaced answer"}}`},
		{2, agentdom.EventTurnRestarted, "system", `{"supersede_after":0}`},
		{3, "user_message", "user", `{"content":{"type":"text","text":"second question"}}`},
		{4, "assistant_message", "agent", `{"content":{"type":"text","text":"second answer, part one"}}`},
		{5, "assistant_message", "agent", `{"content":{"type":"text","text":"second answer, part two"}}`},
		{6, agentdom.EventTurnRestarted, "system", `{"supersede_after":3}`},
		{7, "assistant_message", "agent", `{"content":{"type":"text","text":"the regenerated answer"}}`},
	})

	repo := NewAgentRepository(db)

	// Tail page: everything visible, ascending, and the total agrees with it.
	got, total, err := repo.ListConversationEvents(t.Context(), conversation, agentdom.ConversationEventWindow{Limit: 20})
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	assertEventIndexes(t, got, 0, 2, 3, 6, 7)
	if total != 5 {
		t.Errorf("expected the count to exclude struck events (5), got %d — COUNT(*) and the page must share the predicate", total)
	}

	// Paging forward from the first marker must not skip the visible rows that
	// sit behind the second boundary.
	after := agentdom.EncodeConversationEventCursor(&agentdom.AgentConversationEvent{EventIndex: 2})
	got, _, err = repo.ListConversationEvents(t.Context(), conversation, agentdom.ConversationEventWindow{After: &after, Limit: 20})
	if err != nil {
		t.Fatalf("list events after cursor: %v", err)
	}
	assertEventIndexes(t, got, 3, 6, 7)

	// Paging backward into history hides the struck rows too, or a page would
	// come back shorter than the total promises while still pointing at the
	// missing rows as its next cursor.
	before := agentdom.EncodeConversationEventCursor(&agentdom.AgentConversationEvent{EventIndex: 5})
	got, _, err = repo.ListConversationEvents(t.Context(), conversation, agentdom.ConversationEventWindow{Before: &before, Limit: 20})
	if err != nil {
		t.Fatalf("list events before cursor: %v", err)
	}
	assertEventIndexes(t, got, 0, 2, 3)

	// The same window with a small limit keeps the newest *visible* rows, so the
	// page just before index 5 is the question and the first marker, not the two
	// replaced answer chunks.
	got, _, err = repo.ListConversationEvents(t.Context(), conversation, agentdom.ConversationEventWindow{Before: &before, Limit: 2})
	if err != nil {
		t.Fatalf("list events with a small page: %v", err)
	}
	assertEventIndexes(t, got, 2, 3)

	// FindLastConversationEventOfType deliberately ignores the strike-out rule:
	// regenerating this dialog replays "second question" (index 3), the last one
	// a person actually sent, and the boundary must not hide it from the lookup.
	last, ok, err := repo.FindLastConversationEventOfType(t.Context(), conversation, agentdom.EventUserMessage)
	if err != nil {
		t.Fatalf("find last user_message: %v", err)
	}
	if !ok || last.EventIndex != 3 {
		t.Fatalf("expected the user_message at index 3, got %+v (found=%v)", last, ok)
	}
}

// TestListConversationEvents_MarkerWithoutBoundaryHidesNothing pins the jsonb
// guard: a turn_restarted row whose payload carries no *numeric* supersede_after
// (an older API, or anything that got the payload shape wrong) must not blank
// out the transcript it sits in.
func TestListConversationEvents_MarkerWithoutBoundaryHidesNothing(t *testing.T) {
	db := newIAMPGTestDB(t)
	conversation := insertTranscript(t, db, []transcriptRow{
		{0, "user_message", "user", `{"content":{"type":"text","text":"hello"}}`},
		{1, "assistant_message", "agent", `{"content":{"type":"text","text":"hi there"}}`},
		{2, agentdom.EventTurnRestarted, "system", `{}`},
		{3, "assistant_message", "agent", `{"content":{"type":"text","text":"and after it"}}`},
		{4, agentdom.EventTurnRestarted, "system", `{"supersede_after":"3"}`},
		{5, "assistant_message", "agent", `{"content":{"type":"text","text":"still here"}}`},
	})

	got, total, err := NewAgentRepository(db).ListConversationEvents(t.Context(), conversation, agentdom.ConversationEventWindow{Limit: 20})
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	if len(got) != 6 || total != 6 {
		t.Fatalf("expected all six rows visible, got %d events and total %d", len(got), total)
	}
}

// transcriptRow is one agent_conversation_events row to plant, in the order a
// real turn would have written it.
type transcriptRow struct {
	index   int
	event   string
	source  string
	payload string
}

// insertTranscript creates a project conversation carrying the given events.
func insertTranscript(t *testing.T, db *sqlx.DB, rows []transcriptRow) uuid.UUID {
	t.Helper()
	fx := newIAMFx(t, db)
	project := fx.project()
	agent := fx.agent(&project, false)
	member := fx.member(project, fx.user(false), false)
	conversation := uuid.New()
	pgExec(t, db, `INSERT INTO agent_conversations (id, agent_id, project_id, trigger_type, triggered_by_member_id)
		VALUES ($1, $2, $3, 'chat_message', $4)`, conversation, agent, project, member)
	for _, r := range rows {
		pgExec(t, db, `INSERT INTO agent_conversation_events
				(id, conversation_id, event_index, event_type, event_source, payload, created_at)
			VALUES ($1, $2, $3, $4, $5, $6::jsonb, now())`,
			uuid.New(), conversation, r.index, r.event, r.source, r.payload)
	}
	return conversation
}

func assertEventIndexes(t *testing.T, events []*agentdom.AgentConversationEvent, want ...int) {
	t.Helper()
	got := make([]int, 0, len(events))
	for _, e := range events {
		got = append(got, e.EventIndex)
	}
	if len(got) != len(want) {
		t.Fatalf("expected event indexes %v, got %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("expected event indexes %v, got %v", want, got)
		}
	}
}
