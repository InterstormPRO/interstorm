package integration_test

import (
	"encoding/json"
	"io/fs"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/bootstrap/defaultroles"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/database"
	"github.com/InterstormPRO/interstorm/services/api/migrations"
)

const (
	chatOperatorMigrationFile = "000098_chat_operator_role.sql"
	// 000150 adds the read actions the template gained after 000098 was written,
	// so the seeded policy can match the template again.
	chatOperatorReadActionsMigrationFile = "000150_backfill_analyst_and_chat_operator_read_actions.sql"
)

// Migration 000098 gives every existing project the "Chat operator" role and is
// safe to run twice.
func TestChatOperatorRoleMigration(t *testing.T) {
	db := newMigrationTestDB(t)
	if err := database.RunMigrationsFS(db, migrationsBefore(t, chatOperatorMigrationFile)); err != nil {
		t.Fatalf("migrate to 000097: %v", err)
	}
	migrationSQL, err := fs.ReadFile(migrations.FS, chatOperatorMigrationFile)
	if err != nil {
		t.Fatal(err)
	}
	readActionsSQL, err := fs.ReadFile(migrations.FS, chatOperatorReadActionsMigrationFile)
	if err != nil {
		t.Fatal(err)
	}

	a, b := uuid.New(), uuid.New()
	mustExec(t, db, `INSERT INTO projects (id, name) VALUES ($1, 'A'), ($2, 'B')`, a, b)
	// B already has a role of that name; the migration must leave it alone.
	mustExec(t, db, `INSERT INTO roles (name, description, policy, project_id, is_system) VALUES
		('Chat operator', 'hand-written', '{"version":"2026-10-01","statements":[{"effect":"Allow","actions":["tasks:read"],"resources":["project/*/task/*"]}]}'::jsonb, $1, false)`, b)

	policies := func(p uuid.UUID) []string {
		rows, err := db.QueryContext(t.Context(), `SELECT policy::text FROM roles WHERE project_id = $1 AND name = 'Chat operator'`, p)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			out = append(out, s)
		}
		return out
	}

	for run := 1; run <= 2; run++ {
		if _, err := db.ExecContext(t.Context(), string(migrationSQL)); err != nil {
			t.Fatalf("run %d: apply %s: %v", run, chatOperatorMigrationFile, err)
		}
		if _, err := db.ExecContext(t.Context(), string(readActionsSQL)); err != nil {
			t.Fatalf("run %d: apply %s: %v", run, chatOperatorReadActionsMigrationFile, err)
		}
		got := policies(a)
		if len(got) != 1 {
			t.Fatalf("run %d: project A has %d Chat operator roles, want 1", run, len(got))
		}
		if strings.Contains(got[0], defaultroles.ProjectIDToken) {
			t.Errorf("run %d: policy keeps the %s token: %s", run, defaultroles.ProjectIDToken, got[0])
		}
		assertSamePolicyAsChatOperatorTemplate(t, a, got[0])

		// The hand-written role in B is untouched: one row, its own policy.
		var descB, policyB string
		if err := db.QueryRowContext(t.Context(), `SELECT description, policy::text FROM roles WHERE project_id = $1 AND name = 'Chat operator'`, b).Scan(&descB, &policyB); err != nil {
			t.Fatalf("run %d: project B role: %v", run, err)
		}
		if descB != "hand-written" {
			t.Errorf("run %d: project B role was overwritten: %s", run, policyB)
		}
		// 000150 rewrites only the statement it shipped with, so a hand-written
		// role of the same name keeps its own actions.
		if strings.Contains(policyB, "connections:read") {
			t.Errorf("run %d: project B hand-written role gained an action: %s", run, policyB)
		}
	}
}

// assertSamePolicyAsChatOperatorTemplate checks the migrated policy matches what
// a new project gets from the shipped template, so the two cannot drift.
func assertSamePolicyAsChatOperatorTemplate(t *testing.T, project uuid.UUID, got string) {
	t.Helper()
	var want []byte
	for _, r := range defaultroles.Instantiate(project) {
		if r.Name == "Chat operator" {
			want = r.Policy
		}
	}
	if want == nil {
		t.Fatal("no Chat operator template in defaultroles")
	}
	var g, w any
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("migrated Chat operator policy differs from the template:\n got  %s\n want %s", got, want)
	}
}
