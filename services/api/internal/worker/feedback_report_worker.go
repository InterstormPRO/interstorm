package worker

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	feedbackdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/feedback"
)

const (
	feedbackPollInterval = 5 * time.Second
	// A single send attempt can sit in its dial/handshake for up to
	// systemmail's own timeout; the stale window is comfortably longer so a
	// row is reclaimed only when the replica that claimed it is gone.
	feedbackStaleAfter = 10 * time.Minute
	// feedbackMaxAttempts is how many failed sends a report survives before
	// it is parked as failed. Retries back off (1m, 5m, 15m, then hourly), so
	// five attempts span a few hours — long enough for an SMTP outage to pass.
	feedbackMaxAttempts = 5
	// feedbackMaxErrorRunes bounds last_error, matching the other workers'
	// habit of truncating a failure reason before storing it.
	feedbackMaxErrorBytes = 2000
)

type feedbackReportQueue interface {
	ClaimFeedbackReport(ctx context.Context, staleAfter time.Duration) (*feedbackdom.Report, error)
	MarkFeedbackReportSent(ctx context.Context, id uuid.UUID) error
	MarkFeedbackReportFailed(ctx context.Context, id uuid.UUID, attempts int, reason string, retryAt time.Time, final bool) error
}

type feedbackDeliverer interface {
	Deliver(ctx context.Context, report *feedbackdom.Report) error
}

// FeedbackReportWorker drains the feedback_reports queue: every due report is
// claimed (FOR UPDATE SKIP LOCKED), rendered into a letter and mailed through
// the configured SMTP server. A failed send is retried with backoff up to
// feedbackMaxAttempts; a report whose settings are gone is parked as failed
// at once, because retrying cannot fix a missing configuration.
type FeedbackReportWorker struct {
	repo        feedbackReportQueue
	deliverer   feedbackDeliverer
	log         *slog.Logger
	interval    time.Duration
	staleAfter  time.Duration
	maxAttempts int
	now         func() time.Time
	stopOnce    sync.Once
	stopCh      chan struct{}
	doneCh      chan struct{}
}

// NewFeedbackReportWorker returns a worker over the feedback queue.
func NewFeedbackReportWorker(repo feedbackReportQueue, deliverer feedbackDeliverer, log *slog.Logger) *FeedbackReportWorker {
	return &FeedbackReportWorker{
		repo: repo, deliverer: deliverer, log: log,
		interval: feedbackPollInterval, staleAfter: feedbackStaleAfter,
		maxAttempts: feedbackMaxAttempts, now: time.Now,
		stopCh: make(chan struct{}), doneCh: make(chan struct{}),
	}
}

// feedbackRetryBackoff is the delay before the next attempt after the given
// attempt number failed.
func feedbackRetryBackoff(attempts int) time.Duration {
	switch attempts {
	case 1:
		return time.Minute
	case 2:
		return 5 * time.Minute
	case 3:
		return 15 * time.Minute
	default:
		return time.Hour
	}
}

// runIteration claims and delivers at most one report and reports whether it
// processed one, so the loop can drain a burst without waiting out the
// interval.
func (w *FeedbackReportWorker) runIteration(ctx context.Context) bool {
	report, err := w.repo.ClaimFeedbackReport(ctx, w.staleAfter)
	if err != nil {
		if ctx.Err() == nil {
			w.log.Error("feedback worker: claim report", "error", err)
		}
		return false
	}
	if report == nil {
		return false
	}
	if err := w.deliverer.Deliver(ctx, report); err != nil {
		// Shutdown interrupted the send; the row stays in sending and is
		// reclaimed by staleAfter on the next start. Do not record the
		// interrupt as a delivery failure.
		if ctx.Err() != nil {
			return true
		}
		w.recordFailure(ctx, report, err)
		return true
	}
	if err := w.repo.MarkFeedbackReportSent(ctx, report.ID); err != nil && ctx.Err() == nil {
		w.log.Error("feedback worker: mark report sent", "report_id", report.ID, "error", err)
	}
	return true
}

func (w *FeedbackReportWorker) recordFailure(ctx context.Context, report *feedbackdom.Report, cause error) {
	attempts := report.Attempts + 1
	reason := cause.Error()
	if len(reason) > feedbackMaxErrorBytes {
		reason = reason[:feedbackMaxErrorBytes]
	}
	// A missing configuration cannot heal by waiting: park the report so the
	// admin can see what was lost instead of retrying it for hours.
	final := attempts >= w.maxAttempts || errors.Is(cause, feedbackdom.ErrNotConfigured)
	retryAt := w.now().Add(feedbackRetryBackoff(attempts))
	if final {
		retryAt = w.now()
	}
	if err := w.repo.MarkFeedbackReportFailed(ctx, report.ID, attempts, reason, retryAt, final); err != nil && ctx.Err() == nil {
		w.log.Error("feedback worker: record failure", "report_id", report.ID, "error", err)
	}
	w.log.Warn("feedback worker: delivery failed", "report_id", report.ID, "attempt", attempts, "final", final, "error", reason)
}

// WithInterval overrides the poll interval for tests.
func (w *FeedbackReportWorker) WithInterval(d time.Duration) *FeedbackReportWorker {
	w.interval = d
	return w
}

// WithStaleAfter overrides the reclaim threshold for tests.
func (w *FeedbackReportWorker) WithStaleAfter(d time.Duration) *FeedbackReportWorker {
	w.staleAfter = d
	return w
}

// WithMaxAttempts overrides the retry budget for tests.
func (w *FeedbackReportWorker) WithMaxAttempts(n int) *FeedbackReportWorker {
	w.maxAttempts = n
	return w
}

// WithNow overrides the clock for tests.
func (w *FeedbackReportWorker) WithNow(fn func() time.Time) *FeedbackReportWorker {
	w.now = fn
	return w
}

// Start begins background processing.
func (w *FeedbackReportWorker) Start(ctx context.Context) {
	go w.run(ctx)
}

// Stop cancels in-flight work and waits for the worker to exit.
func (w *FeedbackReportWorker) Stop() {
	w.stopOnce.Do(func() { close(w.stopCh) })
	<-w.doneCh
}

func (w *FeedbackReportWorker) run(ctx context.Context) {
	defer close(w.doneCh)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-w.stopCh:
			cancel()
		case <-ctx.Done():
		}
	}()
	w.log.Info("feedback worker: started")
	for {
		if ctx.Err() != nil {
			return
		}
		if w.runIteration(ctx) {
			// Drain a burst immediately; the next claim answers quickly when
			// nothing else is due.
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(w.interval):
		}
	}
}
