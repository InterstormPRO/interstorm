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
	meetingRetentionInterval   = 24 * time.Hour
	meetingRetentionStaleAfter = 30 * time.Minute
	meetingRetentionBatchSize  = 100
)

type meetingRetentionRepository interface {
	ClaimExpiredAudio(ctx context.Context, before time.Time, limit int) ([]*meetingdom.Meeting, error)
	ReleaseAudioRetention(ctx context.Context, meetingID uuid.UUID) error
	ReclaimStaleAudioRetention(ctx context.Context, staleBefore time.Time) (int64, error)
	MarkAudioExpired(ctx context.Context, meetingID uuid.UUID) error
}

type meetingArtifactDeleter interface {
	DeleteExistingObject(ctx context.Context, fileID uuid.UUID) error
}

// MeetingRetentionWorker deletes expired audio through the shared file cleanup
// path. Transcripts and protocols are deliberately untouched.
type MeetingRetentionWorker struct {
	repo      meetingRetentionRepository
	artifacts meetingArtifactDeleter
	retention time.Duration
	interval  time.Duration
	log       *slog.Logger
	stopOnce  sync.Once
	stopCh    chan struct{}
	doneCh    chan struct{}
}

// NewMeetingRetentionWorker returns a daily retention worker.
func NewMeetingRetentionWorker(repo meetingRetentionRepository, artifacts meetingArtifactDeleter, retention time.Duration, log *slog.Logger) *MeetingRetentionWorker {
	return &MeetingRetentionWorker{
		repo: repo, artifacts: artifacts, retention: retention,
		interval: meetingRetentionInterval, log: log,
		stopCh: make(chan struct{}), doneCh: make(chan struct{}),
	}
}

// WithInterval overrides the daily interval for tests.
func (w *MeetingRetentionWorker) WithInterval(d time.Duration) *MeetingRetentionWorker {
	w.interval = d
	return w
}

// Start begins the retention loop. The first pass runs immediately.
func (w *MeetingRetentionWorker) Start(ctx context.Context) {
	go w.run(ctx)
}

// Stop cancels the current pass and waits for exit.
func (w *MeetingRetentionWorker) Stop() {
	w.stopOnce.Do(func() { close(w.stopCh) })
	<-w.doneCh
}

func (w *MeetingRetentionWorker) run(ctx context.Context) {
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
	w.log.Info("meeting retention worker: started", "retention", w.retention)
	for {
		if ctx.Err() != nil {
			return
		}
		if err := w.runPass(ctx); err != nil && ctx.Err() == nil {
			w.log.Error("meeting retention worker: pass failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(w.interval):
		}
	}
}

func (w *MeetingRetentionWorker) runPass(ctx context.Context) error {
	if _, err := w.repo.ReclaimStaleAudioRetention(ctx, time.Now().Add(-meetingRetentionStaleAfter)); err != nil {
		return err
	}
	cutoff := time.Now().Add(-w.retention)
	for {
		meetings, err := w.repo.ClaimExpiredAudio(ctx, cutoff, meetingRetentionBatchSize)
		if err != nil {
			return err
		}
		if len(meetings) == 0 {
			return nil
		}
		for _, meeting := range meetings {
			if meeting.RecordingFileID == nil {
				continue
			}
			if err := w.artifacts.DeleteExistingObject(ctx, *meeting.RecordingFileID); err != nil {
				_ = w.repo.ReleaseAudioRetention(ctx, meeting.ID)
				return err
			}
			if err := w.repo.MarkAudioExpired(ctx, meeting.ID); err != nil {
				return err
			}
			w.log.Info("meeting retention worker: audio expired", "meeting_id", meeting.ID)
		}
	}
}
