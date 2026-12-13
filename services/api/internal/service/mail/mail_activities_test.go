package mailsvc

// These tests are about one promise: a letter that was stored was also announced to
// the automation engine, whatever the screen did with it. The realtime half of a
// mail event is a refetch hint that is deliberately budgeted and deliberately silent
// for a mailbox no project room shows, so none of the existing event assertions
// would notice a stream write that stopped happening — and a request the engine was
// never told about is a request nothing will ever answer.

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
	mbx "github.com/InterstormPRO/interstorm/services/api/internal/platform/mailbox"
)

// fakePublisher is both halves of the announcement layer at once: the pub/sub
// messages a screen reacts to and the stream entries the engine reads. Counting them
// separately is the whole point — the two budgets differ, and a test that collapsed
// them could not tell a folded announcement from a missing one.
type fakePublisher struct {
	published  []publishedEvent
	activities []appendedEntry
	appendErr  error
}

type publishedEvent struct {
	channel string
	payload any
}

type appendedEntry struct {
	stream string
	fields map[string]any
}

func (p *fakePublisher) Publish(_ context.Context, channel string, payload any) error {
	p.published = append(p.published, publishedEvent{channel: channel, payload: payload})
	return nil
}

func (p *fakePublisher) AppendFlat(_ context.Context, stream string, fields map[string]any) error {
	if p.appendErr != nil {
		return p.appendErr
	}
	p.activities = append(p.activities, appendedEntry{stream: stream, fields: fields})
	return nil
}

// newAnnouncingService is newTestService with the publisher installed.
func newAnnouncingService(repo *fakeRepo, transport mbx.Transport, pub *fakePublisher) *Service {
	return newTestService(repo, transport).WithPublisher(pub)
}

// TestActivityEventTypesMatchTheTriggerNodes is the drift guard publishActivity's
// comment promises. The mail service writes plain strings and the engine matches them
// against a node's type, so nothing fails when the two stop agreeing — the automation
// simply never runs, in a project that looks configured. Asserting the equality here
// is the only place the contract can be checked, because neither package imports the
// other.
func TestActivityEventTypesMatchTheTriggerNodes(t *testing.T) {
	if activityMailNewMessage != string(automationdom.TriggerMailNewMessage) {
		t.Errorf("activityMailNewMessage = %q, the trigger node is %q",
			activityMailNewMessage, automationdom.TriggerMailNewMessage)
	}
	if !automationdom.ValidBuiltinTriggerTypes[automationdom.TriggerType(activityMailNewMessage)] {
		t.Errorf("%q is not a registered trigger type, so no node can ever answer it", activityMailNewMessage)
	}
	// The sent half is recorded on purpose and unsubscribed on purpose: it must not
	// silently become a trigger a project can configure without a block existing.
	if automationdom.ValidBuiltinTriggerTypes[automationdom.TriggerType(activityMailMessageSent)] {
		t.Errorf("%q has no trigger node type behind it, so nothing should subscribe to it", activityMailMessageSent)
	}
}

