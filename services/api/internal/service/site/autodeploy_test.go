package sitesvc

// Slice G — the auto-deploy trigger and the rollback. The gates are the
// interesting half (opt-in, ready, first deploy manual, destination from the
// last success); the passes themselves run exactly like the manual publish's
// (build + ship), so the success tests drive them end-to-end through the
// fake environment and an HTTP target.

import (
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// distArchiveHandler answers like the publish tests' target — parsing the
// multipart body's 'dist' part so gotArchive carries the payload, not the
// raw multipart frame.
func distArchiveHandler(gotArchive *string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil {
			w.WriteHeader(400)
			return
		}
		mr := multipart.NewReader(r.Body, params["boundary"])
		part, err := mr.NextPart()
		if err != nil {
			w.WriteHeader(400)
			return
		}
		if part.FormName() != "dist" {
			w.WriteHeader(400)
			return
		}
		body, _ := io.ReadAll(part)
		*gotArchive = string(body)
		w.WriteHeader(200)
	}))
}

// successfulDeploy puts one successful ledger row into the fake repo.
func successfulDeploy(repo *fakeSiteRepo, site *sitedom.Site, targetID *uuid.UUID, sha string) *sitedom.SiteDeploy {
	d := &sitedom.SiteDeploy{
		ID:        uuid.New(),
		SiteID:    site.ID,
		TargetID:  targetID,
		CommitSHA: sha,
		Status:    sitedom.DeployStatusSuccess,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	repo.deploys[d.ID] = d
	return d
}

// deployCount reports how many ledger rows the fake repo holds.
func deployCount(repo *fakeSiteRepo) int {
	repo.mu.Lock()
	defer repo.mu.Unlock()
	return len(repo.deploys)
}

// ---------------------------------------------------------------------------
// Auto-deploy gates
// ---------------------------------------------------------------------------

func TestAutoDeployOnPush_UnknownRepositoryIsNoOp(t *testing.T) {
	repo := newFakeSiteRepo()
	svc := New(repo, nil)
	if err := svc.AutoDeployOnPush(context.Background(), uuid.New(), "main", "abc"); err != nil {
		t.Fatalf("err = %v, want nil for a repository with no site", err)
	}
	if n := deployCount(repo); n != 0 {
		t.Fatalf("ledger rows = %d, want 0", n)
	}
}

func TestAutoDeployOnPush_RefusesInactiveSites(t *testing.T) {
	envs := &fakeContentEnvs{env: runningEnv()}
	svc, repo, site := contentReadySite(t, envs)
	repoID := uuid.New()
	site.RepositoryID = &repoID

	// Not ready yet — no deploy even with the switch on.
	site.Status = sitedom.StatusCreating
	site.AutoDeploy = true
	if err := svc.AutoDeployOnPush(context.Background(), repoID, "main", "abc"); err != nil {
		t.Fatalf("err = %v", err)
	}
	if n := deployCount(repo); n != 0 {
		t.Fatalf("ledger rows = %d, want 0", n)
	}

	// Ready but the switch is off — no deploy (decision 4: opt-in).
	site.Status = sitedom.StatusReady
	site.AutoDeploy = false
	if err := svc.AutoDeployOnPush(context.Background(), repoID, "main", "abc"); err != nil {
		t.Fatalf("err = %v", err)
	}
	if n := deployCount(repo); n != 0 {
		t.Fatalf("ledger rows = %d, want 0", n)
	}
}

func TestAutoDeployOnPush_WaitsForFirstManualDeploy(t *testing.T) {
	envs := &fakeContentEnvs{env: runningEnv()}
	svc, repo, site := contentReadySite(t, envs)
	repoID := uuid.New()
	site.RepositoryID = &repoID
	site.AutoDeploy = true
	// No successful deploy yet — the first one is always manual.
	if err := svc.AutoDeployOnPush(context.Background(), repoID, "main", "abc"); err != nil {
		t.Fatalf("err = %v", err)
	}
	if n := deployCount(repo); n != 0 {
		t.Fatalf("ledger rows = %d, want 0", n)
	}
}

func TestAutoDeployOnPush_ShipsToLastSuccessfulTarget(t *testing.T) {
	var gotArchive string
	srv := distArchiveHandler(&gotArchive)
	defer srv.Close()

	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"npm run build": buildSuccessResponse("auto-tarball"),
		},
	}
	svc, repo, site := contentReadySite(t, envs)
	repoID := uuid.New()
	site.RepositoryID = &repoID
	site.AutoDeploy = true
	target := publishTarget(t, repo, site.ProjectID, srv.URL, "")
	successfulDeploy(repo, site, &target.ID, "oldsha")

	if err := svc.AutoDeployOnPush(context.Background(), repoID, "main", "deadbeef"); err != nil {
		t.Fatalf("AutoDeployOnPush: %v", err)
	}
	if n := deployCount(repo); n != 2 {
		t.Fatalf("ledger rows = %d, want 2 (source + auto-deploy)", n)
	}

	// The pass runs like the manual publish's: sync onto the pushed branch,
	// build, ship — the ledger reaches success with the pushed tip.
	final := waitForDeployStatus(t, repo, latestAutoDeployID(repo, site.ID), sitedom.DeployStatusSuccess)
	if final.CommitSHA != "deadbeef" {
		t.Fatalf("deploy commit sha = %q, want deadbeef", final.CommitSHA)
	}
	if final.RollbackOf != nil {
		t.Fatal("an auto-deploy must not carry a rollback link")
	}
	if gotArchive != "auto-tarball" {
		t.Fatalf("target saw archive %q", gotArchive)
	}
	synced := false
	for _, script := range envs.execs {
		if strings.Contains(script, "git fetch origin") {
			synced = true
		}
	}
	if !synced {
		t.Fatal("the pass never synced the workspace onto the pushed branch")
	}
}

