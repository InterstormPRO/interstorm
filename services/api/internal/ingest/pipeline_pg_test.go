package ingest

// Integration tests for the ingestion pipeline. They need a disposable
// PostgreSQL with pgvector (see kbdbtest): INTERSTORM_TEST_KB_PG_DSN is the
// superuser DSN, and the helper creates and drops a database per test.
//
// The tests live in package ingest rather than ingest_test so they can reuse
// the synthetic PDF/DOCX builders from the parser tests instead of checking in
// binary fixtures.

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	knowledgedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/knowledge"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/kbdb/kbdbtest"
	pgRepo "github.com/InterstormPRO/interstorm/services/api/internal/repository/postgres"
)

func TestPipelineIngestsPDFAndMarkdown(t *testing.T) {
	repo, pipeline := newPipelineHarness(t, 120, 30)
	store := repo.store
	ctx := context.Background()

	pdf := buildPDF([]string{
		"Page one introduces the knowledge base. It explains why the vector store is separate.",
		"Page two describes ingestion. Uploads become pending documents and a worker parses them.",
		"Page three covers chunking. Paragraph boundaries are preferred over sentence boundaries.",
		"Page four explains embeddings. Every chunk is embedded in batches of sixty four.",
		"Page five summarises retrieval. Search runs under the read-only role.",
	})

	doc, created, err := pipeline.AddUpload(ctx, UploadInput{
		KBID:        repo.kbID,
		FileName:    "handbook.pdf",
		ContentType: "application/pdf",
		Data:        pdf,
	})
	if err != nil {
		t.Fatalf("upload pdf: %v", err)
	}
	if !created {
		t.Fatal("the first upload of a file must queue a document")
	}
	if doc.Status != knowledgedom.DocumentPending {
		t.Fatalf("new document status = %q, want pending", doc.Status)
	}
	if doc.StorageKey == "" || doc.SHA256 == "" {
		t.Fatalf("document was stored without a key or hash: %+v", doc)
	}
	if _, ok := store.object(doc.StorageKey); !ok {
		t.Fatalf("upload did not reach the object store: %v", store.keys())
	}

	ingestOne(t, repo, pipeline, doc)

	ready, err := repo.GetDocument(ctx, doc.ID)
	if err != nil {
		t.Fatalf("get pdf document: %v", err)
	}
	if ready.Status != knowledgedom.DocumentReady {
		t.Fatalf("pdf status = %q (%s), want ready", ready.Status, ready.Error)
	}
	if ready.ChunkCount == 0 || ready.ProcessedAt == nil {
		t.Fatalf("ready document has chunk_count=%d processed_at=%v", ready.ChunkCount, ready.ProcessedAt)
	}
	if ready.MIME != "application/pdf" {
		t.Fatalf("mime = %q, want the sniffed application/pdf", ready.MIME)
	}
	chunkKinds := assertChunks(t, repo, ready)
	if chunkKinds == 0 {
		t.Fatal("pdf produced no chunks")
	}

	// A Markdown file in the same base, with headings so the citation has a
	// section name to show.
	markdown := []byte("# Installation\n\n" +
		"Install the server on a supported host. Configure the database connection first.\n\n" +
		"## Upgrades\n\n" +
		"Upgrade by pulling the new images and restarting the stack in place.\n")
	md, created, err := pipeline.AddUpload(ctx, UploadInput{
		KBID:        repo.kbID,
		FileName:    "guide.md",
		ContentType: "text/markdown",
		Data:        markdown,
	})
	if err != nil || !created {
		t.Fatalf("upload markdown: created=%v err=%v", created, err)
	}
	ingestOne(t, repo, pipeline, md)

	mdReady, err := repo.GetDocument(ctx, md.ID)
	if err != nil || mdReady.Status != knowledgedom.DocumentReady {
		t.Fatalf("markdown status = %+v, %v", mdReady, err)
	}
	var headings []string
	if err := repo.app.SelectContext(ctx, &headings, `
		SELECT DISTINCT heading FROM kb_chunks WHERE document_id = $1 AND heading <> ''`, md.ID); err != nil {
		t.Fatalf("read headings: %v", err)
	}
	if len(headings) == 0 {
		t.Fatal("markdown chunks lost their headings")
	}

	// Re-uploading the same bytes is the spec's no-op: the same document is
	// returned, no second row is created, nothing is re-queued and the chunk
	// set is untouched.
	before := countRows(t, repo, "kb_documents")
	chunkCount := ready.ChunkCount
	again, created, err := pipeline.AddUpload(ctx, UploadInput{
		KBID:        repo.kbID,
		FileName:    "handbook-renamed.pdf",
		ContentType: "application/pdf",
		Data:        pdf,
	})
	if err != nil {
		t.Fatalf("re-upload: %v", err)
	}
	if created {
		t.Fatal("re-uploading identical content must be a no-op")
	}
	if again.ID != doc.ID {
		t.Fatalf("re-upload returned document %s, want the original %s", again.ID, doc.ID)
	}
	if after := countRows(t, repo, "kb_documents"); after != before {
		t.Fatalf("re-upload changed the document count: %d → %d", before, after)
	}
	if got := countChunks(t, repo, doc.ID); got != chunkCount {
		t.Fatalf("re-upload changed the chunk count: %d → %d", chunkCount, got)
	}

	// Unsupported input is rejected before anything is stored.
	if _, _, err := pipeline.AddUpload(ctx, UploadInput{
		KBID:     repo.kbID,
		FileName: "sheet.xlsx",
		Data:     []byte("PK\x03\x04not a wordprocessing document"),
	}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("xlsx upload error = %v, want ErrUnsupported", err)
	}
	if after := countRows(t, repo, "kb_documents"); after != before {
		t.Fatalf("a rejected upload created a document row: %d → %d", before, after)
	}
}

