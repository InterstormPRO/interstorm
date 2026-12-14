package ingest

// This file is the orchestration half of ingestion: package parse.go turns a
// file into text, chunk.go cuts text into retrieval units, and Pipeline here
// owns the document lifecycle around them — upload into the object store,
// dedupe by sha256, download in the worker, embed in batches, and hand the
// result to the kb_app repository in one transaction.
//
// The split exists so every rule that can be unit-tested (parsing, chunking)
// needs no database, storage or provider, while the one piece that inherently
// needs all three is the thin Pipeline below.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	knowledgedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/knowledge"
)

// ErrTooLarge marks a file over MaxInputBytes. It is separate from
// ErrUnsupported so the API can answer "too large" instead of "bad format".
var ErrTooLarge = errors.New("ingest: file is larger than the supported limit")

// Embedding batch parameters, from the customer's spec: 64 chunks per call,
// with retries, because a transient provider failure must not fail a document
// whose text was already parsed and chunked.
const (
	embeddingBatchSize  = 64
	embeddingAttempts   = 3
	embeddingRetryDelay = 300 * time.Millisecond
)

// Embedder is the embedding-provider surface ingestion needs. The embedding
// domain service satisfies it; the narrow interface keeps tests free of the
// settings repository and encryption.
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// ObjectStore is the storage.Client subset ingestion uses: uploads copy the
// file in, the worker reads it back, and a deduped upload removes the copy it
// just made. narrow again so a test fake is three methods, not the whole S3
// surface.
type ObjectStore interface {
	PutObject(ctx context.Context, bucket, key, contentType string, data []byte) error
	GetObject(ctx context.Context, bucket, key string, maxBytes int64) ([]byte, error)
	DeleteObject(ctx context.Context, bucket, key string) error
}

// Pipeline is the ingestion use case: uploads enqueue documents, the worker
// calls Process on each claimed one.
type Pipeline struct {
	repo      knowledgedom.Repository
	embedder  Embedder
	store     ObjectStore
	bucket    string
	log       *slog.Logger
	attempts  int
	retryBase time.Duration
}

// NewPipeline returns an ingestion pipeline over kb-db's kb_app repository,
// the configured embedding provider and the shared object store.
func NewPipeline(repo knowledgedom.Repository, embedder Embedder, store ObjectStore, bucket string, log *slog.Logger) *Pipeline {
	return &Pipeline{
		repo:      repo,
		embedder:  embedder,
		store:     store,
		bucket:    bucket,
		log:       log,
		attempts:  embeddingAttempts,
		retryBase: embeddingRetryDelay,
	}
}

// WithRetry overrides the embedding retry policy (used by tests; production
// takes the spec's three attempts).
func (p *Pipeline) WithRetry(attempts int, base time.Duration) *Pipeline {
	p.attempts = attempts
	p.retryBase = base
	return p
}

// UploadInput is one file chosen for a knowledge base.
type UploadInput struct {
	KBID        uuid.UUID
	FileName    string
	ContentType string
	Data        []byte
	AddedBy     *uuid.UUID
}

