# Changelog

All notable changes to the Interstorm PRO MCP server (`@interstormpro/interstorm-mcp`) will be documented in this file.

The package version follows the main Interstorm PRO repository release and is published on every new release.

## [Unreleased]

### Fixed
- A checklist item next to a blank line is parsed without a space before its text (`write_doc` and `push` stored `" task"` for `* [ ] task` in a loose list).
- `create_sprint` and `update_sprint` accept a `goal`, and `update_sprint` clears it when `goal` is `null` ([#597](https://github.com/Paca-AI/paca/issues/597)).
- `update_task` accepts `sprintId: null`, which moves the task out of its sprint and back to the backlog ([#597](https://github.com/Paca-AI/paca/issues/597)).
- `update_task` accepts `null` for `assigneeId` (unassigns), `startDate` and `dueDate` (clears the date); the API already allowed it but the tool schema rejected it ([#611](https://github.com/Paca-AI/paca/issues/611)). `statusId` and `typeId` stay plain strings on purpose: the API accepts `null` for them too, but a task with no status or type sits in no board column. The start and due date descriptions now say RFC 3339 timestamp, which is what the API accepts; a date-only value is rejected.
- Preserve legacy link URLs when inline text omits `styles` or sets it to `null`; malformed content still degrades safely to text.
- Malformed BlockNote links in comments degrade to recoverable plain text instead of breaking MCP task and activity reads ([#589](https://github.com/Paca-AI/paca/issues/589)).

### Added
- **Memory files** (`src/api/memory-client.ts`, `src/tools/memory-tools.ts`) — two new tools that let an agent store and read files as part of its own long-term memory, so a template, a logo or a reference document survives across conversations without being re-uploaded. `memory_save_file` reads a file from the machine this MCP server runs on (the same `readFile` pattern as `upload_task_attachment`) and stores its original bytes as a new memory via `POST /api/v1/agents/me/memories/files` (multipart); the optional `content` is the memory's text caption — what recall matches on — and may be empty, since a memory may hold a file and nothing else. `get_memory_file` reads one file back: text files come back as plain text (≤2 MB), images as a viewable picture (≤5 MB), and anything larger or binary comes back as a download address the agent can fetch with its own key. `memory_list` now includes a `files` array on each memory, so the agent can discover file ids without a separate call. The memory client (`InterstormAPIMemoryClient`) gained `saveFile`, `downloadMemoryFileContent` and `getMemoryFileDownloadUrl`. See `ALL_TOOLS.md`.
- **Project meetings** (`src/api/meeting-client.ts`, `src/tools/meeting-tools.ts`) — three tools over the same routes the Meetings page uses, so an agent asked "book a review with the team tomorrow at eleven" no longer has to say it cannot: `create_meeting` (`POST /api/v1/projects/:projectId/meetings`), `list_meetings` (`GET .../meetings/?filter=&source_task_id=&limit=&cursor=`, soonest first, one page at a time) and `get_meeting` (`GET .../meetings/:meetingId`). A booking takes a title, an optional `scheduledAt` as an RFC 3339 instant with an offset (absent means the server books it as starting now), an optional `durationMinutes` (5 to the server's `MEETING_MAX_DURATION_MINUTES`, 480 by default; 60 when omitted) and an optional `sourceTaskId` — which has to be a task of the same project, because it is where the protocol is attached later. The reply states the meeting is scheduled rather than live, so an agent does not tell someone a call has started. The two refusals that never change between retries are named in the tool text: meetings switched off on the instance and a project role without `meetings:write`; the API decides both, as it does for the screens. Reading a transcript and writing a protocol stay with the people in the room. See `ALL_TOOLS.md`.
- **Astro site creation** (`src/tools/site-tools.ts`) — `create_site` is the agent entry over the same `POST /api/v1/projects/:projectId/sites` the Sites wizard posts to, so both funnels share one service path: an agent scaffolds a project's Astro site from an official starter (`minimal`, `blog`, `portfolio`, `marks`), optionally linked to a repository from `list_repositories`, and the reply carries the provisioning status — `creating`/`provisioning` says it is still building, `ready` says the site is live, `error` surfaces the failure and where to retry it. Gated server-side on the project's `sites:write` action, the same as the screens are. See `ALL_TOOLS.md`.
- **Site workspace commit and image generation** (`src/tools/site-tools.ts`) — two tools that make an agent's site turn real: `commit_site` posts `POST /api/v1/projects/:projectId/sites/:siteId/commit` to commit the site's environment workspace and push it to the linked repository, which is where an editing turn lands (the repository is the source of truth and auto-deploy republishes from the pushed commit) and, unlike `git_push`, it is allowed on the site's default branch because the push is the release; a clean tree answers `committed: false` instead of pretending, and a site with no repository answers `SITE_NO_REPOSITORY`. `generate_site_image` posts `.../sites/:siteId/images/generate` to draw a picture with the instance's admin-managed image provider into the site's `public/images` library and returns the `url` content should cite, so an agent never invents a filename; without a configured provider it fails with `IMAGE_PROVIDER_NOT_CONFIGURED` and tells the agent to ask for the setting rather than retry. Both gated on the project's `sites:write` action. See `ALL_TOOLS.md`.
- **Site duplication** (`src/tools/site-tools.ts`) — `duplicate_site` is the agent entry over `POST /api/v1/projects/:projectId/sites/:siteId/duplicate`: it copies a `ready` site's workspace files (falling back to a shallow clone of its repository when the environment has lost them) into a new site with a new slug, its own environment and the same starter, so "make me a second version of this one" is not a rebuild. The copy deliberately starts clean — hosting mode paca, no domain, no public address, no auto-deploy, no lead intake — because two sites must not answer to one form or one certificate. The `repositoryId` it may push to is a repository the user created first; the product has no way to create one in the providers. A source that is not `ready` answers `SITE_NOT_READY`, a taken slug answers `SITE_SLUG_TAKEN`. Gated on the project's `sites:write` action, the same as the screens are. See `ALL_TOOLS.md`.
- **Web search and scraping** (`src/api/web-client.ts`, `src/tools/web-tools.ts`) — three tools an agent can call from any execution plane: `web_search` (query → numbered, citable snippets, with `top` up to 10 and `fetch_top` up to 2 to read those pages in the same call), `web_fetch` (one page → its text, `truncated` when the platform cut it) and `save_page_to_knowledge` (one page → a source of a knowledge base the agent is bound to). The HTTP requests are made by the API process under the agent's own key (`POST /api/v1/agents/me/web/search`, `POST /api/v1/agents/me/web/fetch`, `POST /api/v1/agents/me/rag/sources`), never from the sandbox, so the rate limit, the 15-minute cache, the refusal of private addresses and the size cap apply wherever the agent runs and the answer stays citable. Web access is on for every agent by default — `web_enabled` on the agent and the deployment-wide switch in Admin → Settings → LLM turn it off, and a switched-off call answers `disabled` rather than disappearing. One engine serves the stand and a superadmin picks it (DuckDuckGo with no key by default, SearXNG by base URL, Yandex Search API by key). The result states its status as what to do next, because `empty`, `blocked` and `not_configured` need three different reactions from a model. See `ALL_TOOLS.md`.
- **`create_document`, `create_spreadsheet` and `create_presentation`** — the server renders the file itself (`src/office/`, on `docx`, `pdfkit` with the bundled DejaVu Sans, `exceljs` and `pptxgenjs`) and attaches it to the conversation the way `attach_conversation_file` does, so a fast chat turn — no sandbox, no filesystem, no code execution — can still hand someone a real Word, PDF, Excel, CSV or PowerPoint file. `create_document` takes typed blocks (heading, paragraph, bullets, numbered, quote, table, page break; at most 200 blocks and 60 000 characters) in docx or pdf; `create_spreadsheet` takes named sheets with a header row (at most 20 sheets of 5 000 rows by 60 columns), while CSV is exactly one sheet, UTF-8 with a BOM, with leading `=`, `+`, `-` and `@` escaped; `create_presentation` takes a 16:9 deck (at most 60 slides, 12 bullets each, optional speaker notes). A rendered file above the 10 MB attachment limit is refused with a message instead of failing mid-upload. These tools write files, not Interstorm PRO pages: `write_doc` remains the page tool.
- **SQL and 1C data connectors** (phase 5) — seven read-only tools over connections a workspace administrator binds to an agent. `sql_list_connections`, `sql_list_tables`, `sql_table_schema` and `sql_query` reach a team's PostgreSQL, MySQL or SQL Server through a connection bound to this agent: one statement per call, `SELECT` / `WITH` / `SHOW` / `EXPLAIN` only (a read-only lexer runs before any server is opened), and rows come back capped with a `truncated` flag. `onec_list_connections`, `onec_list_entities` and `onec_entity_data` reach a team's own 1C through its OData publication: entity sets come from `$metadata` (cached for a day), `onec_entity_data` takes an OData `$filter` and a `top`/`skip` window (`top` at most 1000) and caches a page for 60 seconds, and reference fields are returned as JSON with `Ref_Key` and `Description` so an agent can name an object and still match it again. Both families run as the agent's own API key, so a connection that is not bound (or is disabled) is a 404, and neither has a write path: the 1C client only ever issues `GET`. See `ALL_TOOLS.md`.
- **`attach_conversation_file` and `list_conversation_attachments`** — an agent turns a file it produced into a conversation artifact, so the person it is chatting with gets it as a card with a preview and a download link instead of a path on a machine they cannot reach (phase 4.8). `attach_conversation_file` uploads one file per call as a multipart `file` part (10 MB cap), defaults the name to the file's base name and the content type to a guess from its extension, and accepts an optional `conversationId` — without it the tool targets the conversation the server is running inside. `list_conversation_attachments` lists what is already attached, oldest first, so the agent can check before producing the same chart twice.
- **`pull_docs` and `push_docs` tools** — run `pull` and `push` from the MCP server, so an agent asked to "pull docs" mirrors the project's documents to Markdown files (default `.interstorm/docs`) instead of reading them one by one with `read_doc`. It takes `projectId`, `dir` and `force`; `push_docs` takes `file`, `path`, `note`, `task`, `lock`, `force` and `dryRun`. A conflict is reported without being a tool error. Files and mirror folders are confined to the server's working directory, the system temp folder and `INTERSTORM_MCP_FILE_ROOTS`, and a pulled mirror folder gets its own `.gitignore`.
- **Edit pulled documents as files** — `push` on a file in a `pull` mirror edits the document it came from: only the blocks the edit reaches are rewritten, the rest are sent exactly as stored (formatting Markdown cannot show included), with `If-Match` against the pulled version. An edit that would move formatted content is refused with its line. Editor habits (CRLF, a byte order mark, trailing spaces outside code, blank-line runs, `-` bullets, blank lines between list items, a nested item indented with a tab or four spaces, numbered items all written `1.`, table padding) are not edits, and the file is rewritten to Interstorm PRO's Markdown after the push. `pull` merges a file edited here with changes made in Interstorm PRO (`git merge-file --diff3`, journalled so an interrupted pull is finished, never merged twice), writing conflict markers that `push` refuses until they are resolved, fenced code included. See "Editing documents as files" in the README ([#747](https://github.com/Paca-AI/paca/issues/747)).
- **`pull` and `push` commands** — `npx @interstormpro/interstorm-mcp pull` mirrors a project's documents to Markdown files and later moves only what changed (one request when nothing did); `npx @interstormpro/interstorm-mcp push <file>` writes a repository file to a document by path as a managed copy, with `If-Match` against the last push, a diff of what changed in Interstorm PRO on conflict, and optional locking. See "Command line" in the README ([#747](https://github.com/Paca-AI/paca/issues/747)).
- **Partial document reads, `grep_docs` and `edit_doc`** ([#747](https://github.com/Paca-AI/paca/issues/747)) — `read_doc` takes `outline` (headings with line numbers), `section` (one heading's part) or `lines` (`"40-80"`), numbers the lines it returns and shows the document's ETag. `grep_docs` finds lines across documents, literal or regex, with context, and prints `Folder/Title:12: text`; line numbers are lines of the Markdown `read_doc` returns. `edit_doc` replaces an exact string: only the blocks the text touches are rewritten, every other block is sent back exactly as stored, with `If-Match` and one automatic retry when someone else wrote in between; a locked managed copy is refused with the repository file to edit instead.
- **`search_docs` and `search_tasks`** — keyword search across document titles + body text and task titles/`#number`/descriptions, returning compact results with excerpts so agents can find context without walking `list_docs` / paging `list_tasks`. Backed by a new `GET /projects/{id}/docs/search` endpoint and a `search_content=true` option on the task list endpoint. Matching is literal and case-insensitive (not fuzzy/semantic) and is per text run, so a phrase split across differently-formatted runs may not match.

### Changed
- **`ask_user_question` asks a batch instead of one question** — the tool takes `questions[]` (1-6 questions, each with its own `options` and `multiSelect`) and puts the whole batch into ONE comment on a task or document, so the user answers everything in one reply that mentions the agent. Previously each call was its own question, and a model that needed four clarifications made four calls in one turn: the user's answer to the first one came back alone and the other three were lost, so the agent had to ask again. Passing both `question` and `questions` (or neither) is a schema error; the single `question` + `options` form keeps working, because skills, agents and stored tool calls were written with it. The payload keeps the first question at the top level and adds `questions`, so a web build older than batching still renders a card. A batch is capped at 6 questions and 10 options each, the ceiling `interstorm-clarify` already recommends.
- **Start-up no longer waits for the Markdown converter** — `utils/converters.ts` loads jsdom and `@blocknote/core` on first use instead of importing them into the module graph of every launch. They were ~3 s of a `interstorm` start-up, and the agent runner spawns one process per chat turn, so a turn's first token waited for a converter it usually never touched: on the e2e stand a chat turn's first token was p50 5.1 s before and p50 0.9 s after (see `docs/perf/chat-tab.md` in the main repository). `handleToolCall` and `runCli` await the new `convertersReady()` before converting, so the first `write_doc`/`edit_doc`/`push` after a launch converts once the editor has loaded instead of failing.
- **Gantt view type** — `create_view` and `update_view` take `viewType: "gantt"` for the timeline layout, which was called `roadmap` before ([#748](https://github.com/Paca-AI/paca/issues/748)). The API still accepts `roadmap` for one release and stores it as `gantt`.
- **Paged list tools** — list tools no longer read a whole list on the agent's behalf. Each returns one page and, when more remain, ends with a line telling the agent which `cursor` to pass to the same tool for the next page (`cursor` / `pageSize` are accepted by `list_projects`, `list_sprints`, `list_project_members`, `list_project_roles`, `list_task_links`, `list_task_attachments`, `list_task_activities`, `list_doc_activities`, `list_docs` and `get_automation`). `list_docs` now lists one folder (folders first, then documents) instead of rendering the whole tree; paths in `read_doc` / `write_doc` / `delete_doc` / `move_doc` are resolved one component at a time by exact name, `search_docs` locates each hit through its folder chain, and `get_task` loads the first 20 of each related list and says how to continue. Activity lists are returned newest first.
- **IAM-style roles** — the project role and member tools follow the new roles API. `create_project_role` / `update_project_role` take a `policy` document (Allow/Deny statements with `domain:verb` actions and path-style resources) instead of a `permissions` list; `add_project_member` and `update_project_member_role` take `roleIds` (a member can hold several roles, and updating replaces the set); `get_my_project_permissions` returns the caller's IAM actions.

### Removed
- **Permission-based tool filtering** — the server no longer fetches the caller's permissions at startup or hides tools it predicts would fail. Every tool is listed unconditionally; the Interstorm PRO API enforces permissions on each call and a disallowed call now surfaces as a normal "Permission denied: ..." tool error instead of the tool being missing from the list. This also fixes an unpinned caller (no `INTERSTORM_PROJECT_ID`) seeing few or no tools when their permission fetch returned little or nothing.

### Planned
- Batch operations for bulk task updates
- Pagination and filtering options for list tools
- Search functionality across projects and tasks
- Unit and integration test coverage

---

## [0.3.1] — 2026-06-05

Full changelog: [github.com/InterstormPRO/interstorm/releases/tag/v0.3.1](https://github.com/InterstormPRO/interstorm/releases/tag/v0.3.1)

No MCP-specific changes. Released in sync with the main repository.

---

## [0.3.0] — 2026-06-04

Full changelog: [github.com/InterstormPRO/interstorm/releases/tag/v0.3.0](https://github.com/InterstormPRO/interstorm/releases/tag/v0.3.0)

No MCP-specific changes. Released in sync with the main repository (AI agent integration).

---

## [0.2.0] — 2026-05-22

Full changelog: [github.com/InterstormPRO/interstorm/releases/tag/v0.2.0](https://github.com/InterstormPRO/interstorm/releases/tag/v0.2.0)

### Added
- **Permission-based tool filtering** — tools are filtered at startup based on the authenticated user's or agent's permissions. Unauthorized tools are hidden rather than returning errors.
- **Agent mode** — set `INTERSTORM_AGENT_ID` + `INTERSTORM_PROJECT_ID` to impersonate a project agent using the server's global `AGENT_API_KEY`.
- **User single-project mode** — set `INTERSTORM_PROJECT_ID` without `INTERSTORM_AGENT_ID` to scope all tools to a single project.
- **Project members** (5 tools): `list_project_members`, `add_project_member`, `get_my_project_permissions`, `update_project_member_role`, `remove_project_member`.
- **Project roles** (4 tools): `list_project_roles`, `create_project_role`, `update_project_role`, `delete_project_role`.
- **Task types** (5 tools): `list_task_types`, `create_task_type`, `update_task_type`, `delete_task_type`, `set_default_task_type`.
- **Task statuses** (4 tools): `list_task_statuses`, `create_task_status`, `update_task_status`, `delete_task_status`.
- **Views** (9 tools): `list_views`, `create_view`, `reorder_views`, `get_view`, `update_view`, `delete_view`, `list_task_positions`, `bulk_move_tasks`, `move_task`.
- **Custom fields** (5 tools): `list_custom_fields`, `create_custom_field`, `get_custom_field`, `update_custom_field`, `delete_custom_field`.
- **Attachments** (3 tools): `list_task_attachments`, `get_attachment_download_url`, `delete_task_attachment`.
- **Document folders** (4 tools): `list_doc_folders`, `create_doc_folder`, `update_doc_folder`, `delete_doc_folder`.
- **Document snapshots** (2 tools): `list_doc_snapshots`, `get_doc_snapshot`.
- **GitHub integration** (7 tools): `get_github_integration`, `set_github_token`, `delete_github_token`, `list_github_repositories`, `list_linked_github_repos`, `link_github_repository`, `unlink_github_repository`.
- **Task GitHub** (5 tools): `list_task_prs`, `link_pr_to_task`, `unlink_pr_from_task`, `create_branch_for_task`, `list_task_branches`.
- **Task activities** (4 tools): `list_task_activities`, `add_task_comment`, `update_task_comment`, `delete_task_comment`.
- **Plugin tools** — plugins that declare an `mcp.remoteEntryUrl` in their manifest are loaded dynamically at startup. Their tools appear alongside core tools with no distinction from the client's perspective.

### Changed
- Total tool count: **23 → 81 tools** across **16 categories**.
- Task detail enriched with additional fields (story points, parent task, tags, custom fields).

---

## [0.1.1] — 2026-04-28

Full changelog: [github.com/InterstormPRO/interstorm/releases/tag/v0.1.1](https://github.com/InterstormPRO/interstorm/releases/tag/v0.1.1)

### Fixed
- Project tool descriptions clarified to specify that `projectId` parameters expect a UUID, not a project name.

---

## [0.1.0] — 2026-04-28

Full changelog: [github.com/InterstormPRO/interstorm/releases/tag/v0.1.0](https://github.com/InterstormPRO/interstorm/releases/tag/v0.1.0)

### Added
- Initial release of `@interstormpro/interstorm-mcp`.
- API key authentication via `X-API-Key` header (`INTERSTORM_API_KEY` environment variable).
- **Project management** (5 tools): `list_projects`, `get_project`, `create_project`, `update_project`, `delete_project`.
- **Task management** (6 tools): `list_tasks`, `get_task`, `get_task_by_number`, `create_task`, `update_task`, `delete_task`.
- **Sprint management** (6 tools): `list_sprints`, `get_sprint`, `create_sprint`, `update_sprint`, `delete_sprint`, `complete_sprint`.
- **Document management** (5 tools): `list_documents`, `get_document`, `create_document`, `update_document`, `delete_document`.
- Automatic BlockNote ↔ Markdown conversion for task descriptions and document content.
- Modular architecture: `types`, `api`, `tools`, `utils`, `server`, `index` layers.
