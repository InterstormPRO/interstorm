package postgres

// Postgres-backed tests for the mail_send block. The block stores nothing of its own —
// the letter's row is the mail feature's outbox entry — so what the database has to
// guarantee for it is the two things the engine reads back: that a node's recipients,
// templates and key survive being written as JSONB, and that the run step records which
// queue row a given walk produced. Both fail silently in a unit test with a fake.

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
)

// addMailSendNode seeds a configured mail_send node on the mail-wait fixture's
// automation and returns it.
func addMailSendNode(t *testing.T, repo *AutomationRepository, fx mailWaitFixture, cfg automationdom.MailAction) *automationdom.Node {
	t.Helper()
	raw, err := json.Marshal(automationdom.ActionConfig{Mail: &cfg})
	if err != nil {
		t.Fatalf("marshal mail_send config: %v", err)
	}
	node := &automationdom.Node{
		ID: uuid.New(), AutomationID: fx.automation, Kind: automationdom.KindAction,
		Type: string(automationdom.ActionSendMail), Config: raw,
	}
	pgExec(t, repo.db,
		`INSERT INTO automation_nodes (id, automation_id, kind, type, config) VALUES ($1,$2,$3,$4,$5)`,
		node.ID, node.AutomationID, string(node.Kind), node.Type, string(raw))
	return node
}

// TestMailSendNodeConfigRoundTrips is the canvas's contract with the engine: a graph
// author typed a recipient list and a template, and the walk must read exactly those
// back. automation_nodes.config is one JSONB column, so this needs no migration — which
// is precisely why it is worth pinning: an array silently dropped by a struct tag would
// only show up as a letter that never reaches the person the node named.
func TestMailSendNodeConfigRoundTrips(t *testing.T) {
	repo, ctx, fx := mailWaitFx(t)
	threadTemplate := "{{mail.thread_id}}"
	written := addMailSendNode(t, repo, fx, automationdom.MailAction{
		To:             []string{"{{mail.sender}}", "lead@acme.test"},
		Cc:             []string{"team@acme.test"},
		Subject:        "Re: {{mail.subject}}",
		Text:           "We have opened a ticket.",
		HTML:           "<p>We have opened a ticket.</p>",
		ThreadID:       &threadTemplate,
		MailboxID:      &fx.mailbox,
		IdempotencyKey: "run:{{automation.run_id}}",
	})

	graph, err := repo.LoadGraph(ctx, fx.automation)
	if err != nil {
		t.Fatal(err)
	}
	var loaded *automationdom.Node
	for _, n := range graph.Nodes {
		if n.ID == written.ID {
			loaded = n
		}
	}
	if loaded == nil {
		t.Fatalf("the mail_send node is not in the loaded graph: %+v", graph.Nodes)
	}
	var cfg automationdom.ActionConfig
	if err := json.Unmarshal(loaded.Config, &cfg); err != nil {
		t.Fatalf("decode the loaded config: %v", err)
	}
	if cfg.Mail == nil {
		t.Fatal("the loaded config lost its mail section entirely")
	}
	got := cfg.Mail
	if len(got.To) != 2 || got.To[0] != "{{mail.sender}}" || got.To[1] != "lead@acme.test" {
		t.Errorf("recipients = %v, want both templates in the author's order", got.To)
	}
	if len(got.Cc) != 1 || got.Cc[0] != "team@acme.test" {
		t.Errorf("cc = %v, want the one address written", got.Cc)
	}
	if got.ThreadID == nil || *got.ThreadID != threadTemplate {
		t.Errorf("thread template = %v, want it kept verbatim for the walk to render", got.ThreadID)
	}
	if got.MailboxID == nil || *got.MailboxID != fx.mailbox {
		t.Errorf("mailbox = %v, want %s", got.MailboxID, fx.mailbox)
	}
	if got.Subject != "Re: {{mail.subject}}" || got.Text == "" || got.HTML == "" {
		t.Errorf("the letter changed on the round trip: %+v", got)
	}
	if got.IdempotencyKey != "run:{{automation.run_id}}" {
		t.Errorf("idempotency key = %q, want the author's template preserved", got.IdempotencyKey)
	}
}

