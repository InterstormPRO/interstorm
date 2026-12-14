package worker

// The mail_wait_reply pause and its two endings. What these tests hold still is the part of
// the pause that a graph on the canvas cannot show: that walking stops, that exactly one of
// "somebody answered" and "nobody answered in time" continues a given run, and that the walk
// that wakes up still knows which request it was answering.

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
)

// mailWaitNode is a paused walk's node: 30 minutes to answer the request the walk is already
// working on, unless a test names another one.
func mailWaitNode(t *testing.T, waitMinutes *int, threadTemplate *string) *automationdom.Node {
	t.Helper()
	config, err := json.Marshal(automationdom.ActionConfig{Mail: &automationdom.MailAction{
		WaitMinutes: waitMinutes,
		ThreadID:    threadTemplate,
	}})
	if err != nil {
		t.Fatalf("marshal mail_wait_reply config: %v", err)
	}
	return &automationdom.Node{
		ID:     uuid.New(),
		Kind:   automationdom.KindAction,
		Type:   string(automationdom.ActionWaitMailReply),
		Config: config,
	}
}

// branchNode is a walk's destination: call_api with no url fails its step without touching the
// network, which is exactly what a test needs — proof that this branch and only this branch was
// entered, with no dependency on any service being wired up.
func branchNode() *automationdom.Node {
	return &automationdom.Node{
		ID:     uuid.New(),
		Kind:   automationdom.KindAction,
		Type:   string(automationdom.ActionCallAPI),
		Config: json.RawMessage(`{}`),
	}
}

func handleEdge(from *automationdom.Node, handle string, to *automationdom.Node) *automationdom.Edge {
	if handle == "" {
		return &automationdom.Edge{ID: uuid.New(), SourceNodeID: from.ID, TargetNodeID: to.ID}
	}
	copied := handle
	return &automationdom.Edge{ID: uuid.New(), SourceNodeID: from.ID, SourceHandle: &copied, TargetNodeID: to.ID}
}

// mailPauseFixture is one automation: a mail_wait_reply node with a "replied" branch and a
// "timeout" branch, plus the consumer and walk state to run it.
type mailPauseFixture struct {
	c         *AutomationConsumer
	client    *redis.Client
	repo      *fakePauseResumeRepo
	projectID uuid.UUID
	runID     uuid.UUID
	threadID  uuid.UUID
	mailboxID uuid.UUID
	pause     *automationdom.Node
	replied   *automationdom.Node
	timedOut  *automationdom.Node
	w         *walker
}

func newMailPauseFixture(t *testing.T) *mailPauseFixture {
	t.Helper()
	minutes := 30
	f := &mailPauseFixture{
		projectID: uuid.New(),
		runID:     uuid.New(),
		threadID:  uuid.New(),
		mailboxID: uuid.New(),
		pause:     mailWaitNode(t, &minutes, nil),
		replied:   branchNode(),
		timedOut:  branchNode(),
	}
	automation := &automationdom.Automation{ID: uuid.New(), ProjectID: f.projectID, Name: "Answer requests", Status: automationdom.StatusActive}
	run := &automationdom.Run{ID: f.runID, AutomationID: automation.ID, Status: automationdom.RunStatusRunning}
	// LoadGraph hands every node its automation, and a pause row is keyed on it — a node
	// without one would fail the pause for the fixture's reason rather than the graph's.
	for _, n := range []*automationdom.Node{f.pause, f.replied, f.timedOut} {
		n.AutomationID = automation.ID
	}
	f.repo = &fakePauseResumeRepo{
		automation: automation,
		nodes:      []*automationdom.Node{f.pause, f.replied, f.timedOut},
		edges: []*automationdom.Edge{
			handleEdge(f.pause, automationdom.MailWaitHandleReplied, f.replied),
			handleEdge(f.pause, automationdom.MailWaitHandleTimeout, f.timedOut),
		},
		pendingMailWaits: map[uuid.UUID]*automationdom.PendingMailWait{},
		runs:             map[uuid.UUID]*automationdom.Run{f.runID: run},
	}
	c, client := newTestConsumerWithRedis(t, f.repo, &fakePluginTriggerTaskReader{}, nil)
	t.Cleanup(func() { _ = client.Close() })
	f.c, f.client = c, client

	mail := mailActivity(f.projectID, f.threadID, mailEntry(f.projectID, f.threadID, f.mailboxID, uuid.New(), nil))
	nodesByID, outgoing := indexGraph(&automationdom.Graph{Automation: f.repo.automation, Nodes: f.repo.nodes, Edges: f.repo.edges})
	f.w = &walker{
		consumer:  c,
		projectID: f.projectID,
		mail:      mail,
		runID:     f.runID,
	}
	f.w.nodesByID, f.w.outgoing = nodesByID, outgoing
	f.w.visited = map[uuid.UUID]bool{}
	return f
}

