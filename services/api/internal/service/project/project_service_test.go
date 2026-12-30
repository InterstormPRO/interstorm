package projectsvc

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/bootstrap/defaultroles"
	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/authz/iam"
)

// ---------------------------------------------------------------------------
// Minimal fake avatar service
// ---------------------------------------------------------------------------

// fakeAvatarService is a bare-bones attachmentdom.AvatarService double —
// CompleteAvatarUpload always returns nextKeys, and DeleteAvatarObjects
// records what it was asked to delete so tests can assert the *previous*
// avatar's keys were cleaned up after a replace.
type fakeAvatarService struct {
	mu          sync.Mutex
	nextKeys    *attachmentdom.AvatarKeys
	completeErr error
	deletedKeys []string
}

func (f *fakeAvatarService) InitiateAvatarUpload(context.Context, attachmentdom.AvatarUploadInput) (*attachmentdom.UploadSession, error) {
	return &attachmentdom.UploadSession{FileID: uuid.New(), UploadURL: "https://fake/upload"}, nil
}

func (f *fakeAvatarService) CompleteAvatarUpload(context.Context, attachmentdom.AvatarCompleteInput) (*attachmentdom.AvatarKeys, error) {
	if f.completeErr != nil {
		return nil, f.completeErr
	}
	return f.nextKeys, nil
}

func (f *fakeAvatarService) ResolveAvatarURL(context.Context, *string) (*string, error) {
	return nil, nil
}

func (f *fakeAvatarService) DeleteAvatarObjects(_ context.Context, keys ...*string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, k := range keys {
		if k != nil && *k != "" {
			f.deletedKeys = append(f.deletedKeys, *k)
		}
	}
}

// ---------------------------------------------------------------------------
// Minimal fake project repository
// ---------------------------------------------------------------------------

type fakeProjectRepo struct {
	mu       sync.Mutex
	projects map[uuid.UUID]*projectdom.Project
	members  []projectdom.ProjectMember
	// setups records what Create was asked to write next to each project.
	setups map[uuid.UUID]projectdom.ProjectSetup
	// cross is the allow-list the cross-access methods serve, keyed by the
	// (project, target, op) triple the real table is unique on.
	cross map[string]*projectdom.CrossAccess
}

func newFakeProjectRepo() *fakeProjectRepo {
	return &fakeProjectRepo{
		projects: make(map[uuid.UUID]*projectdom.Project),
		setups:   make(map[uuid.UUID]projectdom.ProjectSetup),
		cross:    make(map[string]*projectdom.CrossAccess),
	}
}

// fakeCrossKey names a grant the way the table's unique triple does.
func fakeCrossKey(projectID, targetID uuid.UUID, op string) string {
	return projectID.String() + ":" + targetID.String() + ":" + op
}

func (r *fakeProjectRepo) List(_ context.Context, _, _ int) ([]*projectdom.Project, int64, error) {
	return nil, 0, nil
}
func (r *fakeProjectRepo) ListAccessible(_ context.Context, _ uuid.UUID, _, _ int) ([]*projectdom.Project, int64, error) {
	return nil, 0, nil
}
func (r *fakeProjectRepo) FindByID(_ context.Context, id uuid.UUID) (*projectdom.Project, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.projects[id]
	if !ok {
		return nil, projectdom.ErrNotFound
	}
	return p, nil
}
func (r *fakeProjectRepo) Create(_ context.Context, p *projectdom.Project, setup projectdom.ProjectSetup) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.projects[p.ID] = p
	r.setups[p.ID] = setup
	return nil
}
func (r *fakeProjectRepo) Update(_ context.Context, p *projectdom.Project) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.projects[p.ID] = p
	return nil
}
func (r *fakeProjectRepo) UpdateJevConfig(_ context.Context, projectID uuid.UUID, apiKeySecret, baseURL, model string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.projects[projectID]
	if !ok {
		return projectdom.ErrNotFound
	}
	p.JevAPIKeySecret = apiKeySecret
	p.JevBaseURL = baseURL
	p.JevModel = model
	return nil
}
func (r *fakeProjectRepo) Delete(_ context.Context, id uuid.UUID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.projects, id)
	return nil
}
func (r *fakeProjectRepo) CountMembers(context.Context, uuid.UUID, projectdom.MemberFilter) (int64, error) {
	return 0, nil
}

func (r *fakeProjectRepo) ListMembers(context.Context, uuid.UUID, int, *string, projectdom.MemberFilter) ([]*projectdom.ProjectMember, bool, error) {
	return nil, false, nil
}

func (r *fakeProjectRepo) ListAllMembers(_ context.Context, _ uuid.UUID) ([]*projectdom.ProjectMember, error) {
	return nil, nil
}
func (r *fakeProjectRepo) CountDistinctAgentsByProjects(_ context.Context, _ []uuid.UUID) (int64, error) {
	return 0, nil
}
func (r *fakeProjectRepo) FindMember(_ context.Context, _ uuid.UUID, _ uuid.UUID) (*projectdom.ProjectMember, error) {
	return nil, projectdom.ErrMemberNotFound
}
func (r *fakeProjectRepo) AddMember(_ context.Context, m *projectdom.ProjectMember, _ []uuid.UUID, _ *uuid.UUID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.members = append(r.members, *m)
	return nil
}
func (r *fakeProjectRepo) RemoveMember(_ context.Context, _, _ uuid.UUID) error { return nil }
func (r *fakeProjectRepo) FindMemberByID(_ context.Context, _ uuid.UUID) (*projectdom.ProjectMember, error) {
	return nil, projectdom.ErrMemberNotFound
}
func (r *fakeProjectRepo) AddAgentMember(_ context.Context, _, _, _ uuid.UUID, _ []uuid.UUID, _ *uuid.UUID) error {
	return nil
}
func (r *fakeProjectRepo) RemoveAgentMember(_ context.Context, _, _ uuid.UUID) error { return nil }
func (r *fakeProjectRepo) UpdateMemberDescription(_ context.Context, _ uuid.UUID, _ string) error {
	return nil
}
func (r *fakeProjectRepo) RemoveMemberByMemberID(_ context.Context, _ uuid.UUID) error { return nil }

