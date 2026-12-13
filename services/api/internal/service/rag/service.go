// Package rag is the query-time half of the knowledge base (phase 4, task
// 4.4): it turns a question into a ranked set of chunks and answers with
// nothing the calling agent is not bound to.
//
// It owns no SQL and no connection of its own: the reader port it takes is
// built on kb-db's kb_reader pool (SELECT only), and the embedder is the same
// embeddingdom.Service ingestion uses, so a question and the document that
// answers it always pass through one model with one dimension.
//
// Two properties matter more than ranking quality here:
//
//   - BINDING FIRST. An agent reaches exactly the bases bound to it in
//     agent_kb_bindings, whatever the user behind the conversation may read in
//     the main database. A search naming a base outside that set is refused
//     instead of silently widened.
//   - ALWAYS AN ANSWER. When the query cannot be embedded (no provider
//     configured, provider down, or vectors of another width) the lexical
//     fallback searches the same bases by content, so a knowledge base filled
//     before the provider changed is still usable.
package rag

import (
	"context"
	"log/slog"
	"strings"

	"github.com/google/uuid"

	knowledgedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/knowledge"
)

const (
	// DefaultTopK is the spec's default for rag_search and the auto mode: five
	// fragments is what a "library" question is answered with.
	DefaultTopK = 5
	// MaxTopK bounds one request. More fragments stop helping the model read
	// the answer and start displacing the conversation itself.
	MaxTopK = 20
)

// Embedder is the one method of embeddingdom.Service the search needs,
// narrowed so a test can supply a fake (and so a deployment without an
// embedding provider can pass nil and get the lexical fallback).
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// Fragment is one search result, as the MCP tool and the chat prompt show it.
type Fragment struct {
	ChunkID    uuid.UUID
	DocumentID uuid.UUID
	KBID       uuid.UUID
	// KBName and SourceName (the document's display name) are what a citation
	// shows; SourceURL is set for a web source.
	KBName     string
	SourceName string
	SourceURL  string
	Heading    string
	ChunkIndex int
	Content    string
	// Score is cosine similarity for a vector hit and trigram similarity for
	// a lexical one; Lexical says which, so a caller never presents a
	// fallback score as a semantic one.
	Score   float64
	Lexical bool
}

// SearchInput is one rag_search call. AgentID is the calling agent, resolved
// from its own API key — never from the conversation's user.
type SearchInput struct {
	AgentID uuid.UUID
	Query   string
	// KBID narrows the search to one base; nil searches every base bound to
	// the agent.
	KBID *uuid.UUID
	// TopK is the row limit; 0 means DefaultTopK, values above MaxTopK are
	// clamped.
	TopK int
}

// Service answers rag_search and rag_list_documents.
type Service struct {
	reader   knowledgedom.Reader
	embedder Embedder
	log      *slog.Logger
}

// New returns a service over the reader (kb_reader pool). embedder may be
// nil, which routes every search to the lexical fallback; log may be nil.
func New(reader knowledgedom.Reader, embedder Embedder, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{reader: reader, embedder: embedder, log: log}
}

// Search returns the best chunks of the agent's bound bases for query.
func (s *Service) Search(ctx context.Context, in SearchInput) ([]Fragment, error) {
	query := strings.TrimSpace(in.Query)
	if query == "" {
		return nil, knowledgedom.ErrQueryRequired
	}
	limit := NormalizeTopK(in.TopK)

	kbIDs, err := s.allowedBases(ctx, in.AgentID, in.KBID)
	if err != nil {
		return nil, err
	}
	if len(kbIDs) == 0 {
		// No binding, no search — and no embedding call either, so an agent
		// with no knowledge base costs nothing per turn.
		return nil, nil
	}

	hits, err := s.semanticSearch(ctx, knowledgedom.ChunkQuery{
		KBIDs: kbIDs,
		Text:  query,
		Limit: limit,
	})
	if err != nil {
		return nil, err
	}
	if hits != nil {
		return fragmentsFromHits(hits, false), nil
	}

	// Fallback: the same bases, matched by text.
	hits, err = s.reader.LexicalChunks(ctx, knowledgedom.ChunkQuery{
		KBIDs: kbIDs,
		Text:  query,
		Limit: limit,
	})
	if err != nil {
		return nil, err
	}
	return fragmentsFromHits(hits, true), nil
}