func TestPipelineRecordsEmbeddingFailureAndRequeues(t *testing.T) {
	repo, pipeline := newPipelineHarness(t, 120, 30)
	ctx := context.Background()

	data := []byte("# Report\n\nA short document that will fail to embed the first time.\n")
	doc, created, err := pipeline.AddUpload(ctx, UploadInput{
		KBID: repo.kbID, FileName: "report.md", ContentType: "text/markdown", Data: data,
	})
	if err != nil || !created {
		t.Fatalf("upload: created=%v err=%v", created, err)
	}

	repo.embedder.setErr(errors.New("provider is down"))
	claimed := claimOne(t, repo)
	if claimed.ID != doc.ID {
		t.Fatalf("claimed %s, want %s", claimed.ID, doc.ID)
	}
	if err := pipeline.Process(ctx, claimed); err == nil {
		t.Fatal("a failed embedding call must surface as an error")
	}
	failed, err := repo.GetDocument(ctx, doc.ID)
	if err != nil {
		t.Fatalf("get failed document: %v", err)
	}
	if failed.Status != knowledgedom.DocumentFailed {
		t.Fatalf("status = %q, want failed", failed.Status)
	}
	if !strings.Contains(failed.Error, "provider is down") {
		t.Fatalf("document error %q does not explain the failure", failed.Error)
	}
	if got := countChunks(t, repo, doc.ID); got != 0 {
		t.Fatalf("a failed ingest wrote %d chunks", got)
	}

	// Re-uploading the same content retries the failed document instead of
	// creating a second copy.
	repo.embedder.setErr(nil)
	again, created, err := pipeline.AddUpload(ctx, UploadInput{
		KBID: repo.kbID, FileName: "report.md", ContentType: "text/markdown", Data: data,
	})
	if err != nil || !created {
		t.Fatalf("re-upload of a failed document: created=%v err=%v", created, err)
	}
	if again.ID != doc.ID {
		t.Fatalf("re-upload of a failed document returned %s, want %s", again.ID, doc.ID)
	}
	if again.Status != knowledgedom.DocumentPending {
		t.Fatalf("requeued document status = %q, want pending", again.Status)
	}
	ingestOne(t, repo, pipeline, again)
	ready, err := repo.GetDocument(ctx, doc.ID)
	if err != nil || ready.Status != knowledgedom.DocumentReady || ready.Error != "" {
		t.Fatalf("retried document = %+v, %v", ready, err)
	}
}

