package knowledgesvc

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	knowledgedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/knowledge"
	"github.com/InterstormPRO/interstorm/services/api/internal/ingest"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/kbdb/kbdbtest"
	pgRepo "github.com/InterstormPRO/interstorm/services/api/internal/repository/postgres"
	"github.com/InterstormPRO/interstorm/services/api/internal/service/rag"
)

// These tests run the management service against a disposable kb-db with the
// real ingestion pipeline and a real (fake-provider) embedder, so they cover
// the customer's acceptance path end to end: a file uploaded through the API
// surface becomes a ready document, a bound agent finds it through the
// kb_reader search, and an unbound one does not.

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// memStore is the object store subset ingestion needs, kept in memory.
type memStore struct {
	objects map[string][]byte
}

func newMemStore() *memStore {
	return &memStore{objects: map[string][]byte{}}
}

func (s *memStore) PutObject(_ context.Context, _, key, _ string, data []byte) error {
	s.objects[key] = append([]byte(nil), data...)
	return nil
}

func (s *memStore) GetObject(_ context.Context, _, key string, maxBytes int64) ([]byte, error) {
	data, ok := s.objects[key]
	if !ok {
		return nil, errors.New("memstore: object not found")
	}
	if int64(len(data)) > maxBytes {
		return nil, errors.New("memstore: object larger than the requested limit")
	}
	return data, nil
}

func (s *memStore) DeleteObject(_ context.Context, _, key string) error {
	delete(s.objects, key)
	return nil
}

// fixedEmbedder answers every text with the same basis vector: ranking is not
// what these tests check, being searchable is.
type fixedEmbedder struct {
	vector []float32
	calls  int
}

func (f *fixedEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	f.calls++
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = f.vector
	}
	return out, nil
}

func basisVector(i int) []float32 {
	v := make([]float32, kbdbtest.Dimension)
	v[i] = 1
	return v
}

type harness struct {
	svc      *Service
	repo     *pgRepo.KnowledgeRepository
	store    *memStore
	pipeline *ingest.Pipeline
	reader   knowledgedom.Reader
	embedder *fixedEmbedder
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	db := kbdbtest.New(t)
	repo := pgRepo.NewKnowledgeRepository(db.App)
	store := newMemStore()
	embedder := &fixedEmbedder{vector: basisVector(0)}
	pipeline := ingest.NewPipeline(repo, embedder, store, "kb-test", quietLogger())
	return &harness{
		svc:      New(repo).WithIngestion(pipeline, store, "kb-test"),
		repo:     repo,
		store:    store,
		pipeline: pipeline,
		reader:   pgRepo.NewKnowledgeReader(db.Reader),
		embedder: embedder,
	}
}

func (h *harness) base(t *testing.T, name string) uuid.UUID {
	t.Helper()
	kb, err := h.svc.Create(context.Background(), knowledgedom.CreateKnowledgeBaseInput{
		Name: name + "-" + uuid.NewString()[:8],
	})
	if err != nil {
		t.Fatalf("create base: %v", err)
	}
	return kb.ID
}

// upload stores a markdown file and returns the queued document.
func (h *harness) upload(t *testing.T, kbID uuid.UUID, name, text string) (*knowledgedom.Document, bool) {
	t.Helper()
	doc, queued, err := h.svc.UploadDocument(context.Background(), knowledgedom.UploadDocumentInput{
		KBID:        kbID,
		FileName:    name,
		ContentType: "text/markdown",
		Data:        []byte(text),
	})
	if err != nil {
		t.Fatalf("upload %s: %v", name, err)
	}
	return doc, queued
}

// drain runs the worker's two steps until the queue is empty.
func (h *harness) drain(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	for {
		doc, err := h.repo.ClaimPendingDocument(ctx, time.Hour)
		if err != nil {
			t.Fatalf("claim: %v", err)
		}
		if doc == nil {
			return
		}
		if err := h.pipeline.Process(ctx, doc); err != nil {
			t.Fatalf("process %s: %v", doc.ID, err)
		}
	}
}

