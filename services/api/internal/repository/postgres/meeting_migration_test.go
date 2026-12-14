package postgres

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/migrations"
)

// The meetings migration has to hand meetings:write to the built-in writer
// roles of an installation that already exists, match its name-based rules
// (Admin/Editor/Owner/Manager), and leave every other role alone.
func TestMeetingMigrationBackfillsMeetingsWriteForBuiltInRoles(t *testing.T) {
	db := newIAMPGTestDB(t)

	legacy := `{"version": "2026-10-01", "statements": [{"sid": "ReadProject", "effect": "Allow", "actions": ["projects:read"], "resources": ["project/*"]}]}`
	seed := []struct {
		name      string
		wantGrant bool
	}{
		{"Admin", true},
		{"Editor", true},
		{"Owner", true},
		{"Manager", true},
		{"Viewer", false},
		{"Analyst", false},
		{"Custom writer", false},
	}
	for _, role := range seed {
		pgExec(t, db, `INSERT INTO roles (id, name, policy) VALUES ($1, $2, $3::jsonb)`, uuid.New(), role.name, legacy)
	}

	sqlBytes, err := fs.ReadFile(migrations.FS, "000103_meetings.sql")
	if err != nil {
		t.Fatalf("read meetings migration: %v", err)
	}
	backfill := meetingBackfillStatement(t, string(sqlBytes))

	// Twice: the migration is written to be safe on databases that already
	// carry the grant.
	for range 2 {
		if _, err := db.ExecContext(t.Context(), backfill); err != nil {
			t.Fatalf("run backfill: %v", err)
		}
	}

	policy := func(name string) string {
		var got string
		if err := db.QueryRowContext(t.Context(), `SELECT policy::text FROM roles WHERE name = $1`, name).Scan(&got); err != nil {
			t.Fatalf("read %s policy: %v", name, err)
		}
		return got
	}

	for _, role := range seed {
		got := policy(role.name)
		granted := strings.Contains(got, `"meetings:write"`)
		if granted != role.wantGrant {
			t.Errorf("%s: meetings:write granted = %v, want %v (policy %s)", role.name, granted, role.wantGrant, got)
		}
		if !role.wantGrant && got != legacy {
			t.Errorf("%s: policy changed for a role the backfill must not touch: %s", role.name, got)
		}
		if role.wantGrant && strings.Count(got, "ManageMeetings") != 1 {
			t.Errorf("%s: expected exactly one backfilled statement, policy %s", role.name, got)
		}
	}
}

// meetingBackfillStatement returns the UPDATE roles ... statement of the
// migration, so the test exercises the shipped SQL rather than a copy of it.
func meetingBackfillStatement(t *testing.T, migration string) string {
	t.Helper()
	start := strings.Index(migration, "UPDATE roles")
	if start < 0 {
		t.Fatal("meetings migration has no UPDATE roles backfill")
	}
	end := strings.Index(migration[start:], ";")
	if end < 0 {
		t.Fatal("meetings migration backfill is not terminated")
	}
	return migration[start : start+end+1]
}
