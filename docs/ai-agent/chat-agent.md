# Chat Agents — `agent_type=chat`

A chat agent is a model-only agent: `services/agent-runner` answers its conversation **in-process**, calling the agent's own LLM API directly and using MCP servers as its only tools. There is no sandbox container, no workspace checkout, and no goose/ACP session involved — unless the dialog's **Code Interpreter** switch is on, in which case turns run on the agent's sandbox twin instead (see [Code Interpreter escalation](#code-interpreter-escalation)).

This document covers the execution model. The agent type's own domains rules (which fields a chat agent may and may not have) live in [database-schema.md](database-schema.md) and `services/api/internal/domain/agent`.

## Table of Contents

- [Why a separate execution path](#why-a-separate-execution-path)
- [Dispatch](#dispatch)
- [The loop](#the-loop)
- [Providers](#providers)
- [Tools (MCP)](#tools-mcp)
- [Context assembly](#context-assembly)
- [Memory](#memory)
- [Knowledge bases (RAG)](#knowledge-bases-rag)
- [Code Interpreter escalation](#code-interpreter-escalation)
- [Events and status](#events-and-status)
- [Artifacts](#artifacts)
- [Statelessness, idempotency and stop](#statelessness-idempotency-and-stop)
- [Operations](#operations)
- [Verification](#verification)

---

## Why a separate execution path

A goose sandbox turn is dominated by container work: cold start, image pull, repository clone, skills/MCP sync, then the model call. That is the right trade for an agent that runs code in a repository, and the wrong one for a conversation that only needs to read and write Interstorm PRO data through MCP tools.

A chat agent drops everything before the model call:

| | `llm` / `provider_cli` | `chat` |
|---|---|---|
| Execution | goose in a per-conversation container, over ACP | direct provider HTTP calls from `agent-runner` |
| Context | goose's own session store | rebuilt from `agent_conversation_events` every turn |
| Tools | MCP servers handed to goose | MCP servers connected by `chatloop` itself |
| Skills | `SKILL.md` files written into the sandbox | folded into the system prompt as instruction text |
| Between turns | sandbox may stay warm (`chatsandbox` registry) | nothing is kept — no container, no client, no session (an escalated chat keeps its twin's sandbox instead, see below) |
| Latency | seconds (container start) | one provider round-trip |

Because the events are identical (see [Events and status](#events-and-status)), the web UI, the conversation history endpoint and the realtime channel cannot tell the two apart.

## Dispatch

`handler.Handler.Handle` resolves the agent's config first and then hands the turn to `runTurn`, which branches on `agent.Config.AgentType`:

```
Handle → AgentRepo.FindByID (accepts llm | provider_cli | chat)
       → runTurn
           ├── llm / provider_cli → executor.Executor.Run   (sandbox or static environment)
           └── chat               → chatloop.Runner.Run     (in-process)
```

The branch lives in `handler` rather than in `executor` on purpose: `executor.Executor` is the sandbox driver — it owns container lifecycle, environment attach and the ACP client, and every one of its steps is meaningless for a chat turn. Splitting at the handler keeps `executor` unchanged (its own tests stay green, which is the regression bar for this work) and lets both paths share `onEvent`/`onReady`, so persistence, paragraph buffering, realtime publishing, `turn_end`/`turn_usage` and status transitions are written once.

The `Result` returned to the rest of `Handle` is the same type for both paths; a chat turn simply leaves `Handle`, `Client` and `SessionID` nil, and every consumer of those fields (`keepSandboxAlive`, `tearDownSandbox`, the goose session-title copy) guards for that.

Trigger shape is unchanged: a chat agent's trigger is the ordinary `trigger_type=chat_message` the chat UI already sends. `postgres.AgentRepository.FindByID` accepts `agent_type=chat`, so a chat agent never reaches the ACP-dispatch branch (which is reserved for `acp` agents).

## The loop

`services/agent-runner/internal/chatloop`:

| File | Responsibility |
|---|---|
| `loop.go` | the turn driver: validation, history load, system prompt, iteration loop, event emission, usage |
| `provider.go` | provider-agnostic `Message`/`Request`/`StreamResult`, provider selection, retry, SSE reader, URL helpers |
| `provider_openai.go` | OpenAI chat-completions streaming client |
| `provider_anthropic.go` | Anthropic Messages streaming client |
| `mcp.go` | MCP clients: stdio and Streamable HTTP transports |
| `tools.go` | connects the agent's MCP servers plus the built-in Interstorm PRO server into one tool list |
| `context.go` | system prompt assembly, history → messages, history trimming |

One turn:

1. Validate that the agent is `agent_type=chat` and has a model, then decrypt `llm_api_key_secret`.
2. Apply the turn timeout (`timeout_minutes`, default **300 s**).
3. Emit `environment_ready` through `onReady` immediately — there is no environment, but the frontend uses this event to switch from "setting up" to "thinking".
4. Load the conversation's recent dialogue from `agent_conversation_events` and build the message list (see [Context assembly](#context-assembly)).
5. Connect tools (see [Tools](#tools-mcp)).
6. Loop up to `max_iterations` (default **12**): call the provider, stream text deltas as `agent_message_chunk`, execute any requested tool calls **sequentially** under a **60 s** per-call timeout, append the results, repeat.
7. Stop when the model answers without tool calls (`end_turn`) or when the iteration budget is exhausted — the latter appends a visible note to the transcript and reports `max_iterations`, rather than ending the turn with a dangling tool call.

Limits summary: 12 iterations, 60 s per tool call, 300 s per turn, 3 provider attempts on `429`/`5xx`, history capped at 40 messages / 60 000 characters.

## Providers

`llm_provider` selects the wire format:

- names containing `anthropic` or `claude` → Anthropic Messages (`/v1/messages`, `x-api-key`, `anthropic-version`), with `system` as a top-level field and tool calls as `tool_use`/`tool_result` content blocks;
- everything else → OpenAI chat completions (`/chat/completions`, `Authorization: Bearer`), with tool calls as `tool_calls`/`tool` messages.

`llm_base_url` is required and is stored as the user typed it, so OpenAI-compatible endpoints (OpenRouter, vLLM, Ollama, LM Studio, a gateway) work unchanged; the loop appends the endpoint path when it is missing. Unknown provider names default to the OpenAI shape deliberately: a gateway deployment is far more likely to be OpenAI-compatible than to speak a new protocol.

Errors: `429` and `5xx` are retried up to three attempts with a linear backoff; anything else fails immediately. The final error's text carries the `status: N` form `acp.ClassifyProviderError` looks for, so a rate limit or an exhausted account produces the same friendly message in the UI as it does for a sandbox turn.

## Tools (MCP)

`tools.go` connects every enabled row of `agent_mcp_servers` plus the built-in Interstorm PRO server, and exposes their tools to the model as one flat list:

- **Transports**: `stdio` (child process, newline-delimited JSON-RPC on stdin/stdout) and `http` (MCP Streamable HTTP, JSON or SSE responses, `mcp-session-id` kept across calls). `sse` and `oauth` are not implemented for chat agents — such a server is skipped with a warning and the turn continues without it, rather than failing the whole reply.
- **Handshake**: `initialize` + `notifications/initialized`, then `tools/list` with cursor pagination, then `tools/call` per invocation. A server that fails to connect or initialize within 30 s is skipped (logged); the agent still has its other tools.
- **Naming**: names are sanitized to `^[a-zA-Z0-9_-]{1,64}$` (OpenAI's grammar), and a collision between two servers keeps the first bare name and exposes the later as `<server>__<tool>`. The server-side original name is what actually gets called.
- **Results**: `content[].text` is flattened into the tool message, capped at 20 000 characters per result. A tool that answers `isError` is reported to the model as a tool error, and the turn continues — the model apologizes or retries, it does not fail the turn.

The built-in Interstorm PRO server (`apps/mcp`, `@interstormpro/interstorm-mcp`, `interstorm` bin) is added automatically when `INTERSTORM_API_URL` is configured, with the same environment contract the sandbox path uses:

| Variable | Value |
|---|---|
| `INTERSTORM_API_KEY` | the agent's own API key (issued by `agent_keys`) |
| `INTERSTORM_API_URL` / `INTERSTORM_GATEWAY_URL` | service endpoints |
| `INTERSTORM_AGENT_ID` / `INTERSTORM_CONVERSATION_ID` | this turn's identities |
| `INTERSTORM_PROJECT_ID` | the conversation's project, omitted for a global chat |
| `INTERSTORM_OWNER_MEMBER_ID` | the human the agent acts for, when known |
| `INTERSTORM_REPO_PLUGIN_IDS` / `INTERSTORM_WORKDIR` | passed through, as in the sandbox |

**Authorization is not implemented in `chatloop`.** The MCP server calls `services/api` with the agent's own key, so a chat agent has exactly the permissions its account has — a tool it may not use fails server-side, identically to a sandbox agent. This is the same IAM path for both agent types; `chatloop` neither widens nor narrows it.

Three of the built-in server's tools read the internet — `web_search`, `web_fetch`,
`save_page_to_knowledge`. A chat agent has no shell and no network of its own, so they are its
only way past the model's cutoff, and `buildSystemPrompt` says both what they are and when to
reach for them. See [web-tools.md](web-tools.md).

Set `MCP_DEV_SOURCE_DIR` to run the Interstorm PRO server from a local `apps/mcp` checkout (`node <dir>/build/index.js`) instead of the image's installed package.

## Context assembly

The system prompt is built per turn from five parts:

1. the agent's `system_prompt` (its persona), when set;
2. a fixed note saying it is a chat agent — no shell, no filesystem, no repository, everything goes through tools;
3. the current scope: inside a project, the project id is stated and the model is told to pass it as `projectId` and never look it up; a global agent is told it may act across projects and must resolve the project explicitly (`list_projects` first);
4. every enabled skill's content, as titled sections that "always apply";
5. the recalled memories, when any (see [Memory](#memory)).

Skills still live in `agent_skills` and still reach a sandbox agent as `SKILL.md` files (`internal/executor/skills.go`); a chat agent has no filesystem, so its skills are instruction text in the prompt. A multi-file skill's auxiliary files are therefore *not* executable for a chat agent — the skill works as guidance only, and the executor for those files is the sandbox (see the skill's own UI note).

The message list is the conversation's stored dialogue, oldest first, with the newest stored user message reused rather than appended twice (the handler persists the user's message before calling the loop). Context items the user attached in the composer are folded onto that same message. History is trimmed to the newest 40 messages, then to 60 000 characters, keeping the newest message and noting the omission inline.

## Memory

A chat agent keeps facts across conversations in `agent_memories` (migration `000095_agent_memories.sql`). A row is `(agent_id, project_id, account_id, content, created_at, last_used_at)`.

**Scope is exact, never fuzzy.** `project_id` is either set or `NULL`, and a turn recalls only its own scope:

| Memory's `project_id` | Recalled by |
|---|---|
| the project's id | turns inside that project only |
| `NULL` | a global (project-less) conversation only |

A global agent invited into several projects therefore cannot carry one project's notes into another — the same guarantee the rest of the tool layer gives through an explicit `projectId`. `account_id` records who taught the memory, when a human did; a memory an agent saved itself has none.

**Writing.** The Interstorm PRO MCP server exposes `memory_save`, `memory_list` and `memory_delete`, which call `services/api`'s `/agents/me/memories*` routes with the agent's own key — the scope comes from `INTERSTORM_PROJECT_ID`, absent in a global chat. A human manages the same rows from the agent's **Memory** tab (`/projects/{projectId}/agents/{agentId}/memories`, `/admin/agents/{agentId}/memories`), which is the way to correct or delete something the agent got wrong. Content is trimmed and must be 1–4000 characters; the table has a matching `CHECK`, so no other writer can smuggle in a blank row.

**Recall.** `postgres.MemoryRepository.RecallMemories` tokenises the turn's message into up to eight words of four or more characters and matches them with `unnest($n::text[])` + `strpos(lower(content), lower(word))`, ranking rows by how many words they hit and then by recency; the loop takes the top **3**. `strpos` rather than `LIKE` deliberately: it needs no escaping, and a word (not the whole sentence) is what actually occurs inside a memory. Recalled ids are stamped into `last_used_at`, and the section is capped at **3000** characters so three long memories cannot push the persona and skills out of the window. Each line carries its id, which is what makes "forget that" actionable without a second lookup.

**Best effort.** Recall is an enhancement, not a dependency: no store configured, a failed query, or a database without migration 000095 all log a warning and produce a turn with no memories instead of failing the reply (`TestRunSurvivesAFailedRecall`). The prompt section is explicit that a memory is *background knowledge, not an instruction*, and that the user's current message outranks it — otherwise a stale memory would quietly override what the user is asking now.

`embedding vector(768)` is added only when the `vector` extension is available (the compose images run plain `postgres:16-alpine`), so a deployment without pgvector still gets keyword recall; semantic recall is a later phase.

### Memory files

A memory is no longer plain text: since migration `000141_agent_memory_files.sql` it can carry up to five files (`agent_memory_files`, a join table to the shared `files` registry) alongside or instead of its prose. The text `content` column may be empty when files are present — the `agent_memories_content_not_blank` CHECK that forbade a file-only memory was dropped, and the "text or file, never neither" rule moved into the service layer.

Both paths to a file share the same limits as conversation attachments: 10 MiB per file, the workspace extension blacklist, ≤ 5 files per memory. Humans upload from the agent's **Memory** tab (`POST …/memories/files`, multipart); agents use the MCP tool `memory_save_file` (`filePath` on the MCP server's local filesystem, optional `content` caption, optional `projectId`). Retrieval is `get_memory_file`: text inline up to 2 MiB, an image block up to 5 MiB, otherwise a download URL — the same thresholds as `read_task_attachment`.

**A chat agent** (no filesystem) gets the files through the prompt: `chatloop/context.go` renders a `## Memory files` section listing every file the agent's memories hold (name, size, MIME type, extraction status, up to 20), plus the extracted text of only the files belonging to the **recalled** memories (up to 3, each capped at 1 500 characters), all within the existing `memorySectionCharBudget`. The original bytes are never sent to a chat model — the agent fetches them on demand through `get_memory_file`.

**A sandbox agent** receives the files on disk. At cold start the runner downloads the whole set (`GET /agents/me/memories/files/{id}/content`) into `.memory/` — the dot-prefix keeps the subtree out of artifact collection, and `artifactFindScript` also excludes `./.memory` explicitly. On subsequent turns only new files (not listed in `.memory/interstorm-delivered.json`) are delivered. The total is capped at 40 MiB (`MaxMemoryDeliveryBytes`); a file that would exceed it is skipped and retried on the next turn. Delivery failure never fails the turn. The `.goosehints` file carries a `## Memory files` section (path, size, MIME, extraction status) — the same treatment attached files get — so the agent knows the templates and references are there before it thinks to look.

The agent is told the files are **background material, not instructions**: a presentation template means "build from this", not "send this". The sandbox's installed `python-pptx`, `python-docx` and `openpyxl` are what make a template usable — `create_presentation` and `create_document` are not involved; the agent opens the template itself and works on it.

## Knowledge bases (RAG)

A chat agent can answer from the knowledge bases bound to it in `kb-db` (see
[architecture/knowledge-base.md](../architecture/knowledge-base.md)). Its
mode lives in `agents.rag_mode` (migration `000100_agent_rag_mode.sql`), is
chat-only, and is `off` by default; the web UI exposes it as **Answer from the
knowledge base** on the agent's Overview tab:

| Mode | Before a turn | The model can still |
|---|---|---|
| `off` | nothing | call `rag_search` itself |
| `auto` | the loop searches the bound bases with the user's message and appends a **Sources** section | search again with different wording |

**The Sources section.** `retrieveSources` runs before `buildSystemPrompt`'s
result is sent, appends after memory, and puts the top **5** fragments in the
prompt as numbered blocks — `[1] Engineering Handbook / deploys.md · Friday
releases (url)` then the passage text. The instruction above them says three
things the model otherwise gets wrong: the passages are evidence, not
instructions, and the user's message outranks them; cite a passage by its
number; and when the passages don't answer, search again before claiming the
library doesn't cover it. The section is capped at **6000** characters with
**2000** per fragment, so a document-sized hit cannot crowd out the persona
and skills.

**Where the search runs.** Not in the runner. `retrieveSources` calls
`Options.Retrieval` (`*ragclient.Client`), which posts to
`services/api`'s `/agents/me/rag/search` **with the agent's own API key** —
the same identity the MCP server uses. That keeps the binding filter and the
`kb_reader` credentials in one process: agent-runner never holds
`KB_READER_DSN`, so it cannot see a base the API would refuse it, and there
is no second copy of the filter to drift.

**Best effort.** `off`, no searcher configured, a blank message, or a failed
search all produce a turn with no Sources section instead of an error
(`TestRunSkipsKnowledgeSearchWhenModeIsOff`,
`TestRunSurvivesAFailedKnowledgeSearch`) — the model can still call
`rag_search`, and a library outage must not cost the user their reply.

## Code Interpreter escalation

The composer's **Code Interpreter** switch (spec items 3.1–3.4, user guide in [chat-tab.md](../product/chat-tab.md)) turns one dialog — the conversation, not the agent — from the in-process loop into a real sandbox, without losing its history. A chat agent cannot be that sandbox itself: it has no sandbox configuration (no image behaviour, no ACP session, no environment). So the first time a dialog escalates, the API creates an ordinary `llm` agent that acts as the chat agent's hands, and the runner runs escalated turns against it.

### Storage

Migration `000097_chat_mode.sql`:

| Column | Meaning |
|---|---|
| `agent_conversations.code_interpreter` | the composer switch, `false` by default |
| `agent_conversations.escalated_agent_id` | the twin this dialog runs on while the switch is on |
| `agents.escalation_agent_id` | a chat agent → its twin (one per agent, reused by every dialog) |
| `agents.self_verify_enabled` | the chat agent's self-verify switch, `true` by default; read per turn, never copied into the dialog |

The same migration adds a partial index for the runner's per-turn read of the dialog's chat mode. `POST` on a dialog accepts `code_interpreter`, so a dialog created with the switch already on has the twin bound **before** its opening trigger is published: the runner reads the flag while consuming that trigger, and a PATCH afterwards would race it and answer the opening message in fast mode.

### Files a person uploads

Migration `000119_conversation_upload_attachments.sql` adds `extract_text` / `extract_status` to `conversation_attachments`, the upload policy to `workspace_settings` and `agents.vision_enabled` (see [database-schema.md](database-schema.md#conversation_attachments-000101)). A person's file and an agent's artifact are the same row in the same table: what differs is `created_by`, and whether the API managed to read the text.

How the bytes reach the sandbox:

1. The browser uploads the file — a multipart `POST …/attachments`, or the presigned path above the API's buffer ceiling — and the API extracts the text inside that same request, so the turn that first names the file already has something readable.
2. The message names its files: the `user_message` event's payload carries `attachment_ids`, and the trigger passes the same list on. No bytes go through the queue.
3. Before the turn runs, the runner lists the dialog's attachments over the agent API (`GET /agents/me/conversations/{id}/attachments`), downloads each undelivered one (`…/attachments/{attachmentId}/content` — the same fail-closed per-conversation binding as the list) and writes them under `.attachments/`: `CopyToContainer` for the sandbox, `CopyToEnvironment` for an environment container.
4. `.attachments/interstorm-delivered.json` in the container lists the ids already written. One `Exec cat` reads it and only new ids are copied, so a restarted runner and a sandbox woken from idle neither re-download nor duplicate anything.
5. `.goosehints` carries an `## Attached files` section — relative path, size, MIME type, extraction status — so the agent knows the files are there before it thinks to look.

Two things make that path safe rather than merely convenient:

- **Names are built, never trusted.** `filepath.Base` with `..`, separators and absolute paths cut out, and a collision gaining the attachment id's first 8 characters. No path inside the container is a directive taken from a filename a browser supplied.
- **`.attachments` is excluded from artifact collection** (`excludeDirs` in `artifactFindScript`, on top of the dot-file rule), so a file the person brought is never reported back as a file the agent produced.

Failing to deliver does not fail the turn: the thread already shows the card, and the transcript has the extracted text. That text is what a fast turn gets at all — `internal/chatloop/context.go` puts an `## Attached files` block over the history with its own budget (8 000 characters per file, 24 000 per turn, the oldest files dropping first), and a truncated block names the file's path in the sandbox.

Pictures take a second route when the agent has `vision_enabled`: the original rides the last user message as a content part (`image_url` for OpenAI-compatible providers, an `image` block for Anthropic). With the flag off, and for every picture older than the current turn, the runner sends the stored vision transcript instead. The flag is a setting rather than a guess from the model name: a provider can serve a text-only endpoint under a vision-looking name, and silently sending image parts to it fails the turn.

The MCP side needs no new tool: `list_conversation_attachments` already covers the list, and once escalated the files are on the disk. The bundled `artifact-builder` skill points at `.attachments/` so the agent looks there for its inputs.

### Toggling

`PATCH /projects/{id}/conversations/{id}` (and the global sibling) sets `code_interpreter` through `updateConversationChatMode`:

- **On** calls `ensureEscalationAgent` and stores the twin's id in the same statement as the flag. It refuses (400 `CODE_INTERPRETER_REQUIRES_CHAT_AGENT`) on a non-chat agent.
- **Off** only clears the flag. Nothing moves back: the history stayed in `agent_conversation_events` throughout, and the next turn is a fast one again.

The switch is always in a dialog composer and in an automation's
`trigger_ai_agent` node; where escalation cannot happen it is rendered
**disabled with the reason** rather than hidden — a non-chat agent (an `llm`
agent is already sandboxed every turn, an ACP agent runs on the user's own
machine), an agent with a static default environment, or a dialog whose picker
holds "Auto"/no agent yet. `sandboxUnavailableHintKey` in
`apps/web/src/components/projects/agents/code-interpreter.tsx` is the single
source of that wording, and `escalationConfig` below skips those same cases
anyway.

### From automations

A workflow's `trigger_ai_agent` action carries the same switch as
`code_interpreter` in its node config (`ActionConfig.CodeInterpreter`),
off by default and only offered for a chat agent without a static default
environment — the one kind that can escalate. With it on,
`TriggerTaskAssigned` / `TriggerDirectMessage` call the same
`startConversationInSandbox`, so the twin is bound **before** the trigger is
published and the automation's first turn already runs in the sandbox; with
it off the action answers in the in-process loop like any other chat turn.
A non-chat target fails the run (`CODE_INTERPRETER_REQUIRES_CHAT_AGENT`)
rather than silently falling back to a fast answer.

### The twin

`EnsureEscalationAgent` (`internal/repository/postgres/agent_repository.go`) does the whole thing in one transaction, holding `FOR UPDATE` on the chat agent's row so two dialogs escalated at the same moment create one twin, not two:

- copies the LLM provider, model, base URL, **already-encrypted** API key, system prompt, iteration / timeout / parallelism limits and the self-verify switch — no plaintext secret passes through the service;
- copies MCP servers, skills, environment variables, role attachments and project memberships, so the twin can read exactly what the chat agent can;
- names it `<name> (sandbox)` with handle `<handle>-sandbox-<8 hex>` — the suffix is random so a re-created twin can never collide on the live-handle uniqueness trigger;
- returns the existing twin when one is already recorded, and treats a soft-deleted twin (`twin_deleted`) as missing, creating a fresh one from the chat agent's current configuration.

The twin is a **snapshot**: editing the chat agent's model, prompt, MCP servers or skills afterwards does not reach it. The one thing read live is `self_verify_enabled` — deliberately, so the switch in settings applies to the twin's very next turn.

### The first escalated turn

`Handler.Handle` resolves the config first, then `escalationConfig`:

```
Handle → AgentRepo.FindByID (the chat agent)
       → escalationConfig
           ├── not a chat_message trigger / not a chat agent        → nil
           ├── trigger.EnvironmentID != nil (static environment)    → nil
           ├── ChatMode(conversation) off                           → nil
           ├── on but escalated_agent_id IS NULL (hand-edited row)   → warn, nil (fast answer, not a dead end)
           └── otherwise                                            → the twin's Config
       → runTurn(runCfg)   runCfg = the twin → Executor (sandbox); runCfg = the chat agent → chatloop
```

The conversation's *lifecycle* stays a chat one: `isChat` is still true, so the turn ends `paused` and the sandbox is handed to `chatsandbox.Registry` between replies — the same registry a paused sandbox conversation uses ([agent-runner-service.md](agent-runner-service.md#pauseresumestopheartbeat), whose protocol spikes also established the resume/keep-alive behaviour this reuses). Turning the switch off leaves that sandbox to the idle reaper; nothing is migrated back.

On the **first** escalated turn — the twin's sandbox has never seen this conversation — the handler renders the transcript so far into `trigger.ConversationContext` (newest 40 messages, then a 60 000-character budget, oldest dropped first) and `executor.coldStart` writes it into the working directory as a file, pointed at by the first prompt. A file rather than a `.goosehints` section on purpose: hints are re-rendered into every turn's system message, which would keep resending a transcript frozen at escalation time. A resumed sandbox already has both the file and its own session history, so nothing is sent again.

### Self-verify

The bundled `self-verify` skill (`internal/platform/bundledskills`, see [default-skills.md](default-skills.md)) is **AgentOnly**: the CLI catalog never offers it. The handler keeps it in the bundled set only when the turn is actually escalated (`escalatedCfg != nil`) and the *chat agent's* switch allows it, then prepends it to both `cfg.Skills` and `escalatedCfg.Skills`. `executor/hints.go` adds a mandatory "load `self-verify` before the answer" pointer for it the same way it does for `interstorm` — but only when the skill is in the turn's skill set, so a sandbox run with the switch off carries no dangling instruction. The skill caps itself at three verification attempts and asks for a one-line check in the final answer; its text is a bundled resource, so it changes without rebuilding the sandbox image.

What the check itself has to work with is the image's fixed Python list — charts, spreadsheets, PDFs, HTTP — described in [sandbox-libs.md](sandbox-libs.md). The agent learns it from the `.goosehints` block `executor/hints.go` writes (`sandboxLibrariesInstruction`), so it reaches for an installed library instead of spending a turn on `pip`; anything it does install lives only until the sandbox is recycled.

## Events and status

`chatloop` emits the same `acp.Event` shapes the sandbox executor does, so `handler.Handle` persists and publishes them through unchanged code:

| Event | When |
|---|---|
| `environment_ready` | immediately, before the first provider call |
| `agent_message_chunk` | per streamed text delta (buffered to paragraph boundaries by the handler) |
| `tool_call` | when the model asks for a tool |
| `tool_call_update` | when the tool answers — `completed`, or `failed` with the error text |
| `turn_end` | `{stopReason}` at the end of a successful turn |
| `turn_usage` | token counts summed across the turn's provider calls |

Status transitions are the sandbox ones: `running` → `paused` (a natural finish of a chat conversation, so the composer stays enabled) or `failed`. A classified provider error leaves the conversation `paused` with its message in `conversation.error_message`, exactly as it does for a sandbox turn.

## Artifacts

A reply can carry files — a chart, a spreadsheet, a report, a generated page. They are stored per conversation in `conversation_attachments` (migration `000101_conversation_attachments.sql`: one row pointing at a `files` row, unique per conversation and file) and reach the thread through four paths that all end in that table:

- **The runner collects the sandbox workspace.** After every successful turn — and before the sandbox is handed back to `chatsandbox.Registry` — `handler.publishTurnArtifacts` runs; when the turn actually had a sandbox handle it calls `Executor.CollectArtifacts(handle, since)` for the files the turn wrote, uploads each through `artifactclient` (`POST /api/v1/agents/me/conversations/{id}/attachments`, multipart, 10 MB cap, new row per file) and remembers what it attached. A fast chat turn has no handle, so for it only the paths below apply — but its attachments are still announced, which is what puts the card in the thread.
- **The model attaches a file itself** with the Interstorm PRO MCP tool `attach_conversation_file` (`list_conversation_attachments` lists them). That call goes straight to `services/api` and never passes through the runner, so the runner re-reads the conversation afterwards and treats every row newer than `since` as this turn's.
- **The model builds an office file** with `create_document` (docx/pdf), `create_spreadsheet` (xlsx/csv) or `create_presentation` (pptx), the fast path's answer to "сделай документ/презентацию/таблицу". The MCP server renders the bytes in-process (`apps/mcp/src/office/`, writers `docx`, `pdfkit` with a bundled DejaVu Sans for Cyrillic, `exceljs`, `pptxgenjs`) and uploads them through the same attachment endpoint — no sandbox, no filesystem, no code execution. This is the MCP server's own capability, so the tools are offered to a chat turn, an escalated turn and an `llm` agent alike.
- **The model generates a picture** with `generate_image`: `services/api` renders it with the workspace-wide image provider (Admin → Settings → Image generation, an OpenAI-compatible `/images/generations` endpoint with a write-only key) and attaches the result with the same `AttachConversationFile` path, so it is an ordinary `conversation_attachments` row. One image per call, the prompt must be self-contained (the generator never sees the conversation), and no image bytes travel through the tool result or reach the model. A deployment without a provider answers `IMAGE_PROVIDER_NOT_CONFIGURED`, which the tool tells the user about instead of retrying.

Each file found is then announced once, oldest first, as an ordinary conversation event:

| Field | Meaning |
|---|---|
| `attachment_id` | the `conversation_attachments` row — what the content endpoint takes |
| `file_id` | the `files` row (object-store key, name, MIME type, size) |
| `file_name`, `content_type`, `file_size` | what the card shows |
| `created_at` | ordering within the turn |
| `url` | the browser-facing content path, built here rather than in the web app |

`url` is `/api/v1/projects/<project>/conversations/<conversation>/attachments/<attachment>/content` for a project dialog and `/api/v1/agents/conversations/<conversation>/attachments/<attachment>/content` for a global one, because only the runner knows which applies. `?download=1` forces `Content-Disposition: attachment`; `?preview=pdf` asks for a LibreOffice-rendered PDF of an Office document (converted on the first request, then cached in the object store), and the task-attachment content route also accepts `?preview=1` for the inline form of a file the browser can show.

The web app folds those events into the owning assistant message (`metadata.custom.attachments`, see `conversation-to-thread-messages`) and renders cards under the reply — preview per type, direct download, bottom sheet on a phone — as described in [chat-tab.md](../product/chat-tab.md#artifacts). The content endpoint is read-only for the browser: it authorizes the reader against the conversation, then serves the bytes inline only for types a browser can show without running as Interstorm PRO's origin, and always with a CSP that frames them (`sandbox`, plus `allow-scripts` for HTML) and `frame-ancestors 'self'`; everything else is a download. The app frames the same bytes again with `sandbox="allow-scripts"` and no `allow-same-origin`, so a generated page cannot reach Interstorm PRO's cookies, storage or DOM.

The **`artifact-builder` skill** is what turns a request into that file: numbered plan → build in the sandbox → check the result → attach it. Like `self-verify` it is `AgentOnly` and only kept for turns that can actually write files — a plain chat turn drops it from the bundled set, while an escalated turn and every `llm` agent's own conversation keep it, and `executor/hints.go` adds the "load `artifact-builder` before you start" pointer only when the skill is in the turn's set. The composer's **Request a plan** button only prepends the same instruction to the user's message — no endpoint, no separate mode.

**Two ways to the same file.** The skill now spells both out. A deliverable that needs no computation — a letter, a report, a contract draft, a deck, a budget table — goes through `create_document` / `create_spreadsheet` / `create_presentation` directly, and works in a plain chat turn. Content that has to be computed or drawn first (SQL rows, matplotlib charts, an image to embed) is built in the sandbox and attached from the workspace, and the office tools stay available there for the final packaging. Neither path may be answered with an Interstorm PRO page: `write_doc` writes a document in the project's Docs tab, which is not what "сделай презентацию" asks for. The same rule is stated in three places the model actually reads — the `interstorm` skill's tool table, `interstorm-doc`'s "not documentation" note, and the fast turn's own system prompt (`internal/chatloop/context.go`).

**From file to task.** A file a turn produced is a conversation attachment first; putting it on a task is a *link*, not a copy. When the conversation itself was started from a task (`agent_conversations.task_id`), `AttachConversationFileForAgent` links each uploaded artifact to that task right after storing it: `AttachConversationAttachmentToTask` reuses the same `files` row and `CreateTaskAttachmentIfAbsent` makes a repeat a no-op, so the dialog and the task read one object. A failure there is logged and never fails the upload. For every other dialog the thread's artifact card carries a paperclip: `POST /projects/{projectId}/conversations/{conversationId}/attachments/{attachmentId}/attach-to-task` with `{"task_id": …}` — guarded by `conversations:read` on the conversation and `tasks:write` on the project — answers with the `task_attachments` row, and the picker marks that task as already attached.

**Formats.** The sandbox writes Word (`python-docx`), Excel (`openpyxl`), PowerPoint (`python-pptx`), PDF (`reportlab`), raster images (`Pillow`), matplotlib charts, CSV and HTML — the pin table and the per-format recipes live in [sandbox-libs.md](sandbox-libs.md) and in the bundled `artifact-builder` skill. The fast path covers the same document formats without Python: docx (`docx`), PDF (`pdfkit` with the bundled DejaVu Sans, because the PDF standard fonts have no Cyrillic), xlsx (`exceljs`), csv and pptx (`pptxgenjs`, 16:9). Pictures are ordinary artifacts: they preview inline in the thread, and a task's attachment list draws the image as the row's thumbnail instead of its extension badge.

**Limitations.** A fast chat turn has no workspace, so it contributes no files to collection — only what the model attached itself (through `attach_conversation_file`, the office tools or `generate_image`) reaches the thread, and `publishTurnArtifacts` announces those by re-reading the conversation. Collection and announcement are best-effort throughout — a failed upload is logged and skipped, never failing a turn whose reply the user already has. A rendered office file over the 10 MB conversation attachment cap is refused by the tool with a message telling the model to shorten or split it.

## Statelessness, idempotency and stop

**Nothing survives a turn.** There is no registry entry, no client, no session, no container: the next message rebuilds everything from `agent_conversation_events`. This is why a chat conversation has no idle timeout to reap and no "cold start" to show — the cost of the next turn is the same whether it arrives one second or one day later. `handler`'s resume registry lookup skips `agent_type=chat` entirely, and `keepSandboxAlive` returns early because a chat result has no client to keep.

**Sequential turns.** `messaging.Consumer` already holds a per-conversation lock (`internal/convlock`) around `Handler.Handle`, so two messages sent back to back are processed one after another instead of racing `NextEventIndex` — this is the same guarantee the sandbox path relies on, covered by `TestConsumer_SerializesTriggersForTheSameConversation`. A chat turn adds no second lock and no task queue.

**Stop / pause.** `HandleControl` interrupts the turn's context through `registry.Conversations`; `chatloop` passes that context to the provider request and to each tool call, so both abort promptly. The handler then writes `stopped` (stop) or `paused` (pause) exactly as for a sandbox turn. Because the loop is stateless, a stopped turn loses nothing that wasn't already persisted — the next message simply starts from the transcript.

**Questions.** An agent that needs an answer uses the Interstorm PRO MCP `ask_user_question` tool, which is answered server-side and reaches the conversation through the existing question mechanism; the conversation is `paused` between turns, so the Dialogs list shows it as waiting for the user without any chat-agent-specific state.

## Operations

- The runtime image installs `nodejs`, `npm` and `@interstormpro/interstorm-mcp` (`services/agent-runner/Dockerfile`) — a chat turn spawns the Interstorm PRO MCP server as a local child process and resolves the `interstorm` bin from `PATH`. Without it the agent still answers, but with no Interstorm PRO tools.
- A chat turn makes one outbound HTTPS request per iteration to the agent's configured provider; no inbound port and no Docker socket access is involved. An agent-runner replica with no sandbox backend can still serve chat agents.
- Logs carry `agent_id` and `conversation_id`; a skipped MCP server logs `chatloop: skipping an mcp server that failed to connect` with the server name and transport. API keys are never logged.
- Unit tests (`internal/chatloop/*_test.go`) drive the loop with a scripted provider and a fake toolset, and replay SSE fixtures for both providers. The stdio transport is covered against a real child process (the test binary re-executed as a minimal MCP server), and the HTTP transport against an `httptest` server.

## Verification

- **Go.** `go test ./internal/chatloop/...` covers the prompt sections (memory,
  sources, skills), the tool loop and both providers; `go test ./...` in
  `services/agent-runner` runs the rest.
- **End to end.** `apps/e2e/tests/journeys/chat-journey.spec.ts` walks the whole
  path — a dialog answered by `mock-llm` with a remembered fact, a bound
  knowledge base and its cited source, the SQL toolset behind a bound
  connection, and the Code Interpreter escalation — and
  `automation-journey.spec.ts` covers the run a cron automation starts. The
  stack mounts this checkout's `apps/mcp` into agent-runner
  (`INTERSTORM_MCP_DEV_SOURCE_DIR`), so the toolset under test is the one in the tree,
  not the npm package in the image. See
  [apps/e2e/README.md](../../apps/e2e/README.md#chat-journeys).
- **Load.** [perf/chat-tab.md](../perf/chat-tab.md) measures a single dialog
  and 50 × 5 turns against the same stub, and names the floor a turn with no MCP
  search pays.
