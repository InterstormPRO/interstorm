package chatloop

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/agent"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/repository/postgres"
)

func TestBuildMessagesDoesNotRepeatThePersistedUserMessage(t *testing.T) {
	// The handler persists the user's message before calling the loop, so
	// the newest stored message already is this turn's.
	history := []postgres.ConversationMessage{
		{Role: "user", Text: "what is interstorm?"},
		{Role: "assistant", Text: "a project platform"},
		{Role: "user", Text: "and tasks?"},
	}
	trigger := agent.Trigger{Message: "and tasks?", TriggerType: agent.TriggerChatMessage}

	out := buildMessages(history, trigger)
	if len(out) != 3 {
		t.Fatalf("messages = %#v, want the stored three", out)
	}
	if out[2].Role != roleUser || out[2].Text != "and tasks?" {
		t.Fatalf("last message = %#v, want this turn's message once", out[2])
	}
}

func TestBuildMessagesAppendsAnUnstoredMessage(t *testing.T) {
	history := []postgres.ConversationMessage{
		{Role: "user", Text: "hello"},
		{Role: "assistant", Text: "hi"},
	}
	trigger := agent.Trigger{Message: "who are you?", TriggerType: agent.TriggerChatMessage}

	out := buildMessages(history, trigger)
	if len(out) != 3 {
		t.Fatalf("messages = %#v, want history plus the new message", out)
	}
	if out[2].Role != roleUser || out[2].Text != "who are you?" {
		t.Fatalf("last message = %#v", out[2])
	}
}

func TestBuildMessagesFoldsAttachedContext(t *testing.T) {
	trigger := agent.Trigger{
		Message:     "summarize this",
		TriggerType: agent.TriggerChatMessage,
		ContextItems: []agent.ContextItemRef{
			{Type: "task", ID: uuid.New().String()},
		},
	}
	out := buildMessages(nil, trigger)
	if len(out) != 1 {
		t.Fatalf("messages = %#v, want one", out)
	}
	if !strings.HasPrefix(out[0].Text, "summarize this") {
		t.Fatalf("message = %q, want the user's text first", out[0].Text)
	}
	if len(out[0].Text) == len("summarize this") {
		t.Fatalf("message = %q, want the attached context folded in", out[0].Text)
	}
}

func TestBuildMessagesTaskAssignmentHasADefault(t *testing.T) {
	// A bare task-assignment trigger carries no message text — the loop
	// still has to give the model something to act on.
	out := buildMessages(nil, agent.Trigger{TriggerType: agent.TriggerTaskAssigned})
	if len(out) != 1 || !strings.Contains(out[0].Text, "assigned a task") {
		t.Fatalf("messages = %#v, want the task-assignment default", out)
	}
}

func TestTrimHistoryCapsTheMessageCount(t *testing.T) {
	msgs := make([]Message, 0, historyMessageLimit+5)
	for i := 0; i < historyMessageLimit+5; i++ {
		msgs = append(msgs, Message{Role: roleUser, Text: "m"})
	}
	out := trimHistory(msgs)
	if len(out) != historyMessageLimit {
		t.Fatalf("len = %d, want %d", len(out), historyMessageLimit)
	}
}

func TestTrimHistoryCapsTheCharacterBudget(t *testing.T) {
	big := strings.Repeat("x", historyCharBudget/2)
	msgs := []Message{
		{Role: roleUser, Text: big},
		{Role: roleAssistant, Text: big},
		{Role: roleUser, Text: big},
		{Role: roleUser, Text: "still here"},
	}
	out := trimHistory(msgs)
	if len(out) >= len(msgs) {
		t.Fatalf("len = %d, want the oldest messages dropped", len(out))
	}
	if !strings.Contains(out[0].Text, "omitted for length") {
		t.Fatalf("first message = %q, want the omission note", out[0].Text)
	}
	if out[len(out)-1].Text != "still here" {
		t.Fatalf("last message = %q, want the newest kept", out[len(out)-1].Text)
	}
	total := 0
	for _, m := range out {
		total += len(m.Text)
	}
	if total > historyCharBudget {
		t.Fatalf("kept %d characters, want at most %d", total, historyCharBudget)
	}
}