func TestPipelineEmbedsInBatchesOfAtMost64(t *testing.T) {
	repo, pipeline := newPipelineHarness(t, 100, 20)
	ctx := context.Background()

	var b strings.Builder
	b.WriteString("# Long\n\n")
	for i := 0; i < 300; i++ {
		b.WriteString("Sentence number ")
		b.WriteString(strings.Repeat("x", 3))
		b.WriteString(" describes one more step of the process in enough words to fill a chunk. ")
		if i%3 == 2 {
			b.WriteString("\n\n")
		}
	}
	doc, _, err := pipeline.AddUpload(ctx, UploadInput{
		KBID: repo.kbID, FileName: "long.md", ContentType: "text/markdown", Data: []byte(b.String()),
	})
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	ingestOne(t, repo, pipeline, doc)
	ready, err := repo.GetDocument(ctx, doc.ID)
	if err != nil || ready.Status != knowledgedom.DocumentReady {
		t.Fatalf("long document = %+v, %v", ready, err)
	}
	if ready.ChunkCount <= 64 {
		t.Fatalf("document produced %d chunks; the batching test needs more than one batch", ready.ChunkCount)
	}
	batches := repo.embedder.batchSizes()
	if len(batches) < 2 {
		t.Fatalf("embedding was called %d times, want several batches", len(batches))
	}
	for _, n := range batches {
		if n > 64 {
			t.Fatalf("a batch of %d chunks exceeds the spec's 64", n)
		}
	}
	if total := sum(batches); total != ready.ChunkCount {
		t.Fatalf("embedded %d texts for %d chunks", total, ready.ChunkCount)
	}
}

func TestPipelineRetriesTransientEmbeddingFailures(t *testing.T) {
	repo, pipeline := newPipelineHarness(t, 120, 30)
	pipeline.WithRetry(3, time.Millisecond)
	ctx := context.Background()

	doc, created, err := pipeline.AddUpload(ctx, UploadInput{
		KBID: repo.kbID, FileName: "retry.md", ContentType: "text/markdown",
		Data: []byte("# Retry\n\nThe provider fails twice before answering.\n"),
	})
	if err != nil || !created {
		t.Fatalf("upload: created=%v err=%v", created, err)
	}
	repo.embedder.setFailures(2)
	ingestOne(t, repo, pipeline, doc)

	ready, err := repo.GetDocument(ctx, doc.ID)
	if err != nil || ready.Status != knowledgedom.DocumentReady {
		t.Fatalf("document = %+v, %v; want ready after the retries", ready, err)
	}
	if calls := repo.embedder.callCount(); calls != 3 {
		t.Fatalf("embedding was called %d times, want 3 (two failures and the success)", calls)
	}
}

