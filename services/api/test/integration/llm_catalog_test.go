package integration_test

import (
	"context"
	"io/fs"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	llmcatalogdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/llmcatalog"
	pgRepo "github.com/InterstormPRO/interstorm/services/api/internal/repository/postgres"
	"github.com/InterstormPRO/interstorm/services/api/migrations"
)

// TestLLMCatalogRepositoryPostgres exercises the singleton migration, JSONB
// persistence, row locking, and idempotent reset against a disposable Postgres.
func TestLLMCatalogRepositoryPostgres(t *testing.T) {
	db := newMigrationTestDB(t)
	if _, err := db.ExecContext(t.Context(), `CREATE TABLE users (id UUID PRIMARY KEY)`); err != nil {
		t.Fatalf("create users fixture: %v", err)
	}
	migration, err := fs.ReadFile(migrations.FS, "000106_llm_catalog_settings.sql")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := db.ExecContext(t.Context(), string(migration)); err != nil {
			t.Fatalf("run catalog migration: %v", err)
		}
	}
	var rows int
	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM llm_catalog_settings`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Fatalf("singleton rows = %d, want 1", rows)
	}

	repo := pgRepo.NewLLMCatalogRepository(sqlx.NewDb(db, "pgx"))
	initial, err := repo.Get(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(initial.DisabledProviders) != 0 || len(initial.ModelOverrides) != 0 {
		t.Fatalf("initial overrides = %+v", initial)
	}

	actor := uuid.New()
	if _, err := db.ExecContext(t.Context(), `INSERT INTO users (id) VALUES ($1)`, actor); err != nil {
		t.Fatalf("create actor fixture: %v", err)
	}
	firstEntered := make(chan struct{})
	releaseFirst := make(chan struct{})
	secondStarted := make(chan struct{})
	secondEntered := make(chan struct{})
	firstDone := make(chan error, 1)
	secondDone := make(chan error, 1)
	go func() {
		_, err := repo.WithLock(context.Background(), func(row *llmcatalogdom.Overrides) (*llmcatalogdom.Overrides, error) {
			close(firstEntered)
			<-releaseFirst
			row.DisabledProviders = []string{"anthropic"}
			row.UpdatedAt = time.Now().UTC()
			row.UpdatedBy = &actor
			return row, nil
		})
		firstDone <- err
	}()
	<-firstEntered
	go func() {
		close(secondStarted)
		_, err := repo.WithLock(context.Background(), func(row *llmcatalogdom.Overrides) (*llmcatalogdom.Overrides, error) {
			close(secondEntered)
			row.ModelOverrides = map[string][]string{"openai": {"gpt-custom"}}
			return row, nil
		})
		secondDone <- err
	}()
	<-secondStarted
	select {
	case <-secondEntered:
		t.Fatal("second writer entered before the first row lock was released")
	case <-time.After(200 * time.Millisecond):
	}
	close(releaseFirst)
	if err := <-firstDone; err != nil {
		t.Fatalf("first update: %v", err)
	}
	select {
	case <-secondEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("second writer did not acquire the row lock")
	}
	if err := <-secondDone; err != nil {
		t.Fatalf("second update: %v", err)
	}

	stored, err := repo.Get(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(stored.DisabledProviders, []string{"anthropic"}) {
		t.Fatalf("disabled providers = %v", stored.DisabledProviders)
	}
	if !reflect.DeepEqual(stored.ModelOverrides, map[string][]string{"openai": {"gpt-custom"}}) {
		t.Fatalf("model overrides = %v", stored.ModelOverrides)
	}
	if stored.UpdatedBy == nil || *stored.UpdatedBy != actor {
		t.Fatalf("updated_by = %v, want %s", stored.UpdatedBy, actor)
	}

	for range 2 {
		_, err := repo.WithLock(t.Context(), func(row *llmcatalogdom.Overrides) (*llmcatalogdom.Overrides, error) {
			row.DisabledProviders = []string{}
			row.ModelOverrides = map[string][]string{}
			row.UpdatedAt = time.Now().UTC()
			row.UpdatedBy = nil
			return row, nil
		})
		if err != nil {
			t.Fatalf("reset: %v", err)
		}
	}
	reset, err := repo.Get(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(reset.DisabledProviders) != 0 || len(reset.ModelOverrides) != 0 {
		t.Fatalf("reset overrides = %+v", reset)
	}

	var count int
	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM llm_catalog_settings WHERE id = true`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("singleton rows after reset = %d", count)
	}
}
