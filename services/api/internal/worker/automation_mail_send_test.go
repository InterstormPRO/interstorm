package worker

// The mail_send block. What these tests hold still is the part the mail service
// cannot see: that a graph's letter is written by the automation's own run and no
// other, that it never leaves the project that owns the request, and that an
// installation without the mail feature fails the step instead of the process.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
)

// fakeMailSender is the mail feature as the block sees it: what it was asked to send,
// and the answer it hands back. sendErr lets a test say the provider refused.
type fakeMailSender struct {
	sent      []maildom.SendInput
	entries   []*maildom.OutboxEntry
	mailboxes map[uuid.UUID]*maildom.Mailbox
	sendErr   error
	getErr    error
}

func (f *fakeMailSender) Send(_ context.Context, in maildom.SendInput) (*maildom.OutboxEntry, error) {
	if f.sendErr != nil {
		return nil, f.sendErr
	}
	f.sent = append(f.sent, in)
	if len(f.entries) > len(f.sent)-1 {
		return f.entries[len(f.sent)-1], nil
	}
	return &maildom.OutboxEntry{ID: uuid.New(), MailboxID: in.MailboxID, ThreadID: in.ThreadID, Status: maildom.OutboxQueued}, nil
}

func (f *fakeMailSender) GetMailbox(_ context.Context, id uuid.UUID) (*maildom.Mailbox, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	if mb, ok := f.mailboxes[id]; ok {
		return mb, nil
	}
	return nil, maildom.ErrMailboxNotFound
}

// mailSendFixture reuses the pause fixture's graph — a walk that came from a letter in
// this project — and attaches a mail_send node to walk, with the project's own mailbox
// readable.
type mailSendFixture struct {
	*mailPauseFixture
	sender  *fakeMailSender
	node    *automationdom.Node
	mailbox uuid.UUID
	foreign uuid.UUID
	unowned uuid.UUID
}

func newMailSendFixture(t *testing.T, action *automationdom.MailAction) *mailSendFixture {
	t.Helper()
	f := &mailSendFixture{mailPauseFixture: newMailPauseFixture(t)}
	f.node = &automationdom.Node{
		ID:           uuid.New(),
		AutomationID: f.repo.automation.ID,
		Kind:         automationdom.KindAction,
		Type:         string(automationdom.ActionSendMail),
		Config:       mustMarshalNode(t, &automationdom.ActionConfig{Mail: action}),
	}
	f.repo.nodes = append(f.repo.nodes, f.node)
	f.sender = &fakeMailSender{mailboxes: map[uuid.UUID]*maildom.Mailbox{}}
	f.sender.mailboxes[f.mailboxID] = ownedMailbox(f.mailboxID, f.projectID)
	// A second project's mailbox and one detached from every project: the two ways a node
	// can point at an address its own team has no business answering from.
	f.foreign, f.unowned = uuid.New(), uuid.New()
	f.sender.mailboxes[f.foreign] = ownedMailbox(f.foreign, uuid.New())
	f.sender.mailboxes[f.unowned] = ownedMailbox(f.unowned, uuid.Nil)
	f.c.mail = f.sender
	// The walker indexed the graph before this node was part of it, and a node it cannot
	// find is a node it silently does not walk.
	nodesByID, outgoing := indexGraph(&automationdom.Graph{
		Automation: f.repo.automation, Nodes: f.repo.nodes, Edges: f.repo.edges,
	})
	f.w.nodesByID, f.w.outgoing = nodesByID, outgoing
	return f
}

func ownedMailbox(id, projectID uuid.UUID) *maildom.Mailbox {
	mb := &maildom.Mailbox{ID: id, Email: "support@interstorm.test", AllowSend: true, Status: maildom.MailboxActive}
	if projectID != uuid.Nil {
		pinned := projectID
		mb.ProjectID = &pinned
	}
	return mb
}

func (f *mailSendFixture) walk() {
	f.w.walk(context.Background(), f.node.ID)
}

