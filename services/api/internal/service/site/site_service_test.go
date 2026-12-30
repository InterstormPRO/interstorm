package sitesvc

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// -------------------------------------------------------------------------
// Fake repository
// -------------------------------------------------------------------------

type fakeSiteRepo struct {
	sites     map[uuid.UUID]*sitedom.Site
	targets   map[uuid.UUID]*sitedom.SitePublishTarget
	deploys   map[uuid.UUID]*sitedom.SiteDeploy
	imports   map[uuid.UUID]*sitedom.SiteImport
	envLinks  map[uuid.UUID]*uuid.UUID
	schemas   map[uuid.UUID]*sitedom.ContentSchemaDump
	images    map[uuid.UUID]*sitedom.SiteImagesDump
	forms     map[uuid.UUID]*sitedom.SiteForm
	formOrder map[uuid.UUID][]uuid.UUID

	// mu guards deploys, schemas and images — the publish pass updates ledger rows
	// and the stale-while-revalidate refreshes rewrite both caches from their own
	// goroutine while tests poll them.
	mu sync.Mutex

	createErr error
	// claims records how many times the worker's claim ran.
	claims int
	// staleImportSweeps records the threshold of every interrupted-import sweep,
	// so a test can tell the startup grace from the steady-state window.
	staleImportSweeps []time.Time
	// staleImportErr makes FailStaleSiteImports report a failure.
	staleImportErr error
}

func newFakeSiteRepo() *fakeSiteRepo {
	return &fakeSiteRepo{
		sites:     map[uuid.UUID]*sitedom.Site{},
		targets:   map[uuid.UUID]*sitedom.SitePublishTarget{},
		deploys:   map[uuid.UUID]*sitedom.SiteDeploy{},
		imports:   map[uuid.UUID]*sitedom.SiteImport{},
		envLinks:  map[uuid.UUID]*uuid.UUID{},
		schemas:   map[uuid.UUID]*sitedom.ContentSchemaDump{},
		images:    map[uuid.UUID]*sitedom.SiteImagesDump{},
		forms:     map[uuid.UUID]*sitedom.SiteForm{},
		formOrder: map[uuid.UUID][]uuid.UUID{},
	}
}

func (f *fakeSiteRepo) GetContentSchema(_ context.Context, siteID uuid.UUID) (*sitedom.ContentSchemaDump, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	dump, ok := f.schemas[siteID]
	if !ok {
		return nil, sitedom.ErrContentSchemaMissing
	}
	return dump, nil
}

func (f *fakeSiteRepo) PutContentSchema(_ context.Context, siteID uuid.UUID, dump *sitedom.ContentSchemaDump) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.schemas[siteID] = dump
	return nil
}

// schemaSnapshot returns the cached schema dump for test polling; nil when the
// cache row is gone.
func (f *fakeSiteRepo) schemaSnapshot(siteID uuid.UUID) *sitedom.ContentSchemaDump {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.schemas[siteID]
}

func (f *fakeSiteRepo) GetSiteImagesCache(_ context.Context, siteID uuid.UUID) (*sitedom.SiteImagesDump, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	dump, ok := f.images[siteID]
	if !ok {
		return nil, sitedom.ErrSiteImagesCacheMissing
	}
	return dump, nil
}

func (f *fakeSiteRepo) PutSiteImagesCache(_ context.Context, siteID uuid.UUID, dump *sitedom.SiteImagesDump) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.images[siteID] = dump
	return nil
}

func (f *fakeSiteRepo) DeleteSiteImagesCache(_ context.Context, siteID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.images, siteID)
	return nil
}

// imagesCacheGone reports whether the site has no cached listing, which is what a
// mutation is supposed to leave behind.
func (f *fakeSiteRepo) imagesCacheGone(siteID uuid.UUID) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.images[siteID]
	return !ok
}

func (f *fakeSiteRepo) ListSites(_ context.Context, projectID uuid.UUID, _ sitedom.SiteFilter, limit, offset int) ([]*sitedom.Site, error) {
	var out []*sitedom.Site
	for _, s := range f.sites {
		if s.ProjectID == projectID && s.DeletedAt == nil {
			out = append(out, s)
		}
	}
	if offset >= len(out) {
		return nil, nil
	}
	out = out[offset:]
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeSiteRepo) CountSites(_ context.Context, projectID uuid.UUID, _ sitedom.SiteFilter) (int64, error) {
	var n int64
	for _, s := range f.sites {
		if s.ProjectID == projectID && s.DeletedAt == nil {
			n++
		}
	}
	return n, nil
}

func (f *fakeSiteRepo) FindSiteByID(_ context.Context, id uuid.UUID) (*sitedom.Site, error) {
	s, ok := f.sites[id]
	if !ok {
		return nil, sitedom.ErrSiteNotFound
	}
	return s, nil
}

func (f *fakeSiteRepo) FindVisibleSiteInProject(_ context.Context, projectID, siteID uuid.UUID) (*sitedom.Site, error) {
	s, ok := f.sites[siteID]
	if !ok || s.ProjectID != projectID || s.DeletedAt != nil {
		return nil, sitedom.ErrSiteNotFound
	}
	return s, nil
}

func (f *fakeSiteRepo) FindSiteByRepository(_ context.Context, repositoryID uuid.UUID) (*sitedom.Site, error) {
	for _, s := range f.sites {
		if s.DeletedAt != nil || s.RepositoryID == nil || *s.RepositoryID != repositoryID {
			continue
		}
		return s, nil
	}
	return nil, nil
}

// The AI-materials ledger (migration 000146) — stubs keeping the fake a
// Repository; the documents' own tests build their own fakes.
func (f *fakeSiteRepo) ListSiteAIDocuments(_ context.Context, _ uuid.UUID, _, _ int) ([]*sitedom.SiteAIDocument, error) {
	return nil, nil
}

func (f *fakeSiteRepo) CountSiteAIDocuments(_ context.Context, _ uuid.UUID) (int64, error) {
	return 0, nil
}

func (f *fakeSiteRepo) FindSiteAIDocumentByID(_ context.Context, _, _ uuid.UUID) (*sitedom.SiteAIDocument, error) {
	return nil, sitedom.ErrSiteAIDocumentNotFound
}

