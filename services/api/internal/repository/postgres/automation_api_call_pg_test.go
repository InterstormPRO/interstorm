package postgres

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
)

// The ledger's contract is a state machine over one row, and every branch of it
// is decided in SQL: the claim's ON CONFLICT predicate, the marks that move the
// status, the reset that refuses to undo a completed call. A fake cannot test
// any of that, so these run against a real database.

// apiCallNode inserts the minimum a ledger row hangs off: a project's automation
// and one action node. 000122 cascades the row from the node.
func apiCallNode(t *testing.T, db *sqlx.DB, project uuid.UUID) (node, automation uuid.UUID) {
	t.Helper()
	automation = uuid.New()
	pgExec(t, db, `INSERT INTO automations (id, project_id, name) VALUES ($1, $2, 'calls')`, automation, project)
	node = uuid.New()
	pgExec(t, db, `INSERT INTO automation_nodes (id, automation_id, kind, type)
		VALUES ($1, $2, 'action', 'call_api')`, node, automation)
	return node, automation
}

// claim builds one ledger claim. Host/path carry no query, which is the worker's
// job; the repository stores what it is handed.
func claim(node, automation, project uuid.UUID, key string) automationdom.APICallClaim {
	return automationdom.APICallClaim{
		ID:           uuid.New(),
		ProjectID:    project,
		AutomationID: automation,
		NodeID:       node,
		Kind:         automationdom.APICallKindCallAPI,
		DedupKey:     key,
		RunID:        uuid.New(),
		Method:       "POST",
		Host:         "edo.example.ru",
		Path:         "/pay",
		ExpiresAt:    time.Now().Add(automationdom.APICallClaimWindow),
	}
}

