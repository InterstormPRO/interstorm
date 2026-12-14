package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"

	knowledgedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/knowledge"
)

// knowledgeBaseColumns is shared by every read and by Update's CTE so the
// filter, list and detail views can't drift apart. Document and chunk counts
// are correlated subqueries rather than joins: a base with many documents
// must still return exactly one row.
const knowledgeBaseColumns = `
	kb.id, kb.owner_project_id, kb.project_id, kb.name, kb.description, kb.chunk_size, kb.chunk_overlap,
	kb.sync_project_docs, kb.created_by, kb.created_at, kb.updated_at,
	(SELECT count(*) FROM kb_documents d WHERE d.kb_id = kb.id) AS document_count,
	(SELECT count(*) FROM kb_chunks c WHERE c.kb_id = kb.id) AS chunk_count`

// knowledgeDocumentColumns matches knowledgeDocumentRecord field for field.
const knowledgeDocumentColumns = `
	id, kb_id, source_name, source_type, source_ref, source_url, storage_key, mime, bytes, sha256,
	added_by, added_at, updated_at, status, error, chunk_count, processed_at,
	next_refresh_at, last_refreshed_at`

type knowledgeBaseRecord struct {
	ID uuid.UUID `db:"id"`
	// OwnerProjectID is the project that manages the base; nil is
	// workspace-wide. ProjectID is only the mirror source.
	OwnerProjectID *uuid.UUID `db:"owner_project_id"`
	ProjectID      *uuid.UUID `db:"project_id"`
	Name           string     `db:"name"`
	Description    string     `db:"description"`
	ChunkSize      int        `db:"chunk_size"`
	ChunkOverlap   int        `db:"chunk_overlap"`
	// SyncProjectDocs mirrors a project's documents (task 4.6).
	SyncProjectDocs bool       `db:"sync_project_docs"`
	CreatedBy       *uuid.UUID `db:"created_by"`
	CreatedAt       time.Time  `db:"created_at"`
	UpdatedAt       time.Time  `db:"updated_at"`
	DocumentCount   int        `db:"document_count"`
	ChunkCount      int        `db:"chunk_count"`
}

func (r *knowledgeBaseRecord) toEntity() *knowledgedom.KnowledgeBase {
	return &knowledgedom.KnowledgeBase{
		ID:              r.ID,
		OwnerProjectID:  r.OwnerProjectID,
		ProjectID:       r.ProjectID,
		Name:            r.Name,
		Description:     r.Description,
		ChunkSize:       r.ChunkSize,
		ChunkOverlap:    r.ChunkOverlap,
		SyncProjectDocs: r.SyncProjectDocs,
		DocumentCount:   r.DocumentCount,
		ChunkCount:      r.ChunkCount,
		CreatedBy:       r.CreatedBy,
		CreatedAt:       r.CreatedAt,
		UpdatedAt:       r.UpdatedAt,
	}
}

type knowledgeDocumentRecord struct {
	ID          uuid.UUID                   `db:"id"`
	KBID        uuid.UUID                   `db:"kb_id"`
	SourceName  string                      `db:"source_name"`
	SourceType  knowledgedom.SourceType     `db:"source_type"`
	SourceRef   *string                     `db:"source_ref"`
	SourceURL   string                      `db:"source_url"`
	StorageKey  string                      `db:"storage_key"`
	MIME        string                      `db:"mime"`
	Bytes       int64                       `db:"bytes"`
	SHA256      string                      `db:"sha256"`
	AddedBy     *uuid.UUID                  `db:"added_by"`
	AddedAt     time.Time                   `db:"added_at"`
	UpdatedAt   time.Time                   `db:"updated_at"`
	Status      knowledgedom.DocumentStatus `db:"status"`
	Error       string                      `db:"error"`
	ChunkCount  int                         `db:"chunk_count"`
	ProcessedAt *time.Time                  `db:"processed_at"`
	// NextRefreshAt/LastRefreshedAt belong to web sources (task 4.6).
	NextRefreshAt   *time.Time `db:"next_refresh_at"`
	LastRefreshedAt *time.Time `db:"last_refreshed_at"`
}

