package postgres

// Postgres-backed tests for the mail_wait_reply pause ledger (migration 000131). The engine's
// own tests run against a fake; these prove the three things only the database can: that a
// pause is one row per (run, request), that exactly one resumer can claim it, and that
// deleting the request releases the walks waiting on it. Running at all proves the migration
// applies, because the harness replays every embedded migration into a scratch database.

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
)

// mailWaitFx seeds the rows a pause points at: a project, an active automation with one
// mail_wait_reply node, a run of it, and a mailbox with a request inside.
//
// The mailbox and the thread are written here rather than through the mail repository because
// this test is about a foreign key and a unique index: reaching them through another feature's
// write path would make a failure about that feature instead.
func mailWaitFx(t *testing.T) (repo *AutomationRepository, ctx context.Context, fx mailWaitFixture) {
	t.Helper()
	scope := newScopeFx(t)
	ctx = context.Background()
	fx = mailWaitFixture{
		projectID:  scope.p,
		automation: uuid.New(),
		node:       uuid.New(),
		run:        uuid.New(),
		mailbox:    uuid.New(),
		thread:     uuid.New(),
	}

	pgExec(t, scope.db, `INSERT INTO automations (id, project_id, name, status) VALUES ($1,$2,'mail waits','active')`, fx.automation, fx.projectID)
	pgExec(t, scope.db, `INSERT INTO automation_nodes (id, automation_id, kind, type, config) VALUES ($1,$2,'action','mail_wait_reply','{}'::jsonb)`, fx.node, fx.automation)
	pgExec(t, scope.db, `INSERT INTO automation_runs (id, automation_id, trigger_node_id, status, started_at) VALUES ($1,$2,$3,'running',NOW())`, fx.run, fx.automation, fx.node)
	pgExec(t, scope.db, `INSERT INTO mail_mailboxes (id, project_id, provider, email, auth_kind) VALUES ($1,$2,'generic','waits@interstorm.test','app_password')`, fx.mailbox, fx.projectID)
	pgExec(t, scope.db, `INSERT INTO mail_threads (id, mailbox_id, project_id, subject) VALUES ($1,$2,$3,'a request')`, fx.thread, fx.mailbox, fx.projectID)

	return NewAutomationRepository(scope.db), ctx, fx
}

type mailWaitFixture struct {
	projectID, automation, node, run, mailbox, thread uuid.UUID
}

// newThread adds a second request to the same mailbox, so a test can distinguish "another
// request" from "another project" without touching either.
func (fx mailWaitFixture) newThread(t *testing.T, repo *AutomationRepository) uuid.UUID {
	t.Helper()
	id := uuid.New()
	pgExec(t, repo.db, `INSERT INTO mail_threads (id, mailbox_id, project_id, subject) VALUES ($1,$2,$3,'another request')`, id, fx.mailbox, fx.projectID)
	return id
}

func (fx mailWaitFixture) wait(threadID uuid.UUID, resumeAt time.Time) *automationdom.PendingMailWait {
	return &automationdom.PendingMailWait{
		ID: uuid.New(), RunID: fx.run, NodeID: fx.node, AutomationID: fx.automation,
		ProjectID: fx.projectID, ThreadID: threadID, ResumeAt: resumeAt, CreatedAt: time.Now().UTC(),
		Context: automationdom.WalkContext{
			MailThreadID: &fx.thread,
			MailVars:     map[string]string{"mail.subject": "Printer is on fire", "mail.sender": "client@acme.test"},
		},
	}
}