func (f *mailSendFixture) step() *automationdom.RunStep {
	for _, s := range f.repo.runSteps {
		if s.NodeID == f.node.ID {
			return s
		}
	}
	return nil
}

func (f *mailSendFixture) sent(t *testing.T) maildom.SendInput {
	t.Helper()
	if len(f.sender.sent) == 0 {
		t.Fatalf("no letter was handed to the mail service")
	}
	return f.sender.sent[0]
}

// TestWalkSendMail_AnswersTheRequestsOwnLetter is the block's default shape: an
// acknowledgement graph names no recipient and no thread, because the letter the walk
// came from already says who to write to and which conversation this belongs to.
func TestWalkSendMail_AnswersTheRequestsOwnLetter(t *testing.T) {
	f := newMailSendFixture(t, &automationdom.MailAction{Text: "We are on it."})

	f.walk()

	if n := len(f.sender.sent); n != 1 {
		t.Fatalf("letters handed to the service = %d, want 1", n)
	}
	in := f.sent(t)
	if in.ThreadID == nil || *in.ThreadID != f.threadID {
		t.Fatalf("thread = %v, want the request the walk is answering (%s)", in.ThreadID, f.threadID)
	}
	if in.MailboxID != f.mailboxID {
		t.Fatalf("mailbox = %s, want the request's own mailbox (%s)", in.MailboxID, f.mailboxID)
	}
	// The address belongs to the request, so the node is right to leave it empty and the
	// mail service completes it from the thread's letters.
	if len(in.To) != 0 {
		t.Errorf("recipients = %v, want none so the request answers itself", in.To)
	}
	if in.Subject != "Re: Не приходит счёт" {
		t.Errorf("subject = %q, want the request's own folded into a reply", in.Subject)
	}
	if in.AccountID != nil {
		t.Errorf("account = %s, want nil: a graph sends as the mailbox, not as a person", in.AccountID)
	}
	if step := f.step(); step == nil || step.Status != automationdom.RunStepCompleted {
		t.Errorf("step = %+v, want completed", step)
	}
}

// TestWalkSendMail_KeyIsTheRunAndTheNode is decision 3 of the plan: the letter is
// identified by this run visiting this node, so the at-least-once stream replay that
// starts a second walk of the same letter, and the retry of a walk that died halfway,
// both land on one outbox row instead of a second copy to the customer.
func TestWalkSendMail_KeyIsTheRunAndTheNode(t *testing.T) {
	f := newMailSendFixture(t, &automationdom.MailAction{To: []string{"client@acme.test"}, HTML: "<p>hello</p>"})

	f.walk()

	want := "run:" + f.runID.String() + ":" + f.node.ID.String()
	if got := f.sent(t).IdempotencyKey; got != want {
		t.Fatalf("idempotency key = %q, want %q", got, want)
	}
}

// TestWalkSendMail_AuthorsKeyWins: a graph that must be able to mail twice — a
// reminder and then an escalation — distinguishes its visits by naming its own key,
// which is the same escape hatch call_api's business key is.
func TestWalkSendMail_AuthorsKeyWins(t *testing.T) {
	f := newMailSendFixture(t, &automationdom.MailAction{
		To:             []string{"client@acme.test"},
		Text:           "still waiting",
		IdempotencyKey: "remind:{{mail.thread_id}}",
	})

	f.walk()

	if got := f.sent(t).IdempotencyKey; got != "remind:"+f.threadID.String() {
		t.Fatalf("key = %q, want the node's own template rendered", got)
	}
}