// TestAPICallLedger_ClaimStates walks the row through every outcome the guard
// can produce: new, duplicate, released by a failure, held by an unknown.
func TestAPICallLedger_ClaimStates(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo := NewAutomationAPICallRepository(db)
	ctx := t.Context()
	project := fx.project()
	node, automation := apiCallNode(t, db, project)

	first, err := repo.Claim(ctx, claim(node, automation, project, "ЗАК-1005"))
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if first.Outcome != automationdom.ClaimGranted || first.Attempts != 1 {
		t.Fatalf("first claim = %+v, want granted on attempt 1", first)
	}

	// A replay of the same trigger message arrives seconds later.
	again, err := repo.Claim(ctx, claim(node, automation, project, "ЗАК-1005"))
	if err != nil {
		t.Fatalf("second claim: %v", err)
	}
	if again.Outcome != automationdom.ClaimDuplicate || again.CallID != first.CallID {
		t.Fatalf("second claim = %+v, want a duplicate of the same row", again)
	}
	if again.DedupKey != "ЗАК-1005" {
		t.Fatalf("the refused claim must echo the key it collided with, got %q", again.DedupKey)
	}
	suppressed, err := repo.GetCall(ctx, project, first.CallID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if suppressed.Duplicates != 1 {
		t.Fatalf("duplicate_count = %d, want the suppressed run counted on the winning row", suppressed.Duplicates)
	}

	// A definitive failure releases the key immediately.
	if err := repo.MarkFailed(ctx, first.CallID, *suppressed.RunID, "status 422", `{"error":"nope"}`, nil); err != nil {
		t.Fatalf("mark failed: %v", err)
	}
	retry, err := repo.Claim(ctx, claim(node, automation, project, "ЗАК-1005"))
	if err != nil {
		t.Fatalf("claim after failure: %v", err)
	}
	if retry.Outcome != automationdom.ClaimGranted || retry.Attempts != 2 || retry.CallID != first.CallID {
		t.Fatalf("retry = %+v, want the same row retaken as attempt 2", retry)
	}

	// A success suppresses the key for the whole window.
	if err := repo.MarkSent(ctx, first.CallID, *suppressed.RunID, 201, "", nil); err != nil {
		t.Fatalf("mark sent: %v", err)
	}
	done, err := repo.Claim(ctx, claim(node, automation, project, "ЗАК-1005"))
	if err != nil {
		t.Fatalf("claim after success: %v", err)
	}
	if done.Outcome != automationdom.ClaimDuplicate {
		t.Fatalf("claim after success = %+v, want the payment kept single", done)
	}

	// An unknown outcome holds it, and the hold is the longer one.
	if err := repo.MarkUnknown(ctx, first.CallID, *suppressed.RunID, "status 500", "", nil); err != nil {
		t.Fatalf("mark unknown: %v", err)
	}
	held, err := repo.Claim(ctx, claim(node, automation, project, "ЗАК-1005"))
	if err != nil {
		t.Fatalf("claim after unknown: %v", err)
	}
	if held.Outcome != automationdom.ClaimBlocked || held.Status != automationdom.APICallUnknown {
		t.Fatalf("claim after unknown = %+v, want blocked", held)
	}

	// The same business key under a different node is a different call.
	otherNode, otherAutomation := apiCallNode(t, db, project)
	other, err := repo.Claim(ctx, claim(otherNode, otherAutomation, project, "ЗАК-1005"))
	if err != nil {
		t.Fatalf("claim on another node: %v", err)
	}
	if other.Outcome != automationdom.ClaimGranted {
		t.Fatalf("other node = %+v, want the key scoped to its node", other)
	}
}

// TestAPICallLedger_ExpiredClaimsAreRetakable covers the abandoned-run branch of
// the ON CONFLICT predicate: a worker that died holding a key must not wedge the
// workflow forever.
func TestAPICallLedger_ExpiredClaimsAreRetakable(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo := NewAutomationAPICallRepository(db)
	ctx := t.Context()
	project := fx.project()
	node, automation := apiCallNode(t, db, project)

	c := claim(node, automation, project, "case-window")
	granted, err := repo.Claim(ctx, c)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE automation_api_calls SET expires_at = NOW() - interval '1 second' WHERE id = $1`, granted.CallID); err != nil {
		t.Fatalf("age the window: %v", err)
	}
	// An expired 'unknown' is retakable too — that is what the hold bounds.
	if err := repo.MarkUnknown(ctx, granted.CallID, c.RunID, "timeout", "", nil); err != nil {
		t.Fatalf("mark unknown: %v", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE automation_api_calls SET expires_at = NOW() - interval '1 second' WHERE id = $1`, granted.CallID); err != nil {
		t.Fatalf("age the hold: %v", err)
	}
	next, err := repo.Claim(ctx, claim(node, automation, project, "case-window"))
	if err != nil {
		t.Fatalf("claim after expiry: %v", err)
	}
	if next.Outcome != automationdom.ClaimGranted {
		t.Fatalf("claim after expiry = %+v, want the row handed to the new run", next)
	}
	if next.Attempts != 2 {
		t.Fatalf("attempts = %d, want the counter kept across the takeover", next.Attempts)
	}
}

