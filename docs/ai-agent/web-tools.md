# Web Tools — `web_search`, `web_fetch`, `save_page_to_knowledge`

Three MCP tools that let an agent read the internet. They are offered on the built-in Interstorm PRO
server (`apps/mcp`, `src/tools/web-tools.ts`), so all three execution planes get the same tools
from the same code: the in-process chat loop with no sandbox, a Goose container, and a provider
CLI reached over the ACP bridge.

**The agent never opens the socket.** Each tool posts to `services/api`, which performs the
outbound call. That is the whole design decision: an address guard, a result cache and a budget
are only real if the agent cannot step around them, and an agent can step around anything it runs
itself. The HTTP contract — bodies, statuses, error codes, settings routes — is in
[api/web-tools.md](../api/web-tools.md).

## When an agent is told to use them

A chat agent with no instruction answers anything that smells like general knowledge from its
weights, so the prompt names the tools and the trigger for them.

- `services/agent-runner/internal/chatloop/context.go` adds a paragraph to the system prompt: the
  web is reachable through `web_search` and `web_fetch`, and they are to be used instead of
  memory whenever the fact can have changed — prices, versions, schedules, who currently holds a
  role, anything after the model's cutoff — or whenever the human names a site or a URL. A
  retrieved fact is cited by its `[N]` number with the URL, and `save_page_to_knowledge` is called
  only when someone asked for the page to be kept.
- `services/agent-runner/internal/executor/hints.go` writes the same into `.goosehints`
  (always, beside the sandbox-libraries block): prefer the tools over bare `curl` or `requests`,
  because the tool path is the one with the guard, the cache and citable output; and if a tool
  answers that access is off or the engine refused, report that rather than working around it
  with `curl`.

The second point is a nudge, not a wall: **sandbox egress is unchanged by this feature.** A Goose
container can still reach the network directly. Confining it (`NetworkMode none`, a domain
allowlist, a NetworkPolicy) is a deliberately deferred, separate decision — see
[agent-runner-service.md](agent-runner-service.md).

## What the model sees

`web_search` answers numbered, citable hits:

```
5 results from ddg. Cite as [N] with the URL.

[1] Hex Board Game — Rules  —  https://…
    …snippet…
    (page text, when fetch_top covered this result)
```

`fetch_top: 1|2` asks the platform to also read that many of the leading hits, so one call returns
both snippets and page text. A page cut at the server's cap says so in prose — *the platform cut
this text at its page limit; what follows is the beginning of the page* — because a model that
mistakes a truncated page for the whole one will answer as if it had read the end. A page that
would not load is marked and the rest of the search survives.

`web_fetch` returns one page's text plus its title and final URL. `save_page_to_knowledge` answers
which document the page became and how many saves the agent has left today.

## The statuses, and why there are seven

A tool result is prose for a model, so refusals arrive as an answer rather than as a failed call.
Three of them must never collapse into one:

| Status | What the model should conclude |
|---|---|
| `empty` | the engine works and found nothing for these words — rephrase and search again |
| `blocked` | the engine refused this deployment — retrying now will not help, say so |
| `not_configured` | no engine is set up — tell the human where to set it, do not keep trying |
| `disabled` | access is switched off for this agent or this deployment — report it |
| `limited` | the agent's budget for this minute is spent — wait, or answer without the web |
| `failed` | the page would not load or was not a text page — the reason rides along |
| `ok` | results, possibly zero of them with `empty` being the honest label |

A model told "no results" stops looking. A model told "search is not configured" tells the person
to configure it. Merging the two loses a support ticket, which is why the sentinel errors are
distinct in `internal/domain/websearch/errors.go` and mapped to distinct statuses.

## Limits that are not settings

`top` ≤ 10 (default 5), `fetch_top` ≤ 2, snippet ≤ 300 runes, page text ≤ 20 000 runes, cache 15
minutes, 512 entries, one 20-second round trip, ≤ 5 redirects, ≤ 5 MiB downloaded. They are
constants in `services/api/internal/domain/websearch/entity.go` rather than fields of the settings
row: a page cap an administrator can raise is a cap that gets raised until it no longer fits a
model's context, and a tool whose output size is a setting is a tool nobody can reason about.

What an administrator *does* set: which engine answers (`ddg`, `searxng`, `yandex`), its locale,
a SearXNG address, a Yandex key, the per-minute and per-day budgets, whether a failed engine may
fall back to DuckDuckGo, and the two kill switches.

## Turning it off

- **One agent**: the *Internet access* switch on the agent's settings tab (`agents.web_enabled`).
  It is a kill switch — the column defaults to `true`, and every agent starts with web access. The
  repository lists its columns explicitly in `INSERT`, so the value comes from the service
  constructor rather than from the migration's `DEFAULT`.
- **The deployment**: `web_search_settings.enabled` in admin settings, or
  `WEB_SEARCH_ENABLED=false` for an installation that must never ask, which the settings row
  cannot override upward.
- **New engines**: the provider list is closed in the migration's `CHECK` and in
  `internal/domain/websearch`'s registry. Bing is absent because its search API closed on
  11.08.2025.

## Related documents

- [api/web-tools.md](../api/web-tools.md) — the HTTP contract of the three agent routes and the
  three settings routes.
- [chat-agent.md](chat-agent.md) — how the chat loop assembles tools and context.
- [knowledge-base.md](../architecture/knowledge-base.md) — the bound-base rule that
  `save_page_to_knowledge` inherits from `rag_search`.
- `apps/mcp/ALL_TOOLS.md` — the tool schemas as the MCP server advertises them.