// AddUpload stores the file and queues it for ingestion.
//
// The second return value reports whether new work was scheduled: false means
// the base already holds this content (same sha256) and nothing was written —
// the spec's no-op on re-upload. A previously failed copy of the same content
// is requeued instead of duplicated, so a transient provider outage can be
// retried by uploading the same file again.
func (p *Pipeline) AddUpload(ctx context.Context, in UploadInput) (*knowledgedom.Document, bool, error) {
	kb, err := p.repo.GetKnowledgeBase(ctx, in.KBID)
	if err != nil {
		return nil, false, err
	}
	name := strings.TrimSpace(in.FileName)
	if name == "" {
		name = "document"
	}
	switch {
	case len(in.Data) == 0:
		return nil, false, fmt.Errorf("%w: file is empty", ErrNoText)
	case len(in.Data) > MaxInputBytes:
		return nil, false, fmt.Errorf("%w: %d bytes exceeds the %d byte limit", ErrTooLarge, len(in.Data), MaxInputBytes)
	case !SupportedMIME(name, in.ContentType, in.Data):
		return nil, false, fmt.Errorf("%w: %s", ErrUnsupported, in.ContentType)
	}

	sum := sha256Hex(in.Data)
	existing, err := p.repo.FindDocumentBySHA(ctx, kb.ID, sum)
	switch {
	case err == nil:
		if existing.Status == knowledgedom.DocumentFailed {
			if requeueErr := p.repo.RequeueDocument(ctx, existing.ID); requeueErr != nil {
				return nil, false, requeueErr
			}
			existing.Status = knowledgedom.DocumentPending
			existing.Error = ""
			return existing, true, nil
		}
		return existing, false, nil
	case !errors.Is(err, knowledgedom.ErrNotFound):
		return nil, false, err
	}

	docID := uuid.New()
	key := storageObjectKey(kb.ID, docID, name)
	contentType := strings.TrimSpace(in.ContentType)
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	if err := p.store.PutObject(ctx, p.bucket, key, contentType, in.Data); err != nil {
		return nil, false, fmt.Errorf("ingest: store upload: %w", err)
	}

	doc, err := p.repo.CreateDocument(ctx, knowledgedom.CreateDocumentInput{
		ID:         docID,
		KBID:       kb.ID,
		SourceName: name,
		SourceType: knowledgedom.SourceUpload,
		MIME:       contentType,
		Bytes:      int64(len(in.Data)),
		SHA256:     sum,
		StorageKey: key,
		AddedBy:    in.AddedBy,
	})
	if err == nil {
		return doc, true, nil
	}
	// The pre-flight lookup lost a race. Remove the copy this call uploaded
	// and return the winner: the content is already queued exactly once.
	p.deleteObjectBestEffort(ctx, key)
	if errors.Is(err, knowledgedom.ErrDuplicateDocument) {
		existing, findErr := p.repo.FindDocumentBySHA(ctx, kb.ID, sum)
		if findErr != nil {
			return nil, false, findErr
		}
		return existing, false, nil
	}
	return nil, false, err
}

// Process ingests one claimed document: download, verify, parse, chunk,
// embed, replace. Every failure is recorded on the document row so the UI can
// show why; the returned error is for the worker's log.
func (p *Pipeline) Process(ctx context.Context, doc *knowledgedom.Document) error {
	if doc == nil {
		return nil
	}
	err := p.process(ctx, doc)
	if err == nil {
		return nil
	}
	if errors.Is(err, knowledgedom.ErrNotFound) {
		// The document or its base was deleted while this worker held it.
		// Nothing to record; the row is already gone.
		return nil
	}
	p.recordFailure(ctx, doc, err)
	return err
}

func (p *Pipeline) process(ctx context.Context, doc *knowledgedom.Document) error {
	kb, err := p.repo.GetKnowledgeBase(ctx, doc.KBID)
	if err != nil {
		return err
	}
	if doc.StorageKey == "" {
		return fmt.Errorf("ingest: document %s has no stored source (source type %q)", doc.ID, doc.SourceType)
	}
	data, err := p.store.GetObject(ctx, p.bucket, doc.StorageKey, MaxInputBytes+1)
	if err != nil {
		return fmt.Errorf("ingest: read source: %w", err)
	}
	if len(data) > MaxInputBytes {
		return fmt.Errorf("%w: stored source exceeds %d bytes", ErrTooLarge, MaxInputBytes)
	}
	if doc.SHA256 != "" {
		if sum := sha256Hex(data); sum != doc.SHA256 {
			return fmt.Errorf("ingest: stored source hashes to %s but the document records %s", sum, doc.SHA256)
		}
	}

	parsed, err := Parse(doc.SourceName, doc.MIME, data)
	if err != nil {
		return err
	}
	chunks := Split(parsed.Text, kb.ChunkSize, kb.ChunkOverlap)
	if len(chunks) == 0 {
		return ErrNoText
	}

	texts := make([]string, len(chunks))
	for i, c := range chunks {
		texts[i] = c.Content
	}
	vectors, err := p.embed(ctx, texts)
	if err != nil {
		return err
	}

	writes := make([]knowledgedom.ChunkWrite, len(chunks))
	for i, c := range chunks {
		writes[i] = knowledgedom.ChunkWrite{
			Index:      c.Index,
			Heading:    c.Heading,
			Content:    c.Content,
			TokenCount: c.Tokens,
			Embedding:  vectors[i],
		}
	}
	return p.repo.ReplaceDocumentChunks(ctx, doc.ID, parsed.MIME, writes)
}