func TestClaimPendingDocumentIsExclusiveAndReclaimsStale(t *testing.T) {
	repo, _ := newPipelineHarness(t, 120, 30)
	ctx := context.Background()

	first, _, err := repo.PipelineUpload(ctx, "a.md", []byte("# A\n\nFirst document body."))
	if err != nil {
		t.Fatalf("upload first: %v", err)
	}
	if _, _, err := repo.PipelineUpload(ctx, "b.md", []byte("# B\n\nSecond document body.")); err != nil {
		t.Fatalf("upload second: %v", err)
	}

	claimed, err := repo.ClaimPendingDocument(ctx, time.Hour)
	if err != nil || claimed == nil {
		t.Fatalf("first claim = %v, %v", claimed, err)
	}
	other, err := repo.ClaimPendingDocument(ctx, time.Hour)
	if err != nil {
		t.Fatalf("second claim: %v", err)
	}
	if other == nil || other.ID == claimed.ID {
		t.Fatalf("two claims returned the same document (%v, %v)", claimed, other)
	}

	// Make the first document look abandoned, then reclaim it.
	if _, err := repo.app.ExecContext(ctx, `
		UPDATE kb_documents SET status = 'processing', updated_at = now() - interval '1 hour'
		WHERE id = $1`, first.ID); err != nil {
		t.Fatalf("age document: %v", err)
	}
	stale, err := repo.ClaimPendingDocument(ctx, 10*time.Minute)
	if err != nil || stale == nil || stale.ID != first.ID {
		t.Fatalf("stale claim = %v, %v; want the aged document %s", stale, err, first.ID)
	}
}

// --- harness -----------------------------------------------------------------

// pipelineHarness bundles the repository, pipeline and fakes a test drives.
type pipelineHarness struct {
	*pgRepo.KnowledgeRepository
	app      *sqlx.DB
	kbID     uuid.UUID
	embedder *fakeEmbedder
	store    *memStore
}

func newPipelineHarness(t *testing.T, chunkSize, overlap int) (*pipelineHarness, *Pipeline) {
	t.Helper()
	db := kbdbtest.New(t)
	repo := pgRepo.NewKnowledgeRepository(db.App)
	kb, err := repo.CreateKnowledgeBase(context.Background(), knowledgedom.CreateKnowledgeBaseInput{
		Name: "Test base", ChunkSize: chunkSize, ChunkOverlap: overlap,
	})
	if err != nil {
		t.Fatalf("create knowledge base: %v", err)
	}
	store := newMemStore()
	embedder := &fakeEmbedder{dim: kbdbtest.Dimension}
	h := &pipelineHarness{KnowledgeRepository: repo, app: db.App, kbID: kb.ID, embedder: embedder, store: store}
	p := NewPipeline(repo, embedder, store, "test-bucket", quietLogger())
	return h, p
}

// PipelineUpload is the harness' own shortcut for AddUpload, used by tests
// that only need queued documents.
func (h *pipelineHarness) PipelineUpload(ctx context.Context, name string, data []byte) (*knowledgedom.Document, bool, error) {
	p := NewPipeline(h.KnowledgeRepository, h.embedder, h.store, "test-bucket", quietLogger())
	return p.AddUpload(ctx, UploadInput{KBID: h.kbID, FileName: name, Data: data})
}

func ingestOne(t *testing.T, repo *pipelineHarness, pipeline *Pipeline, doc *knowledgedom.Document) {
	t.Helper()
	claimed := claimOne(t, repo)
	if claimed.ID != doc.ID {
		t.Fatalf("claimed document %s, want %s", claimed.ID, doc.ID)
	}
	if err := pipeline.Process(context.Background(), claimed); err != nil {
		t.Fatalf("process %s: %v", doc.ID, err)
	}
}

func claimOne(t *testing.T, h *pipelineHarness) *knowledgedom.Document {
	t.Helper()
	doc, err := h.ClaimPendingDocument(context.Background(), time.Hour)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if doc == nil {
		t.Fatal("claim returned no document")
	}
	return doc
}