func TestAutoDeployOnPush_ExternalWithoutTargetFails(t *testing.T) {
	envs := &fakeContentEnvs{env: runningEnv()}
	svc, repo, site := contentReadySite(t, envs)
	repoID := uuid.New()
	site.RepositoryID = &repoID
	site.AutoDeploy = true
	site.HostingMode = sitedom.HostingModeExternal
	successfulDeploy(repo, site, nil, "oldsha")

	if err := svc.AutoDeployOnPush(context.Background(), repoID, "main", "abc"); !errors.Is(err, sitedom.ErrPublishTargetRequired) {
		t.Fatalf("err = %v, want ErrPublishTargetRequired", err)
	}
}

func TestAutoDeployOnPush_OneBuildPerSite(t *testing.T) {
	envs := &fakeContentEnvs{env: runningEnv()}
	svc, repo, site := contentReadySite(t, envs)
	repoID := uuid.New()
	site.RepositoryID = &repoID
	site.AutoDeploy = true
	target := publishTarget(t, repo, site.ProjectID, "https://target.example/upload", "")
	successfulDeploy(repo, site, &target.ID, "oldsha")

	// A pass already in flight: the push burst skips instead of queueing. The
	// slot is the publish queue's, so a studio write holds it just as a push
	// build does.
	if !svc.reserveSitePass(site.ID) {
		t.Fatal("the slot should have been free")
	}
	defer svc.releaseSitePass(site.ID)
	if err := svc.AutoDeployOnPush(context.Background(), repoID, "main", "abc"); err != nil {
		t.Fatalf("err = %v", err)
	}
	if n := deployCount(repo); n != 1 {
		t.Fatalf("ledger rows = %d, want 1 (only the source)", n)
	}
}

