package sitesvc

// The publish queue (sites studio plan, stage 2): every site write ends in the
// same pipeline, so these tests own the four rules that make it safe to leave
// unattended — one build per burst, no rebuild of what is already live, no
// publish for a site that did not ask for it, and a failure that stops.

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// committedResponder answers the workspace commit probe with a commit that just
// landed, which is what a studio write looks like to the queue.
func committedResponder(sha string) func(string) (string, int, error) {
	return func(string) (string, int, error) {
		return "WORKSPACE_COMMITTED\nWORKSPACE_SHA=" + sha + "\nWORKSPACE_TS=" +
			strconv.FormatInt(time.Now().Unix(), 10), 0, nil
	}
}

// cleanResponder answers it with an untouched tree at the given commit.
func cleanResponder(sha string) func(string) (string, int, error) {
	return func(string) (string, int, error) {
		return "WORKSPACE_CLEAN\nWORKSPACE_SHA=" + sha + "\nWORKSPACE_TS=" +
			strconv.FormatInt(time.Now().Unix(), 10), 0, nil
	}
}

// autoPublishRows is the queue's observable output: the ledger it wrote.
func autoPublishRows(t *testing.T, repo *fakeSiteRepo, siteID uuid.UUID) []*sitedom.SiteDeploy {
	t.Helper()
	rows, err := repo.ListDeploys(context.Background(), siteID, 50, 0)
	if err != nil {
		t.Fatalf("ListDeploys: %v", err)
	}
	return rows
}

// interstormAutoSite is a ready, interstorm-hosted site with auto-publish on —
// the shape stage 2 makes the default.
func interstormAutoSite(t *testing.T, envs *fakeContentEnvs) (*Service, *fakeSiteRepo, *sitedom.Site, *fakeCaddyAdmin) {
	t.Helper()
	admin := &fakeCaddyAdmin{}
	svc, repo, site := contentReadySite(t, envs)
	site.HostingMode = sitedom.HostingModeInterstorm
	site.AutoDeploy = true
	// The hosting volume only has to exist for these tests — publishing into
	// it byte for byte is publish_test.go's job.
	svc = svc.WithInterstormHosting("example.com", t.TempDir(), admin)
	return svc, repo, site, admin
}

func TestAutoPublishCommitsAndPublishesToHosting(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"npm run build": buildSuccessResponse(string(distArchive(t))),
			"WORKSPACE_SHA": committedResponder("cafe1234"),
		},
	}
	svc, repo, site, admin := interstormAutoSite(t, envs)

	svc.runAutoPublish(context.Background(), site.ID, "content: update posts/hello.json")

	rows := autoPublishRows(t, repo, site.ID)
	if len(rows) != 1 {
		t.Fatalf("ledger rows = %d, want exactly one", len(rows))
	}
	row := rows[0]
	if row.Trigger != sitedom.DeployTriggerAuto {
		t.Fatalf("trigger = %q, want %q", row.Trigger, sitedom.DeployTriggerAuto)
	}
	if row.Status != sitedom.DeployStatusSuccess {
		t.Fatalf("status = %q (err %v), want success", row.Status, row.ErrorMessage)
	}
	if row.CommitSHA != "cafe1234" {
		t.Fatalf("commit sha = %q, want the commit the pass just made", row.CommitSHA)
	}
	if row.TargetID != nil {
		t.Fatalf("an interstorm publish carries no target, got %v", row.TargetID)
	}
	if len(admin.upserts) != 1 {
		t.Fatalf("gateway upserts = %d, want 1", len(admin.upserts))
	}
}