// TestStoreLetterAnnouncesTheLetterItStored pins the entry's fields. Every one of them
// exists so the consumer never re-reads the row: the engine walks a graph against what
// the letter was when it arrived, and a field missing here is a placeholder a customer
// sees rendered as empty text.
func TestStoreLetterAnnouncesTheLetterItStored(t *testing.T) {
	repo := newFakeRepo()
	pub := &fakePublisher{}
	task := uuid.New()
	thread := repo.addThread(&maildom.Thread{
		MailboxID: repo.mailbox.ID, ProjectID: repo.mailbox.ProjectID,
		TriageStatus: maildom.TriageInProgress, TaskID: &task,
	})
	repo.byRefs = thread
	sentAt := time.Date(2026, 3, 4, 9, 30, 0, 0, time.UTC)

	_, err := newAnnouncingService(repo, nil, pub).storeLetter(context.Background(), repo.mailbox,
		mbx.Message{
			UID: 7, Subject: "Не приходит счёт", MessageID: "own@x.example",
			InReplyTo: "<p@x.example>", FromAddress: "ivan@customer.example",
			SentAt: sentAt,
		}, &maildom.SyncResult{MailboxID: repo.mailbox.ID})
	if err != nil {
		t.Fatalf("storeLetter: %v", err)
	}
	if len(pub.activities) != 1 {
		t.Fatalf("stream entries = %d, want exactly one per stored letter: %+v", len(pub.activities), pub.activities)
	}
	entry := pub.activities[0]
	if entry.stream != events.StreamMailActivities {
		t.Errorf("stream = %q, want %q", entry.stream, events.StreamMailActivities)
	}
	want := map[string]string{
		"event_type":    activityMailNewMessage,
		"project_id":    repo.mailbox.ProjectID.String(),
		"mailbox_id":    repo.mailbox.ID.String(),
		"thread_id":     thread.ID.String(),
		"direction":     string(maildom.DirectionIn),
		"sender":        "ivan@customer.example",
		"subject":       "Не приходит счёт",
		"triage_status": string(maildom.TriageInProgress),
		"task_id":       task.String(),
		"auto_sender":   "false",
		"sent_at":       "2026-03-04T09:30:00Z",
	}
	for field, expected := range want {
		got, _ := entry.fields[field].(string)
		if got != expected {
			t.Errorf("field %s = %q, want %q", field, got, expected)
		}
	}
	// The letter id is the run's dedup key on the engine's side, so it has to be the
	// stored row's id rather than something the pass happened to have at hand.
	if got, _ := entry.fields["message_id"].(string); got == "" || got == thread.ID.String() {
		t.Errorf("message_id = %q, want the stored letter's own id", got)
	}
}

// TestStoreLetterAnnouncesPastTheScreensBudget is the reason publishActivity is called
// before the realtime block rather than inside it: ten letters is the most a screen is
// asked to refetch, and it is not the most a support team may be waiting on.
func TestStoreLetterAnnouncesPastTheScreensBudget(t *testing.T) {
	repo := newFakeRepo()
	pub := &fakePublisher{}
	tr := &fakeTransport{}
	const letters = maxPassThreadEvents + 2
	if letters > maxPassActivityLetters {
		t.Fatalf("the test's letter count would exceed the engine's own budget")
	}
	page := mbx.Page{UIDValidity: 1, Cursor: letters}
	for i := 0; i < letters; i++ {
		page.Messages = append(page.Messages, mbx.Message{
			UID: uint32(i + 1), Subject: "s", SentAt: time.Now(),
			MessageID: "m@x.example",
		})
	}
	result := &maildom.SyncResult{MailboxID: repo.mailbox.ID}
	if err := newAnnouncingService(repo, tr, pub).storePage(context.Background(), repo.mailbox, tr, mbx.InboxFolder, page, result); err != nil {
		t.Fatalf("storePage: %v", err)
	}
	if len(pub.activities) != letters {
		t.Errorf("announced letters = %d, stored = %d: the engine was told about some of them",
			len(pub.activities), result.Letters)
	}
	if len(pub.published) >= 2*letters {
		t.Errorf("realtime messages = %d, want the pass's screen budget to have folded the rest", len(pub.published))
	}
}

