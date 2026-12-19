package worker

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// -------------------------------------------------------------------------
// Fakes
// -------------------------------------------------------------------------

// fakeSiteProvisionQueue records the two statements the loop runs. The claim
// always answers "nothing to do" unless a test hands it a site, so a test can
// observe the loop's own bookkeeping — startup sweep, tick sweep, surviving a
// failed sweep — without a site, an environment or a workspace, and can watch
// how many claim loops are inside the statement at once.
type fakeSiteProvisionQueue struct {
	mu        sync.Mutex
	sweeps    []time.Time
	messages  []string
	claims    int
	inFlight  int
	maxFlight int
	sweepErr  error
	// site, when set, is what every claim hands to the provisioner.
	site *sitedom.Site
	// hold, when set, makes a claim wait inside the statement — the only way to
	// see concurrency from the outside rather than counting finished calls.
	hold chan struct{}
}

func (f *fakeSiteProvisionQueue) ClaimSiteForProvisioning(ctx context.Context, _ time.Duration) (*sitedom.Site, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.claims++
	f.inFlight++
	if f.inFlight > f.maxFlight {
		f.maxFlight = f.inFlight
	}
	hold, site := f.hold, f.site
	f.mu.Unlock()

	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
		}
	}
	f.mu.Lock()
	f.inFlight--
	f.mu.Unlock()
	return site, nil
}

func (f *fakeSiteProvisionQueue) FailStaleSiteImports(_ context.Context, updatedBefore time.Time, message string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sweeps = append(f.sweeps, updatedBefore)
	f.messages = append(f.messages, message)
	if f.sweepErr != nil {
		return 0, f.sweepErr
	}
	return 0, nil
}

func (f *fakeSiteProvisionQueue) snapshot() (sweeps []time.Time, messages []string, claims int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]time.Time(nil), f.sweeps...), append([]string(nil), f.messages...), f.claims
}

// peakClaims is the largest number of claims that were in flight at once.
func (f *fakeSiteProvisionQueue) peakClaims() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.maxFlight
}

// fakeSiteProvisioner only has to be non-nil: with nothing to claim, the loop
// never reaches it.
type fakeSiteProvisioner struct{}

func (fakeSiteProvisioner) Provision(context.Context, *sitedom.Site) error { return nil }

// blockedSiteProvisioner enters a provision and waits to be released, counting
// how many it finished — the Stop() contract a shutdown depends on.
type blockedSiteProvisioner struct {
	entered atomic.Int32
	done    atomic.Int32
	leave   chan struct{}
}

func (p *blockedSiteProvisioner) Provision(_ context.Context, _ *sitedom.Site) error {
	p.entered.Add(1)
	// Ignoring the cancelled context on purpose: the Stop() contract is that the
	// worker waits for a provision that is still running, however long that part
	// of the work takes.
	<-p.leave
	p.done.Add(1)
	return nil
}

