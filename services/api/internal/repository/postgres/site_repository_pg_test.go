package postgres

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// siteFx adds the two FK parents a site row may link to (a Git repository and
// a static environment) on top of the shared IAM fixtures.
type siteFx struct {
	t  *testing.T
	db *sqlx.DB
	fx *iamFx
}

func newSiteFx(t *testing.T, db *sqlx.DB) *siteFx {
	t.Helper()
	return &siteFx{t: t, db: db, fx: newIAMFx(t, db)}
}

func (f *siteFx) repository(project uuid.UUID) uuid.UUID {
	id := uuid.New()
	pgExec(f.t, f.db, `INSERT INTO git_repositories (id, project_id, provider_id, host, full_path)
		VALUES ($1, $2, 'github', 'github.com', $3)`,
		id, project, "fx/site-"+id.String()[:8])
	return id
}

func (f *siteFx) environment(project uuid.UUID) uuid.UUID {
	id := uuid.New()
	pgExec(f.t, f.db, `INSERT INTO environments (id, project_id, name, slug, backend, secret_key_encrypted)
		VALUES ($1, $2, $3, $4, 'docker', 'k')`,
		id, project, "env-"+id.String()[:8], "env-"+id.String()[:8])
	return id
}

func (f *siteFx) newSite(project uuid.UUID, name, slug string) *sitedom.Site {
	now := time.Now().UTC().Truncate(time.Millisecond)
	return &sitedom.Site{
		ID:          uuid.New(),
		ProjectID:   project,
		Name:        name,
		Slug:        slug,
		Starter:     "minimal",
		HostingMode: sitedom.HostingModeInterstorm,
		Status:      sitedom.StatusCreating,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
}

func TestSiteRepositoryCreateAndFind(t *testing.T) {
	db := newIAMPGTestDB(t)
	repo := NewSiteRepository(db)
	fx := newSiteFx(t, db)
	ctx := t.Context()

	project := fx.fx.project()
	other := fx.fx.project()
	site := fx.newSite(project, "Marketing", "marketing")

	if err := repo.CreateSite(ctx, site); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	got, err := repo.FindSiteByID(ctx, site.ID)
	if err != nil {
		t.Fatalf("FindSiteByID: %v", err)
	}
	if got.Name != "Marketing" || got.Slug != "marketing" || got.Starter != "minimal" || got.Status != sitedom.StatusCreating {
		t.Fatalf("round-trip mismatch: %+v", got)
	}
	if got.RepositoryID != nil || got.EnvironmentID != nil || got.IngestNodeID != nil {
		t.Fatalf("unlinked columns must stay nil: %+v", got)
	}

	// The site is visible inside its own project only.
	if _, err := repo.FindVisibleSiteInProject(ctx, project, site.ID); err != nil {
		t.Fatalf("FindVisibleSiteInProject own project: %v", err)
	}
	if _, err := repo.FindVisibleSiteInProject(ctx, other, site.ID); !errors.Is(err, sitedom.ErrSiteNotFound) {
		t.Fatalf("cross-project lookup must be ErrSiteNotFound, got %v", err)
	}
	if _, err := repo.FindSiteByID(ctx, uuid.New()); !errors.Is(err, sitedom.ErrSiteNotFound) {
		t.Fatalf("missing site must be ErrSiteNotFound, got %v", err)
	}

	// A second live site may not reuse the slug.
	dup := fx.newSite(project, "Marketing dup", "marketing")
	if err := repo.CreateSite(ctx, dup); !errors.Is(err, sitedom.ErrSiteSlugTaken) {
		t.Fatalf("duplicate slug must be ErrSiteSlugTaken, got %v", err)
	}
	taken, err := repo.SlugTaken(ctx, "MARKETING")
	if err != nil {
		t.Fatalf("SlugTaken: %v", err)
	}
	if !taken {
		t.Fatal("SlugTaken must be case-insensitive")
	}
	// A slug names an address of the instance, so it is taken everywhere:
	// two sites answering on the same hostname would shadow each other.
	taken, err = repo.SlugTaken(ctx, "marketing")
	if err != nil {
		t.Fatalf("SlugTaken: %v", err)
	}
	if !taken {
		t.Fatal("the slug of a live site must be taken instance-wide")
	}
	if err := repo.CreateSite(ctx, fx.newSite(other, "Marketing elsewhere", "marketing")); !errors.Is(err, sitedom.ErrSiteSlugTaken) {
		t.Fatalf("cross-project duplicate must be ErrSiteSlugTaken, got %v", err)
	}

	// Soft delete frees the slug for reuse.
	if err := repo.SoftDeleteSite(ctx, site.ID); err != nil {
		t.Fatalf("SoftDeleteSite: %v", err)
	}
	taken, err = repo.SlugTaken(ctx, "marketing")
	if err != nil {
		t.Fatalf("SlugTaken after delete: %v", err)
	}
	if taken {
		t.Fatal("soft-deleted site must free its slug")
	}
	reborn := fx.newSite(project, "Marketing reborn", "marketing")
	if err := repo.CreateSite(ctx, reborn); err != nil {
		t.Fatalf("reusing a freed slug: %v", err)
	}
	// FindSiteByID still sees the deleted row (the worker's lookup).
	deleted, err := repo.FindSiteByID(ctx, site.ID)
	if err != nil {
		t.Fatalf("FindSiteByID deleted: %v", err)
	}
	if deleted.DeletedAt == nil {
		t.Fatal("deleted row must carry DeletedAt")
	}
	if _, err := repo.FindVisibleSiteInProject(ctx, project, site.ID); !errors.Is(err, sitedom.ErrSiteNotFound) {
		t.Fatalf("deleted site must be invisible, got %v", err)
	}
}

func TestSiteRepositoryListAndCount(t *testing.T) {
	db := newIAMPGTestDB(t)
	repo := NewSiteRepository(db)
	fx := newSiteFx(t, db)
	ctx := t.Context()

	project := fx.fx.project()
	other := fx.fx.project()

	// Created oldest first so the newest-first listing is observable.
	a := fx.newSite(project, "Alpha", "alpha")
	time.Sleep(2 * time.Millisecond)
	b := fx.newSite(project, "Beta blog", "beta")
	time.Sleep(2 * time.Millisecond)
	c := fx.newSite(project, "Gamma", "gamma")
	for _, s := range []*sitedom.Site{a, b, c} {
		if err := repo.CreateSite(ctx, s); err != nil {
			t.Fatalf("CreateSite: %v", err)
		}
	}
	if err := repo.UpdateSiteStatus(ctx, b.ID, sitedom.StatusReady, nil); err != nil {
		t.Fatalf("UpdateSiteStatus: %v", err)
	}
	// A distinct slug: the address is instance-wide, so another project
	// cannot take one a live site already answers on (that collision is
	// pinned in TestSiteRepositoryCreateAndFind).
	foreign := fx.newSite(other, "Alpha elsewhere", "alpha-elsewhere")
	if err := repo.CreateSite(ctx, foreign); err != nil {
		t.Fatalf("CreateSite foreign: %v", err)
	}

	sites, err := repo.ListSites(ctx, project, sitedom.SiteFilter{}, 10, 0)
	if err != nil {
		t.Fatalf("ListSites: %v", err)
	}
	if len(sites) != 3 || sites[0].ID != c.ID || sites[2].ID != a.ID {
		t.Fatalf("listing must be newest first and project-scoped: %+v", sites)
	}

	n, err := repo.CountSites(ctx, project, sitedom.SiteFilter{})
	if err != nil {
		t.Fatalf("CountSites: %v", err)
	}
	if n != 3 {
		t.Fatalf("CountSites = %d, want 3", n)
	}

	// Search matches name or slug, every word of the query.
	sites, err = repo.ListSites(ctx, project, sitedom.SiteFilter{Search: "beta"}, 10, 0)
	if err != nil {
		t.Fatalf("ListSites search: %v", err)
	}
	if len(sites) != 1 || sites[0].ID != b.ID {
		t.Fatalf("search must match slug: %+v", sites)
	}
	sites, err = repo.ListSites(ctx, project, sitedom.SiteFilter{Search: "alpha marketing"}, 10, 0)
	if err != nil {
		t.Fatalf("ListSites multi-word: %v", err)
	}
	if len(sites) != 0 {
		t.Fatalf("multi-word search must AND its words: %+v", sites)
	}

	// Status filter and pagination.
	sites, err = repo.ListSites(ctx, project, sitedom.SiteFilter{Statuses: []string{sitedom.StatusReady}}, 10, 0)
	if err != nil {
		t.Fatalf("ListSites statuses: %v", err)
	}
	if len(sites) != 1 || sites[0].ID != b.ID {
		t.Fatalf("status filter mismatch: %+v", sites)
	}
	page, err := repo.ListSites(ctx, project, sitedom.SiteFilter{}, 2, 1)
	if err != nil {
		t.Fatalf("ListSites page: %v", err)
	}
	if len(page) != 2 || page[0].ID != b.ID || page[1].ID != a.ID {
		t.Fatalf("offset page mismatch: %+v", page)
	}
}

// TestSiteRepositoryNullLeadTags pins the NULL lead_tags read path: a site
// created without lead routing keeps the column NULL, and every read — find,
// list, claim — must succeed. A plain json.RawMessage cannot hold a NULL, so
// the scan used to fail on every sites SELECT (the "site not found" outage).
func TestSiteRepositoryNullLeadTags(t *testing.T) {
	db := newIAMPGTestDB(t)
	repo := NewSiteRepository(db)
	fx := newSiteFx(t, db)
	ctx := t.Context()

	project := fx.fx.project()
	site := fx.newSite(project, "Leads", "leads")
	if err := repo.CreateSite(ctx, site); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	// The column really is NULL — not an empty array.
	var raw *json.RawMessage
	if err := db.GetContext(ctx, &raw, `SELECT lead_tags FROM sites WHERE id = $1`, site.ID.String()); err != nil {
		t.Fatalf("read raw lead_tags: %v", err)
	}
	if raw != nil {
		t.Fatalf("a site without routing must keep lead_tags NULL, got %s", *raw)
	}

	got, err := repo.FindSiteByID(ctx, site.ID)
	if err != nil {
		t.Fatalf("FindSiteByID on a NULL lead_tags row: %v", err)
	}
	if got.LeadTags != nil {
		t.Fatalf("LeadTags must read back nil, got %+v", got.LeadTags)
	}

	list, err := repo.ListSites(ctx, project, sitedom.SiteFilter{}, 10, 0)
	if err != nil {
		t.Fatalf("ListSites on a NULL lead_tags row: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("ListSites = %d, want 1", len(list))
	}

	// Configured tags round-trip; clearing them returns the column to NULL.
	if err := repo.SetSiteLeadRouting(ctx, site.ID, nil, []string{"vip", "web"}, nil); err != nil {
		t.Fatalf("SetSiteLeadRouting: %v", err)
	}
	got, err = repo.FindSiteByID(ctx, site.ID)
	if err != nil {
		t.Fatalf("FindSiteByID with tags: %v", err)
	}
	if len(got.LeadTags) != 2 || got.LeadTags[0] != "vip" || got.LeadTags[1] != "web" {
		t.Fatalf("lead tags round-trip mismatch: %+v", got.LeadTags)
	}
	if err := repo.SetSiteLeadRouting(ctx, site.ID, nil, nil, nil); err != nil {
		t.Fatalf("SetSiteLeadRouting clear: %v", err)
	}
	got, err = repo.FindSiteByID(ctx, site.ID)
	if err != nil {
		t.Fatalf("FindSiteByID after clearing tags: %v", err)
	}
	if got.LeadTags != nil {
		t.Fatalf("cleared tags must read back nil, got %+v", got.LeadTags)
	}
}

func TestSiteRepositoryClaimForProvisioning(t *testing.T) {
	db := newIAMPGTestDB(t)
	repo := NewSiteRepository(db)
	fx := newSiteFx(t, db)
	ctx := t.Context()

	// Nothing awaiting.
	got, err := repo.ClaimSiteForProvisioning(ctx, time.Hour)
	if err != nil {
		t.Fatalf("ClaimSiteForProvisioning empty: %v", err)
	}
	if got != nil {
		t.Fatalf("claim of an empty queue must return nil, got %+v", got)
	}

	project := fx.fx.project()
	oldest := fx.newSite(project, "Oldest", "oldest")
	newer := fx.newSite(project, "Newer", "newer")
	for _, s := range []*sitedom.Site{oldest, newer} {
		if err := repo.CreateSite(ctx, s); err != nil {
			t.Fatalf("CreateSite: %v", err)
		}
	}
	// Force a deterministic claim order regardless of clock resolution
	// (CreateSite writes created_at explicitly, so this must follow it).
	pgExec(t, db, `UPDATE sites SET created_at = $2 WHERE id = $1`, oldest.ID, time.Now().UTC().Add(-time.Hour))
	pgExec(t, db, `UPDATE sites SET created_at = $2 WHERE id = $1`, newer.ID, time.Now().UTC())
	// A deleted row must never be claimed.
	dead := fx.newSite(project, "Dead", "dead")
	if err := repo.CreateSite(ctx, dead); err != nil {
		t.Fatalf("CreateSite dead: %v", err)
	}
	if err := repo.SoftDeleteSite(ctx, dead.ID); err != nil {
		t.Fatalf("SoftDeleteSite: %v", err)
	}

	got, err = repo.ClaimSiteForProvisioning(ctx, time.Hour)
	if err != nil {
		t.Fatalf("ClaimSiteForProvisioning: %v", err)
	}
	if got == nil || got.ID != oldest.ID {
		t.Fatalf("claim must take the oldest creating site, got %+v", got)
	}
	if got.Status != sitedom.StatusProvisioning {
		t.Fatalf("claimed site must be provisioning, got %q", got.Status)
	}

	// The next claim takes the second site; a lease older than the reclaim
	// window is picked back up even while still 'provisioning'.
	got, err = repo.ClaimSiteForProvisioning(ctx, time.Hour)
	if err != nil {
		t.Fatalf("ClaimSiteForProvisioning second: %v", err)
	}
	if got == nil || got.ID != newer.ID {
		t.Fatalf("second claim must take the newer site, got %+v", got)
	}
	pgExec(t, db, `UPDATE sites SET updated_at = NOW() - INTERVAL '2 hours' WHERE id = $1`, newer.ID)
	got, err = repo.ClaimSiteForProvisioning(ctx, time.Hour)
	if err != nil {
		t.Fatalf("ClaimSiteForProvisioning reclaim: %v", err)
	}
	if got == nil || got.ID != newer.ID {
		t.Fatalf("stale lease must be reclaimed, got %+v", got)
	}
	// Queue drained (only the deleted row remains, and it must stay invisible).
	got, err = repo.ClaimSiteForProvisioning(ctx, time.Hour)
	if err != nil {
		t.Fatalf("ClaimSiteForProvisioning drained: %v", err)
	}
	if got != nil {
		t.Fatalf("deleted site must never be claimed, got %+v", got)
	}
}

func TestSiteRepositoryStatusAndLinks(t *testing.T) {
	db := newIAMPGTestDB(t)
	repo := NewSiteRepository(db)
	fx := newSiteFx(t, db)
	ctx := t.Context()

	project := fx.fx.project()
	site := fx.newSite(project, "Links", "links")
	if err := repo.CreateSite(ctx, site); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	repoID := fx.repository(project)
	envID := fx.environment(project)
	nodeID := uuid.New()
	creator := uuid.New()

	errMsg := "scaffold failed"
	if err := repo.UpdateSiteStatus(ctx, site.ID, sitedom.StatusError, &errMsg); err != nil {
		t.Fatalf("UpdateSiteStatus: %v", err)
	}
	if err := repo.SetSiteRepository(ctx, site.ID, &repoID); err != nil {
		t.Fatalf("SetSiteRepository: %v", err)
	}
	if err := repo.SetSiteEnvironment(ctx, site.ID, &envID); err != nil {
		t.Fatalf("SetSiteEnvironment: %v", err)
	}
	if err := repo.SetSiteIngestNode(ctx, site.ID, &nodeID); err != nil {
		t.Fatalf("SetSiteIngestNode: %v", err)
	}

	got, err := repo.FindSiteByID(ctx, site.ID)
	if err != nil {
		t.Fatalf("FindSiteByID: %v", err)
	}
	if got.Status != sitedom.StatusError || got.ErrorMessage == nil || *got.ErrorMessage != errMsg {
		t.Fatalf("status/error mismatch: %+v", got)
	}
	if got.RepositoryID == nil || *got.RepositoryID != repoID {
		t.Fatalf("repository link mismatch: %+v", got)
	}
	if got.EnvironmentID == nil || *got.EnvironmentID != envID {
		t.Fatalf("environment link mismatch: %+v", got)
	}
	if got.IngestNodeID == nil || *got.IngestNodeID != nodeID {
		t.Fatalf("ingest node mismatch: %+v", got)
	}

	// UpdateSite writes the mutable fields back.
	got.Name = "Links renamed"
	got.Status = sitedom.StatusReady
	got.ErrorMessage = nil
	got.CreatedBy = &creator
	if err := repo.UpdateSite(ctx, got); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}
	after, err := repo.FindSiteByID(ctx, site.ID)
	if err != nil {
		t.Fatalf("FindSiteByID after update: %v", err)
	}
	if after.Name != "Links renamed" || after.Status != sitedom.StatusReady || after.ErrorMessage != nil {
		t.Fatalf("UpdateSite mismatch: %+v", after)
	}

	// Unlinking keeps the row; deleting the environment nulls the link.
	if err := repo.SetSiteEnvironment(ctx, site.ID, nil); err != nil {
		t.Fatalf("SetSiteEnvironment nil: %v", err)
	}
	after, err = repo.FindSiteByID(ctx, site.ID)
	if err != nil {
		t.Fatalf("FindSiteByID after unlink: %v", err)
	}
	if after.EnvironmentID != nil {
		t.Fatalf("environment link must be nil after unlink: %+v", after)
	}
	pgExec(t, db, `DELETE FROM environments WHERE id = $1`, envID)
	after, err = repo.FindSiteByID(ctx, site.ID)
	if err != nil {
		t.Fatalf("FindSiteByID after env delete: %v", err)
	}
	if after.EnvironmentID != nil {
		t.Fatalf("environment deletion must SET NULL the link: %+v", after)
	}
}

func TestSiteRepositoryPublishTargets(t *testing.T) {
	db := newIAMPGTestDB(t)
	repo := NewSiteRepository(db)
	fx := newSiteFx(t, db)
	ctx := t.Context()

	project := fx.fx.project()
	other := fx.fx.project()
	now := time.Now().UTC().Truncate(time.Millisecond)

	wide := &sitedom.SitePublishTarget{
		ID:        uuid.New(),
		ProjectID: nil,
		Name:      "Workspace CDN",
		Kind:      sitedom.TargetKindHTTP,
		Config:    []byte(`{"url":"https://example.invalid"}`),
		CreatedAt: now,
		UpdatedAt: now,
	}
	own := &sitedom.SitePublishTarget{
		ID:        uuid.New(),
		ProjectID: &project,
		Name:      "Project SSH",
		Kind:      sitedom.TargetKindSSH,
		Config:    []byte(`{"host":"example.invalid"}`),
		Secret:    "sealed",
		CreatedAt: now,
		UpdatedAt: now,
	}
	foreign := &sitedom.SitePublishTarget{
		ID:        uuid.New(),
		ProjectID: &other,
		Name:      "Elsewhere",
		Kind:      sitedom.TargetKindHTTP,
		CreatedAt: now,
		UpdatedAt: now,
	}
	for _, target := range []*sitedom.SitePublishTarget{wide, own, foreign} {
		if err := repo.CreatePublishTarget(ctx, target); err != nil {
			t.Fatalf("CreatePublishTarget: %v", err)
		}
	}

	// Visibility: workspace-wide rows plus the project's own, never others'.
	list, err := repo.ListPublishTargets(ctx, project)
	if err != nil {
		t.Fatalf("ListPublishTargets: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("listing must show wide + own targets, got %d", len(list))
	}
	got, err := repo.FindVisiblePublishTarget(ctx, project, own.ID)
	if err != nil {
		t.Fatalf("FindVisiblePublishTarget own: %v", err)
	}
	if got.Secret != "sealed" {
		t.Fatalf("target secret mismatch: %+v", got)
	}
	// JSONB normalizes whitespace, so compare the decoded shape.
	var cfg map[string]any
	if err := json.Unmarshal(got.Config, &cfg); err != nil {
		t.Fatalf("target config must be valid JSON: %v", err)
	}
	if cfg["host"] != "example.invalid" {
		t.Fatalf("target config mismatch: %s", got.Config)
	}
	if _, err := repo.FindVisiblePublishTarget(ctx, other, own.ID); !errors.Is(err, sitedom.ErrPublishTargetNotFound) {
		t.Fatalf("cross-project target must be invisible, got %v", err)
	}
	if _, err := repo.FindPublishTargetByID(ctx, uuid.New()); !errors.Is(err, sitedom.ErrPublishTargetNotFound) {
		t.Fatalf("missing target must be ErrPublishTargetNotFound, got %v", err)
	}

	// Names are unique per scope among live rows.
	dup := &sitedom.SitePublishTarget{
		ID: uuid.New(), ProjectID: &project, Name: "project ssh", Kind: sitedom.TargetKindSSH,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := repo.CreatePublishTarget(ctx, dup); !errors.Is(err, sitedom.ErrPublishTargetNameTaken) {
		t.Fatalf("duplicate target name must be ErrPublishTargetNameTaken, got %v", err)
	}

	// Update and soft delete; a deleted target's name frees up.
	own.Name = "Project SSH renamed"
	if err := repo.UpdatePublishTarget(ctx, own); err != nil {
		t.Fatalf("UpdatePublishTarget: %v", err)
	}
	if err := repo.SoftDeletePublishTarget(ctx, own.ID); err != nil {
		t.Fatalf("SoftDeletePublishTarget: %v", err)
	}
	if _, err := repo.FindVisiblePublishTarget(ctx, project, own.ID); !errors.Is(err, sitedom.ErrPublishTargetNotFound) {
		t.Fatalf("deleted target must be invisible, got %v", err)
	}
	reborn := &sitedom.SitePublishTarget{
		ID: uuid.New(), ProjectID: &project, Name: "PROJECT SSH RENAMED", Kind: sitedom.TargetKindSSH,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := repo.CreatePublishTarget(ctx, reborn); err != nil {
		t.Fatalf("reusing a freed target name: %v", err)
	}
}

func TestSiteRepositoryDeploys(t *testing.T) {
	db := newIAMPGTestDB(t)
	repo := NewSiteRepository(db)
	fx := newSiteFx(t, db)
	ctx := t.Context()

	project := fx.fx.project()
	site := fx.newSite(project, "Deploys", "deploys")
	if err := repo.CreateSite(ctx, site); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	target := &sitedom.SitePublishTarget{
		ID: uuid.New(), Name: "Ledger target", Kind: sitedom.TargetKindHTTP,
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	if err := repo.CreatePublishTarget(ctx, target); err != nil {
		t.Fatalf("CreatePublishTarget: %v", err)
	}

	now := time.Now().UTC()
	first := &sitedom.SiteDeploy{
		ID: uuid.New(), SiteID: site.ID, TargetID: &target.ID, CommitSHA: "abc123",
		Status: sitedom.DeployStatusPending, CreatedAt: now.Add(-time.Minute), UpdatedAt: now.Add(-time.Minute),
	}
	second := &sitedom.SiteDeploy{
		ID: uuid.New(), SiteID: site.ID, Status: sitedom.DeployStatusPending,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := repo.CreateDeploy(ctx, first); err != nil {
		t.Fatalf("CreateDeploy first: %v", err)
	}
	if err := repo.CreateDeploy(ctx, second); err != nil {
		t.Fatalf("CreateDeploy second: %v", err)
	}

	list, err := repo.ListDeploys(ctx, site.ID, 10, 0)
	if err != nil {
		t.Fatalf("ListDeploys: %v", err)
	}
	if len(list) != 2 || list[0].ID != second.ID || list[1].ID != first.ID {
		t.Fatalf("deploys must be newest first: %+v", list)
	}
	if list[1].TargetID == nil || *list[1].TargetID != target.ID || list[1].CommitSHA != "abc123" {
		t.Fatalf("deploy round-trip mismatch: %+v", list[1])
	}

	errMsg := "connection refused"
	if err := repo.UpdateDeployStatus(ctx, first.ID, sitedom.DeployStatusFailed, &errMsg); err != nil {
		t.Fatalf("UpdateDeployStatus: %v", err)
	}
	after, err := repo.ListDeploys(ctx, site.ID, 10, 0)
	if err != nil {
		t.Fatalf("ListDeploys after status: %v", err)
	}
	if after[1].Status != sitedom.DeployStatusFailed || after[1].ErrorMessage == nil || *after[1].ErrorMessage != errMsg {
		t.Fatalf("deploy status update mismatch: %+v", after[1])
	}

	// Deleting the target keeps the history via SET NULL.
	if err := repo.SoftDeletePublishTarget(ctx, target.ID); err != nil {
		t.Fatalf("SoftDeletePublishTarget: %v", err)
	}
	pgExec(t, db, `DELETE FROM site_publish_targets WHERE id = $1`, target.ID)
	after, err = repo.ListDeploys(ctx, site.ID, 10, 0)
	if err != nil {
		t.Fatalf("ListDeploys after target delete: %v", err)
	}
	if after[1].TargetID != nil {
		t.Fatalf("target deletion must SET NULL the deploy link: %+v", after[1])
	}

	// Deploys of another site never leak in.
	otherSite := fx.newSite(project, "Other", "other")
	if err := repo.CreateSite(ctx, otherSite); err != nil {
		t.Fatalf("CreateSite other: %v", err)
	}
	list, err = repo.ListDeploys(ctx, otherSite.ID, 10, 0)
	if err != nil {
		t.Fatalf("ListDeploys other site: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("other site must see no deploys: %+v", list)
	}
}

func TestSiteRepositoryContentSchemas(t *testing.T) {
	db := newIAMPGTestDB(t)
	repo := NewSiteRepository(db)
	fx := newSiteFx(t, db)
	ctx := t.Context()

	project := fx.fx.project()
	site := fx.newSite(project, "Marketing", "marketing")
	if err := repo.CreateSite(ctx, site); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	// A site that never dumped reports ErrContentSchemaMissing.
	if _, err := repo.GetContentSchema(ctx, site.ID); !errors.Is(err, sitedom.ErrContentSchemaMissing) {
		t.Fatalf("missing dump must be ErrContentSchemaMissing, got %v", err)
	}

	dump := &sitedom.ContentSchemaDump{
		Collections: []sitedom.ContentCollection{
			{
				Name:       "posts",
				Schema:     json.RawMessage(`{"type":"object","properties":{"title":{"type":"string"}},"required":["title"]}`),
				EntryPaths: []string{"posts/first.json", "posts/second.md"},
			},
		},
		DumpedAt: time.Now().UTC().Truncate(time.Millisecond),
	}
	if err := repo.PutContentSchema(ctx, site.ID, dump); err != nil {
		t.Fatalf("PutContentSchema: %v", err)
	}

	// Postgres normalizes JSONB whitespace — compare the decoded shape,
	// never the raw strings.
	got, err := repo.GetContentSchema(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetContentSchema: %v", err)
	}
	if len(got.Collections) != 1 {
		t.Fatalf("collections = %+v", got.Collections)
	}
	col := got.Collections[0]
	if col.Name != "posts" || len(col.EntryPaths) != 2 || col.EntryPaths[1] != "posts/second.md" {
		t.Fatalf("collection round-trip mismatch: %+v", col)
	}
	var schema map[string]any
	if err := json.Unmarshal(col.Schema, &schema); err != nil {
		t.Fatalf("schema is not valid JSON: %v", err)
	}
	if schema["type"] != "object" {
		t.Fatalf("schema mismatch: %s", col.Schema)
	}
	if !got.DumpedAt.Equal(dump.DumpedAt) {
		t.Fatalf("dumped_at = %v, want %v", got.DumpedAt, dump.DumpedAt)
	}

	// The upsert replaces the single row per site — the latest dump wins.
	second := &sitedom.ContentSchemaDump{
		Collections: []sitedom.ContentCollection{
			{Name: "pages", Schema: json.RawMessage(`{"type":"object","properties":{},"required":[]}`), EntryPaths: []string{}},
		},
		DumpedAt: dump.DumpedAt.Add(time.Hour),
	}
	if err := repo.PutContentSchema(ctx, site.ID, second); err != nil {
		t.Fatalf("PutContentSchema second: %v", err)
	}
	got, err = repo.GetContentSchema(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetContentSchema after upsert: %v", err)
	}
	if len(got.Collections) != 1 || got.Collections[0].Name != "pages" {
		t.Fatalf("upsert must keep exactly one row: %+v", got.Collections)
	}
	var count int
	if err := db.GetContext(ctx, &count, `SELECT COUNT(*) FROM site_content_schemas WHERE site_id = $1`, site.ID); err != nil {
		t.Fatalf("count cache rows: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected one cache row per site, got %d", count)
	}

	// Deleting the site cascades the cache row away.
	if err := repo.SoftDeleteSite(ctx, site.ID); err != nil {
		t.Fatalf("SoftDeleteSite: %v", err)
	}
	pgExec(t, db, `DELETE FROM sites WHERE id = $1`, site.ID)
	if _, err := repo.GetContentSchema(ctx, site.ID); !errors.Is(err, sitedom.ErrContentSchemaMissing) {
		t.Fatalf("cascade delete must remove the cache row, got %v", err)
	}
}
