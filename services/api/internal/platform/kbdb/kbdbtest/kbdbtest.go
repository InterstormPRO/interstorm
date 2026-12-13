// Package kbdbtest creates a disposable knowledge-base database for tests.
//
// It is not a test file itself so that both internal/platform/kbdb and
// internal/repository/postgres can use it without duplicating the setup. It
// needs a PostgreSQL superuser connection, because creating roles and the
// pgvector extension are superuser-only operations -- exactly what
// deploy/kb/init-kb-db.sh does in a real deployment.
//
// Point INTERSTORM_TEST_KB_PG_DSN at a throwaway cluster only: the helper alters the
// passwords of the cluster-wide kb_app and kb_reader roles.
package kbdbtest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib" // register the "pgx" driver
	"github.com/jmoiron/sqlx"

	"github.com/InterstormPRO/interstorm/services/api/internal/platform/kbdb"
)

const (
	appRole        = "kb_app"
	readerRole     = "kb_reader"
	appPassword    = "kb-app-test-password"
	readerPassword = "kb-reader-test-password"

	// Dimension is deliberately tiny and unrelated to any shipped model: the
	// tests care that the width is fixed and enforced, not what it is, and a
	// short vector keeps inserts readable.
	Dimension = 8
)

// New creates a fresh database owned by kb_app, installs the extensions,
// opens both pools and applies migrations-kb with Dimension. Everything is
// dropped when the test ends.
func New(t *testing.T) *kbdb.DB {
	t.Helper()

	adminDSN := os.Getenv("INTERSTORM_TEST_KB_PG_DSN")
	if adminDSN == "" {
		t.Skip("INTERSTORM_TEST_KB_PG_DSN not set; skipping kb-db integration test")
	}

	admin, err := sqlx.Open("pgx", adminDSN)
	if err != nil {
		t.Fatalf("open admin db: %v", err)
	}
	t.Cleanup(func() { _ = admin.Close() })

	ctx := context.Background()
	var isSuper bool
	if err := admin.GetContext(ctx, &isSuper, `SELECT rolsuper FROM pg_roles WHERE rolname = current_user`); err != nil {
		t.Fatalf("check admin role: %v", err)
	}
	if !isSuper {
		t.Fatalf("INTERSTORM_TEST_KB_PG_DSN must connect as a superuser (roles and pgvector need one)")
	}

	// Roles are cluster-wide, so they exist after the first test in the
	// process; setting the password unconditionally keeps every run
	// independent of how the cluster was started.
	for _, role := range []struct{ name, password string }{
		{appRole, appPassword},
		{readerRole, readerPassword},
	} {
		var exists bool
		if err := admin.GetContext(ctx, &exists, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)`, role.name); err != nil {
			t.Fatalf("check role %s: %v", role.name, err)
		}
		stmt := fmt.Sprintf(`CREATE ROLE %s LOGIN PASSWORD %s`, quoteIdent(role.name), quoteLiteral(role.password))
		if exists {
			stmt = fmt.Sprintf(`ALTER ROLE %s WITH LOGIN PASSWORD %s`, quoteIdent(role.name), quoteLiteral(role.password))
		}
		configureRole(t, admin, stmt, role.name, role.password)
	}

	name := "kb_test_" + uuid.NewString()[:8]
	if _, err := admin.ExecContext(ctx, fmt.Sprintf(`CREATE DATABASE %s OWNER %s`, quoteIdent(name), quoteIdent(appRole))); err != nil {
		t.Fatalf("create test database: %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(context.Background(), fmt.Sprintf(`DROP DATABASE IF EXISTS %s WITH (FORCE)`, quoteIdent(name)))
	})

	appDSN, err := dsnFor(adminDSN, name, appRole, appPassword)
	if err != nil {
		t.Fatalf("build kb_app dsn: %v", err)
	}
	readerDSN, err := dsnFor(adminDSN, name, readerRole, readerPassword)
	if err != nil {
		t.Fatalf("build kb_reader dsn: %v", err)
	}
	adminTargetDSN, err := dsnFor(adminDSN, name, "", "")
	if err != nil {
		t.Fatalf("build admin dsn: %v", err)
	}

	// pgvector is not a trusted extension, and extensions are per-database, so
	// the fresh database needs its own copy of both.
	ext, err := sqlx.Open("pgx", adminTargetDSN)
	if err != nil {
		t.Fatalf("open test database as admin: %v", err)
	}
	if _, err := ext.ExecContext(ctx, `CREATE EXTENSION IF NOT EXISTS vector; CREATE EXTENSION IF NOT EXISTS pg_trgm`); err != nil {
		_ = ext.Close()
		t.Fatalf("install extensions: %v", err)
	}
	_ = ext.Close()

	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := kbdb.Open(ctx, kbdb.Config{AppDSN: appDSN, ReaderDSN: readerDSN}, quiet)
	if err != nil {
		t.Fatalf("open kbdb: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	if err := db.Migrate(ctx, Dimension); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// configureRole creates or updates one cluster-wide role.
//
// Roles live outside the per-test database, so two test packages running in
// parallel (go test runs packages concurrently) both create or re-password the
// same two roles. PostgreSQL resolves that race by failing one of them —
// duplicate_object when both tried to create, "tuple concurrently updated"
// when both altered the same catalog row. Both outcomes mean the other process
// did this exact work, so they are retried or translated instead of failing
// the test.
func configureRole(t *testing.T, admin *sqlx.DB, stmt, name, password string) {
	t.Helper()
	ctx := context.Background()
	alter := fmt.Sprintf(`ALTER ROLE %s WITH LOGIN PASSWORD %s`, quoteIdent(name), quoteLiteral(password))
	for attempt := 0; attempt < 8; attempt++ {
		if _, err := admin.ExecContext(ctx, stmt); err != nil {
			var pgErr *pgconn.PgError
			switch {
			case errors.As(err, &pgErr) && pgErr.Code == "42710": // duplicate_object: the other process created it
				stmt = alter
				continue
			case errors.As(err, &pgErr) && pgErr.Code == "XX000": // tuple concurrently updated
				time.Sleep(time.Duration(attempt+1) * 50 * time.Millisecond)
				continue
			default:
				t.Fatalf("configure role %s: %v", name, err)
			}
		}
		return
	}
	t.Fatalf("configure role %s: still contending with another test process", name)
}

// dsnFor rewrites the admin DSN's database and credentials. An empty user
// keeps the original credentials (the superuser, used to install extensions).
func dsnFor(adminDSN, database, user, password string) (string, error) {
	u, err := url.Parse(adminDSN)
	if err != nil {
		return "", err
	}
	u.Path = "/" + database
	if user != "" {
		u.User = url.UserPassword(user, password)
	}
	return u.String(), nil
}

// Identifiers and literals below are package constants and a freshly generated
// database name, never caller input; quoting them is still how a PostgreSQL
// statement has to be built, since parameters cannot stand in for either.
func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func quoteLiteral(s string) string { return `'` + strings.ReplaceAll(s, `'`, `''`) + `'` }
