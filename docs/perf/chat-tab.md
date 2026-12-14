# The chat tab under load

The measurement behind the chat tab's first-token budget. It is a load test of
the *whole* path a chat message takes — gateway, api, agent-runner, the built-in
`interstorm` MCP server, the model — with no browser in the loop.

## What is measured

**First fragment**: the time from `POST …/chat/dialogs` (or
`POST …/conversations/{id}/messages`) to the first `agent_message_chunk` event
that carries text. The agent-runner buffers streamed text and flushes it per
paragraph
(`services/agent-runner/internal/handler/handler.go`), and every flush is both
persisted as an event and published on the realtime socket, so the first
persisted chunk is the moment the first text becomes visible in the tab.

A turn is over when the conversation leaves `running`; the generator waits for
that before sending the next message, because a conversation accepts one turn at
a time (`AGENT_CONVERSATION_BUSY`, see
`services/api/internal/service/agent/agent_service.go`, `resumeConversationMessage`).

## Stand

`deploy/docker-compose.e2e.yml` with its `mock-llm` service: an
OpenAI-compatible stub (`scripts/perf/mock-llm.py`) that streams a fixed answer
with a fixed token cadence. Nothing leaves the machine, so the numbers are the
platform's, not a provider's.

The load itself is `scripts/perf/chat-load.go` — Go, no browser, public HTTP API
only:

- 5 `agent_type=chat` agents, `parallelism_limit=10` each (`agents.parallelism_limit`
  is capped at 10), so 50 conversations can run at once;
- every agent: `llm_provider=openai`, `llm_model=mock`,
  `llm_base_url=http://mock-llm:8000/v1` (the key is ignored by the stub);
- the runner is started with `WORKER_CONCURRENCY=50` and
  `AGENT_RUNNER_ALLOWED_AGENT_IDS='*'`.

`documents/perf` numbers below were taken on a 16-vCPU / 7.5 GiB host with the
full e2e stack up (15 containers: api, gateway, postgres, valkey, realtime, kb,
rustfs, livekit, egress, three mocks, web).

## Running it

```bash
# 1. the stack (its mock-llm service is the model under test)
cd deploy && docker compose -f docker-compose.e2e.yml up -d

# 2. the measurement: starts a load-time runner, builds the stand, runs 50x5
scripts/perf/load-run.sh
```

The two halves are usable on their own:

```bash
# a stand: one project, five chat agents pointed at the stub
python3 scripts/perf/load-setup.py --base http://gateway --out /tmp/interstorm-load.json

# the load, against an already prepared stand
go run scripts/perf/chat-load.go \
  -base http://gateway -user admin -pass e2e-admin-password \
  -project "$(python3 -c 'import json;print(json.load(open("/tmp/interstorm-load.json"))["project"])')" \
  -agent "$(python3 -c 'import json;print(",".join(json.load(open("/tmp/interstorm-load.json"))["agents"]))')" \
  -conversations 50 -turns 5 -out /tmp/report.json
```

`-p95` (default `2s`) is the budget the run is graded against; `-poll`
(100 ms) is how often a turn's event log is polled for its first fragment and
`-poll-idle` (250 ms) how often the generator waits for a reply to finish.
The exit code is non-zero when a turn failed, when any 5xx was seen, or when p95
missed the budget — the report is printed either way.

### Reproducing the "no MCP server at all" floor

The built-in `interstorm` MCP server is always connected, so the floor is measured by
pointing the runner at a stub that speaks the protocol and offers no tools:

```bash
docker run -d --name interstorm-perf-runner --network interstorm-e2e_default \
  -e INTERSTORM_MCP_DEV_SOURCE_DIR=/mcp-stub … interstorm-agent-runner:e2e
```

`INTERSTORM_MCP_DEV_SOURCE_DIR` replaces `interstorm` with `node <dir>/build/index.js`
(`services/agent-runner/internal/chatloop/tools.go`), so a directory holding a
minimal stdio server is enough. `load-run.sh` passes it straight through:

