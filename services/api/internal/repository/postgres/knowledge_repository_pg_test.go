package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	knowledgedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/knowledge"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/kbdb/kbdbtest"
)

// These tests run against a disposable pgvector database (INTERSTORM_TEST_KB_PG_DSN)
// and skip without one; kbdbtest applies migrations-kb first.

func TestKnowledgeRepository_KnowledgeBaseCRUD(t *testing.T) {
	db := kbdbtest.New(t)
	repo := NewKnowledgeRepository(db.App)
	ctx := context.Background()

	projectID := uuid.New()
	created, err := repo.CreateKnowledgeBase(ctx, knowledgedom.CreateKnowledgeBaseInput{
		Name:         "Product docs",
		Description:  "handbook",
		ProjectID:    &projectID,
		ChunkSize:    800,
		ChunkOverlap: 150,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.ID == uuid.Nil || created.Name != "Product docs" || created.ChunkSize != 800 {
		t.Fatalf("create returned %+v", created)
	}
	if created.ProjectID == nil || *created.ProjectID != projectID {
		t.Fatalf("project_id = %v, want %s", created.ProjectID, projectID)
	}
	if created.DocumentCount != 0 || created.ChunkCount != 0 {
		t.Fatalf("a fresh base has counts %d/%d, want 0/0", created.DocumentCount, created.ChunkCount)
	}

	// The unique index is case-insensitive: the same name in another case is
	// a conflict, not a second base.
	if _, err := repo.CreateKnowledgeBase(ctx, knowledgedom.CreateKnowledgeBaseInput{
		Name: "product DOCS", ChunkSize: 800, ChunkOverlap: 150,
	}); !errors.Is(err, knowledgedom.ErrNameTaken) {
		t.Fatalf("duplicate name error = %v, want ErrNameTaken", err)
	}

	got, err := repo.GetKnowledgeBase(ctx, created.ID)
	if err != nil || got.Name != "Product docs" {
		t.Fatalf("get = %+v, %v", got, err)
	}
	if _, err := repo.GetKnowledgeBase(ctx, uuid.New()); !errors.Is(err, knowledgedom.ErrNotFound) {
		t.Fatalf("get unknown = %v, want ErrNotFound", err)
	}

	// The query filter is literal text, not a LIKE pattern: % must not match.
	bases, err := repo.ListKnowledgeBases(ctx, knowledgedom.KnowledgeBaseFilter{Query: "duct"})
	if err != nil || len(bases) != 1 {
		t.Fatalf("query filter = %d bases, %v", len(bases), err)
	}
	bases, err = repo.ListKnowledgeBases(ctx, knowledgedom.KnowledgeBaseFilter{Query: "%"})
	if err != nil || len(bases) != 0 {
		t.Fatalf("a literal %% must not match anything, got %d, %v", len(bases), err)
	}
	bases, err = repo.ListKnowledgeBases(ctx, knowledgedom.KnowledgeBaseFilter{ProjectID: &projectID})
	if err != nil || len(bases) != 1 {
		t.Fatalf("project filter = %d bases, %v", len(bases), err)
	}
	otherProject := uuid.New()
	bases, err = repo.ListKnowledgeBases(ctx, knowledgedom.KnowledgeBaseFilter{ProjectID: &otherProject})
	if err != nil || len(bases) != 0 {
		t.Fatalf("other project = %d bases, %v", len(bases), err)
	}

	// Ownership is separate from the mirror source: a project-owned base is
	// excluded from the workspace list and included in its project's list.
	owner := uuid.New()
	if _, err := repo.CreateKnowledgeBase(ctx, knowledgedom.CreateKnowledgeBaseInput{
		Name: "Project docs", OwnerProjectID: &owner, ChunkSize: 800, ChunkOverlap: 150,
	}); err != nil {
		t.Fatalf("create project-owned: %v", err)
	}
	bases, err = repo.ListKnowledgeBases(ctx, knowledgedom.KnowledgeBaseFilter{})
	if err != nil || len(bases) != 1 || bases[0].OwnerProjectID != nil {
		t.Fatalf("workspace list = %d bases, %v, want the workspace row only", len(bases), err)
	}
	bases, err = repo.ListKnowledgeBases(ctx, knowledgedom.KnowledgeBaseFilter{OwnerProjectID: &owner})
	if err != nil || len(bases) != 2 {
		t.Fatalf("project list = %d bases, %v, want two", len(bases), err)
	}

	// Update one field, then change the name onto a base that now exists.
	newName, newSize := "Handbook", 600
	updated, err := repo.UpdateKnowledgeBase(ctx, created.ID, knowledgedom.UpdateKnowledgeBaseInput{
		Name: &newName, ChunkSize: &newSize,
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Name != "Handbook" || updated.ChunkSize != 600 || updated.Description != "handbook" {
		t.Fatalf("partial update produced %+v", updated)
	}
	if _, err := repo.CreateKnowledgeBase(ctx, knowledgedom.CreateKnowledgeBaseInput{
		Name: "Other", ChunkSize: 800, ChunkOverlap: 150,
	}); err != nil {
		t.Fatalf("create second: %v", err)
	}
	taken := "other"
	if _, err := repo.UpdateKnowledgeBase(ctx, created.ID, knowledgedom.UpdateKnowledgeBaseInput{Name: &taken}); !errors.Is(err, knowledgedom.ErrNameTaken) {
		t.Fatalf("rename onto an existing name = %v, want ErrNameTaken", err)
	}

	if err := repo.DeleteKnowledgeBase(ctx, created.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := repo.DeleteKnowledgeBase(ctx, created.ID); !errors.Is(err, knowledgedom.ErrNotFound) {
		t.Fatalf("second delete = %v, want ErrNotFound", err)
	}
}

func TestKnowledgeRepository_DocumentsAndBindings(t *testing.T) {
	db := kbdbtest.New(t)
	repo := NewKnowledgeRepository(db.App)
	ctx := context.Background()

	first, err := repo.CreateKnowledgeBase(ctx, knowledgedom.CreateKnowledgeBaseInput{
		Name: "One", ChunkSize: 800, ChunkOverlap: 150,
	})
	if err != nil {
		t.Fatalf("create first: %v", err)
	}
	second, err := repo.CreateKnowledgeBase(ctx, knowledgedom.CreateKnowledgeBaseInput{
		Name: "Two", ChunkSize: 800, ChunkOverlap: 150,
	})
	if err != nil {
		t.Fatalf("create second: %v", err)
	}

	if _, err := db.App.ExecContext(ctx, `
		INSERT INTO kb_documents (kb_id, source_name, sha256, status)
		VALUES ($1, 'notes.md', 'sha-notes', 'ready')`, first.ID); err != nil {
		t.Fatalf("insert document: %v", err)
	}
	docs, err := repo.ListDocuments(ctx, first.ID)
	if err != nil || len(docs) != 1 || docs[0].SourceName != "notes.md" || docs[0].Status != knowledgedom.DocumentReady {
		t.Fatalf("list documents = %+v, %v", docs, err)
	}

	agentID := uuid.New()
	if err := repo.ReplaceAgentBindings(ctx, agentID, []uuid.UUID{first.ID, second.ID}); err != nil {
		t.Fatalf("bind both: %v", err)
	}
	bindings, err := repo.ListAgentBindings(ctx, agentID)
	if err != nil || len(bindings) != 2 {
		t.Fatalf("bindings = %d, %v", len(bindings), err)
	}

	// Replacing with one base removes the other: the call defines the exact
	// set, not an addition.
	if err := repo.ReplaceAgentBindings(ctx, agentID, []uuid.UUID{second.ID}); err != nil {
		t.Fatalf("bind one: %v", err)
	}
	bindings, err = repo.ListAgentBindings(ctx, agentID)
	if err != nil || len(bindings) != 1 || bindings[0].KBID != second.ID || bindings[0].KBName != "Two" {
		t.Fatalf("bindings after replace = %+v, %v", bindings, err)
	}
	ids, err := repo.BoundKnowledgeBaseIDs(ctx, agentID)
	if err != nil || len(ids) != 1 || ids[0] != second.ID {
		t.Fatalf("bound ids = %v, %v", ids, err)
	}

	// An unknown base is reported, and the failed call leaves the set intact.
	if err := repo.ReplaceAgentBindings(ctx, agentID, []uuid.UUID{uuid.New()}); !errors.Is(err, knowledgedom.ErrUnknownKnowledgeBase) {
		t.Fatalf("binding an unknown base = %v, want ErrUnknownKnowledgeBase", err)
	}
	if bindings, err := repo.ListAgentBindings(ctx, agentID); err != nil || len(bindings) != 1 {
		t.Fatalf("failed replace changed the bindings: %+v, %v", bindings, err)
	}

	// Clearing and deleting are both idempotent: deleting an agent must never
	// fail because it had (or did not have) bindings.
	if err := repo.ReplaceAgentBindings(ctx, agentID, nil); err != nil {
		t.Fatalf("clear bindings: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := repo.DeleteAgentBindings(ctx, agentID); err != nil {
			t.Fatalf("delete bindings call %d: %v", i+1, err)
		}
	}

	// Deleting a base cascades its bindings away.
	if err := repo.ReplaceAgentBindings(ctx, agentID, []uuid.UUID{first.ID}); err != nil {
		t.Fatalf("bind first: %v", err)
	}
	if err := repo.DeleteKnowledgeBase(ctx, first.ID); err != nil {
		t.Fatalf("delete base: %v", err)
	}
	if bindings, err := repo.ListAgentBindings(ctx, agentID); err != nil || len(bindings) != 0 {
		t.Fatalf("bindings survived the base deletion: %+v, %v", bindings, err)
	}
}