func (r *fakeProjectRepo) UpdateAccess(_ context.Context, projectID uuid.UUID, projectType *string, sitesEnabled *bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.projects[projectID]
	if !ok {
		return projectdom.ErrNotFound
	}
	if projectType != nil {
		p.Type = *projectType
	}
	if sitesEnabled != nil {
		p.SitesEnabled = *sitesEnabled
	}
	return nil
}

func (r *fakeProjectRepo) ListCrossAccess(_ context.Context, projectID uuid.UUID) ([]*projectdom.CrossAccess, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*projectdom.CrossAccess, 0)
	for _, g := range r.cross {
		if g.ProjectID == projectID {
			copied := *g
			out = append(out, &copied)
		}
	}
	return out, nil
}

func (r *fakeProjectRepo) GrantCrossAccess(_ context.Context, grant *projectdom.CrossAccess) (*projectdom.CrossAccess, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cross == nil {
		r.cross = make(map[string]*projectdom.CrossAccess)
	}
	key := fakeCrossKey(grant.ProjectID, grant.TargetProjectID, grant.Op)
	if existing, ok := r.cross[key]; ok {
		copied := *existing
		return &copied, nil
	}
	if grant.ProjectID == grant.TargetProjectID {
		return nil, projectdom.ErrCrossAccessSelf
	}
	stored := *grant
	r.cross[key] = &stored
	copied := stored
	return &copied, nil
}

func (r *fakeProjectRepo) RevokeCrossAccess(_ context.Context, projectID, targetProjectID uuid.UUID, op string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := fakeCrossKey(projectID, targetProjectID, op)
	if _, ok := r.cross[key]; !ok {
		return projectdom.ErrCrossAccessNotFound
	}
	delete(r.cross, key)
	return nil
}

func (r *fakeProjectRepo) HasCrossAccess(_ context.Context, projectID, targetProjectID uuid.UUID, op string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.cross[fakeCrossKey(projectID, targetProjectID, op)]
	return ok, nil
}

var _ projectdom.Repository = (*fakeProjectRepo)(nil)

// ---------------------------------------------------------------------------
// Fake task bootstrapper
// ---------------------------------------------------------------------------

type fakeTaskBootstrapper struct {
	mu       sync.Mutex
	types    []*taskdom.TaskType
	statuses []*taskdom.TaskStatus
}

func (f *fakeTaskBootstrapper) CreateTaskType(_ context.Context, t *taskdom.TaskType) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := *t
	f.types = append(f.types, &cp)
	return nil
}

func (f *fakeTaskBootstrapper) CreateTaskStatus(_ context.Context, s *taskdom.TaskStatus) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := *s
	f.statuses = append(f.statuses, &cp)
	return nil
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

func TestCreate_SeedsDefaultTaskTypesAndStatuses(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	tb := &fakeTaskBootstrapper{}
	svc := New(repo, tb, nil)

	creatorID := uuid.New()
	p, err := svc.Create(ctx, projectdom.CreateProjectInput{
		Name:        "Seeding Test",
		Description: "desc",
		CreatedBy:   &creatorID,
	})
	if err != nil {
		t.Fatalf("Create returned unexpected error: %v", err)
	}
	if p == nil {
		t.Fatal("Create returned nil project")
	}

	// Verify 4 default task types are created (Task, Bug, Story + Epic system type).
	const wantTypes = 4
	if got := len(tb.types); got != wantTypes {
		t.Errorf("expected %d default task types, got %d", wantTypes, got)
	}
	typeNames := map[string]bool{}
	for _, tt := range tb.types {
		if tt.ProjectID != p.ID {
			t.Errorf("task type %q has wrong project id: want %s, got %s", tt.Name, p.ID, tt.ProjectID)
		}
		if tt.CreatedAt.IsZero() || tt.UpdatedAt.IsZero() {
			t.Errorf("task type %q has zero timestamp", tt.Name)
		}
		typeNames[tt.Name] = true
	}
	for _, name := range []string{"Task", "Bug", "Story", "Epic"} {
		if !typeNames[name] {
			t.Errorf("missing expected default task type %q", name)
		}
	}

	// Verify Epic is the only system type.
	for _, tt := range tb.types {
		if tt.Name == "Epic" {
			if !tt.IsSystem {
				t.Errorf("expected task type %q to have IsSystem=true", tt.Name)
			}
		} else {
			if tt.IsSystem {
				t.Errorf("expected task type %q to have IsSystem=false", tt.Name)
			}
		}
	}

	// Verify "Task" is the only default type.
	for _, tt := range tb.types {
		if tt.Name == "Task" {
			if !tt.IsDefault {
				t.Errorf("expected task type %q to have IsDefault=true", tt.Name)
			}
		} else {
			if tt.IsDefault {
				t.Errorf("expected task type %q to have IsDefault=false", tt.Name)
			}
		}
	}

	// Verify descriptions are set for default task types
	expectedDescriptions := map[string]string{
		"Task":    "A general work item that needs to be completed",
		"Bug":     "An issue or defect that needs to be fixed",
		"Story":   "A user-facing feature or requirement",
		"Epic":    "A large body of work that can be broken down into smaller tasks",
		"Subtask": "A smaller piece of work within a parent task",
	}
	for _, tt := range tb.types {
		if expectedDesc, ok := expectedDescriptions[tt.Name]; ok {
			if tt.Description == nil {
				t.Errorf("task type %q missing description", tt.Name)
			} else if *tt.Description != expectedDesc {
				t.Errorf("task type %q: expected description %q, got %q", tt.Name, expectedDesc, *tt.Description)
			}
		}
	}

	// Verify 5 default task statuses are created.
	const wantStatuses = 5
	if got := len(tb.statuses); got != wantStatuses {
		t.Errorf("expected %d default task statuses, got %d", wantStatuses, got)
	}
	statusNames := map[string]taskdom.StatusCategory{}
	for _, ts := range tb.statuses {
		if ts.ProjectID != p.ID {
			t.Errorf("task status %q has wrong project id: want %s, got %s", ts.Name, p.ID, ts.ProjectID)
		}
		if ts.Position <= 0 {
			t.Errorf("task status %q has non-positive position: %d", ts.Name, ts.Position)
		}
		if ts.CreatedAt.IsZero() || ts.UpdatedAt.IsZero() {
			t.Errorf("task status %q has zero timestamp", ts.Name)
		}
		statusNames[ts.Name] = ts.Category
	}
	expected := map[string]taskdom.StatusCategory{
		"Refinement":  taskdom.StatusCategoryRefinement,
		"Backlog":     taskdom.StatusCategoryBacklog,
		"Todo":        taskdom.StatusCategoryTodo,
		"In Progress": taskdom.StatusCategoryInProgress,
		"Done":        taskdom.StatusCategoryDone,
	}
	for name, wantCat := range expected {
		if gotCat, ok := statusNames[name]; !ok {
			t.Errorf("missing expected default task status %q", name)
		} else if gotCat != wantCat {
			t.Errorf("task status %q: expected category %q, got %q", name, wantCat, gotCat)
		}
	}
	// Refinement comes first on the board; Backlog stays the default status.
	var first *taskdom.TaskStatus
	for _, ts := range tb.statuses {
		if first == nil || ts.Position < first.Position {
			first = ts
		}
		if ts.IsDefault && ts.Name != "Backlog" {
			t.Errorf("default status = %q, want Backlog", ts.Name)
		}
	}
	if first == nil || first.Name != "Refinement" {
		t.Errorf("first status by position = %v, want Refinement", first)
	}
}

