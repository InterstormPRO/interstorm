// Package kbdb owns the knowledge-base (vector) database.
//
// kb-db is a separate PostgreSQL instance from the main one (see config.KBConfig
// and docs/architecture/knowledge-base.md) for two reasons the customer
// requires: agent tools that reach the main database must never be able to
// read or write vectors, and the search path must not be able to write at all.
//
// The package therefore keeps two pools with different roles:
//
//	App    — kb_app, schema owner. Runs the migrations in migrations-kb and
//	         performs every write (ingestion, bindings, deletes).
//	Reader — kb_reader, SELECT only. Search and the rag_* tools.
//
// VerifyReader proves the split at startup: if the reader can write, the API
// refuses to boot rather than quietly running search with write access.
package kbdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"testing/fstest"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"

	"github.com/InterstormPRO/interstorm/services/api/internal/platform/database"
	migrationskb "github.com/InterstormPRO/interstorm/services/api/migrations-kb"
)

// dimensionPlaceholder is substituted in every migration file before it
// executes. Keeping it in the SQL rather than in Go formatting lets the
// column definition and its own doc comment stay together.
const dimensionPlaceholder = "{{embedding_dim}}"

// DimensionMetaKey is the kb_meta row recording the width the tables were
// created with.
const DimensionMetaKey = "embedding_dim"

// writeProbeKey is the kb_meta key VerifyReader tries (and must fail) to
// insert. Any key would do; a fixed one keeps failed probes visible if a
// crash ever leaves one behind.
const writeProbeKey = "__kb_reader_write_probe"

// Config carries the two DSNs from config.KBConfig.
type Config struct {
	AppDSN    string
	ReaderDSN string
}

// DB is the pair of connection pools over kb-db.
type DB struct {
	// App is the kb_app pool: migrations and writes.
	App *sqlx.DB
	// Reader is the kb_reader pool: SELECT only.
	Reader *sqlx.DB
}

// Open connects both pools and verifies each one. It does not migrate; see
// Migrate.
func Open(ctx context.Context, cfg Config, log *slog.Logger) (*DB, error) {
	if cfg.AppDSN == "" || cfg.ReaderDSN == "" {
		return nil, errors.New("kbdb: both KB_APP_DSN and KB_READER_DSN are required")
	}

	app, err := database.Open(database.Config{DSN: cfg.AppDSN}, log.With("database", "kb-db (kb_app)"))
	if err != nil {
		return nil, fmt.Errorf("kbdb: open kb_app: %w", err)
	}
	reader, err := database.Open(database.Config{DSN: cfg.ReaderDSN}, log.With("database", "kb-db (kb_reader)"))
	if err != nil {
		_ = app.Close()
		return nil, fmt.Errorf("kbdb: open kb_reader: %w", err)
	}
	// database.Open pings with its own background context; ping once more on
	// the caller's so a boot that is already shutting down does not proceed.
	if err := reader.PingContext(ctx); err != nil {
		_ = app.Close()
		_ = reader.Close()
		return nil, fmt.Errorf("kbdb: ping kb_reader: %w", err)
	}

	return &DB{App: app, Reader: reader}, nil
}

// Close releases both pools.
func (db *DB) Close() error {
	return errors.Join(db.App.Close(), db.Reader.Close())
}

// Migrate applies migrations-kb as kb_app with the given embedding dimension
// and then verifies the stored width. It is safe to call on every boot: the
// runner records applied files in this database's own schema_migrations
// ledger, and the advisory lock serializes concurrent instances.
//
// A dimension change after the first boot is refused rather than silently
// ignored: the vector column cannot be resized without re-embedding every
// chunk, and returning similarity scores across two widths would be garbage.
func (db *DB) Migrate(ctx context.Context, dimension int) error {
	if dimension <= 0 {
		return fmt.Errorf("kbdb: invalid embedding dimension %d", dimension)
	}

	var hasVector bool
	if err := db.App.GetContext(ctx, &hasVector, `SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'vector')`); err != nil {
		return fmt.Errorf("kbdb: check pgvector: %w", err)
	}
	if !hasVector {
		return errors.New("kbdb: the vector extension is not installed in kb-db; deploy/kb/init-kb-db.sh creates it (pgvector is not a trusted extension, so it needs a superuser)")
	}

	fsys, err := renderMigrations(dimension)
	if err != nil {
		return err
	}
	if err := database.RunMigrationsFS(db.App.DB, fsys); err != nil {
		return fmt.Errorf("kbdb: migrate: %w", err)
	}
	return db.EnsureDimension(ctx, dimension)
}