func TestAutoPublishSkipsACommitThatIsAlreadyLive(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"npm run build": buildSuccessResponse(string(distArchive(t))),
			"WORKSPACE_SHA": cleanResponder("cafe1234"),
		},
	}
	svc, repo, site, _ := interstormAutoSite(t, envs)
	repo.mustCreateDeploy(t, &sitedom.SiteDeploy{
		ID: uuid.New(), SiteID: site.ID, CommitSHA: "cafe1234",
		Trigger: sitedom.DeployTriggerManual, Status: sitedom.DeployStatusSuccess,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	})

	svc.runAutoPublish(context.Background(), site.ID, "content: update posts/hello.json")

	if rows := autoPublishRows(t, repo, site.ID); len(rows) != 1 {
		t.Fatalf("ledger rows = %d, want the untouched single success row", len(rows))
	}
}

func TestAutoPublishWithoutTheSwitchOnlyCommits(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"WORKSPACE_SHA": committedResponder("cafe1234"),
		},
	}
	svc, repo, site, admin := interstormAutoSite(t, envs)
	site.AutoDeploy = false

	svc.runAutoPublish(context.Background(), site.ID, "content: update x")

	if rows := autoPublishRows(t, repo, site.ID); len(rows) != 0 {
		t.Fatalf("ledger rows = %d, want none for a site that kept auto-publish off", len(rows))
	}
	if len(admin.upserts) != 0 {
		t.Fatal("a site with the switch off must not touch the gateway")
	}
	var committed bool
	for _, script := range envs.execs {
		if strings.Contains(script, "WORKSPACE_SHA") {
			committed = true
		}
	}
	if !committed {
		t.Fatal("the version still has to be committed even without a publish")
	}
}

func TestAutoPublishBuildFailureLandsOneFailedRowAndStops(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"WORKSPACE_SHA": committedResponder("cafe1234"),
			"npm run build": func(string) (string, int, error) {
				return "BUILD_FAILED\nCannot find module 'astro'", 1, nil
			},
		},
	}
	svc, repo, site, _ := interstormAutoSite(t, envs)

	svc.runAutoPublish(context.Background(), site.ID, "content: update x")

	rows := autoPublishRows(t, repo, site.ID)
	if len(rows) != 1 {
		t.Fatalf("ledger rows = %d, want one — a failed pass never retries by itself", len(rows))
	}
	if rows[0].Status != sitedom.DeployStatusFailed {
		t.Fatalf("status = %q, want failed", rows[0].Status)
	}
	if rows[0].ErrorMessage == nil || !strings.Contains(*rows[0].ErrorMessage, "astro") {
		t.Fatalf("error = %v, want the build output", rows[0].ErrorMessage)
	}
}

func TestScheduleAutoPublishCoalescesABurstIntoOnePass(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"WORKSPACE_SHA": cleanResponder("cafe1234"),
		},
	}
	// An 'external' site: the pass commits and stops, so the exec log is the
	// only thing to count and no build goroutine is in flight.
	svc, _, site := contentReadySite(t, envs)
	svc.autopublishDelay = 10 * time.Millisecond

	for i := 0; i < 5; i++ {
		svc.ScheduleAutoPublish(site.ID, "content: update x")
	}
	waitForPublishIdle(t, svc, site.ID, 3*time.Second)

	var passes int
	for _, script := range envs.execs {
		if strings.Contains(script, "WORKSPACE_SHA") {
			passes++
		}
	}
	if passes != 1 {
		t.Fatalf("commit execs = %d, want one pass for a burst of five writes", passes)
	}
}

func TestScheduleWhileAPassRunsQueuesExactlyOneFollowUp(t *testing.T) {
	svc, repo, site := contentReadySite(t, &fakeContentEnvs{env: runningEnv()})
	svc.autopublishDelay = 5 * time.Millisecond

	// Hold the slot the way a running pass holds it, then write twice.
	if !svc.reserveSitePass(site.ID) {
		t.Fatal("the slot should have been free")
	}
	svc.ScheduleAutoPublish(site.ID, "first")
	svc.ScheduleAutoPublish(site.ID, "second")
	svc.publishMu.Lock()
	dirty := svc.publish[site.ID].dirty
	armed := svc.publish[site.ID].timer != nil
	svc.publishMu.Unlock()
	if !dirty {
		t.Fatal("a write during a pass must mark the slot dirty")
	}
	if armed {
		t.Fatal("the running pass owns the slot: arming a second timer would race it")
	}

	svc.releaseAutoPublish(site.ID)
	svc.publishMu.Lock()
	_, still := svc.publish[site.ID]
	svc.publishMu.Unlock()
	if !still {
		t.Fatal("releasing a dirty slot must leave the follow-up armed")
	}
	waitForPublishIdle(t, svc, site.ID, 3*time.Second)
	svc.publishMu.Lock()
	_, left := svc.publish[site.ID]
	svc.publishMu.Unlock()
	if left {
		t.Fatal("an idle site must not keep its queue entry")
	}
	if rows := autoPublishRows(t, repo, site.ID); len(rows) != 0 {
		t.Fatalf("ledger rows = %d, want none: an external site is published by its push, not here", len(rows))
	}
}

