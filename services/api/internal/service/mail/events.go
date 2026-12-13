package mailsvc

import (
	"context"
	"strconv"
	"time"

	"github.com/google/uuid"

	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
)

// Publishing -------------------------------------------------------------------

// eventPublisher is the slice of the messaging layer a mail event needs, which is
// what lets the service be built without a Valkey client in a test.
// *messaging.Publisher is the production answer, and a nil one is a no-op rather
// than a failure: mail still arrives on a deployment nobody can be told about.
//
// AppendFlat exists because an announcement the automation engine must not lose
// cannot ride a fire-and-forget pub/sub channel — see StreamMailActivities.
type eventPublisher interface {
	Publish(ctx context.Context, channel string, payload any) error
	AppendFlat(ctx context.Context, stream string, fields map[string]any) error
}

// WithPublisher installs the realtime publisher. Without it the service behaves
// exactly as it did before events existed — every write still lands, only nobody
// is told — which is why it is an option rather than a required argument.
func (s *Service) WithPublisher(publisher eventPublisher) *Service {
	if publisher != nil {
		s.publisher = publisher
	}
	return s
}

// The entity types mail events carry. They are casts rather than members of the
// events.EntityType set on purpose: that set is the project activity feed's filter
// dimension, and adding a value to it means adding the feed a renderer and a case.
// Mail publishes to the realtime channel and its project change log only, so these
// names exist to be read back from a log row, not to be filtered on.
var (
	entityMailbox = events.EntityType("mailbox")
	entityThread  = events.EntityType("mail_thread")
)

// maxPassThreadEvents bounds how many letters of one sync pass are announced one by
// one. A first walk of an old mailbox stores thousands of letters, and each of them
// would otherwise be a change-log row and a refetch for a screen nobody has open;
// the mailbox event the pass ends with already says "this mailbox has new mail".
// The same budget bounds a task derivation's announcements, which is the other
// place this package can be handed an unbounded set of rows.
const maxPassThreadEvents = 10

// The event types StreamMailActivities carries. They are plain strings rather
// than imported automation constants, the way sprintsvc keeps its sprint
// activities: a mail service has no reason to know the graph engine exists. A
// mail_activities_test.go guard asserts the first one still equals the trigger
// node's type, because the only cost of drift is a silently dead automation.
const (
	// activityMailNewMessage announces a letter that arrived from outside: the one
	// event type a trigger answers to today.
	activityMailNewMessage = "mail_new_message"
	// activityMailMessageSent announces a letter this product sent. Nothing
	// subscribes to it yet — a sent letter is the answer a wait is built to catch,
	// not a request to answer — but it is written from the start so a graph that
	// wants to react to its own outgoing mail has a durable record to react to.
	activityMailMessageSent = "mail_message_sent"
)

// maxPassActivityLetters bounds how many letters of one sync pass are announced to
// the automation engine. It is deliberately far above maxPassThreadEvents: the UI
// budget protects a screen from refetching thousands of rows, while this one
// protects a project from a first walk of an old mailbox starting thousands of
// runs. Steady-state passes carry a handful of letters, so the ceiling only binds
// during that first walk — and the letters past it are still stored, still listed,
// and still answered by hand; the next pass resumes past them rather than replaying
// them.
const maxPassActivityLetters = 500

// publish writes one event, or nothing at all for a row no project room can show.
//
// The project is the whole of the routing: realtime delivers to a project's room,
// so a workspace-wide mailbox's rows — the shape slice 2 introduces and the schema
// already allows — have no audience to be announced to. Their screens still refetch
// on load. Origin and actor are deliberately left unset: publishRealtime fills both
// from the request context, so a person's click is attributed to them and the
// worker's pass, which has no caller, stays system-attributed.
func (s *Service) publish(ctx context.Context, topic string, projectID *uuid.UUID, entityType events.EntityType, entityID *uuid.UUID, payload map[string]any) {
	if s.publisher == nil || projectID == nil || *projectID == uuid.Nil {
		return
	}
	events.PublishRealtime(ctx, s.publisher, events.Event{
		Topic:      topic,
		ProjectID:  *projectID,
		EntityType: entityType,
		EntityID:   entityID,
		Payload:    payload,
	})
}

// emitMailbox announces one connector's state: its status, why it is in it, and
// whatever the caller adds. No address is carried — a mailbox's address is shown by
// the settings block's own read, and everyone holding mail:read gets this event.
func (s *Service) emitMailbox(ctx context.Context, mailbox *maildom.Mailbox, reason string, extra map[string]any) {
	if mailbox == nil {
		return
	}
	id := mailbox.ID
	payload := map[string]any{
		"mailbox_id": id,
		"status":     mailbox.Status,
		"reason":     reason,
	}
	if mailbox.LastError != "" {
		payload["last_error"] = mailbox.LastError
	}
	for key, value := range extra {
		payload[key] = value
	}
	s.publish(ctx, events.TopicMailboxUpdated, mailbox.ProjectID, entityMailbox, &id, payload)
}