// Stage 2 pushes every workspace commit to GitHub as a mirror, so the webhook
// announces commits this instance built itself. Without this the header would
// show two identical passes for one edit.
func TestAutoDeployOnPush_SkipsAShaThatAlreadyShipped(t *testing.T) {
	var gotArchive string
	srv := distArchiveHandler(&gotArchive)
	defer srv.Close()

	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"npm run build": buildSuccessResponse("auto-tarball"),
		},
	}
	svc, repo, site := contentReadySite(t, envs)
	repoID := uuid.New()
	site.RepositoryID = &repoID
	site.AutoDeploy = true
	target := publishTarget(t, repo, site.ProjectID, srv.URL, "")
	successfulDeploy(repo, site, &target.ID, "cafe1234")

	// The newest success carries exactly the pushed sha.
	if err := svc.AutoDeployOnPush(context.Background(), repoID, "main", "cafe1234"); err != nil {
		t.Fatalf("err = %v", err)
	}
	// And so does an older row that is not the latest success.
	older := successfulDeploy(repo, site, &target.ID, "old0000")
	older.CreatedAt = time.Now().Add(-time.Hour)
	if err := svc.AutoDeployOnPush(context.Background(), repoID, "main", "old0000"); err != nil {
		t.Fatalf("err = %v", err)
	}
	if n := deployCount(repo); n != 2 {
		t.Fatalf("ledger rows = %d, want only the two seeded ones", n)
	}

	// A sha the ledger has never seen still builds.
	if err := svc.AutoDeployOnPush(context.Background(), repoID, "main", "new9999"); err != nil {
		t.Fatalf("err = %v", err)
	}
	if n := deployCount(repo); n != 3 {
		t.Fatalf("ledger rows = %d, want one new pass", n)
	}
	final := waitForDeployStatus(t, repo, latestAutoDeployID(repo, site.ID), sitedom.DeployStatusSuccess)
	if final.Trigger != sitedom.DeployTriggerPush {
		t.Fatalf("trigger = %q, want %q", final.Trigger, sitedom.DeployTriggerPush)
	}
}

func TestAutoDeployOnPush_EmptyShaStillBuilds(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"npm run build": buildSuccessResponse("auto-tarball"),
		},
	}
	svc, repo, site := contentReadySite(t, envs)
	repoID := uuid.New()
	site.RepositoryID = &repoID
	site.AutoDeploy = true
	target := publishTarget(t, repo, site.ProjectID, "https://target.example/upload", "")
	successfulDeploy(repo, site, &target.ID, "")

	// An event that carries no commit: the dedupe has nothing to match, so the
	// pass runs — the ledger's own sha stays empty rather than invented.
	if err := svc.AutoDeployOnPush(context.Background(), repoID, "main", ""); err != nil {
		t.Fatalf("err = %v", err)
	}
	if n := deployCount(repo); n != 2 {
		t.Fatalf("ledger rows = %d, want 2", n)
	}
}

// latestAutoDeployID returns the newest ledger row of a site that isn't the
// pre-seeded source row.
func latestAutoDeployID(repo *fakeSiteRepo, siteID uuid.UUID) uuid.UUID {
	repo.mu.Lock()
	defer repo.mu.Unlock()
	var newest uuid.UUID
	var newestAt time.Time
	for id, d := range repo.deploys {
		if d.SiteID != siteID {
			continue
		}
		if newestAt.IsZero() || d.CreatedAt.After(newestAt) {
			newest, newestAt = id, d.CreatedAt
		}
	}
	return newest
}

// ---------------------------------------------------------------------------
// Rollback
// ---------------------------------------------------------------------------

func TestRollbackDeploy_DeployNotFound(t *testing.T) {
	envs := &fakeContentEnvs{env: runningEnv()}
	svc, _, site := contentReadySite(t, envs)
	if _, err := svc.RollbackDeploy(context.Background(), site.ProjectID, site.ID, uuid.New(), nil); !errors.Is(err, sitedom.ErrDeployNotFound) {
		t.Fatalf("err = %v, want ErrDeployNotFound", err)
	}
}

func TestRollbackDeploy_ForeignSiteDeployIsNotFound(t *testing.T) {
	envs := &fakeContentEnvs{env: runningEnv()}
	svc, repo, site := contentReadySite(t, envs)
	other := &sitedom.Site{ID: uuid.New(), ProjectID: site.ProjectID, Status: sitedom.StatusReady}
	repo.sites[other.ID] = other
	foreign := successfulDeploy(repo, other, nil, "abc")

	if _, err := svc.RollbackDeploy(context.Background(), site.ProjectID, site.ID, foreign.ID, nil); !errors.Is(err, sitedom.ErrDeployNotFound) {
		t.Fatalf("err = %v, want ErrDeployNotFound (a foreign row must not leak)", err)
	}
}

