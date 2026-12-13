package worker

// The mail worker: two sweeps on one ticker.
//
//   - the send sweep retries the outbox rows a crash or a refusing provider left behind;
//   - the sync sweep walks every active mailbox whose backoff has passed.
//
// Coordination is per mailbox rather than per tick. Every replica reads the same due
// list, and a second replica dialing the same folder would not merely waste IMAP: two
// walks racing each other can resolve the same arriving letter into two different
// threads, and a request that appears twice on the triage screen is a bug a support
// team has to notice and clean up by hand. A short SETNX per mailbox gives the replicas
// disjoint slices of the page, with nothing to renew or hand over — mailboxes are few,
// independent, and their own row already carries the cursor.
//
// The send sweep is the exception, and it is the one that has to be strict: a queue row
// names no owner, so two replicas sweeping would mail the same letter to the same client
// twice. One leader key covers the sweep, and a lock that cannot be taken stops it.
//
// Lock errors fail closed rather than open. Redis being unreachable stops mail until it
// returns, which is the right trade: the alternative is a silent duplicate-thread or a
// duplicated letter, and neither is visible in a log the way an outage is.

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
)

const (
	// mailSyncInterval is the base cadence: two minutes between looks at a mailbox.
	// A support team's promise is that a client's answer arrives before they open their
	// own mail client, and an IMAP pass over a page of headers is cheap enough to run
	// often. It is a fixed number rather than a knob because the mailbox's own
	// next_attempt_at is what times a retry, so a deployment that wanted it slower
	// would only be delaying healthy mailboxes.
	mailSyncInterval = 120 * time.Second
	// mailSyncConcurrency bounds how many mailboxes one replica walks at once. A pass is
	// waiting on a server rather than on the CPU, and a provider throttles per account,
	// so the limit is about not being the reason Microsoft slows everyone down — and
	// about a first sync of a big mailbox not holding the whole tick.
	mailSyncConcurrency = 4
	// mailPassTimeout bounds one mailbox's pass. maxPagesPerPass pages of headers plus a
	// body fetch per page is minutes of work; a server that stops answering has to stop
	// this pass rather than park a goroutine and a connection forever.
	mailPassTimeout = 5 * time.Minute
	// mailboxLockTTL outlives the pass it protects, plus room for a slow provider. It is
	// the crash net, not the holding period: the lock is released the moment the pass
	// ends, so a replica that dies mid-pass costs its mailbox one TTL of waiting and
	// every other mailbox nothing.
	mailboxLockTTL = mailPassTimeout + 3*time.Minute
	// outboxLeaderKey is the send sweep's single lock, shared by every replica.
	outboxLeaderKey = "mail:outbox:leader"
	// outboxLockTTL is two intervals: a sweep of the page is a handful of SMTP sessions,
	// and a replica that dies during one costs the queue four minutes rather than an hour.
	outboxLockTTL = 2 * mailSyncInterval
	// mailboxLockPrefix namespaces the per-mailbox locks.
	mailboxLockPrefix = "mail:sync:mailbox:"
)

// mailboxQueue is the worker's whole view of the mail repository: the due list. The
// worker never writes a mailbox row — the pass itself records its success or its
// failure, which is what keeps the backoff and the cursor in one place.
type mailboxQueue interface {
	ListMailboxesDue(ctx context.Context, now time.Time, limit int) ([]*maildom.Mailbox, error)
}

// mailSweeper is the part of the mail service the worker drives.
type mailSweeper interface {
	Sync(ctx context.Context, id uuid.UUID) (*maildom.SyncResult, error)
	DrainOutbox(ctx context.Context, limit int) (int, error)
}

// MailSyncWorker runs the two sweeps.
type MailSyncWorker struct {
	queue       mailboxQueue
	svc         mailSweeper
	client      *redis.Client
	interval    time.Duration
	concurrency int
	mailboxes   int
	outbox      int
	passTimeout time.Duration
	lockTTL     time.Duration
	// leaderKey wraps every key this worker takes. Production leaves it identity; e2e
	// tests share one Valkey instance and would otherwise wait on each other's locks.
	leaderKey func(name string) string
	log       *slog.Logger
	stopCh    chan struct{}
	doneCh    chan struct{}
}

