# AI Agent — REST API Design

This document describes the public REST endpoints added to `services/api` for AI Agent management.

All endpoints follow the existing Interstorm PRO API conventions: JWT authentication, project-scoped authorization, and standard error envelope `{"error": "..."}`.

Every agent has an `agent_type` of `llm` (the default when omitted), `acp`, `chat` or `provider_cli`. The types are mutually exclusive in both configuration and execution:

- **`llm`** — Interstorm PRO runs the conversation itself, in an isolated Docker container, using the `llm_provider`/`llm_model`/`llm_api_key`/`llm_base_url` fields. See [overview.md](overview.md) for the sandboxed execution model.
- **`acp`** — the conversation runs on the user's own machine via the [`interstorm-acp-bridge`](../../apps/acp-bridge/README.md) daemon, connecting to a coding CLI (Claude Code, Codex, Gemini CLI, or a custom [ACP](https://agentclientprotocol.com) server) the user already has installed and authenticated there. Interstorm PRO never sees, stores, or requests an LLM credential for `acp` agents — `llm_api_key` is neither required nor read for this type. The only credential Interstorm PRO manages is the bridge connection token described below, which authenticates the WebSocket link, not the LLM.
- **`chat`** — the conversation is answered in-process by `services/agent-runner`, with no sandbox and no checkout, and the same provider fields as `llm`. Two switches belong to this type only: `self_verify_enabled` and `rag_mode` (`"off"` or `"auto"`). See [chat-agent.md](chat-agent.md).
- **`provider_cli`** — Interstorm PRO drives a CLI the user has already logged into, inside one of its static environments; see [environment-management.md](environment-management.md).

---

## Agent Management

### `GET /api/v1/projects/:projectId/agents`

List the agents visible in a project, ordered by name and cursor-paginated: the project's own agents plus any global agents invited into it. Query: `page_size` (1-100, default 30), `cursor` (the previous page's `next_cursor`), `search` (every word must appear in the name, handle or description), `ids` (up to 100 agent ids — a batch lookup), and `scope` (`project` or `global`) to keep only one kind. The same pagination applies to `GET /api/v1/admin/agents` and `GET /api/v1/agents` (the global agents).

The two global listings differ in what they return. `GET /api/v1/admin/agents` needs `agents:read` and returns each agent's full configuration. `GET /api/v1/agents` is open to every signed-in caller, so that anyone can pick a global agent to chat with or invite into a project, and returns only `id`, `agent_scope`, `name`, `handle`, `description`, `avatar_url`, `avatar_thumb_url`, `agent_type`, `llm_provider`, `acp_provider` and `cli_provider`.

**Response:**
```json
{
  "page_size": 30,
  "next_cursor": null,
  "items": [
    {
      "id": "uuid",
      "project_id": "uuid",
      "member_id": "uuid",
      "name": "Dev Bot",
      "handle": "dev-bot",
      "avatar_url": null,
      "agent_type": "llm",
      "llm_provider": "anthropic",
      "llm_model": "claude-sonnet-4-6",
      "llm_base_url": "",
      "acp_provider": null,
      "acp_command": [],
      "has_acp_bridge_token": false,
      "max_iterations": 50,
      "timeout_minutes": 30,
      "created_at": "2026-05-19T00:00:00Z"
    }
  ]
}
```

---

### `POST /api/v1/projects/:projectId/agents`

Create a new agent. This also creates the corresponding `project_members` row with `member_type = 'agent'`.

**Request body (`agent_type: "llm"`, the default):**
```json
{
  "name": "Dev Bot",
  "handle": "dev-bot",
  "agent_type": "llm",
  "llm_provider": "anthropic",
  "llm_model": "claude-sonnet-4-6",
  "llm_api_key": "sk-ant-...",
  "llm_base_url": null,
  "system_prompt": "You are a senior software engineer...",
  "max_iterations": 50,
  "timeout_minutes": 30,
  "role_ids": ["uuid"]
}
```

`llm_provider`, `llm_model`, and `llm_api_key` are required when `agent_type` is `llm`. `llm_api_key` is stored in the secrets store; only a reference (`llm_api_key_secret`) is kept on the `agents` row.

