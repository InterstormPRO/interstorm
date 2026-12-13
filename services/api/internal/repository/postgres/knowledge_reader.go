package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"

	knowledgedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/knowledge"
)

// KnowledgeReader is the query side of kb-db: it serves rag_search and
// rag_list_documents and therefore takes the kb_reader pool, which owns
// SELECT and nothing else (see kbdb and migration 000001's grants). It never
// shares a pool with KnowledgeRepository: a search that needed a write
// connection would fail at the grant level instead of succeeding quietly.
type KnowledgeReader struct {
	db *sqlx.DB
}

// NewKnowledgeReader returns a reader over the kb_reader pool.
func NewKnowledgeReader(db *sqlx.DB) *KnowledgeReader {
	return &KnowledgeReader{db: db}
}

// compile-time assertion that this type satisfies the query-side port.
var _ knowledgedom.Reader = (*KnowledgeReader)(nil)

// knowledgeChunkHitColumns matches chunkHitRecord field for field. The base
// name and the document name are joined in so one citation needs no second
// query; the distance expression in the ORDER BY is not part of this list.
const knowledgeChunkHitColumns = `
	c.id, c.document_id, c.kb_id, kb.name AS kb_name, d.source_name, d.source_url,
	c.heading, c.chunk_index, c.content, %s AS score`

type chunkHitRecord struct {
	ID           uuid.UUID `db:"id"`
	DocumentID   uuid.UUID `db:"document_id"`
	KBID         uuid.UUID `db:"kb_id"`
	KBName       string    `db:"kb_name"`
	DocumentName string    `db:"source_name"`
	SourceURL    string    `db:"source_url"`
	Heading      string    `db:"heading"`
	ChunkIndex   int       `db:"chunk_index"`
	Content      string    `db:"content"`
	Score        float64   `db:"score"`
}

func (r *chunkHitRecord) toEntity() knowledgedom.SearchHit {
	return knowledgedom.SearchHit{
		ChunkID:      r.ID,
		DocumentID:   r.DocumentID,
		KBID:         r.KBID,
		KBName:       r.KBName,
		DocumentName: r.DocumentName,
		SourceURL:    r.SourceURL,
		Heading:      r.Heading,
		ChunkIndex:   r.ChunkIndex,
		Content:      r.Content,
		Score:        r.Score,
	}
}

// BoundKnowledgeBaseIDs lists the enabled bases an agent may search.
func (r *KnowledgeReader) BoundKnowledgeBaseIDs(ctx context.Context, agentID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := r.db.SelectContext(ctx, &ids, `
		SELECT kb_id FROM agent_kb_bindings
		WHERE agent_id = $1 AND enabled
		ORDER BY created_at`, agentID)
	if err != nil {
		return nil, fmt.Errorf("knowledge reader: bound bases: %w", err)
	}
	return ids, nil
}

// SearchChunks ranks the ready chunks of q.KBIDs by cosine distance to
// q.Embedding.
//
// The ORDER BY repeats the distance expression rather than ordering by the
// score alias so the planner matches kb_chunks_embedding_hnsw_idx (an HNSW
// index serves "ORDER BY embedding <=> $1 LIMIT n" and nothing else). The
// join filter is readiness: the partial index cannot reference
// kb_documents.status, so a chunk of a document that is mid-re-ingest is
// dropped here instead.
func (r *KnowledgeReader) SearchChunks(ctx context.Context, q knowledgedom.ChunkQuery) ([]knowledgedom.SearchHit, error) {
	if len(q.KBIDs) == 0 {
		return nil, nil
	}
	if len(q.Embedding) == 0 {
		return nil, errors.New("knowledge reader: search chunks needs an embedding; use LexicalChunks")
	}
	vector, err := encodeVector(q.Embedding)
	if err != nil {
		return nil, fmt.Errorf("knowledge reader: query vector: %w", err)
	}

	stmt := `SELECT ` + fmt.Sprintf(knowledgeChunkHitColumns, `1 - (c.embedding <=> $1::vector)`) + `
		FROM kb_chunks c
		JOIN kb_documents d ON d.id = c.document_id
		JOIN knowledge_bases kb ON kb.id = c.kb_id
		WHERE c.kb_id = ANY($2::uuid[])
		  AND d.status = 'ready'
		  AND c.embedding IS NOT NULL
		ORDER BY c.embedding <=> $1::vector
		LIMIT $3`

	var records []chunkHitRecord
	if err := r.db.SelectContext(ctx, &records, stmt, vector, uuidStrings(q.KBIDs), q.Limit); err != nil {
		return nil, fmt.Errorf("knowledge reader: vector search: %w", err)
	}
	return searchHitsFromRecords(records), nil
}

