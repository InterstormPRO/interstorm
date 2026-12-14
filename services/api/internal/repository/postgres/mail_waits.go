package postgres

// The mail_wait_reply pause ledger: one row per graph walk that stopped to wait for a
// customer's answer. See migrations/000131_mail_waits.sql for why this is its own table
// rather than another kind of row in automation_pending_agent_waits.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
)

// pendingMailWaitRecord is one automation_pending_mail_waits row, in column order.
type pendingMailWaitRecord struct {
	ID           string    `db:"id"`
	RunID        string    `db:"run_id"`
	NodeID       string    `db:"node_id"`
	AutomationID string    `db:"automation_id"`
	ProjectID    string    `db:"project_id"`
	ThreadID     string    `db:"thread_id"`
	Context      []byte    `db:"context"`
	ResumeAt     time.Time `db:"resume_at"`
	CreatedAt    time.Time `db:"created_at"`
}

const pendingMailWaitColumns = `id, run_id, node_id, automation_id, project_id, thread_id, context, resume_at, created_at`

func (rec *pendingMailWaitRecord) toDomain() (*automationdom.PendingMailWait, error) {
	id, err := uuid.Parse(rec.ID)
	if err != nil {
		return nil, err
	}
	runID, err := uuid.Parse(rec.RunID)
	if err != nil {
		return nil, err
	}
	nodeID, err := uuid.Parse(rec.NodeID)
	if err != nil {
		return nil, err
	}
	automationID, err := uuid.Parse(rec.AutomationID)
	if err != nil {
		return nil, err
	}
	projectID, err := uuid.Parse(rec.ProjectID)
	if err != nil {
		return nil, err
	}
	threadID, err := uuid.Parse(rec.ThreadID)
	if err != nil {
		return nil, err
	}
	walkCtx, err := decodeWalkContext(rec.Context)
	if err != nil {
		return nil, err
	}
	return &automationdom.PendingMailWait{
		ID:           id,
		RunID:        runID,
		NodeID:       nodeID,
		AutomationID: automationID,
		ProjectID:    projectID,
		ThreadID:     threadID,
		Context:      walkCtx,
		ResumeAt:     rec.ResumeAt,
		CreatedAt:    rec.CreatedAt,
	}, nil
}

// CreatePendingMailWait implements automationdom.Repository.CreatePendingMailWait.
//
// The (run_id, thread_id) conflict is a walk that paused twice on one request, which two
// branches of the same graph can genuinely do. Replacing the older pause is the only
// answer that keeps a run finishable: refusing the row would leave the branch that just
// paused waiting on a row it never wrote, and keeping both would let one arriving letter
// resume the same run twice. The newest pause is the one that describes where the walk
// actually is. The row keeps its id: a pause is identified by the (run, request) pair it holds,
// not by the visit that wrote it, so a walk resuming from a copy taken moments earlier still
// means the same walk.
func (r *AutomationRepository) CreatePendingMailWait(ctx context.Context, w *automationdom.PendingMailWait) error {
	ctxJSON, err := json.Marshal(w.Context)
	if err != nil {
		return fmt.Errorf("encode walk context: %w", err)
	}
	_, err = r.db.ExecContext(ctx, `
		INSERT INTO automation_pending_mail_waits (id, run_id, node_id, automation_id, project_id, thread_id, context, resume_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (run_id, thread_id) DO UPDATE SET
		    node_id = EXCLUDED.node_id,
		    automation_id = EXCLUDED.automation_id,
		    project_id = EXCLUDED.project_id,
		    context = EXCLUDED.context,
		    resume_at = EXCLUDED.resume_at,
		    created_at = EXCLUDED.created_at`,
		w.ID.String(), w.RunID.String(), w.NodeID.String(), w.AutomationID.String(),
		w.ProjectID.String(), w.ThreadID.String(), ctxJSON, w.ResumeAt, w.CreatedAt,
	)
	return err
}

// scanPendingMailWaits turns a query's rows into domain waits; every reader below differs
// only in its WHERE clause.
func (r *AutomationRepository) scanPendingMailWaits(ctx context.Context, query string, args ...any) ([]*automationdom.PendingMailWait, error) {
	var recs []pendingMailWaitRecord
	if err := r.db.SelectContext(ctx, &recs, query, args...); err != nil {
		return nil, err
	}
	out := make([]*automationdom.PendingMailWait, 0, len(recs))
	for i := range recs {
		w, err := recs[i].toDomain()
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, nil
}

// ListDueMailWaits implements automationdom.Repository.ListDueMailWaits. Read-only for the
// same reason ListDueDelays is: a resume that fails has to be tried again on the next tick.
// A mail pause is taken rather than merely deleted, so what actually guards a failed resume
// is DeletePendingMailWait's claim winning on the retry instead of the row still being there.
func (r *AutomationRepository) ListDueMailWaits(ctx context.Context) ([]*automationdom.PendingMailWait, error) {
	return r.scanPendingMailWaits(ctx, `
		SELECT `+pendingMailWaitColumns+`
		FROM automation_pending_mail_waits WHERE resume_at <= NOW()`)
}

// ListPendingMailWaitsByThread implements
// automationdom.Repository.ListPendingMailWaitsByThread.
func (r *AutomationRepository) ListPendingMailWaitsByThread(ctx context.Context, threadID uuid.UUID) ([]*automationdom.PendingMailWait, error) {
	return r.scanPendingMailWaits(ctx, `
		SELECT `+pendingMailWaitColumns+`
		FROM automation_pending_mail_waits WHERE thread_id = $1`, threadID.String())
}

// DeletePendingMailWait implements automationdom.Repository.DeletePendingMailWait. The row
// is deleted and claimed in one statement — DELETE..RETURNING finds no row for the loser of
// the race, which is exactly the answer the caller needs. Doing this as a select-then-delete
// would be a check-then-act on the one pair of processes (the arriving letter's consumer and
// the wait scheduler) that genuinely run concurrently against this table.
func (r *AutomationRepository) DeletePendingMailWait(ctx context.Context, id uuid.UUID) (bool, error) {
	var deleted string
	err := r.db.GetContext(ctx, &deleted,
		`DELETE FROM automation_pending_mail_waits WHERE id = $1 RETURNING id`, id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// CountPendingMailWaits implements automationdom.Repository.CountPendingMailWaits — the
// third outstanding-pause table finalizeRunIfDone has to consult.
func (r *AutomationRepository) CountPendingMailWaits(ctx context.Context, runID uuid.UUID) (int, error) {
	var count int
	if err := r.db.GetContext(ctx, &count, `SELECT COUNT(*) FROM automation_pending_mail_waits WHERE run_id = $1`, runID.String()); err != nil {
		return 0, err
	}
	return count, nil
}
