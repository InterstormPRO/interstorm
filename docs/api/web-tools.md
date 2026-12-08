# Agent Web Tools — HTTP Contract

The three calls behind the agents' `web_search`, `web_fetch` and `save_page_to_knowledge`
MCP tools. They exist because an agent never reaches the internet with its own code: the
request is made by `services/api`, which is the only process that owns the address guard,
the result cache and the budgets. A chat loop with no sandbox, a Goose container and a
provider CLI all arrive here, so a limit set by an administrator cannot be routed around by
choosing a different execution plane.

Tool semantics — what the model is told and when it is told to search — are in
[ai-agent/web-tools.md](../ai-agent/web-tools.md). The settings form is documented here only
as a contract; it lives in the admin panel under **Settings → LLM catalog**.

## Authentication

The three `/agents/me/*` routes are agent self-service, the same contract as
`/agents/me/memories`, `/agents/me/rag/*` and `/agents/me/sql/*`: the caller is identified by
**the agent's own API key** (`Authorization: Bearer <agent key>`, resolved by
`middleware.AgentIDFromRequest`). No human permission is in the path, and IAM is not consulted
— which is what the two switches below replace.

| Switch | Where | Effect |
|---|---|---|
| `web_search_settings.enabled` | one row per deployment, edited in admin settings, overridable down by `WEB_SEARCH_ENABLED=false` | `false` answers `disabled` for every agent. This is the air-gap kill switch. |
| `agents.web_enabled` | one column per agent, `true` at creation | `false` answers `disabled` for that agent only. A kill switch, not a grant: access is on by default. |

A missing or hard-deleted agent reads as "no", so a revoked key stops searching with the row.

## `POST /api/v1/agents/me/web/search`

Body:

```json
{ "query": "hexboard rules", "top": 5, "fetch_top": 1 }
```

`top` is clamped to 10 and defaults to 5; `fetch_top` is clamped to 2 and defaults to 0, which
means snippets only. Both ceilings are constants in
[`internal/domain/websearch/entity.go`](../../services/api/internal/domain/websearch/entity.go),
not settings — a page cap that an administrator can raise is a cap that eventually no longer
fits a model's context.

Answer (`200`, envelope `data`):

```json
{
  "status": "ok",
  "provider": "ddg",
  "results": [
    {
      "title": "Hex Board Game — Rules",
      "url": "https://…",
      "snippet": "…",
      "page": { "url": "https://…", "title": "…", "text": "…", "truncated": true },
      "page_status": "ok"
    }
  ],
  "pages_failed": 0
}
```

`provider` names the engine that answered, so a caller can see the DuckDuckGo fallback happen
instead of inferring it from the quality of the results. A `fetch_top` page that would not load
marks its own result with `page_status`/`page_error` and increments `pages_failed`; it never
voids the rest of the search. A snippet is cut at 300 runes, a page's text at 20 000, and
`truncated: true` is the difference between citing the text and asking for the rest.

## `POST /api/v1/agents/me/web/fetch`

Body `{ "url": "https://example.com/pricing" }`. Answer:

```json
{ "status": "ok", "url": "https://example.com/pricing", "title": "Pricing", "text": "…", "truncated": false }
```

The page is read through the same guard as the knowledge base's own web ingest
(`internal/webfetch`): public addresses only, unless the operator allowlisted a host
(`WEB_SEARCH_ALLOWED_HOSTS`), and never a loopback, link-local, CGNAT or metadata address — an
allowlisted *name* relaxes the public-DNS rule, not the private-range rules. GET only, ≤5
redirects, ≤5 MiB downloaded, 20 s per round trip. Anything the fetcher refuses arrives as a
`status`, with the reason in `error`.

## `POST /api/v1/agents/me/rag/sources`

`save_page_to_knowledge`. Body `{ "kb_id": "<uuid>", "url": "https://…" }`; answer:

```json
{ "status": "ok", "document_id": "<uuid>", "kb_id": "<uuid>", "source_name": "…", "source_url": "…", "document_status": "queued", "chunk_count": 0, "changed": true, "remaining": 19 }
```

It is the knowledge base's existing link ingest (`service/knowledge`'s `AddLink`) behind two
extra walls: `kb_id` must be a base **bound to this agent** — the bindings live in the kb-db,
and any other base is a `403` — and the agent's `save_per_day` budget must have room, reported
back as `remaining`. `changed: false` means the base already held that URL and no new work was
queued. Nothing calls this route as a side effect of a search: storing a page makes the base
refetch it forever, so it stays an explicit decision by a human.

## Statuses

Every answer carries `status` in the body rather than expressing itself only in the HTTP code,
because the consumer is a model and three sentences must stay three different sentences:

| `status` | Meaning | HTTP | Who fixes it |
|---|---|---|---|
| `ok` | the engine answered, with results | 200 | — |
| `empty` | the engine answered and found nothing | 200 | the agent — rephrase and search again |
| `blocked` | the engine refused this deployment: 429, 403, captcha, an HTML shell where results belong | 200 | the operator; retrying now will not help |
| `not_configured` | a provider is selected with no key or base URL behind it | 200 | the operator, in admin settings |
| `disabled` | the deployment switch or this agent's switch is off | 200 | an administrator |
| `limited` | the per-minute or per-day budget ran out | 200 | wait; the budget refills |
| `failed` | the page would not load, or was not a text page | 200 | depends on `error` |

Only a malformed request and an infrastructure failure become HTTP errors: a blank `query`, a
blank `url` or a missing `kb_id` is `400`, an unbound knowledge base is `403`
(`FORBIDDEN`), a caller with no agent identity is `401`. The `WEB_SEARCH_*` codes below are the
ones a real HTTP failure can carry, mirrored in
[`apps/web/src/lib/api-error.ts`](../../apps/web/src/lib/api-error.ts):

| Code | Cause |
|---|---|
| `WEB_SEARCH_NOT_CONFIGURED` | settings asked for a provider that has no credential |
| `WEB_SEARCH_DISABLED` | a write attempted while the deployment switch is off |
| `WEB_SEARCH_BLOCKED` | the engine refused the deployment |
| `WEB_SEARCH_INVALID_SETTINGS` | the admin form was rejected (unknown provider, out-of-range limit, an address that is not an http(s) URL, a key with no `ENCRYPTION_KEY`) |
| `WEB_SEARCH_RATE_LIMITED` | too many settings writes, or the engine's own limit surfacing as an error |
| `WEB_SEARCH_FAILED` | the engine or the page could not be reached at all |

## Budgets and cache

`search_per_minute` and `fetch_per_minute` are per agent, not per deployment, so one chatty
agent cannot spend the workspace's engine quota; `save_per_day` counts pages stored into
knowledge bases since UTC midnight. Defaults are 12, 12 and 20, all CHECK-bounded in the
migration. An identical search is answered from an in-process cache for 15 minutes, up to 512
entries: the key is the effective provider with its locale/languages/index, the query
lowercased and whitespace-collapsed, and the two counts — so one engine's answer never stands in
for another's, and one conversation asking the same fact twice sends the engine one request.

## Settings routes (superadmin)

All three sit under the LLM-catalog privilege `settings.llm:write`, because the row decides
where every query every agent types is sent:

| Method | Path | Notes |
|---|---|---|
| `GET` | `/api/v1/admin/settings/web-search` | The effective row — stored values with the environment filled in under them — plus the provider registry (`providers[]` with `requires` = `none` \| `base_url` \| `api_key`, `needs_locales`, `paid`) and the fixed `limits`. Answers `has_api_key`, never a key. |
| `PUT` | `/api/v1/admin/settings/web-search` | Writes the row. `api_key`: omitted keeps the stored key, `""` clears it, anything else replaces it — sealed with `internal/platform/secret.Encryptor`, and refused when the instance has no `ENCRYPTION_KEY`. |
| `POST` | `/api/v1/admin/settings/web-search/test` | Issues one real query with the body's *unsaved* values and answers `{ ok, status, detail, latency_ms }`. An engine refusal is `ok: false` in a `200`, so the form can show what the engine said next to the field that caused it. |

Environment fallbacks, all optional (`Settings row → env → DuckDuckGo`):
`WEB_SEARCH_PROVIDER`, `WEB_SEARCH_LOCALE`, `SEARXNG_URL`, `WEB_SEARCH_LANGUAGES`,
`YANDEX_SEARCH_API_KEY`, `YANDEX_SEARCH_FOLDER_ID`, `YANDEX_SEARCH_INDEX`,
`WEB_SEARCH_PROXY_URL`, `WEB_SEARCH_ALLOWED_HOSTS`, `WEB_SEARCH_USER_AGENT`, `WEB_SEARCH_ENABLED`. An installation that
sets none of them searches with DuckDuckGo and needs no credential.

`WEB_SEARCH_USER_AGENT` is the one variable an operator may set to *identify* the deployment, and
the reason it defaults to a browser's agent string is measured rather than stylistic: DuckDuckGo's
HTML surface answers a self-declared bot agent with an HTTP 202 anomaly challenge and no results, so
a named agent would make the keyless default provider refuse every fresh installation. Set it when
your own SearXNG instance filters by user agent; the guard, the size caps and the timeouts do not
change with it.
