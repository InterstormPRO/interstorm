package worker

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	meetingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/meeting"
)

type protocolRepoStub struct {
	meeting     *meetingdom.Meeting
	claimErr    error
	reclaimedAt time.Time
	failedID    uuid.UUID
	failedCause string
}

func (s *protocolRepoStub) ClaimProtocolGeneration(context.Context) (*meetingdom.Meeting, error) {
	return s.meeting, s.claimErr
}
func (s *protocolRepoStub) ReclaimStaleProtocolGeneration(_ context.Context, before time.Time) (int64, error) {
	s.reclaimedAt = before
	return 0, nil
}
func (s *protocolRepoStub) FailProtocolGeneration(_ context.Context, id uuid.UUID, reason string) error {
	s.failedID, s.failedCause = id, reason
	return nil
}

type protocolGeneratorStub struct {
	err   error
	calls int
	id    uuid.UUID
}

func (s *protocolGeneratorStub) GenerateProtocol(_ context.Context, meeting *meetingdom.Meeting) error {
	s.calls++
	s.id = meeting.ID
	return s.err
}

func TestMeetingProtocolWorkerClaimsAndGenerates(t *testing.T) {
	id := uuid.New()
	repo := &protocolRepoStub{meeting: &meetingdom.Meeting{ID: id, ProtocolGenerationStatus: meetingdom.ProtocolGenerationRunning}}
	generator := &protocolGeneratorStub{}
	worker := NewMeetingProtocolWorker(repo, generator, discardLogger()).WithStaleAfter(30 * time.Minute)

	worker.runIteration(context.Background())

	if generator.calls != 1 || generator.id != id {
		t.Fatalf("generator calls = %d id = %s, want one call for %s", generator.calls, generator.id, id)
	}
	if repo.failedID != uuid.Nil {
		t.Fatalf("a successful generation was recorded as failed: %s", repo.failedCause)
	}
	if time.Since(repo.reclaimedAt) < 29*time.Minute || time.Since(repo.reclaimedAt) > 31*time.Minute {
		t.Fatalf("stale cutoff = %s, want about 30m ago", repo.reclaimedAt)
	}
}

func TestMeetingProtocolWorkerRecordsAFailure(t *testing.T) {
	id := uuid.New()
	repo := &protocolRepoStub{meeting: &meetingdom.Meeting{ID: id}}
	generator := &protocolGeneratorStub{err: errors.New("llm: provider returned 500")}
	worker := NewMeetingProtocolWorker(repo, generator, discardLogger())

	worker.runIteration(context.Background())

	if repo.failedID != id {
		t.Fatalf("failed meeting = %s, want %s", repo.failedID, id)
	}
	if !strings.Contains(repo.failedCause, "provider returned 500") {
		t.Fatalf("failure reason = %q, want the generator error", repo.failedCause)
	}
}

func TestMeetingProtocolWorkerBoundsTheFailureReason(t *testing.T) {
	repo := &protocolRepoStub{meeting: &meetingdom.Meeting{ID: uuid.New()}}
	generator := &protocolGeneratorStub{err: errors.New(strings.Repeat("x", 3000))}
	worker := NewMeetingProtocolWorker(repo, generator, discardLogger())

	worker.runIteration(context.Background())

	if len(repo.failedCause) != 2000 {
		t.Fatalf("reason length = %d, want it bounded to 2000", len(repo.failedCause))
	}
}

func TestMeetingProtocolWorkerIdlesOnAnEmptyQueue(t *testing.T) {
	repo := &protocolRepoStub{}
	generator := &protocolGeneratorStub{}
	worker := NewMeetingProtocolWorker(repo, generator, discardLogger())

	worker.runIteration(context.Background())

	if generator.calls != 0 {
		t.Fatalf("generator calls = %d, want none for an empty queue", generator.calls)
	}
	if repo.failedID != uuid.Nil {
		t.Fatal("an empty queue recorded a failure")
	}
}