func TestCreate_SeedsWithCorrectTimestamps(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	tb := &fakeTaskBootstrapper{}
	svc := New(repo, tb, nil)

	before := time.Now().Truncate(time.Second)
	_, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "Timestamp Test"})
	if err != nil {
		t.Fatalf("Create error: %v", err)
	}
	after := time.Now().Add(time.Second)

	for _, tt := range tb.types {
		if tt.CreatedAt.Before(before) || tt.CreatedAt.After(after) {
			t.Errorf("task type %q CreatedAt out of expected range: %v", tt.Name, tt.CreatedAt)
		}
	}
	for _, ts := range tb.statuses {
		if ts.CreatedAt.Before(before) || ts.CreatedAt.After(after) {
			t.Errorf("task status %q CreatedAt out of expected range: %v", ts.Name, ts.CreatedAt)
		}
	}
}

// TestCreate_InstantiatesRoleTemplatesForTheProject: a new project gets the
// Admin, Analyst, Editor and Viewer roles with the project's real id in their
// policies (no template token left), and the creator is set up as an Admin.
func TestCreate_InstantiatesRoleTemplatesForTheProject(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	svc := New(repo, &fakeTaskBootstrapper{}, nil)

	creatorID := uuid.New()
	p, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "Templates", CreatedBy: &creatorID})
	if err != nil {
		t.Fatalf("Create returned unexpected error: %v", err)
	}
	setup := repo.setups[p.ID]
	if setup.Creator == nil || *setup.Creator != creatorID || setup.CreatorRole != "Admin" {
		t.Fatalf("creator setup = %+v, want the creator as Admin", setup)
	}
	byName := map[string]projectdom.SetupRole{}
	for _, r := range setup.Roles {
		byName[r.Name] = r
		if strings.Contains(string(r.Policy), defaultroles.ProjectIDToken) {
			t.Errorf("%s: template token left in %s", r.Name, r.Policy)
		}
		if !strings.Contains(string(r.Policy), p.ID.String()) {
			t.Errorf("%s: policy does not name the project", r.Name)
		}
		pol, err := iam.ParsePolicy(r.Policy)
		if err != nil {
			t.Fatalf("%s: %v", r.Name, err)
		}
		if issues := iam.Validate(pol, iam.NewRegistry(), iam.NewAttributeSchema()); len(issues) != 0 {
			t.Errorf("%s: invalid policy: %v", r.Name, issues)
		}
	}
	for _, n := range []string{"Admin", "Editor", "Viewer"} {
		if _, ok := byName[n]; !ok {
			t.Errorf("missing project role %q", n)
		}
	}
	// Editor must not redefine the project's task schema (an Admin-level action).
	editor, _ := iam.ParsePolicy(byName["Editor"].Policy)
	for _, st := range editor.Statements {
		for _, a := range st.Actions {
			if strings.HasPrefix(a, "project.settings") || a == "*" {
				t.Errorf("Editor grants %q", a)
			}
		}
	}
}

func TestCreate_NilTaskRepo_DoesNotPanic(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	svc := New(repo, nil, nil) // nil task repo is allowed

	_, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "No Task Repo"})
	if err != nil {
		t.Fatalf("expected no error with nil task repo, got: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Task ID prefix tests
// ---------------------------------------------------------------------------

func TestCreate_AutoGeneratesPrefix_SingleWord(t *testing.T) {
	ctx := context.Background()
	svc := New(newFakeProjectRepo(), nil, nil)

	p, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "interstorm"})
	if err != nil {
		t.Fatalf("Create error: %v", err)
	}
	if p.TaskIDPrefix != "INTE" {
		t.Errorf("expected prefix INTE, got %q", p.TaskIDPrefix)
	}
}

func TestCreate_AutoGeneratesPrefix_MultiWord(t *testing.T) {
	ctx := context.Background()
	svc := New(newFakeProjectRepo(), nil, nil)

	p, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "My Awesome Project"})
	if err != nil {
		t.Fatalf("Create error: %v", err)
	}
	if p.TaskIDPrefix != "MAP" {
		t.Errorf("expected prefix MAP, got %q", p.TaskIDPrefix)
	}
}

