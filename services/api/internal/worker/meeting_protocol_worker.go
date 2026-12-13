package worker

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	meetingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/meeting"
)

const (
	meetingProtocolPollInterval = 5 * time.Second
	// A protocol request holds one 120-second LLM call plus a file write, so a
	// much longer window than the processing worker is still only a safety net
	// for a dead replica.
	meetingProtocolStaleAfter = 30 * time.Minute
)

type meetingProtocolRepository interface {
	ClaimProtocolGeneration(ctx context.Context) (*meetingdom.Meeting, error)
	ReclaimStaleProtocolGeneration(ctx context.Context, staleBefore time.Time) (int64, error)
	FailProtocolGeneration(ctx context.Context, meetingID uuid.UUID, reason string) error
}

type meetingProtocolGenerator interface {
	GenerateProtocol(ctx context.Context, meeting *meetingdom.Meeting) error
}

// MeetingProtocolWorker drains on-demand protocol generation from PostgreSQL.
// Every API replica may run it; the claim uses FOR UPDATE SKIP LOCKED, so a
// request is generated once.
type MeetingProtocolWorker struct {
	repo       meetingProtocolRepository
	generator  meetingProtocolGenerator
	log        *slog.Logger
	interval   time.Duration
	staleAfter time.Duration
	stopOnce   sync.Once
	stopCh     chan struct{}
	doneCh     chan struct{}
}

// NewMeetingProtocolWorker returns a worker over the protocol queue.
func NewMeetingProtocolWorker(repo meetingProtocolRepository, generator meetingProtocolGenerator, log *slog.Logger) *MeetingProtocolWorker {
	return &MeetingProtocolWorker{
		repo: repo, generator: generator, log: log,
		interval: meetingProtocolPollInterval, staleAfter: meetingProtocolStaleAfter,
		stopCh: make(chan struct{}), doneCh: make(chan struct{}),
	}
}

func (w *MeetingProtocolWorker) runIteration(ctx context.Context) {
	if _, err := w.repo.ReclaimStaleProtocolGeneration(ctx, time.Now().Add(-w.staleAfter)); err != nil && ctx.Err() == nil {
		w.log.Error("meeting protocol worker: reclaim stale generation", "error", err)
	}
	meeting, err := w.repo.ClaimProtocolGeneration(ctx)
	if err != nil {
		w.log.Error("meeting protocol worker: claim generation", "error", err)
		return
	}
	if meeting == nil {
		return
	}
	if err := w.generator.GenerateProtocol(ctx, meeting); err != nil && ctx.Err() == nil {
		reason := err.Error()
		if len(reason) > 2000 {
			reason = reason[:2000]
		}
		if failErr := w.repo.FailProtocolGeneration(ctx, meeting.ID, reason); failErr != nil {
			w.log.Error("meeting protocol worker: record failure", "meeting_id", meeting.ID, "error", failErr)
		}
	}
}

// WithInterval overrides the poll interval for tests.
func (w *MeetingProtocolWorker) WithInterval(d time.Duration) *MeetingProtocolWorker {
	w.interval = d
	return w
}

// WithStaleAfter overrides the reclaim threshold for tests.
func (w *MeetingProtocolWorker) WithStaleAfter(d time.Duration) *MeetingProtocolWorker {
	w.staleAfter = d
	return w
}

// Start begins background processing.
func (w *MeetingProtocolWorker) Start(ctx context.Context) {
	go w.run(ctx)
}

// Stop cancels in-flight work and waits for the worker to exit.
func (w *MeetingProtocolWorker) Stop() {
	w.stopOnce.Do(func() { close(w.stopCh) })
	<-w.doneCh
}

func (w *MeetingProtocolWorker) run(ctx context.Context) {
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
	w.log.Info("meeting protocol worker: started")
	for {
		if ctx.Err() != nil {
			return
		}
		w.runIteration(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(w.interval):
		}
	}
}