func (r *knowledgeDocumentRecord) toEntity() *knowledgedom.Document {
	return &knowledgedom.Document{
		ID:              r.ID,
		KBID:            r.KBID,
		SourceName:      r.SourceName,
		SourceType:      r.SourceType,
		SourceRef:       r.SourceRef,
		SourceURL:       r.SourceURL,
		StorageKey:      r.StorageKey,
		MIME:            r.MIME,
		Bytes:           r.Bytes,
		SHA256:          r.SHA256,
		AddedBy:         r.AddedBy,
		AddedAt:         r.AddedAt,
		UpdatedAt:       r.UpdatedAt,
		Status:          r.Status,
		Error:           r.Error,
		ChunkCount:      r.ChunkCount,
		ProcessedAt:     r.ProcessedAt,
		NextRefreshAt:   r.NextRefreshAt,
		LastRefreshedAt: r.LastRefreshedAt,
	}
}

// KnowledgeRepository is the sqlx implementation of knowledgedom.Repository.
// It must be constructed with the kb_app pool: it writes.
type KnowledgeRepository struct {
	db *sqlx.DB
}

// NewKnowledgeRepository returns a repository over kb-db's kb_app pool.
func NewKnowledgeRepository(db *sqlx.DB) *KnowledgeRepository {
	return &KnowledgeRepository{db: db}
}

// ListKnowledgeBases returns every base matching the filter, newest first.
// With neither ownership filter set it returns the workspace-wide bases only,
// so project-owned ones never leak into the platform list.
func (r *KnowledgeRepository) ListKnowledgeBases(ctx context.Context, filter knowledgedom.KnowledgeBaseFilter) ([]*knowledgedom.KnowledgeBase, error) {
	query := `SELECT ` + knowledgeBaseColumns + ` FROM knowledge_bases kb WHERE TRUE`
	args := []any{}

	if filter.OwnerProjectID != nil {
		args = append(args, *filter.OwnerProjectID)
		query += fmt.Sprintf(` AND (kb.owner_project_id IS NULL OR kb.owner_project_id = $%d)`, len(args))
	} else if filter.ProjectID == nil {
		query += ` AND kb.owner_project_id IS NULL`
	}
	if filter.ProjectID != nil {
		args = append(args, *filter.ProjectID)
		query += fmt.Sprintf(` AND kb.project_id = $%d`, len(args))
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		// POSITION instead of ILIKE: the caller's text is data, not a pattern,
		// so a name containing % or _ must not turn into a wildcard.
		args = append(args, q)
		query += fmt.Sprintf(` AND POSITION(lower($%d) IN lower(kb.name)) > 0`, len(args))
	}
	query += ` ORDER BY kb.created_at DESC, kb.name`

	var records []knowledgeBaseRecord
	if err := r.db.SelectContext(ctx, &records, query, args...); err != nil {
		return nil, fmt.Errorf("knowledge repo: list: %w", err)
	}
	bases := make([]*knowledgedom.KnowledgeBase, len(records))
	for i := range records {
		bases[i] = records[i].toEntity()
	}
	return bases, nil
}

// GetKnowledgeBase returns one base with its counts.
func (r *KnowledgeRepository) GetKnowledgeBase(ctx context.Context, id uuid.UUID) (*knowledgedom.KnowledgeBase, error) {
	var rec knowledgeBaseRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+knowledgeBaseColumns+` FROM knowledge_bases kb WHERE kb.id = $1`, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, knowledgedom.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("knowledge repo: get: %w", err)
	}
	return rec.toEntity(), nil
}