// replyEntry is the stream entry mailsvc writes when a letter arrives from outside.
func (f *mailPauseFixture) replyEntry(extra map[string]string) redis.XMessage {
	return mailEntry(f.projectID, f.threadID, f.mailboxID, uuid.New(), extra)
}

// seedPaused puts the fixture into the state a walk reaches by running: the pause recorded its
// step and one row is outstanding on the request.
func (f *mailPauseFixture) seedPaused(resumeAt time.Time) *automationdom.PendingMailWait {
	wait := &automationdom.PendingMailWait{
		ID: uuid.New(), RunID: f.runID, NodeID: f.pause.ID,
		AutomationID: f.repo.automation.ID, ProjectID: f.projectID, ThreadID: f.threadID,
		ResumeAt: resumeAt, CreatedAt: time.Now().UTC(),
		Context: f.w.walkContext(),
	}
	f.repo.pendingMailWaits[wait.ID] = wait
	f.repo.runSteps = append(f.repo.runSteps, &automationdom.RunStep{ID: uuid.New(), RunID: f.runID, NodeID: f.pause.ID, Status: automationdom.RunStepCompleted})
	return wait
}

func (f *mailPauseFixture) visited(node *automationdom.Node) bool {
	for _, s := range f.repo.runSteps {
		if s.NodeID == node.ID && s.RunID == f.runID {
			return true
		}
	}
	return false
}

// TestWalkWaitMailReply_PausesWithoutWalkingOn is the block's defining behavior: unlike every
// other action, it stops the traversal. A graph that walked its outgoing edges here would run
// the "answered" branch the moment the letter arrived, which is the same as not waiting at all.
func TestWalkWaitMailReply_PausesWithoutWalkingOn(t *testing.T) {
	f := newMailPauseFixture(t)

	f.w.walk(context.Background(), f.pause.ID)

	if len(f.repo.pendingMailWaits) != 1 {
		t.Fatalf("outstanding pauses = %d, want exactly one", len(f.repo.pendingMailWaits))
	}
	var wait *automationdom.PendingMailWait
	for _, w := range f.repo.pendingMailWaits {
		wait = w
	}
	if wait.RunID != f.runID || wait.NodeID != f.pause.ID || wait.AutomationID != f.repo.automation.ID {
		t.Fatalf("the pause does not point back at the walk: %+v", wait)
	}
	if wait.ThreadID != f.threadID {
		t.Fatalf("paused on request %s, want the request the walk is answering (%s)", wait.ThreadID, f.threadID)
	}
	if until := time.Until(wait.ResumeAt); until < 29*time.Minute || until > 31*time.Minute {
		t.Fatalf("deadline is %v away, want the node's 30 minutes", until)
	}
	if wait.Context.MailThreadID == nil || *wait.Context.MailThreadID != f.threadID {
		t.Fatalf("the pause dropped the request the resumed walk needs: %+v", wait.Context)
	}
	if f.visited(f.replied) || f.visited(f.timedOut) {
		t.Error("a paused walk ran one of its branches")
	}
	if !f.visited(f.pause) {
		t.Error("the pause did not record its own step, so the run history cannot say what it is waiting on")
	}
}

// TestWalkWaitMailReply_NeedsItsDeadline: a pause without an end is a run that hangs forever,
// which is the hole the agent pause left open. A node saved without wait_minutes is therefore a
// failed step rather than an open-ended wait.
func TestWalkWaitMailReply_NeedsItsDeadline(t *testing.T) {
	f := newMailPauseFixture(t)
	missing := mailWaitNode(t, nil, nil)
	f.pause.Config = missing.Config
	f.w.walk(context.Background(), f.pause.ID)

	if len(f.repo.pendingMailWaits) != 0 {
		t.Fatalf("outstanding pauses = %d, want none for a node with no deadline", len(f.repo.pendingMailWaits))
	}
	var step *automationdom.RunStep
	for _, s := range f.repo.runSteps {
		if s.NodeID == f.pause.ID {
			step = s
		}
	}
	if step == nil || step.Status != automationdom.RunStepFailed {
		t.Fatalf("the pause recorded %+v, want a failed step naming the missing deadline", step)
	}
}

