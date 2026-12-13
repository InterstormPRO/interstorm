package worker

// A letter-triggered walk's tests. What they hold still is the part of the mail
// service desk that cannot be checked from the mail side: whether the engine answers
// the stream at all, whether it answers it once per letter, and what a graph may
// interpolate while it is answering.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
)

func mailTriggerNode(t *testing.T, mailboxID *uuid.UUID) *automationdom.Node {
	t.Helper()
	node := &automationdom.Node{
		ID:   uuid.New(),
		Kind: automationdom.KindTrigger,
		Type: string(automationdom.TriggerMailNewMessage),
	}
	if mailboxID != nil {
		config, err := json.Marshal(automationdom.TriggerConfig{MailboxID: mailboxID})
		if err != nil {
			t.Fatalf("marshal trigger config: %v", err)
		}
		node.Config = config
	}
	return node
}

// mailEntry is what mailsvc's publishActivity writes for one arrived letter: flat
// strings, because AppendFlat has nothing else to write.
func mailEntry(projectID, threadID, mailboxID, messageID uuid.UUID, extra map[string]string) redis.XMessage {
	values := map[string]any{
		"event_type":    string(automationdom.TriggerMailNewMessage),
		"project_id":    projectID.String(),
		"thread_id":     threadID.String(),
		"mailbox_id":    mailboxID.String(),
		"message_id":    messageID.String(),
		"direction":     string(maildom.DirectionIn),
		"sender":        "ivan@customer.example",
		"subject":       "Не приходит счёт",
		"triage_status": string(maildom.TriageNew),
		"auto_sender":   "false",
	}
	for k, v := range extra {
		values[k] = v
	}
	return redis.XMessage{ID: "1-1", Values: values}
}

// TestHandleMailActivity_StartsARunAndNarrowsByMailbox is the consumer's happy path and
// the config field's whole purpose: a team with two mailboxes on one project, one of
// which is a newsletter archive nobody answers, must be able to say which one the graph
// belongs to. The narrowing is the same shape as the sprint trigger's SprintID.
func TestHandleMailActivity_StartsARunAndNarrowsByMailbox(t *testing.T) {
	projectID, threadID := uuid.New(), uuid.New()
	inbox, other := uuid.New(), uuid.New()
	matching := mailTriggerNode(t, nil)
	narrowedTo := mailTriggerNode(t, &inbox)
	narrowedAway := mailTriggerNode(t, &other)
	repo := &fakePluginTriggerRepo{
		nodesByType: map[string][]*automationdom.Node{
			string(automationdom.TriggerMailNewMessage): {matching, narrowedTo, narrowedAway},
		},
		automation: &automationdom.Automation{ID: uuid.New(), Status: automationdom.StatusActive},
	}
	c, client := newTestConsumerWithRedis(t, repo, &fakePluginTriggerTaskReader{}, nil)
	defer func() { _ = client.Close() }()

	c.handleMailActivity(mailEntry(projectID, threadID, inbox, uuid.New(), nil))

	if len(repo.listCalls) != 1 || repo.listCalls[0] != string(automationdom.TriggerMailNewMessage) {
		t.Fatalf("expected one lookup for type mail_new_message, got %v", repo.listCalls)
	}
	if repo.createRuns != 2 {
		t.Fatalf("runs = %d, want the un-narrowed node and the node narrowed to this mailbox", repo.createRuns)
	}
}

// TestHandleMailActivity_SettlesAnEventNoTriggerAnswersTo is the stream's other half.
// The mail service records what this product sent as well as what arrived, and today no
// block reacts to a sent letter. Retrying that entry would be a permanent backlog of
// messages nothing will ever do, so it is acked and forgotten — and the lookup must not
// even happen, because a project's node list is read per message otherwise.
func TestHandleMailActivity_SettlesAnEventNoTriggerAnswersTo(t *testing.T) {
	repo := &fakePluginTriggerRepo{
		automation: &automationdom.Automation{ID: uuid.New(), Status: automationdom.StatusActive},
	}
	c, client := newTestConsumerWithRedis(t, repo, &fakePluginTriggerTaskReader{}, nil)
	defer func() { _ = client.Close() }()

	msg := mailEntry(uuid.New(), uuid.New(), uuid.New(), uuid.New(), nil)
	msg.Values["event_type"] = "mail_message_sent"
	c.handleMailActivity(msg)

	if len(repo.listCalls) != 0 {
		t.Errorf("trigger lookups = %v, want none for an event type no node can be", repo.listCalls)
	}
	if repo.createRuns != 0 {
		t.Errorf("runs = %d, want none", repo.createRuns)
	}
}

