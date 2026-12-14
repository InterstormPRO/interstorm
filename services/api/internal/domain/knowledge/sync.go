package knowledge

// Task 4.6, synchronisation: the knowledge base mirrors things that live
// elsewhere — a project's documents in the main database, a page on the open
// web — and periodically checks that its own tables still describe them. The
// types here are the vocabulary of that work: the ports it reads through and
// the report it leaves behind.

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// SyncSettingsInput switches a base's project mirror on or off. A base that
// mirrors documents needs a project; the pair is validated together, because
// the schema's check constraint only sees what is written.
type SyncSettingsInput struct {
	ProjectID       *uuid.UUID
	SyncProjectDocs bool
}

// ProjectDocument is one project document as the mirror reads it from the main
// database: what it is called, its plain text (doc.ContentText, one block per
// line) and when it last changed. Text is already flattened there so this
// package never parses BlockNote.
type ProjectDocument struct {
	ID        uuid.UUID
	Title     string
	Text      string
	UpdatedAt time.Time
}

// DocumentSource is the main database narrowed to the three questions
// synchronisation asks. It is deliberately not the whole document repository:
// the two databases have separate lifetimes, and a sync job that could write
// to the main database would be a much larger blast radius than one that only
// reads it.
type DocumentSource interface {
	// ListProjectDocuments returns the project's non-deleted documents.
	ListProjectDocuments(ctx context.Context, projectID uuid.UUID) ([]ProjectDocument, error)
	// ProjectExists answers whether a base's mirrored project is still there.
	ProjectExists(ctx context.Context, id uuid.UUID) (bool, error)
	// ExistingAgentIDs filters ids down to the agents that exist, so the
	// reconcile job can find bindings left behind by a deleted agent.
	ExistingAgentIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]bool, error)
}

// Page is one fetched web source after the HTML has been reduced to text.
type Page struct {
	// URL is the address the page was finally read from: redirects are
	// followed, and the final address is what the source is deduplicated by.
	URL   string
	Title string
	Text  string
}

// PageFetcher fetches a web page and returns its text. The implementation owns
// the safety rules — scheme, size, time and which addresses may be reached —
// so a caller only has to supply the URL.
type PageFetcher interface {
	Fetch(ctx context.Context, url string) (Page, error)
}

// ReconcileStatus is the state of one reconcile pass.
type ReconcileStatus string

// Reconcile run states. A run is created running and closed as ok or failed,
// so a process that dies mid-pass leaves a row that says so instead of a
// silently missing report.
const (
	ReconcileRunning ReconcileStatus = "running"
	ReconcileOK      ReconcileStatus = "ok"
	ReconcileFailed  ReconcileStatus = "failed"
)

// ReconcileRun is the report of one pass over the two databases. Counts are
// what the admin screen shows; Detail keeps the ids, so a row the job removed
// can still be explained after the fact.
type ReconcileRun struct {
	ID         uuid.UUID
	StartedAt  time.Time
	FinishedAt *time.Time
	Status     ReconcileStatus
	// OrphanBindings counts agent_kb_bindings rows whose agent no longer
	// exists in the main database; they are deleted by the pass.
	OrphanBindings int
	// OrphanDocuments counts project-document mirrors whose source document
	// (or whose project) is gone; they are deleted, chunks and all.
	OrphanDocuments int
	// StaleBaseLinks counts bases still pointing at a deleted project; their
	// project link and mirror switch are cleared.
	StaleBaseLinks int
	Detail         ReconcileDetail
	Error          string
}

// ReconcileDetail is the id list behind a run's counts.
type ReconcileDetail struct {
	AgentIDs         []uuid.UUID `json:"agent_ids,omitempty"`
	DocumentIDs      []uuid.UUID `json:"document_ids,omitempty"`
	KnowledgeBaseIDs []uuid.UUID `json:"knowledge_base_ids,omitempty"`
}

// HasFindings reports whether a run changed anything, which is what decides
// whether it is worth a log line at warning level.
func (r *ReconcileRun) HasFindings() bool {
	return r.OrphanBindings > 0 || r.OrphanDocuments > 0 || r.StaleBaseLinks > 0
}
