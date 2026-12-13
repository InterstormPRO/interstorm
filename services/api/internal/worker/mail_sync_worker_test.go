package worker

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
)

// fakeMailQueue answers the due list from a fixed page and records the limit and the
// gate the worker asked with, so a test can pin that it uses the row's own schedule
// rather than its own arithmetic.
type fakeMailQueue struct {
	mu    sync.Mutex
	due   []*maildom.Mailbox
	limit int
	now   time.Time
	err   error
}

func (f *fakeMailQueue) ListMailboxesDue(_ context.Context, now time.Time, limit int) ([]*maildom.Mailbox, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now, f.limit = now, limit
	if f.err != nil {
		return nil, f.err
	}
	return f.due, nil
}

// fakeMailSweeper counts the passes and the sweeps, and can be told to block until a
// number of passes are in flight at once — which is the only way to watch the
// concurrency bound rather than hope a timing works out.
type fakeMailSweeper struct {
	mu       sync.Mutex
	synced   []uuid.UUID
	inFlight int
	peak     int
	// want is how many passes Sync waits for before letting any of them finish; zero
	// means "return at once".
	want    int
	release chan struct{}
	opened  bool
	drained atomic.Int32
	// byID is what one mailbox's pass answers with, so a test can hand back a result and
	// an error together the way the service does.
	byID   map[uuid.UUID]*maildom.SyncResult
	byErr  map[uuid.UUID]error
	drainN int
}

func (f *fakeMailSweeper) Sync(ctx context.Context, id uuid.UUID) (*maildom.SyncResult, error) {
	f.mu.Lock()
	f.synced = append(f.synced, id)
	f.inFlight++
	if f.inFlight > f.peak {
		f.peak = f.inFlight
	}
	if f.want > 0 && f.inFlight >= f.want && !f.opened {
		f.opened = true
		close(f.release)
	}
	release, want := f.release, f.want
	result, resErr := f.byID[id], f.byErr[id]
	f.mu.Unlock()

	if want > 0 {
		// Every pass waits for the others, so the barrier opening at all proves the
		// worker runs them together. Bounded, so a worker that is narrower than asked
		// fails the assertion below instead of hanging the suite.
		select {
		case <-release:
		case <-time.After(2 * time.Second):
		}
	}
	// The slot is given back whether or not this pass waited: peak only means something
	// if a finished pass stops counting.
	f.mu.Lock()
	f.inFlight--
	f.mu.Unlock()
	return result, resErr
}

func (f *fakeMailSweeper) DrainOutbox(context.Context, int) (int, error) {
	f.drained.Add(1)
	return f.drainN, nil
}

func (f *fakeMailSweeper) counts() (synced []uuid.UUID, peak int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]uuid.UUID(nil), f.synced...), f.peak
}

func newMailWorker(t *testing.T, queue mailboxQueue, svc mailSweeper) (*MailSyncWorker, *miniredis.Miniredis) {
	t.Helper()
	mini := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mini.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return NewMailSyncWorker(queue, svc, client, log), mini
}

func mailboxRow() *maildom.Mailbox {
	return &maildom.Mailbox{ID: uuid.New(), Email: uuid.NewString()[:8] + "@example.com"}
}

// TestMailSyncWorkerTickSyncsTheDuePage pins the ordinary round: every due mailbox is
// walked, the queue is swept, and no lock is left behind.
func TestMailSyncWorkerTickSyncsTheDuePage(t *testing.T) {
	due := []*maildom.Mailbox{mailboxRow(), mailboxRow(), mailboxRow()}
	queue := &fakeMailQueue{due: due}
	svc := &fakeMailSweeper{}
	w, mini := newMailWorker(t, queue, svc)

	w.SweepNow(context.Background())

	synced, _ := svc.counts()
	if len(synced) != len(due) {
		t.Fatalf("synced %d mailboxes %+v, want all %d", len(synced), synced, len(due))
	}
	for _, mailbox := range due {
		if !holds(synced, mailbox.ID) {
			t.Fatalf("synced %+v, want %s among them", synced, mailbox.ID)
		}
	}
	if queue.limit != maildom.MaxMailboxSyncPageSize {
		t.Fatalf("page limit = %d, want the domain's %d", queue.limit, maildom.MaxMailboxSyncPageSize)
	}
	if svc.drained.Load() != 1 {
		t.Fatalf("outbox sweeps = %d, want 1", svc.drained.Load())
	}
	// A lock left behind after a finished pass would hold that mailbox out of every later
	// tick until its TTL expired — invisible, and exactly the "no mail arrives" bug.
	for _, key := range mini.Keys() {
		t.Fatalf("lock %q still held after the tick, want every one released", key)
	}
}