// ListDocuments returns the documents of the agent's bound bases, newest
// first, optionally narrowed to one base.
func (s *Service) ListDocuments(ctx context.Context, agentID uuid.UUID, kbID *uuid.UUID) ([]*knowledgedom.Document, error) {
	if _, err := s.allowedBases(ctx, agentID, kbID); err != nil {
		return nil, err
	}
	return s.reader.ListAgentDocuments(ctx, agentID, kbID)
}

// semanticSearch embeds the query and searches the vectors. It returns
// (nil, nil) when the caller should fall back to the lexical path: no
// embedder, a provider failure, or vectors of another width. Only a genuine
// infrastructure failure (the database itself) comes back as an error, so a
// broken provider degrades the answer rather than failing the turn.
func (s *Service) semanticSearch(ctx context.Context, q knowledgedom.ChunkQuery) ([]knowledgedom.SearchHit, error) {
	if s.embedder == nil {
		return nil, nil
	}
	vectors, err := s.embedder.Embed(ctx, []string{q.Text})
	if err != nil {
		s.log.WarnContext(ctx, "rag: query embedding failed, falling back to text search", "error", err)
		return nil, nil
	}
	if len(vectors) != 1 || len(vectors[0]) == 0 {
		s.log.WarnContext(ctx, "rag: embedding provider returned no single vector, falling back to text search",
			"vectors", len(vectors))
		return nil, nil
	}
	q.Embedding = vectors[0]

	hits, err := s.reader.SearchChunks(ctx, q)
	if err != nil {
		// A width mismatch is the documented reason for this fallback: the
		// column was created for one model and the provider now returns
		// another. Anything else is a real failure.
		if isDimensionMismatch(err) {
			s.log.WarnContext(ctx, "rag: stored vectors have another dimension, falling back to text search", "error", err)
			return nil, nil
		}
		return nil, err
	}
	return hits, nil
}

// allowedBases resolves which bases this search may read. In binds to
// migration 000001's agent_kb_bindings: the filter is applied here, once, so
// no SQL below can forget it.
func (s *Service) allowedBases(ctx context.Context, agentID uuid.UUID, kbID *uuid.UUID) ([]uuid.UUID, error) {
	bound, err := s.reader.BoundKnowledgeBaseIDs(ctx, agentID)
	if err != nil {
		return nil, err
	}
	if kbID == nil {
		return bound, nil
	}
	for _, id := range bound {
		if id == *kbID {
			return []uuid.UUID{*kbID}, nil
		}
	}
	return nil, knowledgedom.ErrNotBound
}

// NormalizeTopK applies the default and the cap.
func NormalizeTopK(topK int) int {
	switch {
	case topK <= 0:
		return DefaultTopK
	case topK > MaxTopK:
		return MaxTopK
	default:
		return topK
	}
}

// isDimensionMismatch mirrors the repository's detection so the service can
// treat a width mismatch as "fall back" without importing the driver's error
// type. The repository wraps pgvector's error, whose message is stable.
func isDimensionMismatch(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "different vector dimensions") ||
		(strings.Contains(msg, "data_exception") && strings.Contains(msg, "dimension"))
}

func fragmentsFromHits(hits []knowledgedom.SearchHit, lexical bool) []Fragment {
	if len(hits) == 0 {
		return nil
	}
	out := make([]Fragment, len(hits))
	for i, h := range hits {
		out[i] = Fragment{
			ChunkID:    h.ChunkID,
			DocumentID: h.DocumentID,
			KBID:       h.KBID,
			KBName:     h.KBName,
			SourceName: h.DocumentName,
			SourceURL:  h.SourceURL,
			Heading:    h.Heading,
			ChunkIndex: h.ChunkIndex,
			Content:    h.Content,
			Score:      h.Score,
			Lexical:    lexical,
		}
	}
	return out
}
