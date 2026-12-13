package worker

// Task 4.6's periodic passes. Three cadences, one worker:
//
//   - the project mirror, every half minute: the customer's acceptance is that
//     a document edited in Interstorm PRO has its new chunks searchable within a minute,
//     and thirty seconds plus the ingest worker's two-second poll leaves room
//     for an embedding call;
//   - the web refresh scan, every minute: it only asks kb-db which pages are
//     due (an indexed lookup), while a page's own period is a day;
//   - the reconcile pass, every ten minutes: it is a handful of queries and
//     usually deletes nothing.
//
// Each cadence takes its own Redis leader lock, the way CronScheduler does, so
// three API replicas perform one pass between them rather than three
// simultaneous ones. Per-cadence keys rather than one shared key: the mirror
// pass finishing early must not let the reconcile pass run twice.

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/redis/go-redis/v9"

	knowledgedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/knowledge"
)

// Cadence defaults. See the file comment for why each number is what it is.
const (
	kbMirrorInterval    = 30 * time.Second
	kbWebRefreshScan    = time.Minute
	kbReconcileInterval = 10 * time.Minute
)

// Leader-lock keys. Shared by every replica of the same deployment.
const (
	kbMirrorLeaderKey     = "knowledge:sync:mirror:leader"
	kbWebRefreshLeaderKey = "knowledge:sync:web:leader"
	kbReconcileLeaderKey  = "knowledge:sync:reconcile:leader"
)

// knowledgeSyncService is the part of the knowledge service these passes use.
type knowledgeSyncService interface {
	SyncProjectDocuments(ctx context.Context) error
	RefreshWebSources(ctx context.Context) error
	RunReconcile(ctx context.Context) (*knowledgedom.ReconcileRun, error)
}

// knowledgeSyncJob is one cadence. Keeping them in a slice rather than three
// fields means the run loop is written once and a fourth pass would need no
// new plumbing.
type knowledgeSyncJob struct {
	name     string
	key      string
	interval time.Duration
	run      func(context.Context) error
}

// KnowledgeSyncWorker runs the mirror, web-refresh and reconcile passes.
type KnowledgeSyncWorker struct {
	client *redis.Client
	svc    knowledgeSyncService
	log    *slog.Logger
	// mirror and refreshScan are the intervals the jobs are built from; they
	// are fields so tests can shorten them.
	mirror      time.Duration
	refreshScan time.Duration
	reconcile   time.Duration
	leaderKey   func(name string) string
	stopCh      chan struct{}
	doneCh      chan struct{}
}

// NewKnowledgeSyncWorker returns a worker over the knowledge service.
func NewKnowledgeSyncWorker(client *redis.Client, svc knowledgeSyncService, log *slog.Logger) *KnowledgeSyncWorker {
	return &KnowledgeSyncWorker{
		client:      client,
		svc:         svc,
		log:         log,
		mirror:      kbMirrorInterval,
		refreshScan: kbWebRefreshScan,
		reconcile:   kbReconcileInterval,
		leaderKey:   func(name string) string { return name },
		stopCh:      make(chan struct{}),
		doneCh:      make(chan struct{}),
	}
}

// WithMirrorInterval overrides the project-mirror cadence. Production sets it
// from KB_SYNC_INTERVAL; tests shorten it.
func (w *KnowledgeSyncWorker) WithMirrorInterval(d time.Duration) *KnowledgeSyncWorker {
	if d > 0 {
		w.mirror = d
	}
	return w
}

// WithRefreshScanInterval overrides how often kb-db is asked which pages are
// due (tests only; the scan is cheap, the page period is what matters).
func (w *KnowledgeSyncWorker) WithRefreshScanInterval(d time.Duration) *KnowledgeSyncWorker {
	if d > 0 {
		w.refreshScan = d
	}
	return w
}

// WithReconcileInterval overrides the reconcile cadence (tests only).
func (w *KnowledgeSyncWorker) WithReconcileInterval(d time.Duration) *KnowledgeSyncWorker {
	if d > 0 {
		w.reconcile = d
	}
	return w
}

// WithLeaderKeyPrefix namespaces the leader locks. Production has no reason to
// call this; e2e tests share one Redis instance across specs and would
// otherwise contend with each other's locks (see CronScheduler.WithLeaderKey).
func (w *KnowledgeSyncWorker) WithLeaderKeyPrefix(prefix string) *KnowledgeSyncWorker {
	w.leaderKey = func(name string) string { return prefix + name }
	return w
}

// Start begins the three cadences in background goroutines.
func (w *KnowledgeSyncWorker) Start() {
	go w.run()
}

// Stop signals every cadence to stop and waits for them to exit. A pass
// interrupted here is safe to abandon: the mirror is idempotent and a
// reconcile run left "running" is settled by the next pass's StartReconcileRun.
func (w *KnowledgeSyncWorker) Stop() {
	close(w.stopCh)
	<-w.doneCh
}

