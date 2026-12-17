# AI Agent — Database Schema

This document describes the tables that support AI Agents in Interstorm PRO — both **project agents** (owned by a single project) and **global agents** (owned by none, invited into projects on demand). It reflects the actual current schema, not the original design; see `services/api/migrations/` for the authoritative, ordered source of truth.

For the full workspace-wide schema (users, projects, tasks, etc.), see [`docs/architecture/database-schema.md`](../architecture/database-schema.md), which includes this same DBML alongside everything else.

## Migrations

| File | Purpose |
|---|---|
| `000008_add_ai_agents.sql` | Original tables: `agents`, `agent_mcp_servers`, `agent_skills`, `agent_chat_sessions`, `agent_conversations`, `agent_conversation_events`. Extends `project_members` with `member_type`/`agent_id` so an agent can be a project member alongside humans. |
| `000010_add_trigger_prompts_to_agents.sql`, `000019_drop_agent_trigger_prompts.sql` | Added, then dropped, per-trigger system prompt columns on `agents` — superseded by the agent execution service's fixed trigger-context skills. Net effect on the current schema: none. |
| `000017_add_agent_environment_variables.sql` | Adds `agent_environment_variables`: per-agent secret env vars, encrypted at rest, injected into the sandbox at run time. |
| `000020_drop_agent_clone_pr_permissions.sql` | Drops `agents.can_clone_repos`/`can_create_prs` — cloning and PR creation became runtime capabilities available to every agent, not a per-agent toggle. |
| `000022_add_acp_agents.sql` | Adds ACP (Agent Client Protocol) agents: `agent_type` ('llm' \| 'acp'), `acp_provider`, `acp_command`, `acp_bridge_token_hash`. An ACP agent delegates to a coding CLI the user runs locally, connected over an authenticated bridge daemon, instead of running an LLM loop in Interstorm PRO's own infrastructure. |
| `000031_add_global_agents.sql` | Adds **global agents** — see below. |
| `000095_agent_memories.sql` | Adds `agent_memories`: what an agent remembers across conversations, scoped to one project or to the project-less (global chat) scope. `embedding vector(768)` is added only where the `vector` extension is available. |
| `000096_skill_packages.sql` | Multi-file skills: adds the workspace catalog `skill_packages` + `skill_package_files`, and a nullable `agent_skills.package_id` so attaching to an agent is still an `agent_skills` row — see below. |
| `000101_conversation_attachments.sql` | Artifacts in chat (phase 4.8): adds `conversation_attachments`, the join between a conversation and an ordinary `files` row, plus its two indexes. See below. |
| `000125_agent_web_switch.sql` | Adds `agents.web_enabled`: whether this agent's `web_search` / `web_fetch` / `save_page_to_knowledge` calls are answered at all. `true` by default, so the column is a kill switch and not a grant; the other switch is the deployment's `web_search_settings.enabled` row (see [`000124`](../architecture/database-schema.md)). See [web tools](web-tools.md). |
| `000141_agent_memory_files.sql` | Files in agent memory. Drops the `agent_memories_content_not_blank` CHECK (a memory may now be a file with no prose) and adds `agent_memory_files`: a join table from a memory to the shared `files` registry, with denormalised `agent_id`/`project_id` for the cold-start delivery query, `extract_text`/`extract_status` mirroring conversation attachments, and cascade on both sides. See below. |

---

## Global Agents

Every agent before `000031` was a **project agent**: owned by exactly one project (`agents.project_id NOT NULL`), created there, and deleted along with it. `000031` adds a second kind:

- **Project agent** (`agent_scope = 'project'`, unchanged): `project_id` set, no `global_role_id`. Behaves exactly as before.
- **Global agent** (`agent_scope = 'global'`): `project_id` is `NULL`. It has no home project of its own — instead it:
  - Chats with any user directly from the home page and admin pages, with no project context (`agent_chat_sessions`/`agent_conversations` rows where `project_id IS NULL` and `actor_account_id` identifies the human instead of a `project_members` row).
  - Is **invited into a project** exactly the way a human is added as a member: `POST /projects/:id/members` with `agent_id` instead of `user_id`, creating an ordinary `project_members` row. Once invited, it behaves identically to a project agent inside that project — task assignment, `@mention`, project chat, project-role permissions all work unmodified, because none of that logic was ever keyed on `agents.project_id`, only on the `project_members` row existing.
  - Can be invited into **many projects at once** — `uq_pm_project_agent` (`000008`) was already scoped per `(project_id, agent_id)`, not per `agent_id` alone, so this needed no schema change. Each project it's in gets independent conversations; a single conversation is always scoped to one project (or to none, for the global chat).
  - Has its own platform-level roles — platform-wide `role_attachments` rows (`principal_type = 'agent'`, `project_id` NULL), set with `PUT /admin/agents/:agentId/roles` — deciding what it may do when acting with no project context, e.g. from the home/admin chat. (Before `000064` this was `agents.global_role_id`, an FK to `global_roles`; that column is now unused and kept only until a later migration drops it. Inside a project the agent is judged by the roles attached to its membership there.)

`ck_agents_scope` enforces the two shapes stay mutually exclusive:

```sql
(agent_scope = 'project' AND project_id IS NOT NULL AND global_role_id IS NULL)
OR
(agent_scope = 'global' AND project_id IS NULL)
```

A global chat session or conversation has no `project_members` row to identify the human by (there may be none — the agent might not be invited into any project yet), so `agent_chat_sessions` and `agent_conversations` each gain an `actor_account_id UUID REFERENCES users(id)` column that stands in for `member_id`/`triggered_by_member_id` in that case. Both tables enforce "exactly one of the project-scoped shape or the global-actor shape" via a CHECK constraint (`ck_agent_chat_sessions_actor`, `ck_agent_conversations_actor`) — see the table definitions below.

**Scope note:** global agents can chat, and — once invited into a project — do project work the same as any project agent. They cannot create or manage user accounts or platform roles; no MCP tool exposes that capability to any agent, project or global (a deliberate safety boundary, not a schema limitation).

---

## Tables

### `agents`

```dbml
Table agents {
  id uuid [primary key]
  project_id uuid [null, ref: > projects.id, note: 'NULL for a global-scope agent (agent_scope = global). The existing ON DELETE CASCADE FK is never triggered by a NULL value, so deleting a project still cleans up only its own project agents.']
  agent_scope varchar [not null, default: 'project', note: 'project | global. See ck_agents_scope.']
  global_role_id uuid [null, ref: > global_roles.id, note: 'LEGACY since 000064, unused for authorization (global agent roles are role_attachments rows). Only ever set for a global-scope agent. ON DELETE RESTRICT.']
  name varchar [not null, note: 'Display name shown in the project member list / agent picker']
  handle varchar [not null, note: '@mention handle. Unique per project for a project agent; unique workspace-wide for a global agent.']
  avatar_url varchar [null]

  // Shape: LLM agent vs ACP agent (000022)
  agent_type varchar [not null, default: 'llm', note: 'llm | acp']

  // LLM configuration — empty string for agent_type = acp
  llm_provider varchar [not null, note: 'LiteLLM provider prefix, e.g. anthropic, openai']
  llm_model varchar [not null, note: 'LiteLLM model name, e.g. claude-sonnet-4-6']
  llm_api_key_secret varchar [not null, note: 'Encrypted at rest; never returned by the API']
  llm_base_url varchar [null, note: 'Optional custom base URL (e.g. Azure or a local LLM)']

  // ACP configuration — set only for agent_type = acp
  acp_provider varchar [null, note: 'claude-code | codex | gemini-cli | goose | opencode | custom. Required when agent_type = acp.']
  acp_command jsonb [not null, default: '[]', note: 'Launch command + args; only meaningful when acp_provider = custom']
  acp_model text [not null, default: '', note: 'Optional model name the bridge requests when it starts a session, passed as entered. Empty = provider default.']
  acp_effort text [not null, default: '', note: 'Optional reasoning-effort value the bridge requests when it starts a session, passed as entered. Empty = provider default.']
  acp_bridge_token_hash varchar [null, note: 'SHA-256 digest of the current local-bridge auth token. Plaintext shown once, never persisted. No global-scope bridge-token endpoint exists yet — see Known Gaps.']

  system_prompt text [not null, default: '']
  max_iterations integer [not null, default: 50, note: 'Hard cap on agent reasoning steps per conversation']
  timeout_minutes integer [not null, default: 30, note: 'Wall-clock timeout for a single conversation']
  web_enabled boolean [not null, default: true, note: '000125. Kill switch for web_search / web_fetch / save_page_to_knowledge, read beside the deployment\'s web_search_settings.enabled row. True for every agent, including the ones created before it: the switch refuses, it never grants.']
  git_committer_name varchar [not null, default: 'interstorm-agent']
  git_committer_email varchar [not null]

  created_by uuid [null, ref: > users.id]
  created_at timestamp [not null]
  updated_at timestamp [not null]
  deleted_at timestamp [null]

  indexes {
    (project_id, handle) [unique, note: 'Partial unique: WHERE deleted_at IS NULL AND project_id IS NOT NULL']
    (handle) [unique, note: 'Partial unique: WHERE deleted_at IS NULL AND project_id IS NULL — global agents']
    (agent_scope)
    (global_role_id) [note: 'Partial: WHERE global_role_id IS NOT NULL']
  }
}
```