// TestHandleMailActivity_DoesNotAnswerAMachineLetter is the loop guard. An
// out-of-office notice is a real letter and the stream keeps it, but starting a graph on
// it is how two vacation responders begin writing to each other until one tenant's
// quota is gone.
func TestHandleMailActivity_DoesNotAnswerAMachineLetter(t *testing.T) {
	repo := &fakePluginTriggerRepo{
		nodesByType: map[string][]*automationdom.Node{
			string(automationdom.TriggerMailNewMessage): {mailTriggerNode(t, nil)},
		},
		automation: &automationdom.Automation{ID: uuid.New(), Status: automationdom.StatusActive},
	}
	c, client := newTestConsumerWithRedis(t, repo, &fakePluginTriggerTaskReader{}, nil)
	defer func() { _ = client.Close() }()

	c.handleMailActivity(mailEntry(uuid.New(), uuid.New(), uuid.New(), uuid.New(),
		map[string]string{"auto_sender": "true"}))

	if len(repo.listCalls) != 0 || repo.createRuns != 0 {
		t.Errorf("lookups = %v, runs = %d: an autoresponder started a graph", repo.listCalls, repo.createRuns)
	}
}

// TestHandleMailActivity_SettlesAMalformedEntry: an id that does not parse will never
// parse on the ninth attempt either. Same posture as handleSprintActivity's guards.
func TestHandleMailActivity_SettlesAMalformedEntry(t *testing.T) {
	repo := &fakePluginTriggerRepo{
		nodesByType: map[string][]*automationdom.Node{
			string(automationdom.TriggerMailNewMessage): {mailTriggerNode(t, nil)},
		},
		automation: &automationdom.Automation{ID: uuid.New(), Status: automationdom.StatusActive},
	}
	c, client := newTestConsumerWithRedis(t, repo, &fakePluginTriggerTaskReader{}, nil)
	defer func() { _ = client.Close() }()

	for _, field := range []string{"project_id", "thread_id"} {
		msg := mailEntry(uuid.New(), uuid.New(), uuid.New(), uuid.New(), nil)
		msg.Values[field] = "not-a-uuid"
		c.handleMailActivity(msg)
	}
	if len(repo.listCalls) != 0 || repo.createRuns != 0 {
		t.Errorf("lookups = %v, runs = %d, want an unreadable entry left alone", repo.listCalls, repo.createRuns)
	}
}

// TestHandleMailActivity_RunsOncePerLetterIsThePoint: the consumer group reads
// at-least-once, and a graph cut short before its ack is replayed from the pending list.
// For a task trigger a replay costs a duplicate no-op run. Here it costs a letter a
// customer receives twice, so the claim's business key is the letter.
func TestHandleMailActivity_RunsOncePerLetter(t *testing.T) {
	projectID, threadID, mailboxID, letterID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	repo := &fakePluginTriggerRepo{
		nodesByType: map[string][]*automationdom.Node{
			string(automationdom.TriggerMailNewMessage): {mailTriggerNode(t, nil)},
		},
		automation: &automationdom.Automation{ID: uuid.New(), Status: automationdom.StatusActive},
	}
	c, client := newTestConsumerWithRedis(t, repo, &fakePluginTriggerTaskReader{}, nil)
	defer func() { _ = client.Close() }()

	entry := mailEntry(projectID, threadID, mailboxID, letterID, nil)
	c.handleMailActivity(entry)
	c.handleMailActivity(entry)

	if repo.createRuns != 1 {
		t.Fatalf("runs = %d, want the replayed letter to answer \"already running\"", repo.createRuns)
	}
	if len(repo.claimedKeys) != 1 || !strings.HasSuffix(repo.claimedKeys[0], "|mail:"+letterID.String()) {
		// The fake prefixes the node id, which is what the unique index is keyed on
		// alongside the business key; what the engine chose as that key is the suffix.
		t.Errorf("claimed keys = %v, want the one key that names this letter", repo.claimedKeys)
	}

	// A different letter in the same request is a different run: the thread is what a
	// walk answers, but the letter is what a redelivery duplicates.
	c.handleMailActivity(mailEntry(projectID, threadID, mailboxID, uuid.New(), nil))
	if repo.createRuns != 2 {
		t.Errorf("runs = %d, want a second letter in the same request to start its own walk", repo.createRuns)
	}
}