// SyncTick runs the project mirror once, under its leader lock. Exported so a
// test can drive one pass without waiting for the cadence.
func (w *KnowledgeSyncWorker) SyncTick(ctx context.Context) {
	w.tick(ctx, knowledgeSyncJob{name: "mirror", key: kbMirrorLeaderKey, run: w.svc.SyncProjectDocuments})
}

// WebRefreshTick runs one refresh scan under its leader lock.
func (w *KnowledgeSyncWorker) WebRefreshTick(ctx context.Context) {
	w.tick(ctx, knowledgeSyncJob{name: "web refresh", key: kbWebRefreshLeaderKey, run: w.svc.RefreshWebSources})
}

// ReconcileTick runs one reconcile pass under its leader lock.
func (w *KnowledgeSyncWorker) ReconcileTick(ctx context.Context) {
	w.tick(ctx, knowledgeSyncJob{name: "reconcile", key: kbReconcileLeaderKey, run: w.reconcileRun})
}

// reconcileRun adapts RunReconcile to the job signature and logs its report:
// a pass that found something is worth a warning line even though it
// succeeded — that is the "discrepancy report" the task asks for, and the
// admin screen reads the same row from kb_reconcile_runs.
func (w *KnowledgeSyncWorker) reconcileRun(ctx context.Context) error {
	run, err := w.svc.RunReconcile(ctx)
	if run != nil {
		attrs := []any{
			"run_id", run.ID, "status", run.Status,
			"orphan_bindings", run.OrphanBindings,
			"orphan_documents", run.OrphanDocuments,
			"stale_base_links", run.StaleBaseLinks,
		}
		switch {
		case err != nil:
			w.log.Error("knowledge sync worker: reconcile failed", append(attrs, "error", err)...)
		case run.HasFindings():
			w.log.Warn("knowledge sync worker: reconcile removed orphans", append(attrs,
				"agent_ids", run.Detail.AgentIDs,
				"document_ids", run.Detail.DocumentIDs,
				"kb_ids", run.Detail.KnowledgeBaseIDs)...)
		default:
			w.log.Debug("knowledge sync worker: reconcile found nothing", attrs...)
		}
	}
	return err
}

// jobs returns the cadences as the run loop sees them.
func (w *KnowledgeSyncWorker) jobs() []knowledgeSyncJob {
	return []knowledgeSyncJob{
		{name: "mirror", key: kbMirrorLeaderKey, interval: w.mirror, run: w.svc.SyncProjectDocuments},
		{name: "web refresh", key: kbWebRefreshLeaderKey, interval: w.refreshScan, run: w.svc.RefreshWebSources},
		{name: "reconcile", key: kbReconcileLeaderKey, interval: w.reconcile, run: w.reconcileRun},
	}
}

func (w *KnowledgeSyncWorker) run() {
	defer close(w.doneCh)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-w.stopCh:
			cancel()
		case <-ctx.Done():
		}
	}()

	jobs := w.jobs()
	finished := make(chan struct{}, len(jobs))
	for _, job := range jobs {
		go w.loop(ctx, job, finished)
	}
	w.log.Info("knowledge sync worker: started",
		"mirror_interval", w.mirror, "web_scan_interval", w.refreshScan, "reconcile_interval", w.reconcile)

	for range jobs {
		<-finished
	}
	w.log.Info("knowledge sync worker: stopped")
}

func (w *KnowledgeSyncWorker) loop(ctx context.Context, job knowledgeSyncJob, finished chan<- struct{}) {
	defer func() { finished <- struct{}{} }()
	ticker := time.NewTicker(job.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.tick(ctx, job)
		}
	}
}

// tick takes the job's leader lock and runs it. The lock's TTL is two
// intervals so a replica that dies mid-pass does not wedge the cadence, and it
// is released as soon as the pass ends so the next one is not blocked (the
// same reasoning as CronScheduler.tick).
func (w *KnowledgeSyncWorker) tick(ctx context.Context, job knowledgeSyncJob) {
	key := w.leaderKey(job.key)
	ttl := job.interval * 2
	if ttl <= 0 {
		ttl = time.Minute
	}
	err := w.client.SetArgs(ctx, key, "1", redis.SetArgs{TTL: ttl, Mode: "NX"}).Err()
	if errors.Is(err, redis.Nil) {
		return // another replica is running this pass
	}
	if err != nil {
		w.log.Warn("knowledge sync worker: leader lock error", "job", job.name, "err", err)
		return
	}
	defer func() {
		if delErr := w.client.Del(ctx, key).Err(); delErr != nil {
			w.log.Warn("knowledge sync worker: release leader lock", "job", job.name, "err", delErr)
		}
	}()

	if err := job.run(ctx); err != nil && ctx.Err() == nil {
		// Only the reconcile pass logs its own failure, with the report; the
		// other two are joined per-base errors and say nothing richer here.
		if job.name != "reconcile" {
			w.log.Error("knowledge sync worker: pass failed", "job", job.name, "err", err)
		}
	}
}
