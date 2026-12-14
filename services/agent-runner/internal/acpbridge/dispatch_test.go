package acpbridge

import (
	"testing"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/agent"
)

// TestStartTurnDispatchCarriesRegenerate covers the ACP half of services/api's
// regenerate. Unlike the llm path, the ACP path records user_message on the
// user's own machine (apps/acp-bridge's runner.go writes it from the turn's
// display_message), so handler.go's "a replay writes no question" rule has to
// reach the daemon through this dispatch or a replayed turn would append the
// person's question a second time.
func TestStartTurnDispatchCarriesRegenerate(t *testing.T) {
	cfg := &agent.ACPConfig{ID: uuid.New(), ACPProvider: "claude-code"}
	trigger := agent.Trigger{
		ConversationID: uuid.New(),
		TriggerType:    agent.TriggerChatMessage,
		Message:        "the question",
	}

	if got := startTurnDispatch(trigger, cfg)["regenerate"]; got != false {
		t.Errorf("an ordinary turn must dispatch regenerate=false, got %v", got)
	}

	trigger.Regenerate = true
	replay := startTurnDispatch(trigger, cfg)
	if got := replay["regenerate"]; got != true {
		t.Errorf("a replayed turn must dispatch regenerate=true, got %v", got)
	}
	// The question travels unchanged: a replay replaces the answer, never the
	// text the person typed the first time.
	if got := replay["display_message"]; got != "the question" {
		t.Errorf("display_message = %v, want the original question", got)
	}
	if got := replay["type"]; got != "start_turn" {
		t.Errorf("type = %v, want start_turn", got)
	}
}
