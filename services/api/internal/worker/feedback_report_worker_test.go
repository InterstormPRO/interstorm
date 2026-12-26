package worker

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	feedbackdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/feedback"
)

type feedbackQueueStub struct {
	report       *feedbackdom.Report
	claimErr     error
	claimedStale time.Duration
	sentID       uuid.UUID
	failedID     uuid.UUID
	attempts     int
	reason       string
	retryAt      time.Time
	final        bool
}

func (s *feedbackQueueStub) ClaimFeedbackReport(_ context.Context, staleAfter time.Duration) (*feedbackdom.Report, error) {
	s.claimedStale = staleAfter
	return s.report, s.claimErr
}

func (s *feedbackQueueStub) MarkFeedbackReportSent(_ context.Context, id uuid.UUID) error {
	s.sentID = id
	return nil
}

func (s *feedbackQueueStub) MarkFeedbackReportFailed(_ context.Context, id uuid.UUID, attempts int, reason string, retryAt time.Time, final bool) error {
	s.failedID, s.attempts, s.reason, s.retryAt, s.final = id, attempts, reason, retryAt, final
	return nil
}

type feedbackDelivererStub struct {
	err   error
	calls int
	id    uuid.UUID
}

func (s *feedbackDelivererStub) Deliver(_ context.Context, report *feedbackdom.Report) error {
	s.calls++
	s.id = report.ID
	return s.err
}

func TestFeedbackReportWorkerMarksDelivered(t *testing.T) {
	id := uuid.New()
	repo := &feedbackQueueStub{report: &feedbackdom.Report{ID: id}}
	deliverer := &feedbackDelivererStub{}
	worker := NewFeedbackReportWorker(repo, deliverer, discardLogger())

	if !worker.runIteration(context.Background()) {
		t.Fatal("runIteration reported nothing processed, want true")
	}
	if deliverer.calls != 1 || deliverer.id != id {
		t.Fatalf("deliverer calls = %d id = %s, want one call for %s", deliverer.calls, deliverer.id, id)
	}
	if repo.sentID != id {
		t.Fatalf("sent id = %s, want %s", repo.sentID, id)
	}
	if repo.failedID != uuid.Nil {
		t.Fatalf("a delivered report was recorded as failed: %s", repo.reason)
	}
	if repo.claimedStale != feedbackStaleAfter {
		t.Fatalf("stale window = %s, want %s", repo.claimedStale, feedbackStaleAfter)
	}
}

func TestFeedbackReportWorkerRetriesWithBackoff(t *testing.T) {
	id := uuid.New()
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	repo := &feedbackQueueStub{report: &feedbackdom.Report{ID: id, Attempts: 0}}
	deliverer := &feedbackDelivererStub{err: errors.New("systemmail: dial: connection refused")}
	worker := NewFeedbackReportWorker(repo, deliverer, discardLogger()).WithNow(func() time.Time { return now })

	worker.runIteration(context.Background())

	if repo.failedID != id {
		t.Fatalf("failed id = %s, want %s", repo.failedID, id)
	}
	if repo.attempts != 1 || repo.final {
		t.Fatalf("attempts = %d final = %v, want 1 and not final", repo.attempts, repo.final)
	}
	if !repo.retryAt.Equal(now.Add(time.Minute)) {
		t.Fatalf("retryAt = %s, want %s", repo.retryAt, now.Add(time.Minute))
	}
	if !strings.Contains(repo.reason, "connection refused") {
		t.Fatalf("failure reason = %q, want the delivery error", repo.reason)
	}
}

func TestFeedbackReportWorkerParksAfterLastAttempt(t *testing.T) {
	id := uuid.New()
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	repo := &feedbackQueueStub{report: &feedbackdom.Report{ID: id, Attempts: 1}}
	deliverer := &feedbackDelivererStub{err: errors.New("systemmail: refused")}
	worker := NewFeedbackReportWorker(repo, deliverer, discardLogger()).
		WithMaxAttempts(2).
		WithNow(func() time.Time { return now })

	worker.runIteration(context.Background())

	if repo.attempts != 2 || !repo.final {
		t.Fatalf("attempts = %d final = %v, want 2 and final", repo.attempts, repo.final)
	}
	if !repo.retryAt.Equal(now) {
		t.Fatalf("retryAt = %s, want now for a parked report", repo.retryAt)
	}
}

func TestFeedbackReportWorkerParksUnconfiguredImmediately(t *testing.T) {
	id := uuid.New()
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	repo := &feedbackQueueStub{report: &feedbackdom.Report{ID: id}}
	deliverer := &feedbackDelivererStub{err: feedbackdom.ErrNotConfigured}
	worker := NewFeedbackReportWorker(repo, deliverer, discardLogger()).WithNow(func() time.Time { return now })

	worker.runIteration(context.Background())

	if repo.attempts != 1 || !repo.final {
		t.Fatalf("attempts = %d final = %v, want 1 and final", repo.attempts, repo.final)
	}
}

func TestFeedbackReportWorkerBoundsTheFailureReason(t *testing.T) {
	repo := &feedbackQueueStub{report: &feedbackdom.Report{ID: uuid.New()}}
	deliverer := &feedbackDelivererStub{err: errors.New(strings.Repeat("x", 3000))}
	worker := NewFeedbackReportWorker(repo, deliverer, discardLogger())

	worker.runIteration(context.Background())

	if len(repo.reason) != feedbackMaxErrorBytes {
		t.Fatalf("reason length = %d, want %d", len(repo.reason), feedbackMaxErrorBytes)
	}
}

func TestFeedbackReportWorkerIdlesOnAnEmptyQueue(t *testing.T) {
	repo := &feedbackQueueStub{}
	deliverer := &feedbackDelivererStub{}
	worker := NewFeedbackReportWorker(repo, deliverer, discardLogger())

	if worker.runIteration(context.Background()) {
		t.Fatal("runIteration reported processing on an empty queue")
	}
	repo.claimErr = errors.New("db down")
	if worker.runIteration(context.Background()) {
		t.Fatal("runIteration reported processing after a claim error")
	}
	if deliverer.calls != 0 {
		t.Fatalf("deliverer calls = %d, want none", deliverer.calls)
	}
	if repo.sentID != uuid.Nil || repo.failedID != uuid.Nil {
		t.Fatal("an empty queue changed a report's status")
	}
}

func TestFeedbackReportWorkerSkipsRecordingACancelledSend(t *testing.T) {
	repo := &feedbackQueueStub{report: &feedbackdom.Report{ID: uuid.New()}}
	deliverer := &feedbackDelivererStub{err: context.Canceled}
	worker := NewFeedbackReportWorker(repo, deliverer, discardLogger())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	worker.runIteration(ctx)

	if repo.failedID != uuid.Nil {
		t.Fatal("a shutdown-interrupted send was recorded as a delivery failure")
	}
}

func TestFeedbackRetryBackoff(t *testing.T) {
	cases := map[int]time.Duration{
		1: time.Minute,
		2: 5 * time.Minute,
		3: 15 * time.Minute,
		4: time.Hour,
		5: time.Hour,
	}
	for attempts, want := range cases {
		if got := feedbackRetryBackoff(attempts); got != want {
			t.Errorf("feedbackRetryBackoff(%d) = %s, want %s", attempts, got, want)
		}
	}
}