// TestALetterBeyondTheEnginesBudgetIsStoredQuietly states the ceiling's other edge: a
// first walk of an old mailbox stores everything and starts runs up to the cap, and the
// letters past it are a human's to notice. Silent, not lost — the rows are there.
func TestALetterBeyondTheEnginesBudgetIsStoredQuietly(t *testing.T) {
	repo := newFakeRepo()
	pub := &fakePublisher{}
	tr := &fakeTransport{}
	const letters = maxPassActivityLetters + 3
	page := mbx.Page{UIDValidity: 1, Cursor: letters}
	for i := 0; i < letters; i++ {
		page.Messages = append(page.Messages, mbx.Message{
			UID: uint32(i + 1), Subject: "s", SentAt: time.Now(),
			MessageID: "m@x.example",
		})
	}
	result := &maildom.SyncResult{MailboxID: repo.mailbox.ID}
	if err := newAnnouncingService(repo, tr, pub).storePage(context.Background(), repo.mailbox, tr, mbx.InboxFolder, page, result); err != nil {
		t.Fatalf("storePage: %v", err)
	}
	if result.Letters != letters {
		t.Fatalf("stored letters = %d, want every letter regardless of who was told", result.Letters)
	}
	if len(pub.activities) != maxPassActivityLetters {
		t.Errorf("announced letters = %d, want the ceiling %d", len(pub.activities), maxPassActivityLetters)
	}
}

// TestAMailboxWithoutAProjectSaysNothingToTheEngine is the boundary the architecture
// doc states: an automation belongs to one project, so a workspace-wide mailbox's
// letters have no graph to start. Fanning them out to every project would be the bug —
// a letter addressed to the whole workspace would run each project's mail automation.
func TestAMailboxWithoutAProjectSaysNothingToTheEngine(t *testing.T) {
	repo := newFakeRepo()
	repo.mailbox.ProjectID = nil
	pub := &fakePublisher{}
	thread := repo.addThread(&maildom.Thread{MailboxID: repo.mailbox.ID, TriageStatus: maildom.TriageNew})
	repo.byRefs = thread

	if _, err := newAnnouncingService(repo, nil, pub).storeLetter(context.Background(), repo.mailbox,
		mbx.Message{UID: 3, Subject: "s", MessageID: "own@x.example", InReplyTo: "<p@x.example>", SentAt: time.Now()},
		&maildom.SyncResult{MailboxID: repo.mailbox.ID}); err != nil {
		t.Fatalf("storeLetter: %v", err)
	}
	if len(pub.activities) != 0 {
		t.Errorf("stream entries = %d, want none for a letter no project owns: %+v", len(pub.activities), pub.activities)
	}
	if len(pub.published) != 0 {
		t.Errorf("realtime messages = %d, want the same silence the realtime half already keeps", len(pub.published))
	}
	if len(repo.arrivals) != 1 {
		t.Errorf("arrivals = %d, want the letter stored and counted all the same", len(repo.arrivals))
	}
}

// TestADuplicateLetterIsAnnouncedOnce: a provider that copied one letter into two
// folders arrives twice. Announcing both would start a run per copy, and a customer who
// sent one request would be answered twice — the one failure mode the pass's own
// idempotency was built to prevent.
func TestADuplicateLetterIsAnnouncedOnce(t *testing.T) {
	repo := newFakeRepo()
	pub := &fakePublisher{}
	thread := repo.addThread(&maildom.Thread{
		MailboxID: repo.mailbox.ID, ProjectID: repo.mailbox.ProjectID, TriageStatus: maildom.TriageNew,
	})
	repo.byRefs = thread
	repo.duplicate = &maildom.Message{ID: uuid.New(), ThreadID: thread.ID, UID: 11}

	if _, err := newAnnouncingService(repo, nil, pub).storeLetter(context.Background(), repo.mailbox,
		mbx.Message{UID: 12, Subject: "s", MessageID: "a@x.example", InReplyTo: "<p@x.example>", SentAt: time.Now()},
		&maildom.SyncResult{MailboxID: repo.mailbox.ID}); err != nil {
		t.Fatalf("storeLetter: %v", err)
	}
	if len(pub.activities) != 0 {
		t.Errorf("stream entries = %d, want a copy to start nothing: %+v", len(pub.activities), pub.activities)
	}
}