// TestWalkWaitMailReply_WaitsOnTheRequestTheNodeNames: the template is what lets one graph
// answer a different request than the one that started it — a letter that arrived on a second
// mailbox while the walk is busy with the first.
func TestWalkWaitMailReply_WaitsOnTheRequestTheNodeNames(t *testing.T) {
	f := newMailPauseFixture(t)
	other := uuid.New()
	f.pause.Config = mustMarshalNode(t, &automationdom.ActionConfig{Mail: &automationdom.MailAction{
		WaitMinutes: intPtr(10),
		ThreadID:    strPtr(other.String()),
	}})

	f.w.walk(context.Background(), f.pause.ID)

	if len(f.repo.pendingMailWaits) != 1 {
		t.Fatalf("outstanding pauses = %d, want 1", len(f.repo.pendingMailWaits))
	}
	for _, w := range f.repo.pendingMailWaits {
		if w.ThreadID != other {
			t.Fatalf("paused on %s, want the request the node names (%s)", w.ThreadID, other)
		}
	}
}

// TestHandleMailActivity_AnswersThePause is the resume-by-reply path end to end: an arriving
// letter is first of all the answer somebody is waiting for, and only then a trigger.
func TestHandleMailActivity_AnswersThePause(t *testing.T) {
	f := newMailPauseFixture(t)
	f.seedPaused(time.Now().UTC().Add(time.Hour))

	f.c.handleMailActivity(f.replyEntry(nil))

	if !f.visited(f.replied) {
		t.Error("the answered request did not take the node's \"replied\" branch")
	}
	if f.visited(f.timedOut) {
		t.Error("an answer is not a timeout; the deadline branch ran anyway")
	}
	if len(f.repo.pendingMailWaits) != 0 {
		t.Fatalf("outstanding pauses = %d, want the reply to have taken it", len(f.repo.pendingMailWaits))
	}
}

// TestHandleMailActivity_AnswersWithoutATriggerNode is why the resume happens before any
// trigger lookup: an automation whose only mail block is the pause has no mail_new_message node
// to find, and would otherwise sit paused until its deadline.
func TestHandleMailActivity_AnswersWithoutATriggerNode(t *testing.T) {
	f := newMailPauseFixture(t)
	f.seedPaused(time.Now().UTC().Add(time.Hour))
	// An event type nothing subscribes to as a trigger still has to wake the pause.
	msg := f.replyEntry(nil)
	msg.Values["event_type"] = "mail_message_arrived_after_a_pause"

	f.c.handleMailActivity(msg)

	if !f.visited(f.replied) {
		t.Fatal("a letter that arrived in a waited-on request did not resume the walk")
	}
	if len(f.repo.runs) != 1 {
		t.Fatalf("runs = %d, want no new run started for an event type no node answers to", len(f.repo.runs))
	}
}

// TestHandleMailActivity_LeavesThePauseToAReplyFromNowhere: the three things that look like an
// answer and are not one. Each would continue a graph on evidence that nobody replied.
func TestHandleMailActivity_LeavesThePauseToAReplyFromNowhere(t *testing.T) {
	cases := []struct {
		name  string
		extra map[string]string
	}{
		// An out-of-office notice is a letter, and answering it is how two vacation
		// responders start writing to each other.
		{"an automatic reply", map[string]string{"auto_sender": "true"}},
		// Our own send announcing itself: a graph must not be woken by its own reminder.
		{"a letter we sent", map[string]string{"direction": string(maildom.DirectionOut)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newMailPauseFixture(t)
			f.seedPaused(time.Now().UTC().Add(time.Hour))

			f.c.handleMailActivity(mailEntry(f.projectID, f.threadID, f.mailboxID, uuid.New(), tc.extra))

			if f.visited(f.replied) {
				t.Error("the walk was resumed by a letter that is not an answer")
			}
			if len(f.repo.pendingMailWaits) != 1 {
				t.Fatalf("outstanding pauses = %d, want the pause left in place for a real answer", len(f.repo.pendingMailWaits))
			}
		})
	}
}