// CreateKnowledgeBase inserts a base. A duplicate name in the workspace comes
// back as knowledgedom.ErrNameTaken, not a raw constraint violation.
func (r *KnowledgeRepository) CreateKnowledgeBase(ctx context.Context, in knowledgedom.CreateKnowledgeBaseInput) (*knowledgedom.KnowledgeBase, error) {
	var rec knowledgeBaseRecord
	err := r.db.QueryRowxContext(ctx, `
		INSERT INTO knowledge_bases (owner_project_id, project_id, name, description, chunk_size, chunk_overlap, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, owner_project_id, project_id, name, description, chunk_size, chunk_overlap, created_by, created_at, updated_at`,
		in.OwnerProjectID, in.ProjectID, in.Name, in.Description, in.ChunkSize, in.ChunkOverlap, in.CreatedBy,
	).StructScan(&rec)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, knowledgedom.ErrNameTaken
		}
		return nil, fmt.Errorf("knowledge repo: create: %w", err)
	}
	// A fresh base has no documents or chunks by definition.
	return rec.toEntity(), nil
}

// UpdateKnowledgeBase applies a partial update and returns the stored row with
// fresh counts, in one round trip.
func (r *KnowledgeRepository) UpdateKnowledgeBase(ctx context.Context, id uuid.UUID, in knowledgedom.UpdateKnowledgeBaseInput) (*knowledgedom.KnowledgeBase, error) {
	var rec knowledgeBaseRecord
	err := r.db.GetContext(ctx, &rec, `
		WITH kb AS (
			UPDATE knowledge_bases SET
				name          = COALESCE($2, name),
				description   = COALESCE($3, description),
				chunk_size    = COALESCE($4, chunk_size),
				chunk_overlap = COALESCE($5, chunk_overlap),
				updated_at    = now()
			WHERE id = $1
			RETURNING *
		)
		SELECT `+knowledgeBaseColumns+` FROM kb`, id, in.Name, in.Description, in.ChunkSize, in.ChunkOverlap)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, knowledgedom.ErrNotFound
	}
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, knowledgedom.ErrNameTaken
		}
		return nil, fmt.Errorf("knowledge repo: update: %w", err)
	}
	return rec.toEntity(), nil
}

// DeleteKnowledgeBase removes a base; documents, chunks and bindings follow by
// ON DELETE CASCADE.
func (r *KnowledgeRepository) DeleteKnowledgeBase(ctx context.Context, id uuid.UUID) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM knowledge_bases WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("knowledge repo: delete: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("knowledge repo: delete: %w", err)
	}
	if n == 0 {
		return knowledgedom.ErrNotFound
	}
	return nil
}

// ListDocuments returns one base's documents, newest first.
func (r *KnowledgeRepository) ListDocuments(ctx context.Context, kbID uuid.UUID) ([]*knowledgedom.Document, error) {
	var records []knowledgeDocumentRecord
	if err := r.db.SelectContext(ctx, &records, `
		SELECT `+knowledgeDocumentColumns+` FROM kb_documents
		WHERE kb_id = $1 ORDER BY added_at DESC`, kbID); err != nil {
		return nil, fmt.Errorf("knowledge repo: list documents: %w", err)
	}
	docs := make([]*knowledgedom.Document, len(records))
	for i := range records {
		docs[i] = records[i].toEntity()
	}
	return docs, nil
}

// GetDocument returns one document, whatever its status.
func (r *KnowledgeRepository) GetDocument(ctx context.Context, id uuid.UUID) (*knowledgedom.Document, error) {
	var rec knowledgeDocumentRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+knowledgeDocumentColumns+` FROM kb_documents WHERE id = $1`, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, knowledgedom.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("knowledge repo: get document: %w", err)
	}
	return rec.toEntity(), nil
}

// FindDocumentBySHA looks an upload up by content hash. The partial unique
// index it mirrors only covers source_ref IS NULL rows, so the query says the
// same: a project doc or web page is deduped by its source, not its bytes.
func (r *KnowledgeRepository) FindDocumentBySHA(ctx context.Context, kbID uuid.UUID, sha256 string) (*knowledgedom.Document, error) {
	var rec knowledgeDocumentRecord
	err := r.db.GetContext(ctx, &rec, `
		SELECT `+knowledgeDocumentColumns+` FROM kb_documents
		WHERE kb_id = $1 AND sha256 = $2 AND source_ref IS NULL
		ORDER BY added_at LIMIT 1`, kbID, sha256)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, knowledgedom.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("knowledge repo: find document by sha256: %w", err)
	}
	return rec.toEntity(), nil
}

