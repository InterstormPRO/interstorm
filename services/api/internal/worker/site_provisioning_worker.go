package worker

import (
	"context"
	"log/slog"
	"sync"
	"time"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// siteProvisionPollInterval is how often an idle worker asks for a site to
// provision. One indexed claim per tick; five seconds keeps a freshly
// created site's "creating" state short without busy-polling.
const siteProvisionPollInterval = 5 * time.Second

// siteProvisionStaleAfter is when a site stuck in provisioning is assumed
// to belong to a worker that died (a crash, a kill during deploy). Fifteen
// minutes is well beyond a healthy provision — scaffolding is one npm
// create-astro run plus a push, and the only long wait inside is the
// environment's own container start (itself capped at ten minutes).
const siteProvisionStaleAfter = 15 * time.Minute

// siteImportStaleAfter is how long an import row may sit in pending/running
// without its row moving before the worker declares the pass dead. It has to
// clear a legitimate pass's own budget (sitesvc.importPassTimeout, 30 minutes)
// plus the slack a slow page inside it can spend, or the sweep would fail an
// import that is still working — which is exactly the wrong outcome, since the
// pages already written stay written while the row now claims nothing did.
const siteImportStaleAfter = 45 * time.Minute

// siteImportStartupGrace is the same threshold for the very first sweep, run
// before this worker claims anything: an API process that restarted seconds
// ago cannot possibly have a live pass older than this, so the sweep settles
// leftovers from the previous process rather than a sibling replica's active
// one — see FailStaleSiteImports' own doc comment on why only a sweep can
// settle them.
const siteImportStartupGrace = 2 * time.Minute

// siteImportStaleMessage is what a reclaimed row says. Named because the import
// history shows this column verbatim, and "failed" alone tells a user nothing
// about whether their pages were lost or whether to retry.
const siteImportStaleMessage = "import was interrupted (API restart or time budget exceeded); run the import again"

// siteImportSweepInterval is how often the steady-state loop repeats the sweep,
// independent of how fast that loop is lapsing: the reclaim window itself is
// tens of minutes, so sweeping more often than this buys only latency nobody is
// measuring, while the statement costs a write on every lap.
const siteImportSweepInterval = 30 * time.Second

// siteProvisionConcurrency is how many sites one API replica scaffolds at the
// same time. A provision is almost entirely waiting — an environment container
// starting, then npm create-astro and a push inside it — so one site per replica
// meant a user who created three sites watched the third queue behind two waits
// that add up to minutes each. Three is deliberately modest: every provision holds
// a database transaction open in its ledger writes and a full environment
// lifecycle, and the claim is per row, so more parallelism buys the third site
// nothing it was not going to get and only deepens the pile of npm processes on
// the host.
const siteProvisionConcurrency = 3

// siteProvisionQueue is the worker's view of the site repository — the two
// statements its loop runs, and nothing more. Narrowed deliberately, the same
// way siteProvisioner below is: *postgres.SiteRepository satisfies it as-is, and
// the loop's own behavior (claim, lease reclaim, import sweep) then needs a
// two-method fake to test rather than the whole sitedom.Repository surface.
type siteProvisionQueue interface {
	ClaimSiteForProvisioning(ctx context.Context, staleAfter time.Duration) (*sitedom.Site, error)
	FailStaleSiteImports(ctx context.Context, updatedBefore time.Time, message string) (int64, error)
}

// siteProvisioner is the one-method view of sitesvc.Provisioner the worker
// needs — it owns the terminal status transitions (StatusReady/StatusError
// with ErrorMessage), so the worker itself only claims and logs.
type siteProvisioner interface {
	Provision(ctx context.Context, site *sitedom.Site) error
}

// SiteProvisioningWorker drains sites awaiting provisioning. There is no
// separate queue: sites.status IS the queue, and ClaimSiteForProvisioning
// takes one row atomically with FOR UPDATE SKIP LOCKED, so every API replica
// can run this worker without coordination and no site is provisioned twice.
// Inside one replica it runs a small pool of claim loops, so the second and
// third site a user creates provision at the same time as the first instead of
// queueing behind a container start and an npm install.
type SiteProvisioningWorker struct {
	repo        siteProvisionQueue
	provisioner siteProvisioner
	interval    time.Duration
	staleAfter  time.Duration
	// importSweep is siteImportSweepInterval, held as a field only so a test can
	// make the loop repeat its sweep without waiting half a minute for it.
	importSweep time.Duration
	// concurrency is siteProvisionConcurrency: how many claim loops run at once.
	concurrency int
	log         *slog.Logger
	stopCh      chan struct{}
	doneCh      chan struct{}
}

// NewSiteProvisioningWorker returns a worker over the site repository and
// the provisioning pass. The repository is taken through the loop's own narrow
// view, so a caller holding a full sitedom.Repository still satisfies it.
func NewSiteProvisioningWorker(repo siteProvisionQueue, provisioner siteProvisioner, log *slog.Logger) *SiteProvisioningWorker {
	return &SiteProvisioningWorker{
		repo:        repo,
		provisioner: provisioner,
		interval:    siteProvisionPollInterval,
		staleAfter:  siteProvisionStaleAfter,
		importSweep: siteImportSweepInterval,
		concurrency: siteProvisionConcurrency,
		log:         log,
		stopCh:      make(chan struct{}),
		doneCh:      make(chan struct{}),
	}
}

// WithInterval overrides the idle poll interval (tests only).
func (w *SiteProvisioningWorker) WithInterval(d time.Duration) *SiteProvisioningWorker {
	w.interval = d
	return w
}

// WithStaleAfter overrides how long a provisioning lease may stay untouched
// before it is reclaimed (tests only).
func (w *SiteProvisioningWorker) WithStaleAfter(d time.Duration) *SiteProvisioningWorker {
	w.staleAfter = d
	return w
}

// WithImportSweepInterval overrides how often the loop repeats the interrupted-
// import sweep (tests only).
func (w *SiteProvisioningWorker) WithImportSweepInterval(d time.Duration) *SiteProvisioningWorker {
	w.importSweep = d
	return w
}

// WithConcurrency overrides how many sites are provisioned at the same time
// (tests only).
func (w *SiteProvisioningWorker) WithConcurrency(n int) *SiteProvisioningWorker {
	w.concurrency = n
	return w
}

// Start begins the provisioning pool in a background goroutine: concurrency
// claim loops plus the interrupted-import sweep, all under one stop signal.
func (w *SiteProvisioningWorker) Start(ctx context.Context) {
	go w.run(ctx)
}

// Stop cancels the in-flight provisions (however many there are) and waits for
// every claim loop to return. A provision interrupted here leaves the site in
// provisioning; the claim statement's stale branch reclaims it once the lease is
// older than the reclaim window — every provisioning step is idempotent against a
// half-finished workspace, so re-running it is safe.
func (w *SiteProvisioningWorker) Stop() {
	close(w.stopCh)
	<-w.doneCh
}

func (w *SiteProvisioningWorker) run(ctx context.Context) {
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

	// The field is set from a constant, so a caller can only make it nonsensical
	// through WithConcurrency; a pool of zero would silently stop provisioning.
	workers := w.concurrency
	if workers < 1 {
		workers = 1
	}
	w.log.Info("site provisioning worker: started",
		"interval", w.interval, "concurrency", workers)
	// First, settle whatever the previous process left mid-import: this worker
	// has no way to know its predecessor died, but the rows it left behind are
	// still claiming a pass is running.
	w.reclaimStaleImports(ctx, siteImportStartupGrace, "startup")

	// The sites are drained by a pool. Claiming is one indexed statement with
	// FOR UPDATE SKIP LOCKED, so the loops cannot take the same row — here or
	// across API replicas — and a provision that finishes early starts the next
	// site without waiting for a tick.
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w.drain(ctx)
		}()
	}

	// The import sweep runs on its own clock instead of inside the claim loop,
	// which is now a loop with no idle time in it: sweeping per lap would turn a
	// provisioning backlog into write traffic on a table nobody here is waiting on,
	// and repeating the same statement from three drains would only triple it.
	sweepEvery := w.importSweep
	if sweepEvery <= 0 {
		sweepEvery = siteImportSweepInterval
	}
	ticker := time.NewTicker(sweepEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			w.log.Info("site provisioning worker: stopping")
			// Stop waits for this: a provision interrupted mid-push is reclaimable,
			// but a process that exits while its goroutine still holds the HTTP
			// client is the thing that produces half-written repositories.
			wg.Wait()
			return
		case <-ticker.C:
			w.reclaimStaleImports(ctx, siteImportStaleAfter, "tick")
		}
	}
}