// TestWalkSendMail_KeepsAnotherProjectsMailboxOutOfTheLetter is the boundary check the
// node's config makes reachable: a mailbox id is a string on the canvas, and an
// automation must not be able to write from an address another team connected — nor
// from one that belongs to no project at all, since nobody would be answerable for it.
func TestWalkSendMail_KeepsAnotherProjectsMailboxOutOfTheLetter(t *testing.T) {
	cases := []struct {
		name    string
		pick    func(f *mailSendFixture) uuid.UUID
		wantMsg string
	}{
		{"another project's mailbox", func(f *mailSendFixture) uuid.UUID { return f.foreign }, "does not belong to this project"},
		{"a mailbox attached to no project", func(f *mailSendFixture) uuid.UUID { return f.unowned }, "does not belong to this project"},
		{"a mailbox that is not there", func(f *mailSendFixture) uuid.UUID { return uuid.New() }, "the mailbox does not exist"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			send := &automationdom.MailAction{To: []string{"client@acme.test"}, Text: "x"}
			f := newMailSendFixture(t, send)
			chosen := tc.pick(f)
			send.MailboxID = &chosen
			f.node.Config = mustMarshalNode(t, &automationdom.ActionConfig{Mail: send})

			f.walk()

			if len(f.sender.sent) != 0 {
				t.Fatalf("letters handed to the service = %d, want none — the step must fail before a queue row exists", len(f.sender.sent))
			}
			step := f.step()
			if step == nil || step.Status != automationdom.RunStepFailed {
				t.Fatalf("step = %+v, want failed", step)
			}
			if !strings.Contains(step.Error, tc.wantMsg) {
				t.Errorf("step error = %q, want it to say %q", step.Error, tc.wantMsg)
			}
		})
	}
}

// TestWalkSendMail_NeedsSomethingToAddress is the failure the author actually makes: a
// node placed on a task-triggered walk has no request to answer and no recipients, so
// the letter would go nowhere.
func TestWalkSendMail_NeedsSomethingToAddress(t *testing.T) {
	f := newMailSendFixture(t, &automationdom.MailAction{Text: "hello"})
	f.w.mail = nil

	f.walk()

	if len(f.sender.sent) != 0 {
		t.Fatal("a letter with neither recipients nor a request was handed to the service")
	}
	step := f.step()
	if step == nil || step.Status != automationdom.RunStepFailed {
		t.Fatalf("step = %+v, want failed", step)
	}
	if !strings.Contains(step.Error, "no recipients and no request") {
		t.Errorf("step error = %q, want it to say what is missing", step.Error)
	}
}

// TestWalkSendMail_NeedsABody: an empty letter is refused before the mailbox is read,
// because the customer's inbox is not where an unfinished node gets discovered.
func TestWalkSendMail_NeedsABody(t *testing.T) {
	f := newMailSendFixture(t, &automationdom.MailAction{To: []string{"client@acme.test"}, Text: "   "})

	f.walk()

	if len(f.sender.sent) != 0 {
		t.Fatal("an empty letter was handed to the service")
	}
	step := f.step()
	if step == nil || step.Status != automationdom.RunStepFailed || !strings.Contains(step.Error, "no body") {
		t.Fatalf("step = %+v, want a failed step naming the missing body", step)
	}
}

// TestWalkSendMail_DropsAnUnresolvedRecipient keeps a template that the walk cannot
// answer out of the envelope rather than out of the graph: {{task.reporter_email}} on a
// letter-triggered run has no task, and mailing the literal braces would bounce a
// letter that had other, valid, recipients.
func TestWalkSendMail_DropsAnUnresolvedRecipient(t *testing.T) {
	f := newMailSendFixture(t, &automationdom.MailAction{
		To:   []string{"{{task.reporter_email}}", "client@acme.test"},
		Text: "hello",
	})

	f.walk()

	if got := f.sent(t).To; len(got) != 1 || got[0] != "client@acme.test" {
		t.Fatalf("recipients = %v, want only the address the walk could resolve", got)
	}
}

// TestWalkSendMail_WithoutTheFeatureIsAFailedStep is WithDrive's rule repeated: an
// installation that has no mail service runs every other graph fine and tells the
// reader of this one why the letter did not go.
func TestWalkSendMail_WithoutTheFeatureIsAFailedStep(t *testing.T) {
	f := newMailSendFixture(t, &automationdom.MailAction{To: []string{"client@acme.test"}, Text: "hello"})
	f.c.mail = nil

	f.walk()

	step := f.step()
	if step == nil || step.Status != automationdom.RunStepFailed {
		t.Fatalf("step = %+v, want failed", step)
	}
	if !strings.Contains(step.Error, "mail access is not configured") {
		t.Errorf("step error = %q, want it to name the missing dependency", step.Error)
	}
}

