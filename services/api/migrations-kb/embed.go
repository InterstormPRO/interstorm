// Package migrationskb embeds the schema of the knowledge-base database
// (kb-db), which is a separate PostgreSQL instance from the main one — see
// internal/platform/kbdb and docs/architecture/knowledge-base.md.
//
// The files are not applied directly: kbdb renders {{embedding_dim}} from the
// configured embedding provider first, because pgvector needs a fixed column
// width that cannot be discovered from the data.
package migrationskb

import "embed"

// FS holds all *.sql files from this directory.
//
//go:embed *.sql
var FS embed.FS