func (f *fakeSiteRepo) CreateSiteAIDocument(_ context.Context, _ *sitedom.SiteAIDocument) error {
	return nil
}

func (f *fakeSiteRepo) UpdateSiteAIDocument(_ context.Context, _ *sitedom.SiteAIDocument) error {
	return nil
}

func (f *fakeSiteRepo) DeleteSiteAIDocument(_ context.Context, _, _ uuid.UUID) error {
	return nil
}

// The named forms (migration 000152) are an in-memory store rather than stubs:
// a form's row is what the kit pass and the panel both read, and the service's
// tests drive the whole create/destination/delete cycle through it. formOrder
// keeps one site's forms in creation order, which a map cannot.
func (f *fakeSiteRepo) ListSiteForms(_ context.Context, siteID uuid.UUID) ([]*sitedom.SiteForm, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]*sitedom.SiteForm, 0, len(f.formOrder[siteID]))
	for _, id := range f.formOrder[siteID] {
		if form, ok := f.forms[id]; ok {
			out = append(out, form)
		}
	}
	return out, nil
}

func (f *fakeSiteRepo) FindSiteFormByID(_ context.Context, siteID, formID uuid.UUID) (*sitedom.SiteForm, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	form, ok := f.forms[formID]
	if !ok || form.SiteID != siteID {
		return nil, sitedom.ErrSiteFormNotFound
	}
	return form, nil
}

func (f *fakeSiteRepo) FindSiteFormBySlug(_ context.Context, siteID uuid.UUID, slug string) (*sitedom.SiteForm, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, id := range f.formOrder[siteID] {
		if form := f.forms[id]; form.Slug == slug {
			return form, nil
		}
	}
	return nil, nil
}

func (f *fakeSiteRepo) CountSiteForms(_ context.Context, siteID uuid.UUID) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return int64(len(f.formOrder[siteID])), nil
}

func (f *fakeSiteRepo) CreateSiteForm(_ context.Context, form *sitedom.SiteForm) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, exists := f.forms[form.ID]; exists {
		return errors.New("duplicate form id")
	}
	for _, id := range f.formOrder[form.SiteID] {
		if f.forms[id].Slug == form.Slug {
			return sitedom.ErrSiteFormSlugTaken
		}
	}
	f.forms[form.ID] = form
	f.formOrder[form.SiteID] = append(f.formOrder[form.SiteID], form.ID)
	return nil
}

func (f *fakeSiteRepo) UpdateSiteForm(_ context.Context, form *sitedom.SiteForm) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.forms[form.ID]; !ok {
		return sitedom.ErrSiteFormNotFound
	}
	f.forms[form.ID] = form
	return nil
}

func (f *fakeSiteRepo) SetSiteFormDestination(_ context.Context, formID uuid.UUID, dest sitedom.SiteFormDestination) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	form, ok := f.forms[formID]
	if !ok {
		return sitedom.ErrSiteFormNotFound
	}
	form.DestinationKind = dest.Kind
	form.LeadProjectID = dest.LeadProjectID
	form.LeadTags = dest.LeadTags
	form.LeadAssigneeID = dest.LeadAssigneeID
	form.LeadTaskTypeID = dest.LeadTaskTypeID
	form.LeadDueDays = dest.LeadDueDays
	form.LeadNotifyEmails = dest.LeadNotifyEmails
	form.AutomationID = dest.AutomationID
	form.NodeID = dest.NodeID
	form.SealedToken = dest.SealedToken
	return nil
}

func (f *fakeSiteRepo) DeleteSiteForm(_ context.Context, siteID, formID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	form, ok := f.forms[formID]
	if !ok || form.SiteID != siteID {
		return sitedom.ErrSiteFormNotFound
	}
	delete(f.forms, formID)
	ids := f.formOrder[siteID]
	for i, id := range ids {
		if id == formID {
			f.formOrder[siteID] = append(ids[:i], ids[i+1:]...)
			break
		}
	}
	return nil
}

func (f *fakeSiteRepo) ClaimSiteForProvisioning(_ context.Context, _ time.Duration) (*sitedom.Site, error) {
	f.claims++
	for _, s := range f.sites {
		if s.DeletedAt == nil && s.Status == sitedom.StatusCreating {
			s.Status = sitedom.StatusProvisioning
			return s, nil
		}
	}
	return nil, nil
}

func (f *fakeSiteRepo) CreateSite(_ context.Context, s *sitedom.Site) error {
	if f.createErr != nil {
		return f.createErr
	}
	if s.Status == "" {
		return errors.New("fake: status must be set explicitly")
	}
	f.sites[s.ID] = s
	return nil
}

func (f *fakeSiteRepo) UpdateSite(_ context.Context, s *sitedom.Site) error {
	f.sites[s.ID] = s
	return nil
}

func (f *fakeSiteRepo) UpdateSiteStatus(_ context.Context, id uuid.UUID, status string, errMsg *string) error {
	s, ok := f.sites[id]
	if !ok {
		return sitedom.ErrSiteNotFound
	}
	s.Status = status
	s.ErrorMessage = errMsg
	return nil
}

func (f *fakeSiteRepo) SetSiteEnvironment(_ context.Context, id uuid.UUID, environmentID *uuid.UUID) error {
	f.envLinks[id] = environmentID
	if s, ok := f.sites[id]; ok {
		s.EnvironmentID = environmentID
	}
	return nil
}

func (f *fakeSiteRepo) SetSiteRepository(_ context.Context, id uuid.UUID, repositoryID *uuid.UUID) error {
	if s, ok := f.sites[id]; ok {
		s.RepositoryID = repositoryID
	}
	return nil
}

func (f *fakeSiteRepo) SetSiteIngestNode(_ context.Context, id uuid.UUID, nodeID *uuid.UUID) error {
	if s, ok := f.sites[id]; ok {
		s.IngestNodeID = nodeID
	}
	return nil
}