// emitThread announces a request whose row moved: the triage a person changed, the
// task a link appeared on, a derivation's verdict. It carries the ids a client needs
// to refetch, and the status it now holds so a screen may patch rather than reload.
func (s *Service) emitThread(ctx context.Context, topic string, thread *maildom.Thread) {
	if thread == nil {
		return
	}
	id := thread.ID
	payload := map[string]any{
		"mailbox_id":    thread.MailboxID,
		"thread_id":     id,
		"triage_status": thread.TriageStatus,
	}
	if thread.TaskID != nil && *thread.TaskID != uuid.Nil {
		payload["task_id"] = *thread.TaskID
	}
	s.publish(ctx, topic, thread.ProjectID, entityThread, &id, payload)
}

// emitMessage announces one letter stored in a request the client may already be
// showing. The thread's counters are in the payload rather than left to the letter:
// an arrival moves the unread badge, and a screen that refetches the thread gets
// both from one read.
func (s *Service) emitMessage(ctx context.Context, thread *maildom.Thread, message *maildom.Message) {
	if thread == nil || message == nil {
		return
	}
	id := thread.ID
	payload := map[string]any{
		"mailbox_id":    thread.MailboxID,
		"thread_id":     id,
		"message_id":    message.ID,
		"direction":     message.Direction,
		"auto_sender":   message.IsAutoSender,
		"triage_status": thread.TriageStatus,
	}
	if thread.TaskID != nil && *thread.TaskID != uuid.Nil {
		payload["task_id"] = *thread.TaskID
	}
	s.publish(ctx, events.TopicMailMessageCreated, thread.ProjectID, entityThread, &id, payload)
}

// publishActivity writes one letter to the durable stream the automation engine
// reads. It is separate from publish because it keeps a different promise: the
// realtime event is a refetch hint that may be dropped, budgeted or left unrouted,
// while this is the record that a request arrived — a graph that never heard about a
// letter cannot answer it, and a channel message lost across an API restart is lost
// with the request inside it.
//
// A thread with no project is skipped rather than fanned out to every project: an
// automation lives in one project, so a workspace-wide mailbox has nowhere to run.
// The boundary is stated here as well as documented because a silently missing
// trigger costs more than a missing badge does.
func (s *Service) publishActivity(ctx context.Context, eventType string, thread *maildom.Thread, message *maildom.Message) {
	if s.publisher == nil || thread == nil || message == nil {
		return
	}
	project := thread.ProjectIDOrDefault()
	if project == uuid.Nil {
		return
	}
	fields := map[string]any{
		"event_type":    eventType,
		"project_id":    project.String(),
		"mailbox_id":    thread.MailboxID.String(),
		"thread_id":     thread.ID.String(),
		"message_id":    message.ID.String(),
		"direction":     string(message.Direction),
		"sender":        message.FromAddr,
		"subject":       message.Subject,
		"triage_status": string(thread.TriageStatus),
		// Flattened rather than stored as a bool the consumer has to guess at:
		// AppendFlat writes what it is given, and an "auto_sender" that is sometimes
		// a bool and sometimes a string is how a trigger starts answering machines.
		"auto_sender": strconv.FormatBool(message.IsAutoSender),
	}
	if thread.TaskID != nil && *thread.TaskID != uuid.Nil {
		fields["task_id"] = thread.TaskID.String()
	}
	if !message.SentAt.IsZero() {
		fields["sent_at"] = message.SentAt.UTC().Format(time.RFC3339)
	}
	if err := s.publisher.AppendFlat(ctx, events.StreamMailActivities, fields); err != nil {
		// The letter is stored and the cursor has already moved past it, so a stream
		// that is down must not fail the pass: one missing announcement is cheaper than
		// a mailbox that stops reading mail because Valkey blinked.
		s.log.Debug("mail: announce a letter to the automation engine",
			"mailbox_id", thread.MailboxID, "thread_id", thread.ID, "err", err)
	}
}

// emitThreadByID announces a thread the caller only has an id for — the ids a task
// derivation returns. The read is one query per announced row and it happens after
// the write, so what goes out is the state the database reached rather than the
// state the caller guessed. A row that cannot be read is skipped: the derivation is
// already committed, and failing a task's status change because a sentence could not
// be sent would be the tail wagging the dog.
func (s *Service) emitThreadByID(ctx context.Context, threadID uuid.UUID) {
	if threadID == uuid.Nil {
		return
	}
	thread, err := s.repo.GetThread(ctx, threadID)
	if err != nil {
		s.log.Debug("mail: announce a changed request", "thread_id", threadID, "err", err)
		return
	}
	s.emitThread(ctx, events.TopicMailThreadUpdated, thread)
}
