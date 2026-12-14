package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
)

// claimFx seeds one automation with two api_trigger nodes, because the whole
// point of the claim is that it is per node: two integrations on the same
// automation are two different business cases even when they reuse a key.
func claimFx(t *testing.T) (repo *AutomationRepository, ctx context.Context, autoID, nodeA, nodeB uuid.UUID) {
	t.Helper()
	f := newScopeFx(t)
	ctx = context.Background()
	autoID, nodeA, nodeB = uuid.New(), uuid.New(), uuid.New()
	pgExec(t, f.db, `INSERT INTO automations (id, project_id, name, status) VALUES ($1,$2,'claim','active')`, autoID, f.p)
	for _, n := range []uuid.UUID{nodeA, nodeB} {
		pgExec(t, f.db, `INSERT INTO automation_nodes (id, automation_id, kind, type, config) VALUES ($1,$2,'trigger','api_trigger','{}'::jsonb)`, n, autoID)
	}
	return NewAutomationRepository(f.db), ctx, autoID, nodeA, nodeB
}

func claimRun(autoID, node uuid.UUID, key string, expiresAt time.Time) *automationdom.Run {
	run := &automationdom.Run{
		ID: uuid.New(), AutomationID: autoID, TriggerNodeID: node,
		Status: automationdom.RunStatusRunning, StartedAt: time.Now().UTC(),
	}
	if key != "" {
		run.ExternalKey = &key
		run.ExternalKeyExpiresAt = &expiresAt
	}
	return run
}

