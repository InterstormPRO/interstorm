package worker

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	meetingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/meeting"
	meetingsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/meeting"
)

const (
	meetingProcessingPollInterval = 5 * time.Second
	meetingProcessingStaleAfter   = 15 * time.Minute
)

type meetingProcessingRepository interface {
	ClaimProcessing(ctx context.Context) (*meetingdom.Meeting, error)
	ReclaimStaleProcessing(ctx context.Context, staleBefore time.Time) (int64, error)
	FailProcessing(ctx context.Context, meetingID uuid.UUID, attempts int, nextAttempt time.Time, reason string) error
	ClaimProtocolAttachmentRetry(ctx context.Context) (*meetingdom.Meeting, error)
	ReclaimStaleProtocolAttachment(ctx context.Context, staleBefore time.Time) (int64, error)
	DeferProtocolAttachment(ctx context.Context, meetingID uuid.UUID, nextAttempt time.Time) error
}

type meetingProcessor interface {
	Process(ctx context.Context, meeting *meetingdom.Meeting) error
}

type protocolAttachmentRetrier interface {
	RetryProtocolAttachment(ctx context.Context, meetingID uuid.UUID) error
}

// MeetingProcessingWorker drains transcription and protocol-attachment work
// from PostgreSQL. Every API replica may run it; row locks prevent duplicate work.
type MeetingProcessingWorker struct {
	repo       meetingProcessingRepository
	processor  meetingProcessor
	attacher   protocolAttachmentRetrier
	log        *slog.Logger
	interval   time.Duration
	staleAfter time.Duration
	stopOnce   sync.Once
	stopCh     chan struct{}
	doneCh     chan struct{}
}

// NewMeetingProcessingWorker returns a worker over the meeting queue.
func NewMeetingProcessingWorker(repo meetingProcessingRepository, processor meetingProcessor, attacher protocolAttachmentRetrier, log *slog.Logger) *MeetingProcessingWorker {
	return &MeetingProcessingWorker{
		repo: repo, processor: processor, attacher: attacher, log: log,
		interval: meetingProcessingPollInterval, staleAfter: meetingProcessingStaleAfter,
		stopCh: make(chan struct{}), doneCh: make(chan struct{}),
	}
}

func (w *MeetingProcessingWorker) runIteration(ctx context.Context) {
	now := time.Now()
	if _, err := w.repo.ReclaimStaleProcessing(ctx, now.Add(-w.staleAfter)); err != nil && ctx.Err() == nil {
		w.log.Error("meeting processing worker: reclaim stale transcription", "error", err)
	}
	if w.attacher != nil {
		if _, err := w.repo.ReclaimStaleProtocolAttachment(ctx, now.Add(-w.staleAfter)); err != nil && ctx.Err() == nil {
			w.log.Error("meeting processing worker: reclaim stale protocol attachment", "error", err)
		}
	}
	meeting, err := w.repo.ClaimProcessing(ctx)
	if err != nil {
		w.log.Error("meeting processing worker: claim transcription", "error", err)
	} else if meeting != nil {
		if err := w.processor.Process(ctx, meeting); err != nil && ctx.Err() == nil {
			reason := err.Error()
			if len(reason) > 2000 {
				reason = reason[:2000]
			}
			if failErr := w.repo.FailProcessing(ctx, meeting.ID, meeting.ProcessingAttempts, time.Now().Add(meetingsvc.RetryDelay(meeting.ProcessingAttempts)), reason); failErr != nil {
				w.log.Error("meeting processing worker: record transcription failure", "meeting_id", meeting.ID, "error", failErr)
			}
		}
	}
	if w.attacher != nil {
		meeting, err = w.repo.ClaimProtocolAttachmentRetry(ctx)
		if err != nil {
			w.log.Error("meeting processing worker: claim protocol attachment", "error", err)
		} else if meeting != nil {
			if err := w.attacher.RetryProtocolAttachment(ctx, meeting.ID); err != nil && ctx.Err() == nil {
				if deferErr := w.repo.DeferProtocolAttachment(ctx, meeting.ID, time.Now().Add(5*time.Minute)); deferErr != nil {
					w.log.Error("meeting processing worker: defer protocol attachment", "meeting_id", meeting.ID, "error", deferErr)
				}
			}
		}
	}
}

// WithInterval overrides the poll interval for tests.
func (w *MeetingProcessingWorker) WithInterval(d time.Duration) *MeetingProcessingWorker {
	w.interval = d
	return w
}

// WithStaleAfter overrides the processing reclaim threshold for tests.
func (w *MeetingProcessingWorker) WithStaleAfter(d time.Duration) *MeetingProcessingWorker {
	w.staleAfter = d
	return w
}

// Start begins background processing.
func (w *MeetingProcessingWorker) Start(ctx context.Context) {
	go w.run(ctx)
}

// Stop cancels in-flight work and waits for the worker to exit.
func (w *MeetingProcessingWorker) Stop() {
	w.stopOnce.Do(func() { close(w.stopCh) })
	<-w.doneCh
}

func (w *MeetingProcessingWorker) run(ctx context.Context) {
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
	w.log.Info("meeting processing worker: started")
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