// embed vectorises texts in batches, retrying each batch as a whole: a batch
// that fails after all attempts fails the document, and nothing was written
// yet, so the retry cannot leave half a document behind.
func (p *Pipeline) embed(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for start := 0; start < len(texts); start += embeddingBatchSize {
		end := start + embeddingBatchSize
		if end > len(texts) {
			end = len(texts)
		}
		batch := texts[start:end]
		var lastErr error
		for attempt := 0; attempt < p.attempts; attempt++ {
			if attempt > 0 {
				delay := p.retryBase << (attempt - 1)
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(delay):
				}
			}
			vecs, err := p.embedder.Embed(ctx, batch)
			if err == nil {
				if len(vecs) != len(batch) {
					lastErr = fmt.Errorf("embedding provider returned %d vectors for %d inputs", len(vecs), len(batch))
					continue
				}
				empty := -1
				for i, v := range vecs {
					if len(v) == 0 {
						empty = i
						break
					}
				}
				if empty >= 0 {
					lastErr = fmt.Errorf("embedding provider returned an empty vector for input %d", start+empty)
					continue
				}
				copy(out[start:end], vecs)
				lastErr = nil
				break
			}
			lastErr = err
		}
		if lastErr != nil {
			return nil, fmt.Errorf("ingest: embed chunks %d-%d: %w", start, end-1, lastErr)
		}
	}
	return out, nil
}

// recordFailure stores the reason on the document. A cancelled context (the
// worker is shutting down) or a deleted row leaves it in processing, where the
// claim query's stale branch picks it up again on the next boot.
func (p *Pipeline) recordFailure(ctx context.Context, doc *knowledgedom.Document, cause error) {
	if err := p.repo.FailDocument(ctx, doc.ID, cause.Error()); err != nil && !errors.Is(err, knowledgedom.ErrNotFound) {
		p.log.Warn("ingest: recording failure", "document_id", doc.ID, "error", err)
	}
}

func (p *Pipeline) deleteObjectBestEffort(ctx context.Context, key string) {
	if err := p.store.DeleteObject(ctx, p.bucket, key); err != nil {
		p.log.Warn("ingest: removing duplicate upload", "key", key, "error", err)
	}
}

// storageObjectKey puts each upload under its base and a caller-generated
// document id, so the key is unique before the row exists and two files with
// the same name never collide.
func storageObjectKey(kbID, docID uuid.UUID, name string) string {
	return fmt.Sprintf("kb/%s/%s/%s", kbID, docID, safeKeySegment(name))
}

// safeKeySegment reduces a user-supplied file name to one path segment: no
// separators, no traversal, no control characters, bounded length.
func safeKeySegment(name string) string {
	name = strings.TrimSpace(name)
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	var b strings.Builder
	for _, r := range name {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r), r == '.', r == '-', r == '_':
			b.WriteRune(r)
		case unicode.IsSpace(r):
			b.WriteByte('_')
		}
		if b.Len() >= 80 {
			break
		}
	}
	seg := strings.Trim(b.String(), ".")
	if seg == "" {
		return "document"
	}
	return seg
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