func (f *fakeSiteRepo) SetSiteLeadIntake(_ context.Context, id uuid.UUID, automationID, nodeID *uuid.UUID, sealedToken *string) error {
	if s, ok := f.sites[id]; ok {
		s.LeadAutomationID = automationID
		s.IngestNodeID = nodeID
		s.LeadSealedToken = sealedToken
	}
	return nil
}

func (f *fakeSiteRepo) SetSiteLeadRouting(_ context.Context, id uuid.UUID, projectID *uuid.UUID, tags []string, assigneeID *uuid.UUID) error {
	if s, ok := f.sites[id]; ok {
		s.LeadProjectID = projectID
		s.LeadTags = tags
		s.LeadAssigneeID = assigneeID
	}
	return nil
}

func (f *fakeSiteRepo) SoftDeleteSite(_ context.Context, id uuid.UUID) error {
	now := time.Now()
	if s, ok := f.sites[id]; ok {
		s.DeletedAt = &now
	}
	return nil
}

func (f *fakeSiteRepo) SlugTaken(_ context.Context, slug string) (bool, error) {
	// Instance-wide, not per project: a site's address is {slug}.<base domain>.
	for _, s := range f.sites {
		if s.DeletedAt == nil && s.Slug == slug {
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeSiteRepo) ListPublishTargets(_ context.Context, projectID uuid.UUID) ([]*sitedom.SitePublishTarget, error) {
	var out []*sitedom.SitePublishTarget
	for _, t := range f.targets {
		if t.DeletedAt == nil && (t.ProjectID == nil || *t.ProjectID == projectID) {
			out = append(out, t)
		}
	}
	return out, nil
}

func (f *fakeSiteRepo) FindPublishTargetByID(_ context.Context, id uuid.UUID) (*sitedom.SitePublishTarget, error) {
	t, ok := f.targets[id]
	if !ok {
		return nil, sitedom.ErrPublishTargetNotFound
	}
	return t, nil
}

func (f *fakeSiteRepo) FindVisiblePublishTarget(_ context.Context, projectID, targetID uuid.UUID) (*sitedom.SitePublishTarget, error) {
	t, ok := f.targets[targetID]
	if !ok || t.DeletedAt != nil {
		return nil, sitedom.ErrPublishTargetNotFound
	}
	if t.ProjectID != nil && *t.ProjectID != projectID {
		return nil, sitedom.ErrPublishTargetNotFound
	}
	return t, nil
}

func (f *fakeSiteRepo) CreatePublishTarget(_ context.Context, t *sitedom.SitePublishTarget) error {
	// A copy, like the real repository's record conversion — the service
	// keeps mutating its own entity (clearing the secret) after storing.
	c := *t
	f.targets[t.ID] = &c
	return nil
}

func (f *fakeSiteRepo) UpdatePublishTarget(_ context.Context, t *sitedom.SitePublishTarget) error {
	c := *t
	f.targets[t.ID] = &c
	return nil
}

func (f *fakeSiteRepo) SoftDeletePublishTarget(_ context.Context, id uuid.UUID) error {
	now := time.Now()
	if t, ok := f.targets[id]; ok {
		t.DeletedAt = &now
	}
	return nil
}

// The deploy methods are the real thing under mu: the publish pass runs on
// its own goroutine, so a test polling the ledger must not race the pass's
// status writes (the same copy-instead-of-store posture the target methods
// take).
func (f *fakeSiteRepo) ListDeploys(_ context.Context, siteID uuid.UUID, limit, offset int) ([]*sitedom.SiteDeploy, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*sitedom.SiteDeploy
	for _, d := range f.deploys {
		if d.SiteID == siteID {
			c := *d
			out = append(out, &c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	if offset >= len(out) {
		return nil, nil
	}
	out = out[offset:]
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// FailInterruptedDeploys closes the rows a restart abandoned, the way the
// repository does: every non-terminal row becomes a failure with the message.
func (f *fakeSiteRepo) FailInterruptedDeploys(_ context.Context, message string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var n int64
	for _, d := range f.deploys {
		if d.Status == sitedom.DeployStatusPending || d.Status == sitedom.DeployStatusRunning {
			d.Status = sitedom.DeployStatusFailed
			msg := message
			d.ErrorMessage = &msg
			n++
		}
	}
	return n, nil
}

// ListAutoPublishSites mirrors the reconcile's scan filter.
func (f *fakeSiteRepo) ListAutoPublishSites(_ context.Context) ([]*sitedom.Site, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*sitedom.Site
	for _, s := range f.sites {
		if s.Status == sitedom.StatusReady && s.AutoDeploy && s.HostingMode == sitedom.HostingModeInterstorm {
			c := *s
			out = append(out, &c)
		}
	}
	return out, nil
}

// mustCreateDeploy seeds the ledger directly, so a test starts from a history
// instead of running a whole publish to build one.
func (f *fakeSiteRepo) mustCreateDeploy(t *testing.T, d *sitedom.SiteDeploy) {
	t.Helper()
	if err := f.CreateDeploy(context.Background(), d); err != nil {
		t.Fatalf("seed deploy: %v", err)
	}
}

func (f *fakeSiteRepo) CreateDeploy(_ context.Context, d *sitedom.SiteDeploy) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := *d
	f.deploys[d.ID] = &c
	return nil
}

func (f *fakeSiteRepo) UpdateDeployStatus(_ context.Context, id uuid.UUID, status string, errMsg *string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if d, ok := f.deploys[id]; ok {
		d.Status = status
		d.ErrorMessage = errMsg
		d.UpdatedAt = time.Now()
	}
	return nil
}

// deploySnapshot returns a copy of one ledger row for test polling.
func (f *fakeSiteRepo) deploySnapshot(id uuid.UUID) (sitedom.SiteDeploy, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.deploys[id]
	if !ok {
		return sitedom.SiteDeploy{}, false
	}
	return *d, true
}

func (f *fakeSiteRepo) FindLatestSuccessfulDeploy(_ context.Context, siteID uuid.UUID) (*sitedom.SiteDeploy, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var newest *sitedom.SiteDeploy
	for _, d := range f.deploys {
		if d.SiteID != siteID || d.Status != sitedom.DeployStatusSuccess {
			continue
		}
		if newest == nil || d.CreatedAt.After(newest.CreatedAt) {
			c := *d
			newest = &c
		}
	}
	return newest, nil
}

func (f *fakeSiteRepo) FindDeployByID(_ context.Context, id uuid.UUID) (*sitedom.SiteDeploy, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.deploys[id]
	if !ok {
		return nil, sitedom.ErrDeployNotFound
	}
	c := *d
	return &c, nil
}

// The import ledger methods mirror the deploy ones: the pass updates its row
// from its own goroutine while tests poll it, so the same mu and the same
// copy-instead-of-store posture apply (slice L).
func (f *fakeSiteRepo) CreateSiteImport(_ context.Context, imp *sitedom.SiteImport) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := *imp
	c.Pages = append([]sitedom.SiteImportPageResult(nil), imp.Pages...)
	f.imports[imp.ID] = &c
	return nil
}

func (f *fakeSiteRepo) UpdateSiteImport(_ context.Context, imp *sitedom.SiteImport) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := *imp
	c.Pages = append([]sitedom.SiteImportPageResult(nil), imp.Pages...)
	f.imports[imp.ID] = &c
	return nil
}

func (f *fakeSiteRepo) FindSiteImportByID(_ context.Context, id uuid.UUID) (*sitedom.SiteImport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	imp, ok := f.imports[id]
	if !ok {
		return nil, sitedom.ErrImportNotFound
	}
	c := *imp
	return &c, nil
}

func (f *fakeSiteRepo) ListSiteImports(_ context.Context, siteID uuid.UUID, limit, offset int) ([]*sitedom.SiteImport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*sitedom.SiteImport
	for _, imp := range f.imports {
		if imp.SiteID == siteID {
			c := *imp
			out = append(out, &c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	if offset >= len(out) {
		return nil, nil
	}
	out = out[offset:]
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeSiteRepo) HasRunningSiteImport(_ context.Context, siteID uuid.UUID) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, imp := range f.imports {
		if imp.SiteID == siteID && (imp.Status == sitedom.ImportStatusPending || imp.Status == sitedom.ImportStatusRunning) {
			return true, nil
		}
	}
	return false, nil
}

// FailStaleSiteImports mirrors the real statement's semantics over the fake's
// rows, and records every call's threshold so a test can tell which sweep window
// was used.
func (f *fakeSiteRepo) FailStaleSiteImports(_ context.Context, updatedBefore time.Time, message string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.staleImportSweeps = append(f.staleImportSweeps, updatedBefore)
	var n int64
	for _, imp := range f.imports {
		if (imp.Status == sitedom.ImportStatusPending || imp.Status == sitedom.ImportStatusRunning) && imp.UpdatedAt.Before(updatedBefore) {
			imp.Status = sitedom.ImportStatusFailed
			msg := message
			imp.ErrorMessage = &msg
			n++
		}
	}
	return n, f.staleImportErr
}

// importSnapshot returns a copy of one import ledger row for test polling.
func (f *fakeSiteRepo) importSnapshot(id uuid.UUID) (sitedom.SiteImport, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	imp, ok := f.imports[id]
	if !ok {
		return sitedom.SiteImport{}, false
	}
	return *imp, true
}

// -------------------------------------------------------------------------
// CreateSite
// -------------------------------------------------------------------------

func TestCreateSite_WritesRowAndLinksEnvironment(t *testing.T) {
	repo := newFakeSiteRepo()
	envs := &fakeEnvService{}
	svc := New(repo, envs)
	projectID := uuid.New()

	site, err := svc.CreateSite(context.Background(), projectID, sitedom.CreateSiteInput{
		Name:    "Marketing",
		Slug:    "marketing",
		Starter: "blog",
	})
	if err != nil {
		t.Fatal(err)
	}
	if site.Status != sitedom.StatusCreating {
		t.Fatalf("status = %q, want creating — the claim path depends on it", site.Status)
	}
	if site.EnvironmentID == nil || *site.EnvironmentID != envs.lastCreatedID {
		t.Fatalf("environment not linked: %v", site.EnvironmentID)
	}
	if repo.envLinks[site.ID] == nil {
		t.Fatal("SetSiteEnvironment was not called")
	}
}

func TestCreateSite_DefaultsStarter(t *testing.T) {
	repo := newFakeSiteRepo()
	svc := New(repo, &fakeEnvService{})
	site, err := svc.CreateSite(context.Background(), uuid.New(), sitedom.CreateSiteInput{
		Name: "Landing", Slug: "landing",
	})
	if err != nil {
		t.Fatal(err)
	}
	if site.Starter != defaultStarter {
		t.Fatalf("starter = %q, want %q", site.Starter, defaultStarter)
	}
}

func TestCreateSite_DefaultsHostingModeInterstorm(t *testing.T) {
	repo := newFakeSiteRepo()
	svc := New(repo, &fakeEnvService{})
	site, err := svc.CreateSite(context.Background(), uuid.New(), sitedom.CreateSiteInput{
		Name: "Landing", Slug: "landing",
	})
	if err != nil {
		t.Fatal(err)
	}
	// A new site defaults to Interstorm hosting (the growth plan's variant A);
	// the migration's 'external' backfill belongs to pre-existing rows only.
	if site.HostingMode != sitedom.HostingModeInterstorm {
		t.Fatalf("hosting mode = %q, want %q", site.HostingMode, sitedom.HostingModeInterstorm)
	}
	// …and to publishing by itself, because that hosting is what the queue ships
	// to. The INSERT lists the column, so the migration's DEFAULT could not make
	// this true even though 000153 did it for every row that already existed.
	if !site.AutoDeploy {
		t.Fatal("auto-publish must be on for a new platform-hosted site")
	}
}

func TestCreateSite_Validation(t *testing.T) {
	projectID := uuid.New()
	cases := []struct {
		name string
		in   sitedom.CreateSiteInput
		want error
	}{
		{"empty name", sitedom.CreateSiteInput{Name: "  ", Slug: "x"}, sitedom.ErrSiteNameInvalid},
		{"bad slug", sitedom.CreateSiteInput{Name: "X", Slug: "Bad Slug!"}, sitedom.ErrSiteSlugInvalid},
		{"unknown starter", sitedom.CreateSiteInput{Name: "X", Slug: "x", Starter: "wordpress"}, sitedom.ErrStarterUnsupported},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := New(newFakeSiteRepo(), &fakeEnvService{})
			if _, err := svc.CreateSite(context.Background(), projectID, tc.in); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestCreateSite_SlugTaken(t *testing.T) {
	repo := newFakeSiteRepo()
	projectID := uuid.New()
	svc := New(repo, &fakeEnvService{})
	if _, err := svc.CreateSite(context.Background(), projectID, sitedom.CreateSiteInput{Name: "One", Slug: "one"}); err != nil {
		t.Fatal(err)
	}
	_, err := svc.CreateSite(context.Background(), projectID, sitedom.CreateSiteInput{Name: "Two", Slug: "one"})
	if !errors.Is(err, sitedom.ErrSiteSlugTaken) {
		t.Fatalf("err = %v, want slug taken", err)
	}
}

// A slug is the label of the address the site is served on, so it belongs to the
// whole instance: another project cannot take one a live site already answers on.
func TestCreateSite_SlugTakenInAnotherProject(t *testing.T) {
	repo := newFakeSiteRepo()
	svc := New(repo, &fakeEnvService{})
	if _, err := svc.CreateSite(context.Background(), uuid.New(), sitedom.CreateSiteInput{Name: "One", Slug: "one"}); err != nil {
		t.Fatal(err)
	}
	_, err := svc.CreateSite(context.Background(), uuid.New(), sitedom.CreateSiteInput{Name: "Two", Slug: "one"})
	if !errors.Is(err, sitedom.ErrSiteSlugTaken) {
		t.Fatalf("cross-project slug err = %v, want slug taken", err)
	}
}

// A site named after a service of the deployment would answer in its place, so
// those host labels stay off limits.
func TestCreateSite_ReservedSlug(t *testing.T) {
	svc := New(newFakeSiteRepo(), &fakeEnvService{})
	for _, slug := range []string{"api", "www", "gateway", "livekit"} {
		_, err := svc.CreateSite(context.Background(), uuid.New(), sitedom.CreateSiteInput{Name: "Site", Slug: slug})
		if !errors.Is(err, sitedom.ErrSiteSlugInvalid) {
			t.Fatalf("reserved slug %q err = %v, want slug invalid", slug, err)
		}
	}
}

func TestCreateSite_EnvironmentFailureParksSiteOnError(t *testing.T) {
	repo := newFakeSiteRepo()
	envs := &fakeEnvService{createErr: errors.New("agent-runner down")}
	svc := New(repo, envs)
	_, err := svc.CreateSite(context.Background(), uuid.New(), sitedom.CreateSiteInput{Name: "X", Slug: "x"})
	if err == nil {
		t.Fatal("expected error")
	}
	for _, s := range repo.sites {
		if s.Status != sitedom.StatusError || s.ErrorMessage == nil {
			t.Fatalf("site parked in %q with error %v, want error + message", s.Status, s.ErrorMessage)
		}
	}
}

// -------------------------------------------------------------------------
// DuplicateSite (growth-plan slice L, decision 12)
// -------------------------------------------------------------------------

// readySource is a site the duplication is allowed to copy from.
func readySource(t *testing.T, svc *Service, projectID uuid.UUID, name, slug, starter string) *sitedom.Site {
	t.Helper()
	site, err := svc.CreateSite(context.Background(), projectID, sitedom.CreateSiteInput{
		Name: name, Slug: slug, Starter: starter,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.repo.UpdateSiteStatus(context.Background(), site.ID, sitedom.StatusReady, nil); err != nil {
		t.Fatal(err)
	}
	return site
}

func TestDuplicateSite_CopiesStarterAndQueuesFreshRow(t *testing.T) {
	repo := newFakeSiteRepo()
	envs := &fakeEnvService{}
	svc := New(repo, envs)
	projectID := uuid.New()
	src := readySource(t, svc, projectID, "Marketing", "marketing", "blog")
	domain := "marketing.example.com"
	src.Domain = &domain
	src.PublicURL = strPtr("https://" + domain)
	src.AutoDeploy = true
	repoID := uuid.New()

	site, err := svc.DuplicateSite(context.Background(), projectID, src.ID, sitedom.DuplicateSiteInput{
		Name: "Marketing copy", Slug: "marketing-copy", RepositoryID: &repoID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if site.Status != sitedom.StatusCreating {
		t.Fatalf("status = %q, want creating — the worker has the copy path", site.Status)
	}
	if site.Starter != src.Starter {
		t.Fatalf("starter = %q, want the source's %q", site.Starter, src.Starter)
	}
	if site.CloneFromSiteID == nil || *site.CloneFromSiteID != src.ID {
		t.Fatalf("clone provenance = %v, want %v", site.CloneFromSiteID, src.ID)
	}
	if site.RepositoryID == nil || *site.RepositoryID != repoID {
		t.Fatalf("repository = %v, want the pre-created %v", site.RepositoryID, repoID)
	}
	// A duplicate is a new site: its own environment, no address, no domain,
	// no auto-deploy and no lead intake pointers (decisions 12 and 11).
	if site.EnvironmentID == nil || *site.EnvironmentID != envs.lastCreatedID {
		t.Fatalf("environment not linked: %v", site.EnvironmentID)
	}
	if *site.EnvironmentID == *src.EnvironmentID {
		t.Fatal("the copy must not share the source's environment")
	}
	if site.HostingMode != sitedom.HostingModeInterstorm || site.Domain != nil || site.PublicURL != nil {
		t.Fatalf("hosting carried over: %+v", site)
	}
	if site.AutoDeploy || site.IngestNodeID != nil || site.LeadAutomationID != nil || site.LeadSealedToken != nil {
		t.Fatalf("deploy/lead config carried over: %+v", site)
	}
	// The source row is untouched — duplicating never rewrites the original.
	if stored, err := repo.FindSiteByID(context.Background(), src.ID); err != nil {
		t.Fatal(err)
	} else if stored.Slug != "marketing" || stored.CloneFromSiteID != nil {
		t.Fatalf("source row changed: %+v", stored)
	}
}

func TestDuplicateSite_RequiresReadySource(t *testing.T) {
	repo := newFakeSiteRepo()
	svc := New(repo, &fakeEnvService{})
	projectID := uuid.New()
	site, err := svc.CreateSite(context.Background(), projectID, sitedom.CreateSiteInput{Name: "X", Slug: "x"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.DuplicateSite(context.Background(), projectID, site.ID, sitedom.DuplicateSiteInput{
		Name: "Y", Slug: "y",
	})
	if !errors.Is(err, sitedom.ErrSiteNotReady) {
		t.Fatalf("err = %v, want site not ready", err)
	}
}

func TestDuplicateSite_Validation(t *testing.T) {
	projectID := uuid.New()
	cases := []struct {
		name string
		in   sitedom.DuplicateSiteInput
		want error
	}{
		{"empty name", sitedom.DuplicateSiteInput{Name: "  ", Slug: "y"}, sitedom.ErrSiteNameInvalid},
		{"bad slug", sitedom.DuplicateSiteInput{Name: "Y", Slug: "Bad Slug!"}, sitedom.ErrSiteSlugInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := New(newFakeSiteRepo(), &fakeEnvService{})
			src := readySource(t, svc, projectID, "X", "x", "minimal")
			if _, err := svc.DuplicateSite(context.Background(), projectID, src.ID, tc.in); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestDuplicateSite_SlugTaken(t *testing.T) {
	repo := newFakeSiteRepo()
	svc := New(repo, &fakeEnvService{})
	projectID := uuid.New()
	src := readySource(t, svc, projectID, "Marketing", "marketing", "minimal")
	if _, err := svc.CreateSite(context.Background(), projectID, sitedom.CreateSiteInput{Name: "Other", Slug: "other"}); err != nil {
		t.Fatal(err)
	}
	_, err := svc.DuplicateSite(context.Background(), projectID, src.ID, sitedom.DuplicateSiteInput{
		Name: "Third", Slug: "other",
	})
	if !errors.Is(err, sitedom.ErrSiteSlugTaken) {
		t.Fatalf("err = %v, want slug taken", err)
	}
}

func TestDuplicateSite_SiteNotFound(t *testing.T) {
	svc := New(newFakeSiteRepo(), &fakeEnvService{})
	_, err := svc.DuplicateSite(context.Background(), uuid.New(), uuid.New(), sitedom.DuplicateSiteInput{
		Name: "Y", Slug: "y",
	})
	if !errors.Is(err, sitedom.ErrSiteNotFound) {
		t.Fatalf("err = %v, want site not found", err)
	}
}

func TestDuplicateSite_EnvironmentFailureParksSiteOnError(t *testing.T) {
	repo := newFakeSiteRepo()
	svc := New(repo, &fakeEnvService{})
	projectID := uuid.New()
	src := readySource(t, svc, projectID, "X", "x", "minimal")
	svc.envs = &fakeEnvService{createErr: errors.New("agent-runner down")}
	_, err := svc.DuplicateSite(context.Background(), projectID, src.ID, sitedom.DuplicateSiteInput{
		Name: "Y", Slug: "y",
	})
	if err == nil {
		t.Fatal("expected error")
	}
	// Only the copy is parked — the source stays ready.
	for _, s := range repo.sites {
		if s.ID == src.ID {
			continue
		}
		if s.Status != sitedom.StatusError || s.ErrorMessage == nil {
			t.Fatalf("copy parked in %q with error %v", s.Status, s.ErrorMessage)
		}
	}
	if stored := repo.sites[src.ID]; stored.Status != sitedom.StatusReady {
		t.Fatalf("source status = %q, want ready", stored.Status)
	}
}

// -------------------------------------------------------------------------
// RetryProvisioning / delete
// -------------------------------------------------------------------------

func TestRetryProvisioning_OnlyFromError(t *testing.T) {
	repo := newFakeSiteRepo()
	projectID := uuid.New()
	svc := New(repo, &fakeEnvService{})
	site, err := svc.CreateSite(context.Background(), projectID, sitedom.CreateSiteInput{Name: "X", Slug: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RetryProvisioning(context.Background(), projectID, site.ID); !errors.Is(err, sitedom.ErrSiteNotRetryable) {
		t.Fatalf("creating site: err = %v, want not retryable", err)
	}
	errMsg := "boom"
	_ = repo.UpdateSiteStatus(context.Background(), site.ID, sitedom.StatusError, &errMsg)
	after, err := svc.RetryProvisioning(context.Background(), projectID, site.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != sitedom.StatusCreating || after.ErrorMessage != nil {
		t.Fatalf("after retry: status = %q, error = %v", after.Status, after.ErrorMessage)
	}
}

func TestDeleteSite_DoesNotTouchEnvironment(t *testing.T) {
	repo := newFakeSiteRepo()
	envs := &fakeEnvService{}
	projectID := uuid.New()
	svc := New(repo, envs)
	site, err := svc.CreateSite(context.Background(), projectID, sitedom.CreateSiteInput{Name: "X", Slug: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteSite(context.Background(), projectID, site.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetSite(context.Background(), projectID, site.ID); !errors.Is(err, sitedom.ErrSiteNotFound) {
		t.Fatalf("deleted site still visible: %v", err)
	}
	if envs.deleted {
		t.Fatal("site deletion must never destroy the environment")
	}
}

// -------------------------------------------------------------------------
// UpdateSiteHosting (slice F — hosting mode, domain, public URL)
// -------------------------------------------------------------------------

func newHostingSite(t *testing.T) (*fakeSiteRepo, *Service, uuid.UUID, uuid.UUID) {
	t.Helper()
	repo := newFakeSiteRepo()
	svc := New(repo, &fakeEnvService{})
	projectID := uuid.New()
	site, err := svc.CreateSite(context.Background(), projectID, sitedom.CreateSiteInput{Name: "X", Slug: "x"})
	if err != nil {
		t.Fatal(err)
	}
	return repo, svc, projectID, site.ID
}

func TestUpdateSiteHosting_SetsModeDomainAndURL(t *testing.T) {
	_, svc, projectID, siteID := newHostingSite(t)
	mode := sitedom.HostingModeExternal
	domain, publicURL := "Example.COM", "https://example.com"
	domainPtr, publicURLPtr := &domain, &publicURL
	site, err := svc.UpdateSiteHosting(context.Background(), projectID, siteID, sitedom.UpdateSiteHostingInput{
		HostingMode: &mode,
		Domain:      &domainPtr,
		PublicURL:   &publicURLPtr,
	})
	if err != nil {
		t.Fatal(err)
	}
	if site.HostingMode != sitedom.HostingModeExternal {
		t.Fatalf("hosting mode = %q", site.HostingMode)
	}
	if site.Domain == nil || *site.Domain != "example.com" {
		t.Fatalf("domain = %v, want the normalized example.com", site.Domain)
	}
	if site.PublicURL == nil || *site.PublicURL != publicURL {
		t.Fatalf("public url = %v", site.PublicURL)
	}
}

func TestUpdateSiteHosting_AbsentFieldsUnchanged(t *testing.T) {
	_, svc, projectID, siteID := newHostingSite(t)
	mode := sitedom.HostingModeExternal
	domain := "example.com"
	domainPtr := &domain
	if _, err := svc.UpdateSiteHosting(context.Background(), projectID, siteID, sitedom.UpdateSiteHostingInput{
		HostingMode: &mode,
		Domain:      &domainPtr,
	}); err != nil {
		t.Fatal(err)
	}
	site, err := svc.UpdateSiteHosting(context.Background(), projectID, siteID, sitedom.UpdateSiteHostingInput{})
	if err != nil {
		t.Fatal(err)
	}
	if site.HostingMode != sitedom.HostingModeExternal || site.Domain == nil || *site.Domain != "example.com" {
		t.Fatalf("absent fields changed: mode = %q, domain = %v", site.HostingMode, site.Domain)
	}
	if site.PublicURL != nil {
		t.Fatalf("public url = %v, want nil (never set)", site.PublicURL)
	}
}

func TestUpdateSiteHosting_ExplicitNullClears(t *testing.T) {
	_, svc, projectID, siteID := newHostingSite(t)
	domain, publicURL := "example.com", "https://example.com"
	domainPtr, publicURLPtr := &domain, &publicURL
	if _, err := svc.UpdateSiteHosting(context.Background(), projectID, siteID, sitedom.UpdateSiteHostingInput{
		Domain:    &domainPtr,
		PublicURL: &publicURLPtr,
	}); err != nil {
		t.Fatal(err)
	}
	var clearDomain, clearURL *string
	site, err := svc.UpdateSiteHosting(context.Background(), projectID, siteID, sitedom.UpdateSiteHostingInput{
		Domain:    &clearDomain,
		PublicURL: &clearURL,
	})
	if err != nil {
		t.Fatal(err)
	}
	if site.Domain != nil || site.PublicURL != nil {
		t.Fatalf("explicit null did not clear: domain = %v, public url = %v", site.Domain, site.PublicURL)
	}
}

func TestUpdateSiteHosting_InvalidValues(t *testing.T) {
	_, svc, projectID, siteID := newHostingSite(t)
	ctx := context.Background()
	badMode := "netlify"
	badDomain, badURL := "https://example.com", "example.com"
	badDomainPtr, badURLPtr := &badDomain, &badURL
	cases := []struct {
		name string
		in   sitedom.UpdateSiteHostingInput
		want error
	}{
		{"unknown mode", sitedom.UpdateSiteHostingInput{HostingMode: &badMode}, sitedom.ErrSiteHostingModeInvalid},
		{"scheme in domain", sitedom.UpdateSiteHostingInput{Domain: &badDomainPtr}, sitedom.ErrSiteDomainInvalid},
		{"no scheme in url", sitedom.UpdateSiteHostingInput{PublicURL: &badURLPtr}, sitedom.ErrSitePublicURLInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := svc.UpdateSiteHosting(ctx, projectID, siteID, tc.in); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestUpdateSiteHosting_SiteNotFound(t *testing.T) {
	svc := New(newFakeSiteRepo(), &fakeEnvService{})
	mode := sitedom.HostingModeInterstorm
	if _, err := svc.UpdateSiteHosting(context.Background(), uuid.New(), uuid.New(), sitedom.UpdateSiteHostingInput{HostingMode: &mode}); !errors.Is(err, sitedom.ErrSiteNotFound) {
		t.Fatalf("err = %v, want site not found", err)
	}
}

// -------------------------------------------------------------------------
// Publish targets
// -------------------------------------------------------------------------

func TestCreatePublishTarget_ValidatesKindAndConfig(t *testing.T) {
	svc := New(newFakeSiteRepo(), &fakeEnvService{})
	ctx := context.Background()

	if _, err := svc.CreatePublishTarget(ctx, uuid.New(), sitedom.CreatePublishTargetInput{
		Name: "t", Kind: "ftp", Config: json.RawMessage(`{}`),
	}); !errors.Is(err, sitedom.ErrPublishTargetKindInvalid) {
		t.Fatalf("ftp kind: err = %v", err)
	}
	if _, err := svc.CreatePublishTarget(ctx, uuid.New(), sitedom.CreatePublishTargetInput{
		Name: "t", Kind: sitedom.TargetKindSSH, Config: json.RawMessage(`{"host":"h"}`),
	}); !errors.Is(err, sitedom.ErrPublishTargetConfigInvalid) {
		t.Fatalf("ssh config missing user/path: err = %v", err)
	}
	if _, err := svc.CreatePublishTarget(ctx, uuid.New(), sitedom.CreatePublishTargetInput{
		Name: "t", Kind: sitedom.TargetKindHTTP, Config: json.RawMessage(`{"url":"ftp://x"}`),
	}); !errors.Is(err, sitedom.ErrPublishTargetConfigInvalid) {
		t.Fatalf("http config bad scheme: err = %v", err)
	}
}

func TestCreatePublishTarget_SealsAndHidesSecret(t *testing.T) {
	repo := newFakeSiteRepo()
	svc := New(repo, &fakeEnvService{})
	target, err := svc.CreatePublishTarget(context.Background(), uuid.New(), sitedom.CreatePublishTargetInput{
		Name:   "prod",
		Kind:   sitedom.TargetKindHTTP,
		Config: json.RawMessage(`{"url":"https://deploy.example/hook"}`),
		Secret: "bearer-token",
	})
	if err != nil {
		t.Fatal(err)
	}
	if target.Secret != "" {
		t.Fatal("the returned target must not carry the secret")
	}
	// No encryptor configured on this service: the plaintext fallback keeps
	// the stored value readable — the sealing contract is exercised with a
	// real encryptor only where ENCRYPTION_KEY is set.
	stored := repo.targets[target.ID]
	if stored.Secret != "bearer-token" {
		t.Fatalf("without an encryptor the secret must fall back to plaintext, got %q", stored.Secret)
	}
}

func TestListPublishTargets_NeverLeaksSecrets(t *testing.T) {
	repo := newFakeSiteRepo()
	svc := New(repo, &fakeEnvService{})
	projectID := uuid.New()
	if _, err := svc.CreatePublishTarget(context.Background(), projectID, sitedom.CreatePublishTargetInput{
		Name: "t", Kind: sitedom.TargetKindHTTP, Config: json.RawMessage(`{"url":"https://x.example"}`), Secret: "s3cret",
	}); err != nil {
		t.Fatal(err)
	}
	targets, err := svc.ListPublishTargets(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 1 || targets[0].Secret != "" {
		t.Fatalf("list leaked a secret: %+v", targets)
	}
}

// -------------------------------------------------------------------------
// Fakes for the environment service
// -------------------------------------------------------------------------

type fakeEnvService struct {
	lastCreatedID uuid.UUID
	createErr     error
	deleted       bool
}

func (f *fakeEnvService) ListEnvironments(context.Context, uuid.UUID, environmentdom.EnvironmentFilter, *string, int) ([]*environmentdom.Environment, bool, error) {
	return nil, false, nil
}
func (f *fakeEnvService) GetEnvironment(_ context.Context, _, environmentID uuid.UUID) (*environmentdom.Environment, error) {
	return &environmentdom.Environment{ID: environmentID, ProjectID: uuid.New(), Status: environmentdom.StatusRunning, BackendRef: strPtr("container-1")}, nil
}
func (f *fakeEnvService) CreateEnvironment(_ context.Context, _ uuid.UUID, _ environmentdom.CreateEnvironmentInput) (*environmentdom.Environment, error) {
	if f.createErr != nil {
		return nil, f.createErr
	}
	f.lastCreatedID = uuid.New()
	return &environmentdom.Environment{ID: f.lastCreatedID, Status: environmentdom.StatusCreating}, nil
}
func (f *fakeEnvService) UpdateEnvironment(_ context.Context, _, _ uuid.UUID, _ environmentdom.UpdateEnvironmentInput) (*environmentdom.Environment, error) {
	return nil, nil
}
func (f *fakeEnvService) StartEnvironment(_ context.Context, _, environmentID uuid.UUID) (*environmentdom.Environment, error) {
	return &environmentdom.Environment{ID: environmentID, Status: environmentdom.StatusRunning}, nil
}
func (f *fakeEnvService) StopEnvironment(context.Context, uuid.UUID, uuid.UUID) (*environmentdom.Environment, error) {
	return nil, nil
}
func (f *fakeEnvService) RestartEnvironment(context.Context, uuid.UUID, uuid.UUID) (*environmentdom.Environment, error) {
	return nil, nil
}
func (f *fakeEnvService) DeleteEnvironment(_ context.Context, _, _ uuid.UUID) error {
	f.deleted = true
	return nil
}
func (f *fakeEnvService) Heartbeat(context.Context, uuid.UUID, uuid.UUID) error { return nil }
func (f *fakeEnvService) ResolveConversationWorkdir(context.Context, uuid.UUID, *uuid.UUID, *uuid.UUID) (*environmentdom.Environment, *environmentdom.EnvironmentFolder, error) {
	return nil, nil, nil
}
func (f *fakeEnvService) ListFolders(context.Context, uuid.UUID, uuid.UUID, environmentdom.FolderFilter, *string, int) ([]*environmentdom.EnvironmentFolder, bool, int64, error) {
	return nil, false, 0, nil
}
func (f *fakeEnvService) AddFolder(context.Context, uuid.UUID, uuid.UUID, environmentdom.AddFolderInput) (*environmentdom.EnvironmentFolder, error) {
	return nil, nil
}
func (f *fakeEnvService) DeleteFolder(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) error {
	return nil
}
func (f *fakeEnvService) Browse(context.Context, uuid.UUID, uuid.UUID, string) (string, []environmentdom.BrowseEntry, error) {
	return "", nil, nil
}
func (f *fakeEnvService) VerifyCLIAuth(context.Context, uuid.UUID, uuid.UUID, string) (bool, error) {
	return false, nil
}
func (f *fakeEnvService) ListSSHKeys(context.Context, uuid.UUID, uuid.UUID, *string, int) ([]*environmentdom.EnvironmentSSHKey, bool, int64, error) {
	return nil, false, 0, nil
}
func (f *fakeEnvService) AddSSHKey(context.Context, uuid.UUID, uuid.UUID, environmentdom.AddSSHKeyInput) (*environmentdom.EnvironmentSSHKey, error) {
	return nil, nil
}
func (f *fakeEnvService) DeleteSSHKey(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) error {
	return nil
}
func (f *fakeEnvService) ListPortForwards(context.Context, uuid.UUID, uuid.UUID, *string, int) ([]*environmentdom.EnvironmentPortForward, bool, int64, error) {
	return nil, false, 0, nil
}
func (f *fakeEnvService) GetPortForward(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (*environmentdom.EnvironmentPortForward, error) {
	return nil, nil
}
func (f *fakeEnvService) AddPortForward(context.Context, uuid.UUID, uuid.UUID, environmentdom.AddPortForwardInput) (*environmentdom.EnvironmentPortForward, error) {
	return nil, nil
}
func (f *fakeEnvService) DeletePortForward(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) error {
	return nil
}

func strPtr(s string) *string { return &s }
