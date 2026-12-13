package mailsvc

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
)

// Triage ----------------------------------------------------------------------

// closes reports whether a state ends the request, and so needs a reason.
func closes(status maildom.TriageStatus) bool {
	return status == maildom.TriageResolved || status == maildom.TriageSkipped
}

// SetTriage moves a thread along the machine and records who is answering it.
//
// The reason is the point of the write rather than a note on it. A thread closed as
// 'task_done' was closed by a derivation, so the task being reopened can undo exactly
// those; a thread closed 'manual' or 'final' was closed by a person, and neither a
// derivation nor a new letter overrides that. An opening move therefore clears the
// reason back to 'none': keeping 'manual' on an open thread would mean the next letter
// is refused by a decision that has just been withdrawn.
func (s *Service) SetTriage(ctx context.Context, id uuid.UUID, in maildom.TriageInput) (*maildom.Thread, error) {
	thread, err := s.repo.GetThread(ctx, id)
	if err != nil {
		return nil, maildom.AsNotFound(err, maildom.ErrThreadNotFound)
	}
	patch := maildom.ThreadPatch{}
	if in.Status != nil {
		if !in.Status.Valid() {
			return nil, fmt.Errorf("%w: %q is not a triage status", maildom.ErrTriageTransitionInvalid, *in.Status)
		}
		if !thread.TriageStatus.CanMoveTo(*in.Status) {
			return nil, fmt.Errorf("%w: %s to %s",
				maildom.ErrTriageTransitionInvalid, thread.TriageStatus, *in.Status)
		}
		status := *in.Status
		patch.TriageStatus = &status
		if closes(status) {
			reason := maildom.ResolutionManual
			if in.Reason != nil {
				reason = *in.Reason
			}
			if !reason.Closing() {
				return nil, maildom.ErrReasonInvalid
			}
			patch.ResolutionReason = &reason
		} else {
			if in.Reason != nil && *in.Reason != maildom.ResolutionNone {
				// A reason explains a closing. Sent with an opening move it would store a
				// contradiction: 'manual' on a thread that is not closed.
				return nil, maildom.ErrReasonInvalid
			}
			none := maildom.ResolutionNone
			patch.ResolutionReason = &none
		}
	} else if in.Reason != nil {
		return nil, maildom.ErrReasonInvalid
	}

	// ClearAssignee wins over AssigneeID: the form sends one control or the other, and
	// the explicit unassign is the one whose meaning cannot be guessed from a nil.
	if in.ClearAssignee {
		unassigned := uuid.Nil
		patch.AssigneeID = &unassigned
	} else if in.AssigneeID != nil {
		assignee := *in.AssigneeID
		patch.AssigneeID = &assignee
	}

	if len(patchFields(patch)) == 0 {
		// An empty write is a caller mistake worth answering rather than a no-op that
		// reports success: the screen believes it moved the thread.
		return nil, fmt.Errorf("%w: neither a status nor an assignee was given", maildom.ErrReasonInvalid)
	}
	updated, err := s.repo.UpdateThread(ctx, id, patch)
	if err != nil {
		return nil, maildom.AsNotFound(err, maildom.ErrThreadNotFound)
	}
	s.emitThread(ctx, events.TopicMailThreadUpdated, updated)
	return updated, nil
}

// patchFields lists the patch's set columns, which is how the service tells an empty
// write from one that changes something without re-deciding each field twice.
func patchFields(patch maildom.ThreadPatch) []string {
	out := make([]string, 0, 9)
	add := func(column string, set bool) {
		if set {
			out = append(out, column)
		}
	}
	add("subject", patch.Subject != nil)
	add("subject_norm", patch.SubjectNorm != nil)
	add("triage_status", patch.TriageStatus != nil)
	add("resolution_reason", patch.ResolutionReason != nil)
	add("task_id", patch.TaskID != nil)
	add("assignee_account_id", patch.AssigneeID != nil)
	add("last_message_at", patch.LastMessageAt != nil)
	add("message_count", patch.MessageCount != nil)
	add("unread_count", patch.UnreadCount != nil)
	return out
}

// ResolveForTask closes the requests the task came from. The rule lives in one
// repository statement: the caller is a task status change, which must not depend on
// how many threads the mailbox has.
//
// The announced threads are bounded by the same budget a sync pass uses. One task's
// threads are a handful in every real case, and the cap is there for the case that is
// not: a task linked to a thousand requests must not write a thousand change-log rows
// because someone clicked "done".
func (s *Service) ResolveForTask(ctx context.Context, taskID uuid.UUID) (int, error) {
	if taskID == uuid.Nil {
		return 0, nil
	}
	ids, err := s.repo.ResolveForTask(ctx, taskID)
	return s.announceThreads(ctx, ids), err
}

// ReopenForTask rolls back exactly the threads the completed task had closed. A thread a
// person had already closed by hand stays closed — that is what the reason column is for.
func (s *Service) ReopenForTask(ctx context.Context, taskID uuid.UUID) (int, error) {
	if taskID == uuid.Nil {
		return 0, nil
	}
	ids, err := s.repo.ReopenForTask(ctx, taskID)
	return s.announceThreads(ctx, ids), err
}

// announceThreads publishes what a derivation changed and answers with how many rows it
// moved, which is the number the domain interface reports. Announcing is best effort and
// reads back one row at a time, so it stops at the budget; the count stays the true one,
// because the write happened whether or not anyone was told.
func (s *Service) announceThreads(ctx context.Context, ids []uuid.UUID) int {
	for i, id := range ids {
		if i >= maxPassThreadEvents {
			break
		}
		s.emitThreadByID(ctx, id)
	}
	return len(ids)
}

// reopenOnArrival brings a closed request back to life when a new letter arrives in it,
// and answers with the reopened row so the arrival can be announced with the status it
// now holds — nil when the thread stayed as it was.
//
// Two arrivals reopen nothing. An auto-sender's letter cannot, because an autoresponder
// answering an auto-response is a loop with no person in it and no end. And a thread
// closed 'manual' or 'final' cannot, because that state is a decision about this
// conversation and a header from a client's server must not overrule a colleague.
// 'answered' does roll back: the reply that closed the thread evidently did not finish
// the job, which is precisely the case the button was pressed for.
func (s *Service) reopenOnArrival(ctx context.Context, thread *maildom.Thread, autoSender bool) (*maildom.Thread, error) {
	if thread.Open() || autoSender || !thread.ResolutionReason.Reopenable() {
		return nil, nil
	}
	inProgress := maildom.TriageInProgress
	none := maildom.ResolutionNone
	if _, err := s.repo.UpdateThread(ctx, thread.ID, maildom.ThreadPatch{
		TriageStatus:     &inProgress,
		ResolutionReason: &none,
	}); err != nil {
		return nil, err
	}
	// The row the caller is holding is the one handed back rather than the one just read:
	// the letter that reopened the thread has not been stored yet, so the database's copy
	// is a beat behind the counters this pass is building. The two fields the event and the
	// pass care about are set here.
	thread.TriageStatus = inProgress
	thread.ResolutionReason = none
	return thread, nil
}