// TestAPICallLedger_BodyVisibility is the split permission in SQL form: the
// metadata read never carries an answer, the answer read expires on its own, and
// a row of another project does not exist.
func TestAPICallLedger_BodyVisibility(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo := NewAutomationAPICallRepository(db)
	ctx := t.Context()
	project := fx.project()
	other := fx.project()
	node, automation := apiCallNode(t, db, project)

	c := claim(node, automation, project, "case-body")
	res, err := repo.Claim(ctx, c)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	kept := time.Now().Add(time.Hour)
	if err := repo.MarkSent(ctx, res.CallID, c.RunID, 200, `{"person":"Иванов"}`, &kept); err != nil {
		t.Fatalf("mark sent: %v", err)
	}

	call, err := repo.GetCall(ctx, project, res.CallID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if call.ResponseBody != "" {
		t.Fatal("the metadata read must never select the body")
	}
	if !call.HasBody {
		t.Fatal("has_body must report the stored answer")
	}
	body, expiry, err := repo.GetCallBody(ctx, project, res.CallID)
	if err != nil {
		t.Fatalf("get body: %v", err)
	}
	if body != `{"person":"Иванов"}` || expiry == nil {
		t.Fatalf("body = %q expiry = %v", body, expiry)
	}

	// Past its own retention the answer is gone even though the row is not, and
	// the screen must say so rather than show an empty body.
	if _, err := db.ExecContext(ctx, `UPDATE automation_api_calls SET body_expires_at = NOW() - interval '1 second' WHERE id = $1`, res.CallID); err != nil {
		t.Fatalf("age the body: %v", err)
	}
	if call, err = repo.GetCall(ctx, project, res.CallID); err != nil {
		t.Fatalf("get after body expiry: %v", err)
	}
	if call.HasBody {
		t.Fatal("has_body must follow the body's own expiry")
	}
	if body, expiry, err = repo.GetCallBody(ctx, project, res.CallID); err != nil || body != "" || expiry != nil {
		t.Fatalf("expired body = %q/%v/%v, want nothing", body, expiry, err)
	}

	// Another project cannot tell whether the row exists at all.
	if _, err := repo.GetCall(ctx, other, res.CallID); !errors.Is(err, automationdom.ErrAPICallNotFound) {
		t.Fatalf("cross-project get err = %v", err)
	}
	if _, _, err := repo.GetCallBody(ctx, other, res.CallID); !errors.Is(err, automationdom.ErrAPICallNotFound) {
		t.Fatalf("cross-project body err = %v", err)
	}
	if _, err := repo.Reset(ctx, other, res.CallID, "probe"); !errors.Is(err, automationdom.ErrAPICallNotFound) {
		t.Fatalf("cross-project reset err = %v", err)
	}
}

// TestAPICallLedger_Reset covers the one operator action the journal offers:
// releasing a held row, and the refusal that keeps a completed call completed.
func TestAPICallLedger_Reset(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo := NewAutomationAPICallRepository(db)
	ctx := t.Context()
	project := fx.project()
	node, automation := apiCallNode(t, db, project)

	c := claim(node, automation, project, "case-reset")
	res, err := repo.Claim(ctx, c)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err := repo.MarkUnknown(ctx, res.CallID, c.RunID, "status 502", "", nil); err != nil {
		t.Fatalf("mark unknown: %v", err)
	}

	reset, err := repo.Reset(ctx, project, res.CallID, "reset by "+uuid.NewString()+" — callee confirmed nothing was accepted")
	if err != nil {
		t.Fatalf("reset: %v", err)
	}
	if reset.Status != automationdom.APICallFailed {
		t.Fatalf("status = %q, want a retryable row", reset.Status)
	}
	if !strings.Contains(reset.LastError, "callee confirmed") {
		t.Fatalf("last_error = %q, want the operator's note kept for the audit", reset.LastError)
	}
	if reset.ExpiresAt.After(time.Now().Add(time.Minute)) {
		t.Fatalf("expires_at = %v, want the window dropped so the next run may claim", reset.ExpiresAt)
	}
	again, err := repo.Claim(ctx, claim(node, automation, project, "case-reset"))
	if err != nil || again.Outcome != automationdom.ClaimGranted {
		t.Fatalf("claim after reset = %+v/%v, want it granted", again, err)
	}

	// A sent row is the one reset that would send the call twice.
	if err := repo.MarkSent(ctx, again.CallID, c.RunID, 200, "", nil); err != nil {
		t.Fatalf("mark sent: %v", err)
	}
	if _, err := repo.Reset(ctx, project, again.CallID, "undo"); !errors.Is(err, automationdom.ErrAPICallResetRefused) {
		t.Fatalf("reset of a sent row err = %v, want the refusal", err)
	}
	// The refusal is idempotent: reading the row again must not have loosened it.
	if survivor, err := repo.GetCall(ctx, project, again.CallID); err != nil || survivor.Status != automationdom.APICallSent {
		t.Fatalf("survivor = %+v/%v, want the sent row untouched", survivor, err)
	}
}

// TestAPICallLedger_ListAndPurge is the journal screen's two reads: the filtered
// page, and the sweep that bounds how long either of them can grow.
func TestAPICallLedger_ListAndPurge(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo := NewAutomationAPICallRepository(db)
	ctx := t.Context()
	project := fx.project()
	other := fx.project()
	node, automation := apiCallNode(t, db, project)
	otherNode, otherAutomation := apiCallNode(t, db, other)

	kept := time.Now().Add(time.Hour)
	one, err := repo.Claim(ctx, claim(node, automation, project, "list-1"))
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err := repo.MarkSent(ctx, one.CallID, uuid.New(), 200, "answer", &kept); err != nil {
		t.Fatalf("mark sent: %v", err)
	}
	two, err := repo.Claim(ctx, claim(node, automation, project, "list-2"))
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err := repo.MarkFailed(ctx, two.CallID, uuid.New(), "status 400", "refused", &kept); err != nil {
		t.Fatalf("mark failed: %v", err)
	}
	foreign, err := repo.Claim(ctx, claim(otherNode, otherAutomation, other, "list-3"))
	if err != nil {
		t.Fatalf("claim: %v", err)
	}

	calls, err := repo.ListCalls(ctx, automationdom.APICallFilter{ProjectID: project, AutomationID: automation})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(calls) != 2 {
		t.Fatalf("list returned %d rows, want only this project's", len(calls))
	}
	for _, call := range calls {
		if call.ResponseBody != "" {
			t.Fatal("a list read must never carry a body")
		}
	}
	// Newest first, so the screen shows what just happened.
	if calls[0].ID != two.CallID {
		t.Fatalf("first row = %v, want the most recent claim", calls[0].ID)
	}

	failed, err := repo.ListCalls(ctx, automationdom.APICallFilter{
		ProjectID: project, Status: automationdom.APICallFailed, Limit: 1,
	})
	if err != nil {
		t.Fatalf("filtered list: %v", err)
	}
	if len(failed) != 1 || failed[0].ID != two.CallID {
		t.Fatalf("filtered list = %+v, want the single failed row", failed)
	}

	// Retention: an aged row goes, and a body past its own shorter expiry is
	// cleared while its row survives.
	if _, err := db.ExecContext(ctx, `UPDATE automation_api_calls SET created_at = NOW() - interval '40 days' WHERE id = $1`, one.CallID); err != nil {
		t.Fatalf("age a row: %v", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE automation_api_calls SET body_expires_at = NOW() - interval '1 hour' WHERE id = $1`, two.CallID); err != nil {
		t.Fatalf("age a body: %v", err)
	}
	deleted, cleared, err := repo.Purge(ctx, time.Now())
	if err != nil {
		t.Fatalf("purge: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("deleted = %d, want the one row past its retention", deleted)
	}
	if cleared != 1 {
		t.Fatalf("cleared = %d, want the one body past its own expiry", cleared)
	}
	if _, err := repo.GetCall(ctx, project, one.CallID); !errors.Is(err, automationdom.ErrAPICallNotFound) {
		t.Fatalf("purged row err = %v", err)
	}
	if survivor, err := repo.GetCall(ctx, project, two.CallID); err != nil || survivor.HasBody {
		t.Fatalf("survivor = %+v/%v, want the row kept with its body gone", survivor, err)
	}
	// The other project's row is untouched: retention is age-based, not
	// tenant-based.
	if _, err := repo.GetCall(ctx, other, foreign.CallID); err != nil {
		t.Fatalf("foreign row: %v", err)
	}
}

// TestAPICallLedger_KeyIsUniquePerNode is the schema's one hard guarantee: the
// pair, not the key alone, is what identifies a call.
func TestAPICallLedger_KeyIsUniquePerNode(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo := NewAutomationAPICallRepository(db)
	ctx := t.Context()
	project := fx.project()
	node, automation := apiCallNode(t, db, project)

	seen := map[uuid.UUID]bool{}
	for _, key := range []string{"ЗАК-1", "зак-1", "зак-1 "} {
		res, err := repo.Claim(ctx, claim(node, automation, project, key))
		if err != nil {
			t.Fatalf("claim %q: %v", key, err)
		}
		if res.Outcome != automationdom.ClaimGranted {
			t.Fatalf("claim %q = %+v, want each distinct text its own row", key, res)
		}
		if seen[res.CallID] {
			t.Fatalf("claim %q reused row %v", key, res.CallID)
		}
		seen[res.CallID] = true
	}
	// A key that renders past the column's bound is refused by the worker before
	// it gets here; the index itself must stay usable for everything else.
	long := strings.Repeat("k", automationdom.MaxDedupKeyLength)
	if _, err := repo.Claim(ctx, claim(node, automation, project, long)); err != nil {
		t.Fatalf("claim of a maximum-length key: %v", err)
	}
}