> A previous version of this document described a separate `agent_types` template table (with `slug`, `default_llm_provider`, etc.) and an `agents.agent_type_id` FK to it. Neither ever existed in the schema that actually shipped in `000008` — this doc was aspirational, not a description of the real migration. Agent presets today are a small client-side constant (`AGENT_PRESETS` in `apps/web/src/lib/agent-api.ts`) that just pre-fills the create form, not a database-backed concept.

### `agent_environment_variables` (000017)

Per-agent secret environment variables, encrypted at rest, injected into the agent's sandbox at run time.

```dbml
Table agent_environment_variables {
  id uuid [primary key]
  agent_id uuid [not null, ref: > agents.id, note: 'ON DELETE CASCADE']
  key text [not null]
  encrypted_value text [not null]
  created_at timestamp [not null]
  updated_at timestamp [not null]

  indexes {
    (agent_id, key) [unique]
  }
}
```

### `agent_mcp_servers`

Custom MCP server configurations attached to an agent. Each row is one entry in the `mcpServers` map. Scope-agnostic — works identically for a project or global agent, keyed only by `agent_id`.

```dbml
Table agent_mcp_servers {
  id uuid [primary key]
  agent_id uuid [not null, ref: > agents.id]
  server_name varchar [not null, note: 'Key in mcpServers map, e.g. "fetch", "repomix"']
  transport varchar [not null, note: 'stdio | sse | http | oauth']
  command varchar [null, note: 'Binary to execute for stdio transport']
  args jsonb [not null, default: '[]']
  url varchar [null, note: 'Server URL for sse/http/oauth transport']
  env jsonb [not null, default: '{}']
  is_enabled boolean [not null, default: true]
  created_at timestamp [not null]
  updated_at timestamp [not null]

  indexes {
    (agent_id, server_name) [unique]
  }
}
```

### `agent_skills`

Skills associated with an agent, stored as full `SKILL.md` content and materialized into the sandbox workspace at conversation start. Scope-agnostic, same as `agent_mcp_servers` above.

`skill_content` is always the skill's own `SKILL.md` text — even for a row attached from the catalog, where it is the manifest a `chat` agent (which has no filesystem) is given in its prompt, and the fallback if the package is later deleted. `package_id` is what makes a row multi-file: `NULL` for a self-contained skill, set for a catalog package whose other files are read from `skill_package_files` at run time.

