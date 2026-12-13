package postgres

// Task 4.6 storage: what the two periodic jobs need from kb-db. Everything
// here runs on the kb_app pool with the repository above, but lives in its own
// file because none of it is reached from a request — it is the ingestion and
// reconcile side of the knowledge base.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	knowledgedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/knowledge"
)

// reconcileRunRetention bounds kb_reconcile_runs: one row per pass every ten
// minutes would otherwise grow forever. A month is far more than any
// investigation needs.
const reconcileRunRetention = 30 * 24 * time.Hour

// reconcileRunStaleAfter is when a run still marked "running" is assumed to
// belong to a process that died mid-pass. Ten minutes is beyond any healthy
// pass (three queries and a handful of deletes).
const reconcileRunStaleAfter = 10 * time.Minute

// SetSyncSettings stores a base's project mirror switch.
func (r *KnowledgeRepository) SetSyncSettings(ctx context.Context, id uuid.UUID, in knowledgedom.SyncSettingsInput) (*knowledgedom.KnowledgeBase, error) {
	var rec knowledgeBaseRecord
	err := r.db.GetContext(ctx, &rec, `
		WITH kb AS (
			UPDATE knowledge_bases SET
				project_id        = $2,
				sync_project_docs = $3,
				updated_at        = now()
			WHERE id = $1
			RETURNING *
		)
		SELECT `+knowledgeBaseColumns+` FROM kb`, id, in.ProjectID, in.SyncProjectDocs)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, knowledgedom.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("knowledge repo: set sync settings: %w", err)
	}
	return rec.toEntity(), nil
}

// ListSyncBases returns the bases that mirror a project's documents.
func (r *KnowledgeRepository) ListSyncBases(ctx context.Context) ([]*knowledgedom.KnowledgeBase, error) {
	var records []knowledgeBaseRecord
	if err := r.db.SelectContext(ctx, &records, `
		SELECT `+knowledgeBaseColumns+` FROM knowledge_bases kb
		WHERE kb.sync_project_docs AND kb.project_id IS NOT NULL
		ORDER BY kb.created_at`); err != nil {
		return nil, fmt.Errorf("knowledge repo: list sync bases: %w", err)
	}
	bases := make([]*knowledgedom.KnowledgeBase, len(records))
	for i := range records {
		bases[i] = records[i].toEntity()
	}
	return bases, nil
}

// FindDocumentBySource returns the row a (base, source type, ref) already has.
func (r *KnowledgeRepository) FindDocumentBySource(ctx context.Context, kbID uuid.UUID, sourceType knowledgedom.SourceType, sourceRef string) (*knowledgedom.Document, error) {
	var rec knowledgeDocumentRecord
	err := r.db.GetContext(ctx, &rec, `
		SELECT `+knowledgeDocumentColumns+` FROM kb_documents
		WHERE kb_id = $1 AND source_type = $2 AND source_ref = $3`, kbID, sourceType, sourceRef)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, knowledgedom.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("knowledge repo: find document by source: %w", err)
	}
	return rec.toEntity(), nil
}

// UpsertSourceDocument inserts a source's row, or updates the row already
// there and re-queues it when the text changed. The partial unique index on
// (kb_id, source_type, source_ref) is the conflict target, so a race between
// two passes ends in one row and one queue entry rather than a copy.
//
// A row whose sha256 is unchanged is left completely alone — not even its
// status is touched — and the statement returns nothing, which the caller
// reads as "unchanged". The one exception is a failed row: the same text is
// re-queued so the next mirror pass retries what a provider outage broke.
func (r *KnowledgeRepository) UpsertSourceDocument(ctx context.Context, in knowledgedom.CreateDocumentInput) (*knowledgedom.Document, bool, error) {
	if in.SourceRef == nil || *in.SourceRef == "" {
		return nil, false, errors.New("knowledge repo: a source document needs a source ref")
	}
	var rec knowledgeDocumentRecord
	err := r.db.GetContext(ctx, &rec, `
		INSERT INTO kb_documents
			(id, kb_id, source_name, source_type, source_ref, source_url, storage_key, mime, bytes, sha256, added_by, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, 'pending')
		ON CONFLICT (kb_id, source_type, source_ref) WHERE source_ref IS NOT NULL
		DO UPDATE SET
			source_name = EXCLUDED.source_name,
			source_url  = EXCLUDED.source_url,
			storage_key = EXCLUDED.storage_key,
			mime        = EXCLUDED.mime,
			bytes       = EXCLUDED.bytes,
			sha256      = EXCLUDED.sha256,
			status      = 'pending',
			error       = '',
			updated_at  = now()
		WHERE kb_documents.sha256 IS DISTINCT FROM EXCLUDED.sha256
		   OR kb_documents.status = 'failed'
		RETURNING `+knowledgeDocumentColumns,
		in.ID, in.KBID, in.SourceName, in.SourceType, in.SourceRef, in.SourceURL,
		in.StorageKey, in.MIME, in.Bytes, in.SHA256, in.AddedBy)
	if errors.Is(err, sql.ErrNoRows) {
		// The conflict target matched a row with the same text: nothing to do.
		return nil, false, nil
	}
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			// The base went away between the caller's read and this write.
			return nil, false, knowledgedom.ErrNotFound
		}
		return nil, false, fmt.Errorf("knowledge repo: upsert source document: %w", err)
	}
	return rec.toEntity(), true, nil
}