```bash
docker run -d --name interstorm-perf-runner --network interstorm-e2e_default \
  -v /path/to/stub:/mcp-stub:ro -e INTERSTORM_MCP_DEV_SOURCE_DIR=/mcp-stub …
```

## Results

### One conversation, three turns

| `interstorm` MCP server | p50 | p95 |
| --- | --- | --- |
| published package, `jsdom` + `@blocknote/core` at module load | 5077 ms | 5375 ms |
| same source, both loaded on first use | **662 ms** | **888 ms** |
| empty stub (no tools at all) | 367 ms | 495 ms |

The first row was the state the chat tab was in. The gap between the second and
third rows is what is left of the server's own cost when a turn converts nothing:
`node` startup and the module graph.

### 50 conversations × 5 turns

| `interstorm` MCP server | p50 | p95 | p99 | max | measured | failed | 5xx | elapsed |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| empty stub | 1476 ms | 2283 ms | 2476 ms | 2699 ms | 250/250 | 0 | 0 | 13.3 s |
| source with the lazy converter | 7016 ms | 9696 ms | 10910 ms | 11182 ms | 250/250 | 0 | 0 | 44.1 s |

Neither run had a failed turn, a 4xx or a 5xx.

## Verdict against the budget

- **0 errors, 0 5xx** — met by both runs.
- **p95 < 2 s** — met by a single conversation (888 ms), **not met at 50×5 on
  this stand**: 2283 ms even with the MCP server stubbed out, 9696 ms with the
  real one.

The stand, not the chat path, is the ceiling. With the stub, `postgres` runs at
~7 cores and the runner is idle; with the real server the runner container drives
~10 cores and 1.2 GiB, because a chat turn spawns its own `interstorm` MCP process
(`chatloop` keeps no per-conversation state) — 250 process starts for the run.
On a 16-vCPU host shared with 15 containers that is the dominant term.

## The fix this measurement produced

`apps/mcp/src/utils/converters.ts` used to import `jsdom` (~2 s of module load)
and `@blocknote/core` (~1.1 s) at the top of the module graph, on every launch —
and the server is launched once per chat turn, which made it most of the
first-token latency. Both now load on first use behind `convertersReady()`,
awaited by the tool dispatcher (`tools/index.ts`) and the CLI (`cli/index.ts`);
the conversions themselves stay synchronous for their ~35 call sites. A turn that
converts no documents pays nothing.

Verified with `tsc --noEmit`, biome, `npm run build` and 422 unit tests across 11
files (`apps/mcp`). The change is in the source; the runner image installs the
published `@interstormpro/interstorm-mcp`, so it reaches images and the e2e stack with the
next npm release. Until then the numbers above are reproduced with
`INTERSTORM_MCP_DEV_SOURCE_DIR` pointing at `apps/mcp` after `npm run build`.

## What would move the 50×5 number next

In the order the data suggests:

1. **A quieter generator.** It already pages forward with the API's opaque
   `next_cursor` instead of re-reading the newest 50 events on every poll, and
   waits for a reply on its own slower interval; that alone took the stub floor
   from p95 3362 ms to 2283 ms. Polling less would shrink the gap further but
   also add up to `-poll` of measurement error.
2. **Cheaper process start.** Bundling the MCP server to a single file (esbuild)
   and enabling node's compile cache would cut the per-turn `node` start
   (`NODE_COMPILE_CACHE`) without touching the protocol.
3. **Fewer starts.** A long-lived `interstorm` server per conversation would remove
   250 spawns from a 50×5 run, at the cost of the stateless runner design
   (`services/agent-runner/internal/chatloop`).
4. **A bigger runner.** The runner container is at ~10 cores of the 16 the host
   has, with 15 other containers sharing the rest; the budget is plausible on a
   machine with headroom to spare.