// TestHandleMailActivity_DoesNotAnswerAnotherProjectsPause: a request in one project must not be
// the event that advances another project's automation, which is what a node configured with
// someone else's thread id would otherwise allow.
func TestHandleMailActivity_DoesNotAnswerAnotherProjectsPause(t *testing.T) {
	f := newMailPauseFixture(t)
	f.seedPaused(time.Now().UTC().Add(time.Hour))

	f.c.handleMailActivity(mailEntry(uuid.New(), f.threadID, f.mailboxID, uuid.New(), nil))

	if f.visited(f.replied) {
		t.Error("a letter in another project resumed this project's run")
	}
	if len(f.repo.pendingMailWaits) != 1 {
		t.Fatalf("outstanding pauses = %d, want the pause untouched", len(f.repo.pendingMailWaits))
	}
}

// TestResumeMailWait_TimeoutTakesTheOtherBranch is the second ending, driven by the wait
// scheduler's scan.
func TestResumeMailWait_TimeoutTakesTheOtherBranch(t *testing.T) {
	f := newMailPauseFixture(t)
	wait := f.seedPaused(time.Now().UTC().Add(-time.Minute))

	if err := f.c.resumeMailWait(context.Background(), wait, automationdom.MailWaitHandleTimeout); err != nil {
		t.Fatalf("resume by timeout: %v", err)
	}
	if !f.visited(f.timedOut) {
		t.Error("the deadline did not take the node's \"timeout\" branch")
	}
	if f.visited(f.replied) {
		t.Error("nobody answered, and the answer branch ran anyway")
	}
	if run := f.repo.runs[f.runID]; run.FinishedAt == nil {
		t.Error("a run whose last pause ended was left open")
	}
}

// TestResumeMailWait_AnUnlabeledEdgeIsTakenByEitherEnding: a graph that drew out of the pause
// without naming the outcome meant "continue when the request moves", and both endings are the
// request moving. Refusing to follow it would silently strand a branch the author drew.
func TestResumeMailWait_AnUnlabeledEdgeIsTakenByEitherEnding(t *testing.T) {
	f := newMailPauseFixture(t)
	plain := branchNode()
	plain.AutomationID = f.repo.automation.ID
	f.repo.nodes = append(f.repo.nodes, plain)
	f.repo.edges = []*automationdom.Edge{handleEdge(f.pause, "", plain)}
	wait := f.seedPaused(time.Now().UTC().Add(-time.Minute))

	if err := f.c.resumeMailWait(context.Background(), wait, automationdom.MailWaitHandleTimeout); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if !f.visited(plain) {
		t.Error("the deadline did not follow the pause's unlabeled edge")
	}
}

// TestResumeMailWait_AnswerAndDeadlineDoNotBothRunTheWalk is the claim's whole purpose: the two
// endings execute in different processes against the same row, and a graph that took both would
// send the customer's follow-up twice.
func TestResumeMailWait_AnswerAndDeadlineDoNotBothRunTheWalk(t *testing.T) {
	f := newMailPauseFixture(t)
	wait := f.seedPaused(time.Now().UTC().Add(-time.Minute))
	ctx := context.Background()

	if err := f.c.resumeMailWait(ctx, wait, automationdom.MailWaitHandleReplied); err != nil {
		t.Fatalf("first resume: %v", err)
	}
	if err := f.c.resumeMailWait(ctx, wait, automationdom.MailWaitHandleTimeout); err != nil {
		t.Fatalf("second resume: %v", err)
	}

	if !f.visited(f.replied) {
		t.Error("the winner did not continue the walk")
	}
	if f.visited(f.timedOut) {
		t.Error("the loser took its branch anyway — the pause was not claimed")
	}
}

// TestResumeMailWait_AnAutomationOutOfServiceIsNotResumed: an automation taken out of service
// while its run waited has no owner left to observe the run finish, so the pause is released and
// the walk stops — the rule every other pause follows.
func TestResumeMailWait_AnAutomationOutOfServiceIsNotResumed(t *testing.T) {
	f := newMailPauseFixture(t)
	wait := f.seedPaused(time.Now().UTC().Add(-time.Minute))
	f.repo.automation.Status = automationdom.StatusInactive

	if err := f.c.resumeMailWait(context.Background(), wait, automationdom.MailWaitHandleReplied); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if len(f.repo.pendingMailWaits) != 0 {
		t.Fatalf("outstanding pauses = %d, want the inactive automation's pause released", len(f.repo.pendingMailWaits))
	}
	if f.visited(f.replied) {
		t.Error("a deactivated automation continued walking")
	}
}

