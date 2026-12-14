package postgres

// The main-database half of task 4.6. kb-db has no foreign key to this
// database (the two have separate lifetimes and separate deployments), so the
// knowledge sync service reaches back through this adapter for the three
// questions it cannot answer from its own tables. It reads only: nothing in
// the mirror path may write to the main database.

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	docdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/doc"
	knowledgedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/knowledge"
)

// KnowledgeSyncSource implements knowledgedom.DocumentSource on top of the
// main database.
type KnowledgeSyncSource struct {
	db *sqlx.DB
}

// NewKnowledgeSyncSource returns an adapter reading db.
func NewKnowledgeSyncSource(db *sqlx.DB) *KnowledgeSyncSource {
	return &KnowledgeSyncSource{db: db}
}

// ListProjectDocuments returns the project's live documents as text. The
// flattening uses doc.ContentText — the same function the search index uses —
// so a mirrored document reads exactly as it does inside Interstorm PRO.
func (s *KnowledgeSyncSource) ListProjectDocuments(ctx context.Context, projectID uuid.UUID) ([]knowledgedom.ProjectDocument, error) {
	var rows []struct {
		ID        uuid.UUID        `db:"id"`
		Title     string           `db:"title"`
		Content   *json.RawMessage `db:"content"`
		UpdatedAt time.Time        `db:"updated_at"`
	}
	if err := s.db.SelectContext(ctx, &rows, `
		SELECT id, title, content, updated_at FROM documents
		WHERE project_id = $1 AND deleted_at IS NULL
		ORDER BY position ASC, title ASC, id ASC`, projectID); err != nil {
		return nil, fmt.Errorf("knowledge sync source: list project documents: %w", err)
	}
	out := make([]knowledgedom.ProjectDocument, 0, len(rows))
	for _, row := range rows {
		var raw json.RawMessage
		if row.Content != nil {
			raw = *row.Content
		}
		out = append(out, knowledgedom.ProjectDocument{
			ID:        row.ID,
			Title:     row.Title,
			Text:      docdom.ContentText(raw),
			UpdatedAt: row.UpdatedAt,
		})
	}
	return out, nil
}

// ProjectExists reports whether the project is still there.
func (s *KnowledgeSyncSource) ProjectExists(ctx context.Context, id uuid.UUID) (bool, error) {
	var exists bool
	if err := s.db.GetContext(ctx, &exists,
		`SELECT EXISTS(SELECT 1 FROM projects WHERE id = $1)`, id); err != nil {
		return false, fmt.Errorf("knowledge sync source: project exists: %w", err)
	}
	return exists, nil
}

// ExistingAgentIDs answers which of the ids are still agents. The reconcile
// pass uses the complement to find bindings a deleted agent left behind.
func (s *KnowledgeSyncSource) ExistingAgentIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	existing := make(map[uuid.UUID]bool, len(ids))
	if len(ids) == 0 {
		return existing, nil
	}
	raw := make([]string, len(ids))
	for i, id := range ids {
		raw[i] = id.String()
	}
	var found []uuid.UUID
	if err := s.db.SelectContext(ctx, &found,
		`SELECT id FROM agents WHERE id = ANY($1::uuid[])`, raw); err != nil {
		return nil, fmt.Errorf("knowledge sync source: existing agents: %w", err)
	}
	for _, id := range found {
		existing[id] = true
	}
	return existing, nil
}
