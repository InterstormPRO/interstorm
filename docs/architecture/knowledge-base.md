# Knowledge Base (kb-db)

Interstorm PRO stores retrieval-augmented-generation (RAG) data — knowledge bases, their
documents, chunks and chunk embeddings — in a **separate PostgreSQL instance**
with the `pgvector` extension. This document describes that database, the roles
that guard it, the ingestion pipeline that fills it, and how the API provisions
it at start-up. The schema itself lives in `services/api/migrations-kb/`; the
search tools built on top are described in
[Phase 4 RAG design](../ai-agent/overview.md).

## Why a separate database

Two requirements shape the design:

1. **Tool isolation.** Agent tools execute arbitrary LLM-authored code against
   the main database (through the MCP server). If vectors lived there, a tool
   could read every embedding in the workspace, and a prompt-injection could
   exfiltrate documents the caller may not see.
2. **Read/write separation for search.** Similarity search must not be able to
   write. Search runs under a role that has `SELECT` and nothing else, so a bug
   in the search path cannot corrupt the index.

A separate instance also keeps HNSW index maintenance, `ALTER TABLE ... vector(N)`
migrations and `VACUUM` away from the transactional database.

## Roles

The instance defines two login roles and nothing else:

| Role | Owns | Used by | Can write |
|---|---|---|---|
| `kb_app` | the `public` schema (database owner) | migrations, ingestion, bindings, deletes | yes |
| `kb_reader` | — | search, `rag_search` / `rag_list_documents` | no |

`kb_reader` receives `USAGE` on the schema, `SELECT` on existing tables and
`ALTER DEFAULT PRIVILEGES` so tables created by later migrations are readable
automatically. `deploy/kb/init-kb-db.sh` also `REVOKE`s `CREATE` on the schema
from `PUBLIC`.

The split is enforced in three places: at the grant level (above), at the type
level (`domain/knowledge.Repository` is the write surface; the search path takes
a reader-only handle), and at start-up — `kbdb.VerifyReader` runs a `SELECT`
and then attempts an `INSERT`, and the API refuses to boot unless that insert
fails with SQLSTATE `42501`. A misconfigured reader that can write is a
configuration error, not a warning.

## Schema

`services/api/migrations-kb/000001_knowledge_base.sql` creates:

- `knowledge_bases` — name (unique per workspace, case-insensitive), description
  and the chunking parameters (`chunk_size` default 800, `chunk_overlap` default
  150 tokens). `owner_project_id` (`migrations-kb/000004`) is the optional
  owning project: `NULL` means workspace-wide, a value means that project owns
  the base. `project_id` is unrelated — it is the project whose documents the
  base mirrors.
- `kb_documents` — one row per ingested source: `source_type`
  (`upload` / `project_doc` / `web`), `source_ref` (file id, project doc id or
  URL), `mime`, size, `sha256`, `storage_key` (the object-store key of an
  upload, added by `000002_document_storage.sql`), processing `status`
  (`pending` / `processing` / `ready` / `failed`), `error`, `chunk_count`,
  `processed_at`.
- `kb_chunks` — ordered `chunk_index`, `content`, optional `heading`,
  `token_count` and `embedding vector(N)`.
- `agent_kb_bindings` — agent ↔ knowledge base, `UNIQUE (agent_id, kb_id)`.
  Agent ids are owned by the main database, so this table intentionally has no
  foreign key to it.
- `kb_meta` — key/value bookkeeping, currently the applied embedding dimension.

Indexes: `hnsw (embedding vector_cosine_ops)` (partial, `WHERE embedding IS NOT
NULL`), a GIN trigram index on `content` for lexical lookups, plus the
`(kb_id, document_id, chunk_index)` access paths. Search joins `kb_documents`
on `status = 'ready'`, so the HNSW predicate does not need to duplicate that
condition (it cannot reference another table anyway).

Deduplication is a schema contract, not application logic:

- `(kb_id, source_type, source_ref) WHERE source_ref IS NOT NULL` — the same
  source file or URL cannot be ingested twice into one knowledge base;
- `(kb_id, sha256) WHERE source_ref IS NULL` — identical uploads collapse.

## Ownership and routes

A base is either workspace-wide (`owner_project_id IS NULL`) or owned by one
project. Uniqueness follows ownership: `(workspace_id, lower(name)) WHERE
owner_project_id IS NULL` for the shared rows and `(workspace_id,
owner_project_id, lower(name)) WHERE owner_project_id IS NOT NULL` for the
project rows, so two projects may each keep a base called "Handbook".

The workspace routes (`/knowledge-bases/…`) stay on `settings:write` and list
the shared bases only. The project routes (`/projects/{id}/knowledge-bases/…`)
are gated on `connections:read` / `connections:write`: the list returns the
shared bases plus the project's own, and only the project's own can be changed,
filled with documents or given sources — another project's id answers 404. The
sync mirror and the reconcile pass remain workspace-admin actions, since they
cross project boundaries by design.

## Embedding dimension