// TestWalkSendMail_ReportsWhatTheServiceSaid: a mailbox whose owner turned sending off,
// a request in another mailbox, an address that is not one — all are the mail service's
// rules, and the run step has to carry its wording rather than a generic failure.
func TestWalkSendMail_ReportsWhatTheServiceSaid(t *testing.T) {
	f := newMailSendFixture(t, &automationdom.MailAction{To: []string{"client@acme.test"}, Text: "hello"})
	f.sender.sendErr = maildom.ErrNotSendable

	f.walk()

	step := f.step()
	if step == nil || step.Status != automationdom.RunStepFailed {
		t.Fatalf("step = %+v, want failed", step)
	}
	if !strings.Contains(step.Error, "not allowed to send") {
		t.Errorf("step error = %q, want the service's own reason", step.Error)
	}
}

// TestWalkSendMail_WalksOnAfterTheLetter is the difference between an action and a
// pause: a send continues the graph, which is what lets a reminder be followed by a
// tag.
func TestWalkSendMail_WalksOnAfterTheLetter(t *testing.T) {
	f := newMailSendFixture(t, &automationdom.MailAction{To: []string{"client@acme.test"}, Text: "hello"})
	after := branchNode()
	after.AutomationID = f.repo.automation.ID
	f.repo.nodes = append(f.repo.nodes, after)
	f.repo.edges = append(f.repo.edges, handleEdge(f.node, "", after))
	nodesByID, outgoing := indexGraph(&automationdom.Graph{
		Automation: f.repo.automation, Nodes: f.repo.nodes, Edges: f.repo.edges,
	})
	f.w.nodesByID, f.w.outgoing = nodesByID, outgoing

	f.walk()

	if !f.visited(after) {
		t.Error("the graph stopped at the send instead of walking on")
	}
}

// TestWalkSendMail_UsesTheRequestTheNodeNames lets one graph answer a different
// conversation than the letter that woke it — a weekly digest of the thread the task
// was created from, for instance.
func TestWalkSendMail_UsesTheRequestTheNodeNames(t *testing.T) {
	other := uuid.New()
	f := newMailSendFixture(t, &automationdom.MailAction{
		Text:     "your request moved",
		ThreadID: strPtr(other.String()),
	})

	f.walk()

	if got := f.sent(t).ThreadID; got == nil || *got != other {
		t.Fatalf("thread = %v, want the one the node names (%s)", got, other)
	}
}

// TestWalkSendMail_OpensARequestWhenThereIsNothingToAnswer: a proactive letter — a
// renewal notice — has no thread, and the mail service folds one from its subject.
func TestWalkSendMail_OpensARequestWhenThereIsNothingToAnswer(t *testing.T) {
	f := newMailSendFixture(t, &automationdom.MailAction{
		To:      []string{"client@acme.test"},
		Subject: "Your contract ends next month",
		Text:    "details inside",
	})
	f.w.mail = nil
	f.node.Config = mustMarshalNode(t, &automationdom.ActionConfig{Mail: &automationdom.MailAction{
		To: []string{"client@acme.test"}, Subject: "Your contract ends next month",
		Text: "details inside", MailboxID: &f.mailboxID,
	}})

	f.walk()

	in := f.sent(t)
	if in.ThreadID != nil {
		t.Errorf("thread = %s, want none so the service opens a request", *in.ThreadID)
	}
	if in.Subject != "Your contract ends next month" {
		t.Errorf("subject = %q, want the node's own", in.Subject)
	}
}

