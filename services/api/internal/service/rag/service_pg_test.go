package rag

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/google/uuid"

	knowledgedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/knowledge"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/kbdb/kbdbtest"
	pgRepo "github.com/InterstormPRO/interstorm/services/api/internal/repository/postgres"
)

// These tests run the real search against a disposable kb-db: the reader is
// the kb_reader pool, so a passing test also proves the query path needs no
// write access (and kbdb.VerifyReader proves it cannot get any).

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// unitVector is a dimension-agnostic basis vector: unitVector(0) is [1,0,...],
// unitVector(1) is [0,1,0,...]. Two chunks on different axes have cosine
// similarity 0, so ranking in a test is a fact, not a coincidence.
func unitVector(i int) []float32 {
	v := make([]float32, kbdbtest.Dimension)
	v[i] = 1
	return v
}

type fakeEmbedder struct {
	vector []float32
	err    error
	calls  int
}

func (f *fakeEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = f.vector
	}
	return out, nil
}

type ragHarness struct {
	t        *testing.T
	writer   *pgRepo.KnowledgeRepository
	reader   knowledgedom.Reader
	embedder *fakeEmbedder
}

func newRAGHarness(t *testing.T) *ragHarness {
	t.Helper()
	db := kbdbtest.New(t)
	return &ragHarness{
		t:        t,
		writer:   pgRepo.NewKnowledgeRepository(db.App),
		reader:   pgRepo.NewKnowledgeReader(db.Reader),
		embedder: &fakeEmbedder{vector: unitVector(0)},
	}
}

func (h *ragHarness) service() *Service {
	return New(h.reader, h.embedder, quietLogger())
}

func (h *ragHarness) base(name string) uuid.UUID {
	h.t.Helper()
	kb, err := h.writer.CreateKnowledgeBase(context.Background(), knowledgedom.CreateKnowledgeBaseInput{
		Name:         name + "-" + uuid.NewString()[:8],
		ChunkSize:    200,
		ChunkOverlap: 10,
	})
	if err != nil {
		h.t.Fatalf("create base: %v", err)
	}
	return kb.ID
}

// document creates a ready document with chunks, which is what ingestion
// leaves behind (see internal/ingest/pipeline.go).
func (h *ragHarness) document(kbID uuid.UUID, name string, chunks []knowledgedom.ChunkWrite) uuid.UUID {
	h.t.Helper()
	ctx := context.Background()
	doc, err := h.writer.CreateDocument(ctx, knowledgedom.CreateDocumentInput{
		ID:         uuid.New(),
		KBID:       kbID,
		SourceName: name,
		SourceType: knowledgedom.SourceUpload,
		MIME:       "text/markdown",
		SHA256:     uuid.NewString(),
	})
	if err != nil {
		h.t.Fatalf("create document: %v", err)
	}
	if err := h.writer.ReplaceDocumentChunks(ctx, doc.ID, "text/markdown", chunks); err != nil {
		h.t.Fatalf("replace chunks: %v", err)
	}
	return doc.ID
}

func (h *ragHarness) bind(agentID, kbID uuid.UUID) {
	h.t.Helper()
	if err := h.writer.ReplaceAgentBindings(context.Background(), agentID, []uuid.UUID{kbID}); err != nil {
		h.t.Fatalf("bind: %v", err)
	}
}