**Request body (`agent_type: "acp"`):**
```json
{
  "name": "Local Claude Code",
  "handle": "local-claude",
  "agent_type": "acp",
  "acp_provider": "claude-code",
  "role_ids": ["uuid"]
}
```

`acp_provider` (one of `claude-code`, `codex`, `gemini-cli`, `goose`, `opencode`, `custom`) is required when `agent_type` is `acp`. `acp_command` is required only when `acp_provider` is `custom` — built-in providers resolve a default launch command themselves, via a small registry in the bridge daemon itself (`apps/acp-bridge/internal/provider`, e.g. `"goose"` → `["goose", "acp"]`), not anything Interstorm PRO's own backend knows about. `acp_model` and `acp_effort` are optional strings (`acp` agents only; accepted on create and update, project-scoped and global, and returned on the agent when non-empty). The bridge passes each to the agent exactly as stored when it starts a session, so they take effect on the next session rather than one already running; Interstorm PRO trims both and rejects a value longer than 200 bytes or containing control characters with `400` and code `AGENT_ACP_MODEL_INVALID`, but does not check that the provider supports it: a value the agent rejects is logged by the bridge and the provider default is used. An empty string clears a value on update. None of the `llm_*` fields apply to `acp` agents, nor do `system_prompt`, `git_committer_name`, or `git_committer_email` — the local ACP client owns its own system prompt and git identity, so Interstorm PRO rejects a non-empty value for any of those fields on a non-`llm` agent (create and update, project-scoped and global) with `400` and code `AGENT_FIELD_NOT_SUPPORTED_FOR_TYPE`. The message and `error_details.fields` (comma-separated) name the offending fields, e.g. `field not supported for this agent type: system_prompt, git_committer_email`. Empty values are accepted, so clients that echo defaults keep working. The same applies to `provider_cli` agents (project-scoped only).

**Response:** `201 Created` with the created agent object.

---

### `GET /api/v1/projects/:projectId/agents/:agentId`

Get a single agent, including its MCP servers and skills.

**Response:**
```json
{
  "id": "uuid",
  "name": "Dev Bot",
  "handle": "dev-bot",
  "agent_type": "llm",
  "system_prompt": "...",
  "mcp_servers": [
    {
      "id": "uuid",
      "server_name": "fetch",
      "transport": "stdio",
      "command": "uvx",
      "args": ["mcp-server-fetch"],
      "is_enabled": true
    }
  ],
  "skills": [
    {
      "id": "uuid",
      "skill_name": "developer",
      "skill_source": "inline",
      "triggers": ["implement", "fix", "refactor"],
      "is_enabled": true
    }
  ]
}
```

---

### `PATCH /api/v1/projects/:projectId/agents/:agentId`

Update agent configuration. `agent_type` itself is immutable after creation — only the fields belonging to the agent's existing type (`llm_*` or `acp_*`) can be updated.

---

### `DELETE /api/v1/projects/:projectId/agents/:agentId`

Soft-delete the agent and its corresponding project member. Stops any running conversations for this agent.

---

## ACP Local Bridge

Endpoints for `acp`-type agents only; return an error for `llm`-type agents.

### `POST /api/v1/projects/:projectId/agents/:agentId/acp-bridge-token`

Issue a new local-bridge connection token, invalidating any previous one. The plaintext token is returned once — only its hash is persisted, so it cannot be retrieved again after this response.

**Response:**
```json
{
  "token": "<plaintext-token>",
  "run_command": "interstorm-acp-bridge run --agent-id <agent-id> --token <plaintext-token> --server https://your-interstorm-instance.example.com"
}
```

---

### `GET /api/v1/projects/:projectId/agents/:agentId/acp-bridge-status`

Live connected/disconnected status for the agent's local bridge, proxied from `services/agent-runner`'s presence check.

**Response:**
```json
{ "connected": true }
```

---

## Agent MCP Servers

### `GET /api/v1/projects/:projectId/agents/:agentId/mcp-servers`