func TestReserveSitePassIsSingleFlight(t *testing.T) {
	svc, _, site := contentReadySite(t, &fakeContentEnvs{env: runningEnv()})
	if !svc.reserveSitePass(site.ID) {
		t.Fatal("the first reservation must win the slot")
	}
	if svc.reserveSitePass(site.ID) {
		t.Fatal("a second reservation must lose it")
	}
	svc.releaseSitePass(site.ID)
	if !svc.reserveSitePass(site.ID) {
		t.Fatal("the slot must be reusable after a release")
	}
}

func TestReconcilePublishQueueClosesInterruptedDeploys(t *testing.T) {
	envs := &fakeContentEnvs{env: runningEnv()}
	svc, repo, site := contentReadySite(t, envs)
	repo.mustCreateDeploy(t, &sitedom.SiteDeploy{
		ID: uuid.New(), SiteID: site.ID, CommitSHA: "old",
		Trigger: sitedom.DeployTriggerAuto, Status: sitedom.DeployStatusRunning,
		CreatedAt: time.Now().Add(-time.Hour), UpdatedAt: time.Now().Add(-time.Hour),
	})

	svc.ReconcilePublishQueue(context.Background())

	rows := autoPublishRows(t, repo, site.ID)
	if len(rows) != 1 || rows[0].Status != sitedom.DeployStatusFailed {
		t.Fatalf("rows = %+v, want the abandoned pass closed as failed", rows)
	}
	if rows[0].ErrorMessage == nil || *rows[0].ErrorMessage != interruptedDeployMessage {
		t.Fatalf("error = %v, want the restart message", rows[0].ErrorMessage)
	}
}

func TestAlreadyPublishedRule(t *testing.T) {
	older := time.Now().Add(-2 * time.Hour)
	newer := time.Now()
	last := &sitedom.SiteDeploy{
		CommitSHA: "aaa", CreatedAt: older, Status: sitedom.DeployStatusSuccess,
	}
	cases := []struct {
		name   string
		head   workspaceHead
		latest *sitedom.SiteDeploy
		want   bool
	}{
		{"nothing has ever shipped", workspaceHead{SHA: "aaa", CommittedAt: newer}, nil, false},
		{"same commit shipped", workspaceHead{SHA: "aaa", CommittedAt: newer}, last, true},
		{"commit predates the deploy (a rollback)", workspaceHead{SHA: "zzz", CommittedAt: older}, last, true},
		{"commit is newer", workspaceHead{SHA: "zzz", CommittedAt: newer}, last, false},
		{"an unknown commit with no timestamp", workspaceHead{SHA: "zzz"}, last, false},
	}
	for _, tc := range cases {
		if got := alreadyPublished(tc.head, tc.latest); got != tc.want {
			t.Errorf("%s: alreadyPublished = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// waitForPublishIdle polls until the site holds no queue entry — the pass and
// its release both happen off the test's goroutine.
func waitForPublishIdle(t *testing.T, svc *Service, siteID uuid.UUID, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		svc.publishMu.Lock()
		_, busy := svc.publish[siteID]
		svc.publishMu.Unlock()
		if !busy {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the publish queue never went idle")
}