func TestSearchRanksBoundChunks(t *testing.T) {
	h := newRAGHarness(t)
	agentID := uuid.New()
	kbID := h.base("Handbook")
	h.document(kbID, "guide.md", []knowledgedom.ChunkWrite{
		{Index: 0, Heading: "Setup", Content: "Installing Interstorm PRO on a laptop", TokenCount: 5, Embedding: unitVector(0)},
		{Index: 1, Heading: "Upgrade", Content: "Upgrading an existing install", TokenCount: 5, Embedding: unitVector(1)},
	})
	h.bind(agentID, kbID)

	fragments, err := h.service().Search(context.Background(), SearchInput{AgentID: agentID, Query: "how do I install"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(fragments) != 2 {
		t.Fatalf("got %d fragments, want 2", len(fragments))
	}
	if fragments[0].ChunkIndex != 0 {
		t.Fatalf("nearest chunk is %d, want 0", fragments[0].ChunkIndex)
	}
	if fragments[0].Score < 0.99 {
		t.Fatalf("identical vectors scored %.3f, want ~1", fragments[0].Score)
	}
	if fragments[0].KBName == "" || fragments[0].SourceName != "guide.md" {
		t.Fatalf("citation is incomplete: %+v", fragments[0])
	}
	if fragments[0].Lexical {
		t.Fatal("a vector hit must not be labelled lexical")
	}
	if fragments[1].Score > 0.01 {
		t.Fatalf("orthogonal vector scored %.3f, want ~0", fragments[1].Score)
	}

	// top_k is honoured and echoed, and it is a hard limit on rows returned.
	top, err := h.service().Search(context.Background(), SearchInput{AgentID: agentID, Query: "install", TopK: 1})
	if err != nil {
		t.Fatalf("search top_k=1: %v", err)
	}
	if len(top) != 1 {
		t.Fatalf("top_k=1 returned %d fragments", len(top))
	}
}

func TestSearchNeverLeavesBoundBases(t *testing.T) {
	h := newRAGHarness(t)
	agentID := uuid.New()
	boundKB := h.base("Bound")
	otherKB := h.base("Other")
	h.document(boundKB, "bound.md", []knowledgedom.ChunkWrite{
		{Index: 0, Content: "A bound passage about installers", Embedding: unitVector(1)},
	})
	h.document(otherKB, "other.md", []knowledgedom.ChunkWrite{
		{Index: 0, Content: "A passage the agent must not see", Embedding: unitVector(0)},
	})
	h.bind(agentID, boundKB)

	fragments, err := h.service().Search(context.Background(), SearchInput{AgentID: agentID, Query: "installers"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(fragments) != 1 {
		t.Fatalf("got %d fragments, want only the bound base's one", len(fragments))
	}
	if fragments[0].KBID != boundKB {
		t.Fatalf("search returned a chunk of %s, want %s", fragments[0].KBID, boundKB)
	}

	// Naming the unbound base explicitly is refused, not silently ignored.
	if _, err := h.service().Search(context.Background(), SearchInput{
		AgentID: agentID, Query: "installers", KBID: &otherKB,
	}); !errors.Is(err, knowledgedom.ErrNotBound) {
		t.Fatalf("search of an unbound base: got %v, want ErrNotBound", err)
	}
}

func TestSearchFallsBackToLexical(t *testing.T) {
	h := newRAGHarness(t)
	agentID := uuid.New()
	kbID := h.base("Handbook")
	h.document(kbID, "runbook.md", []knowledgedom.ChunkWrite{
		{Index: 0, Content: "Backup and restore procedures", Embedding: unitVector(0)},
		{Index: 1, Content: "Rotating the signing certificate", Embedding: unitVector(1)},
	})
	h.bind(agentID, kbID)

	// The provider is down: the answer must still come from the same base,
	// found by text, and say that it was found by text.
	h.embedder.err = errors.New("provider is down")
	fragments, err := h.service().Search(context.Background(), SearchInput{AgentID: agentID, Query: "signing certificate"})
	if err != nil {
		t.Fatalf("search with a broken provider: %v", err)
	}
	if len(fragments) != 1 || fragments[0].ChunkIndex != 1 {
		t.Fatalf("lexical fallback returned %+v, want chunk 1", fragments)
	}
	if !fragments[0].Lexical {
		t.Fatal("a fallback hit must be labelled lexical")
	}

	// A query that matches nothing is an empty answer, not an error.
	empty, err := h.service().Search(context.Background(), SearchInput{AgentID: agentID, Query: "kubernetes"})
	if err != nil {
		t.Fatalf("search with no match: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("got %d fragments for an unmatched query, want 0", len(empty))
	}

	// An empty query is the caller's mistake.
	if _, err := h.service().Search(context.Background(), SearchInput{AgentID: agentID, Query: "   "}); !errors.Is(err, knowledgedom.ErrQueryRequired) {
		t.Fatalf("blank query: got %v, want ErrQueryRequired", err)
	}
}

func TestSearchWithNoBindingsSkipsEmbedding(t *testing.T) {
	h := newRAGHarness(t)
	agentID := uuid.New()

	fragments, err := h.service().Search(context.Background(), SearchInput{AgentID: agentID, Query: "anything"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(fragments) != 0 {
		t.Fatalf("got %d fragments for an unbound agent, want 0", len(fragments))
	}
	if h.embedder.calls != 0 {
		t.Fatalf("embedded %d times for an agent with no bases, want 0", h.embedder.calls)
	}
}

func TestListDocumentsOnlyBound(t *testing.T) {
	h := newRAGHarness(t)
	agentID := uuid.New()
	boundKB := h.base("Bound")
	otherKB := h.base("Other")
	h.document(boundKB, "bound.md", nil)
	h.document(otherKB, "other.md", nil)
	h.bind(agentID, boundKB)

	docs, err := h.service().ListDocuments(context.Background(), agentID, nil)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(docs) != 1 || docs[0].KBID != boundKB {
		t.Fatalf("list returned %+v, want only the bound base's document", docs)
	}

	if _, err := h.service().ListDocuments(context.Background(), agentID, &otherKB); !errors.Is(err, knowledgedom.ErrNotBound) {
		t.Fatalf("list of an unbound base: got %v, want ErrNotBound", err)
	}
}