func countMailWaits(t *testing.T, db *sqlx.DB, runID uuid.UUID) int {
	t.Helper()
	var n int
	if err := db.Get(&n, `SELECT count(*) FROM automation_pending_mail_waits WHERE run_id = $1`, runID.String()); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestMailWait_SurvivesTheRoundTrip is the walk-context guarantee: a resumed walk templates
// {{mail.subject}} from the letter that started it, which no later read of the thread can
// reconstruct, so the pause row has to carry it verbatim.
func TestMailWait_SurvivesTheRoundTrip(t *testing.T) {
	repo, ctx, fx := mailWaitFx(t)
	wait := fx.wait(fx.thread, time.Now().UTC().Add(time.Hour))
	if err := repo.CreatePendingMailWait(ctx, wait); err != nil {
		t.Fatal(err)
	}

	due, err := repo.ListDueMailWaits(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 0 {
		t.Fatalf("a pause due in an hour is already due: %+v", due)
	}

	byThread, err := repo.ListPendingMailWaitsByThread(ctx, fx.thread)
	if err != nil {
		t.Fatal(err)
	}
	if len(byThread) != 1 {
		t.Fatalf("waits by thread = %d, want 1", len(byThread))
	}
	got := byThread[0]
	if got.ID != wait.ID || got.RunID != fx.run || got.NodeID != fx.node || got.AutomationID != fx.automation {
		t.Fatalf("wait identity round-tripped wrong: %+v", got)
	}
	if got.ProjectID != fx.projectID {
		t.Fatalf("project round-tripped as %s, want %s", got.ProjectID, fx.projectID)
	}
	if !got.ResumeAt.Equal(wait.ResumeAt.Truncate(time.Microsecond)) {
		t.Fatalf("resume_at = %v, want %v", got.ResumeAt, wait.ResumeAt)
	}
	if got.Context.MailThreadID == nil || *got.Context.MailThreadID != fx.thread {
		t.Fatalf("context lost its thread: %+v", got.Context)
	}
	if got.Context.MailVars["mail.subject"] != "Printer is on fire" {
		t.Fatalf("context lost the letter's own fields: %+v", got.Context.MailVars)
	}
	if n, err := repo.CountPendingMailWaits(ctx, fx.run); err != nil || n != 1 {
		t.Fatalf("count = %d err %v, want 1", n, err)
	}
}

// TestMailWait_OnePausePerRunAndRequest is the migration's whole reason to exist as its own
// table: several automations may wait on one request, and one run may wait on several requests,
// but a run cannot hold two pauses on the same one — an arriving letter would resume it twice.
func TestMailWait_OnePausePerRunAndRequest(t *testing.T) {
	repo, ctx, fx := mailWaitFx(t)
	other := fx.newThread(t, repo)

	// Two requests, one run: both stand.
	first := fx.wait(fx.thread, time.Now().UTC().Add(time.Hour))
	if err := repo.CreatePendingMailWait(ctx, first); err != nil {
		t.Fatal(err)
	}
	if err := repo.CreatePendingMailWait(ctx, fx.wait(other, time.Now().UTC().Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	if n := countMailWaits(t, repo.db, fx.run); n != 2 {
		t.Fatalf("waits for two requests = %d, want 2", n)
	}

	// The same request again, from a second branch that reached the pause node a second time:
	// the newer pause replaces the older one rather than being refused or doubled. Refusing it
	// would leave the branch that just paused waiting on a row it never wrote.
	replacement := fx.wait(fx.thread, time.Now().UTC().Add(2*time.Hour))
	if err := repo.CreatePendingMailWait(ctx, replacement); err != nil {
		t.Fatalf("a repeat pause on the same request must not error: %v", err)
	}
	if n := countMailWaits(t, repo.db, fx.run); n != 2 {
		t.Fatalf("waits after a repeat = %d, want the pause replaced rather than doubled", n)
	}
	waits, err := repo.ListPendingMailWaitsByThread(ctx, fx.thread)
	if err != nil {
		t.Fatal(err)
	}
	if len(waits) != 1 {
		t.Fatalf("pauses on the answered request = %d, want 1", len(waits))
	}
	survivor := waits[0]
	if survivor.ID != first.ID {
		t.Fatalf("the surviving pause is %s, want the row that was already there (%s) refreshed in place", survivor.ID, first.ID)
	}
	if !survivor.ResumeAt.Equal(replacement.ResumeAt.Truncate(time.Microsecond)) {
		t.Fatalf("deadline = %v, want the newest pause's %v", survivor.ResumeAt, replacement.ResumeAt)
	}
	if survivor.Context.MailVars["mail.subject"] != "Printer is on fire" {
		t.Fatalf("the refresh dropped the walk context: %+v", survivor.Context)
	}
}

// TestMailWait_OnlyTheFirstClaimWins is the race between a reply and a deadline: both read the
// same row from different processes, and exactly one of them may continue the walk.
func TestMailWait_OnlyTheFirstClaimWins(t *testing.T) {
	repo, ctx, fx := mailWaitFx(t)
	wait := fx.wait(fx.thread, time.Now().UTC().Add(time.Hour))
	if err := repo.CreatePendingMailWait(ctx, wait); err != nil {
		t.Fatal(err)
	}

	won, err := repo.DeletePendingMailWait(ctx, wait.ID)
	if err != nil || !won {
		t.Fatalf("first claim = won:%v err:%v, want it won", won, err)
	}
	lost, err := repo.DeletePendingMailWait(ctx, wait.ID)
	if err != nil {
		t.Fatal(err)
	}
	if lost {
		t.Fatal("a claimed pause must not be claimable again — both endings would resume one walk")
	}
	if n, err := repo.CountPendingMailWaits(ctx, fx.run); err != nil || n != 0 {
		t.Fatalf("count after the claim = %d err %v, want 0", n, err)
	}
}

// TestMailWait_PastItsDeadlineIsListed is what WaitScheduler scans: a pause whose deadline
// passed must be handed to the timeout handle, and one still in the future must not.
func TestMailWait_PastItsDeadlineIsListed(t *testing.T) {
	repo, ctx, fx := mailWaitFx(t)
	other := fx.newThread(t, repo)
	if err := repo.CreatePendingMailWait(ctx, fx.wait(other, time.Now().UTC().Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	stale := fx.wait(fx.thread, time.Now().UTC().Add(-time.Minute))
	if err := repo.CreatePendingMailWait(ctx, stale); err != nil {
		t.Fatal(err)
	}

	due, err := repo.ListDueMailWaits(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || due[0].ID != stale.ID {
		t.Fatalf("due waits = %+v, want exactly the one past its deadline", due)
	}

	// Deleting the request releases the pause through the foreign key: there is nothing left to
	// answer, and a row outliving its thread would resume a graph onto an id no read resolves.
	// The other request's pause is untouched, which is what the cascade is scoped to.
	pgExec(t, repo.db, `DELETE FROM mail_threads WHERE id = $1`, fx.thread)
	if n := countMailWaits(t, repo.db, fx.run); n != 1 {
		t.Fatalf("waits after the request was deleted = %d, want only the other request's", n)
	}
}
