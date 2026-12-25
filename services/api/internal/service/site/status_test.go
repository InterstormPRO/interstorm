package sitesvc

// The studio header reads exactly one endpoint, so these tests own the join:
// the same three clicks in a site's life — nothing published yet, published,
// rolled back — have to come back as "опубликуйте", "опубликовано" and
// "опубликовано" again. The last one is the subtle case: a rollback ships an
// older commit but writes a newer ledger row, and reading that as "unpublished
// changes" would make the header lie.

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// workspaceProbe answers readWorkspaceHead's git probe. `committedAt` of the
// HEAD commit is what the staleness rule compares against the ledger.
func workspaceProbe(sha string, committedAt time.Time, dirty bool) func(string) (string, int, error) {
	return func(string) (string, int, error) {
		flag := "no"
		if dirty {
			flag = "yes"
		}
		return "HEAD_SHA=" + sha + "\nHEAD_TS=" + strconv.FormatInt(committedAt.Unix(), 10) +
			"\nHEAD_DIRTY=" + flag, 0, nil
	}
}

// statusSite is a ready interstorm site with hosting wired — the studio's
// default from stage 2 on. The returned hostingDir is where a published tree
// can be placed with publishedDist.
func statusSite(t *testing.T, envs *fakeContentEnvs) (*Service, *fakeSiteRepo, *sitedom.Site, string) {
	t.Helper()
	hostingDir := t.TempDir()
	svc, repo, site := contentReadySite(t, envs)
	site.HostingMode = sitedom.HostingModeInterstorm
	svc = svc.WithInterstormHosting("example.com", hostingDir, &fakeCaddyAdmin{})
	return svc, repo, site, hostingDir
}

func TestGetPublishStatusBeforeTheFirstPublish(t *testing.T) {
	// Truncated to a second: that is the resolution `git log --format=%cT`
	// reports, so the probe can never carry the sub-second part back.
	head := time.Now().Add(-time.Hour).Truncate(time.Second)
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"HEAD_DIRTY": workspaceProbe("aaa1111", head, false),
		},
	}
	svc, _, site, _ := statusSite(t, envs)

	st, err := svc.GetPublishStatus(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("GetPublishStatus: %v", err)
	}
	if st.PlatformHost != "landing.example.com" {
		t.Fatalf("platform host = %q, want the subdomain the studio shows", st.PlatformHost)
	}
	// Nothing is on the hosting volume, so there is no address to advertise:
	// the header must not offer a hostname that answers 404.
	if st.HasDist || st.Published || st.PublicURL != "" {
		t.Fatalf("status = %+v, want an unpublished site with no advertised URL", st)
	}
	if st.HeadSHA != "aaa1111" || st.HeadCommittedAt == nil || !st.HeadCommittedAt.Equal(head) {
		t.Fatalf("workspace half = %+v, want the probed commit and its time", st)
	}
	if st.Dirty || !st.NeedsPublish {
		t.Fatalf("status = %+v, want a ready workspace asking to be published", st)
	}
	if st.LastDeploy != nil || st.ActiveDeploy != nil {
		t.Fatalf("status = %+v, want an empty ledger", st)
	}
}

func TestGetPublishStatusAfterAPublish(t *testing.T) {
	head := time.Now().Add(-2 * time.Hour)
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"HEAD_DIRTY": workspaceProbe("aaa1111", head, false),
		},
	}
	svc, repo, site, hostingDir := statusSite(t, envs)
	publishedDist(t, hostingDir, site.Slug)
	repo.mustCreateDeploy(t, &sitedom.SiteDeploy{
		ID: uuid.New(), SiteID: site.ID, CommitSHA: "aaa1111",
		Trigger:   sitedom.DeployTriggerAuto,
		Status:    sitedom.DeployStatusSuccess,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	})

	st, err := svc.GetPublishStatus(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("GetPublishStatus: %v", err)
	}
	if !st.Published || !st.HasDist {
		t.Fatalf("status = %+v, want a live site", st)
	}
	// PublicURL was never synced, yet the dist is in place, so the read
	// advertises the platform address itself.
	if st.PublicURL != "https://landing.example.com" {
		t.Fatalf("public url = %q, want the platform address", st.PublicURL)
	}
	if st.PublishedSHA != "aaa1111" {
		t.Fatalf("published sha = %q", st.PublishedSHA)
	}
	if st.NeedsPublish {
		t.Fatal("nothing changed since the build, so the header must stay quiet")
	}
	if st.LastDeploy == nil || st.LastDeploy.Trigger != sitedom.DeployTriggerAuto {
		t.Fatalf("last deploy = %+v, want the auto pass the queue just ran", st.LastDeploy)
	}
}