// TestMailSyncWorkerSkipsALockedMailbox pins the point of the per-mailbox lock: a peer
// replica that is already walking a folder gets that folder alone.
func TestMailSyncWorkerSkipsALockedMailbox(t *testing.T) {
	due := []*maildom.Mailbox{mailboxRow(), mailboxRow()}
	queue := &fakeMailQueue{due: due}
	svc := &fakeMailSweeper{}
	w, mini := newMailWorker(t, queue, svc)

	held := mailboxLockPrefix + due[0].ID.String()
	if err := mini.Set(held, "1"); err != nil {
		t.Fatalf("seed the peer's lock: %v", err)
	}

	w.SweepNow(context.Background())

	synced, _ := svc.counts()
	if len(synced) != 1 || synced[0] != due[1].ID {
		t.Fatalf("synced %+v, want only the unlocked mailbox", synced)
	}
	// The lock another replica holds must not be deleted by this one.
	if !mini.Exists(held) {
		t.Fatal("the peer's lock was released by the replica that skipped it")
	}
}

// TestMailSyncWorkerSweepsTheQueueOnce pins that the send sweep is single-threaded across
// replicas: two workers ticking at the same moment must mail the queue between them once,
// because a letter delivered twice reaches the client twice.
func TestMailSyncWorkerSweepsTheQueueOnce(t *testing.T) {
	// Two replicas, one Valkey: the whole point of the leader key.
	mini := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mini.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	queue := &fakeMailQueue{}
	first, second := &fakeMailSweeper{}, &fakeMailSweeper{}
	one := NewMailSyncWorker(queue, first, client, log)
	two := NewMailSyncWorker(queue, second, client, log)

	// Hold the leader key the way a replica mid-sweep would.
	if err := mini.Set(outboxLeaderKey, "1"); err != nil {
		t.Fatalf("seed the sweep lock: %v", err)
	}
	one.drain(context.Background())
	if got := first.drained.Load(); got != 0 {
		t.Fatalf("sweeps under a held lock = %d, want none", got)
	}

	mini.Del(outboxLeaderKey)
	one.drain(context.Background())
	two.drain(context.Background())
	if got := first.drained.Load() + second.drained.Load(); got != 2 {
		t.Fatalf("sweeps after the lock was freed = %d, want both replicas back to work", got)
	}
	for _, key := range mini.Keys() {
		t.Fatalf("sweep lock %q outlived its sweep", key)
	}
}

// TestMailSyncWorkerBoundsConcurrency pins the sweep's width: four mailboxes walked by a
// worker allowed two at a time never has three in flight.
func TestMailSyncWorkerBoundsConcurrency(t *testing.T) {
	due := []*maildom.Mailbox{mailboxRow(), mailboxRow(), mailboxRow(), mailboxRow()}
	release := make(chan struct{})
	svc := &fakeMailSweeper{want: 2, release: release}
	w, _ := newMailWorker(t, &fakeMailQueue{due: due}, svc)
	w.WithConcurrency(2)

	w.SweepNow(context.Background())

	synced, peak := svc.counts()
	if len(synced) != len(due) {
		t.Fatalf("synced %d of %d mailboxes", len(synced), len(due))
	}
	if peak != 2 {
		t.Fatalf("peak in-flight passes = %d, want exactly the two the worker was allowed", peak)
	}

	// And the bound holds: a worker allowed one pass at a time never overlaps.
	tight := &fakeMailSweeper{}
	w2, _ := newMailWorker(t, &fakeMailQueue{due: due}, tight)
	w2.WithConcurrency(1)
	w2.SweepNow(context.Background())
	if _, single := tight.counts(); single != 1 {
		t.Fatalf("peak with concurrency 1 = %d, want one pass at a time", single)
	}
}