// TestExecuteRunForMail_RunsAnEntryWithoutALetterId: a stream entry older than the
// message_id field, or written by something that had no id to carry, still describes a
// real request. Dropping it would lose the customer's letter; the worst a redelivery can
// do then is one extra walk, which is the trade the sprint trigger already makes.
func TestExecuteRunForMail_RunsAnEntryWithoutALetterId(t *testing.T) {
	repo := &fakePluginTriggerRepo{
		automation: &automationdom.Automation{ID: uuid.New(), Status: automationdom.StatusActive},
	}
	c, client := newTestConsumerWithRedis(t, repo, &fakePluginTriggerTaskReader{}, nil)
	defer func() { _ = client.Close() }()

	mail := mailActivity(uuid.New(), uuid.New(), redis.XMessage{Values: map[string]any{}})
	if err := c.executeRunForMail(context.Background(), uuid.New(), mailTriggerNode(t, nil), mail); err != nil {
		t.Fatalf("executeRunForMail: %v", err)
	}
	if len(repo.claimedKeys) != 0 || repo.createRuns != 1 {
		t.Errorf("claims = %v, runs = %d, want one ordinary run with no key", repo.claimedKeys, repo.createRuns)
	}
}

// TestExecuteRunForMail_SkipsADeactivatedAutomation is the shared posture of every
// trigger path: an entry that arrives after the graph was turned off runs nothing.
func TestExecuteRunForMail_SkipsADeactivatedAutomation(t *testing.T) {
	repo := &fakePluginTriggerRepo{
		automation: &automationdom.Automation{ID: uuid.New(), Status: automationdom.StatusInactive},
	}
	c, client := newTestConsumerWithRedis(t, repo, &fakePluginTriggerTaskReader{}, nil)
	defer func() { _ = client.Close() }()

	mail := mailActivity(uuid.New(), uuid.New(), redis.XMessage{Values: map[string]any{}})
	if err := c.executeRunForMail(context.Background(), uuid.New(), mailTriggerNode(t, nil), mail); err != nil {
		t.Fatalf("executeRunForMail: %v", err)
	}
	if repo.createRuns != 0 {
		t.Errorf("runs = %d, want nothing started by a graph that is not active", repo.createRuns)
	}
}

// TestMailActivity_ReadsTheLettersOwnFields is the placeholder half: every field the
// mail service flattened becomes a {{mail.*}} variable, and the ones that carry an id
// also become the thread the walk runs against, because mail_wait_reply and the project
// guard both read the domain values rather than strings.
func TestMailActivity_ReadsTheLettersOwnFields(t *testing.T) {
	projectID, threadID, mailboxID, letterID, taskID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	mail := mailActivity(projectID, threadID, redis.XMessage{Values: map[string]any{
		"mailbox_id":    mailboxID.String(),
		"message_id":    letterID.String(),
		"task_id":       taskID.String(),
		"subject":       "Не приходит счёт",
		"sender":        "ivan@customer.example",
		"direction":     "in",
		"triage_status": "new",
		"auto_sender":   "false",
		"sent_at":       "2026-03-04T09:30:00Z",
	}})

	if mail.thread.ID != threadID || *mail.thread.ProjectID != projectID {
		t.Errorf("thread = %+v, want the ids the caller already parsed", mail.thread)
	}
	if mail.thread.MailboxID != mailboxID || mail.thread.TaskID == nil || *mail.thread.TaskID != taskID {
		t.Errorf("thread = %+v, want the mailbox and the task it is resolved to", mail.thread)
	}
	if mail.thread.Subject != "Не приходит счёт" || mail.thread.TriageStatus != maildom.TriageNew {
		t.Errorf("thread = %+v, want the snapshot the letter arrived with", mail.thread)
	}
	want := map[string]string{
		"mail.thread_id":     threadID.String(),
		"mail.mailbox_id":    mailboxID.String(),
		"mail.message_id":    letterID.String(),
		"mail.task_id":       taskID.String(),
		"mail.subject":       "Не приходит счёт",
		"mail.sender":        "ivan@customer.example",
		"mail.direction":     "in",
		"mail.triage_status": "new",
		"mail.auto_sender":   "false",
		"mail.sent_at":       "2026-03-04T09:30:00Z",
	}
	for k, v := range want {
		if mail.vars[k] != v {
			t.Errorf("vars[%q] = %q, want %q", k, mail.vars[k], v)
		}
	}
}

// TestMailActivity_IsQuietAboutWhatItWasNotTold: a letter with no subject is still
// somebody's request. A missing field stays missing rather than becoming an empty
// placeholder, so a template's own fallback is what the customer sees.
func TestMailActivity_IsQuietAboutWhatItWasNotTold(t *testing.T) {
	mail := mailActivity(uuid.New(), uuid.New(), redis.XMessage{Values: map[string]any{}})

	for _, key := range []string{"mail.subject", "mail.message_id", "mail.task_id", "mail.mailbox_id", "mail.sent_at"} {
		if _, ok := mail.vars[key]; ok {
			t.Errorf("vars[%q] is set from an absent field", key)
		}
	}
	if mail.thread.TaskID != nil {
		t.Error("a thread with no task must not claim one")
	}
	if mail.vars["mail.thread_id"] == "" {
		t.Error("the thread id is the one variable a letter-triggered walk cannot lose")
	}
}

