package postgres

import (
	"encoding/json"
	"strings"
	"testing"

	agentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/agent"
)

// TestConversation_LastMessageSnippet pins the archive preview line the sites
// studio chat history reads. It is computed in SQL, so no fake can prove it: the
// newest *visible* dialogue line wins, a tool call's payload never becomes the
// preview, a chunk that carries no text is skipped rather than blanking the row,
// and the string-shaped content older rows used is still read.
func TestConversation_LastMessageSnippet(t *testing.T) {
	db := newIAMPGTestDB(t)
	repo := NewAgentRepository(db)

	// One conversation per rule, so a regression names itself.
	cases := []struct {
		name string
		rows []transcriptRow
		want *string
	}{
		{
			// Index 1 is struck out by the marker at 2; 3 is tool traffic; 4 is a
			// chunk with no text. What is left is the question itself.
			name: "newest visible dialogue line",
			rows: []transcriptRow{
				{0, "user_message", "user", `{"content":{"type":"text","text":"первый вопрос"}}`},
				{1, "agent_message_chunk", "agent", `{"content":{"type":"text","text":"заменённый ответ"}}`},
				{2, agentdom.EventTurnRestarted, "system", `{"supersede_after":0}`},
				{3, "tool_call", "agent", `{"content":{"type":"text","text":"ls -la"}}`},
				{4, "agent_message_chunk", "agent", `{"content":{"type":"image"}}`},
			},
			want: strPtr("первый вопрос"),
		},
		{
			name: "string-shaped content",
			rows: []transcriptRow{
				{0, "user_message", "user", `{"content":"простой string content"}`},
			},
			want: strPtr("простой string content"),
		},
		{
			// The preview exists to show a message, so a conversation that only
			// ever called tools has none at all — the DTO then omits the field.
			name: "no dialogue text",
			rows: []transcriptRow{
				{0, "tool_call", "agent", `{"tool":"bash","content":{"type":"text","text":"ls"}}`},
				{1, "turn_usage", "system", `{"input_tokens":1}`},
			},
			want: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conversation := insertTranscript(t, db, tc.rows)
			got, err := repo.FindConversationByID(t.Context(), conversation)
			if err != nil {
				t.Fatalf("find conversation: %v", err)
			}
			if tc.want == nil {
				if got.LastMessageSnippet != nil {
					t.Fatalf("expected no preview line, got %q", *got.LastMessageSnippet)
				}
				return
			}
			if got.LastMessageSnippet == nil {
				t.Fatalf("expected preview %q, got none", *tc.want)
			}
			if *got.LastMessageSnippet != *tc.want {
				t.Fatalf("preview = %q, want %q", *got.LastMessageSnippet, *tc.want)
			}
		})
	}
}

// TestConversation_LastMessageSnippet_Truncated: the cap is 160 characters, cut
// on a character boundary — never mid-rune, which for a Cyrillic reply is the
// difference between a preview and a replacement character.
func TestConversation_LastMessageSnippet_Truncated(t *testing.T) {
	db := newIAMPGTestDB(t)
	text := "длинный вопрос " + strings.Repeat("а", 200)
	payload, err := json.Marshal(map[string]any{
		"content": map[string]any{"type": "text", "text": text},
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	conversation := insertTranscript(t, db, []transcriptRow{
		{0, "user_message", "user", string(payload)},
	})

	got, err := NewAgentRepository(db).FindConversationByID(t.Context(), conversation)
	if err != nil {
		t.Fatalf("find conversation: %v", err)
	}
	if got.LastMessageSnippet == nil {
		t.Fatal("expected a preview line, got none")
	}
	snippet := []rune(*got.LastMessageSnippet)
	if len(snippet) != 160 {
		t.Errorf("preview is %d characters, expected exactly 160", len(snippet))
	}
	if !strings.HasPrefix(*got.LastMessageSnippet, "длинный вопрос ") {
		t.Errorf("preview lost its beginning: %q", *got.LastMessageSnippet)
	}
	if strings.ContainsRune(*got.LastMessageSnippet, '\uFFFD') {
		t.Error("preview was cut mid-character")
	}
}
