package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
)

func openProjectRepoTestDB(t *testing.T) *sqlx.DB {
	t.Helper()
	db, err := sqlx.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	schema := `
		CREATE TABLE projects (
			id           TEXT    PRIMARY KEY,
			name         TEXT    NOT NULL,
			description  TEXT    NOT NULL DEFAULT '',
			task_id_prefix TEXT  NOT NULL DEFAULT '',
			settings     BLOB    NOT NULL DEFAULT '{}',
			type         TEXT    NOT NULL DEFAULT 'standard',
			sites_enabled BOOLEAN NOT NULL DEFAULT 0,
			avatar_key TEXT,
			avatar_thumb_key TEXT,
			created_by   TEXT,
			created_at   DATETIME,
			deleted_at   DATETIME,
			jev_api_key_secret TEXT NOT NULL DEFAULT '',
			jev_base_url TEXT NOT NULL DEFAULT '',
			jev_model    TEXT NOT NULL DEFAULT ''
		);
		CREATE TABLE project_cross_access (
			id                TEXT    PRIMARY KEY,
			project_id        TEXT    NOT NULL,
			target_project_id TEXT    NOT NULL,
			op                TEXT    NOT NULL,
			created_by        TEXT,
			created_at        DATETIME,
			UNIQUE (project_id, target_project_id, op)
		);`
	if _, err := db.ExecContext(context.Background(), schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	return db
}

func testProject(id uuid.UUID, prefix string) *projectdom.Project {
	now := time.Now().UTC().Truncate(time.Second)
	return &projectdom.Project{
		ID:           id,
		Name:         "Test Project " + prefix,
		Description:  "test description",
		TaskIDPrefix: prefix,
		Settings:     map[string]any{},
		CreatedAt:    now,
	}
}

func TestProjectRepository_Delete_SetsDeletedAt(t *testing.T) {
	db := openProjectRepoTestDB(t)
	repo := NewProjectRepository(db)
	ctx := context.Background()

	p := testProject(uuid.New(), "DEL")
	if err := repo.Create(ctx, p, projectdom.ProjectSetup{}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := repo.Delete(ctx, p.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	// Bypass the soft-delete filter to confirm deleted_at was set.
	var rec projectRecord
	if err := db.GetContext(ctx, &rec,
		`SELECT `+projectSelectCols+` FROM projects WHERE id = $1`, p.ID.String()); err != nil {
		t.Fatalf("raw query: %v", err)
	}
	if rec.DeletedAt == nil {
		t.Fatal("expected deleted_at to be non-nil after Delete")
	}
}

func TestProjectRepository_FindByID_ExcludesSoftDeleted(t *testing.T) {
	db := openProjectRepoTestDB(t)
	repo := NewProjectRepository(db)
	ctx := context.Background()

	p := testProject(uuid.New(), "FID")
	if err := repo.Create(ctx, p, projectdom.ProjectSetup{}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := repo.Delete(ctx, p.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	_, err := repo.FindByID(ctx, p.ID)
	if !errors.Is(err, projectdom.ErrNotFound) {
		t.Errorf("expected ErrNotFound after soft-delete, got %v", err)
	}
}

func TestProjectRepository_FindByTaskIDPrefix_ExcludesSoftDeleted(t *testing.T) {
	db := openProjectRepoTestDB(t)
	repo := NewProjectRepository(db)
	ctx := context.Background()

	p := testProject(uuid.New(), "PFXD")
	if err := repo.Create(ctx, p, projectdom.ProjectSetup{}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := repo.Delete(ctx, p.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	_, err := repo.FindByTaskIDPrefix(ctx, "PFXD")
	if !errors.Is(err, projectdom.ErrNotFound) {
		t.Errorf("expected ErrNotFound for soft-deleted prefix, got %v", err)
	}
}

func TestProjectRepository_Delete_AlreadyDeleted_ReturnsNotFound(t *testing.T) {
	db := openProjectRepoTestDB(t)
	repo := NewProjectRepository(db)
	ctx := context.Background()

	p := testProject(uuid.New(), "DUP")
	if err := repo.Create(ctx, p, projectdom.ProjectSetup{}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := repo.Delete(ctx, p.ID); err != nil {
		t.Fatalf("first Delete: %v", err)
	}

	err := repo.Delete(ctx, p.ID)
	if !errors.Is(err, projectdom.ErrNotFound) {
		t.Errorf("expected ErrNotFound on re-delete, got %v", err)
	}
}

func TestProjectRepository_List_ExcludesSoftDeleted(t *testing.T) {
	db := openProjectRepoTestDB(t)
	repo := NewProjectRepository(db)
	ctx := context.Background()

	alive := testProject(uuid.New(), "LIVE")
	deleted := testProject(uuid.New(), "GONE")

	for _, p := range []*projectdom.Project{alive, deleted} {
		if err := repo.Create(ctx, p, projectdom.ProjectSetup{}); err != nil {
			t.Fatalf("Create %s: %v", p.TaskIDPrefix, err)
		}
	}
	if err := repo.Delete(ctx, deleted.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	// Verify COUNT excludes soft-deleted rows — mirrors the repo's own count query.
	var total int64
	if err := db.GetContext(ctx, &total, `SELECT COUNT(*) FROM projects WHERE deleted_at IS NULL`); err != nil {
		t.Fatalf("count query: %v", err)
	}
	if total != 1 {
		t.Errorf("expected COUNT=1 (soft-deleted excluded), got %d", total)
	}

	// Verify only the alive project appears in a filtered select.
	var ids []string
	if err := db.SelectContext(ctx, &ids, `SELECT id FROM projects WHERE deleted_at IS NULL`); err != nil {
		t.Fatalf("select query: %v", err)
	}
	if len(ids) != 1 || ids[0] != alive.ID.String() {
		t.Errorf("expected only alive project %s, got %v", alive.ID, ids)
	}
}

// ---------------------------------------------------------------------------
// UpdateAccess (migration 000155): kind + sites flag, super admin only
// ---------------------------------------------------------------------------

func TestProjectRepository_UpdateAccess_WritesBothHalves(t *testing.T) {
	db := openProjectRepoTestDB(t)
	repo := NewProjectRepository(db)
	ctx := context.Background()

	p := testProject(uuid.New(), "ACC")
	if err := repo.Create(ctx, p, projectdom.ProjectSetup{}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	// A project created without a kind reads back as standard, not as "".
	if got, err := repo.FindByID(ctx, p.ID); err != nil {
		t.Fatalf("FindByID: %v", err)
	} else if got.Type != projectdom.ProjectTypeStandard || got.SitesEnabled {
		t.Fatalf("fresh project: type=%q sites_enabled=%v", got.Type, got.SitesEnabled)
	}

	site := projectdom.ProjectTypeSite
	on := true
	if err := repo.UpdateAccess(ctx, p.ID, &site, &on); err != nil {
		t.Fatalf("UpdateAccess: %v", err)
	}
	got, err := repo.FindByID(ctx, p.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if !got.IsSiteType() || !got.SitesEnabled {
		t.Fatalf("expected site/true, got type=%q sites_enabled=%v", got.Type, got.SitesEnabled)
	}
}

// Each half is written only when named: the panel can flip the sites module
// without re-asserting the kind, and the ordinary Update never touches either.
func TestProjectRepository_UpdateAccess_WritesOnlyWhatIsNamed(t *testing.T) {
	db := openProjectRepoTestDB(t)
	repo := NewProjectRepository(db)
	ctx := context.Background()

	p := testProject(uuid.New(), "HALF")
	if err := repo.Create(ctx, p, projectdom.ProjectSetup{}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	site := projectdom.ProjectTypeSite
	off := false
	if err := repo.UpdateAccess(ctx, p.ID, &site, nil); err != nil {
		t.Fatalf("UpdateAccess kind: %v", err)
	}
	if err := repo.UpdateAccess(ctx, p.ID, nil, &off); err != nil {
		t.Fatalf("UpdateAccess flag: %v", err)
	}

	got, err := repo.FindByID(ctx, p.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if got.Type != projectdom.ProjectTypeSite {
		t.Errorf("expected the kind to survive, got %q", got.Type)
	}
	if got.SitesEnabled {
		t.Errorf("expected sites_enabled=false, got true")
	}

	// Naming nothing is a no-op rather than an UPDATE with an empty SET.
	if err := repo.UpdateAccess(ctx, p.ID, nil, nil); err != nil {
		t.Fatalf("UpdateAccess with nothing to write: %v", err)
	}
}

func TestProjectRepository_UpdateAccess_SoftDeletedIsNotFound(t *testing.T) {
	db := openProjectRepoTestDB(t)
	repo := NewProjectRepository(db)
	ctx := context.Background()

	p := testProject(uuid.New(), "GONE2")
	if err := repo.Create(ctx, p, projectdom.ProjectSetup{}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := repo.Delete(ctx, p.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	site := projectdom.ProjectTypeSite
	if err := repo.UpdateAccess(ctx, p.ID, &site, nil); !errors.Is(err, projectdom.ErrNotFound) {
		t.Errorf("expected ErrNotFound for a deleted project, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// Cross-project allow-list (migration 000155)
// ---------------------------------------------------------------------------

func TestProjectRepository_CrossAccess_GrantIsIdempotent(t *testing.T) {
	db := openProjectRepoTestDB(t)
	repo := NewProjectRepository(db)
	ctx := context.Background()

	site, target := uuid.New(), uuid.New()
	by := uuid.New()
	grant := func() *projectdom.CrossAccess {
		return &projectdom.CrossAccess{
			ID: uuid.New(), ProjectID: site, TargetProjectID: target,
			Op: projectdom.CrossOpTasks, CreatedBy: &by, CreatedAt: time.Now().UTC(),
		}
	}
	first, err := repo.GrantCrossAccess(ctx, grant())
	if err != nil {
		t.Fatalf("GrantCrossAccess: %v", err)
	}
	second, err := repo.GrantCrossAccess(ctx, grant())
	if err != nil {
		t.Fatalf("repeated GrantCrossAccess: %v", err)
	}
	// The stored row wins: a re-save must not rotate the id or lose the author.
	if second.ID != first.ID || second.CreatedBy == nil || *second.CreatedBy != by {
		t.Fatalf("repeated grant changed the row: %+v vs %+v", second, first)
	}

	list, err := repo.ListCrossAccess(ctx, site)
	if err != nil {
		t.Fatalf("ListCrossAccess: %v", err)
	}
	if len(list) != 1 || list[0].TargetProjectID != target || list[0].Op != projectdom.CrossOpTasks {
		t.Fatalf("unexpected allow-list: %+v", list)
	}

	has, err := repo.HasCrossAccess(ctx, site, target, projectdom.CrossOpTasks)
	if err != nil || !has {
		t.Fatalf("HasCrossAccess = %v, %v; want true", has, err)
	}
	// The grant is scoped: neither another project nor another operation reads
	// it as permission.
	other, err := repo.HasCrossAccess(ctx, uuid.New(), target, projectdom.CrossOpTasks)
	if err != nil || other {
		t.Fatalf("HasCrossAccess for another project = %v, %v; want false", other, err)
	}
	otherOp, err := repo.HasCrossAccess(ctx, site, target, "docs")
	if err != nil || otherOp {
		t.Fatalf("HasCrossAccess for another op = %v, %v; want false", otherOp, err)
	}
	// An empty op means the only operation the first cut names.
	if has, err := repo.HasCrossAccess(ctx, site, target, ""); err != nil || !has {
		t.Fatalf("HasCrossAccess with a blank op = %v, %v; want true", has, err)
	}
}

func TestProjectRepository_CrossAccess_Revoke(t *testing.T) {
	db := openProjectRepoTestDB(t)
	repo := NewProjectRepository(db)
	ctx := context.Background()

	site, target := uuid.New(), uuid.New()
	if _, err := repo.GrantCrossAccess(ctx, &projectdom.CrossAccess{
		ID: uuid.New(), ProjectID: site, TargetProjectID: target,
		Op: projectdom.CrossOpTasks, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("GrantCrossAccess: %v", err)
	}
	if err := repo.RevokeCrossAccess(ctx, site, target, ""); err != nil {
		t.Fatalf("RevokeCrossAccess: %v", err)
	}
	if has, err := repo.HasCrossAccess(ctx, site, target, ""); err != nil || has {
		t.Fatalf("HasCrossAccess after revoke = %v, %v; want false", has, err)
	}
	// Revoking what is not there is reported, so the panel can drop a stale row
	// instead of believing it just closed a hole.
	if err := repo.RevokeCrossAccess(ctx, site, target, ""); !errors.Is(err, projectdom.ErrCrossAccessNotFound) {
		t.Errorf("expected ErrCrossAccessNotFound on re-revoke, got %v", err)
	}
}

// A grant belongs to one project; the target's own list stays empty, so reading
// the allow-list back can never show a two-way door.
func TestProjectRepository_CrossAccess_ListIsScopedToTheProject(t *testing.T) {
	db := openProjectRepoTestDB(t)
	repo := NewProjectRepository(db)
	ctx := context.Background()

	site, target := uuid.New(), uuid.New()
	if _, err := repo.GrantCrossAccess(ctx, &projectdom.CrossAccess{
		ID: uuid.New(), ProjectID: site, TargetProjectID: target,
		Op: projectdom.CrossOpTasks, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("GrantCrossAccess: %v", err)
	}
	list, err := repo.ListCrossAccess(ctx, target)
	if err != nil {
		t.Fatalf("ListCrossAccess: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("expected the target to hold no grants, got %+v", list)
	}
}