// drain is one worker's share of the queue: claim, provision, claim again
// immediately. It sleeps only when there was nothing to do or the claim itself
// failed, which is what keeps a backlog moving at full speed while an idle pool
// still costs one statement per poll interval.
func (w *SiteProvisioningWorker) drain(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		site, err := w.repo.ClaimSiteForProvisioning(ctx, w.staleAfter)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			w.log.Error("site provisioning worker: claim site", "error", err)
			if !w.sleep(ctx) {
				return
			}
			continue
		}
		if site == nil {
			if !w.sleep(ctx) {
				return
			}
			continue
		}

		// Provision owns the terminal status: a failure it returns has
		// already landed the site on StatusError with its message —
		// logging here is for the operator, not for the site's state.
		if err := w.provisioner.Provision(ctx, site); err != nil {
			if ctx.Err() != nil {
				return
			}
			w.log.Error("site provisioning worker: provision failed",
				"site_id", site.ID, "project_id", site.ProjectID, "slug", site.Slug, "error", err)
			continue
		}
		w.log.Info("site provisioning worker: site ready", "site_id", site.ID, "slug", site.Slug)
	}
}

// sleep waits one poll interval and reports whether the worker should keep
// running.
func (w *SiteProvisioningWorker) sleep(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-w.stopCh:
		return false
	case <-time.After(w.interval):
		return true
	}
}

// reclaimStaleImports settles the import rows whose pass can no longer exist and
// logs only what it actually moved: a loop that writes a line every five seconds
// forever is noise, and the count is the only part an operator needs. A failure
// is never fatal — the sweep is a janitor, and the next tick tries again.
func (w *SiteProvisioningWorker) reclaimStaleImports(ctx context.Context, grace time.Duration, reason string) {
	n, err := w.repo.FailStaleSiteImports(ctx, time.Now().Add(-grace), siteImportStaleMessage)
	if err != nil {
		if ctx.Err() == nil {
			w.log.Error("site provisioning worker: could not reclaim interrupted imports",
				"reason", reason, "error", err)
		}
		return
	}
	if n > 0 {
		w.log.Info("site provisioning worker: reclaimed interrupted imports",
			"count", n, "reason", reason, "grace", grace.String())
	}
}
