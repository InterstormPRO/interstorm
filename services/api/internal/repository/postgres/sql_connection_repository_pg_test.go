package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	sqlconndom "github.com/InterstormPRO/interstorm/services/api/internal/domain/sqlconn"
)

// TestSQLConnectionRepository_CRUD runs against the disposable database
// newIAMPGTestDB creates on INTERSTORM_TEST_PG_DSN's server, and is skipped without
// one. It pins what a fake repository cannot: the case-insensitive unique
// name, the two RETURNING projections (whether the sealed password leaks into
// a list), and the binding replace's unnest / foreign-key behaviour.
func TestSQLConnectionRepository_CRUD(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo := NewSQLConnectionRepository(db)
	ctx := context.Background()

	secret := "sealed-password"
	write := sqlconndom.Write{
		Name:           "Warehouse",
		Engine:         sqlconndom.EnginePostgreSQL,
		Host:           "db.internal",
		Port:           5432,
		Database:       "analytics",
		Username:       "ro",
		PasswordSecret: &secret,
		TLSMode:        sqlconndom.TLSDisable,
	}
	created, err := repo.CreateConnection(ctx, write, nil)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.ID == uuid.Nil || !created.HasPassword || created.PasswordSecret != secret {
		t.Fatalf("create returned %+v, want the sealed password and HasPassword", created)
	}
	if !created.ReadOnly || created.Engine != sqlconndom.EnginePostgreSQL || created.Port != 5432 {
		t.Fatalf("create returned %+v, want a read-only postgresql connection", created)
	}

	// The unique index is case-insensitive: the same name in another case is
	// a conflict, not a second connection.
	duplicate := write
	duplicate.Name = "wareHOUSE"
	if _, err := repo.CreateConnection(ctx, duplicate, nil); !errors.Is(err, sqlconndom.ErrNameTaken) {
		t.Fatalf("duplicate name error = %v, want ErrNameTaken", err)
	}

	// The list projection must not carry the ciphertext.
	list, err := repo.ListConnections(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 || list[0].PasswordSecret != "" || !list[0].HasPassword {
		t.Fatalf("list = %+v, want one connection with HasPassword and no secret", list)
	}

	// Name uniqueness is per scope: a project may reuse a workspace name. The
	// project-owned row stays out of the workspace list and shows up only in
	// its own project's combined list.
	projectID := uuid.New()
	owned := write
	owned.ProjectID = &projectID
	if _, err := repo.CreateConnection(ctx, owned, nil); err != nil {
		t.Fatalf("create project-owned: %v", err)
	}
	list, err = repo.ListConnections(ctx)
	if err != nil || len(list) != 1 || list[0].ProjectID != nil {
		t.Fatalf("workspace list = %+v, %v, want the workspace row only", list, err)
	}
	combined, err := repo.ListConnectionsForProject(ctx, projectID)
	if err != nil || len(combined) != 2 {
		t.Fatalf("project list = %d, %v, want two connections", len(combined), err)
	}
	other, err := repo.ListConnectionsForProject(ctx, uuid.New())
	if err != nil || len(other) != 1 || other[0].ProjectID != nil {
		t.Fatalf("other project list = %+v, %v, want the workspace row only", other, err)
	}

	// A nil PasswordSecret on update keeps the stored password.
	write.Name = "Warehouse (renamed)"
	write.PasswordSecret = nil
	write.TLSMode = sqlconndom.TLSRequire
	updated, err := repo.UpdateConnection(ctx, created.ID, write)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Name != "Warehouse (renamed)" || updated.TLSMode != sqlconndom.TLSRequire {
		t.Fatalf("update returned %+v, want the new name and tls mode", updated)
	}
	if updated.PasswordSecret != secret || !updated.HasPassword {
		t.Fatalf("update returned %+v, want the stored password kept", updated)
	}

	if _, err := repo.UpdateConnection(ctx, uuid.New(), write); !errors.Is(err, sqlconndom.ErrNotFound) {
		t.Fatalf("update unknown = %v, want ErrNotFound", err)
	}

	// Bindings: replace is exact, an unknown id is a foreign-key answer, and
	// an empty set clears.
	agentID := fx.agent(nil, false)
	if err := repo.ReplaceAgentBindings(ctx, agentID, []uuid.UUID{created.ID}); err != nil {
		t.Fatalf("bind: %v", err)
	}
	ids, err := repo.BoundConnectionIDs(ctx, agentID)
	if err != nil {
		t.Fatalf("bound ids: %v", err)
	}
	if len(ids) != 1 || ids[0] != created.ID {
		t.Fatalf("bound ids = %v, want the one connection", ids)
	}
	bindings, err := repo.ListAgentBindings(ctx, agentID)
	if err != nil {
		t.Fatalf("list bindings: %v", err)
	}
	if len(bindings) != 1 || bindings[0].Name != "Warehouse (renamed)" || !bindings[0].Enabled {
		t.Fatalf("bindings = %+v, want the connection's name", bindings)
	}
	if err := repo.ReplaceAgentBindings(ctx, agentID, []uuid.UUID{uuid.New()}); !errors.Is(err, sqlconndom.ErrUnknownConnection) {
		t.Fatalf("bind unknown = %v, want ErrUnknownConnection", err)
	}
	if err := repo.ReplaceAgentBindings(ctx, agentID, nil); err != nil {
		t.Fatalf("clear bindings: %v", err)
	}
	if ids, err := repo.BoundConnectionIDs(ctx, agentID); err != nil || len(ids) != 0 {
		t.Fatalf("bound ids after clear = %v, %v, want none", ids, err)
	}

	// Deleting the connection removes its bindings through ON DELETE CASCADE.
	if err := repo.ReplaceAgentBindings(ctx, agentID, []uuid.UUID{created.ID}); err != nil {
		t.Fatalf("re-bind: %v", err)
	}
	if err := repo.DeleteConnection(ctx, created.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := repo.DeleteConnection(ctx, created.ID); !errors.Is(err, sqlconndom.ErrNotFound) {
		t.Fatalf("second delete = %v, want ErrNotFound", err)
	}
	var remaining int
	if err := db.GetContext(ctx, &remaining, `SELECT count(*) FROM agent_sql_bindings WHERE connection_id = $1`, created.ID); err != nil {
		t.Fatalf("count bindings: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("%d bindings survived the connection's deletion", remaining)
	}
}