func TestResumeMailWait_ARestoredPauseIsTriedAgain(t *testing.T) {
	f := newMailPauseFixture(t)
	wait := f.seedPaused(time.Now().UTC().Add(-time.Minute))
	// The graph cannot be reloaded: the walk stops before it goes anywhere, and the pause has to
	// survive so the next tick can try again.
	f.repo.loadGraphErr = context.DeadlineExceeded

	if err := f.c.resumeMailWait(context.Background(), wait, automationdom.MailWaitHandleTimeout); err == nil {
		t.Fatal("a resume that could not load the graph reported success")
	}
	again, err := f.repo.ListDueMailWaits(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(again) != 1 || again[0].ID != wait.ID {
		t.Fatalf("outstanding pauses after a failed resume = %+v, want the original back", again)
	}
}

// TestWaitScheduler_ResumesDueMailWaitsByTimeout is the tick's mail half: the same scheduler and
// the same leader lock, a second table.
func TestWaitScheduler_ResumesDueMailWaitsByTimeout(t *testing.T) {
	f := newMailPauseFixture(t)
	f.seedPaused(time.Now().UTC().Add(-time.Minute))

	s := NewWaitScheduler(f.client, f.c, discardLogger()).WithInterval(time.Minute)
	s.tick(context.Background())

	if !f.visited(f.timedOut) {
		t.Error("the deadline passed and no branch ran")
	}
	if len(f.repo.pendingMailWaits) != 0 {
		t.Fatalf("outstanding pauses = %d, want the due one taken", len(f.repo.pendingMailWaits))
	}
}

// TestResumeWalkFrom_RebuildsTheRequest is the reason the pause row stores the walk context: a
// graph may pause twice in a row, and the second pause has to resolve {{mail.thread_id}} from
// the request the letter-triggered walk started with.
func TestResumeWalkFrom_RebuildsTheRequest(t *testing.T) {
	f := newMailPauseFixture(t)
	second := mailWaitNode(t, intPtr(5), nil)
	second.AutomationID = f.repo.automation.ID
	// The answered branch leads straight into a second pause: a call_api marker fails its step
	// and stops there, which would hide whether the woken walk still has a request at all.
	f.repo.nodes = append(f.repo.nodes, second)
	f.repo.edges = []*automationdom.Edge{handleEdge(f.pause, automationdom.MailWaitHandleReplied, second)}
	wait := f.seedPaused(time.Now().UTC().Add(-time.Minute))

	if err := f.c.resumeMailWait(context.Background(), wait, automationdom.MailWaitHandleReplied); err != nil {
		t.Fatalf("resume: %v", err)
	}

	var paused *automationdom.PendingMailWait
	for _, w := range f.repo.pendingMailWaits {
		if w.NodeID == second.ID {
			paused = w
		}
	}
	if paused == nil {
		t.Fatalf("the resumed walk did not pause again; outstanding = %+v", f.repo.pendingMailWaits)
	}
	if paused.ThreadID != f.threadID {
		t.Fatalf("the second pause waits on %s, want the request the walk started from (%s)", paused.ThreadID, f.threadID)
	}
}

// TestMailWaitReplyBlockIsRegisteredWithoutATask: the pause belongs to a letter-triggered walk,
// which has no task, and a block the catalog omits cannot be dragged onto a canvas at all.
func TestMailWaitReplyBlockIsRegisteredWithoutATask(t *testing.T) {
	if !automationdom.ValidBuiltinActionTypes[automationdom.ActionWaitMailReply] {
		t.Fatal("mail_wait_reply is not a valid builtin action type")
	}
	if automationdom.NodeRequiresTask(automationdom.KindAction, string(automationdom.ActionWaitMailReply)) {
		t.Error("mail_wait_reply requires a task, so a letter-triggered graph could never pause on one")
	}
	found := false
	for _, block := range automationdom.BuiltinBlocks() {
		if block.Type == string(automationdom.ActionWaitMailReply) {
			found = true
			if block.Kind != automationdom.KindAction {
				t.Errorf("mail_wait_reply kind = %q, want an action", block.Kind)
			}
		}
	}
	if !found {
		t.Fatal("the block catalog has no mail_wait_reply action")
	}
}

func mustMarshalNode(t *testing.T, cfg *automationdom.ActionConfig) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal node config: %v", err)
	}
	return raw
}

func intPtr(v int) *int       { return &v }
func strPtr(v string) *string { return &v }