```dbml
Table agent_skills {
  id uuid [primary key]
  agent_id uuid [not null, ref: > agents.id]
  skill_name varchar [not null]
  skill_source varchar [not null, note: 'inline | marketplace | github_url | uploaded | git']
  skill_content text [not null, default: '']
  source_url varchar [null]
  package_id uuid [null, ref: > skill_packages.id, note: 'Set when attached from the workspace catalog. ON DELETE SET NULL — the row degrades to a single-file skill instead of vanishing.']
  triggers jsonb [not null, default: '[]']
  is_enabled boolean [not null, default: true]
  created_at timestamp [not null]
  updated_at timestamp [not null]

  indexes {
    (agent_id, skill_name) [unique]
    (package_id) [name: 'idx_agent_skills_package']
  }
}
```

### `skill_packages` / `skill_package_files` (000096)

The workspace skill catalog, browsable before any agent is involved: one `skill_packages` row per skill, named workspace-wide, with its version, provenance and last refresh. A skill is a directory — `SKILL.md` (the manifest, with YAML frontmatter carrying `name`, `description`, `version`) plus whatever it needs beside it — so the files themselves live one-per-row in `skill_package_files` as bytes, which lets a `.docx` template or a `.png` survive the round trip.

The importer (`internal/domain/skillpkg`) is the only writer: it rejects absolute and `..` paths before insert, requires the manifest, caps 200 files / 8 MiB each / 32 MiB total, and records `mode` 0755 for a shebang script so the sandbox can run it directly. The `ck_skill_package_files_path` CHECK is the belt to that braces.

```dbml
Table skill_packages {
  id uuid [primary key]
  name varchar(64) [not null, unique, note: 'Workspace-wide unique.']
  description text [not null, default: '']
  version varchar(32) [not null, default: '1.0.0']
  source varchar(16) [not null, note: 'builtin | uploaded | git']
  source_url varchar(512) [null, note: 'Repository URL for source = git.']
  source_ref varchar(128) [null, note: 'Branch, tag or commit the git import read.']
  source_path varchar(512) [null, note: 'Subdirectory inside the repository that holds the skill.']
  created_by uuid [null, ref: > users.id, note: 'ON DELETE SET NULL']
  created_at timestamp [not null]
  updated_at timestamp [not null, note: 'Bumped by every re-import, so it doubles as the catalog’s update date.']
}

Table skill_package_files {
  id uuid [primary key]
  package_id uuid [not null, ref: > skill_packages.id, note: 'ON DELETE CASCADE']
  path varchar(512) [not null, note: 'Relative to the skill root, slash-separated, e.g. SKILL.md or scripts/build.py.']
  content bytea [not null]
  mode integer [not null, default: 420, note: 'Unix mode bits — 0644, or 0755 for an executable script.']
  created_at timestamp [not null]

  indexes {
    (package_id, path) [unique, name: 'uq_skill_package_files_path']
  }
}
```

### `agent_memories` (000095)