func TestCreate_ExplicitPrefixUsed(t *testing.T) {
	ctx := context.Background()
	svc := New(newFakeProjectRepo(), nil, nil)

	p, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "My Project", TaskIDPrefix: "MP2"})
	if err != nil {
		t.Fatalf("Create error: %v", err)
	}
	if p.TaskIDPrefix != "MP2" {
		t.Errorf("expected prefix MP2, got %q", p.TaskIDPrefix)
	}
}

func TestCreate_InvalidPrefixReturnsError(t *testing.T) {
	ctx := context.Background()
	svc := New(newFakeProjectRepo(), nil, nil)

	_, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "My Project", TaskIDPrefix: "my prefix!"})
	if err == nil {
		t.Fatal("expected error for invalid prefix, got nil")
	}
}

func TestUpdate_PrefixUpdated(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	svc := New(repo, nil, nil)

	p, _ := svc.Create(ctx, projectdom.CreateProjectInput{Name: "MyProj"})

	updated, err := svc.Update(ctx, p.ID, projectdom.UpdateProjectInput{TaskIDPrefix: "XYZ"})
	if err != nil {
		t.Fatalf("Update error: %v", err)
	}
	if updated.TaskIDPrefix != "XYZ" {
		t.Errorf("expected prefix XYZ after update, got %q", updated.TaskIDPrefix)
	}
}

func TestUpdate_InvalidPrefixReturnsError(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	svc := New(repo, nil, nil)

	p, _ := svc.Create(ctx, projectdom.CreateProjectInput{Name: "MyProj"})

	_, err := svc.Update(ctx, p.ID, projectdom.UpdateProjectInput{TaskIDPrefix: "bad prefix"})
	if err == nil {
		t.Fatal("expected error for invalid prefix on update, got nil")
	}
}

// ---------------------------------------------------------------------------
// UpdateSections (soft section toggles, growth-plan slice E)
// ---------------------------------------------------------------------------

func TestUpdateSections_MergesIntoSettings(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	svc := New(repo, nil, nil)

	p, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "Sections"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	repo.projects[p.ID].Settings = map[string]any{
		"theme":    "dark",
		"sections": map[string]any{"mail": true},
	}

	updated, err := svc.UpdateSections(ctx, p.ID, map[string]bool{"environments": false})
	if err != nil {
		t.Fatalf("UpdateSections: %v", err)
	}

	// Other settings keys survive; the sections map merges, not replaces.
	if updated.Settings["theme"] != "dark" {
		t.Errorf("expected unrelated settings key preserved, got %v", updated.Settings["theme"])
	}
	sections, ok := updated.Settings["sections"].(map[string]any)
	if !ok {
		t.Fatalf("expected settings[\"sections\"] to be a map, got %T", updated.Settings["sections"])
	}
	if sections["environments"] != false {
		t.Errorf("expected environments=false, got %v", sections["environments"])
	}
	if sections["mail"] != true {
		t.Errorf("expected omitted section key preserved, got %v", sections["mail"])
	}
}

// The sites module is no longer a soft toggle (migration 000155): it is gated by
// the super admin's projects.sites_enabled column, so naming "sites" here is
// refused rather than written — a second, weaker source of truth for the same
// switch would let a project administrator appear to turn a module off while its
// API stayed open (or the other way round).
func TestUpdateSections_SitesIsNotAToggle(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	svc := New(repo, nil, nil)

	p, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "SitesToggle"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if _, err := svc.UpdateSections(ctx, p.ID, map[string]bool{"sites": false}); !errors.Is(err, projectdom.ErrSectionsInvalid) {
		t.Fatalf("err = %v, want ErrSectionsInvalid", err)
	}
}

func TestUpdateSections_NilSettingsIsInitialized(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	svc := New(repo, nil, nil)

	p, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "NoSettings"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	repo.projects[p.ID].Settings = nil

	updated, err := svc.UpdateSections(ctx, p.ID, map[string]bool{"environments": false})
	if err != nil {
		t.Fatalf("UpdateSections: %v", err)
	}
	sections, ok := updated.Settings["sections"].(map[string]any)
	if !ok {
		t.Fatalf("expected settings[\"sections\"] to be a map, got %T", updated.Settings["sections"])
	}
	if sections["environments"] != false {
		t.Errorf("expected environments=false, got %v", sections["environments"])
	}
}

func TestUpdateSections_UnknownKeyReturnsErrSectionsInvalid(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	svc := New(repo, nil, nil)

	p, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "Sections"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	_, err = svc.UpdateSections(ctx, p.ID, map[string]bool{"billing": false})
	if !errors.Is(err, projectdom.ErrSectionsInvalid) {
		t.Fatalf("expected ErrSectionsInvalid, got %v", err)
	}
}

func TestUpdateSections_EmptyMapIsNoOp(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	svc := New(repo, nil, nil)

	p, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "Sections"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	repo.projects[p.ID].Settings = map[string]any{"theme": "dark"}

	updated, err := svc.UpdateSections(ctx, p.ID, map[string]bool{})
	if err != nil {
		t.Fatalf("UpdateSections: %v", err)
	}
	if _, ok := updated.Settings["sections"]; ok {
		t.Errorf("expected no sections key written on empty update, got %v", updated.Settings["sections"])
	}
	if updated.Settings["theme"] != "dark" {
		t.Errorf("expected settings untouched, got %v", updated.Settings)
	}
}

