package knowledge

import (
	"context"

	"github.com/google/uuid"
)

// ChunkQuery is one search: which bases may be searched, the query vector (nil
// for lexical-only) and the raw text (the lexical path's pattern), plus the
// row limit.
type ChunkQuery struct {
	KBIDs []uuid.UUID
	// Embedding is the query vector. Nil means "do not search vectors" — the
	// caller already decided to fall back, and the SQL must not try to cast a
	// missing vector.
	Embedding []float32
	// Text is the user's query, kept for the lexical path.
	Text  string
	Limit int
}

// Reader is the query side of kb-db.
//
// Every method runs on the kb_reader pool, which holds SELECT and nothing
// else, so the search path is read-only by grant rather than by discipline.
// It is deliberately a separate port from Repository (which owns the kb_app
// pool): nothing that serves a query can accidentally take a write
// connection, and a test can hand the search service a reader built on a
// role that cannot write.
type Reader interface {
	// BoundKnowledgeBaseIDs lists the enabled bases an agent may search.
	// Bindings live in kb-db (agent_kb_bindings) because this is where the
	// filter runs; the agent itself has no foreign key here.
	BoundKnowledgeBaseIDs(ctx context.Context, agentID uuid.UUID) ([]uuid.UUID, error)

	// SearchChunks ranks ready chunks of q.KBIDs by cosine distance to
	// q.Embedding. Chunks without an embedding never match. Score is cosine
	// similarity (1 - distance); DocumentName and KBName come from the join,
	// so a citation needs no second query.
	SearchChunks(ctx context.Context, q ChunkQuery) ([]SearchHit, error)

	// LexicalChunks is the fallback used when the query cannot be embedded
	// (no provider, provider failure) or the stored vectors have another
	// width: it matches q.Text with ILIKE and ranks by trigram similarity.
	LexicalChunks(ctx context.Context, q ChunkQuery) ([]SearchHit, error)

	// ListAgentDocuments returns the documents of the bases bound to the
	// agent — all of them, or one base when kbID is set — newest first. It is
	// what rag_list_documents answers with, so an agent can say which sources
	// it actually has before searching.
	ListAgentDocuments(ctx context.Context, agentID uuid.UUID, kbID *uuid.UUID) ([]*Document, error)
}