// LexicalChunks is the ILIKE fallback: it matches the query text anywhere in a
// chunk and ranks by trigram similarity, so the answer is still ordered by
// relevance rather than by insertion order. LIKE metacharacters in the query
// are escaped, so a user typing "100%" searches for that string instead of
// matching everything.
func (r *KnowledgeReader) LexicalChunks(ctx context.Context, q knowledgedom.ChunkQuery) ([]knowledgedom.SearchHit, error) {
	if len(q.KBIDs) == 0 {
		return nil, nil
	}
	pattern := "%" + escapeLikePattern(q.Text) + "%"
	if pattern == "%%" {
		return nil, nil
	}

	stmt := `SELECT ` + fmt.Sprintf(knowledgeChunkHitColumns, `similarity(c.content, $2)`) + `
		FROM kb_chunks c
		JOIN kb_documents d ON d.id = c.document_id
		JOIN knowledge_bases kb ON kb.id = c.kb_id
		WHERE c.kb_id = ANY($1::uuid[])
		  AND d.status = 'ready'
		  AND c.content ILIKE $3
		ORDER BY score DESC, c.chunk_index
		LIMIT $4`

	var records []chunkHitRecord
	if err := r.db.SelectContext(ctx, &records, stmt, uuidStrings(q.KBIDs), q.Text, pattern, q.Limit); err != nil {
		return nil, fmt.Errorf("knowledge reader: lexical search: %w", err)
	}
	return searchHitsFromRecords(records), nil
}

// ListAgentDocuments returns the documents of the bases bound to the agent,
// newest first. The bindings are a subquery rather than a join so the shared
// column list stays unambiguous (agent_kb_bindings has its own id and kb_id).
func (r *KnowledgeReader) ListAgentDocuments(ctx context.Context, agentID uuid.UUID, kbID *uuid.UUID) ([]*knowledgedom.Document, error) {
	stmt := `SELECT ` + knowledgeDocumentColumns + ` FROM kb_documents
		WHERE kb_id IN (SELECT kb_id FROM agent_kb_bindings WHERE agent_id = $1 AND enabled)
		  AND ($2::uuid IS NULL OR kb_id = $2::uuid)
		ORDER BY added_at DESC`

	var records []knowledgeDocumentRecord
	if err := r.db.SelectContext(ctx, &records, stmt, agentID, kbID); err != nil {
		return nil, fmt.Errorf("knowledge reader: list documents: %w", err)
	}
	docs := make([]*knowledgedom.Document, len(records))
	for i := range records {
		docs[i] = records[i].toEntity()
	}
	return docs, nil
}

// dimensionMismatch reports whether err is pgvector refusing a query vector of
// a different width than the stored column — the one failure the lexical
// fallback exists for. The stored width is fixed at first migration, so this
// means the embedding provider was switched to another model after the base
// was filled.
func dimensionMismatch(err error) bool {
	if err == nil {
		return false
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "22000" { // data_exception: pgvector's width refusal
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "different vector dimensions")
}

// escapeLikePattern (task_repository.go) and uuidStrings (role_repository.go)
// are package helpers; the search reuses them rather than growing a second
// copy of each.

func searchHitsFromRecords(records []chunkHitRecord) []knowledgedom.SearchHit {
	hits := make([]knowledgedom.SearchHit, len(records))
	for i := range records {
		hits[i] = records[i].toEntity()
	}
	return hits
}