// TestWalkSendMail_RecordsTheLedgerRow gives the run history the thing a support
// engineer asks first: which queue row is this letter, and did it go.
func TestWalkSendMail_RecordsTheLedgerRow(t *testing.T) {
	f := newMailSendFixture(t, &automationdom.MailAction{To: []string{"client@acme.test"}, Text: "hello"})
	rowID := uuid.New()
	f.sender.entries = []*maildom.OutboxEntry{{
		ID: rowID, MailboxID: f.mailboxID, Status: maildom.OutboxSent, ToAddrs: []string{"client@acme.test"},
	}}

	f.walk()

	step := f.step()
	if step == nil || step.OutputSnapshot == nil {
		t.Fatalf("step = %+v, want its output recorded", step)
	}
	var out map[string]any
	if err := json.Unmarshal(step.OutputSnapshot, &out); err != nil {
		t.Fatalf("output is not json: %v", err)
	}
	if out["outbox_id"] != rowID.String() || out["status"] != string(maildom.OutboxSent) {
		t.Fatalf("output = %v, want the ledger row's id and status", out)
	}
}

// TestMailSendAndPauseCompose is the service-desk loop the two blocks exist for: answer,
// wait for the customer, chase them if they go silent. It is one walk, not three tests
// bolted together, because the pause is only correct if the walk that resumes it still
// knows which request it is chasing.
func TestMailSendAndPauseCompose(t *testing.T) {
	f := newMailPauseFixture(t)
	send := &automationdom.Node{
		ID: uuid.New(), AutomationID: f.repo.automation.ID,
		Kind:   automationdom.KindAction,
		Type:   string(automationdom.ActionSendMail),
		Config: mustMarshalNode(t, &automationdom.ActionConfig{Mail: &automationdom.MailAction{Text: "Did you get our answer?"}}),
	}
	f.repo.nodes = append(f.repo.nodes, send)
	f.repo.edges = append(f.repo.edges, handleEdge(f.pause, automationdom.MailWaitHandleTimeout, send))
	nodesByID, outgoing := indexGraph(&automationdom.Graph{
		Automation: f.repo.automation, Nodes: f.repo.nodes, Edges: f.repo.edges,
	})
	f.w.nodesByID, f.w.outgoing = nodesByID, outgoing
	sender := &fakeMailSender{mailboxes: map[uuid.UUID]*maildom.Mailbox{f.mailboxID: ownedMailbox(f.mailboxID, f.projectID)}}
	f.c.mail = sender
	wait := f.seedPaused(time.Now().UTC().Add(-time.Minute))

	// The timeout branch runs the send, on a walk reconstructed from the pause row.
	if err := f.c.resumeMailWait(context.Background(), wait, automationdom.MailWaitHandleTimeout); err != nil {
		t.Fatalf("resume by timeout: %v", err)
	}

	if len(sender.sent) != 1 {
		t.Fatalf("letters = %d, want the chase letter to have gone out", len(sender.sent))
	}
	got := sender.sent[0]
	if got.ThreadID == nil || *got.ThreadID != f.threadID {
		t.Fatalf("chase letter addressed thread %v, want the silent request %s", got.ThreadID, f.threadID)
	}
	if got.MailboxID != f.mailboxID {
		t.Fatalf("chase letter sent from %s, want the request's mailbox", got.MailboxID)
	}
}

// TestMailSendBlockIsRegistered is the registry's own contract: a block that is not in
// BuiltinBlocks cannot be enabled by the superadmin and is rejected at save time.
func TestMailSendBlockIsRegistered(t *testing.T) {
	found := false
	for _, b := range automationdom.BuiltinBlocks() {
		if b.Type == string(automationdom.ActionSendMail) && b.Kind == automationdom.KindAction {
			found = true
		}
	}
	if !found {
		t.Fatal("mail_send is not in BuiltinBlocks, so no graph can use it")
	}
	if !automationdom.ValidBuiltinActionTypes[automationdom.ActionSendMail] {
		t.Error("mail_send is not a valid built-in action type")
	}
	if automationdom.NodeRequiresTask(automationdom.KindAction, string(automationdom.ActionSendMail)) {
		t.Error("mail_send requires a task, so a letter-triggered graph could never answer")
	}
}