// TestMailSyncWorkerPassesOnDespiteOneFailure pins that a mailbox which cannot be reached
// does not stop its neighbours: a tenant whose IMAP is having an afternoon is not a
// reason for every other support team to stop receiving mail.
func TestMailSyncWorkerPassesOnDespiteOneFailure(t *testing.T) {
	broken, healthy := mailboxRow(), mailboxRow()
	got := &maildom.SyncResult{MailboxID: healthy.ID, Letters: 3}
	svc := &fakeMailSweeper{
		byID:  map[uuid.UUID]*maildom.SyncResult{healthy.ID: got},
		byErr: map[uuid.UUID]error{broken.ID: errors.New("imap: connection refused")},
	}
	w, _ := newMailWorker(t, &fakeMailQueue{due: []*maildom.Mailbox{broken, healthy}}, svc)

	w.SweepNow(context.Background())

	synced, _ := svc.counts()
	if len(synced) != 2 {
		t.Fatalf("synced %+v, want both mailboxes tried", synced)
	}
}

// TestMailSyncWorkerBoundsEachPass pins the per-pass deadline: the provider holds the
// connection, not the worker.
func TestMailSyncWorkerBoundsEachPass(t *testing.T) {
	mailbox := mailboxRow()
	var hadDeadline atomic.Bool
	svc := &deadlineCheckingSweeper{mailbox: mailbox.ID, seen: &hadDeadline}
	w, _ := newMailWorker(t, &fakeMailQueue{due: []*maildom.Mailbox{mailbox}}, svc)

	w.SweepNow(context.Background())

	if !hadDeadline.Load() {
		t.Fatal("a pass ran without a deadline, want it bounded by mailPassTimeout")
	}
}

// deadlineCheckingSweeper records whether the pass context carried a deadline.
type deadlineCheckingSweeper struct {
	mailbox uuid.UUID
	seen    *atomic.Bool
}

func (f *deadlineCheckingSweeper) Sync(ctx context.Context, id uuid.UUID) (*maildom.SyncResult, error) {
	if id == f.mailbox {
		_, ok := ctx.Deadline()
		f.seen.CompareAndSwap(false, ok)
	}
	return &maildom.SyncResult{MailboxID: id}, nil
}

func (f *deadlineCheckingSweeper) DrainOutbox(context.Context, int) (int, error) { return 0, nil }

// TestMailSyncWorkerStartStop runs the real loop on a short cadence and stops it, which is
// the only way to cover the goroutine that a tick-level test never enters.
func TestMailSyncWorkerStartStop(t *testing.T) {
	svc := &fakeMailSweeper{}
	w, _ := newMailWorker(t, &fakeMailQueue{due: []*maildom.Mailbox{mailboxRow()}}, svc)
	w.WithInterval(10 * time.Millisecond)

	w.Start(context.Background())
	time.Sleep(60 * time.Millisecond)
	w.Stop()

	synced, _ := svc.counts()
	if len(synced) == 0 {
		t.Fatal("no pass ran, want the ticker to drive the sweep")
	}
	// Stop must not leave the loop running: a second tick after it returned would add work.
	after := len(synced)
	time.Sleep(40 * time.Millisecond)
	if later, _ := svc.counts(); len(later) != after {
		t.Fatalf("the sweep kept running after Stop: %d passes then %d", after, len(later))
	}
}

// TestMailSyncWorkerStopsWithTheAppContext pins that cancelling the application's context
// ends the worker too, not only its own Stop.
func TestMailSyncWorkerStopsWithTheAppContext(t *testing.T) {
	svc := &fakeMailSweeper{}
	w, _ := newMailWorker(t, &fakeMailQueue{due: []*maildom.Mailbox{mailboxRow()}}, svc)
	w.WithInterval(10 * time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	w.Start(ctx)
	time.Sleep(30 * time.Millisecond)
	cancel()

	select {
	case <-w.doneCh:
	case <-time.After(2 * time.Second):
		t.Fatal("the worker outlived the application context")
	}
	// Stop on top of a cancelled context must not block on a channel nobody closes.
	w.Stop()
}

func holds(list []uuid.UUID, want uuid.UUID) bool {
	for _, id := range list {
		if id == want {
			return true
		}
	}
	return false
}