func TestRollbackDeploy_RefusesUnrollbackableRows(t *testing.T) {
	envs := &fakeContentEnvs{env: runningEnv()}
	svc, repo, site := contentReadySite(t, envs)

	failed := successfulDeploy(repo, site, nil, "abc")
	failed.Status = sitedom.DeployStatusFailed
	if _, err := svc.RollbackDeploy(context.Background(), site.ProjectID, site.ID, failed.ID, nil); !errors.Is(err, sitedom.ErrDeployNotRollbackable) {
		t.Fatalf("failed deploy err = %v, want ErrDeployNotRollbackable", err)
	}

	commitless := successfulDeploy(repo, site, nil, "")
	if _, err := svc.RollbackDeploy(context.Background(), site.ProjectID, site.ID, commitless.ID, nil); !errors.Is(err, sitedom.ErrDeployNotRollbackable) {
		t.Fatalf("commitless deploy err = %v, want ErrDeployNotRollbackable", err)
	}
}

func TestRollbackDeploy_ShipsRebuildFromCommit(t *testing.T) {
	var gotArchive string
	srv := distArchiveHandler(&gotArchive)
	defer srv.Close()

	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"git worktree add": func(string) (string, int, error) { return "", 0, nil },
			"npm run build":    buildSuccessResponse("rollback-tarball"),
		},
	}
	svc, repo, site := contentReadySite(t, envs)
	target := publishTarget(t, repo, site.ProjectID, srv.URL, "")
	source := successfulDeploy(repo, site, &target.ID, "old1234")

	deploy, err := svc.RollbackDeploy(context.Background(), site.ProjectID, site.ID, source.ID, nil)
	if err != nil {
		t.Fatalf("RollbackDeploy: %v", err)
	}
	if deploy.Status != sitedom.DeployStatusPending {
		t.Fatalf("rollback deploy status = %q, want pending", deploy.Status)
	}
	if deploy.RollbackOf == nil || *deploy.RollbackOf != source.ID {
		t.Fatalf("rollback_of = %v, want %v", deploy.RollbackOf, source.ID)
	}
	if deploy.CommitSHA != "old1234" {
		t.Fatalf("commit sha = %q, want old1234", deploy.CommitSHA)
	}

	final := waitForDeployStatus(t, repo, deploy.ID, sitedom.DeployStatusSuccess)
	if final.ErrorMessage != nil {
		t.Fatalf("success deploy carries error: %v", *final.ErrorMessage)
	}
	if gotArchive != "rollback-tarball" {
		t.Fatalf("target saw archive %q", gotArchive)
	}
	// The checkout ran in a worktree beside the workspace — the main
	// workspace is never detached.
	worktree := false
	for _, script := range envs.execs {
		if strings.Contains(script, "git worktree add") && strings.Contains(script, "old1234") {
			worktree = true
		}
	}
	if !worktree {
		t.Fatal("the rollback never checked the source commit out into a worktree")
	}
}

func TestRollbackDeploy_RefusesNonReadySite(t *testing.T) {
	envs := &fakeContentEnvs{env: runningEnv()}
	svc, repo, site := contentReadySite(t, envs)
	source := successfulDeploy(repo, site, nil, "abc")
	site.Status = sitedom.StatusCreating
	if _, err := svc.RollbackDeploy(context.Background(), site.ProjectID, site.ID, source.ID, nil); !errors.Is(err, sitedom.ErrSiteNotReady) {
		t.Fatalf("err = %v, want ErrSiteNotReady", err)
	}
}

// ---------------------------------------------------------------------------
// The auto-deploy switch itself
// ---------------------------------------------------------------------------

func TestUpdateSite_AutoDeploySwitch(t *testing.T) {
	repo := newFakeSiteRepo()
	site := &sitedom.Site{ID: uuid.New(), ProjectID: uuid.New(), Status: sitedom.StatusReady}
	repo.sites[site.ID] = site
	svc := New(repo, nil)

	on := true
	updated, err := svc.UpdateSite(context.Background(), site.ProjectID, site.ID, sitedom.UpdateSiteInput{AutoDeploy: &on})
	if err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}
	if !updated.AutoDeploy {
		t.Fatal("the switch must flip to true")
	}
	// An absent field leaves it unchanged.
	updated, err = svc.UpdateSite(context.Background(), site.ProjectID, site.ID, sitedom.UpdateSiteInput{})
	if err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}
	if !updated.AutoDeploy {
		t.Fatal("an absent auto_deploy must leave the switch unchanged")
	}
}