// waitSiteLoop polls until the background loop has made the progress a test is
// about to assert on. The loop runs on its own goroutine, so its work is
// observed rather than sequenced.
func waitSiteLoop(t *testing.T, q *fakeSiteProvisionQueue, wantSweeps, wantClaims int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		sweeps, _, claims := q.snapshot()
		if len(sweeps) >= wantSweeps && claims >= wantClaims {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("worker stalled after %d sweep(s) and %d claim(s), want %d sweeps and %d claims",
				len(sweeps), claims, wantSweeps, wantClaims)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// assertSiteSweepWindow checks that a sweep threshold was computed as
// "now minus grace". The window is the whole point of the two constants: a tick
// sweep run under the startup grace would reclaim a pass another replica is
// still writing.
func assertSiteSweepWindow(t *testing.T, label string, threshold time.Time, grace time.Duration) {
	t.Helper()
	gap := time.Since(threshold)
	// Loose on both sides: the loop is asynchronous, but picking the wrong
	// constant misses by tens of minutes, never by seconds.
	if gap < grace-30*time.Second || gap > grace+30*time.Second {
		t.Fatalf("%s sweep threshold is %s in the past, want about %s", label, gap.Round(time.Second), grace)
	}
}

// -------------------------------------------------------------------------
// Interrupted-import reclaim
// -------------------------------------------------------------------------

func TestSiteProvisioningWorkerReclaimsStaleImports(t *testing.T) {
	q := &fakeSiteProvisionQueue{}
	w := NewSiteProvisioningWorker(q, fakeSiteProvisioner{}, discardLogger()).
		WithInterval(time.Millisecond).
		WithImportSweepInterval(time.Millisecond)
	w.Start(context.Background())
	defer w.Stop()

	waitSiteLoop(t, q, 2, 2)
	sweeps, messages, _ := q.snapshot()

	// The first sweep runs before this process claims anything, to settle the
	// rows its predecessor left mid-pass: a short grace is safe, because nothing
	// in this process could have written a live row two minutes ago.
	assertSiteSweepWindow(t, "startup", sweeps[0], siteImportStartupGrace)
	// Every later sweep shares the database with passes that may still be running
	// (this replica's own goroutine included), so it uses the full stale window.
	assertSiteSweepWindow(t, "tick", sweeps[1], siteImportStaleAfter)
	if !sweeps[1].Before(sweeps[0]) {
		t.Fatalf("tick threshold %v is not older than startup threshold %v", sweeps[1], sweeps[0])
	}
	// The history UI shows this string verbatim in place of a bare "failed".
	for i, msg := range messages {
		if msg != siteImportStaleMessage {
			t.Fatalf("sweep %d message = %q, want %q", i, msg, siteImportStaleMessage)
		}
	}
}

// TestSiteProvisioningWorkerSweepFailureIsNotFatal pins the janitor rule: a
// failed sweep is logged and retried on the next window, never allowed to stop
// the loop that provisions sites.
func TestSiteProvisioningWorkerSweepFailureIsNotFatal(t *testing.T) {
	q := &fakeSiteProvisionQueue{sweepErr: errors.New("connection reset by peer")}
	w := NewSiteProvisioningWorker(q, fakeSiteProvisioner{}, discardLogger()).
		WithInterval(time.Millisecond).
		WithImportSweepInterval(time.Millisecond)
	w.Start(context.Background())
	defer w.Stop()

	waitSiteLoop(t, q, 2, 3)
	sweeps, _, claims := q.snapshot()
	if len(sweeps) < 2 {
		t.Fatalf("worker ran %d sweep(s) after a failure, want it to keep sweeping", len(sweeps))
	}
	if claims < 3 {
		t.Fatalf("worker claimed %d time(s) after a sweep failure, want the loop to keep running", claims)
	}
}

// TestSiteProvisioningWorkerSweepIsThrottled: the claim loops have no idle time
// in them once a backlog exists, so the sweep keeps its own clock — one write per
// window for the whole pool rather than one per lap per loop.
func TestSiteProvisioningWorkerSweepIsThrottled(t *testing.T) {
	q := &fakeSiteProvisionQueue{}
	w := NewSiteProvisioningWorker(q, fakeSiteProvisioner{}, discardLogger()).
		WithInterval(time.Millisecond).
		WithImportSweepInterval(time.Hour)
	w.Start(context.Background())
	defer w.Stop()

	waitSiteLoop(t, q, 1, 20)
	sweeps, _, claims := q.snapshot()
	if len(sweeps) != 1 {
		t.Fatalf("worker ran %d sweep(s) inside a one-hour window, want only the startup one", len(sweeps))
	}
	if claims < 20 {
		t.Fatalf("worker claimed %d time(s), want it to keep claiming between sweeps", claims)
	}
}

// -------------------------------------------------------------------------
// The provisioning pool
// -------------------------------------------------------------------------

// TestSiteProvisioningWorkerClaimsSitesInParallel is the point of the pool: a new
// site must not queue behind the container start and npm install of the site
// created before it, because the wait is not CPU — it is the same replica doing
// nothing.
func TestSiteProvisioningWorkerClaimsSitesInParallel(t *testing.T) {
	q := &fakeSiteProvisionQueue{hold: make(chan struct{})}
	w := NewSiteProvisioningWorker(q, fakeSiteProvisioner{}, discardLogger()).
		WithInterval(time.Millisecond).
		WithImportSweepInterval(time.Hour)
	w.Start(context.Background())

	// Every loop is parked inside its claim, so the number of claims that are in
	// flight at once is the pool size — and can only be the pool size.
	deadline := time.Now().Add(3 * time.Second)
	for q.peakClaims() < siteProvisionConcurrency && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	peak := q.peakClaims()
	close(q.hold)
	w.Stop()

	if peak != siteProvisionConcurrency {
		t.Fatalf("peak concurrent claims = %d, want %d", peak, siteProvisionConcurrency)
	}
}

// TestSiteProvisioningWorkerDoesNotOvershootThePool: the claim is a per-row lock,
// so nothing in the loop needs coordinating — but a pool that grew past its
// configured size would put more npm installs on the host than the constant says.
func TestSiteProvisioningWorkerDoesNotOvershootThePool(t *testing.T) {
	q := &fakeSiteProvisionQueue{hold: make(chan struct{})}
	w := NewSiteProvisioningWorker(q, fakeSiteProvisioner{}, discardLogger()).
		WithInterval(time.Millisecond).
		WithImportSweepInterval(time.Hour).
		WithConcurrency(1)
	w.Start(context.Background())

	waitSiteLoop(t, q, 1, 1)
	// Long enough that a second loop would have entered its claim if one existed.
	time.Sleep(150 * time.Millisecond)
	peak := q.peakClaims()
	close(q.hold)
	w.Stop()

	if peak != 1 {
		t.Fatalf("peak concurrent claims = %d, want 1", peak)
	}
}

// TestSiteProvisioningWorkerStopWaitsForRunningProvisions pins the shutdown
// contract: a process that exits while a provision still holds the runner client
// is what leaves a half-pushed repository behind, so Stop has to see the work
// through.
func TestSiteProvisioningWorkerStopWaitsForRunningProvisions(t *testing.T) {
	q := &fakeSiteProvisionQueue{site: &sitedom.Site{ID: uuid.New(), ProjectID: uuid.New(), Slug: "demo"}}
	prov := &blockedSiteProvisioner{leave: make(chan struct{})}
	w := NewSiteProvisioningWorker(q, prov, discardLogger()).
		WithInterval(time.Millisecond).
		WithImportSweepInterval(time.Hour)
	w.Start(context.Background())

	deadline := time.Now().Add(3 * time.Second)
	for prov.entered.Load() < siteProvisionConcurrency && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	if got := prov.entered.Load(); got != siteProvisionConcurrency {
		close(prov.leave)
		t.Fatalf("%d provisions entered, want one per pool slot", got)
	}

	stopped := make(chan struct{})
	go func() {
		w.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
		close(prov.leave)
		t.Fatal("Stop returned while provisions were still running")
	case <-time.After(150 * time.Millisecond):
	}

	close(prov.leave)
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("Stop never returned once the provisions finished")
	}
	if prov.done.Load() != prov.entered.Load() {
		t.Fatalf("%d of %d provisions finished before Stop returned", prov.done.Load(), prov.entered.Load())
	}
}
