package dto

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	agentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/agent"
)

// TestConversationFromEntity_ErrorMessage guards against the field silently
// going missing from the response again — it exists on the domain entity
// and in Postgres, but AgentConversationResponse originally never declared
// it at all, so every failed conversation's error was persisted correctly
// yet never reached the frontend. No compiler or json.Marshal error catches
// a dropped field like that, only a test asserting the value round-trips.
func TestConversationFromEntity_ErrorMessage(t *testing.T) {
	msg := "The LLM provider account has run out of tokens/credits or needs payment. Please check its billing or plan, then try again."
	c := &agentdom.AgentConversation{
		ID:           uuid.New(),
		AgentID:      uuid.New(),
		Status:       "failed",
		ErrorMessage: &msg,
	}

	resp := ConversationFromEntity(c, ConversationCostView{})

	if resp.ErrorMessage == nil {
		t.Fatal("ErrorMessage = nil, want it populated from the entity")
	}
	if *resp.ErrorMessage != msg {
		t.Errorf("ErrorMessage = %q, want %q", *resp.ErrorMessage, msg)
	}
}

func TestConversationFromEntity_ErrorMessageNil(t *testing.T) {
	c := &agentdom.AgentConversation{
		ID:      uuid.New(),
		AgentID: uuid.New(),
		Status:  "running",
	}

	resp := ConversationFromEntity(c, ConversationCostView{})

	if resp.ErrorMessage != nil {
		t.Errorf("ErrorMessage = %q, want nil for a conversation that hasn't failed", *resp.ErrorMessage)
	}
}

// TestConversationFromEntity_LastMessageSnippet is the chat archive's preview
// line: it must survive the mapping, and a conversation with nothing to preview
// must omit the key rather than send an empty string the UI would render as a
// blank row.
func TestConversationFromEntity_LastMessageSnippet(t *testing.T) {
	snippet := "Сделай шапку прозрачной"
	c := &agentdom.AgentConversation{
		ID:                 uuid.New(),
		AgentID:            uuid.New(),
		Status:             "finished",
		LastMessageSnippet: &snippet,
	}

	resp := ConversationFromEntity(c, ConversationCostView{})
	if resp.LastMessageSnippet == nil || *resp.LastMessageSnippet != snippet {
		t.Fatalf("LastMessageSnippet = %v, want %q", resp.LastMessageSnippet, snippet)
	}
	body, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(body), `"last_message_snippet":"Сделай шапку прозрачной"`) {
		t.Errorf("response JSON lacks the preview: %s", body)
	}

	empty := ConversationFromEntity(&agentdom.AgentConversation{
		ID:      uuid.New(),
		AgentID: uuid.New(),
		Status:  "paused",
	}, ConversationCostView{})
	body, err = json.Marshal(empty)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(body), "last_message_snippet") {
		t.Errorf("a conversation with no preview must omit the key, got %s", body)
	}
}

// TestConversationFromEntity_CostView is the money matrix: which currency is
// displayed, whether the conversion is computable yet, and whether the caller
// holds settings.cost:write. Only the last one may see cost_usd — that field is
// the whole reason the DTO takes a view instead of reading the entity's number,
// so it is asserted on the marshalled JSON rather than on the struct.
func TestConversationFromEntity_CostView(t *testing.T) {
	cost := 0.85
	rubles := 78.625

	cases := []struct {
		name string
		cost *float64
		view ConversationCostView
		// wantRaw is checked against the JSON body, not the struct.
		wantRaw      bool
		wantDisplay  *float64
		wantCurrency string
		wantNoMoney  bool
	}{
		{
			name: "usd for a member",
			cost: &cost,
			view: ConversationCostView{Currency: "USD", Display: &cost},
			// The display value happens to equal the raw one, but the raw
			// field must still be absent: the markup is not public.
			wantDisplay:  &cost,
			wantCurrency: "USD",
		},
		{
			name:         "usd for a cost admin",
			cost:         &cost,
			view:         ConversationCostView{Currency: "USD", Display: &cost, ShowRaw: true},
			wantRaw:      true,
			wantDisplay:  &cost,
			wantCurrency: "USD",
		},
		{
			name:         "rub for a member",
			cost:         &cost,
			view:         ConversationCostView{Currency: "RUB", Display: &rubles},
			wantDisplay:  &rubles,
			wantCurrency: "RUB",
		},
		{
			name:         "rub for a cost admin keeps the source",
			cost:         &cost,
			view:         ConversationCostView{Currency: "RUB", Display: &rubles, ShowRaw: true},
			wantRaw:      true,
			wantDisplay:  &rubles,
			wantCurrency: "RUB",
		},
		{
			name: "rub before a rate is entered",
			cost: &cost,
			// DisplayCost reports nil when the active currency has no number
			// behind it: the UI shows "—" instead of quietly switching back.
			view:         ConversationCostView{Currency: "RUB"},
			wantCurrency: "RUB",
		},
		{
			name:        "a conversation that never spent",
			cost:        nil,
			view:        ConversationCostView{Currency: "RUB", Display: &rubles, ShowRaw: true},
			wantNoMoney: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &agentdom.AgentConversation{
				ID:      uuid.New(),
				AgentID: uuid.New(),
				Status:  "completed",
				CostUSD: tc.cost,
			}

			resp := ConversationFromEntity(c, tc.view)
			body, err := json.Marshal(resp)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}

			if tc.wantNoMoney {
				if strings.Contains(string(body), "cost_usd") || strings.Contains(string(body), "cost_currency") {
					t.Fatalf("expected no money fields at all, got %s", body)
				}
				return
			}

			if got := strings.Contains(string(body), `"cost_usd":`); got != tc.wantRaw {
				t.Errorf("cost_usd present = %v, want %v (%s)", got, tc.wantRaw, body)
			}
			if resp.CostCurrency != tc.wantCurrency {
				t.Errorf("CostCurrency = %q, want %q", resp.CostCurrency, tc.wantCurrency)
			}
			switch {
			case tc.wantDisplay == nil && resp.CostDisplay != nil:
				t.Errorf("CostDisplay = %v, want nil", *resp.CostDisplay)
			case tc.wantDisplay != nil && resp.CostDisplay == nil:
				t.Errorf("CostDisplay = nil, want %v", *tc.wantDisplay)
			case tc.wantDisplay != nil && *resp.CostDisplay != *tc.wantDisplay:
				t.Errorf("CostDisplay = %v, want %v", *resp.CostDisplay, *tc.wantDisplay)
			}
		})
	}
}
