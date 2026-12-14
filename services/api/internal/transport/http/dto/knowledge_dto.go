package dto

import (
	"time"

	"github.com/google/uuid"

	knowledgedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/knowledge"
)

// KnowledgeBaseResponse is one base in the "Базы знаний" screen: what it is,
// how it chunks, and how much it currently holds.
type KnowledgeBaseResponse struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	// OwnerProjectID is the project that manages the base; nil means
	// workspace-wide, which a project-scoped screen shows read-only.
	OwnerProjectID *uuid.UUID `json:"owner_project_id"`
	// ChunkSize and ChunkOverlap are the settings new documents are ingested
	// with. Changing them does not re-chunk what is already there — that is
	// what the per-document "re-process" action is for.
	ChunkSize    int `json:"chunk_size"`
	ChunkOverlap int `json:"chunk_overlap"`
	// ProjectID and SyncProjectDocs are the mirror settings (task 4.6): the
	// base keeps itself in step with that project's documents when the switch
	// is on.
	ProjectID       *uuid.UUID `json:"project_id"`
	SyncProjectDocs bool       `json:"sync_project_docs"`
	DocumentCount   int        `json:"document_count"`
	ChunkCount      int        `json:"chunk_count"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

// KnowledgeBasesResponse is the base list.
type KnowledgeBasesResponse struct {
	Items []KnowledgeBaseResponse `json:"items"`
}

// CreateKnowledgeBaseRequest is the body of POST /knowledge-bases. Omitted
// chunking values take the domain defaults (800/150).
type CreateKnowledgeBaseRequest struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	ChunkSize    int    `json:"chunk_size"`
	ChunkOverlap int    `json:"chunk_overlap"`
}

// UpdateKnowledgeBaseRequest is a partial update: nil fields are left alone.
// The chunking pair is validated together, so sending only one of the two is
// legal — the other keeps its stored value.
type UpdateKnowledgeBaseRequest struct {
	Name         *string `json:"name"`
	Description  *string `json:"description"`
	ChunkSize    *int    `json:"chunk_size"`
	ChunkOverlap *int    `json:"chunk_overlap"`
}

// KnowledgeUploadResponse is the answer to an upload: the document as it
// stands now, and whether new work was queued. Queued=false means the base
// already held this content (same sha256) and nothing was ingested twice.
type KnowledgeUploadResponse struct {
	Document KnowledgeDocumentResponse `json:"document"`
	Queued   bool                      `json:"queued"`
}

// SyncKnowledgeBaseRequest is the body of PUT /knowledge-bases/{kbId}/sync.
// The project and the switch are always sent together by the dialog; a nil
// project with the switch off keeps the stored link.
type SyncKnowledgeBaseRequest struct {
	ProjectID       *uuid.UUID `json:"project_id"`
	SyncProjectDocs bool       `json:"sync_project_docs"`
}

// AddKnowledgeSourceRequest is the body of POST /knowledge-bases/{kbId}/sources:
// a page to fetch and keep in step.
type AddKnowledgeSourceRequest struct {
	URL string `json:"url"`
}

// KnowledgeReconcileRunResponse is one reconcile pass of the two databases
// (task 4.6): what it removed and, when it failed, why.
type KnowledgeReconcileRunResponse struct {
	ID              uuid.UUID  `json:"id"`
	StartedAt       time.Time  `json:"started_at"`
	FinishedAt      *time.Time `json:"finished_at"`
	Status          string     `json:"status"`
	OrphanBindings  int        `json:"orphan_bindings"`
	OrphanDocuments int        `json:"orphan_documents"`
	StaleBaseLinks  int        `json:"stale_base_links"`
	Error           string     `json:"error"`
}

// KnowledgeSyncReportResponse is the report endpoint's body. Run is null until
// the first pass has run on a deployment.
type KnowledgeSyncReportResponse struct {
	Run *KnowledgeReconcileRunResponse `json:"run"`
}

// KnowledgeBindingResponse is one agent → base grant, with the base's name so
// the agent settings screen can draw its checkbox list without a second call.
type KnowledgeBindingResponse struct {
	AgentID   uuid.UUID `json:"agent_id"`
	KBID      uuid.UUID `json:"kb_id"`
	KBName    string    `json:"kb_name"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
}