// TestWalkerTemplateVars_MailVarsWithoutATask pins both halves of the boundary the plan
// asked for: the letter's fields are available to every node of the walk, and the task's
// are not, because a request has no task until the graph creates one. An author writing
// {{task.title}} into a mail graph's first node gets the placeholder back as literal
// text — visible and fixable — rather than an empty sentence in a customer's inbox.
func TestWalkerTemplateVars_MailVarsWithoutATask(t *testing.T) {
	threadID, mailboxID, letterID := uuid.New(), uuid.New(), uuid.New()
	mail := mailActivity(uuid.New(), threadID, redis.XMessage{Values: map[string]any{
		"mailbox_id": mailboxID.String(),
		"message_id": letterID.String(),
		"subject":    "Не приходит счёт",
		"sender":     "ivan@customer.example",
	}})
	w := &walker{consumer: &AutomationConsumer{}, automationName: "Answer requests", mail: mail, runID: uuid.New()}
	vars := w.templateVars(context.Background())

	want := map[string]string{
		"automation.name": "Answer requests",
		"mail.thread_id":  threadID.String(),
		"mail.mailbox_id": mailboxID.String(),
		"mail.message_id": letterID.String(),
		"mail.subject":    "Не приходит счёт",
		"mail.sender":     "ivan@customer.example",
	}
	for k, v := range want {
		if vars[k] != v {
			t.Errorf("vars[%q] = %q, want %q", k, vars[k], v)
		}
	}
	for _, absent := range []string{"task.id", "task.title", "sprint.id", "mail.task_id", "mail.triage_status"} {
		if _, ok := vars[absent]; ok {
			t.Errorf("vars[%q] = %q, want nothing for a walk that has no such thing", absent, vars[absent])
		}
	}
}

// TestWalkContext_CarriesTheRequestAcrossAPause is why the letter's variables are
// persisted instead of re-read: a graph that pauses on mail_wait_reply resumes days
// later, possibly in another process, and the reply it sends has to quote the request it
// was waiting on — not whatever the first letter's row looks like by then.
func TestWalkContext_CarriesTheRequestAcrossAPause(t *testing.T) {
	threadID := uuid.New()
	mail := mailActivity(uuid.New(), threadID, redis.XMessage{Values: map[string]any{
		"subject": "Не приходит счёт",
	}})
	w := &walker{consumer: &AutomationConsumer{}, mail: mail}
	ctx := w.walkContext()

	if ctx.MailThreadID == nil || *ctx.MailThreadID != threadID {
		t.Fatalf("MailThreadID = %v, want the request the walk answers", ctx.MailThreadID)
	}
	if ctx.MailVars["mail.subject"] != "Не приходит счёт" {
		t.Errorf("MailVars = %v, want the letter's own placeholders", ctx.MailVars)
	}
	if ctx.TaskID != nil {
		t.Error("a letter-triggered walk has no task to carry until the graph makes one")
	}
}

// TestMailTriggerTypeIsRegisteredWithTheBlockCatalog: a trigger the domain knows but the
// catalog does not list is a node nobody can drag onto a canvas, and the API's own
// validation would refuse to save it.
func TestMailTriggerTypeIsRegisteredWithTheBlockCatalog(t *testing.T) {
	if !automationdom.ValidBuiltinTriggerTypes[automationdom.TriggerMailNewMessage] {
		t.Fatal("mail_new_message is not a valid builtin trigger type")
	}
	found := false
	for _, block := range automationdom.BuiltinBlocks() {
		if block.Type == string(automationdom.TriggerMailNewMessage) {
			found = true
			if block.Kind != automationdom.KindTrigger {
				t.Errorf("mail_new_message kind = %q, want a trigger", block.Kind)
			}
		}
	}
	if !found {
		t.Fatal("the block catalog has no mail_new_message trigger")
	}
	if automationdom.NodeRequiresTask(automationdom.KindTrigger, string(automationdom.TriggerMailNewMessage)) {
		t.Errorf("mail_new_message requires a task, so a letter could never start it")
	}
}

// TestStreamMailActivitiesIsReadByTheConsumer: the engine only ever sees a stream it
// joined, and joining it is three separate places in this file. A missing one is silent —
// the group exists, the entries pile up, nothing runs.
func TestStreamMailActivitiesIsReadByTheConsumer(t *testing.T) {
	if events.StreamMailActivities != "interstorm.mail_activities" {
		t.Fatalf("stream = %q, the mail service and the engine must name the same key", events.StreamMailActivities)
	}
	source := automationStreams
	seen := false
	for _, stream := range source {
		if stream == events.StreamMailActivities {
			seen = true
		}
	}
	if !seen {
		t.Fatalf("the automation consumer joins %v, which is missing the mail stream", source)
	}
}