`pgvector` columns need a fixed width, so the migration contains the placeholder
`{{embedding_dim}}`. `kbdb.Migrate` renders it from the dimension stored in the
main database's embedding settings (`embedding_settings.dimension`) and then
compares `format_type(atttypid, atttypmod)` against `vector(N)`. A mismatch is a
hard error naming both widths: the alternative — a silent wrong-width column —
produces meaningless cosine scores instead of an error.

Changing the embedding provider to one with a different dimension therefore
requires a fresh kb-db (drop the `kb_chunks` table or the database) and a
re-ingest; the API refuses to start until the two agree.

## Ingestion pipeline (task 4.3)

An upload never blocks on parsing or on the embedding provider. It is copied
into the object store the rest of the app uses, queued as a `pending` row, and
turned into chunks by a background worker:

1. **Upload** — `ingest.Pipeline.AddUpload` checks the size (`20 MiB`) and the
   format, hashes the bytes, and looks the hash up. Content the base already
   holds is a no-op (the existing document is returned); a previously *failed*
   copy is requeued rather than duplicated, so retrying a provider outage is
   just uploading the same file again. A new file is written to
   `kb/<kb_id>/<document_id>/<name>` and inserted as `pending`.
2. **Claim** — `kb_documents.status` *is* the queue. `ClaimPendingDocument`
   moves one row to `processing` with `FOR UPDATE SKIP LOCKED`, so every API
   replica runs the worker without a lock service and no document is handed to
   two workers. A row left in `processing` for more than ten minutes (a worker
   that died mid-document) is reclaimed.
3. **Process** — download, verify the `sha256` against the row (detects a
   corrupted or replaced object), parse, chunk with the base's `chunk_size` /
   `chunk_overlap`, embed in batches of 64 with three attempts, and hand the
   result to `ReplaceDocumentChunks`.
4. **Replace** — one transaction deletes the document's old chunks, inserts the
   new embedded ones and flips the status to `ready` (with `chunk_count`,
   `mime` and `processed_at`). A crash can therefore leave the *previous* chunk
   set and status untouched, or the row `processing` (recovered by the stale
   branch) — never a half-replaced document.
5. **Failure** — the reason is stored on the row (first 1 KB) and the status
   becomes `failed`. The UI's “re-process” button and re-uploading the file are
   the two ways back to `pending`; unsupported formats and empty documents fail
   immediately because a retry cannot change the outcome.

Parsing lives in `internal/ingest/parse.go`: `txt` / `md` / `csv` / `json` are
read directly, HTML is stripped of tags with scripts and styles removed, PDF
text is extracted with `github.com/ledongthuc/pdf` (MIT), and DOCX is unzipped
and read from `word/document.xml` with the standard library only. Chunking
(`internal/ingest/chunk.go`) targets ~800 tokens with ~150 of overlap, prefers
paragraph and heading boundaries, and measures tokens with a documented
estimate rather than shipping a BPE vocabulary. The worker itself is
`internal/worker/knowledge_ingest_worker.go`.

## Search (task 4.4)

The query path is a separate port from the write path, because it runs as a
different role. `domain/knowledge.Reader` is implemented by
`postgres.KnowledgeReader`, which is built on the **reader** pool only:

| Port | Pool / role | Used by |
|---|---|---|
| `Repository` | `kb_app` | KB CRUD, documents, chunks, bindings, ingestion |
| `Reader` | `kb_reader` | `BoundKnowledgeBaseIDs`, `SearchChunks`, `LexicalChunks`, `ListAgentDocuments` |

`internal/service/rag.Service` is the only caller of the reader, and it makes
two promises to every caller above it:

1. **Binding first.** Every search starts from
   `BoundKnowledgeBaseIDs(agent)`; the SQL below only ever receives that
   set. Naming a base the agent is not bound to is `ErrNotBound` (HTTP 403),
   never an empty result that looks like "no match". There is no code path
   that lets one agent read another's base, whatever the user's own
   permissions are.
2. **Always an answer.** The turn must not fail because the library is
   unavailable or empty. An agent with no bindings returns an empty list
   without embedding anything (zero cost per turn), and any embedding
   failure falls back to the lexical search.

Semantic search is `1 - (c.embedding <=> $1::vector)` over `kb_chunks` joined
to `kb_documents` (`status = 'ready'`) and `knowledge_bases` (for the citation's
name), `ORDER BY` cosine distance `LIMIT top_k`. `top_k` defaults to **5** and
is capped at 20.

