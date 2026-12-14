package kbdb_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/InterstormPRO/interstorm/services/api/internal/platform/kbdb"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/kbdb/kbdbtest"
)

// TestMigrateCreatesSchema covers task 4.2's migration criteria: the schema
// applies to a clean second database, the vector column has the configured
// width, the indexes the search relies on exist, a re-run is a no-op, and a
// provider change to a different width fails loudly instead of silently.
func TestMigrateCreatesSchema(t *testing.T) {
	db := kbdbtest.New(t)
	ctx := context.Background()

	var columnType string
	if err := db.App.GetContext(ctx, &columnType, `
		SELECT format_type(a.atttypid, a.atttypmod)
		FROM pg_attribute a
		WHERE a.attrelid = 'public.kb_chunks'::regclass AND a.attname = 'embedding'`); err != nil {
		t.Fatalf("read embedding type: %v", err)
	}
	if want := fmt.Sprintf("vector(%d)", kbdbtest.Dimension); columnType != want {
		t.Fatalf("kb_chunks.embedding is %s, want %s", columnType, want)
	}

	var indexes []string
	if err := db.App.SelectContext(ctx, &indexes, `
		SELECT indexname FROM pg_indexes WHERE schemaname = 'public'`); err != nil {
		t.Fatalf("list indexes: %v", err)
	}
	for _, want := range []string{
		"kb_chunks_embedding_hnsw_idx",
		"kb_chunks_content_trgm_idx",
		"kb_chunks_document_idx",
		"kb_documents_source_uniq",
		"kb_documents_upload_sha_uniq",
		"agent_kb_bindings_agent_id_kb_id_key",
	} {
		if !slices.Contains(indexes, want) {
			t.Errorf("index %q is missing (have %v)", want, indexes)
		}
	}

	// A second boot must find everything applied and do nothing.
	if err := db.Migrate(ctx, kbdbtest.Dimension); err != nil {
		t.Fatalf("re-running the migration must be a no-op: %v", err)
	}

	// Switching the embedding provider to another width must be refused, and
	// the message must say what is stored and what is configured.
	err := db.Migrate(ctx, kbdbtest.Dimension+1)
	if err == nil {
		t.Fatal("migrating with a different embedding dimension must fail")
	}
	for _, want := range []string{fmt.Sprintf("vector(%d)", kbdbtest.Dimension), fmt.Sprintf("vector(%d)", kbdbtest.Dimension+1)} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("dimension mismatch error %q does not mention %q", err, want)
		}
	}
}

// TestReaderIsReadOnly covers the grant split: kb_reader can search but cannot
// write or create anything, and VerifyReader detects both outcomes.
func TestReaderIsReadOnly(t *testing.T) {
	db := kbdbtest.New(t)
	ctx := context.Background()

	if err := db.VerifyReader(ctx); err != nil {
		t.Fatalf("VerifyReader: %v", err)
	}

	// A document and a chunk written as kb_app must be visible to the reader,
	// and the cosine-distance ordering must work under that role.
	var kbID, docID uuid.UUID
	if err := db.App.GetContext(ctx, &kbID, `INSERT INTO knowledge_bases (name) VALUES ('reader probe') RETURNING id`); err != nil {
		t.Fatalf("insert kb: %v", err)
	}
	if err := db.App.GetContext(ctx, &docID, `
		INSERT INTO kb_documents (kb_id, source_name, sha256, status)
		VALUES ($1, 'probe.txt', 'probe', 'ready') RETURNING id`, kbID); err != nil {
		t.Fatalf("insert document: %v", err)
	}
	embedding := "[" + strings.TrimSuffix(strings.Repeat("1,", kbdbtest.Dimension), ",") + "]"
	if _, err := db.App.ExecContext(ctx, `
		INSERT INTO kb_chunks (document_id, kb_id, chunk_index, content, token_count, embedding)
		VALUES ($1, $2, 0, 'the reader can see this', 5, $3::vector)`, docID, kbID, embedding); err != nil {
		t.Fatalf("insert chunk: %v", err)
	}

	var found uuid.UUID
	if err := db.Reader.GetContext(ctx, &found, `
		SELECT c.id
		FROM kb_chunks c
		JOIN kb_documents d ON d.id = c.document_id
		WHERE c.kb_id = $1 AND d.status = 'ready' AND c.embedding IS NOT NULL
		ORDER BY c.embedding <=> $2::vector
		LIMIT 5`, kbID, embedding); err != nil {
		t.Fatalf("reader search: %v", err)
	}

	// DDL is denied too, not just DML: the reader has no CREATE on the schema.
	_, err := db.Reader.ExecContext(ctx, `CREATE TABLE reader_must_not_create (i int)`)
	if err == nil {
		t.Fatal("kb_reader was able to create a table")
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("expected insufficient_privilege from the reader, got %v", err)
	}
}

// TestOpenRequiresBothDSNs pins the half-configured rule: one DSN without the
// other is a startup error, not a degraded mode.
func TestOpenRequiresBothDSNs(t *testing.T) {
	_, err := kbdb.Open(context.Background(), kbdb.Config{AppDSN: "postgres://x/y"}, nil)
	if err == nil || !strings.Contains(err.Error(), "KB_READER_DSN") {
		t.Fatalf("Open with a single DSN = %v, want an error naming KB_READER_DSN", err)
	}
}
