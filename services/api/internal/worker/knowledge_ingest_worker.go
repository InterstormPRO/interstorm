package worker

import (
	"context"
	"log/slog"
	"time"

	knowledgedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/knowledge"
)

// kbIngestPollInterval is how often an idle worker asks kb-db for a document.
// One indexed query per tick; two seconds keeps an upload's "pending" state
// short enough for the UI to feel immediate without busy-polling.
const kbIngestPollInterval = 2 * time.Second

// kbIngestStaleAfter is when a document stuck in processing is assumed to
// belong to a worker that died (a crash, a kill during deploy). Ten minutes is
// well beyond any healthy ingest: embeddings for a 20 MiB document are tens of
// provider calls, not hours.
const kbIngestStaleAfter = 10 * time.Minute

// knowledgeIngester is the one-method view of ingest.Pipeline the worker
// needs, so this package does not import storage, embedding or the parser.
type knowledgeIngester interface {
	Process(ctx context.Context, doc *knowledgedom.Document) error
}

// KnowledgeIngestWorker drains kb-db's pending documents. There is no
// separate queue: kb_documents.status IS the queue, and ClaimPendingDocument
// takes one row atomically with FOR UPDATE SKIP LOCKED, so every API replica
// can run this worker without coordination and no document is processed twice.
type KnowledgeIngestWorker struct {
	repo       knowledgedom.Repository
	ingester   knowledgeIngester
	interval   time.Duration
	staleAfter time.Duration
	log        *slog.Logger
	stopCh     chan struct{}
	doneCh     chan struct{}
}

// NewKnowledgeIngestWorker returns a worker over kb-db's kb_app repository and
// the ingestion pipeline.
func NewKnowledgeIngestWorker(repo knowledgedom.Repository, ingester knowledgeIngester, log *slog.Logger) *KnowledgeIngestWorker {
	return &KnowledgeIngestWorker{
		repo:       repo,
		ingester:   ingester,
		interval:   kbIngestPollInterval,
		staleAfter: kbIngestStaleAfter,
		log:        log,
		stopCh:     make(chan struct{}),
		doneCh:     make(chan struct{}),
	}
}

// WithInterval overrides the idle poll interval (tests only).
func (w *KnowledgeIngestWorker) WithInterval(d time.Duration) *KnowledgeIngestWorker {
	w.interval = d
	return w
}

// WithStaleAfter overrides how long a processing row may stay untouched
// before it is reclaimed (tests only).
func (w *KnowledgeIngestWorker) WithStaleAfter(d time.Duration) *KnowledgeIngestWorker {
	w.staleAfter = d
	return w
}

// Start begins polling in a background goroutine.
func (w *KnowledgeIngestWorker) Start(ctx context.Context) {
	go w.run(ctx)
}

// Stop cancels the in-flight document (if any) and waits for the goroutine to
// exit. A document interrupted here stays processing and is reclaimed by the
// stale branch once the deployment is back up — the chunks are only replaced
// in a transaction that also marks the document ready, so nothing is lost.
func (w *KnowledgeIngestWorker) Stop() {
	close(w.stopCh)
	<-w.doneCh
}

func (w *KnowledgeIngestWorker) run(ctx context.Context) {
	defer close(w.doneCh)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-w.stopCh:
			cancel()
		case <-ctx.Done():
		}
	}()

	w.log.Info("knowledge ingest worker: started", "interval", w.interval)
	for {
		select {
		case <-ctx.Done():
			w.log.Info("knowledge ingest worker: stopping")
			return
		default:
		}

		doc, err := w.repo.ClaimPendingDocument(ctx, w.staleAfter)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			w.log.Error("knowledge ingest worker: claim document", "error", err)
			if !w.sleep(ctx) {
				return
			}
			continue
		}
		if doc == nil {
			if !w.sleep(ctx) {
				return
			}
			continue
		}

		if err := w.ingester.Process(ctx, doc); err != nil {
			if ctx.Err() != nil {
				return
			}
			w.log.Error("knowledge ingest worker: document failed", "document_id", doc.ID, "kb_id", doc.KBID, "error", err)
			continue
		}
		w.log.Info("knowledge ingest worker: document ready", "document_id", doc.ID, "kb_id", doc.KBID)
	}
}

// sleep waits one poll interval and reports whether the worker should keep
// running.
func (w *KnowledgeIngestWorker) sleep(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-w.stopCh:
		return false
	case <-time.After(w.interval):
		return true
	}
}
