package handler

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	knowledgedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/knowledge"
	"github.com/InterstormPRO/interstorm/services/api/internal/service/rag"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// RAGHandler serves the knowledge-base tools an agent itself calls:
// rag_search and rag_list_documents (phase 4, task 4.4).
//
// Both routes are agent self-service: the caller is identified by its own API
// key, and the only knowledge bases it can reach are the ones bound to it in
// kb-db. There is deliberately no project permission in the path — a KB is an
// agent's resource, not a project's, and the binding is the whole
// authorization story.
type RAGHandler struct {
	svc *rag.Service
}

// NewRAGHandler returns a handler wired to the search service.
func NewRAGHandler(svc *rag.Service) *RAGHandler {
	return &RAGHandler{svc: svc}
}

// Search handles POST /agents/me/rag/search.
//
// Failures are told apart the way the tools need them: a blank query is the
// caller's mistake (400), an unbound kb_id is a refusal (403), and a search
// that finds nothing is a successful, empty answer — that is a normal result
// the model should see, not an error it must interpret.
func (h *RAGHandler) Search(w http.ResponseWriter, r *http.Request) {
	agentID, ok := middleware.AgentIDFromRequest(r)
	if !ok {
		presenter.Error(w, r, apierr.New(apierr.CodeUnauthenticated, "agent identity required"))
		return
	}
	var req dto.SearchKnowledgeRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	fragments, err := h.svc.Search(r.Context(), rag.SearchInput{
		AgentID: agentID,
		Query:   req.Query,
		KBID:    req.KBID,
		TopK:    req.TopK,
	})
	if err != nil {
		h.writeError(w, r, err)
		return
	}

	items := make([]dto.KnowledgeFragmentResponse, 0, len(fragments))
	for _, f := range fragments {
		items = append(items, dto.KnowledgeFragmentResponse{
			ChunkID:    f.ChunkID,
			DocumentID: f.DocumentID,
			KBID:       f.KBID,
			KBName:     f.KBName,
			SourceName: f.SourceName,
			SourceURL:  f.SourceURL,
			Heading:    f.Heading,
			ChunkIndex: f.ChunkIndex,
			Content:    f.Content,
			Score:      f.Score,
			Lexical:    f.Lexical,
		})
	}
	presenter.OK(w, r, dto.SearchKnowledgeResponse{
		Items: items,
		TopK:  rag.NormalizeTopK(req.TopK),
	})
}

// ListDocuments handles GET /agents/me/rag/documents?kb_id=.
func (h *RAGHandler) ListDocuments(w http.ResponseWriter, r *http.Request) {
	agentID, ok := middleware.AgentIDFromRequest(r)
	if !ok {
		presenter.Error(w, r, apierr.New(apierr.CodeUnauthenticated, "agent identity required"))
		return
	}
	var kbID *uuid.UUID
	if raw := r.URL.Query().Get("kb_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "kb_id must be a UUID"))
			return
		}
		kbID = &id
	}

	docs, err := h.svc.ListDocuments(r.Context(), agentID, kbID)
	if err != nil {
		h.writeError(w, r, err)
		return
	}

	items := make([]dto.KnowledgeDocumentResponse, 0, len(docs))
	for _, d := range docs {
		items = append(items, dto.KnowledgeDocumentResponse{
			ID:          d.ID,
			KBID:        d.KBID,
			SourceName:  d.SourceName,
			SourceType:  string(d.SourceType),
			SourceURL:   d.SourceURL,
			MIME:        d.MIME,
			Bytes:       d.Bytes,
			Status:      string(d.Status),
			Error:       d.Error,
			ChunkCount:  d.ChunkCount,
			AddedAt:     d.AddedAt,
			ProcessedAt: d.ProcessedAt,
		})
	}
	presenter.OK(w, r, dto.KnowledgeDocumentsResponse{Items: items})
}

// writeError maps the service's sentinels onto the API's error codes.
func (h *RAGHandler) writeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, knowledgedom.ErrQueryRequired):
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "query is required"))
	case errors.Is(err, knowledgedom.ErrNotBound):
		presenter.Error(w, r, apierr.New(apierr.CodeForbidden, "the agent is not bound to this knowledge base"))
	default:
		presenter.Error(w, r, err)
	}
}
