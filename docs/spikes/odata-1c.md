# Spike 0.4 — 1C OData, read-only

**Status: deferred to phase 5.** No test publication was available while this phase
ran: the credentials the task names (`<1C_ODATA_URL>`, `<1C_USER>`, `<1C_PASSWORD>`)
have to come from the party operating the 1C installation, and none were provided.
Per the task's own escape clause this note records the postponement and the prepared
test plan; the measurements are taken as the first step of phase 5.

## What the spike was meant to establish

1. A publication's `$metadata` is parseable and small enough to fetch and cache.
2. Entity sets can be read one page at a time (`$top` / `$skip`) and filtered
   (`$filter`) without an external Go SDK.
3. Therefore the connector can be strictly read-only, and its metadata can be cached
   for a long time.

## What is already true in the code

The connector was built on the standard protocol rather than on a private client, so
two of the three questions are answered by construction and covered by tests; only the
numbers are missing.

- `services/api/internal/platform/odata1c` has exactly two methods, `Metadata` and
  `Fetch`, and one private `get`. Both public methods issue `GET`; there is no code
  path that could send `POST`, `PATCH`, `MERGE` or `DELETE` — the read-only guarantee
  is structural, not a validated verb list (`TestClientOnlyIssuesGet`).
- Auth is HTTP basic, as a 1C OData publication expects; the password is sealed at
  rest and never logged.
- `$metadata` is read as EDMX (`edmx:DataServices/Schema/EntityContainer/EntitySet`),
  capped at 8 MB, and filtered to the families an analyst asks about
  (`Catalog_`, `Document_`, `InformationRegister_`, `AccumulationRegister_`,
  `Constant_`) via `onecdom.KindOf` — `Enum_`, `Task_`, `BusinessProcess_` and friends
  are dropped on purpose. Names keep their 1C spelling, which is what a later request
  has to use.
- A page is `{entitySet}?$format=json&$top=&$skip=&$filter=`. Parsing reads `value`
  only — both the old 1C envelope (`odata.metadata`) and the standard one
  (`@odata.context`) put rows there — and stringifies each cell, keeping
  `Ref_Key`/`Description` first and nested references as compact JSON so both halves of
  a reference stay visible to the model (`TestParsePageFlattensRows`).
- Budgets are fixed in `domain/onec/entity.go`: `DefaultTop = 100`, `MaxTop = 1000`,
  `RequestTimeout = 30 s` (1C answers slowly), `TestTimeout = 15 s` for the admin's
  "проверить" action, `MaxMetadataBytes = 8 MB`.
- **Caching decision (the task's acceptance criterion):** parsed `$metadata` is reused
  for `MetadataTTL = 24 h`, because the entity list changes only when the configuration
  does; an identical data request (connection, entity, filter, top, skip) is answered
  from a `ResponseTTL = 60 s` cache so a model paging through a list does not re-answer
  the same page. Both caches are dropped when the connection is edited or deleted,
  since they describe a URL rather than a row.
- Errors are wrapped by kind (unreachable, unparsable metadata, unknown entity, 1C
  answered 5xx) so the model can tell "the publication is down" from "that entity does
  not exist"; test failures are capped at a 200-character snippet because 1C's fault
  pages are long HTML.

## Prepared test plan (first step of phase 5)

Run against a real publication, per database, and record each number in a table here:

| # | Step | What to record |
|---|------|----------------|
| 1 | `curl -u <user>:<pass> "$URL/$metadata" -o metadata.xml -w '%{size_download} %{time_total}'` | bytes, seconds, HTTP status |
| 2 | Same with the tools (`onec_list_connections` → `onec_list_entities`) | does the entity list match `metadata.xml`, and how long the first (uncached) call took |
| 3 | Pick 2–3 catalogs (e.g. `Catalog_Номенклатура`, `Catalog_Контрагенты`) and one document table; `$top=100` | seconds per call, row count actually returned |
| 4 | `$skip=100&$top=100` twice on the same set | whether paging is stable (no repeats/gaps), seconds |
| 5 | `$filter` on a date range and on `DeletionMark eq false` | whether the filter is accepted and its effect on time |
| 6 | Repeat step 1 after the 24 h TTL (or by editing the connection) | that the cache refills and the first call is the slow one |
| 7 | Very large `$top` (`1000`) on the biggest catalog | whether 1C truncates, errors, or honours it; whether the 8 MB cap is ever hit |

Decision points the numbers feed: whether 24 h metadata caching is right for this
installation (a configuration is republished often in some shops), whether
`MaxTop = 1000` is safe, and whether `$skip` paging is trustworthy or the tool should
prefer `$filter`-based windows. If `$metadata` ever exceeds 8 MB the cap moves, not
the parser.

## Evidence

- `services/api/internal/platform/odata1c/client.go` and `client_test.go` — the two
  verbs, the EDMX filter, page flattening, the GET-only test.
- `services/api/internal/domain/onec/entity.go` — the constants quoted above and the
  entity-family prefixes.
- `services/api/internal/service/onec/onec_service.go` — the 24 h metadata cache, the
  60 s response cache, and the "проверить" path.
- [architecture/data-connectors.md](../architecture/data-connectors.md) — the
  connector, its bindings, route gates and the tools built on it.