// KnowledgeBindingsResponse is an agent's binding set.
type KnowledgeBindingsResponse struct {
	Items []KnowledgeBindingResponse `json:"items"`
}

// SetKnowledgeBindingsRequest replaces an agent's binding set: every listed
// base is bound, everything else is unbound. Duplicates are ignored.
type SetKnowledgeBindingsRequest struct {
	KBIDs []uuid.UUID `json:"kb_ids"`
}

// KnowledgeBaseFromEntity maps one base to its response.
func KnowledgeBaseFromEntity(kb *knowledgedom.KnowledgeBase) KnowledgeBaseResponse {
	return KnowledgeBaseResponse{
		ID:              kb.ID,
		Name:            kb.Name,
		Description:     kb.Description,
		OwnerProjectID:  kb.OwnerProjectID,
		ChunkSize:       kb.ChunkSize,
		ChunkOverlap:    kb.ChunkOverlap,
		ProjectID:       kb.ProjectID,
		SyncProjectDocs: kb.SyncProjectDocs,
		DocumentCount:   kb.DocumentCount,
		ChunkCount:      kb.ChunkCount,
		CreatedAt:       kb.CreatedAt,
		UpdatedAt:       kb.UpdatedAt,
	}
}

// KnowledgeBasesFromEntities maps a list of bases to its response items.
func KnowledgeBasesFromEntities(bases []*knowledgedom.KnowledgeBase) []KnowledgeBaseResponse {
	items := make([]KnowledgeBaseResponse, 0, len(bases))
	for _, kb := range bases {
		items = append(items, KnowledgeBaseFromEntity(kb))
	}
	return items
}

// KnowledgeDocumentFromEntity maps one document to its response.
func KnowledgeDocumentFromEntity(d *knowledgedom.Document) KnowledgeDocumentResponse {
	return KnowledgeDocumentResponse{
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
		// Web sources carry their refresh schedule (task 4.6).
		LastRefreshedAt: d.LastRefreshedAt,
		NextRefreshAt:   d.NextRefreshAt,
	}
}

// KnowledgeDocumentsFromEntities maps a list of documents to its response.
func KnowledgeDocumentsFromEntities(docs []*knowledgedom.Document) []KnowledgeDocumentResponse {
	items := make([]KnowledgeDocumentResponse, 0, len(docs))
	for _, d := range docs {
		items = append(items, KnowledgeDocumentFromEntity(d))
	}
	return items
}

// KnowledgeReconcileRunFromEntity maps a reconcile pass to its response, or
// nil when no pass has run yet. The id lists behind the counts are deliberately
// not exposed: they name agents and documents the caller cannot otherwise see,
// and the counts are what the admin screen shows.
func KnowledgeReconcileRunFromEntity(run *knowledgedom.ReconcileRun) *KnowledgeReconcileRunResponse {
	if run == nil {
		return nil
	}
	return &KnowledgeReconcileRunResponse{
		ID:              run.ID,
		StartedAt:       run.StartedAt,
		FinishedAt:      run.FinishedAt,
		Status:          string(run.Status),
		OrphanBindings:  run.OrphanBindings,
		OrphanDocuments: run.OrphanDocuments,
		StaleBaseLinks:  run.StaleBaseLinks,
		Error:           run.Error,
	}
}

// KnowledgeBindingsFromEntities maps an agent's binding set to its response.
func KnowledgeBindingsFromEntities(bindings []*knowledgedom.Binding) []KnowledgeBindingResponse {
	items := make([]KnowledgeBindingResponse, 0, len(bindings))
	for _, b := range bindings {
		items = append(items, KnowledgeBindingResponse{
			AgentID:   b.AgentID,
			KBID:      b.KBID,
			KBName:    b.KBName,
			Enabled:   b.Enabled,
			CreatedAt: b.CreatedAt,
		})
	}
	return items
}
