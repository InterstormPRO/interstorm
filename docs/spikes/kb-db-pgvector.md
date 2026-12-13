# Spike 0.3 — the knowledge-base database on pgvector, with its own roles

**Status:** done. The decisions below are the ones in the shipped deployment
(`deploy/docker-compose.*.yml`, `deploy/kb/init-kb-db.sh`,
`services/api/migrations-kb/`), recorded here because phase 4 depends on them.

**Question:** can RAG live in a second Postgres container on pgvector without
touching the main database's provisioning, privileges or migration path?

**Answer:** yes, and it must — `vector` is not a trusted extension, so it can only be
created by a superuser, which the API's own role deliberately is not.

## Decisions

- **A separate container, not an extension of the main `db`.** `pgvector/pgvector:pg17`,
  database `interstorm_kb`, volume `kb_data`. Keeping it apart means the main database's
  role, backups and migration chain stay free of the extension, and the whole kb-db can
  be dropped and re-ingested without side effects.
- **Two roles, neither a superuser.** `kb_app` owns the database (so it has `CREATE`
  on `public` through `pg_database_owner`) and is what the API migrates and writes
  with; `kb_reader` is `SELECT`-only and is what search runs as. `PUBLIC` loses
  `CONNECT` and `CREATE` on the schema.
- **Extensions created once by the superuser**, in `deploy/kb/init-kb-db.sh`, which the
  image runs from `/docker-entrypoint-initdb.d` on the first boot of an empty data
  directory: `CREATE EXTENSION IF NOT EXISTS vector;` and `pg_trgm`. The script is
  idempotent and re-run by `install.sh`/`upgrade.sh`, because Docker's entrypoint does
  not touch a data directory that already exists — that is exactly when the roles are
  missing. The Helm chart carries the identical script as a ConfigMap (Helm cannot read
  files outside the chart), so the two copies have to be kept in step.
- **Schema** (`migrations-kb/000001_knowledge_base.sql`): `knowledge_bases`,
  `kb_documents`, `kb_chunks`, `agent_kb_bindings`, `kb_meta`. `kb_chunks.embedding` is
  `vector({{embedding_dim}})`, `kb_chunks.content` has a `gin_trgm_ops` index, and the
  HNSW index is `vector_cosine_ops` with `m = 16, ef_construction = 64`, partial on
  `embedding IS NOT NULL`. Readiness (`documents.status = 'ready'`) is enforced by a
  join, not by the index predicate — a partial index may only reference its own table.
- **The dimension is a template, checked at start-up.** `kbdb.Migrate` renders
  `{{embedding_dim}}` from `embedding_settings.dimension` in the main database and then
  compares `format_type(atttypid, atttypmod)` against `vector(N)`; a mismatch is a hard
  error naming both widths. Silently accepting a wrong-width column would produce
  meaningless cosine scores, so the API refuses to start instead. Changing to a
  provider with a different dimension therefore means a fresh kb-db plus re-ingest.
- **Lexical fallback stays.** pg_trgm + `ILIKE` answers when no embedding provider is
  configured or the query is purely lexical. Task 4.7 (hybrid ranking) is postponed,
  but the fallback it would build on is already in the schema.

## What was not needed

No benchmark. Vectors here are measured in thousands of chunks per knowledge base, far
below the point where HNSW parameters or a different index type would matter; the
numbers to revisit are the ones in [perf/chat-tab.md](../perf/chat-tab.md), and the
search path already reports whether an answer came from the vector or the lexical leg.

## Evidence

- `deploy/kb/init-kb-db.sh` — roles, ownership, grants, extensions, and the comment on
  why a superuser is unavoidable.
- `deploy/docker-compose.{dev,prod,e2e}.yml` — the `kb` service, its healthcheck
  (`pg_isready -U kb_app`), and the mount of the init script.
- `services/api/migrations-kb/000001_knowledge_base.sql` — schema, both indexes, the
  dimension placeholder.
- [architecture/knowledge-base.md](../architecture/knowledge-base.md) — the full
  description, including the start-up sequence and the ingestion pipeline.