// DeleteDocumentBySource removes the row of a source that no longer exists
// upstream.
func (r *KnowledgeRepository) DeleteDocumentBySource(ctx context.Context, kbID uuid.UUID, sourceType knowledgedom.SourceType, sourceRef string) error {
	res, err := r.db.ExecContext(ctx, `
		DELETE FROM kb_documents
		WHERE kb_id = $1 AND source_type = $2 AND source_ref = $3`, kbID, sourceType, sourceRef)
	if err != nil {
		return fmt.Errorf("knowledge repo: delete document by source: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("knowledge repo: delete document by source: %w", err)
	}
	if n == 0 {
		return knowledgedom.ErrNotFound
	}
	return nil
}

// ListDocumentsByType returns every document of one non-upload source type.
func (r *KnowledgeRepository) ListDocumentsByType(ctx context.Context, sourceType knowledgedom.SourceType) ([]*knowledgedom.Document, error) {
	var records []knowledgeDocumentRecord
	if err := r.db.SelectContext(ctx, &records, `
		SELECT `+knowledgeDocumentColumns+` FROM kb_documents
		WHERE source_type = $1
		ORDER BY kb_id, source_name`, sourceType); err != nil {
		return nil, fmt.Errorf("knowledge repo: list documents by type: %w", err)
	}
	docs := make([]*knowledgedom.Document, len(records))
	for i := range records {
		docs[i] = records[i].toEntity()
	}
	return docs, nil
}

// DueWebDocuments returns the web sources whose refresh moment has passed.
func (r *KnowledgeRepository) DueWebDocuments(ctx context.Context, now time.Time, limit int) ([]*knowledgedom.Document, error) {
	if limit <= 0 {
		limit = 25
	}
	var records []knowledgeDocumentRecord
	if err := r.db.SelectContext(ctx, &records, `
		SELECT `+knowledgeDocumentColumns+` FROM kb_documents
		WHERE source_type = 'web' AND next_refresh_at IS NOT NULL AND next_refresh_at <= $1
		ORDER BY next_refresh_at
		LIMIT $2`, now, limit); err != nil {
		return nil, fmt.Errorf("knowledge repo: due web documents: %w", err)
	}
	docs := make([]*knowledgedom.Document, len(records))
	for i := range records {
		docs[i] = records[i].toEntity()
	}
	return docs, nil
}

// MarkWebRefreshed records a refresh attempt. updated_at is deliberately left
// alone: it is the ingest lifecycle's clock (ClaimPendingDocument's stale
// branch compares against it), and a refresh is not a lifecycle step.
func (r *KnowledgeRepository) MarkWebRefreshed(ctx context.Context, id uuid.UUID, nextRefreshAt time.Time) error {
	res, err := r.db.ExecContext(ctx, `
		UPDATE kb_documents SET last_refreshed_at = now(), next_refresh_at = $2
		WHERE id = $1`, id, nextRefreshAt)
	if err != nil {
		return fmt.Errorf("knowledge repo: mark web refreshed: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("knowledge repo: mark web refreshed: %w", err)
	}
	if n == 0 {
		return knowledgedom.ErrNotFound
	}
	return nil
}

// ListBindingAgentIDs returns the distinct agents that hold a binding. This is
// the kb-db half of the reconcile: the main database says which of them still
// exist.
func (r *KnowledgeRepository) ListBindingAgentIDs(ctx context.Context) ([]uuid.UUID, error) {
	ids := []uuid.UUID{}
	if err := r.db.SelectContext(ctx, &ids, `
		SELECT DISTINCT agent_id FROM agent_kb_bindings ORDER BY agent_id`); err != nil {
		return nil, fmt.Errorf("knowledge repo: list binding agents: %w", err)
	}
	return ids, nil
}

// DeleteBindingsOfAgents drops every binding of the given agents.
func (r *KnowledgeRepository) DeleteBindingsOfAgents(ctx context.Context, agentIDs []uuid.UUID) (int, error) {
	if len(agentIDs) == 0 {
		return 0, nil
	}
	ids := make([]string, len(agentIDs))
	for i, id := range agentIDs {
		ids[i] = id.String()
	}
	res, err := r.db.ExecContext(ctx, `
		DELETE FROM agent_kb_bindings WHERE agent_id = ANY($1::uuid[])`, ids)
	if err != nil {
		return 0, fmt.Errorf("knowledge repo: delete orphan bindings: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("knowledge repo: delete orphan bindings: %w", err)
	}
	return int(n), nil
}

// reconcileRunColumns matches knowledgeReconcileRunRecord.
const reconcileRunColumns = `
	id, started_at, finished_at, status, orphan_bindings, orphan_documents,
	stale_base_links, detail, error`

type knowledgeReconcileRunRecord struct {
	ID              uuid.UUID                    `db:"id"`
	StartedAt       time.Time                    `db:"started_at"`
	FinishedAt      *time.Time                   `db:"finished_at"`
	Status          knowledgedom.ReconcileStatus `db:"status"`
	OrphanBindings  int                          `db:"orphan_bindings"`
	OrphanDocuments int                          `db:"orphan_documents"`
	StaleBaseLinks  int                          `db:"stale_base_links"`
	Detail          []byte                       `db:"detail"`
	Error           string                       `db:"error"`
}

func (r *knowledgeReconcileRunRecord) toEntity() (*knowledgedom.ReconcileRun, error) {
	run := &knowledgedom.ReconcileRun{
		ID:              r.ID,
		StartedAt:       r.StartedAt,
		FinishedAt:      r.FinishedAt,
		Status:          r.Status,
		OrphanBindings:  r.OrphanBindings,
		OrphanDocuments: r.OrphanDocuments,
		StaleBaseLinks:  r.StaleBaseLinks,
		Error:           r.Error,
	}
	if len(r.Detail) > 0 {
		if err := json.Unmarshal(r.Detail, &run.Detail); err != nil {
			return nil, fmt.Errorf("knowledge repo: decode reconcile detail: %w", err)
		}
	}
	return run, nil
}

// StartReconcileRun opens a report row. In the same call it settles a run left
// "running" by a process that died, and prunes reports past the retention
// window, so the table stays bounded without a separate janitor.
func (r *KnowledgeRepository) StartReconcileRun(ctx context.Context) (*knowledgedom.ReconcileRun, error) {
	if _, err := r.db.ExecContext(ctx, `
		UPDATE kb_reconcile_runs SET status = 'failed', finished_at = now(),
			error = CASE WHEN error = '' THEN 'the process running this pass stopped' ELSE error END
		WHERE status = 'running' AND started_at < now() - $1::double precision * interval '1 millisecond'`,
		float64(reconcileRunStaleAfter.Milliseconds())); err != nil {
		return nil, fmt.Errorf("knowledge repo: settle stale reconcile runs: %w", err)
	}
	if _, err := r.db.ExecContext(ctx, `
		DELETE FROM kb_reconcile_runs WHERE started_at < now() - $1::double precision * interval '1 millisecond'`,
		float64(reconcileRunRetention.Milliseconds())); err != nil {
		return nil, fmt.Errorf("knowledge repo: prune reconcile runs: %w", err)
	}
	var rec knowledgeReconcileRunRecord
	if err := r.db.GetContext(ctx, &rec, `
		INSERT INTO kb_reconcile_runs DEFAULT VALUES
		RETURNING `+reconcileRunColumns); err != nil {
		return nil, fmt.Errorf("knowledge repo: start reconcile run: %w", err)
	}
	return rec.toEntity()
}

// FinishReconcileRun closes a run with its counts, ids and outcome.
func (r *KnowledgeRepository) FinishReconcileRun(ctx context.Context, run *knowledgedom.ReconcileRun) error {
	if run == nil {
		return errors.New("knowledge repo: finish reconcile run: nil run")
	}
	detail, err := json.Marshal(run.Detail)
	if err != nil {
		return fmt.Errorf("knowledge repo: encode reconcile detail: %w", err)
	}
	status := run.Status
	if status == "" || status == knowledgedom.ReconcileRunning {
		status = knowledgedom.ReconcileOK
		if run.Error != "" {
			status = knowledgedom.ReconcileFailed
		}
	}
	if _, err := r.db.ExecContext(ctx, `
		UPDATE kb_reconcile_runs SET
			finished_at = now(), status = $2, orphan_bindings = $3, orphan_documents = $4,
			stale_base_links = $5, detail = $6, error = $7
		WHERE id = $1`,
		run.ID, status, run.OrphanBindings, run.OrphanDocuments, run.StaleBaseLinks, detail, run.Error); err != nil {
		return fmt.Errorf("knowledge repo: finish reconcile run: %w", err)
	}
	run.Status = status
	return nil
}

// LatestReconcileRun returns the newest pass, or nil when none ran yet.
func (r *KnowledgeRepository) LatestReconcileRun(ctx context.Context) (*knowledgedom.ReconcileRun, error) {
	var rec knowledgeReconcileRunRecord
	err := r.db.GetContext(ctx, &rec, `
		SELECT `+reconcileRunColumns+` FROM kb_reconcile_runs
		ORDER BY started_at DESC LIMIT 1`)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("knowledge repo: latest reconcile run: %w", err)
	}
	return rec.toEntity()
}