Facts an agent chose to remember across conversations — saved by the agent itself through the Interstorm PRO MCP `memory_save` tool, or written by a human from the agent's Memory tab. A chat agent gets the three most relevant rows added to each turn's system prompt; see [chat-agent.md](chat-agent.md#memory).

Scope is exact, never fuzzy: a row belongs to one project **or** to the project-less scope, and a turn only ever recalls its own scope, so a global agent invited into several projects cannot carry one project's notes into another.

```dbml
Table agent_memories {
  id uuid [primary key]
  agent_id uuid [not null, ref: > agents.id]
  project_id uuid [null, ref: > projects.id, note: 'Scope. NULL = the project-less (global chat) scope, matched with IS NULL — never “any project”.']
  account_id uuid [null, ref: > users.id, note: 'Who taught it, when a human did. NULL for a memory the agent saved itself. ON DELETE SET NULL.']
  content text [not null]
  embedding vector(768) [null, note: 'Only created when the vector extension is available; unused until semantic recall lands.']
  created_at timestamp [not null]
  last_used_at timestamp [null, note: 'Stamped when the memory is recalled into a prompt.']

  indexes {
    (agent_id, project_id, created_at) [name: 'idx_agent_memories_agent_project_created']
    (agent_id, created_at) [name: 'idx_agent_memories_agent_created']
  }
}
```

`agent_memories_content_not_blank` was dropped by `000141`: a memory may now be a file with no prose at all. The rule "text or file, never neither" moved into the service layer, which is the only place that knows whether files are coming with the row. The API still caps content at 4000 characters.

### `agent_memory_files` (000141)

Files an agent keeps in its memory, alongside or instead of its prose. A memory may carry up to five files — a presentation template, a logo, a brand book — stored as original bytes in the shared `files` registry. `agent_id` and `project_id` are denormalised from the memory row (kept in step by the service) so the cold-start delivery query — "every file this agent remembers in this scope" — does not pay for a join. `extract_text` and `extract_status` mirror `conversation_attachments`: the same vocabulary (`none | ready | failed | skipped | too_large`), the same synchronous extraction at upload time.

```dbml
Table agent_memory_files {
  id uuid [primary key]
  memory_id uuid [not null, ref: > agent_memories.id, note: 'ON DELETE CASCADE — deleting the memory forgets its files.']
  agent_id uuid [not null, ref: > agents.id, note: 'Denormalised from the memory row. ON DELETE CASCADE.']
  project_id uuid [null, ref: > projects.id, note: 'NULL = global scope. Denormalised from the memory row. ON DELETE CASCADE.']
  account_id uuid [null, ref: > users.id, note: 'Who put the file there, when a human did. NULL for something the agent stored itself. ON DELETE SET NULL.']
  file_id uuid [not null, ref: > files.id, note: 'The shared files registry. ON DELETE CASCADE — deleting the file record removes the association; the stored object is left to the existing file-cleanup path.']
  extract_status text [not null, default: 'none', note: 'none | ready | failed | skipped | too_large. Repositories list enum columns explicitly, so the insert sets it rather than relying on the default.']
  extract_text text [not null, default: '', note: 'Text read out of the file at upload time, capped at MaxStoredExtractChars; the runner trims it to the per-file prompt budget. Empty when nothing was read.']
  created_at timestamp [not null]

  indexes {
    (memory_id, file_id) [unique]
    (agent_id, project_id, created_at) [name: 'idx_agent_memory_files_agent_project_created', note: 'The cold-start delivery query: one agent''s whole file set in one scope.']
    (file_id) [note: 'Reverse lookup for cleanup and the ON DELETE CASCADE from files.']
    (memory_id) [note: 'The memory tab lists one memory''s files.']
  }
}
```

Limits: 10 MiB per file (`MaxAttachmentContentSize`), ≤ 5 files per memory (`MaxMemoryFilesPerMemory`), the workspace extension blacklist (`attachmentdom.ErrAttachmentTypeBlocked`). Delivery to a sandbox is capped at 40 MiB total (`MaxMemoryDeliveryBytes`); a file that would exceed it is skipped and retried on the next turn. See [chat-agent.md](chat-agent.md#memory-files) for the full delivery and prompt contract.

### `agent_chat_sessions`

Persistent chat sessions between a human and an agent. Each session accumulates messages across possibly-many conversations and can be resumed.

```dbml
Table agent_chat_sessions {
  id uuid [primary key]
  agent_id uuid [not null, ref: > agents.id]
  project_id uuid [null, ref: > projects.id, note: 'A project chat session. NULL for a global chat session — see actor_account_id.']
  member_id uuid [null, ref: > project_members.id, note: 'The human project member chatting with a project agent. NULL for a global chat session.']
  actor_account_id uuid [null, ref: > accounts.id, note: 'The account chatting with a global agent from the home/admin pages, identified directly — there may be no project_members row for them at all. NULL for a project chat session. ON DELETE RESTRICT (users are only ever soft-deleted).']
  title varchar [null, note: 'Auto-generated or user-set session title']
  last_message_at timestamp [null]
  created_at timestamp [not null]
  updated_at timestamp [not null]
}
```

`ck_agent_chat_sessions_actor` enforces exactly one shape:

```sql
(project_id IS NOT NULL AND member_id IS NOT NULL AND actor_account_id IS NULL)
OR
(project_id IS NULL AND member_id IS NULL AND actor_account_id IS NOT NULL)
```

### `agent_conversations`

Tracks each agent run. One row per trigger invocation — a task assignment, an `@mention`, a chat message, or (for a global agent) a global chat message.

```dbml
Table agent_conversations {
  id uuid [primary key, note: 'Also used as the ACP session/conversation identifier agent-runner passes to Goose']
  agent_id uuid [not null, ref: > agents.id]
  project_id uuid [null, ref: > projects.id, note: 'NULL for a global-chat conversation (project_id IS NULL + actor_account_id IS NOT NULL)']

  // Trigger context
  trigger_type varchar [not null, note: 'task_assigned | comment_mention | chat_message | description_write | automation_message. Global chat always uses chat_message — project_id IS NULL is what distinguishes it.']
  task_id uuid [null, ref: > tasks.id]
  comment_id uuid [null, note: 'activities row id for the triggering comment']
  chat_session_id uuid [null, ref: > agent_chat_sessions.id]
  triggered_by_member_id uuid [null, ref: > project_members.id, note: 'A project-scoped human member. NULL for the automation-workflow engine or a global-chat conversation (see actor_account_id).']
  actor_account_id uuid [null, ref: > accounts.id, note: 'Set only for a global-chat conversation — the account chatting with a global agent, identified directly. ON DELETE RESTRICT.']

  // Execution state
  status varchar [not null, default: 'queued', note: 'queued | running | paused | finished | failed | stopped']
  container_id varchar [null]
  host_port integer [null]
  iteration_count integer [not null, default: 0]
  error_message text [null]

  // Repository context — always null for a global-chat conversation; a
  // conversation with no project has no repo to clone
  repo_plugin_id uuid [null]
  repo_clone_url varchar [null]
  branch_name varchar [null]
  pr_url varchar [null]

  persistence_dir varchar [null]

  // Naming & soft delete (000058_add_conversation_title.sql)
  title text [null, note: 'Set by agent-runner from the underlying Goose session title (best-effort, only while title_set_by_user is false), or directly by a user rename. NULL means no name yet — the frontend then falls back to the agent name.']
  title_set_by_user boolean [not null, default: false, note: 'Once a user renames the conversation, the best-effort copy of the Goose title from agent-runner can never overwrite it again.']
  deleted_at timestamp [null, note: 'Soft delete — never a hard DELETE, since agent-runner may still be mid-teardown against this row and the AgentQueueConsumer worker terminal-status lookup must keep resolving it. User-facing reads (GetConversation/GetGlobalConversation) treat a non-null value as not-found; FindConversationByID itself is not filtered.']

  started_at timestamp [null]
  finished_at timestamp [null]
  created_at timestamp [not null]
  updated_at timestamp [not null]
}
```

`ck_agent_conversations_actor` enforces `triggered_by_member_id` and `actor_account_id` are never both set — the three resulting actor states are:

| `triggered_by_member_id` | `actor_account_id` | Meaning |
|---|---|---|
| set | NULL | Project-scoped human member triggered this |
| NULL | NULL | Automation-workflow engine triggered this, no human involved |
| NULL | set | A human triggered this via the global chat, outside any project |

### `agent_conversation_events`

Individual events emitted during a conversation — unchanged by `000031`; a global conversation's events are rows here exactly like a project conversation's.

```dbml
Table agent_conversation_events {
  id uuid [primary key]
  conversation_id uuid [not null, ref: > agent_conversations.id]
  event_index integer [not null, note: 'Sequential index within the conversation (0-based)']
  event_type varchar [not null, note: 'ACP session/update kind for llm agents: agent_message_chunk | tool_call | tool_call_update | turn_end (see services/agent-runner/internal/acp/types.go)']
  event_source varchar [not null, note: 'agent | user | system | environment']
  payload jsonb [not null, default: '{}']
  created_at timestamp [not null]

  indexes {
    (conversation_id, event_index) [unique]
  }
}
```

### `conversation_attachments` (000101, extended by 000119)

The files carried by a conversation — a chart, a report, a generated page, and since `000119` a file a person uploaded from their own disk. A join table rather than a column on `files`, because one file may also be a task attachment, and the conversation side needs its own audit columns. The bytes stay in the shared `files` registry (and the object store behind it).

```dbml
Table conversation_attachments {
  id uuid [primary key]
  conversation_id uuid [not null, ref: > agent_conversations.id, note: 'ON DELETE CASCADE']
  file_id uuid [not null, ref: > files.id, note: 'ON DELETE CASCADE']
  created_by uuid [null, ref: > accounts.id, note: 'ON DELETE SET NULL — a human attaching by hand; NULL for the agent-runner/MCP path']
  created_at timestamp [not null]
  extract_text text [null, note: '000119. Text read out of the file at upload time, kept up to 200k characters; the runner trims it to the per-file and per-turn budgets. This is the whole substrate for a chat turn, which has no filesystem.']
  extract_status text [not null, default: 'none', note: "000119. none|ready|failed|skipped|too_large (CHECK conversation_attachments_extract_status_check) — 'none' is an agent artifact never offered for extraction, 'skipped' means the deployment has no extractor configured, 'too_large' a presigned file past the inline read ceiling. AttachConversationFile writes the column explicitly: these repositories list every enum column in the INSERT rather than leaning on the DEFAULT."]

  indexes {
    (conversation_id, file_id) [unique, name: 'uq_conversation_attachments_conversation_file']
    (conversation_id, created_at, id) [note: 'the thread’s list order']
    (file_id) [note: 'reverse lookup and cascade from files']
  }
}
```

Only `conversation_id` is the scope: a global-chat conversation (`project_id IS NULL`) uses the same table and is authorized through `actor_account_id`, exactly like its events.

Which message carried which files is deliberately not a column here. The `user_message` event is written by `services/agent-runner`, so its id does not exist at the moment the person sends; the ids travel in that event's `payload.attachment_ids`, and the row above stays conversation-scoped — a file remains listed and downloadable after the turn, and reaches a sandbox started later. The upload policy (`attachment_blocked_extensions`, `attachment_max_file_bytes`, `attachment_max_files_per_turn`, `attachment_max_turn_bytes`, `attachment_presigned_enabled`, `attachment_presigned_max_file_bytes`, each CHECK-bounded) lives on the single `workspace_settings` row (see the [architecture schema](../architecture/database-schema.md)), and `agents.vision_enabled` decides whether uploaded pictures are sent to the model as image content parts.

---

## Modified: `project_members`

Unchanged by `000031` — this is what makes "invite a global agent into a project" reuse the existing member-add path rather than needing new schema. From `000008`:

```sql
ALTER TABLE project_members
  ADD COLUMN member_type VARCHAR NOT NULL DEFAULT 'human'
  CHECK (member_type IN ('human', 'agent'));

ALTER TABLE project_members
  ADD COLUMN agent_id UUID NULL REFERENCES agents(id);

ALTER TABLE project_members
  ADD CONSTRAINT ck_pm_member_type_ref
  CHECK (
    (member_type = 'human' AND user_id IS NOT NULL AND agent_id IS NULL)
    OR
    (member_type = 'agent' AND agent_id IS NOT NULL AND user_id IS NULL)
  );

-- Scoped per (project_id, agent_id), not per agent_id alone — this is what
-- lets one global agent be invited into many projects at once.
CREATE UNIQUE INDEX uq_pm_project_agent
  ON project_members (project_id, agent_id)
  WHERE deleted_at IS NULL AND member_type = 'agent';
```

---

## Schema Relationships (DBML)

```dbml
// A project agent belongs to a project; a global agent belongs to none and
// is instead exposed as a project member per project it's invited into.
Ref: agents.project_id > projects.id
Ref: agents.global_role_id > global_roles.id
Ref: project_members.agent_id > agents.id [note: 'null for human members']

// Agent configuration — scope-agnostic, keyed only by agent_id
Ref: agent_mcp_servers.agent_id > agents.id [delete: cascade]
Ref: agent_skills.agent_id > agents.id [delete: cascade]
Ref: agent_environment_variables.agent_id > agents.id [delete: cascade]

// A skill may be attached from the workspace catalog; the catalog's files
// belong to the package, not to any one agent
Ref: agent_skills.package_id > skill_packages.id [delete: set null]
Ref: skill_package_files.package_id > skill_packages.id [delete: cascade]
Ref: skill_packages.created_by > users.id [delete: set null]

// Conversations reference the agent and, for a project conversation, the
// project/task/triggering member; a global-chat conversation instead
// carries actor_account_id and a null project_id
Ref: agent_conversations.agent_id > agents.id
Ref: agent_conversations.project_id > projects.id
Ref: agent_conversations.task_id > tasks.id
Ref: agent_conversations.triggered_by_member_id > project_members.id
Ref: agent_conversations.actor_account_id > accounts.id
Ref: agent_conversations.chat_session_id > agent_chat_sessions.id

// Events belong to a conversation
Ref: agent_conversation_events.conversation_id > agent_conversations.id [delete: cascade]

// Artifacts point at a conversation and at a shared files row; either
// side disappearing removes the association, not the other side
Ref: conversation_attachments.conversation_id > agent_conversations.id [delete: cascade]
Ref: conversation_attachments.file_id > files.id [delete: cascade]

// Chat sessions tie an agent to a human — via a project member for a
// project session, or directly via actor_account_id for a global session
Ref: agent_chat_sessions.agent_id > agents.id
Ref: agent_chat_sessions.project_id > projects.id
Ref: agent_chat_sessions.member_id > project_members.id
Ref: agent_chat_sessions.actor_account_id > accounts.id
```

---

## Index Strategy

| Table | Key indexes |
|---|---|
| `agents` | `(project_id, handle)` partial unique (project agents), `(handle)` partial unique (global agents), `(agent_scope)`, `(global_role_id)` partial |
| `agent_environment_variables` | `(agent_id, key)` unique |
| `agent_conversations` | `(agent_id, status)`, `(task_id)`, `(chat_session_id)`, `(actor_account_id)` partial |
| `agent_conversation_events` | `(conversation_id, event_index)` unique, `(conversation_id, event_type)` |
| `conversation_attachments` | `(conversation_id, file_id)` unique, `(conversation_id, created_at, id)` for the thread's order, `(file_id)` for the reverse lookup |
| `agent_chat_sessions` | `(agent_id, member_id)`, `(project_id, member_id)`, `(agent_id, actor_account_id)` partial |
| `agent_skills` | `(agent_id, skill_name)` unique, `(package_id)` — usages count and detach-on-delete |
| `skill_packages` | `(name)` unique |
| `skill_package_files` | `(package_id, path)` unique |

---

## Known Gaps

These are deliberate scoping decisions from the global-agents implementation, not oversights to silently work around:

- **No ACP bridge token endpoint at global scope.** `POST /projects/:projectId/agents/:agentId/acp-bridge-token` is project-scoped only. A global agent can be created with `agent_type = 'acp'`, but has no way to generate a bridge token — the admin UI for creating a global agent only offers `agent_type = 'llm'` for this reason. ACP's whole premise (a local CLI running against a checked-out repo) doesn't have an obvious global-scope equivalent, since a global chat has no project/repo context.
- **No "list all global conversations across agents" endpoint.** Only per-agent chat sessions are listable (`GET /agents/:agentId/chat-sessions`). The Agent Chats page (`apps/web/src/routes/_authenticated/agent-chats`) fans out one session-list query per chattable agent rather than a single aggregate call.
