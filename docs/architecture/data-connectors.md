# Data connectors: SQL and 1C

Status: phase 5. Two kinds of **read-only** data source an agent can be given: a SQL database (PostgreSQL, MySQL, SQL Server) and a 1C publication over OData. Both follow the knowledge-base pattern already in the product — a connection is created once, an agent opts in through a binding, and the agent's MCP tools only ever see what is bound to it.

## Ownership: workspace-wide or project-owned

A connection has an optional `project_id`. `NULL` keeps it workspace-wide: every project sees it and only a workspace admin (`settings:write`) can change it. A non-NULL value makes it the project's own: the project's members see it through `connections:read`, and anyone holding `connections:write` in that project creates, edits, tests and deletes it (see migration `000113_project_data_sources.sql`).

Lists are scoped rather than filtered by the client: `GET /sql-connections` returns the workspace-wide rows only, while `GET /projects/{id}/sql-connections` returns the workspace-wide rows plus that project's own. A project screen therefore shows every connection an agent of that project could be bound to, marks the shared ones, and refuses to edit them.

## Why bindings, not IAM actions

Authorization is **"bindings + agent identity"**, not `sql:read` / `onec:read` actions on the connection itself. The question that matters is not "may this user read the Billing database" but "may this agent query it on this turn". That question is answered by `agent_sql_bindings` / `agent_onec_bindings`, checked by the agent-facing routes (`/agents/me/sql/*`, `/agents/me/onec/*`) from the caller's own agent identity, and by every MCP tool through those routes.

The consequence, stated plainly so it is not discovered later: an agent that is bound to a connection reaches it even when the human talking to the agent holds no `connections:read`. Bind the connection to the agent deliberately, the same way a knowledge base is bound.

| Route | Gate |
|---|---|
| `GET /sql-connections`, `GET /onec-connections` | any signed-in member — the agent settings form draws its checkboxes from the list |
| `POST/PATCH/DELETE /sql-connections/…`, `/onec-connections/…`, and their `/test` | `settings:write` |
| `GET /projects/{id}/sql-connections`, `…/onec-connections` (workspace + own) | `connections:read` on that project |
| `POST/PATCH/DELETE /projects/{id}/sql-connections/…`, `…/onec-connections/…`, and their `/test` | `connections:write`; only the project's own rows can change, another project's id answers 404 |
| `GET/PUT /agents/{id}/sql-bindings`, `…/onec-bindings` | `agents:read` / `agents:write` on that agent (`AgentUse` in a project scope); a project route accepts only workspace-wide ids and its own |
| `GET /agents/me/sql/*`, `GET /agents/me/onec/*`, `POST /agents/me/sql/{id}/query` | agent identity; the connection must be bound to **that** agent and enabled |

## Schema

| Table | Purpose |
|---|---|
| `sql_connections` (000102, `project_id` 000113) | name, engine, host, port, database, username, `password_secret`, `tls_mode`, `read_only`, `project_id`; name unique case-insensitively per scope |
| `agent_sql_bindings` (000102) | `(agent_id, connection_id)` UNIQUE, `enabled`; both sides `ON DELETE CASCADE` |
| `onec_connections` (000104, `project_id` 000113) | name, `url` (the OData publication base), `database_name`, username, `password_secret`, `read_only`, `project_id`; name unique case-insensitively per scope |
| `agent_onec_bindings` (000104) | same shape as the SQL bindings |

Name uniqueness is two partial indexes: `(lower(name)) WHERE project_id IS NULL` for the workspace rows and `(project_id, lower(name)) WHERE project_id IS NOT NULL` for the project rows, so two projects may both keep a connection called "Billing".

`password_secret` is sealed with `internal/platform/secret` (AES-256-GCM under `ENCRYPTION_KEY`), or stored in plaintext in a deployment without the key — the same trade-off every other at-rest secret in the codebase makes. `PUT …-bindings` replaces the whole set, like the knowledge-base bindings.

`read_only` has no switch in the UI: it records the product decision (both connectors are read-only by contract) rather than a runtime toggle. The enforcement lives below it, in the two mechanisms described next.

## Read-only guarantees

**SQL.** `internal/platform/sqlguard` is a lexer, not a substring check: it accepts one statement that starts with `SELECT`, `WITH`, `SHOW` or `EXPLAIN`, rejects anything that writes, changes a schema, opens a transaction or runs a server-side command, and rewrites the statement with a `LIMIT` when the caller did not set one. The service caps an answer at `MaxQueryRows = 200` rows (`truncated` says the cap cut it), bounds a call with `QueryTimeout = 10s`, and lists at most `MaxTables` / `MaxColumns = 500`. Introspection queries live in `internal/platform/sqlsource`, per engine.

