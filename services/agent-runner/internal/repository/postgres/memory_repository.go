package postgres

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

// MemoryRepository reads an agent's long-term memory for a chat turn — the
// facts an agent chose to keep across conversations (see
// services/api/migrations/000095_agent_memories.sql, which owns the schema).
//
// agent-runner reads the table directly rather than through services/api for
// the same reason it reads agent_conversation_events directly: recall happens
// inside the turn, on the critical path of every message, and a second HTTP
// hop plus an agent API key would buy nothing — the row is already scoped to
// (agent, project) and there is no authorization decision left to make.
type MemoryRepository struct {
	db *sqlx.DB
}

// NewMemoryRepository builds a MemoryRepository backed by db.
func NewMemoryRepository(db *sqlx.DB) *MemoryRepository {
	return &MemoryRepository{db: db}
}

// Memory is one recalled fact. Content is pasted into the system prompt
// verbatim, which is why the API stores it as a self-contained sentence.
type Memory struct {
	ID      uuid.UUID `db:"id"`
	Content string    `db:"content"`
}

// RecallMemories returns up to limit of the agent's memories that share words
// with query, best match first.
//
// Matching is deliberately keyword-based rather than a whole-query substring:
// a user's message is a sentence, and a memory would almost never contain the
// entire sentence. Each distinct word of four or more characters is matched
// case-insensitively against the memory's text, and a memory matching more of
// those words ranks higher; ties go to the newest.
//
// projectID nil means the global (project-less) scope, matched with IS NULL —
// never "any project" — so one project's memories cannot surface in another
// through a global agent invited into both. An empty query recalls nothing:
// pasting an arbitrary sample of memories into every prompt would be noise.
func (r *MemoryRepository) RecallMemories(ctx context.Context, agentID uuid.UUID, projectID *uuid.UUID, query string, limit int) ([]Memory, error) {
	words := recallWords(query)
	if len(words) == 0 || limit <= 0 {
		return nil, nil
	}

	scope := " AND m.project_id IS NULL"
	args := []any{agentID.String(), words}
	if projectID != nil {
		scope = " AND m.project_id = $2"
		args = []any{agentID.String(), projectID.String(), words}
	}
	limitArg := len(args) + 1
	args = append(args, limit)

	memories := []Memory{}
	err := r.db.SelectContext(ctx, &memories, fmt.Sprintf(`
		SELECT m.id, m.content
		FROM agent_memories m
		CROSS JOIN unnest($%d::text[]) AS w
		WHERE m.agent_id = $1%s
		  AND strpos(lower(m.content), lower(w)) > 0
		GROUP BY m.id, m.content, m.created_at
		ORDER BY count(*) DESC, m.created_at DESC
		LIMIT $%d`, wordsArgIndex(projectID), scope, limitArg), args...)
	if err != nil {
		return nil, fmt.Errorf("postgres: recall memories for agent %s: %w", agentID, err)
	}
	return memories, nil
}

// wordsArgIndex returns the placeholder position of the keywords array: $2
// for a global scope (only agent_id precedes it), $3 when a project is
// bound first.
func wordsArgIndex(projectID *uuid.UUID) int {
	if projectID == nil {
		return 2
	}
	return 3
}

// recallWords extracts the distinct, lowercase-insensitive words worth
// matching on: four characters or more, so "the", "and", "for" and the like
// never count as a match, capped at eight so one long message can't turn into
// an enormous query.
func recallWords(query string) []string {
	seen := make(map[string]bool)
	words := make([]string, 0, 8)
	for _, field := range strings.Fields(strings.ToLower(query)) {
		word := strings.Trim(field, ".,;:!?()[]{}\"'`«»—–-…")
		if len([]rune(word)) < 4 || seen[word] {
			continue
		}
		seen[word] = true
		words = append(words, word)
		if len(words) == 8 {
			break
		}
	}
	return words
}

// TouchMemories marks memories as just recalled, so the settings screen can
// show what the agent actually relies on. Best-effort by contract: callers
// log and ignore a failure rather than failing the turn.
func (r *MemoryRepository) TouchMemories(ctx context.Context, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	strs := make([]string, 0, len(ids))
	for _, id := range ids {
		strs = append(strs, id.String())
	}
	_, err := r.db.ExecContext(ctx, `UPDATE agent_memories SET last_used_at = now() WHERE id = ANY($1::uuid[])`, strs)
	if err != nil {
		return fmt.Errorf("postgres: touch memories: %w", err)
	}
	return nil
}
