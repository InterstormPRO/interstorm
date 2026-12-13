// Package knowledgesvc implements the knowledge-base application service:
// validation and defaults on top of knowledgedom.Repository. Everything that
// touches kb-db goes through the repository; nothing here knows about SQL,
// pgvector or the two pools.
package knowledgesvc

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	knowledgedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/knowledge"
	"github.com/InterstormPRO/interstorm/services/api/internal/ingest"
)

// Service is the concrete knowledgedom.Service.
type Service struct {
	repo knowledgedom.Repository
	// ingest is the document pipeline; store/bucket are the one storage call
	// deleting a document needs (removing the copy it was ingested from).
	// Both are attached by WithIngestion, and stay nil in tests that only
	// exercise validation.
	ingest Ingester
	store  ObjectStore
	bucket string
	// docSource, fetcher and refreshInterval are the mirror passes' (task
	// 4.6) dependencies, attached by WithSync. They stay nil where the
	// deployment has no fetcher, which the mirror endpoints report as
	// ErrDisabled.
	docSource       knowledgedom.DocumentSource
	fetcher         knowledgedom.PageFetcher
	refreshInterval time.Duration
	// now is the clock the refresh schedule is computed from; tests replace
	// it so they need not wait for wall-clock time.
	now func() time.Time
}

// Ingester is the ingestion pipeline as the service uses it:
// *ingest.Pipeline in production, a fake in tests.
type Ingester interface {
	AddUpload(ctx context.Context, in ingest.UploadInput) (*knowledgedom.Document, bool, error)
	AddSource(ctx context.Context, in ingest.SourceInput) (*knowledgedom.Document, bool, error)
}

// ObjectStore is the storage.Client subset document deletion needs. The
// upload path never touches it — the pipeline owns that — so deleting a
// document's source object is the only storage call here.
type ObjectStore interface {
	DeleteObject(ctx context.Context, bucket, key string) error
}

// New returns a knowledge-base service backed by repo.
func New(repo knowledgedom.Repository) *Service {
	return &Service{repo: repo, now: time.Now}
}

// WithIngestion attaches the ingestion pipeline and the object store deletes
// go through. Without it the management endpoints still list and edit bases,
// but upload/re-process/delete answer ErrDisabled — the honest answer for a
// deployment that has kb-db but no worker.
func (s *Service) WithIngestion(p Ingester, store ObjectStore, bucket string) *Service {
	s.ingest, s.store, s.bucket = p, store, bucket
	return s
}

// compile-time assertion that this type implements the domain port.
var _ knowledgedom.Service = (*Service)(nil)

// List returns the bases matching filter.
func (s *Service) List(ctx context.Context, filter knowledgedom.KnowledgeBaseFilter) ([]*knowledgedom.KnowledgeBase, error) {
	return s.repo.ListKnowledgeBases(ctx, filter)
}

// Get returns one base.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (*knowledgedom.KnowledgeBase, error) {
	return s.repo.GetKnowledgeBase(ctx, id)
}

// Create validates and stores a new base. Name uniqueness is left to the
// database's case-insensitive index, so two concurrent creates cannot both
// succeed.
func (s *Service) Create(ctx context.Context, in knowledgedom.CreateKnowledgeBaseInput) (*knowledgedom.KnowledgeBase, error) {
	name, err := validateName(in.Name)
	if err != nil {
		return nil, err
	}
	if err := validateDescription(in.Description); err != nil {
		return nil, err
	}

	chunkSize := in.ChunkSize
	if chunkSize == 0 {
		chunkSize = knowledgedom.DefaultChunkSize
	}
	overlap := in.ChunkOverlap
	if in.ChunkSize == 0 && in.ChunkOverlap == 0 {
		overlap = knowledgedom.DefaultChunkOverlap
	}
	if err := validateChunking(chunkSize, overlap); err != nil {
		return nil, err
	}

	in.Name = name
	in.ChunkSize = chunkSize
	in.ChunkOverlap = overlap
	return s.repo.CreateKnowledgeBase(ctx, in)
}

// Update applies the non-nil fields of in. The chunking pair is validated as
// a pair: changing only the size can leave the stored overlap invalid, so the
// effective values are checked together.
func (s *Service) Update(ctx context.Context, id uuid.UUID, in knowledgedom.UpdateKnowledgeBaseInput) (*knowledgedom.KnowledgeBase, error) {
	if in.Name != nil {
		name, err := validateName(*in.Name)
		if err != nil {
			return nil, err
		}
		in.Name = &name
	}
	if in.Description != nil {
		if err := validateDescription(*in.Description); err != nil {
			return nil, err
		}
	}
	if in.ChunkSize != nil || in.ChunkOverlap != nil {
		current, err := s.repo.GetKnowledgeBase(ctx, id)
		if err != nil {
			return nil, err
		}
		size, overlap := current.ChunkSize, current.ChunkOverlap
		if in.ChunkSize != nil {
			size = *in.ChunkSize
		}
		if in.ChunkOverlap != nil {
			overlap = *in.ChunkOverlap
		}
		if err := validateChunking(size, overlap); err != nil {
			return nil, err
		}
	}
	return s.repo.UpdateKnowledgeBase(ctx, id, in)
}

