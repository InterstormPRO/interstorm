package mailsvc

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
)

// TestTriageTransitionTable pins the machine cell by cell. The table in domain/mail
// is a map rather than conditionals precisely so a wrong arrow shows up here: every
// state may be left, so 15 of the 16 pairs are allowed and staying put is allowed as
// well — the screen writes the current value when someone changes only the assignee.
func TestTriageTransitionTable(t *testing.T) {
	states := []maildom.TriageStatus{
		maildom.TriageNew, maildom.TriageInProgress, maildom.TriageResolved, maildom.TriageSkipped,
	}
	for _, from := range states {
		if !from.CanMoveTo(from) {
			t.Errorf("%s cannot stay %s", from, from)
		}
		for _, to := range states {
			if to == from {
				continue
			}
			if !from.CanMoveTo(to) {
				t.Errorf("%s -> %s refused, want every state leaveable", from, to)
			}
		}
		if from.CanMoveTo(maildom.TriageStatus("done")) {
			t.Errorf("%s -> done accepted, want an unknown state refused", from)
		}
	}
}

// TestResolutionReasonMatrix is the reopen rule in one place: which closings a
// derivation or a new letter may undo. A thread closed by a person ('manual',
// 'final') is a decision about that conversation and stays closed; one closed because
// a task finished, or because a reply was mailed, is a state the world can change.
func TestResolutionReasonMatrix(t *testing.T) {
	cases := []struct {
		reason     maildom.ResolutionReason
		closing    bool
		reopen     bool
		wantReopen bool
	}{
		{maildom.ResolutionNone, false, true, true},
		{maildom.ResolutionManual, true, false, false},
		{maildom.ResolutionAnswered, true, true, true},
		{maildom.ResolutionTaskDone, true, true, true},
		{maildom.ResolutionFinal, true, false, false},
		{maildom.ResolutionReason("invented"), false, false, false},
	}
	for _, tc := range cases {
		if got := tc.reason.Closing(); got != tc.closing {
			t.Errorf("%s.Closing() = %v, want %v", tc.reason, got, tc.closing)
		}
		if got := tc.reason.Reopenable(); got != tc.wantReopen {
			t.Errorf("%s.Reopenable() = %v, want %v", tc.reason, got, tc.wantReopen)
		}
	}
}

// TestSetTriageRecordsWhyItClosed is the write's whole point: the reason column is
// what makes the derivation reversible, so a closing move has to say why and an
// opening one has to erase the old why.
func TestSetTriageRecordsWhyItClosed(t *testing.T) {
	resolved := maildom.TriageResolved
	inProgress := maildom.TriageInProgress
	manual := maildom.ResolutionManual
	taskDone := maildom.ResolutionTaskDone
	none := maildom.ResolutionNone

	t.Run("closing without a reason stores manual", func(t *testing.T) {
		repo := newFakeRepo()
		thread := repo.addThread(&maildom.Thread{TriageStatus: maildom.TriageNew})
		updated, err := newTestService(repo, nil).SetTriage(t.Context(), thread.ID,
			maildom.TriageInput{Status: &resolved})
		if err != nil {
			t.Fatalf("SetTriage: %v", err)
		}
		if updated.ResolutionReason != manual {
			t.Errorf("reason = %q, want %q", updated.ResolutionReason, manual)
		}
	})

	t.Run("closing by derivation stores that reason", func(t *testing.T) {
		repo := newFakeRepo()
		thread := repo.addThread(&maildom.Thread{TriageStatus: maildom.TriageInProgress})
		updated, err := newTestService(repo, nil).SetTriage(t.Context(), thread.ID,
			maildom.TriageInput{Status: &resolved, Reason: &taskDone})
		if err != nil {
			t.Fatalf("SetTriage: %v", err)
		}
		if updated.ResolutionReason != taskDone {
			t.Errorf("reason = %q, want %q", updated.ResolutionReason, taskDone)
		}
	})

	t.Run("closing for no reason at all is refused", func(t *testing.T) {
		repo := newFakeRepo()
		thread := repo.addThread(&maildom.Thread{TriageStatus: maildom.TriageNew})
		_, err := newTestService(repo, nil).SetTriage(t.Context(), thread.ID,
			maildom.TriageInput{Status: &resolved, Reason: &none})
		if !errors.Is(err, maildom.ErrReasonInvalid) {
			t.Fatalf("err = %v, want ErrReasonInvalid", err)
		}
		if len(repo.updates) != 0 {
			t.Errorf("a refused closing still wrote: %+v", repo.updates)
		}
	})

	t.Run("an opening move clears the reason", func(t *testing.T) {
		repo := newFakeRepo()
		thread := repo.addThread(&maildom.Thread{
			TriageStatus:     maildom.TriageResolved,
			ResolutionReason: maildom.ResolutionManual,
		})
		updated, err := newTestService(repo, nil).SetTriage(t.Context(), thread.ID,
			maildom.TriageInput{Status: &inProgress})
		if err != nil {
			t.Fatalf("SetTriage: %v", err)
		}
		if updated.ResolutionReason != none {
			t.Errorf("reason = %q, want %q", updated.ResolutionReason, none)
		}
	})

	t.Run("a reason carried by an opening move is refused", func(t *testing.T) {
		repo := newFakeRepo()
		thread := repo.addThread(&maildom.Thread{TriageStatus: maildom.TriageResolved})
		_, err := newTestService(repo, nil).SetTriage(t.Context(), thread.ID,
			maildom.TriageInput{Status: &inProgress, Reason: &manual})
		if !errors.Is(err, maildom.ErrReasonInvalid) {
			t.Fatalf("err = %v, want ErrReasonInvalid", err)
		}
	})

	t.Run("an unknown status is refused", func(t *testing.T) {
		repo := newFakeRepo()
		thread := repo.addThread(&maildom.Thread{TriageStatus: maildom.TriageNew})
		unknown := maildom.TriageStatus("waiting")
		_, err := newTestService(repo, nil).SetTriage(t.Context(), thread.ID,
			maildom.TriageInput{Status: &unknown})
		if !errors.Is(err, maildom.ErrTriageTransitionInvalid) {
			t.Fatalf("err = %v, want ErrTriageTransitionInvalid", err)
		}
	})

	t.Run("nothing to write is an error and not a silent success", func(t *testing.T) {
		repo := newFakeRepo()
		thread := repo.addThread(&maildom.Thread{TriageStatus: maildom.TriageNew})
		_, err := newTestService(repo, nil).SetTriage(t.Context(), thread.ID, maildom.TriageInput{})
		if !errors.Is(err, maildom.ErrReasonInvalid) {
			t.Fatalf("err = %v, want ErrReasonInvalid", err)
		}
		if len(repo.updates) != 0 {
			t.Errorf("an empty write reached the repository: %+v", repo.updates)
		}
	})

	t.Run("a missing thread is a not found", func(t *testing.T) {
		repo := newFakeRepo()
		_, err := newTestService(repo, nil).SetTriage(t.Context(), uuid.New(),
			maildom.TriageInput{Status: &resolved, Reason: &manual})
		if !errors.Is(err, maildom.ErrThreadNotFound) {
			t.Fatalf("err = %v, want ErrThreadNotFound", err)
		}
	})
}