List MCP servers configured on an agent. **Response:** `{"items": [...]}`, each item shaped like the `mcp_servers` entries above.

---

### `POST /api/v1/projects/:projectId/agents/:agentId/mcp-servers`

Add an MCP server to an agent.

**Request body:**
```json
{
  "server_name": "repomix",
  "transport": "stdio",
  "command": "npx",
  "args": ["-y", "repomix@1.4.2", "--mcp"],
  "env": {}
}
```

---

### `PATCH /api/v1/projects/:projectId/agents/:agentId/mcp-servers/:serverId`

Update or enable/disable an MCP server.

---

### `DELETE /api/v1/projects/:projectId/agents/:agentId/mcp-servers/:serverId`

Remove an MCP server from an agent.

---

## Agent Skills

### `GET /api/v1/projects/:projectId/agents/:agentId/skills`

List skills attached to an agent. **Response:** `{"items": [...]}`, each item shaped like the `skills` entries above.

---

### `POST /api/v1/projects/:projectId/agents/:agentId/skills`

Add a skill to an agent.

**Request body (inline):**
```json
{
  "skill_name": "code-review-guide",
  "skill_source": "inline",
  "skill_content": "---\nname: code-review-guide\ndescription: Project code review guidelines.\n---\n\n# Code Review Guidelines\n...",
  "triggers": ["review", "pr"]
}
```

**Request body (GitHub URL):**
```json
{
  "skill_name": "github-workflow",
  "skill_source": "github_url",
  "source_url": "https://github.com/OpenHands/extensions/blob/main/github/SKILL.md",
  "triggers": ["github", "git"]
}
```

**Request body (attach a catalog package):**
```json
{
  "package_id": "uuid"
}
```

`skill_source` is one of `inline`, `marketplace`, `github_url`, `uploaded`, or `git`. Attaching by `package_id` is the only form that makes the skill multi-file: the API fills `skill_name`/`skill_content` from the package's manifest and stamps `skill_source` with the package's own (`uploaded`/`git`), and the runner then materializes the package's other files beside `SKILL.md` in the sandbox. Sending both forms is rejected; an unknown `package_id` is `SKILL_PACKAGE_NOT_FOUND`.

---

### `PATCH /api/v1/projects/:projectId/agents/:agentId/skills/:skillId`

Update or enable/disable a skill.

---

### `DELETE /api/v1/projects/:projectId/agents/:agentId/skills/:skillId`

Remove a skill. Detaching a catalog-backed skill deletes only this row; the package stays in the catalog.

---

## Skill Catalog