The lexical fallback (`LexicalChunks`) runs on the same bases under the same
role: `content ILIKE '%…%'` with LIKE metacharacters escaped, ranked by
`pg_trgm`'s `similarity()`. It is used when no embedder is configured, the
provider call fails, or pgvector rejects the vector width (SQLSTATE 22000 —
the configured dimension and the model's output disagree); results carry
`lexical: true`, so a client never compares a trigram score with a cosine one.

### HTTP

Both routes sit in the agent self-service group and are authorized by the
agent's **own** API key — the same pattern as `/agents/me/memories`:

| Route | Purpose |
|---|---|
| `POST /api/v1/agents/me/rag/search` | `{query, kb_id?, top_k?}` → `{items, top_k}` |
| `GET /api/v1/agents/me/rag/documents?kb_id=` | the documents behind the bound bases |

A fragment carries everything a citation needs — `chunk_id`, `document_id`,
`kb_id`, `kb_name`, `source_name`, `source_url`, `heading`, `chunk_index`,
`content`, `score` — so showing a source never costs a second query.

### Agent modes

`agents.rag_mode` (migration `000100_agent_rag_mode.sql`) is `off` by default
and `auto` as the opt-in, and is accepted only on a chat agent (`PATCH
/projects/{id}/agents/{id}` or the global sibling; any other type gets
`AGENT_FIELD_NOT_SUPPORTED_FOR_TYPE`, an unknown value
`AGENT_RAG_MODE_INVALID`).

- **off** — the model decides: `rag_search` is in its tool list.
- **auto** — `agent-runner`'s chat loop searches with the user's message
  before the first model call and appends a **Sources** section with the top
  5 fragments, numbered for citation (see
  [chat-agent.md](../ai-agent/chat-agent.md#knowledge-bases-rag)).

Both modes reach the knowledge base through the same two layers: the
`rag_search` / `rag_list_documents` MCP tools and the runner's `ragclient`
both call the HTTP routes above with the agent's own key. Nothing outside
`services/api` holds `KB_READER_DSN`, so the binding filter and the reader
credentials have exactly one implementation.

### Tests

`internal/service/rag/service_pg_test.go` runs against a real kb-db through
`kbdbtest` and the **reader** pool (so the `kb_reader` grants are the ones
exercised), with a fake embedder standing in for the provider:

- ranking over a bound base, and the citation fields a fragment carries;
- an agent bound to base A never sees B, and naming B is `ErrNotBound`;
- provider down / wrong vector width / no match → lexical fallback, then an
  honest empty result; a blank query is `ErrQueryRequired`;
- no bindings → the embedder is never called;
- `ListAgentDocuments` reports only bound bases.

## Start-up sequence

`bootstrap/app.go`, only when `KB_APP_DSN` and `KB_READER_DSN` are both set:

1. open both pools (`kbdb.Open` pings the reader with the caller's context);
2. read the configured embedding dimension from the main database;
3. apply the embedded migrations under the usual advisory lock;
4. verify the dimension (`kbdb.EnsureDimension`);
5. verify the reader is read-only (`kbdb.VerifyReader`).

If either variable is empty the knowledge base is **disabled** and the API logs
why — feature code must handle a nil service. Setting only one variable is
rejected by config parsing, because a half-configured pair would otherwise
silently disable search.

Deleting an agent removes its `agent_kb_bindings` best-effort: a kb-db outage
logs a warning and the reconcile job heals it later, but never blocks agent
deletion.

## Deployment

Compose (`deploy/docker-compose.prod.yml`, `docker-compose.dev.yml`): the `kb`
service runs `pgvector/pgvector:pg17` with the init script mounted at
`/docker-entrypoint-initdb.d/10-kb-roles.sh`. It creates the roles, transfers
ownership to `kb_app` and installs `vector` + `pg_trgm` (both are superuser-only
and per-database, so this cannot happen from the API). The API receives
`KB_APP_DSN` / `KB_READER_DSN`; setting both points it at an external pgvector
instance and the bundled container is skipped (`--scale kb=0`).

`install.sh` generates `KB_POSTGRES_PASSWORD`, `KB_APP_PASSWORD` and
`KB_READER_PASSWORD` (the compose file requires them even with an external
instance); `upgrade.sh` backfills them on older installations and infers
`--scale kb=0` from the DSNs.

Helm (`deploy/helm/interstorm`): the chart does not bundle a pgvector database.
`knowledgeBase.appDsn` / `knowledgeBase.readerDsn` enable RAG against an
external instance provisioned with the same roles and extensions.

## Testing

`internal/platform/kbdb/kbdbtest` creates a disposable database owned by
`kb_app`, with cluster-level `kb_app`/`kb_reader` roles, for integration tests.
The kbdb, repository and ingestion tests skip unless `INTERSTORM_TEST_KB_PG_DSN`
points at a throwaway superuser connection:

```sh
docker run -d --name interstorm-kb-test -p 55432:5432 \
  -e POSTGRES_PASSWORD=pgvector pgvector/pgvector:pg17
INTERSTORM_TEST_KB_PG_DSN='postgres://postgres:pgvector@127.0.0.1:55432/postgres?sslmode=disable' \
  go test ./internal/platform/kbdb/... ./internal/repository/postgres/... ./internal/ingest/...
```

`internal/ingest`'s integration tests upload a synthetic five-page PDF and a
Markdown file, run the pipeline, and assert `ready` with embedded chunks; they
also prove that re-uploading identical bytes is a no-op and that a failed
embedding call leaves no chunks behind.