// TestSetTriageAssignee covers the two controls the screen's assignee picker sends.
// Clearing wins over setting, because an explicit unassign has a meaning a nil does
// not: nil is "leave it alone" on every other partial write in this package.
func TestSetTriageAssignee(t *testing.T) {
	repo := newFakeRepo()
	assignee := uuid.New()
	thread := repo.addThread(&maildom.Thread{
		TriageStatus: maildom.TriageNew,
		AssigneeID:   &assignee,
	})
	svc := newTestService(repo, nil)

	other := uuid.New()
	updated, err := svc.SetTriage(t.Context(), thread.ID, maildom.TriageInput{AssigneeID: &other})
	if err != nil {
		t.Fatalf("assign: %v", err)
	}
	if updated.AssigneeID == nil || *updated.AssigneeID != other {
		t.Fatalf("assignee = %v, want %s", updated.AssigneeID, other)
	}

	if _, err := svc.SetTriage(t.Context(), thread.ID,
		maildom.TriageInput{AssigneeID: &assignee, ClearAssignee: true}); err != nil {
		t.Fatalf("clear: %v", err)
	}
	cleared := repo.threads[thread.ID]
	if cleared.AssigneeID == nil || *cleared.AssigneeID != uuid.Nil {
		t.Errorf("assignee after clearing = %v, want the nil uuid", cleared.AssigneeID)
	}
}

// TestReopenOnArrival is the classifier's consumer: which arrivals roll a closed
// request back to open. Everything that must not reopen is here — a thread that is
// already open has nothing to undo, an auto-sender's letter would answer itself
// forever, and a person's decision outranks a header from a client's server.
func TestReopenOnArrival(t *testing.T) {
	cases := []struct {
		name       string
		status     maildom.TriageStatus
		reason     maildom.ResolutionReason
		autoSender bool
		reopens    bool
	}{
		{"new thread", maildom.TriageNew, maildom.ResolutionNone, false, false},
		{"in progress", maildom.TriageInProgress, maildom.ResolutionNone, false, false},
		{"resolved by a task", maildom.TriageResolved, maildom.ResolutionTaskDone, false, true},
		{"resolved by a reply", maildom.TriageResolved, maildom.ResolutionAnswered, false, true},
		{"resolved with no reason", maildom.TriageResolved, maildom.ResolutionNone, false, true},
		{"resolved by hand", maildom.TriageResolved, maildom.ResolutionManual, false, false},
		{"resolved for good", maildom.TriageResolved, maildom.ResolutionFinal, false, false},
		{"skipped", maildom.TriageSkipped, maildom.ResolutionManual, false, false},
		{"task answer from an auto-sender", maildom.TriageResolved, maildom.ResolutionTaskDone, true, false},
		{"hand closure from a person", maildom.TriageResolved, maildom.ResolutionManual, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newFakeRepo()
			thread := repo.addThread(&maildom.Thread{
				TriageStatus:     tc.status,
				ResolutionReason: tc.reason,
			})
			reopened, err := newTestService(repo, nil).reopenOnArrival(t.Context(), thread, tc.autoSender)
			if err != nil {
				t.Fatalf("reopenOnArrival: %v", err)
			}
			if len(repo.updates) != 0 {
				if !tc.reopens {
					t.Fatalf("wrote %+v for an arrival that must not reopen", repo.updates[0].patch)
				}
			} else if tc.reopens {
				t.Fatal("a reopening arrival wrote nothing")
			} else {
				return
			}
			if reopened == nil {
				t.Fatal("reopened = nil, want the row the caller has to announce")
			}
			if reopened.TriageStatus != maildom.TriageInProgress {
				t.Errorf("status = %s, want in_progress", reopened.TriageStatus)
			}
			if reopened.ResolutionReason != maildom.ResolutionNone {
				t.Errorf("reason = %s, want none", reopened.ResolutionReason)
			}
			patch := repo.updates[0].patch
			if patch.TriageStatus == nil || *patch.TriageStatus != maildom.TriageInProgress {
				t.Errorf("patch status = %v, want in_progress", patch.TriageStatus)
			}
			if patch.ResolutionReason == nil || *patch.ResolutionReason != maildom.ResolutionNone {
				t.Errorf("patch reason = %v, want none", patch.ResolutionReason)
			}
		})
	}
}