// CreateDocument queues a document. ON CONFLICT DO NOTHING with RETURNING
// yields no row when either dedupe index rejects the insert, which is exactly
// the race the caller's pre-flight FindDocumentBySHA cannot close on its own.
func (r *KnowledgeRepository) CreateDocument(ctx context.Context, in knowledgedom.CreateDocumentInput) (*knowledgedom.Document, error) {
	var rec knowledgeDocumentRecord
	err := r.db.GetContext(ctx, &rec, `
		INSERT INTO kb_documents
			(id, kb_id, source_name, source_type, source_ref, source_url, storage_key, mime, bytes, sha256, added_by, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, 'pending')
		ON CONFLICT DO NOTHING
		RETURNING `+knowledgeDocumentColumns,
		in.ID, in.KBID, in.SourceName, in.SourceType, in.SourceRef, in.SourceURL,
		in.StorageKey, in.MIME, in.Bytes, in.SHA256, in.AddedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, knowledgedom.ErrDuplicateDocument
	}
	if err != nil {
		// 23503 is the kb_id foreign key: the base was deleted between the
		// caller's existence check and this insert.
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			return nil, knowledgedom.ErrNotFound
		}
		return nil, fmt.Errorf("knowledge repo: create document: %w", err)
	}
	return rec.toEntity(), nil
}

// ClaimPendingDocument is the ingestion queue's only read: one atomic
// pending→processing transition. SKIP LOCKED lets every API replica poll the
// same table without handing the same document to two workers, and the stale
// branch recovers documents whose worker died before recording an outcome.
func (r *KnowledgeRepository) ClaimPendingDocument(ctx context.Context, staleAfter time.Duration) (*knowledgedom.Document, error) {
	if staleAfter <= 0 {
		staleAfter = 10 * time.Minute
	}
	var rec knowledgeDocumentRecord
	err := r.db.GetContext(ctx, &rec, `
		WITH candidate AS (
			SELECT id AS doc_id FROM kb_documents
			WHERE status = 'pending'
			   OR (status = 'processing' AND updated_at < now() - $1::double precision * interval '1 millisecond')
			ORDER BY added_at
			FOR UPDATE SKIP LOCKED
			LIMIT 1
		)
		UPDATE kb_documents d
		SET status = 'processing', error = '', updated_at = now()
		FROM candidate c
		WHERE d.id = c.doc_id
		RETURNING `+knowledgeDocumentColumns,
		float64(staleAfter.Milliseconds()))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("knowledge repo: claim document: %w", err)
	}
	return rec.toEntity(), nil
}

// chunkInsertBatch keeps a single INSERT far below PostgreSQL's parameter
// limit (7 parameters per chunk); a 20 MiB document is a few thousand chunks.
const chunkInsertBatch = 500