// TestAResyncedLetterIsNotAnnouncedAgain is the second of the two not-new paths: the
// repository says the row already existed, so the counters and the announcement belong
// to the pass that first stored it.
func TestAResyncedLetterIsNotAnnouncedAgain(t *testing.T) {
	repo := newFakeRepo()
	pub := &fakePublisher{}
	thread := repo.addThread(&maildom.Thread{
		MailboxID: repo.mailbox.ID, ProjectID: repo.mailbox.ProjectID, TriageStatus: maildom.TriageNew,
	})
	repo.byRefs = thread
	repo.letterErr = nil
	// UpsertMessage answers isNew=false whenever no duplicate was configured and the
	// fake is told to; the row it hands back is the one already on file.
	repo.known = &maildom.Message{ID: uuid.New(), ThreadID: thread.ID, UID: 4}

	if _, err := newAnnouncingService(repo, nil, pub).storeLetter(context.Background(), repo.mailbox,
		mbx.Message{UID: 4, Subject: "s", MessageID: "a@x.example", InReplyTo: "<p@x.example>", SentAt: time.Now()},
		&maildom.SyncResult{MailboxID: repo.mailbox.ID}); err != nil {
		t.Fatalf("storeLetter: %v", err)
	}
	if len(pub.activities) != 0 {
		t.Errorf("stream entries = %d, want none for a letter this mailbox already holds: %+v", len(pub.activities), pub.activities)
	}
}

// TestAStreamThatIsDownDoesNotFailThePass is the posture around one missing
// announcement: Valkey being unreachable cannot be allowed to stop mail arriving,
// because the letters are already committed and the cursor has already moved.
func TestAStreamThatIsDownDoesNotFailThePass(t *testing.T) {
	repo := newFakeRepo()
	pub := &fakePublisher{appendErr: context.DeadlineExceeded}
	thread := repo.addThread(&maildom.Thread{
		MailboxID: repo.mailbox.ID, ProjectID: repo.mailbox.ProjectID, TriageStatus: maildom.TriageNew,
	})
	repo.byRefs = thread

	result := &maildom.SyncResult{MailboxID: repo.mailbox.ID}
	if _, err := newAnnouncingService(repo, nil, pub).storeLetter(context.Background(), repo.mailbox,
		mbx.Message{UID: 5, Subject: "s", MessageID: "a@x.example", InReplyTo: "<p@x.example>", SentAt: time.Now()},
		result); err != nil {
		t.Fatalf("a dead stream failed the pass: %v", err)
	}
	if result.Letters != 1 || len(repo.arrivals) != 1 {
		t.Errorf("result = %d letters, arrivals = %d, want the letter stored anyway", result.Letters, len(repo.arrivals))
	}
}

// TestAnAutoReplyIsRecordedAsAuto is the flag the engine answers for: an out-of-office
// notice is a letter, and the stream is the truth about what arrived, so the filtering
// belongs to the trigger matcher rather than to the writer. Getting this wrong in the
// other direction — leaving the field out — is a vacation autoresponder starting a run
// that replies to itself.
func TestAnAutoReplyIsRecordedAsAuto(t *testing.T) {
	repo := newFakeRepo()
	pub := &fakePublisher{}
	thread := repo.addThread(&maildom.Thread{
		MailboxID: repo.mailbox.ID, ProjectID: repo.mailbox.ProjectID, TriageStatus: maildom.TriageNew,
	})
	repo.byRefs = thread

	if _, err := newAnnouncingService(repo, nil, pub).storeLetter(context.Background(), repo.mailbox,
		mbx.Message{UID: 6, Subject: "Out of office", MessageID: "o@x.example",
			InReplyTo: "<p@x.example>", SentAt: time.Now(), AutoSender: true},
		&maildom.SyncResult{MailboxID: repo.mailbox.ID}); err != nil {
		t.Fatalf("storeLetter: %v", err)
	}
	if len(pub.activities) != 1 {
		t.Fatalf("stream entries = %d, want the machine's letter recorded too", len(pub.activities))
	}
	if got, _ := pub.activities[0].fields["auto_sender"].(string); got != "true" {
		t.Errorf("auto_sender = %q, want the flattened \"true\" the consumer compares against", got)
	}
}