// NewMailSyncWorker returns a worker over the mail repository and the mail service.
func NewMailSyncWorker(queue mailboxQueue, svc mailSweeper, client *redis.Client, log *slog.Logger) *MailSyncWorker {
	return &MailSyncWorker{
		queue:       queue,
		svc:         svc,
		client:      client,
		interval:    mailSyncInterval,
		concurrency: mailSyncConcurrency,
		mailboxes:   maildom.MaxMailboxSyncPageSize,
		outbox:      maildom.MaxOutboxPageSize,
		passTimeout: mailPassTimeout,
		lockTTL:     mailboxLockTTL,
		leaderKey:   func(name string) string { return name },
		log:         log,
		stopCh:      make(chan struct{}),
		doneCh:      make(chan struct{}),
	}
}

// WithInterval overrides the cadence (tests only; production has one number for it).
func (w *MailSyncWorker) WithInterval(d time.Duration) *MailSyncWorker {
	if d > 0 {
		w.interval = d
	}
	return w
}

// WithConcurrency overrides how many mailboxes one replica walks at once (tests only).
func (w *MailSyncWorker) WithConcurrency(n int) *MailSyncWorker {
	if n > 0 {
		w.concurrency = n
	}
	return w
}

// WithLeaderKeyPrefix namespaces this worker's locks (tests only — see
// KnowledgeSyncWorker.WithLeaderKeyPrefix for why production never calls it).
func (w *MailSyncWorker) WithLeaderKeyPrefix(prefix string) *MailSyncWorker {
	w.leaderKey = func(name string) string { return prefix + name }
	return w
}

// Start begins ticking in a background goroutine.
func (w *MailSyncWorker) Start(ctx context.Context) {
	go w.run(ctx)
}

// Stop waits for the in-flight tick to finish. A pass interrupted here is safe to
// abandon: the cursor was written after the last page it stored, and an outbox row still
// queued is retried by the next sweep with the same Message-ID, so the client gets one
// letter rather than two.
func (w *MailSyncWorker) Stop() {
	close(w.stopCh)
	<-w.doneCh
}

func (w *MailSyncWorker) run(parent context.Context) {
	defer close(w.doneCh)
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	go func() {
		select {
		case <-w.stopCh:
			cancel()
		case <-ctx.Done():
		}
	}()

	w.log.Info("mail sync worker: started", "interval", w.interval, "concurrency", w.concurrency)
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			w.log.Info("mail sync worker: stopping")
			return
		case <-ticker.C:
			w.tick(ctx)
		}
	}
}

// tick runs one round of both sweeps.
//
// The queue first, and it is not a preference: an SMTP session is seconds, an IMAP pass
// over a mailbox nobody has walked in two years is minutes, and a letter waiting behind
// it would reach the client late for a reason that has nothing to do with the provider.
func (w *MailSyncWorker) tick(ctx context.Context) {
	w.drain(ctx)
	w.sweep(ctx)
}

// SweepNow runs one round on demand. The settings screen's "check" button goes through the
// service rather than here; this exists so a test can drive a tick without waiting on the
// cadence.
func (w *MailSyncWorker) SweepNow(ctx context.Context) {
	w.tick(ctx)
}