// A rollback ships an older commit, so HEAD predates the newest ledger row.
// Comparing commit time against the row (rather than the shas) is what keeps
// the header from claiming there is something to publish.
func TestGetPublishStatusAfterARollback(t *testing.T) {
	head := time.Now().Add(-3 * time.Hour)
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"HEAD_DIRTY": workspaceProbe("old1111", head, false),
		},
	}
	svc, repo, site, hostingDir := statusSite(t, envs)
	publishedDist(t, hostingDir, site.Slug)
	// The history: a good build, then a bad one, then the rollback back to the
	// first commit — which checked that commit out again without creating one.
	first := uuid.New()
	repo.mustCreateDeploy(t, &sitedom.SiteDeploy{
		ID: first, SiteID: site.ID, CommitSHA: "old1111",
		Trigger: sitedom.DeployTriggerManual, Status: sitedom.DeployStatusSuccess,
		CreatedAt: head, UpdatedAt: head,
	})
	repo.mustCreateDeploy(t, &sitedom.SiteDeploy{
		ID: uuid.New(), SiteID: site.ID, CommitSHA: "bad2222",
		Trigger: sitedom.DeployTriggerAuto, Status: sitedom.DeployStatusSuccess,
		CreatedAt: head.Add(time.Hour), UpdatedAt: head.Add(time.Hour),
	})
	now := time.Now()
	repo.mustCreateDeploy(t, &sitedom.SiteDeploy{
		ID: uuid.New(), SiteID: site.ID, CommitSHA: "old1111", RollbackOf: &first,
		Trigger: sitedom.DeployTriggerRollback, Status: sitedom.DeployStatusSuccess,
		CreatedAt: now, UpdatedAt: now,
	})

	st, err := svc.GetPublishStatus(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("GetPublishStatus: %v", err)
	}
	if st.NeedsPublish {
		t.Fatalf("status = %+v, want a rolled-back site to read as published", st)
	}
	if !st.Published || st.PublishedSHA != "old1111" {
		t.Fatalf("status = %+v, want the rollback to be the live build", st)
	}
	if st.LastDeploy == nil || st.LastDeploy.Trigger != sitedom.DeployTriggerRollback {
		t.Fatalf("last deploy = %+v, want the rollback row", st.LastDeploy)
	}
}

func TestGetPublishStatusDirtyWorkspaceAsksToPublish(t *testing.T) {
	head := time.Now().Add(-time.Hour)
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"HEAD_DIRTY": workspaceProbe("aaa1111", head, true),
		},
	}
	svc, repo, site, hostingDir := statusSite(t, envs)
	publishedDist(t, hostingDir, site.Slug)
	repo.mustCreateDeploy(t, &sitedom.SiteDeploy{
		ID: uuid.New(), SiteID: site.ID, CommitSHA: "aaa1111",
		Trigger: sitedom.DeployTriggerManual, Status: sitedom.DeployStatusSuccess,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	})

	st, err := svc.GetPublishStatus(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("GetPublishStatus: %v", err)
	}
	if !st.Dirty || !st.NeedsPublish {
		t.Fatalf("status = %+v, want uncommitted edits to surface", st)
	}
}

func TestGetPublishStatusHidesThePromptWhileAPassRuns(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			// Dirty and mid-build at once: the running pass already carries
			// that work, so the header must not offer a second publish.
			"HEAD_DIRTY": workspaceProbe("aaa1111", time.Now(), true),
		},
	}
	svc, repo, site, _ := statusSite(t, envs)
	repo.mustCreateDeploy(t, &sitedom.SiteDeploy{
		ID: uuid.New(), SiteID: site.ID, CommitSHA: "aaa1111",
		Trigger: sitedom.DeployTriggerAuto, Status: sitedom.DeployStatusRunning,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	})

	st, err := svc.GetPublishStatus(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("GetPublishStatus: %v", err)
	}
	if st.ActiveDeploy == nil {
		t.Fatal("the in-flight row must be reported so the header can show progress")
	}
	if st.NeedsPublish {
		t.Fatal("an in-flight pass already carries the workspace")
	}
}

// The git half is best effort: a stopped environment must not fail the read,
// because the address and the ledger are known without it.
func TestGetPublishStatusSurvivesAnUnreadableWorkspace(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"HEAD_DIRTY": func(string) (string, int, error) {
				return "", 1, errors.New("environment is stopped")
			},
		},
	}
	svc, repo, site, hostingDir := statusSite(t, envs)
	publishedDist(t, hostingDir, site.Slug)
	repo.mustCreateDeploy(t, &sitedom.SiteDeploy{
		ID: uuid.New(), SiteID: site.ID, CommitSHA: "aaa1111",
		Trigger: sitedom.DeployTriggerManual, Status: sitedom.DeployStatusSuccess,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	})

	st, err := svc.GetPublishStatus(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("GetPublishStatus: %v", err)
	}
	if st.HeadSHA != "" || st.HeadCommittedAt != nil || st.Dirty {
		t.Fatalf("status = %+v, want an empty git half", st)
	}
	if !st.Published || st.NeedsPublish {
		t.Fatalf("status = %+v, want the known half still answered", st)
	}
}

// An 'external' site has no hosting volume to stat: its last successful ship
// is the whole story.
func TestGetPublishStatusExternalSite(t *testing.T) {
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(string) (string, int, error){
			"HEAD_DIRTY": workspaceProbe("aaa1111", time.Now().Add(-time.Hour), false),
		},
	}
	svc, repo, site := contentReadySite(t, envs)
	site.PublicURL = strPtr("https://www.example.org")
	repo.mustCreateDeploy(t, &sitedom.SiteDeploy{
		ID: uuid.New(), SiteID: site.ID, CommitSHA: "aaa1111",
		Trigger: sitedom.DeployTriggerManual, Status: sitedom.DeployStatusSuccess,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	})

	st, err := svc.GetPublishStatus(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("GetPublishStatus: %v", err)
	}
	if st.PlatformHost != "" || st.HasDist {
		t.Fatalf("status = %+v, want no platform hosting for an external site", st)
	}
	if !st.Published || st.PublicURL != "https://www.example.org" {
		t.Fatalf("status = %+v, want the site's own address taken at face value", st)
	}
	if st.NeedsPublish {
		t.Fatal("the workspace is clean and shipped")
	}
}