// ReplaceDocumentChunks swaps a document's chunks in one transaction. The
// first statement locks the document row (RETURNING kb_id both proves it still
// exists and supplies the denormalised kb_id the chunks carry), so a deleted
// document or base aborts before anything is written.
func (r *KnowledgeRepository) ReplaceDocumentChunks(ctx context.Context, documentID uuid.UUID, mime string, chunks []knowledgedom.ChunkWrite) error {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("knowledge repo: replace chunks tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var kbID uuid.UUID
	err = tx.GetContext(ctx, &kbID, `
		UPDATE kb_documents SET status = 'processing', updated_at = now()
		WHERE id = $1 RETURNING kb_id`, documentID)
	if errors.Is(err, sql.ErrNoRows) {
		return knowledgedom.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("knowledge repo: lock document: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM kb_chunks WHERE document_id = $1`, documentID); err != nil {
		return fmt.Errorf("knowledge repo: delete old chunks: %w", err)
	}

	for start := 0; start < len(chunks); start += chunkInsertBatch {
		end := start + chunkInsertBatch
		if end > len(chunks) {
			end = len(chunks)
		}
		var (
			values strings.Builder
			args   = make([]any, 0, (end-start)*7)
		)
		for _, c := range chunks[start:end] {
			n := len(args)
			fmt.Fprintf(&values, "($%d, $%d, $%d, $%d, $%d, $%d, $%d::vector),", n+1, n+2, n+3, n+4, n+5, n+6, n+7)
			encoded, encErr := encodeVector(c.Embedding)
			if encErr != nil {
				return fmt.Errorf("knowledge repo: chunk %d: %w", c.Index, encErr)
			}
			args = append(args, documentID, kbID, c.Index, c.Heading, c.Content, c.TokenCount, encoded)
		}
		query := `INSERT INTO kb_chunks (document_id, kb_id, chunk_index, heading, content, token_count, embedding) VALUES ` +
			strings.TrimSuffix(values.String(), ",")
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("knowledge repo: insert chunks: %w", err)
		}
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE kb_documents SET
			status = 'ready', error = '', mime = COALESCE(NULLIF($2, ''), mime),
			chunk_count = $3, processed_at = now(), updated_at = now()
		WHERE id = $1`, documentID, mime, len(chunks)); err != nil {
		return fmt.Errorf("knowledge repo: mark document ready: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("knowledge repo: replace chunks commit: %w", err)
	}
	return nil
}

// maxDocumentErrorRunes bounds the error text stored with a failed document:
// the UI shows it, and a provider stack trace is not more useful than the
// first kilobyte of it.
const maxDocumentErrorRunes = 1000

// FailDocument records an ingest failure. The error text is trimmed to a
// kilobyte, not rejected: diagnosis matters more than a strict limit here.
func (r *KnowledgeRepository) FailDocument(ctx context.Context, id uuid.UUID, reason string) error {
	if runes := []rune(reason); len(runes) > maxDocumentErrorRunes {
		reason = string(runes[:maxDocumentErrorRunes]) + "…"
	}
	res, err := r.db.ExecContext(ctx, `
		UPDATE kb_documents SET status = 'failed', error = $2, processed_at = now(), updated_at = now()
		WHERE id = $1`, id, reason)
	if err != nil {
		return fmt.Errorf("knowledge repo: fail document: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("knowledge repo: fail document: %w", err)
	}
	if n == 0 {
		return knowledgedom.ErrNotFound
	}
	return nil
}

// RequeueDocument re-queues a document. A document that is already processing
// is left where it is: its worker is still writing, and flipping it back to
// pending would let a second worker start on the same rows.
func (r *KnowledgeRepository) RequeueDocument(ctx context.Context, id uuid.UUID) error {
	res, err := r.db.ExecContext(ctx, `
		UPDATE kb_documents SET status = 'pending', error = '', updated_at = now()
		WHERE id = $1 AND status <> 'processing'`, id)
	if err != nil {
		return fmt.Errorf("knowledge repo: requeue document: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("knowledge repo: requeue document: %w", err)
	}
	if n > 0 {
		return nil
	}
	var exists bool
	if err := r.db.GetContext(ctx, &exists, `SELECT EXISTS (SELECT 1 FROM kb_documents WHERE id = $1)`, id); err != nil {
		return fmt.Errorf("knowledge repo: requeue document: %w", err)
	}
	if !exists {
		return knowledgedom.ErrNotFound
	}
	return nil
}

// DeleteDocument removes one document; its chunks follow by ON DELETE CASCADE.
func (r *KnowledgeRepository) DeleteDocument(ctx context.Context, id uuid.UUID) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM kb_documents WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("knowledge repo: delete document: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("knowledge repo: delete document: %w", err)
	}
	if n == 0 {
		return knowledgedom.ErrNotFound
	}
	return nil
}

// encodeVector renders a float slice in pgvector's text format. pgvector
// rejects NaN and ±Inf, so they are refused here with the chunk's own error
// instead of surfacing as an opaque SQL failure after a long embedding run.
func encodeVector(v []float32) (string, error) {
	if len(v) == 0 {
		return "", errors.New("embedding is empty")
	}
	var b strings.Builder
	b.Grow(len(v)*12 + 2)
	b.WriteByte('[')
	for i, x := range v {
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return "", fmt.Errorf("embedding component %d is not finite", i)
		}
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(f, 'g', -1, 32))
	}
	b.WriteByte(']')
	return b.String(), nil
}

// ListAgentBindings returns every binding of an agent, enabled or not.
func (r *KnowledgeRepository) ListAgentBindings(ctx context.Context, agentID uuid.UUID) ([]*knowledgedom.Binding, error) {
	rows, err := r.db.QueryxContext(ctx, `
		SELECT b.agent_id, b.kb_id, kb.name, b.enabled, b.created_at
		FROM agent_kb_bindings b
		JOIN knowledge_bases kb ON kb.id = b.kb_id
		WHERE b.agent_id = $1
		ORDER BY kb.name`, agentID)
	if err != nil {
		return nil, fmt.Errorf("knowledge repo: list bindings: %w", err)
	}
	defer func() { _ = rows.Close() }()

	bindings := []*knowledgedom.Binding{}
	for rows.Next() {
		var b knowledgedom.Binding
		if err := rows.Scan(&b.AgentID, &b.KBID, &b.KBName, &b.Enabled, &b.CreatedAt); err != nil {
			return nil, fmt.Errorf("knowledge repo: scan binding: %w", err)
		}
		bindings = append(bindings, &b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("knowledge repo: list bindings: %w", err)
	}
	return bindings, nil
}

// ReplaceAgentBindings makes kbIDs the agent's exact set. One transaction, so
// a failure halfway cannot leave the agent bound to nothing.
func (r *KnowledgeRepository) ReplaceAgentBindings(ctx context.Context, agentID uuid.UUID, kbIDs []uuid.UUID) error {
	ids := make([]string, len(kbIDs))
	for i, id := range kbIDs {
		ids[i] = id.String()
	}

	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("knowledge repo: bindings tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if len(ids) == 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM agent_kb_bindings WHERE agent_id = $1`, agentID); err != nil {
			return fmt.Errorf("knowledge repo: clear bindings: %w", err)
		}
		return tx.Commit()
	}

	if _, err := tx.ExecContext(ctx, `
		DELETE FROM agent_kb_bindings
		WHERE agent_id = $1 AND kb_id <> ALL($2::uuid[])`, agentID, ids); err != nil {
		return fmt.Errorf("knowledge repo: remove stale bindings: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO agent_kb_bindings (agent_id, kb_id, enabled)
		SELECT $1, kb_id, TRUE FROM unnest($2::uuid[]) AS kb_id
		ON CONFLICT (agent_id, kb_id) DO UPDATE SET enabled = TRUE`, agentID, ids); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			return knowledgedom.ErrUnknownKnowledgeBase
		}
		return fmt.Errorf("knowledge repo: add bindings: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("knowledge repo: bindings commit: %w", err)
	}
	return nil
}

// DeleteAgentBindings removes every binding of an agent. Missing rows are not
// an error: the caller is deleting the agent and this must be idempotent.
func (r *KnowledgeRepository) DeleteAgentBindings(ctx context.Context, agentID uuid.UUID) error {
	if _, err := r.db.ExecContext(ctx, `DELETE FROM agent_kb_bindings WHERE agent_id = $1`, agentID); err != nil {
		return fmt.Errorf("knowledge repo: delete bindings: %w", err)
	}
	return nil
}

// BoundKnowledgeBaseIDs returns the enabled bases an agent may search.
func (r *KnowledgeRepository) BoundKnowledgeBaseIDs(ctx context.Context, agentID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	if err := r.db.SelectContext(ctx, &ids, `
		SELECT kb_id FROM agent_kb_bindings
		WHERE agent_id = $1 AND enabled
		ORDER BY kb_id`, agentID); err != nil {
		return nil, fmt.Errorf("knowledge repo: bound bases: %w", err)
	}
	return ids, nil
}