func TestTrimHistoryStartsWithAUserTurn(t *testing.T) {
	// The count cap slices on message boundaries and can land on an
	// assistant reply. Anthropic rejects a request whose first message
	// isn't the user's, so the omitted-history note has to take that slot.
	msgs := make([]Message, 0, historyMessageLimit+1)
	for i := 0; i < historyMessageLimit+1; i++ {
		role := roleUser
		if i%2 == 1 {
			role = roleAssistant
		}
		msgs = append(msgs, Message{Role: role, Text: "m"})
	}
	if msgs[len(msgs)-historyMessageLimit].Role != roleAssistant {
		t.Fatalf("fixture does not slice onto an assistant message")
	}

	out := trimHistory(msgs)
	if out[0].Role != roleUser || !strings.Contains(out[0].Text, "omitted for length") {
		t.Fatalf("first message = %#v, want the omission note as a user turn", out[0])
	}
	if out[len(out)-1].Text != "m" {
		t.Fatalf("last message = %#v, want the newest kept", out[len(out)-1])
	}
}

func TestBuildSystemPromptDescribesTheCurrentScope(t *testing.T) {
	cfg := agent.Config{Handle: "helper", SystemPrompt: "Be brief."}

	global := buildSystemPrompt(cfg, agent.Trigger{})
	if !strings.HasPrefix(global, "Be brief.") {
		t.Fatalf("global prompt = %q, want the persona first", global)
	}
	if !strings.Contains(global, "`list_projects` first") {
		t.Fatalf("global prompt = %q, want guidance to look the project up", global)
	}

	projectID := uuid.New()
	scoped := buildSystemPrompt(cfg, agent.Trigger{ProjectID: projectID})
	if !strings.Contains(scoped, projectID.String()) {
		t.Fatalf("project prompt = %q, want the project id", scoped)
	}
	if strings.Contains(scoped, "`list_projects` first") {
		t.Fatalf("project prompt = %q, want no instruction to look the project up", scoped)
	}
	if !strings.Contains(scoped, "chat agent") {
		t.Fatalf("project prompt = %q, want the chat-agent note", scoped)
	}
}

func TestBuildSystemPromptFoldsEnabledSkillsOnly(t *testing.T) {
	cfg := agent.Config{
		Handle: "helper",
		Skills: []agent.Skill{
			{SkillName: "interstorm", SkillContent: "Always use Interstorm PRO MCP.", IsEnabled: true},
			{SkillName: "retired", SkillContent: "Never apply this.", IsEnabled: false},
			{SkillName: "empty", SkillContent: "   ", IsEnabled: true},
		},
	}
	prompt := buildSystemPrompt(cfg, agent.Trigger{})
	if !strings.Contains(prompt, "Always use Interstorm PRO MCP.") {
		t.Fatalf("prompt = %q, want the enabled skill", prompt)
	}
	if strings.Contains(prompt, "Never apply this.") || strings.Contains(prompt, "### empty") {
		t.Fatalf("prompt = %q, want disabled/empty skills left out", prompt)
	}
}

// A chat agent that is never told it can search answers the web-shaped part of
// a conversation from memory. The paragraph has to name the tools, say when to
// reach for them and keep the citation rule, since an uncited search result is
// indistinguishable from a guess.
func TestBuildSystemPromptTellsTheAgentItCanSearchTheWeb(t *testing.T) {
	prompt := buildSystemPrompt(agent.Config{Handle: "helper"}, agent.Trigger{})
	for _, want := range []string{"`web_search`", "`web_fetch`", "`save_page_to_knowledge`", "Cite the URL"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt = %q, want the web-tools guidance %q", prompt, want)
		}
	}
	// The tools reach the web through the platform, so the "no filesystem"
	// statement must not have been quietly widened into "no web".
	if !strings.Contains(prompt, "no shell, no filesystem and no repository checkout") {
		t.Fatalf("prompt = %q, want the sandbox limitation still stated", prompt)
	}
	if i, j := strings.Index(prompt, "no shell, no filesystem"), strings.Index(prompt, "`web_search`"); i > j {
		t.Fatalf("prompt = %q, want the web tools after the limitations they work around", prompt)
	}
}
