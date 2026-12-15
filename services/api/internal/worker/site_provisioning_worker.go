package worker

import (
	"context"
	"log/slog"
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
type SiteProvisioningWorker struct {
	repo        sitedom.Repository
	provisioner siteProvisioner
	interval    time.Duration
	staleAfter  time.Duration
	log         *slog.Logger
	stopCh      chan struct{}
	doneCh      chan struct{}
}

// NewSiteProvisioningWorker returns a worker over the site repository and
// the provisioning pass.
func NewSiteProvisioningWorker(repo sitedom.Repository, provisioner siteProvisioner, log *slog.Logger) *SiteProvisioningWorker {
	return &SiteProvisioningWorker{
		repo:        repo,
		provisioner: provisioner,
		interval:    siteProvisionPollInterval,
		staleAfter:  siteProvisionStaleAfter,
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

// Start begins polling in a background goroutine.
func (w *SiteProvisioningWorker) Start(ctx context.Context) {
	go w.run(ctx)
}

// Stop cancels the in-flight provision (if any) and waits for the goroutine
// to exit. A provision interrupted here leaves the site in provisioning;
// the claim statement's stale branch reclaims it once the lease is older
// than the reclaim window — every provisioning step is idempotent against a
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

	w.log.Info("site provisioning worker: started", "interval", w.interval)
	for {
		select {
		case <-ctx.Done():
			w.log.Info("site provisioning worker: stopping")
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