// Delete removes a base and everything in it.
func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	return s.repo.DeleteKnowledgeBase(ctx, id)
}

// ListDocuments returns a base's documents; an unknown base is ErrNotFound
// rather than an empty list, so the UI can distinguish the two.
func (s *Service) ListDocuments(ctx context.Context, kbID uuid.UUID) ([]*knowledgedom.Document, error) {
	if _, err := s.repo.GetKnowledgeBase(ctx, kbID); err != nil {
		return nil, err
	}
	return s.repo.ListDocuments(ctx, kbID)
}

// UploadDocument stores a file and queues it for ingestion. All the rules
// that make an upload acceptable — empty, too large, unsupported format,
// already in this base by sha256 — live in the pipeline, which is also what
// the ingestion worker reads back, so this method only guards the wiring.
func (s *Service) UploadDocument(ctx context.Context, in knowledgedom.UploadDocumentInput) (*knowledgedom.Document, bool, error) {
	if s.ingest == nil {
		return nil, false, knowledgedom.ErrDisabled
	}
	return s.ingest.AddUpload(ctx, ingest.UploadInput{
		KBID:        in.KBID,
		FileName:    in.FileName,
		ContentType: in.ContentType,
		Data:        in.Data,
		AddedBy:     in.AddedBy,
	})
}

// ReprocessDocument re-queues a document and returns its new state. The
// document must belong to kbID: the URL carries both ids, and a mismatch
// would otherwise let one base's page re-process another's document.
func (s *Service) ReprocessDocument(ctx context.Context, kbID, docID uuid.UUID) (*knowledgedom.Document, error) {
	if _, err := s.documentIn(ctx, kbID, docID); err != nil {
		return nil, err
	}
	if err := s.repo.RequeueDocument(ctx, docID); err != nil {
		return nil, err
	}
	return s.repo.GetDocument(ctx, docID)
}

// DeleteDocument removes the row (chunks cascade) and then the stored source
// object. The object is deleted after the row on purpose: an orphaned object
// is a harmless leak, a row pointing at a missing object would fail every
// re-process. Only a source that was stored here has one — an upload's bytes,
// or the normalised text a project document or web page was ingested from.
// The mirror passes remove theirs the same way.
func (s *Service) DeleteDocument(ctx context.Context, kbID, docID uuid.UUID) error {
	doc, err := s.documentIn(ctx, kbID, docID)
	if err != nil {
		return err
	}
	if err := s.repo.DeleteDocument(ctx, docID); err != nil {
		return err
	}
	if doc.StorageKey != "" && s.store != nil {
		// A failure here leaves the bytes behind with no row referencing
		// them; the delete itself has already succeeded and must not be
		// reported as failed because garbage collection missed a step.
		_ = s.store.DeleteObject(ctx, s.bucket, doc.StorageKey)
	}
	return nil
}

// documentIn loads a document and insists it belongs to kbID.
func (s *Service) documentIn(ctx context.Context, kbID, docID uuid.UUID) (*knowledgedom.Document, error) {
	doc, err := s.repo.GetDocument(ctx, docID)
	if err != nil {
		return nil, err
	}
	if doc.KBID != kbID {
		return nil, fmt.Errorf("%w: document %s is not in knowledge base %s", knowledgedom.ErrNotFound, docID, kbID)
	}
	return doc, nil
}

// Bindings returns an agent's knowledge-base bindings.
func (s *Service) Bindings(ctx context.Context, agentID uuid.UUID) ([]*knowledgedom.Binding, error) {
	return s.repo.ListAgentBindings(ctx, agentID)
}

// SetBindings replaces an agent's binding set, ignoring duplicate ids.
func (s *Service) SetBindings(ctx context.Context, agentID uuid.UUID, kbIDs []uuid.UUID) ([]*knowledgedom.Binding, error) {
	unique := make([]uuid.UUID, 0, len(kbIDs))
	seen := make(map[uuid.UUID]struct{}, len(kbIDs))
	for _, id := range kbIDs {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	if err := s.repo.ReplaceAgentBindings(ctx, agentID, unique); err != nil {
		return nil, err
	}
	return s.repo.ListAgentBindings(ctx, agentID)
}

// DeleteAgentBindings drops the bindings of a deleted agent.
func (s *Service) DeleteAgentBindings(ctx context.Context, agentID uuid.UUID) error {
	return s.repo.DeleteAgentBindings(ctx, agentID)
}

func validateName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || len([]rune(name)) > knowledgedom.MaxNameLength {
		return "", knowledgedom.ErrNameRequired
	}
	return name, nil
}

func validateDescription(description string) error {
	if len([]rune(description)) > knowledgedom.MaxDescriptionLength {
		return knowledgedom.ErrDescriptionTooLong
	}
	return nil
}

func validateChunking(size, overlap int) error {
	if size < knowledgedom.MinChunkSize || size > knowledgedom.MaxChunkSize || overlap < 0 || overlap >= size {
		return fmt.Errorf("%w (size=%d, overlap=%d)", knowledgedom.ErrInvalidChunking, size, overlap)
	}
	return nil
}
