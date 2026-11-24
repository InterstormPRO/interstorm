package knowledge

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Repository is the write side of kb-db: every method runs on the kb_app
// pool, which owns the schema. Query-time search has its own port and runs on
// the kb_reader pool instead, so a bug in the search path cannot write.
type Repository interface {
	ListKnowledgeBases(ctx context.Context, filter KnowledgeBaseFilter) ([]*KnowledgeBase, error)
	GetKnowledgeBase(ctx context.Context, id uuid.UUID) (*KnowledgeBase, error)
	CreateKnowledgeBase(ctx context.Context, in CreateKnowledgeBaseInput) (*KnowledgeBase, error)
	UpdateKnowledgeBase(ctx context.Context, id uuid.UUID, in UpdateKnowledgeBaseInput) (*KnowledgeBase, error)
	// DeleteKnowledgeBase removes the base and, by ON DELETE CASCADE, its
	// documents, chunks and bindings.
	DeleteKnowledgeBase(ctx context.Context, id uuid.UUID) error

	ListDocuments(ctx context.Context, kbID uuid.UUID) ([]*Document, error)

	// Document lifecycle (task 4.3). Uploads go through FindDocumentBySHA /
	// CreateDocument and the ingestion worker through ClaimPendingDocument /
	// ReplaceDocumentChunks / FailDocument; GetDocument, RequeueDocument and
	// DeleteDocument serve the management UI. Every write here runs on the
	// kb_app pool.
	GetDocument(ctx context.Context, id uuid.UUID) (*Document, error)
	// FindDocumentBySHA returns the upload in this base whose content hashes
	// to sha256, or ErrNotFound. It is the pre-flight half of the sha256
	// no-op; CreateDocument enforces the same rule under the unique index.
	FindDocumentBySHA(ctx context.Context, kbID uuid.UUID, sha256 string) (*Document, error)
	// CreateDocument queues a document as pending. A second row for the same
	// (base, sha256) is refused with ErrDuplicateDocument rather than added:
	// re-uploading an unchanged file must not produce a second copy, no
	// matter how closely the two requests race.
	CreateDocument(ctx context.Context, in CreateDocumentInput) (*Document, error)
	// ClaimPendingDocument atomically moves one pending row to processing and
	// returns it, or returns nil when the queue is empty. Concurrent workers
	// are safe: the candidate is selected FOR UPDATE SKIP LOCKED. A row stuck
	// in processing for longer than staleAfter (a worker that died mid-document)
	// is reclaimed, so nothing is lost without a manual requeue.
	ClaimPendingDocument(ctx context.Context, staleAfter time.Duration) (*Document, error)
	// ReplaceDocumentChunks makes chunks the document's complete chunk set:
	// old chunks are deleted and the new ones inserted in one transaction
	// that also flips the status to ready. A crash therefore leaves the
	// previous chunks and status untouched (the spec's WAL-safe re-ingest),
	// never a half-replaced document.
	ReplaceDocumentChunks(ctx context.Context, documentID uuid.UUID, mime string, chunks []ChunkWrite) error
	// FailDocument records why an ingest failed and moves the row to failed.
	// ErrNotFound means the document or its base was deleted while the
	// worker was running, which is not an error worth reporting.
	FailDocument(ctx context.Context, id uuid.UUID, reason string) error
	// RequeueDocument puts a document back on the queue (the UI's "re-process"
	// button, and how a failed upload is retried). A document that is already
	// processing is left alone: the running worker owns it.
	RequeueDocument(ctx context.Context, id uuid.UUID) error
	// DeleteDocument removes a document and, by ON DELETE CASCADE, its
	// chunks. The stored source object is left to the caller, which knows the
	// bucket.
	DeleteDocument(ctx context.Context, id uuid.UUID) error

	// ListAgentBindings returns every base the agent is bound to, enabled or
	// not, with names for the UI.
	ListAgentBindings(ctx context.Context, agentID uuid.UUID) ([]*Binding, error)
	// ReplaceAgentBindings makes kbIDs the agent's exact binding set: existing
	// bindings are kept, new ones added, and anything not listed is removed.
	ReplaceAgentBindings(ctx context.Context, agentID uuid.UUID, kbIDs []uuid.UUID) error
	// DeleteAgentBindings drops every binding of a deleted agent. It is
	// idempotent and never reports "not found": calling it twice, or for an
	// agent that never had a binding, succeeds.
	DeleteAgentBindings(ctx context.Context, agentID uuid.UUID) error
	// BoundKnowledgeBaseIDs lists the enabled bases an agent may search.
	BoundKnowledgeBaseIDs(ctx context.Context, agentID uuid.UUID) ([]uuid.UUID, error)

	// --- Synchronisation (task 4.6) ---------------------------------------
	//
	// These serve the two periodic jobs: mirroring a project's documents and
	// refreshing web sources, plus the reconcile pass over the missing
	// foreign key between this database and the main one.

	// SetSyncSettings stores a base's project mirror switch. The project and
	// the switch are written together: the schema refuses a mirror with no
	// project.
	SetSyncSettings(ctx context.Context, id uuid.UUID, in SyncSettingsInput) (*KnowledgeBase, error)
	// ListSyncBases returns the bases that mirror a project's documents.
	ListSyncBases(ctx context.Context) ([]*KnowledgeBase, error)
	// FindDocumentBySource returns the row this (base, source type, ref)
	// already has, or ErrNotFound. It is the read half of the upsert: the
	// caller needs the row's id to build the storage key before writing.
	FindDocumentBySource(ctx context.Context, kbID uuid.UUID, sourceType SourceType, sourceRef string) (*Document, error)
	// UpsertSourceDocument inserts the row for a source, or updates the one
	// already there and puts it back on the queue when the content changed.
	// An unchanged source is a no-op (false), so a periodic mirror pass does
	// not re-embed everything every minute.
	UpsertSourceDocument(ctx context.Context, in CreateDocumentInput) (*Document, bool, error)
	// DeleteDocumentBySource removes the row of a source that no longer
	// exists upstream (its project document was deleted). Chunks follow by
	// ON DELETE CASCADE; ErrNotFound when there was nothing to delete.
	DeleteDocumentBySource(ctx context.Context, kbID uuid.UUID, sourceType SourceType, sourceRef string) error
	// ListDocumentsByType returns every document of one non-upload source
	// type across all bases — what the reconcile pass walks.
	ListDocumentsByType(ctx context.Context, sourceType SourceType) ([]*Document, error)
	// DueWebDocuments returns up to limit web sources whose refresh is due.
	DueWebDocuments(ctx context.Context, now time.Time, limit int) ([]*Document, error)
	// MarkWebRefreshed records a refresh attempt and when the next one is due.
	// It runs whether or not the text changed: an unchanged page still had to
	// be fetched to know that.
	MarkWebRefreshed(ctx context.Context, id uuid.UUID, nextRefreshAt time.Time) error
	// ListBindingAgentIDs returns the distinct agents that hold a binding.
	ListBindingAgentIDs(ctx context.Context) ([]uuid.UUID, error)
	// DeleteBindingsOfAgents drops every binding of the given agents (the
	// ones the main database no longer has) and reports how many rows went.
	DeleteBindingsOfAgents(ctx context.Context, agentIDs []uuid.UUID) (int, error)
	// StartReconcileRun opens a report row for a pass to fill in; it also
	// prunes runs older than the retention window.
	StartReconcileRun(ctx context.Context) (*ReconcileRun, error)
	// FinishReconcileRun closes a run with its counts or its error.
	FinishReconcileRun(ctx context.Context, run *ReconcileRun) error
	// LatestReconcileRun returns the newest pass, or nil when none ran yet.
	LatestReconcileRun(ctx context.Context) (*ReconcileRun, error)
}