func countRows(t *testing.T, h *pipelineHarness, table string) int {
	t.Helper()
	var n int
	if err := h.app.GetContext(context.Background(), &n, "SELECT count(*) FROM "+table); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func countChunks(t *testing.T, h *pipelineHarness, docID uuid.UUID) int {
	t.Helper()
	var n int
	if err := h.app.GetContext(context.Background(), &n,
		`SELECT count(*) FROM kb_chunks WHERE document_id = $1`, docID); err != nil {
		t.Fatalf("count chunks: %v", err)
	}
	return n
}

// assertChunks checks the stored rows are a contiguous, embedded set and
// returns how many it saw.
func assertChunks(t *testing.T, h *pipelineHarness, doc *knowledgedom.Document) int {
	t.Helper()
	type row struct {
		Index   int    `db:"chunk_index"`
		Content string `db:"content"`
		Tokens  int    `db:"token_count"`
		HasVec  bool   `db:"has_vec"`
		Heading string `db:"heading"`
	}
	var rows []row
	if err := h.app.SelectContext(context.Background(), &rows, `
		SELECT chunk_index, content, token_count, embedding IS NOT NULL AS has_vec, heading
		FROM kb_chunks WHERE document_id = $1 ORDER BY chunk_index`, doc.ID); err != nil {
		t.Fatalf("read chunks: %v", err)
	}
	if len(rows) != doc.ChunkCount {
		t.Fatalf("document chunk_count = %d, rows = %d", doc.ChunkCount, len(rows))
	}
	for i, r := range rows {
		if r.Index != i {
			t.Fatalf("chunk at position %d has index %d", i, r.Index)
		}
		if strings.TrimSpace(r.Content) == "" || r.Tokens <= 0 {
			t.Fatalf("chunk %d is empty or unmeasured: %+v", i, r)
		}
		if !r.HasVec {
			t.Fatalf("chunk %d has no embedding", i)
		}
	}
	return len(rows)
}

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// fakeEmbedder returns deterministic, finite vectors — the ingest pipeline
// never interprets them, so their values only have to be stable.
type fakeEmbedder struct {
	dim int

	mu       sync.Mutex
	err      error
	failures int
	calls    int
	batches  []int
}

func (e *fakeEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls++
	if e.failures > 0 {
		e.failures--
		return nil, errors.New("transient provider failure")
	}
	if e.err != nil {
		return nil, e.err
	}
	e.batches = append(e.batches, len(texts))
	out := make([][]float32, len(texts))
	for i, text := range texts {
		sum := sha256.Sum256([]byte(text))
		v := make([]float32, e.dim)
		for j := range v {
			v[j] = float32(sum[j%len(sum)]) / 255
		}
		out[i] = v
	}
	return out, nil
}

func (e *fakeEmbedder) setErr(err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.err = err
}

func (e *fakeEmbedder) setFailures(n int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.failures = n
}

func (e *fakeEmbedder) callCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.calls
}

func (e *fakeEmbedder) batchSizes() []int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]int(nil), e.batches...)
}

func sum(xs []int) int {
	total := 0
	for _, x := range xs {
		total += x
	}
	return total
}

// memStore is an in-memory ObjectStore: PutObject, GetObject and DeleteObject
// are all the pipeline uses.
type memStore struct {
	mu      sync.Mutex
	objects map[string][]byte
}

func newMemStore() *memStore {
	return &memStore{objects: map[string][]byte{}}
}

func (s *memStore) PutObject(_ context.Context, bucket, key, _ string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objects[bucket+"/"+key] = append([]byte(nil), data...)
	return nil
}

func (s *memStore) GetObject(_ context.Context, bucket, key string, maxBytes int64) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, ok := s.objects[bucket+"/"+key]
	if !ok {
		return nil, errors.New("object not found")
	}
	if maxBytes > 0 && int64(len(data)) > maxBytes {
		return nil, errors.New("object is larger than the requested limit")
	}
	return append([]byte(nil), data...), nil
}

func (s *memStore) DeleteObject(_ context.Context, bucket, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.objects, bucket+"/"+key)
	return nil
}

func (s *memStore) object(key string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, ok := s.objects["test-bucket/"+key]
	return data, ok
}

func (s *memStore) keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := make([]string, 0, len(s.objects))
	for k := range s.objects {
		keys = append(keys, k)
	}
	return keys
}