// sweep walks the due mailboxes with bounded concurrency.
func (w *MailSyncWorker) sweep(ctx context.Context) {
	mailboxes, err := w.queue.ListMailboxesDue(ctx, time.Now(), w.mailboxes)
	if err != nil {
		if ctx.Err() == nil {
			w.log.Error("mail sync worker: list mailboxes due", "err", err)
		}
		return
	}
	if len(mailboxes) == 0 {
		return
	}

	// The semaphore is taken before the goroutine starts rather than inside it: a page of
	// two hundred mailboxes must not become two hundred goroutines holding two hundred
	// locks, because a lock whose pass has not begun is a mailbox another replica could
	// have synced.
	slots := make(chan struct{}, w.concurrency)
	var wg sync.WaitGroup
	for _, mailbox := range mailboxes {
		if ctx.Err() != nil {
			break
		}
		unlock, ok := w.claim(ctx, mailboxLockPrefix+mailbox.ID.String(), w.lockTTL)
		if !ok {
			continue
		}
		slots <- struct{}{}
		wg.Add(1)
		go func(id uuid.UUID) {
			defer wg.Done()
			defer func() { <-slots }()
			defer unlock()
			w.pass(ctx, id)
		}(mailbox.ID)
	}
	wg.Wait()
}

// pass syncs one mailbox and reports what it stored.
//
// Both a result and an error can arrive: a pass that stored forty letters and then lost
// the connection is a successful sync of forty letters, and the screen has to show the
// reason it stopped. So the result is logged whenever it exists, and the error decides the
// level rather than whether the numbers are worth reading.
func (w *MailSyncWorker) pass(ctx context.Context, id uuid.UUID) {
	passCtx, cancel := context.WithTimeout(ctx, w.passTimeout)
	defer cancel()

	result, err := w.svc.Sync(passCtx, id)
	if result != nil {
		attrs := []any{
			"mailbox_id", id,
			"letters", result.Letters, "threads", result.Threads,
			"reopened", result.Reopened, "pages", result.Pages, "cursor", result.Cursor,
		}
		// Both of these are the pass saying "some of what I stored is incomplete": a
		// mailbox where every letter stays headers-only looks healthy and reads broken,
		// so the count belongs on the line rather than in the row.
		if result.Bodyless > 0 {
			attrs = append(attrs, "bodyless", result.Bodyless)
		}
		if result.Frozen {
			attrs = append(attrs, "frozen", true)
		}
		if err != nil {
			w.log.Warn("mail sync worker: pass stopped", append(attrs, "err", err)...)
			return
		}
		w.log.Info("mail sync worker: pass done", attrs...)
		return
	}
	// A mailbox whose pass could not start at all still says something: it is the one the
	// settings block has to explain, and a line per tick is what an operator greps for.
	if err != nil && ctx.Err() == nil {
		w.log.Warn("mail sync worker: pass failed", "mailbox_id", id, "err", err)
	}
}

// drain retries the queued letters, under the sweep's single lock.
func (w *MailSyncWorker) drain(ctx context.Context) {
	unlock, ok := w.claim(ctx, outboxLeaderKey, outboxLockTTL)
	if !ok {
		return
	}
	defer unlock()

	delivered, err := w.svc.DrainOutbox(ctx, w.outbox)
	if err != nil {
		if ctx.Err() == nil {
			w.log.Error("mail sync worker: drain outbox", "err", err)
		}
		return
	}
	if delivered > 0 {
		w.log.Info("mail sync worker: delivered queued letters", "count", delivered)
	}
}

// claim takes one lock and returns the function that releases it.
//
// The release runs on a context that ignores cancellation: a shutdown mid-pass ends the
// pass, and deleting the key is the one thing worth doing anyway — otherwise every
// mailbox this replica held stays locked for its full TTL across a restart that is
// already finished.
func (w *MailSyncWorker) claim(ctx context.Context, key string, ttl time.Duration) (func(), bool) {
	key = w.leaderKey(key)
	err := w.client.SetArgs(ctx, key, "1", redis.SetArgs{TTL: ttl, Mode: "NX"}).Err()
	if errors.Is(err, redis.Nil) {
		return nil, false // another replica is working on it
	}
	if err != nil {
		if ctx.Err() == nil {
			w.log.Warn("mail sync worker: lock unavailable", "key", key, "err", err)
		}
		return nil, false
	}
	return func() {
		if delErr := w.client.Del(context.WithoutCancel(ctx), key).Err(); delErr != nil {
			w.log.Warn("mail sync worker: release lock", "key", key, "err", delErr)
		}
	}, true
}