// EnsureDimension checks that kb_chunks.embedding really has the width the
// configured provider produces, and records it in kb_meta. Exported so a boot
// sequence that migrated in a previous step can still verify the provider
// against it.
func (db *DB) EnsureDimension(ctx context.Context, dimension int) error {
	var columnType sql.NullString
	err := db.App.GetContext(ctx, &columnType, `
		SELECT format_type(a.atttypid, a.atttypmod)
		FROM pg_attribute a
		WHERE a.attrelid = to_regclass('public.kb_chunks')
		  AND a.attname = 'embedding'
		  AND NOT a.attisdropped`)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("kbdb: kb_chunks.embedding does not exist after migration; kb-db is not the database this binary expects")
	}
	if err != nil {
		return fmt.Errorf("kbdb: read kb_chunks.embedding type: %w", err)
	}

	want := fmt.Sprintf("vector(%d)", dimension)
	if columnType.String != want {
		return fmt.Errorf(
			"kbdb: kb_chunks.embedding is %s but the configured embedding provider produces %s — "+
				"restore the previous provider/model, or recreate the knowledge base database and re-ingest (chunks must be embedded with one width)",
			columnType.String, want)
	}

	if _, err := db.App.ExecContext(ctx, `
		INSERT INTO kb_meta (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`,
		DimensionMetaKey, strconv.Itoa(dimension)); err != nil {
		return fmt.Errorf("kbdb: record %s: %w", DimensionMetaKey, err)
	}
	return nil
}

// VerifyReader proves the reader role is what the security model assumes:
// SELECT works, INSERT is rejected with insufficient_privilege. Any other
// outcome — including a successful write — is fatal for the whole service.
func (db *DB) VerifyReader(ctx context.Context) error {
	var n int
	if err := db.Reader.GetContext(ctx, &n, `SELECT count(*) FROM kb_chunks`); err != nil {
		return fmt.Errorf("kbdb: kb_reader cannot select from kb_chunks; check deploy/kb/init-kb-db.sh's grants: %w", err)
	}

	_, err := db.Reader.ExecContext(ctx, `
		INSERT INTO kb_meta (key, value) VALUES ($1, 'probe')
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, writeProbeKey)
	if err == nil {
		// Clean up after the probe so the only trace is the refusal below.
		_, _ = db.App.ExecContext(ctx, `DELETE FROM kb_meta WHERE key = $1`, writeProbeKey)
		return errors.New("kbdb: kb_reader can write to kb-db — the read-only split is not enforced, refusing to start search with write access")
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "42501" {
		return nil
	}
	return fmt.Errorf("kbdb: kb_reader write probe failed unexpectedly (want insufficient_privilege): %w", err)
}

// renderMigrations substitutes the embedding width into every embedded file
// and hands the result to the shared migration runner. testing/fstest is the
// standard library's in-memory fs.FS implementation; it is not test-only, it
// is simply the least code that satisfies the fs.ReadDir/fs.ReadFile the
// runner uses.
func renderMigrations(dimension int) (fs.FS, error) {
	entries, err := fs.ReadDir(migrationskb.FS, ".")
	if err != nil {
		return nil, fmt.Errorf("kbdb: read migrations: %w", err)
	}

	width := strconv.Itoa(dimension)
	rendered := fstest.MapFS{}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".sql" {
			continue
		}
		data, err := fs.ReadFile(migrationskb.FS, entry.Name())
		if err != nil {
			return nil, fmt.Errorf("kbdb: read migration %q: %w", entry.Name(), err)
		}
		rendered[entry.Name()] = &fstest.MapFile{
			Data: []byte(strings.ReplaceAll(string(data), dimensionPlaceholder, width)),
		}
	}
	return rendered, nil
}