// TestAnnounceThreadsBudget is the derivation's cap: the write moved every row it
// moved, and only the first few are announced. The count stays the true one, because
// a caller reports what happened rather than what it managed to say about it.
func TestAnnounceThreadsBudget(t *testing.T) {
	repo := newFakeRepo()
	ids := make([]uuid.UUID, 0, maxPassThreadEvents+5)
	for range maxPassThreadEvents + 5 {
		id := uuid.New()
		ids = append(ids, id)
		repo.addThread(&maildom.Thread{ID: id, TriageStatus: maildom.TriageResolved})
	}
	if got := newTestService(repo, nil).announceThreads(t.Context(), ids); got != len(ids) {
		t.Errorf("count = %d, want %d", got, len(ids))
	}
}

// TestThreadsForTaskIgnoresTheNilTask keeps the task card from asking for the threads
// of nothing. A nil task id reaching the repository would be a query with no filter.
func TestThreadsForTaskIgnoresTheNilTask(t *testing.T) {
	repo := newFakeRepo()
	threads, err := newTestService(repo, nil).ThreadsForTask(t.Context(), uuid.Nil)
	if err != nil || threads != nil {
		t.Fatalf("threads = %v, err = %v, want nothing for a nil task", threads, err)
	}
}

// TestLinkTaskIsOneDirectionalWrite pins what the link is allowed to mean: setting it
// stores a task id, unsetting stores the nil, and the thread's triage is left alone by
// both — a request that became a task is still whatever state its answer is in.
func TestLinkTaskIsOneDirectionalWrite(t *testing.T) {
	repo := newFakeRepo()
	thread := repo.addThread(&maildom.Thread{
		TriageStatus:     maildom.TriageInProgress,
		ResolutionReason: maildom.ResolutionNone,
	})
	svc := newTestService(repo, nil)
	task := uuid.New()

	linked, err := svc.LinkTask(t.Context(), thread.ID, task)
	if err != nil {
		t.Fatalf("LinkTask: %v", err)
	}
	if linked.TaskID == nil || *linked.TaskID != task {
		t.Errorf("task = %v, want %s", linked.TaskID, task)
	}
	unlinked, err := svc.UnlinkTask(t.Context(), thread.ID)
	if err != nil {
		t.Fatalf("UnlinkTask: %v", err)
	}
	if unlinked.TaskID == nil || *unlinked.TaskID != uuid.Nil {
		t.Errorf("task = %v, want the nil uuid", unlinked.TaskID)
	}
	for _, call := range repo.updates {
		if call.patch.TriageStatus != nil || call.patch.ResolutionReason != nil {
			t.Errorf("linking touched the triage: %+v", call.patch)
		}
	}
}

// TestPatchFieldsIsTheSetColumns keeps the empty-write check honest: it counts the
// columns a patch sets, so a new patch field that is not listed there would make an
// otherwise-empty write look like a no-op and be refused.
func TestPatchFieldsIsTheSetColumns(t *testing.T) {
	if got := len(patchFields(maildom.ThreadPatch{})); got != 0 {
		t.Errorf("empty patch has %d fields, want 0", got)
	}
	status := maildom.TriageResolved
	count := 3
	at := time.Now()
	patch := maildom.ThreadPatch{TriageStatus: &status, MessageCount: &count, LastMessageAt: &at}
	got := patchFields(patch)
	want := []string{"triage_status", "last_message_at", "message_count"}
	if len(got) != len(want) {
		t.Fatalf("fields = %v, want %v", got, want)
	}
	for i, column := range want {
		if got[i] != column {
			t.Errorf("field %d = %q, want %q", i, got[i], column)
		}
	}
}