func TestUpload_DedupesAndBecomesSearchable(t *testing.T) {
	h := newHarness(t)
	kBID := h.base(t, "Handbook")
	const text = "# Install\n\nRun make install to build the API.\n"

	doc, queued := h.upload(t, kBID, "guide.md", text)
	if !queued || doc.Status != knowledgedom.DocumentPending {
		t.Fatalf("first upload = queued %v, status %q; want queued pending", queued, doc.Status)
	}

	// The same bytes again are the same document, not a second copy: the spec's
	// sha256 no-op, and the UI's "already there" answer.
	again, queuedAgain := h.upload(t, kBID, "guide-copy.md", text)
	if queuedAgain {
		t.Fatal("re-uploading identical content queued a second ingest")
	}
	if again.ID != doc.ID {
		t.Fatalf("re-upload produced document %s, want the existing %s", again.ID, doc.ID)
	}

	h.drain(t)

	docs, err := h.svc.ListDocuments(context.Background(), kBID)
	if err != nil {
		t.Fatalf("list documents: %v", err)
	}
	if len(docs) != 1 || docs[0].Status != knowledgedom.DocumentReady || docs[0].ChunkCount == 0 {
		t.Fatalf("after ingest = %+v, want one ready document with chunks", docs)
	}

	// The acceptance criterion: a bound agent finds it, an unbound one sees
	// nothing at all (and, with no binding, not even an embedding call).
	search := rag.New(h.reader, h.embedder, quietLogger())
	bound := uuid.New()
	if _, err := h.svc.SetBindings(context.Background(), bound, []uuid.UUID{kBID}); err != nil {
		t.Fatalf("bind: %v", err)
	}
	hits, err := search.Search(context.Background(), rag.SearchInput{AgentID: bound, Query: "how do I install"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(hits) == 0 || hits[0].SourceName != "guide.md" || hits[0].KBName == "" {
		t.Fatalf("bound agent found %+v", hits)
	}

	unboundHits, err := search.Search(context.Background(), rag.SearchInput{AgentID: uuid.New(), Query: "how do I install"})
	if err != nil {
		t.Fatalf("unbound search: %v", err)
	}
	if len(unboundHits) != 0 {
		t.Fatalf("an unbound agent found %d fragments", len(unboundHits))
	}
}

func TestReprocess_RequeuesFailedDocument(t *testing.T) {
	h := newHarness(t)
	kBID := h.base(t, "Handbook")
	doc, _ := h.upload(t, kBID, "notes.md", "plain text")

	// A failure the worker recorded — a provider outage, say — is what the
	// "re-process" button exists for.
	if err := h.repo.FailDocument(context.Background(), doc.ID, "provider unavailable"); err != nil {
		t.Fatalf("fail document: %v", err)
	}
	requeued, err := h.svc.ReprocessDocument(context.Background(), kBID, doc.ID)
	if err != nil {
		t.Fatalf("reprocess: %v", err)
	}
	if requeued.Status != knowledgedom.DocumentPending || requeued.Error != "" {
		t.Fatalf("reprocessed document = %+v, want pending with no error", requeued)
	}

	h.drain(t)
	docs, err := h.svc.ListDocuments(context.Background(), kBID)
	if err != nil || len(docs) != 1 || docs[0].Status != knowledgedom.DocumentReady {
		t.Fatalf("after re-ingest = %+v, %v", docs, err)
	}
}

func TestDocumentOperations_StayInsideTheirBase(t *testing.T) {
	h := newHarness(t)
	first := h.base(t, "One")
	second := h.base(t, "Two")
	doc, _ := h.upload(t, first, "notes.md", "content")

	// Both ids come from the URL, so a mixed-up path must not re-process or
	// delete across bases.
	if _, err := h.svc.ReprocessDocument(context.Background(), second, doc.ID); !errors.Is(err, knowledgedom.ErrNotFound) {
		t.Fatalf("reprocess through the wrong base = %v, want ErrNotFound", err)
	}
	if err := h.svc.DeleteDocument(context.Background(), second, doc.ID); !errors.Is(err, knowledgedom.ErrNotFound) {
		t.Fatalf("delete through the wrong base = %v, want ErrNotFound", err)
	}
	docs, err := h.svc.ListDocuments(context.Background(), first)
	if err != nil || len(docs) != 1 {
		t.Fatalf("a cross-base call changed the document: %+v, %v", docs, err)
	}

	// Deleting in the right base removes the row and the stored source.
	key := doc.StorageKey
	if key == "" {
		t.Fatalf("uploaded document %s has no storage key", doc.ID)
	}
	before := len(h.store.objects)
	if err := h.svc.DeleteDocument(context.Background(), first, doc.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if len(h.store.objects) != before-1 {
		t.Fatalf("stored objects = %d, want one fewer", len(h.store.objects))
	}
	if _, ok := h.store.objects[key]; ok {
		t.Fatalf("object %s survived the delete", key)
	}
}

func TestUpload_WithoutIngestionIsDisabled(t *testing.T) {
	h := newHarness(t)
	kBID := h.base(t, "Handbook")

	// A deployment that wired kb-db but no pipeline must say "off" rather
	// than queue documents nothing will ever process.
	bare := New(h.repo)
	_, _, err := bare.UploadDocument(context.Background(), knowledgedom.UploadDocumentInput{
		KBID:     kBID,
		FileName: "notes.md",
		Data:     []byte("content"),
	})
	if !errors.Is(err, knowledgedom.ErrDisabled) {
		t.Fatalf("upload without a pipeline = %v, want ErrDisabled", err)
	}
}