func TestUpdateSections_ProjectNotFound(t *testing.T) {
	ctx := context.Background()
	svc := New(newFakeProjectRepo(), nil, nil)

	_, err := svc.UpdateSections(ctx, uuid.New(), map[string]bool{"sites": false})
	if !errors.Is(err, projectdom.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// Delete tests
// ---------------------------------------------------------------------------

func TestDelete_ExistingProject_Succeeds(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	svc := New(repo, nil, nil)

	p, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "To Delete"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := svc.Delete(ctx, p.ID); err != nil {
		t.Fatalf("Delete returned unexpected error: %v", err)
	}

	_, err = repo.FindByID(ctx, p.ID)
	if !errors.Is(err, projectdom.ErrNotFound) {
		t.Errorf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestDelete_NonExistentProject_ReturnsNotFound(t *testing.T) {
	ctx := context.Background()
	svc := New(newFakeProjectRepo(), nil, nil)

	err := svc.Delete(ctx, uuid.New())
	if !errors.Is(err, projectdom.ErrNotFound) {
		t.Errorf("expected ErrNotFound for missing project, got %v", err)
	}
}

func TestDelete_AlreadyDeletedProject_ReturnsNotFound(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	svc := New(repo, nil, nil)

	p, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "Double Delete"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := svc.Delete(ctx, p.ID); err != nil {
		t.Fatalf("first Delete: %v", err)
	}

	// Second delete must return ErrNotFound because FindByID filters deleted projects.
	err = svc.Delete(ctx, p.ID)
	if !errors.Is(err, projectdom.ErrNotFound) {
		t.Errorf("expected ErrNotFound on re-delete, got %v", err)
	}
}

func TestSuggestPrefix_Cases(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{"PACA", "PACA"},
		{"Platform v3", "PV"},
		{"Payments-API", "PA"},
		{"프로젝트", "PROJ"},
		{"中文 Payments", "PAYM"},
		{"my project roadmap design", "MPRD"},
		{"", "PROJ"},
		{"  ", "PROJ"},
	}
	for _, tc := range cases {
		got := suggestPrefix(tc.name)
		if got != tc.want {
			t.Errorf("suggestPrefix(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// ---------------------------------------------------------------------------
// Avatar
// ---------------------------------------------------------------------------

func TestInitiateAvatarUpload_NoAvatarService_ReturnsError(t *testing.T) {
	svc := New(newFakeProjectRepo(), nil, nil) // WithAvatarService never called
	_, err := svc.InitiateAvatarUpload(context.Background(), uuid.New(), "me.png", "image/png", 1024, uuid.New())
	if !errors.Is(err, ErrAvatarServiceRequired) {
		t.Fatalf("expected ErrAvatarServiceRequired, got %v", err)
	}
}

func TestCompleteAvatarUpload_SwapsKeysAndDeletesOld(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	oldKey, oldThumbKey := "avatars/projects/p1/old/full.png", "avatars/projects/p1/old/thumb.png"
	projectID := uuid.New()
	if err := repo.Create(ctx, &projectdom.Project{
		ID:             projectID,
		Name:           "Has Avatar",
		AvatarKey:      &oldKey,
		AvatarThumbKey: &oldThumbKey,
		CreatedAt:      time.Now(),
	}, projectdom.ProjectSetup{}); err != nil {
		t.Fatalf("seed project: %v", err)
	}

	avatarSvc := &fakeAvatarService{
		nextKeys: &attachmentdom.AvatarKeys{Key: "avatars/projects/p1/new/full.png", ThumbKey: "avatars/projects/p1/new/thumb.png"},
	}
	svc := New(repo, nil, nil).WithAvatarService(avatarSvc)

	p, err := svc.CompleteAvatarUpload(ctx, projectID, uuid.New())
	if err != nil {
		t.Fatalf("CompleteAvatarUpload: %v", err)
	}
	if p.AvatarKey == nil || *p.AvatarKey != avatarSvc.nextKeys.Key {
		t.Errorf("expected AvatarKey %q, got %v", avatarSvc.nextKeys.Key, p.AvatarKey)
	}
	if p.AvatarThumbKey == nil || *p.AvatarThumbKey != avatarSvc.nextKeys.ThumbKey {
		t.Errorf("expected AvatarThumbKey %q, got %v", avatarSvc.nextKeys.ThumbKey, p.AvatarThumbKey)
	}

	stored, err := repo.FindByID(ctx, projectID)
	if err != nil {
		t.Fatalf("FindByID after complete: %v", err)
	}
	if stored.AvatarKey == nil || *stored.AvatarKey != avatarSvc.nextKeys.Key {
		t.Errorf("persisted AvatarKey not updated, got %v", stored.AvatarKey)
	}

	avatarSvc.mu.Lock()
	defer avatarSvc.mu.Unlock()
	if len(avatarSvc.deletedKeys) != 2 {
		t.Fatalf("expected the two old keys to be deleted, got %v", avatarSvc.deletedKeys)
	}
	deleted := map[string]bool{avatarSvc.deletedKeys[0]: true, avatarSvc.deletedKeys[1]: true}
	if !deleted[oldKey] || !deleted[oldThumbKey] {
		t.Errorf("expected old keys %q/%q to be deleted, got %v", oldKey, oldThumbKey, avatarSvc.deletedKeys)
	}
}

func TestRemoveAvatar_NoExistingAvatar_NoOps(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	projectID := uuid.New()
	if err := repo.Create(ctx, &projectdom.Project{ID: projectID, Name: "No Avatar", CreatedAt: time.Now()}, projectdom.ProjectSetup{}); err != nil {
		t.Fatalf("seed project: %v", err)
	}

	avatarSvc := &fakeAvatarService{}
	svc := New(repo, nil, nil).WithAvatarService(avatarSvc)

	if _, err := svc.RemoveAvatar(ctx, projectID); err != nil {
		t.Fatalf("RemoveAvatar: %v", err)
	}

	avatarSvc.mu.Lock()
	defer avatarSvc.mu.Unlock()
	if len(avatarSvc.deletedKeys) != 0 {
		t.Errorf("expected no delete calls when project has no avatar, got %v", avatarSvc.deletedKeys)
	}
}

func TestRemoveAvatar_ClearsKeysAndDeletesObjects(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	key, thumbKey := "avatars/projects/p2/full.png", "avatars/projects/p2/thumb.png"
	projectID := uuid.New()
	if err := repo.Create(ctx, &projectdom.Project{
		ID: projectID, Name: "Has Avatar", AvatarKey: &key, AvatarThumbKey: &thumbKey, CreatedAt: time.Now(),
	}, projectdom.ProjectSetup{}); err != nil {
		t.Fatalf("seed project: %v", err)
	}

	avatarSvc := &fakeAvatarService{}
	svc := New(repo, nil, nil).WithAvatarService(avatarSvc)

	p, err := svc.RemoveAvatar(ctx, projectID)
	if err != nil {
		t.Fatalf("RemoveAvatar: %v", err)
	}
	if p.AvatarKey != nil || p.AvatarThumbKey != nil {
		t.Errorf("expected avatar keys cleared, got %v / %v", p.AvatarKey, p.AvatarThumbKey)
	}

	avatarSvc.mu.Lock()
	defer avatarSvc.mu.Unlock()
	if len(avatarSvc.deletedKeys) != 2 {
		t.Errorf("expected both keys deleted, got %v", avatarSvc.deletedKeys)
	}
}

// Simulate conflicts returned by the database, including a request that lost
// the race after another request claimed its generated candidate.
type prefixConflictRepo struct {
	projectdom.Repository
	attempts  []string
	conflicts int
	failure   error
}

func (r *prefixConflictRepo) Create(ctx context.Context, p *projectdom.Project, setup projectdom.ProjectSetup) error {
	r.attempts = append(r.attempts, p.TaskIDPrefix)
	if r.failure != nil {
		return r.failure
	}
	if len(r.attempts) <= r.conflicts {
		return projectdom.ErrPrefixTaken
	}
	return r.Repository.Create(ctx, p, setup)
}

func TestCreate_PrefixConflictRetries(t *testing.T) {
	repo := &prefixConflictRepo{Repository: newFakeProjectRepo(), conflicts: 2}
	tasks := &fakeTaskBootstrapper{}
	svc := New(repo, tasks, nil)
	p, err := svc.Create(t.Context(), projectdom.CreateProjectInput{Name: "Pay"})
	if err != nil || p.TaskIDPrefix != "PAY3" {
		t.Fatalf("result=%v err=%v", p, err)
	}
	if got := strings.Join(repo.attempts, ","); got != "PAY,PAY2,PAY3" {
		t.Fatalf("attempts=%s", got)
	}
	if len(tasks.types) != 4 || len(tasks.statuses) != 5 {
		t.Fatalf("bootstrap ran more than once: %d %d", len(tasks.types), len(tasks.statuses))
	}
}

func TestCreate_PrefixRetryStops(t *testing.T) {
	for _, tc := range []struct {
		name, prefix string
		err          error
	}{
		{"explicit conflict", "PAY", projectdom.ErrPrefixTaken},
		{"name conflict", "", projectdom.ErrNameTaken},
		{"database error", "", errors.New("database unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &prefixConflictRepo{Repository: newFakeProjectRepo(), failure: tc.err}
			_, err := New(repo, nil, nil).Create(t.Context(), projectdom.CreateProjectInput{Name: "Pay", TaskIDPrefix: tc.prefix})
			if !errors.Is(err, tc.err) || len(repo.attempts) != 1 {
				t.Fatalf("err=%v attempts=%v", err, repo.attempts)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	repo := &prefixConflictRepo{Repository: newFakeProjectRepo()}
	_, err := New(repo, nil, nil).Create(ctx, projectdom.CreateProjectInput{Name: "Pay"})
	if !errors.Is(err, context.Canceled) || len(repo.attempts) != 0 {
		t.Fatalf("canceled: %v attempts=%v", err, repo.attempts)
	}
}

// ---------------------------------------------------------------------------
// Super-admin access: project kind, sites module, cross-project allow-list
// (migration 000155)
// ---------------------------------------------------------------------------

func TestCreate_SiteKindSwitchesSitesOn(t *testing.T) {
	ctx := t.Context()
	repo := newFakeProjectRepo()
	svc := New(repo, nil, nil)

	site, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "Site", Type: projectdom.ProjectTypeSite})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !site.SitesEnabled || !site.IsSiteType() {
		t.Fatalf("site project: type=%q sites_enabled=%v", site.Type, site.SitesEnabled)
	}

	plain, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "Plain"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if plain.Type != projectdom.ProjectTypeStandard || plain.SitesEnabled {
		t.Fatalf("default project: type=%q sites_enabled=%v", plain.Type, plain.SitesEnabled)
	}

	if _, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "Blog", Type: "blog"}); !errors.Is(err, projectdom.ErrTypeInvalid) {
		t.Fatalf("err = %v, want ErrTypeInvalid", err)
	}
}

func TestUpdateAccess_KindSwitchesModuleOnceThenFlagIsIndependent(t *testing.T) {
	ctx := t.Context()
	repo := newFakeProjectRepo()
	svc := New(repo, nil, nil)

	p, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "Assigned"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if p.SitesEnabled {
		t.Fatal("a standard project starts with the sites module off")
	}

	site := projectdom.ProjectTypeSite
	updated, err := svc.UpdateAccess(ctx, p.ID, projectdom.UpdateAccessInput{Type: &site})
	if err != nil {
		t.Fatalf("UpdateAccess: %v", err)
	}
	if !updated.SitesEnabled {
		t.Fatal("assigning the site kind switches the module on once")
	}

	// Afterwards the two are separate: pausing the site keeps the kind.
	off := false
	if updated, err = svc.UpdateAccess(ctx, p.ID, projectdom.UpdateAccessInput{SitesEnabled: &off}); err != nil {
		t.Fatalf("UpdateAccess(pause): %v", err)
	}
	if updated.SitesEnabled || !updated.IsSiteType() {
		t.Fatalf("paused site: type=%q sites_enabled=%v", updated.Type, updated.SitesEnabled)
	}

	// Taking the kind back is reversible and leaves the flag alone, so the
	// project keeps whatever module state the admin last set (migration 000155
	// never deletes site data — the gate is what decides reachability).
	standard := projectdom.ProjectTypeStandard
	if updated, err = svc.UpdateAccess(ctx, p.ID, projectdom.UpdateAccessInput{Type: &standard}); err != nil {
		t.Fatalf("UpdateAccess(revert): %v", err)
	}
	if updated.Type != projectdom.ProjectTypeStandard || updated.SitesEnabled {
		t.Fatalf("reverted: type=%q sites_enabled=%v", updated.Type, updated.SitesEnabled)
	}
}

func TestUpdateAccess_InvalidKindAndMissingProject(t *testing.T) {
	ctx := t.Context()
	repo := newFakeProjectRepo()
	svc := New(repo, nil, nil)

	p, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "Gate"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	blog := "blog"
	if _, err := svc.UpdateAccess(ctx, p.ID, projectdom.UpdateAccessInput{Type: &blog}); !errors.Is(err, projectdom.ErrTypeInvalid) {
		t.Fatalf("err = %v, want ErrTypeInvalid", err)
	}
	missing := uuid.New()
	if _, err := svc.UpdateAccess(ctx, missing, projectdom.UpdateAccessInput{Type: &blog}); !errors.Is(err, projectdom.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

// The gate answers the closed state for a project it cannot read, so a deleted
// row never leaves a site module reachable.
func TestSitesEnabled_MissingProjectIsClosed(t *testing.T) {
	svc := New(newFakeProjectRepo(), nil, nil)

	enabled, err := svc.SitesEnabled(t.Context(), uuid.New())
	if err != nil {
		t.Fatalf("SitesEnabled: %v", err)
	}
	if enabled {
		t.Fatal("an unreadable project must answer the closed state")
	}
}

func TestCrossAccess_GrantGatesTheSiteKindOnly(t *testing.T) {
	ctx := t.Context()
	repo := newFakeProjectRepo()
	svc := New(repo, nil, nil)

	site, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "Site", Type: projectdom.ProjectTypeSite})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	plain, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "Plain"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	target, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "Target"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	granted, err := svc.GrantCrossAccess(ctx, &projectdom.CrossAccess{ProjectID: site.ID, TargetProjectID: target.ID})
	if err != nil {
		t.Fatalf("GrantCrossAccess: %v", err)
	}
	if granted.Op != projectdom.CrossOpTasks {
		t.Fatalf("op = %q, want the default %q", granted.Op, projectdom.CrossOpTasks)
	}

	allowed, err := svc.CanCrossProject(ctx, site.ID, target.ID, "")
	if err != nil || !allowed {
		t.Fatalf("CanCrossProject = %v, %v; want allowed", allowed, err)
	}

	// The same grant on a standard project opens nothing: the kind is the
	// precondition, the row only names the target.
	if _, err := svc.GrantCrossAccess(ctx, &projectdom.CrossAccess{ProjectID: plain.ID, TargetProjectID: target.ID, Op: projectdom.CrossOpTasks}); err != nil {
		t.Fatalf("GrantCrossAccess(plain): %v", err)
	}
	if allowed, err := svc.CanCrossProject(ctx, plain.ID, target.ID, projectdom.CrossOpTasks); err != nil || allowed {
		t.Fatalf("standard project reach = %v, %v; want refused", allowed, err)
	}

	// Idempotent, so a panel saving the whole list twice is harmless.
	again, err := svc.GrantCrossAccess(ctx, &projectdom.CrossAccess{ProjectID: site.ID, TargetProjectID: target.ID, Op: projectdom.CrossOpTasks})
	if err != nil || again.ID != granted.ID {
		t.Fatalf("re-grant = %+v, %v; want the original row back", again, err)
	}

	list, err := svc.ListCrossAccess(ctx, site.ID)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListCrossAccess = %d rows, %v", len(list), err)
	}

	if err := svc.RevokeCrossAccess(ctx, site.ID, target.ID, projectdom.CrossOpTasks); err != nil {
		t.Fatalf("RevokeCrossAccess: %v", err)
	}
	if allowed, err := svc.CanCrossProject(ctx, site.ID, target.ID, projectdom.CrossOpTasks); err != nil || allowed {
		t.Fatalf("after revoke = %v, %v; want refused", allowed, err)
	}
	if err := svc.RevokeCrossAccess(ctx, site.ID, target.ID, projectdom.CrossOpTasks); !errors.Is(err, projectdom.ErrCrossAccessNotFound) {
		t.Fatalf("err = %v, want ErrCrossAccessNotFound", err)
	}
}

func TestCrossAccess_RefusedGrants(t *testing.T) {
	ctx := t.Context()
	repo := newFakeProjectRepo()
	svc := New(repo, nil, nil)

	site, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "Site", Type: projectdom.ProjectTypeSite})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if _, err := svc.GrantCrossAccess(ctx, &projectdom.CrossAccess{ProjectID: site.ID, TargetProjectID: site.ID, Op: projectdom.CrossOpTasks}); !errors.Is(err, projectdom.ErrCrossAccessSelf) {
		t.Fatalf("self grant: err = %v, want ErrCrossAccessSelf", err)
	}
	if _, err := svc.GrantCrossAccess(ctx, &projectdom.CrossAccess{ProjectID: site.ID, TargetProjectID: uuid.New(), Op: projectdom.CrossOpTasks}); !errors.Is(err, projectdom.ErrCrossAccessTargetMissing) {
		t.Fatalf("missing target: err = %v, want ErrCrossAccessTargetMissing", err)
	}
	if _, err := svc.GrantCrossAccess(ctx, &projectdom.CrossAccess{ProjectID: site.ID, TargetProjectID: site.ID, Op: "docs"}); !errors.Is(err, projectdom.ErrCrossAccessOpInvalid) {
		t.Fatalf("unknown op: err = %v, want ErrCrossAccessOpInvalid", err)
	}
	// A refused op can't be revoked either, and an unknown op never reaches the
	// repository, so no row can be orphaned by a typo.
	if err := svc.RevokeCrossAccess(ctx, site.ID, uuid.New(), "docs"); !errors.Is(err, projectdom.ErrCrossAccessOpInvalid) {
		t.Fatalf("revoke unknown op: err = %v, want ErrCrossAccessOpInvalid", err)
	}
}

// A project that holds no grant answers "no reach" rather than an error, so the
// task write path can call it on every cross-project request.
func TestCanCrossProject_SelfAndUnknownProjectAreSilent(t *testing.T) {
	ctx := t.Context()
	svc := New(newFakeProjectRepo(), nil, nil)

	id := uuid.New()
	if allowed, err := svc.CanCrossProject(ctx, id, id, projectdom.CrossOpTasks); err != nil || allowed {
		t.Fatalf("self = %v, %v; want refused without error", allowed, err)
	}
	if allowed, err := svc.CanCrossProject(ctx, id, uuid.New(), projectdom.CrossOpTasks); err != nil || allowed {
		t.Fatalf("missing project = %v, %v; want refused without error", allowed, err)
	}
}

// The write paths ask for a decision rather than a flag, because the two kinds of
// project answer differently: a standard project keeps the reach its own IAM gives
// it, while a site project reaches only where a super admin pointed it.
func TestEnsureCrossProject_KindDecides(t *testing.T) {
	ctx := t.Context()
	svc := New(newFakeProjectRepo(), nil, nil)

	site, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "Site", Type: projectdom.ProjectTypeSite})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	plain, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "Plain"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	target, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "Target"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// A project always writes in itself; no grant is read for it.
	if err := svc.EnsureCrossProject(ctx, site.ID, site.ID, ""); err != nil {
		t.Fatalf("own project: err = %v, want nil", err)
	}
	// The list does not bind a standard project, so its members work as before.
	if err := svc.EnsureCrossProject(ctx, plain.ID, target.ID, ""); err != nil {
		t.Fatalf("standard project: err = %v, want nil", err)
	}
	// A site project needs the row.
	if err := svc.EnsureCrossProject(ctx, site.ID, target.ID, ""); !errors.Is(err, projectdom.ErrCrossProjectNotAllowed) {
		t.Fatalf("ungoverned site: err = %v, want ErrCrossProjectNotAllowed", err)
	}
	// An operation no grant can name is refused before the table is read, so a
	// typo cannot be mistaken for a permission nobody granted.
	if err := svc.EnsureCrossProject(ctx, site.ID, target.ID, "docs"); !errors.Is(err, projectdom.ErrCrossProjectNotAllowed) {
		t.Fatalf("unknown op: err = %v, want ErrCrossProjectNotAllowed", err)
	}

	if _, err := svc.GrantCrossAccess(ctx, &projectdom.CrossAccess{ProjectID: site.ID, TargetProjectID: target.ID}); err != nil {
		t.Fatalf("GrantCrossAccess: %v", err)
	}
	if err := svc.EnsureCrossProject(ctx, site.ID, target.ID, projectdom.CrossOpTasks); err != nil {
		t.Fatalf("granted site: err = %v, want nil", err)
	}
	if err := svc.RevokeCrossAccess(ctx, site.ID, target.ID, projectdom.CrossOpTasks); err != nil {
		t.Fatalf("RevokeCrossAccess: %v", err)
	}
	// Revoking takes effect with the next decision, not the next deploy.
	if err := svc.EnsureCrossProject(ctx, site.ID, target.ID, projectdom.CrossOpTasks); !errors.Is(err, projectdom.ErrCrossProjectNotAllowed) {
		t.Fatalf("after revoke: err = %v, want ErrCrossProjectNotAllowed", err)
	}
	// An acting project nobody can read fails closed.
	if err := svc.EnsureCrossProject(ctx, uuid.New(), target.ID, ""); !errors.Is(err, projectdom.ErrCrossProjectNotAllowed) {
		t.Fatalf("missing acting project: err = %v, want ErrCrossProjectNotAllowed", err)
	}
}

// The pickers need to know whether a short list binds them at all, and they must
// never offer a target that no longer exists.
func TestCrossAccessTargets(t *testing.T) {
	ctx := t.Context()
	svc := New(newFakeProjectRepo(), nil, nil)

	site, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "Site", Type: projectdom.ProjectTypeSite})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	plain, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "Plain"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	crm, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "CRM"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	lost, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "Lost"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	view, err := svc.CrossAccessTargets(ctx, plain.ID)
	if err != nil {
		t.Fatalf("CrossAccessTargets(plain): %v", err)
	}
	if view.Constrained || len(view.Targets) != 0 {
		t.Fatalf("standard project view = %+v, want unconstrained with no list", view)
	}

	if _, err := svc.GrantCrossAccess(ctx, &projectdom.CrossAccess{ProjectID: site.ID, TargetProjectID: crm.ID}); err != nil {
		t.Fatalf("GrantCrossAccess: %v", err)
	}
	if _, err := svc.GrantCrossAccess(ctx, &projectdom.CrossAccess{ProjectID: site.ID, TargetProjectID: lost.ID}); err != nil {
		t.Fatalf("GrantCrossAccess(lost): %v", err)
	}
	// A target that stops existing is a stale grant rather than a reason to
	// break the panel.
	if err := svc.Delete(ctx, lost.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	view, err = svc.CrossAccessTargets(ctx, site.ID)
	if err != nil {
		t.Fatalf("CrossAccessTargets(site): %v", err)
	}
	if !view.Constrained {
		t.Fatal("a site project must answer constrained, so its picker offers only grants")
	}
	if len(view.Targets) != 1 || view.Targets[0].ProjectID != crm.ID || view.Targets[0].Name != "CRM" {
		t.Fatalf("targets = %+v, want only the live CRM project", view.Targets)
	}
	if view.Targets[0].Op != projectdom.CrossOpTasks {
		t.Fatalf("op = %q, want %q", view.Targets[0].Op, projectdom.CrossOpTasks)
	}
}