// Service is the knowledge-base application service: validation and the rules
// that are not expressible in SQL, with the repository kept unaware of them.
type Service interface {
	List(ctx context.Context, filter KnowledgeBaseFilter) ([]*KnowledgeBase, error)
	Get(ctx context.Context, id uuid.UUID) (*KnowledgeBase, error)
	Create(ctx context.Context, in CreateKnowledgeBaseInput) (*KnowledgeBase, error)
	Update(ctx context.Context, id uuid.UUID, in UpdateKnowledgeBaseInput) (*KnowledgeBase, error)
	Delete(ctx context.Context, id uuid.UUID) error
	ListDocuments(ctx context.Context, kbID uuid.UUID) ([]*Document, error)
	// UploadDocument stores a file and queues it for ingestion. The bool is
	// false when the base already holds this content (same sha256), which the
	// UI reports as "already there" rather than as a failure.
	UploadDocument(ctx context.Context, in UploadDocumentInput) (*Document, bool, error)
	// ReprocessDocument puts a document back on the queue — the UI's
	// "re-process" button, and how a base's changed chunking settings are
	// applied to the documents already in it.
	ReprocessDocument(ctx context.Context, kbID, docID uuid.UUID) (*Document, error)
	// DeleteDocument removes a document, its chunks and the stored source
	// object. A document that belongs to another base is ErrNotFound, so a
	// mixed-up path cannot delete across bases.
	DeleteDocument(ctx context.Context, kbID, docID uuid.UUID) error

	Bindings(ctx context.Context, agentID uuid.UUID) ([]*Binding, error)
	SetBindings(ctx context.Context, agentID uuid.UUID, kbIDs []uuid.UUID) ([]*Binding, error)
	// DeleteAgentBindings is what the agent service calls when an agent is
	// deleted. See the repository method's doc comment.
	DeleteAgentBindings(ctx context.Context, agentID uuid.UUID) error

	// SaveSyncSettings stores a base's project mirror switch (task 4.6).
	SaveSyncSettings(ctx context.Context, id uuid.UUID, in SyncSettingsInput) (*KnowledgeBase, error)
	// AddLink fetches a page and queues its text as a source of the base. The
	// bool is false when the page's text is already there unchanged.
	AddLink(ctx context.Context, kbID uuid.UUID, url string, addedBy *uuid.UUID) (*Document, bool, error)
	// SyncReport returns the last reconcile pass, or nil when none ran yet.
	SyncReport(ctx context.Context) (*ReconcileRun, error)
	// RunReconcile runs one reconcile pass now (the admin screen's button).
	RunReconcile(ctx context.Context) (*ReconcileRun, error)
}

// BindingCleaner is the one-method view of the service the agent service
// depends on, so that package does not have to import the whole Service
// (and its tests' fakes stay one method long).
type BindingCleaner interface {
	DeleteAgentBindings(ctx context.Context, agentID uuid.UUID) error
}