**1C.** `internal/platform/odata1c` builds only GET requests against `{url}/$metadata` and `{url}/{EntitySet}`, with basic auth and OData `$format=json&$top&$skip&$filter`. There is no code path that could POST, PATCH or MERGE, and no OData batch: the connector has no write verb at all, which is why the agent-facing 1C routes are all GETs.

## The 1C connector

- `$metadata` is parsed once into the entity-set list (`Catalog_`, `Document_`, `InformationRegister_`, `AccumulationRegister_`, `Constant_`, plus a document's tabular sections) and cached per connection for `MetadataTTL = 24h`.
- One page of one entity set: `$top` defaults to 100 and is capped at `MaxTop = 1000`, `$skip` pages forward, `RequestTimeout = 30s`, and the admin's "test" action is bounded by `TestTimeout = 15s`.
- An identical request is answered from `ResponseTTL = 60s` memory cache — enough for a model paging through a list in one turn, short enough that a fresh figure is fresh.
- References come back as `{"Ref_Key": …, "Description": …}`; the tools' text says to show `Description` and filter by `Ref_Key`.

## Tools and skills

MCP tools (`apps/mcp`), all read-only, all filtered by the caller's bindings: `sql_list_connections` · `sql_list_tables` · `sql_table_schema` · `sql_query`, and `onec_list_connections` · `onec_list_entities` · `onec_entity_data`.

Two bundled skills carry the procedure: `data-analyst` (which source answers which question, discover before you query, one statement per call, row caps and paging, period comparison, answer shape — number, table, caveat — and when to offer a chart) and `db-navigator` (the 1C entity glossary: prefixes, typical entity sets, register records versus balance tables, field glossary). Both are routed from the `interstorm` router and are in the skill list for both flavors; see [default-skills.md](../ai-agent/default-skills.md).

## UI

- `/admin/settings?section=connections` — workspace section with two blocks, SQL and 1C: list, create/edit dialog, "test" with a sample of what the server answered, delete. The read-only checkbox is ticked and disabled (SQL) or shown as a warning (1C).
- Project → Settings → **Data** (`/projects/{id}/settings#data`) — the same two blocks plus the project's knowledge bases, scoped to the project. Workspace rows are listed with a "Shared" badge and no edit/delete; the project's own rows are fully managed. The section is hidden without `connections:read`, and the controls without `connections:write`.
- Agent → "Знания и данные" tab — knowledge bases, databases and 1C publications as checkbox lists, scoped to the agent's project (workspace + own) for a project agent and to the workspace for a global one; unchecking removes the binding, so the agent's tools stop seeing it on the next turn.

## Known deviations and gaps

- No `sql:read` / `onec:read` IAM actions (see the first section). The workspace-level settings reads are open to signed-in members for the same reason; the project-scoped reads use `connections:read`.
- The project settings UI cannot promote a project connection to workspace-wide or move it between projects: ownership is fixed at creation, and sharing is a workspace-admin action taken in the admin settings.
- MySQL and SQL Server have drivers and are unit-tested, but only PostgreSQL is exercised end-to-end; no MySQL/MSSQL server is in the e2e stack.
- 1C is not integration-tested against a real publication. The e2e suite stubs the admin "test" endpoint (`POST /onec-connections/{id}/test`) and checks the UI; the OData client itself is covered by unit tests over fixture `$metadata` and JSON pages.
- `1C` timestamps are the infobase's local time; the skill tells the agent to state the boundary it used.

## Testing map

| Layer | Where |
|---|---|
| Statement guard, introspection, drivers | `internal/platform/sqlguard`, `internal/platform/sqlsource` tests |
| OData client (metadata, paging, cache) | `internal/platform/odata1c`, `internal/service/onec` tests |
| HTTP contract and authz | `internal/transport/http/handler/*_connection_handler_test.go`, `router/authorization_test.go` |
| MCP tools | `apps/mcp/src/__tests__/tools/{sql,onec}-tools.test.ts` |
| Skills | `internal/platform/bundledskills/bundledskills_test.go` |
| UI end-to-end | `apps/e2e/tests/admin/{sql,onec}-connections.spec.ts` |
