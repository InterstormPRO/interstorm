// Package knowledge holds the knowledge-base (RAG) domain: the knowledge
// bases themselves, their documents and chunks, and which agent may search
// which base.
//
// The data lives in kb-db, a separate PostgreSQL instance reached through
// internal/platform/kbdb -- see that package's doc comment for why the split
// exists and how the read-only role is enforced.
package knowledge

import (
	"time"

	"github.com/google/uuid"
)

// DocumentStatus is the ingestion pipeline's state for one document.
type DocumentStatus string

// Document lifecycle: pending (queued) → processing (parsed, being chunked or
// embedded) → ready, or failed with Error explaining why. A re-ingest resets
// a document to pending rather than creating a second row.
const (
	DocumentPending    DocumentStatus = "pending"
	DocumentProcessing DocumentStatus = "processing"
	DocumentReady      DocumentStatus = "ready"
	DocumentFailed     DocumentStatus = "failed"
)

// SourceType records where a document came from. It decides the dedupe key
// (see the partial unique indexes in migrations-kb/000001).
type SourceType string

const (
	// SourceUpload is a file a person uploaded to the knowledge base.
	SourceUpload SourceType = "upload"
	// SourceProjectDoc is an Interstorm PRO project document, mirrored by its id in
	// source_ref (task 4.6).
	SourceProjectDoc SourceType = "project_doc"
	// SourceWeb is a page fetched by URL, mirrored by the normalised URL in
	// source_ref (task 4.6).
	SourceWeb SourceType = "web"
)

// Chunking bounds and defaults. The chunker (internal/ingest) measures
// tokens, not characters; 800/150 is the spec's target for both the chunk and
// its overlap, and the bounds keep a single chunk well under every embedding
// model's input limit.
const (
	DefaultChunkSize    = 800
	DefaultChunkOverlap = 150
	MinChunkSize        = 100
	MaxChunkSize        = 4000

	MaxNameLength        = 200
	MaxDescriptionLength = 2000
)

// KnowledgeBase is one searchable collection of documents.
type KnowledgeBase struct {
	ID uuid.UUID
	// OwnerProjectID is the project that created and manages the base; nil
	// means every project sees it. It is distinct from ProjectID, which is
	// only the source a mirrored (SyncProjectDocs) base reads from.
	OwnerProjectID *uuid.UUID
	ProjectID      *uuid.UUID
	Name           string
	Description    string
	// ChunkSize and ChunkOverlap are the chunker settings used for every
	// document in this base (tokens, see internal/ingest). Changing them does
	// not re-chunk existing documents; the UI offers "re-process" for that.
	ChunkSize    int
	ChunkOverlap int
	// SyncProjectDocs mirrors the documents of ProjectID into this base
	// (task 4.6). ProjectID is nil for a purely manual base; the schema's
	// check constraint keeps the two consistent.
	SyncProjectDocs bool
	// DocumentCount and ChunkCount are computed on read for the list view.
	// They are not part of the write path.
	DocumentCount int
	ChunkCount    int
	CreatedBy     *uuid.UUID
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// Document is one source file, page or project doc ingested into a base.
type Document struct {
	ID         uuid.UUID
	KBID       uuid.UUID
	SourceName string
	SourceType SourceType
	// SourceRef is the project document id or normalised URL; nil for an
	// upload. It is the dedupe key for everything that is not an upload.
	SourceRef *string
	SourceURL string
	// StorageKey is the object-store key of the uploaded file, empty for a
	// source that is read from elsewhere (a project doc or a web page). The
	// ingestion worker downloads through it; the upload request only has to
	// leave the bytes there and insert the row (see migrations-kb/000002).
	StorageKey string
	MIME       string
	Bytes      int64
	SHA256     string
	AddedBy    *uuid.UUID
	AddedAt    time.Time
	UpdatedAt  time.Time
	Status     DocumentStatus
	Error      string
	// ChunkCount is how many chunks the last successful ingest produced.
	ChunkCount  int
	ProcessedAt *time.Time
	// NextRefreshAt is when a web source is next re-fetched and LastRefreshedAt
	// when it last was; both are nil for sources that are never refreshed.
	NextRefreshAt   *time.Time
	LastRefreshedAt *time.Time
}

// Binding is one agent → knowledge base grant. The base's name is included
// for the agent settings UI ("Знания и данные").
type Binding struct {
	AgentID   uuid.UUID
	KBID      uuid.UUID
	KBName    string
	Enabled   bool
	CreatedAt time.Time
}

// Chunk is one indexed passage. Its embedding is never loaded into this
// struct: it is large, and nothing outside the search query needs it.
type Chunk struct {
	ID         uuid.UUID
	DocumentID uuid.UUID
	KBID       uuid.UUID
	ChunkIndex int
	Heading    string
	Content    string
	TokenCount int
	CreatedAt  time.Time
}

// SearchHit is one ranked passage returned by search, with everything the
// chat tool and the Thread's "Источники" block need to cite it.
type SearchHit struct {
	ChunkID      uuid.UUID
	DocumentID   uuid.UUID
	KBID         uuid.UUID
	KBName       string
	DocumentName string
	SourceURL    string
	ChunkIndex   int
	Heading      string
	Content      string
	// Score is 1 - cosine distance: 1 is identical, 0 is unrelated.
	Score float64
}

// KnowledgeBaseFilter narrows a list request. Zero values mean "no filter".
type KnowledgeBaseFilter struct {
	// ProjectID selects bases that mirror the project's documents.
	ProjectID *uuid.UUID
	// OwnerProjectID selects the bases a project may use: the workspace-wide
	// ones plus its own.
	OwnerProjectID *uuid.UUID
	Query          string
}

// CreateKnowledgeBaseInput is the write model for a new base. ChunkSize and
// ChunkOverlap are defaulted by the service when zero.
type CreateKnowledgeBaseInput struct {
	Name           string
	Description    string
	ProjectID      *uuid.UUID
	OwnerProjectID *uuid.UUID
	ChunkSize      int
	ChunkOverlap   int
	CreatedBy      *uuid.UUID
}

// UpdateKnowledgeBaseInput is a partial update: nil fields are left alone.
type UpdateKnowledgeBaseInput struct {
	Name         *string
	Description  *string
	ChunkSize    *int
	ChunkOverlap *int
}

// CreateDocumentInput is the write model for a queued document. The uploader
// fills it; Status always starts as pending and the worker owns every later
// transition. ID is caller-generated so the storage key can include it
// before the row exists.
type CreateDocumentInput struct {
	ID         uuid.UUID
	KBID       uuid.UUID
	SourceName string
	SourceType SourceType
	SourceRef  *string
	SourceURL  string
	MIME       string
	Bytes      int64
	SHA256     string
	StorageKey string
	AddedBy    *uuid.UUID
}

// UploadDocumentInput is one file chosen in the UI for a base. Data is the
// bytes as uploaded; storing them and queueing the row is the ingestion
// pipeline's job, so nothing here knows about buckets or storage keys.
//
// Already-in-base files are not an error: the pipeline answers "already
// there" (false from UploadDocument) and the UI says so instead of failing.
type UploadDocumentInput struct {
	KBID        uuid.UUID
	FileName    string
	ContentType string
	Data        []byte
	AddedBy     *uuid.UUID
}

// ChunkWrite is one chunk as ingestion hands it to the repository. It is the
// only type that carries an embedding: nothing outside the write path needs
// the vector, and keeping it out of Chunk stops it leaking into API responses.
type ChunkWrite struct {
	Index      int
	Heading    string
	Content    string
	TokenCount int
	Embedding  []float32
}
