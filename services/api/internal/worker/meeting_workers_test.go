package worker

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	meetingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/meeting"
)

type processingRepoStub struct {
	meeting               *meetingdom.Meeting
	attachment            *meetingdom.Meeting
	reclaimedAt           time.Time
	attachmentReclaimedAt time.Time
	failedID              uuid.UUID
	failedAttempts        int
	failedDelay           time.Duration
	deferredID            uuid.UUID
	deferredDelay         time.Duration
}

func (s *processingRepoStub) ClaimProcessing(context.Context) (*meetingdom.Meeting, error) {
	return s.meeting, nil
}
func (s *processingRepoStub) ReclaimStaleProcessing(_ context.Context, before time.Time) (int64, error) {
	s.reclaimedAt = before
	return 0, nil
}
func (s *processingRepoStub) FailProcessing(_ context.Context, id uuid.UUID, attempts int, next time.Time, _ string) error {
	s.failedID, s.failedAttempts = id, attempts
	s.failedDelay = time.Until(next)
	return nil
}
func (s *processingRepoStub) ClaimProtocolAttachmentRetry(context.Context) (*meetingdom.Meeting, error) {
	return s.attachment, nil
}
func (s *processingRepoStub) ReclaimStaleProtocolAttachment(_ context.Context, before time.Time) (int64, error) {
	s.attachmentReclaimedAt = before
	return 0, nil
}
func (s *processingRepoStub) DeferProtocolAttachment(_ context.Context, id uuid.UUID, next time.Time) error {
	s.deferredID = id
	s.deferredDelay = time.Until(next)
	return nil
}

type processorStub struct {
	err   error
	calls int
}

func (s *processorStub) Process(context.Context, *meetingdom.Meeting) error {
	s.calls++
	return s.err
}

type attacherStub struct {
	err   error
	calls int
	id    uuid.UUID
}

func (s *attacherStub) RetryProtocolAttachment(_ context.Context, id uuid.UUID) error {
	s.calls++
	s.id = id
	return s.err
}

func TestMeetingProcessingWorkerReclaimsAndRetries(t *testing.T) {
	id := uuid.New()
	repo := &processingRepoStub{meeting: &meetingdom.Meeting{ID: id, ProcessingAttempts: 2}}
	processor := &processorStub{err: errors.New("provider unavailable")}
	worker := NewMeetingProcessingWorker(repo, processor, nil, discardLogger()).WithStaleAfter(10 * time.Minute)

	worker.runIteration(context.Background())

	if processor.calls != 1 || repo.failedID != id || repo.failedAttempts != 2 {
		t.Fatalf("processing failure was not recorded: calls=%d id=%s attempts=%d", processor.calls, repo.failedID, repo.failedAttempts)
	}
	if repo.failedDelay < 4*time.Minute || repo.failedDelay > 6*time.Minute {
		t.Fatalf("second retry delay = %s, want about 5m", repo.failedDelay)
	}
	if time.Since(repo.reclaimedAt) < 9*time.Minute || time.Since(repo.reclaimedAt) > 11*time.Minute {
		t.Fatalf("stale cutoff = %s, want about 10m ago", repo.reclaimedAt)
	}
}

func TestMeetingProcessingWorkerDefersAttachmentFailure(t *testing.T) {
	id := uuid.New()
	repo := &processingRepoStub{attachment: &meetingdom.Meeting{ID: id}}
	attacher := &attacherStub{err: errors.New("temporary task failure")}
	worker := NewMeetingProcessingWorker(repo, &processorStub{}, attacher, discardLogger())

	worker.runIteration(context.Background())

	if attacher.calls != 1 || attacher.id != id || repo.deferredID != id {
		t.Fatalf("attachment retry mismatch: calls=%d id=%s deferred=%s", attacher.calls, attacher.id, repo.deferredID)
	}
	if repo.deferredDelay < 4*time.Minute || repo.deferredDelay > 6*time.Minute {
		t.Fatalf("attachment retry delay = %s, want about 5m", repo.deferredDelay)
	}
	if repo.attachmentReclaimedAt.IsZero() {
		t.Fatal("stale protocol attachments were not reclaimed")
	}
}

type retentionRepoStub struct {
	batches  [][]*meetingdom.Meeting
	before   time.Time
	limit    int
	deleted  []uuid.UUID
	released uuid.UUID
	expired  []uuid.UUID
}

func (s *retentionRepoStub) ClaimExpiredAudio(_ context.Context, before time.Time, limit int) ([]*meetingdom.Meeting, error) {
	s.before, s.limit = before, limit
	if len(s.batches) == 0 {
		return nil, nil
	}
	batch := s.batches[0]
	s.batches = s.batches[1:]
	return batch, nil
}
func (s *retentionRepoStub) ReleaseAudioRetention(_ context.Context, id uuid.UUID) error {
	s.released = id
	return nil
}
func (s *retentionRepoStub) ReclaimStaleAudioRetention(context.Context, time.Time) (int64, error) {
	return 0, nil
}
func (s *retentionRepoStub) MarkAudioExpired(_ context.Context, id uuid.UUID) error {
	s.expired = append(s.expired, id)
	return nil
}

type artifactDeleterStub struct {
	err    error
	fileID uuid.UUID
}

func (s *artifactDeleterStub) DeleteExistingObject(_ context.Context, id uuid.UUID) error {
	s.fileID = id
	return s.err
}

func TestMeetingRetentionWorkerDeletesOnlyExpiredAudio(t *testing.T) {
	meetingID, fileID := uuid.New(), uuid.New()
	repo := &retentionRepoStub{batches: [][]*meetingdom.Meeting{{{ID: meetingID, RecordingFileID: &fileID}}}}
	artifacts := &artifactDeleterStub{}
	worker := NewMeetingRetentionWorker(repo, artifacts, 30*24*time.Hour, discardLogger())

	if err := worker.runPass(context.Background()); err != nil {
		t.Fatalf("runPass: %v", err)
	}
	if artifacts.fileID != fileID || len(repo.expired) != 1 || repo.expired[0] != meetingID {
		t.Fatalf("expired audio was not cleaned up: file=%s meetings=%v", artifacts.fileID, repo.expired)
	}
	if repo.limit != meetingRetentionBatchSize || time.Since(repo.before) < 29*24*time.Hour || time.Since(repo.before) > 31*24*time.Hour {
		t.Fatalf("retention query mismatch: limit=%d cutoff=%s", repo.limit, repo.before)
	}
}

func TestMeetingRetentionWorkerReleasesFailedDeletion(t *testing.T) {
	meetingID, fileID := uuid.New(), uuid.New()
	repo := &retentionRepoStub{batches: [][]*meetingdom.Meeting{{{ID: meetingID, RecordingFileID: &fileID}}}}
	worker := NewMeetingRetentionWorker(repo, &artifactDeleterStub{err: errors.New("S3 unavailable")}, time.Hour, discardLogger())

	if err := worker.runPass(context.Background()); err == nil {
		t.Fatal("expected deletion error")
	}
	if repo.released != meetingID || len(repo.expired) != 0 {
		t.Fatalf("failed deletion was not released: released=%s expired=%v", repo.released, repo.expired)
	}
}