Workspace-level, browsable before any agent is involved: one catalog for the whole installation, `/api/v1/skill-packages` — there is no project-scoped variant, but both a project agent and a global agent can attach from it. A package is a directory — `SKILL.md` (YAML frontmatter with `name`, `description`, `version`) plus whatever it needs beside it — stored as `skill_packages` + `skill_package_files` (see [database-schema.md](database-schema.md#skill_packages--skill_package_files-000096)). Attaching it to an agent is still an ordinary `agent_skills` row carrying `package_id`.

All of these routes need the `agents:read` (list/get) or `agents:write` (upload/import/delete) action.

### `GET /api/v1/skill-packages`

List the catalog. **Response:** `{"items": [...]}` — each item is `id`, `name`, `description`, `version`, `source` (`builtin` | `uploaded` | `git`), `source_url`/`source_ref`/`source_path` (git only), `file_count`, `total_size`, `usage_count` (agents with it attached), `created_at`, `updated_at`.

### `GET /api/v1/skill-packages/:packageId`

The same entry plus `files` (`path`, `size`, `mode`) and `manifest` (SKILL.md verbatim, for the catalog's preview).

### `POST /api/v1/skill-packages/upload`

`multipart/form-data`, one of two shapes: a `.zip` sent as `file`, or a directory picker's files sent repeatedly as `files`, each with its relative path as the part's filename (`scripts/build.py`). Both end up as the same tree. Limits: 200 files, 8 MiB per file, 32 MiB total, and `SKILL.md` must be present and parse. Imports are idempotent by name — re-uploading a skill replaces its files and bumps `updated_at`.

### `POST /api/v1/skill-packages/import`

```json
{
  "repository_url": "https://github.com/org/skills",
  "path": "skills/pdf-report",
  "ref": "main"
}
```

Fetches the repository's archive over HTTPS (github.com, gitlab.com, bitbucket.org, codeberg.org; no git binary, no credentials — public repositories only), takes the tree under `path` (empty = repository root, one wrapper directory is stripped), and runs it through the same validation as an upload. `ref` is a branch, tag or commit; empty means `main`.

### `POST /api/v1/skill-packages/:packageId/refresh`

Re-imports the entry from the Git coordinates it was created with (`source_url`, `source_ref`, `source_path`) and applies what the repository has now: the entry keeps its id and every agent that attached it stays attached. Only `source = git` can be refreshed; an upload has no upstream (`SKILL_PACKAGE_SOURCE_UNSUPPORTED`).

**Response:** the package as it now stands plus the diff against what was stored:

```json
{
  "package": { "id": "uuid", "name": "release-notes", "version": "1.5.0", "files": ["..."] },
  "version_before": "1.4.0",
  "version_after": "1.5.0",
  "added": ["templates/changelog.md"],
  "updated": ["SKILL.md"],
  "removed": [],
  "up_to_date": false
}
```

`up_to_date` means neither a path nor the version nor the description changed; such a refresh writes nothing and leaves `updated_at` alone, so the catalog's "last updated" stays honest. A manifest that renames the skill is refused (`SKILL_PACKAGE_MANIFEST_INVALID`): the name is the catalog's key, and renaming would leave every attachment pointing at an entry under a name it no longer has.

### `DELETE /api/v1/skill-packages/:packageId`

Delete a package and its files. While an agent still attaches it the request is refused with **409** `SKILL_PACKAGE_IN_USE`, quoting how many agents use it — a delete that silently unbound those agents was the behaviour the catalog replaced. The web UI offers the two-step **Detach and delete** instead, which is this same route with `?detach=true`: it deletes the agents' `agent_skills` rows first, then the package and its files.

Manifest problems are reported as `SKILL_PACKAGE_MANIFEST_MISSING`, `SKILL_PACKAGE_MANIFEST_INVALID`, `SKILL_PACKAGE_TOO_LARGE`, `SKILL_PACKAGE_EMPTY`, `SKILL_PACKAGE_SOURCE_UNSUPPORTED`, `SKILL_PACKAGE_FETCH_FAILED`, or `SKILL_PACKAGE_NAME_RESERVED` (the name matches a reserved built-in), each mapped to a localized message in the web UI.

---

## Agent Environment Variables

`llm`-type agents only — secret environment variables injected into the agent's sandbox container at conversation start (e.g., a repo-specific token an MCP server needs). Unsupported for `acp` agents, which run entirely in the user's own local environment instead.

### `GET /api/v1/projects/:projectId/agents/:agentId/env-vars`

List env vars for an agent. **Response:** `{"items": [...]}`. Values are always redacted (`"***"`) — the plaintext is never returned once set.

---

### `POST /api/v1/projects/:projectId/agents/:agentId/env-vars`

Add an env var.

**Request body:**
```json
{ "key": "GITHUB_TOKEN", "value": "ghp_..." }
```

---

### `PATCH /api/v1/projects/:projectId/agents/:agentId/env-vars/:envVarId`

Replace an env var's value.

---

### `DELETE /api/v1/projects/:projectId/agents/:agentId/env-vars/:envVarId`

Remove an env var.

---

## LLM Models & Skill Templates

Two read-only, project-agnostic reference endpoints under `/api/v1/agents`, used by the agent creation/edit UI:

### `GET /api/v1/agents/llm-models`

Proxies to `services/agent-runner`'s `/llm/models`, returning the verified LLM models available, grouped by provider.

If agent-runner is unreachable (for example, scaled to 0 with `INTERSTORM_AGENT_RUNNER=no`), the endpoint returns `200` with `{}` and logs a warning. A runner that answers with an error still returns `500`.

---

### `GET /api/v1/agents/skill-templates`

Lists the built-in skill templates (`developer`, `ba`, `manual-tester`, `po-assistant`) that a new agent's skills can be seeded from — see [overview.md](overview.md#skill-templates).

**Response:**
```json
[
  {
    "slug": "developer",
    "name": "Developer",
    "description": "...",
    "content": "---\nname: developer\n...",
    "triggers": ["implement", "fix", "refactor"]
  }
]
```

---

## Conversations

Conversations are project-scoped, not nested under a specific agent — a project's conversation history spans all of its agents.

### `GET /api/v1/projects/:projectId/conversations`

List conversations for the project, cursor-paginated (not offset-based).

**Query params:** `?status=running&agent_id=<uuid>&cursor=<opaque>&page_size=20`

**Response:**
```json
{
  "items": [
    {
      "id": "uuid",
      "agent_id": "uuid",
      "agent_name": "Dev Bot",
      "agent_handle": "dev-bot",
      "trigger_type": "task_assigned",
      "task_id": "uuid",
      "status": "running",
      "iteration_count": 12,
      "branch_name": "agent/implement-oauth-login",
      "pr_url": null,
      "started_at": "2026-05-19T10:00:00Z",
      "finished_at": null
    }
  ],
  "page_size": 20,
  "next_cursor": "<opaque-or-null>"
}
```

---

### `GET /api/v1/projects/:projectId/conversations/:conversationId`

Get full conversation detail.

---

### `GET /api/v1/projects/:projectId/conversations/:conversationId/events`

Offset-paginated list of conversation events. `event_type`'s value space depends on the agent's `agent_type` — see [realtime-events.md](realtime-events.md#events) for the full table of values for each.

**Query params:** `?offset=0&limit=50` (`limit` capped at 200, defaults to 50)

**Response (`llm`-type agent, via `services/agent-runner`):**
```json
{
  "items": [
    {
      "id": "uuid",
      "event_index": 0,
      "event_type": "user_message",
      "event_source": "user",
      "payload": { "content": { "type": "text", "text": "Implement the OAuth login flow..." } },
      "created_at": "2026-05-19T10:00:01Z"
    },
    {
      "id": "uuid",
      "event_index": 1,
      "event_type": "tool_call",
      "event_source": "agent",
      "payload": { "sessionUpdate": "tool_call", "toolCallId": "call_1", "title": "Developer: Shell" },
      "created_at": "2026-05-19T10:00:03Z"
    }
  ],
  "total": 45
}
```

---

### `GET /api/v1/projects/:projectId/conversations/:conversationId/attachments`

The files an agent left in the conversation (phase 4.8), oldest first — the same list the runner reads after a turn to announce them, and the one the thread's cards come from. Requires `conversations:read` on the project.

**Response:** `{"data": [ConversationAttachment]}`
```json
{
  "data": [
    {
      "id": "uuid",
      "conversation_id": "uuid",
      "file_id": "uuid",
      "created_at": "2026-11-24T10:00:05Z",
      "file": {
        "id": "uuid",
        "file_name": "sales-report.docx",
        "content_type": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
        "file_size": 21043,
        "created_at": "2026-11-24T10:00:04Z"
      }
    }
  ]
}
```

---

### `GET /api/v1/projects/:projectId/conversations/:conversationId/attachments/:attachmentId/content`

Streams one attachment's bytes with the reader's own session (the object store is private; no presigned URL is involved). Inline for the types a browser can show without executing as Interstorm PRO's origin — images, PDF, plain text, Markdown, JSON, and CSP-sandboxed HTML/SVG — and a download for everything else; `?download=1` always forces a download.

**Headers:** `Content-Type`, `Content-Disposition` (`inline` or `attachment`, RFC 5987-encoded name), `X-Content-Type-Options: nosniff`, `Cache-Control: private, max-age=300`, and for inline types a CSP — `sandbox; frame-ancestors 'self'`, with `allow-scripts` added for HTML so a generated page keeps its charts working while staying in an opaque origin.

---

### `POST /api/v1/agents/me/conversations/:conversationId/attachments`

Agent self-service upload: a multipart request with a single `file` part, 10 MB cap. Used by `agent-runner`'s artifact collection (files the turn wrote into the sandbox) and by the MCP `attach_conversation_file` tool (a file the model produced itself). One file per request keeps a failure attributable to one artifact instead of a whole batch.

Authorized by being the agent this conversation runs as (its `agent_id`, or its sandbox twin) — deliberately **not** behind `conversations:write`, which agents do not hold by default. **Response:** `201 Created` with the `ConversationAttachment` shape above.

### `GET /api/v1/agents/me/conversations/:conversationId/attachments`

The agent's own view of the same list — what the MCP `list_conversation_attachments` tool calls.

**Global chat:** the project-less siblings sit in the same `/agents` group — `GET /agents/conversations/:conversationId/attachments` and `GET /agents/conversations/:conversationId/attachments/:attachmentId/content`. They authorize the reader against the conversation itself; there is no project role involved, exactly like the global conversation reads above.

---

### `POST /api/v1/agents/me/conversations/:conversationId/images`

`generate_image`'s endpoint. Body: `{"prompt": "…", "size"?: "1024x1024", "file_name"?: "…"}`. The API renders the picture with the workspace-wide image provider — Admin → Settings → Image generation, an OpenAI-compatible `/images/generations` endpoint whose key is stored encrypted, with `IMAGE_PROVIDER_*` as an environment fallback — and attaches it through the same `AttachConversationFile` path as the upload above, so generated pictures need no separate storage or ACL, and no base64 ever enters the response. The prompt is capped at 4000 characters and the downloaded result at 24 MB.

Authorized exactly like the attachment uploads: the caller must be this conversation's agent. **Response:** `201 Created` `{"attachment": …, "model": "…", "size": "…"}`. A deployment without a configured provider answers `409 IMAGE_PROVIDER_NOT_CONFIGURED`; a provider-side failure is `502 IMAGE_GENERATION_FAILED`.

---

### `POST /api/v1/projects/:projectId/conversations/:conversationId/pause`

Interrupt the in-flight turn without tearing anything down — for `llm` agents the container keeps running; for `acp` agents a `pause_turn` message is forwarded to the bridge. A no-op if nothing is currently running. There is no `resume` endpoint.

**Response:** `200 OK` `{"message": "conversation pause requested"}`

---

### `POST /api/v1/projects/:projectId/conversations/:conversationId/stop`

Permanently stop a conversation. For `llm` agents this also destroys the container; for `acp` agents a `stop_turn` message is forwarded to the bridge instead.

**Response:** `200 OK` `{"message": "conversation stopped"}`

---

### `POST /api/v1/projects/:projectId/conversations/:conversationId/heartbeat`

Keepalive ping (~30s interval) from a client actively viewing a conversation, refreshing its idle timer.

**Response:** `200 OK` `{"status": "ok"}`

---

### `POST /api/v1/projects/:projectId/conversations/:conversationId/messages`

Send an additional message to a conversation. Requires the conversation to already be in `running` status — sending to a `paused` conversation returns an error rather than resuming it.

**Request body:**
```json
{
  "message": "Actually, please also add tests for the new endpoint."
}
```

---

## Agent Chat Sessions

Chat sessions are nested under their agent, not the project — a session is always between one member and one agent.

### `GET /api/v1/projects/:projectId/agents/:agentId/chat-sessions`

List chat sessions for the calling member with this agent. **Response:** `{"items": [...]}`.

---

### `POST /api/v1/projects/:projectId/agents/:agentId/chat-sessions`

Start a new chat session with an agent.

**Request body:**
```json
{
  "message": "Can you help me write the acceptance criteria for PACA-42?"
}
```

**Response:** `201 Created` `{"session": {...}, "conversation": {...}}`.

---

### `POST /api/v1/projects/:projectId/agents/:agentId/chat-sessions/:sessionId/messages`

Send a follow-up message in an existing chat session. **Response:** `201 Created` `{"conversation": {...}}` — the (possibly new) conversation this message triggered. There is no separate "list messages" endpoint — a session's `conversation_id` links to its conversation, whose message history is read via the conversation events endpoint above.
