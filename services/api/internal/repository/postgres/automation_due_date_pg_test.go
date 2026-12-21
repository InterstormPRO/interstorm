package postgres

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

// newDueDateTrigger creates one active automation with a due_date_reached trigger
// whose offset is configurable per test.
func newDueDateTrigger(t *testing.T, f *scopeFx, offsetMinutes int) (automationID, nodeID uuid.UUID) {
	t.Helper()
	automationID, nodeID = uuid.New(), uuid.New()
	pgExec(t, f.db, `INSERT INTO automations (id, project_id, name, status) VALUES ($1,$2,'due','active')`, automationID, f.p)
	pgExec(t, f.db, `INSERT INTO automation_nodes (id, automation_id, kind, type, config)
		VALUES ($1,$2,'trigger','due_date_reached', jsonb_build_object('due_date_offset_minutes', $3::int))`, nodeID, automationID, offsetMinutes)
	return automationID, nodeID
}

// insertTaskDue adds a task carrying a calendar due date, optionally soft-deleted.
func insertTaskDue(t *testing.T, f *scopeFx, number int, due string, deleted bool) uuid.UUID {
	t.Helper()
	id := uuid.New()
	var dueArg any
	if due != "" {
		dueArg = due
	}
	pgExec(t, f.db, `INSERT INTO tasks (id, project_id, task_number, title, due_date, deleted_at)
		VALUES ($1,$2,$3,'t',$4::date, CASE WHEN $5 THEN NOW() END)`, id, f.p, number, dueArg, deleted)
	return id
}

// TestListDueDateCandidates_ComparesInUTC checks that a due date is reached at
// midnight UTC whatever the session's time zone. While the comparison resolved
// against the session clock, a session at UTC+14 saw tomorrow's task as due from
// 10:00 UTC and one at UTC-12 missed today's task until 12:00 UTC, so one of the
// two zones below failed at any hour of the day.
func TestListDueDateCandidates_ComparesInUTC(t *testing.T) {
	f := newScopeFx(t)
	ctx := context.Background()
	repo := NewAutomationRepository(f.db)
	// One connection, so SET TIME ZONE applies to the repository's queries too.
	f.db.SetMaxOpenConns(1)

	var today, tomorrow string
	if err := f.db.QueryRowContext(ctx, `SELECT d::text, (d+1)::text FROM (SELECT (CURRENT_TIMESTAMP AT TIME ZONE 'UTC')::date AS d) x`).
		Scan(&today, &tomorrow); err != nil {
		t.Fatal(err)
	}
	dueToday := insertTaskDue(t, f, 1, today, false)
	dueTomorrow := insertTaskDue(t, f, 2, tomorrow, false)
	_, nodeID := newDueDateTrigger(t, f, 0)

	for _, zone := range []string{"UTC", "Pacific/Kiritimati", "Etc/GMT+12"} {
		pgExec(t, f.db, "SELECT set_config('TimeZone', $1, false)", zone)
		all, err := repo.ListDueDateCandidates(ctx)
		if err != nil {
			t.Fatal(err)
		}
		got := map[uuid.UUID]bool{}
		for _, c := range all {
			if c.Node.ID == nodeID {
				got[c.TaskID] = true
			}
		}
		if !got[dueToday] {
			t.Errorf("session zone %s: task due today (UTC) is not a candidate", zone)
		}
		if got[dueTomorrow] {
			t.Errorf("session zone %s: task due tomorrow (UTC) is already a candidate", zone)
		}
	}
}
