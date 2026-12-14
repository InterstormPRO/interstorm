package dto

import (
	"time"

	"github.com/google/uuid"
)

// SearchKnowledgeRequest is the body of POST /agents/me/rag/search — the
// rag_search MCP tool's call.
type SearchKnowledgeRequest struct {
	Query string `json:"query"`
	// KBID narrows the search to one base; omit it to search every base bound
	// to the calling agent.
	KBID *uuid.UUID `json:"kb_id"`
	// TopK is the row limit; omit it for the default of five.
	TopK int `json:"top_k"`
}

// KnowledgeFragmentResponse is one search result. Content is the chunk text
// itself (the point of the tool is to hand the model usable prose), and score
// is comparable within one response only.
type KnowledgeFragmentResponse struct {
	ChunkID    uuid.UUID `json:"chunk_id"`
	DocumentID uuid.UUID `json:"document_id"`
	KBID       uuid.UUID `json:"kb_id"`
	KBName     string    `json:"kb_name"`
	SourceName string    `json:"source_name"`
	SourceURL  string    `json:"source_url,omitempty"`
	Heading    string    `json:"heading,omitempty"`
	ChunkIndex int       `json:"chunk_index"`
	Content    string    `json:"content"`
	Score      float64   `json:"score"`
	// Lexical marks a fragment found by the text fallback: the semantic
	// search was unavailable, and the score is trigram similarity, not cosine.
	Lexical bool `json:"lexical,omitempty"`
}

// SearchKnowledgeResponse is the search answer. TopK echoes the effective
// limit so a caller that omitted it knows what it got.
type SearchKnowledgeResponse struct {
	Items []KnowledgeFragmentResponse `json:"items"`
	TopK  int                         `json:"top_k"`
}

// KnowledgeDocumentResponse is one document as rag_list_documents reports it:
// the source name, whether it is searchable yet, and why not when it isn't.
type KnowledgeDocumentResponse struct {
	ID         uuid.UUID `json:"id"`
	KBID       uuid.UUID `json:"kb_id"`
	SourceName string    `json:"source_name"`
	SourceType string    `json:"source_type"`
	SourceURL  string    `json:"source_url,omitempty"`
	MIME       string    `json:"mime,omitempty"`
	Bytes      int64     `json:"bytes"`
	Status     string    `json:"status"`
	Error      string    `json:"error,omitempty"`
	ChunkCount int       `json:"chunk_count"`
	AddedAt    time.Time `json:"added_at"`
	// ProcessedAt is when ingestion finished (successfully or not); nil while
	// the document is still queued.
	ProcessedAt *time.Time `json:"processed_at,omitempty"`
	// LastRefreshedAt and NextRefreshAt schedule a web source (task 4.6); nil
	// for anything that is never re-fetched.
	LastRefreshedAt *time.Time `json:"last_refreshed_at,omitempty"`
	NextRefreshAt   *time.Time `json:"next_refresh_at,omitempty"`
}

// KnowledgeDocumentsResponse is the rag_list_documents answer.
type KnowledgeDocumentsResponse struct {
	Items []KnowledgeDocumentResponse `json:"items"`
}