func runCount(t *testing.T, db *sqlx.DB, autoID uuid.UUID) int {
	t.Helper()
	var n int
	if err := db.Get(&n, `SELECT count(*) FROM automation_runs WHERE automation_id = $1`, autoID.String()); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestClaimRun_KeylessClaimsAreOrdinaryInserts keeps every non-external trigger
// (cron, predecessor_done, the worker's own walk) on the path it had before.
func TestClaimRun_KeylessClaimsAreOrdinaryInserts(t *testing.T) {
	repo, ctx, autoID, nodeA, _ := claimFx(t)

	first, won, err := repo.ClaimRun(ctx, claimRun(autoID, nodeA, "", time.Time{}))
	if err != nil || !won {
		t.Fatalf("keyless claim = won:%v err:%v", won, err)
	}
	second, won, err := repo.ClaimRun(ctx, claimRun(autoID, nodeA, "", time.Time{}))
	if err != nil || !won {
		t.Fatalf("second keyless claim = won:%v err:%v", won, err)
	}
	if first.ID == second.ID {
		t.Fatal("two keyless claims must not share a run")
	}
	if got := runCount(t, repo.db, autoID); got != 2 {
		t.Fatalf("run rows = %d, want 2", got)
	}
	if second.ExternalKey != nil {
		t.Fatalf("external key = %v, want none", *second.ExternalKey)
	}
}

// TestClaimRun_RepeatKeyInsideTheWindowReturnsTheFirstRun is the feature's whole
// purpose: a redelivery answers with the run already under way instead of
// starting a second one.
func TestClaimRun_RepeatKeyInsideTheWindowReturnsTheFirstRun(t *testing.T) {
	repo, ctx, autoID, nodeA, nodeB := claimFx(t)
	until := time.Now().UTC().Add(time.Hour)

	first, won, err := repo.ClaimRun(ctx, claimRun(autoID, nodeA, "order-4711", until))
	if err != nil || !won {
		t.Fatalf("fresh claim = won:%v err:%v", won, err)
	}

	again := claimRun(autoID, nodeA, "order-4711", until)
	got, won, err := repo.ClaimRun(ctx, again)
	if err != nil {
		t.Fatal(err)
	}
	if won {
		t.Fatal("a live claim must not be granted twice")
	}
	if got.ID != first.ID {
		t.Fatalf("repeat returned run %s, want the original %s", got.ID, first.ID)
	}
	if got.ExternalKey == nil || *got.ExternalKey != "order-4711" {
		t.Fatalf("claimed run lost its key: %+v", got)
	}
	if n := runCount(t, repo.db, autoID); n != 1 {
		t.Fatalf("run rows = %d, want 1 — the loser must not persist its own id", n)
	}

	// The key belongs to the node, not to the automation.
	other, won, err := repo.ClaimRun(ctx, claimRun(autoID, nodeB, "order-4711", until))
	if err != nil || !won {
		t.Fatalf("same key on another node = won:%v err:%v", won, err)
	}
	if other.ID == first.ID {
		t.Fatal("a second trigger node must not borrow the first node's run")
	}
}

// TestClaimRun_ExpiredWindowClaimsTheKeyAgain is the difference between a
// redelivery guard and a permanent lock: next week the same case may run again.
func TestClaimRun_ExpiredWindowClaimsTheKeyAgain(t *testing.T) {
	repo, ctx, autoID, nodeA, _ := claimFx(t)
	stale := uuid.New()
	repo.db.MustExec(`INSERT INTO automation_runs (id, automation_id, trigger_node_id, status, started_at, external_key, external_key_expires_at)
		VALUES ($1,$2,$3,'completed',NOW() - INTERVAL '2 days','order-4711',NOW() - INTERVAL '1 day')`,
		stale.String(), autoID.String(), nodeA.String())

	fresh, won, err := repo.ClaimRun(ctx, claimRun(autoID, nodeA, "order-4711", time.Now().UTC().Add(time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	if !won {
		t.Fatal("an expired claim has to free the key")
	}
	if fresh.ExternalKey == nil || *fresh.ExternalKey != "order-4711" {
		t.Fatalf("the new claim carries no key: %+v", fresh)
	}
	// The finished run stays in the history exactly as it was: releasing its key
	// must not rewrite its outcome.
	var status string
	if err := repo.db.Get(&status, `SELECT status FROM automation_runs WHERE id = $1`, stale.String()); err != nil {
		t.Fatal(err)
	}
	if status != string(automationdom.RunStatusCompleted) {
		t.Fatalf("the released run is now %q, want it untouched", status)
	}
	if n := runCount(t, repo.db, autoID); n != 2 {
		t.Fatalf("run rows = %d, want the stale run kept plus the new one", n)
	}

	// The released row stays in history under its own id but no longer claims the
	// key: the unique index cannot hold two live rows for one key, and retaining
	// the key on a finished row would block the next claim.
	var released int
	if err := repo.db.Get(&released, `SELECT count(*) FROM automation_runs WHERE external_key = 'order-4711'`); err != nil {
		t.Fatal(err)
	}
	if released != 1 {
		t.Fatalf("rows holding the key = %d, want only the fresh claim", released)
	}
}

// TestClaimRun_ReadsCarryTheExternalKey is what makes a duplicate visible in the
// run history instead of invisible as a second identical-looking row.
func TestClaimRun_ReadsCarryTheExternalKey(t *testing.T) {
	repo, ctx, autoID, nodeA, _ := claimFx(t)
	claimed, _, err := repo.ClaimRun(ctx, claimRun(autoID, nodeA, "case-7", time.Now().UTC().Add(time.Hour)))
	if err != nil {
		t.Fatal(err)
	}

	byID, err := repo.FindRunByID(ctx, claimed.ID)
	if err != nil {
		t.Fatal(err)
	}
	if byID.ExternalKey == nil || *byID.ExternalKey != "case-7" {
		t.Fatalf("FindRunByID external key = %v", byID.ExternalKey)
	}
	if byID.ExternalKeyExpiresAt == nil {
		t.Fatal("FindRunByID dropped the window's end")
	}

	runs, _, err := repo.ListRunsByAutomation(ctx, autoID, nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].ExternalKey == nil || *runs[0].ExternalKey != "case-7" {
		t.Fatalf("ListRunsByAutomation = %+v", runs)
	}
}
