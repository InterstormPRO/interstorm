package postgres

import (
	"errors"
	"testing"

	httpsecretdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/httpsecret"
)

// TestHttpSecretRepository_ScopeAndNames covers what only a database can: the
// two partial unique indexes that make a name unique per scope rather than
// globally, and the read paths that must never carry a value.
func TestHttpSecretRepository_ScopeAndNames(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo := NewHttpSecretRepository(db)
	ctx := t.Context()

	project := fx.project()
	other := fx.project()
	creator := fx.user(false)

	workspace, err := repo.CreateValue(ctx, httpsecretdom.Write{
		Name: "ЭДО токен", ValueSecret: secretPtr("ws-secret"),
	}, &creator)
	if err != nil {
		t.Fatalf("create workspace secret: %v", err)
	}
	if workspace.ProjectID != nil {
		t.Fatalf("created secret = %+v, want a workspace-wide row", workspace)
	}
	if workspace.SecretValue != "ws-secret" {
		t.Fatalf("the create read must return the value it was given, got %q", workspace.SecretValue)
	}

	// The same label is free inside a project: copying a workspace secret into a
	// project with its name intact has to work.
	scoped, err := repo.CreateValue(ctx, httpsecretdom.Write{
		ProjectID: &project, Name: "ЭДО токен", ValueSecret: secretPtr("project-secret"),
	}, nil)
	if err != nil {
		t.Fatalf("create project secret with the workspace's name: %v", err)
	}
	if scoped.ProjectID == nil || *scoped.ProjectID != project {
		t.Fatalf("scoped secret = %+v", scoped)
	}

	// Within one scope the name is unique, and the index is the only thing that
	// says so — the service does not pre-check.
	if _, err := repo.CreateValue(ctx, httpsecretdom.Write{
		ProjectID: &project, Name: "ЭДО токен", ValueSecret: secretPtr("x"),
	}, nil); !errors.Is(err, httpsecretdom.ErrNameTaken) {
		t.Fatalf("duplicate name in the same project err = %v, want ErrNameTaken", err)
	}
	// lower(name) makes it case-insensitive too. ASCII carries that assertion
	// without depending on the database's Cyrillic case folding.
	if _, err := repo.CreateValue(ctx, httpsecretdom.Write{
		Name: "EDS token", ValueSecret: secretPtr("x"),
	}, nil); err != nil {
		t.Fatalf("create the workspace secret: %v", err)
	}
	if _, err := repo.CreateValue(ctx, httpsecretdom.Write{
		Name: "eds TOKEN", ValueSecret: secretPtr("x"),
	}, nil); !errors.Is(err, httpsecretdom.ErrNameTaken) {
		t.Fatalf("case-variant workspace name err = %v, want ErrNameTaken", err)
	}

	// Lists are the settings screen's read: no values, and a project sees its own
	// plus the workspace's.
	all, err := repo.ListValues(ctx)
	if err != nil {
		t.Fatalf("list workspace: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("workspace list = %+v, want the two workspace rows", all)
	}
	for _, v := range all {
		if v.SecretValue != "" {
			t.Fatal("a list read must never carry a value")
		}
	}
	mine, err := repo.ListValuesForProject(ctx, project)
	if err != nil {
		t.Fatalf("list for project: %v", err)
	}
	if len(mine) != 3 {
		t.Fatalf("project list has %d rows, want its own plus the workspace's", len(mine))
	}
	theirs, err := repo.ListValuesForProject(ctx, other)
	if err != nil {
		t.Fatalf("list for another project: %v", err)
	}
	for _, v := range theirs {
		if v.ID == scoped.ID {
			t.Fatal("another project must not see this project's secret")
		}
	}

	// A rename onto a name another row of the same project holds is refused,
	// while a name the workspace holds stays free to take.
	second, err := repo.CreateValue(ctx, httpsecretdom.Write{
		ProjectID: &project, Name: "Клиника", ValueSecret: secretPtr("clinic"),
	}, nil)
	if err != nil {
		t.Fatalf("create second project secret: %v", err)
	}
	if _, err := repo.UpdateValue(ctx, second.ID, httpsecretdom.Write{
		ProjectID: &project, Name: "EDS token",
	}); err != nil {
		t.Fatalf("rename onto the workspace's name: %v", err)
	}
	if _, err := repo.UpdateValue(ctx, second.ID, httpsecretdom.Write{
		ProjectID: &project, Name: "ЭДО токен",
	}); !errors.Is(err, httpsecretdom.ErrNameTaken) {
		t.Fatalf("rename onto a taken name err = %v, want ErrNameTaken", err)
	}

	// The edit form sends no value when only the label changed; COALESCE is what
	// keeps the credential from being wiped by its own rename.
	renamed, err := repo.UpdateValue(ctx, scoped.ID, httpsecretdom.Write{ProjectID: &project, Name: "ЭДО прод"})
	if err != nil {
		t.Fatalf("rename: %v", err)
	}
	if renamed.SecretValue != "project-secret" {
		t.Fatalf("value after a name-only update = %q, want the stored one kept", renamed.SecretValue)
	}
	cleared, err := repo.UpdateValue(ctx, scoped.ID, httpsecretdom.Write{
		ProjectID: &project, Name: "ЭДО прод", ValueSecret: secretPtr(""),
	})
	if err != nil {
		t.Fatalf("clear the value: %v", err)
	}
	if cleared.SecretValue != "" {
		t.Fatalf("value after an explicit empty one = %q", cleared.SecretValue)
	}

	if err := repo.DeleteValue(ctx, workspace.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := repo.GetValue(ctx, workspace.ID); !errors.Is(err, httpsecretdom.ErrNotFound) {
		t.Fatalf("get after delete err = %v, want ErrNotFound", err)
	}
	if err := repo.DeleteValue(ctx, workspace.ID); !errors.Is(err, httpsecretdom.ErrNotFound) {
		t.Fatalf("second delete err = %v, want ErrNotFound", err)
	}
}

// TestHttpSecretRepository_AccountCleanup is the created_by cascade: losing the
// person who typed a secret must not take the secret with it, because nodes are
// still referencing it.
func TestHttpSecretRepository_AccountCleanup(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo := NewHttpSecretRepository(db)
	ctx := t.Context()

	creator := fx.user(false)
	created, err := repo.CreateValue(ctx, httpsecretdom.Write{
		Name: "Банковское", ValueSecret: secretPtr("tok"),
	}, &creator)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.CreatedBy == nil || *created.CreatedBy != creator {
		t.Fatalf("created_by = %v, want the account that entered it", created.CreatedBy)
	}

	pgExec(t, db, `DELETE FROM accounts WHERE id = $1`, creator)
	after, err := repo.GetValue(ctx, created.ID)
	if err != nil {
		t.Fatalf("get after the creator was removed: %v", err)
	}
	if after.CreatedBy != nil {
		t.Fatalf("created_by = %v, want it cleared rather than the row deleted", after.CreatedBy)
	}
	if after.SecretValue != "tok" {
		t.Fatal("the credential must outlive the account that stored it")
	}
}

// secretPtr keeps the Write's nil-means-keep-the-stored-one contract readable
// at the call site.
func secretPtr(v string) *string { return &v }
