package mailsvc

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
	mbx "github.com/InterstormPRO/interstorm/services/api/internal/platform/mailbox"
)

// Thread matching -------------------------------------------------------------

// refKeys is what the strong matcher is handed: the letter's In-Reply-To and every
// one of its References, deduplicated and in the order the headers carried them.
//
// Both are passed rather than References alone because a reply written by a client's
// webmail often carries In-Reply-To and no References at all, and a forwarded chain
// carries References whose last element is the letter being answered. The repository
// matches "holds any of these", so the order only matters for keeping the list short.
func refKeys(inReplyTo string, refs []string) []string {
	out := make([]string, 0, len(refs)+1)
	seen := make(map[string]struct{}, len(refs)+1)
	for _, ref := range append([]string{inReplyTo}, refs...) {
		// The identifiers arrive bare from the parser, but a hand-entered one and an
		// older letter's header both wear angle brackets.
		trimmed := strings.Trim(strings.TrimSpace(ref), "<>")
		if trimmed == "" {
			continue
		}
		if _, duplicate := seen[trimmed]; duplicate {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

// ancestors is the chain a letter quotes, with the letter's own identifier taken back out.
//
// The stored refs deliberately end with the letter's own Message-ID — that is what lets the strong
// matcher find the row when a reply quotes it — while the References header that goes out has to
// name only the letters above it. Writing a letter's own id there is how a client ends up with a
// conversation whose last message answers itself.
func ancestors(messageID string, refs []string) []string {
	out := make([]string, 0, len(refs))
	for _, ref := range refs {
		if ref != "" && ref != messageID {
			out = append(out, ref)
		}
	}
	return out
}

// storedSubject is the subject as it goes into a thread row: trimmed, and cut to the
// length the API also caps a typed subject at. A stored subject is what the letter
// carried, so it is not refused when it is long — it is a fact about someone else's
// mail — but one header line of a megabyte must not become a row of a megabyte.
func storedSubject(subject string) string {
	trimmed := strings.Join(strings.Fields(subject), " ")
	if utf8.RuneCountInString(trimmed) <= maildom.MaxSubjectLength {
		return trimmed
	}
	runes := []rune(trimmed)
	return string(runes[:maildom.MaxSubjectLength])
}

// withinSubjectWindow reports whether a letter may still be joined to a thread on the
// subject alone. The window is measured between the two letters' own dates rather than
// from now, because a first sync of a two-year-old mailbox walks 2024 letters in 2026:
// dated against the present, every one of them would be outside the window and every
// one would open its own thread.
func withinSubjectWindow(sentAt, lastMessageAt time.Time) bool {
	diff := sentAt.Sub(lastMessageAt)
	if diff < 0 {
		diff = -diff
	}
	return diff <= maildom.SubjectMatchWindow
}

// resolveThread finds the request a letter belongs to, or opens a new one, and reports
// whether it opened one.
//
// Two matchers run in order of how much they can be trusted. The headers are the
// answer whenever they exist: In-Reply-To and References are what every client writes
// and what the thread on screen has to agree with, or the same conversation is two
// rows in two products. Only a letter that carries none of them falls back to the
// folded subject, and that fallback is bounded by SubjectMatchWindow — "Invoice" is one
// subject shared by a hundred unrelated clients, and a wrong join hides a request inside
// someone else's conversation rather than showing an error.
func (s *Service) resolveThread(
	ctx context.Context,
	mailbox *maildom.Mailbox,
	subject, inReplyTo string,
	refs []string,
	sentAt time.Time,
	autoSender bool,
) (*maildom.Thread, bool, error) {
	if keys := refKeys(inReplyTo, refs); len(keys) > 0 {
		thread, err := s.repo.FindThreadByRefs(ctx, mailbox.ID, keys)
		if err == nil {
			return thread, false, nil
		}
		if !errors.Is(err, maildom.ErrNotFound) {
			return nil, false, err
		}
	}
	norm := mbx.NormalizeSubject(subject)
	if norm != "" {
		thread, err := s.repo.FindThreadBySubject(ctx, mailbox.ID, norm)
		if err == nil {
			if withinSubjectWindow(sentAt, thread.LastMessageAt) {
				return thread, false, nil
			}
			// Too old to join. Falling through to a new thread is what the bound buys:
			// an unrelated letter with the same subject arrives, and the screen shows it
			// as its own request instead of hiding it.
		} else if !errors.Is(err, maildom.ErrNotFound) {
			return nil, false, err
		}
	}

	at := sentAt
	if at.IsZero() {
		at = time.Now()
	}
	status := maildom.TriageNew
	if autoSender {
		// An auto-reply is stored and shown — it is often the only evidence that the
		// client's address rejects mail — but it is not a request, so it does not
		// arrive asking for an answer.
		status = maildom.TriageSkipped
	}
	created, err := s.repo.CreateThread(ctx, maildom.ThreadWrite{
		MailboxID:      mailbox.ID,
		ProjectID:      mailbox.ProjectID,
		Subject:        storedSubject(subject),
		SubjectNorm:    norm,
		FirstMessageAt: at,
		LastMessageAt:  at,
		TriageStatus:   status,
	})
	if err != nil {
		return nil, false, err
	}
	return created, true, nil
}

// Threads ---------------------------------------------------------------------

// ListThreads answers the triage screen. A page is always asked for one project, and
// the limit is clamped rather than defaulted to unbounded: a mailbox with years of
// letters must not be walkable in one request.
func (s *Service) ListThreads(ctx context.Context, filter maildom.ThreadFilter) ([]*maildom.Thread, error) {
	if filter.Limit <= 0 {
		filter.Limit = maildom.DefaultThreadPageSize
	}
	if filter.Limit > maildom.MaxThreadPageSize {
		filter.Limit = maildom.MaxThreadPageSize
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	return s.repo.ListThreads(ctx, filter)
}

// GetThread returns a thread with its letters, oldest first, and how many of them are
// still headers only. It reads what is stored: the sync pass fetched the bodies inside
// the mailbox's window, and everything older is fetched one letter at a time by the
// screen that asks for it.
func (s *Service) GetThread(ctx context.Context, id uuid.UUID) (*maildom.ThreadDetail, error) {
	thread, err := s.repo.GetThread(ctx, id)
	if err != nil {
		return nil, maildom.AsNotFound(err, maildom.ErrThreadNotFound)
	}
	messages, err := s.repo.ListMessages(ctx, id)
	if err != nil {
		return nil, err
	}
	detail := &maildom.ThreadDetail{Thread: thread, Messages: messages}
	mailbox, err := s.repo.GetMailbox(ctx, thread.MailboxID)
	if err != nil {
		// Deleting a mailbox cascades its threads away, so this is a row whose mailbox
		// vanished between the two reads. The letters are still worth showing, and the
		// screen that needs the mailbox's state reads it separately.
		if !errors.Is(err, maildom.ErrNotFound) {
			return nil, err
		}
	} else {
		detail.Mailbox = hideMailbox(mailbox)
	}
	for _, message := range messages {
		if message.BodyState == maildom.BodyHeadersOnly {
			detail.BodyPending++
		}
	}
	return detail, nil
}

// LinkTask binds the request to the task it became. The write is one-directional by
// construction: this package never touches a task row, so a link can only ever be read
// as "this request produced that task".
//
// A uuid.Nil taskID means unbind. Re-linking a thread that already has a task is
// allowed: "this request belongs to that other task" is a correction a person makes,
// not a second link.
func (s *Service) LinkTask(ctx context.Context, id, taskID uuid.UUID) (*maildom.Thread, error) {
	patch := maildom.ThreadPatch{}
	if taskID == uuid.Nil {
		unlinked := uuid.Nil
		patch.TaskID = &unlinked
	} else {
		patch.TaskID = &taskID
	}
	thread, err := s.repo.UpdateThread(ctx, id, patch)
	if err != nil {
		return nil, maildom.AsNotFound(err, maildom.ErrThreadNotFound)
	}
	// The link is what a task card and a triage row both display, and the person who set
	// it is rarely the only one looking.
	s.emitThread(ctx, events.TopicMailThreadUpdated, thread)
	return thread, nil
}

// UnlinkTask drops the link, leaving the thread's triage as it was: an unlinked request
// is still a request.
func (s *Service) UnlinkTask(ctx context.Context, id uuid.UUID) (*maildom.Thread, error) {
	return s.LinkTask(ctx, id, uuid.Nil)
}

// MarkThreadSeen clears the thread's unread badge. The letters of a thread a person has
// opened are read; that is the whole of the rule.
//
// No event: this is the one mail write that happens on every look, and announcing it
// would put a change-log row behind each opened request and a refetch in front of every
// other screen — for a number whose only audience is already showing it. A colleague's
// badge stays a beat stale, which is what the thread list's own refetch corrects.
func (s *Service) MarkThreadSeen(ctx context.Context, id uuid.UUID) error {
	return maildom.AsNotFound(s.repo.MarkThreadSeen(ctx, id), maildom.ErrThreadNotFound)
}

// ThreadsForTask is the task card's "requests this task came from".
func (s *Service) ThreadsForTask(ctx context.Context, taskID uuid.UUID) ([]*maildom.Thread, error) {
	if taskID == uuid.Nil {
		return nil, nil
	}
	return s.repo.ThreadsForTask(ctx, taskID)
}