// TestMailSendStepRemembersTheQueueRow is what a support engineer reads six days later:
// the run says which outbox row this walk produced, so "the automation mailed twice" is
// answerable from history rather than from the provider's logs.
func TestMailSendStepRemembersTheQueueRow(t *testing.T) {
	repo, ctx, fx := mailWaitFx(t)
	node := addMailSendNode(t, repo, fx, automationdom.MailAction{To: []string{"client@acme.test"}, Text: "hello"})
	outboxID, threadID := uuid.New(), fx.thread
	output, err := json.Marshal(map[string]any{
		"applied": true, "outbox_id": outboxID.String(), "thread_id": threadID.String(),
		"status": "queued", "recipients": []string{"client@acme.test"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateRunStep(ctx, &automationdom.RunStep{
		ID: uuid.New(), RunID: fx.run, NodeID: node.ID, Status: automationdom.RunStepCompleted,
		OutputSnapshot: output, ExecutedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	steps, err := repo.ListRunStepsByRun(ctx, fx.run)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 {
		t.Fatalf("steps = %d, want the send's one", len(steps))
	}
	var got map[string]any
	if err := json.Unmarshal(steps[0].OutputSnapshot, &got); err != nil {
		t.Fatalf("the step's output is not json: %v", err)
	}
	if got["outbox_id"] != outboxID.String() || got["status"] != "queued" {
		t.Fatalf("output = %v, want the queue row's id and status", got)
	}
}

// TestMailSendFollowsAPauseInTheSameRun is the composed graph's storage shape: one run
// holds an outstanding mail pause and, on the branch that resumes it, a send. The pause
// row carries the walk context the send templates against, so the pair has to coexist
// under the same run id — and the pause's uniqueness is per (run, request), which is what
// stops an answered request from being waited on twice while allowing the second request
// the same graph touches to be waited on as well.
func TestMailSendFollowsAPauseInTheSameRun(t *testing.T) {
	repo, ctx, fx := mailWaitFx(t)
	pause := &automationdom.Node{
		ID: uuid.New(), AutomationID: fx.automation, Kind: automationdom.KindAction,
		Type: string(automationdom.ActionWaitMailReply), Config: json.RawMessage(`{"mail":{"wait_minutes":30}}`),
	}
	pgExec(t, repo.db, `INSERT INTO automation_nodes (id, automation_id, kind, type, config) VALUES ($1,$2,$3,$4,$5)`,
		pause.ID, pause.AutomationID, string(pause.Kind), pause.Type, string(pause.Config))
	send := addMailSendNode(t, repo, fx, automationdom.MailAction{Text: "Did you get our answer?"})

	wait := fx.wait(fx.thread, time.Now().UTC().Add(time.Hour))
	wait.NodeID = pause.ID
	wait.Context.MailVars = map[string]string{"mail.subject": "Printer is on fire"}
	if err := repo.CreatePendingMailWait(ctx, wait); err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateRunStep(ctx, &automationdom.RunStep{
		ID: uuid.New(), RunID: fx.run, NodeID: send.ID, Status: automationdom.RunStepCompleted,
		OutputSnapshot: json.RawMessage(`{"applied":true}`), ExecutedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	outstanding, err := repo.ListPendingMailWaitsByThread(ctx, fx.thread)
	if err != nil {
		t.Fatal(err)
	}
	if len(outstanding) != 1 || outstanding[0].NodeID != pause.ID {
		t.Fatalf("pauses = %+v, want the one on the wait node", outstanding)
	}
	if outstanding[0].Context.MailVars["mail.subject"] != "Printer is on fire" {
		t.Fatalf("the resumed walk lost the letter it has to reference: %+v", outstanding[0].Context)
	}
	steps, err := repo.ListRunStepsByRun(ctx, fx.run)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 || steps[0].NodeID != send.ID {
		t.Fatalf("steps = %+v, want the send recorded beside the pause", steps)
	}

	// Claiming the pause releases it and leaves the send's history intact: the run is
	// finished, and everything it did is still readable.
	won, err := repo.DeletePendingMailWait(ctx, wait.ID)
	if err != nil || !won {
		t.Fatalf("claim = won:%v err:%v, want it won", won, err)
	}
	if n, err := repo.CountPendingMailWaits(ctx, fx.run); err != nil || n != 0 {
		t.Fatalf("pauses after the claim = %d err %v, want none", n, err)
	}
	if steps, err := repo.ListRunStepsByRun(ctx, fx.run); err != nil || len(steps) != 1 {
		t.Fatalf("the run's steps = %+v err %v, want the send still recorded", steps, err)
	}
}
