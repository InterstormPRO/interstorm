# All Implemented MCP Tools

This document lists all MCP tools implemented for the Interstorm PRO API server.

## Tool Categories

### 1. Projects (5 tools)
- `list_projects` - List accessible projects (paged)
- `get_project` - Get details of a specific project
- `create_project` - Create a new project
- `update_project` - Update an existing project
- `delete_project` - Delete a project

### 2. Tasks (6 tools)
- `list_tasks` - List all tasks in a project
- `get_task` - Get details of a specific task
- `get_task_by_number` - Get a task by its number
- `create_task` - Create a new task
- `update_task` - Update an existing task
- `delete_task` - Delete a task

### 3. Sprints (6 tools)
- `list_sprints` - List the sprints in a project (paged)
- `get_sprint` - Get details of a specific sprint
- `create_sprint` - Create a new sprint
- `update_sprint` - Update an existing sprint
- `delete_sprint` - Delete a sprint
- `complete_sprint` - Mark a sprint as completed

### 4. Documents (7 tools)
Interstorm PRO pages inside a project's Docs tab - not files. `write_doc`/`edit_doc` change a page in the workspace, while the office tools below hand the person a Word/Excel/PowerPoint file.
- `list_docs` - List pages of a project (paged)
- `read_doc` - Read one page as Markdown
- `grep_docs` - Search across a project's pages
- `edit_doc` - Edit one page's Markdown
- `write_doc` - Create a page
- `delete_doc` - Delete a page
- `move_doc` - Move or rename a page

### Search (2 tools)
- `search_docs` - Keyword search over document titles and body text; returns path, match location and an excerpt
- `search_tasks` - Keyword search over task title, `#number` and description text; returns excerpts

### 5. Project Members (5 tools)
- `list_project_members` - List the members of a project (paged)
- `add_project_member` - Add a member to a project
- `get_my_project_permissions` - Get the IAM actions the current user may perform in a project
- `update_project_member_role` - Replace the set of roles a project member holds
- `remove_project_member` - Remove a member from a project

### 6. Project Roles (4 tools)
- `list_project_roles` - List all roles in a project
- `create_project_role` - Create a new project role
- `update_project_role` - Update an existing project role
- `delete_project_role` - Delete a project role

### 7. Task Types (5 tools)
- `list_task_types` - List all task types in a project
- `create_task_type` - Create a new task type
- `update_task_type` - Update an existing task type
- `delete_task_type` - Delete a task type
- `set_default_task_type` - Set a task type as the default for the project

### 8. Task Statuses (4 tools)
- `list_task_statuses` - List all task statuses in a project
- `create_task_status` - Create a new task status
- `update_task_status` - Update an existing task status
- `delete_task_status` - Delete a task status

### 9. Views (9 tools)
- `list_views` - List all views in a project
- `create_view` - Create a new view
- `reorder_views` - Reorder views in a project
- `get_view` - Get details of a specific view
- `update_view` - Update an existing view
- `delete_view` - Delete a view
- `list_task_positions` - List task positions in a view
- `bulk_move_tasks` - Set several tasks' positions within a view
- `move_task` - Set a task's position within a view

### 10. Custom Fields (5 tools)
- `list_custom_fields` - List all custom field definitions in a project
- `create_custom_field` - Create a new custom field definition
- `get_custom_field` - Get details of a custom field definition
- `update_custom_field` - Update a custom field definition
- `delete_custom_field` - Delete a custom field definition

### 11. Attachments (4 tools)
- `list_task_attachments` - List all attachments for a task
- `get_attachment_download_url` - Get a download URL for an attachment
- `read_task_attachment` - Download and read an attachment's contents (text or image) inline
- `delete_task_attachment` - Delete an attachment from a task

### 12. Document Folders (4 tools)
- `list_doc_folders` - List all folders in a project
- `create_doc_folder` - Create a new document folder
- `update_doc_folder` - Update a document folder
- `delete_doc_folder` - Delete a document folder

### 13. Document Snapshots (2 tools)
- `list_doc_snapshots` - List all snapshots of a document
- `get_doc_snapshot` - Get a specific document snapshot

### 14. Git (27 tools)
Available when a Git provider is installed. Credentials are minted per command from the core Git API and never stored.
- `list_repositories` - List the repositories linked to a project, with their descriptions (used to pick the right one)
- `clone_repository` - Clone a linked repository into the workspace
- `push_branch` - Push a branch of a linked repository
- `workspace_inspect` - Survey the working directory and the checkouts in it
- `workspace_prepare` - Prepare (reuse or clone, fetch, branch) a checkout
- `git_commit` - Commit changes in a checkout
- `git_push` - Push a branch of a linked repository
- `change_request_get_context` - Pull/merge request with files, review threads and CI in one call
- `change_request_get_diff` - Unified diff, whole or per file
- `review_list_threads` - Review threads with comments and resolved state
- `issue_list` / `issue_get` / `comment_list` - List issues, read an issue, and read comments on an issue or pull request
- `checks_get` / `checks_get_logs` - CI results and the tail of a failing log
- `repo_get_file` / `repo_search_code` - Read a file or search code without a clone
- `change_request_open` / `change_request_update` - Open or edit a pull/merge request
- `comment_post` / `review_reply_thread` / `review_resolve_thread` - Comment and work threads
- `review_submit` - Review with a verdict and inline comments
- `labels_add` / `reviewers_request` / `assignees_set` - Metadata
- `checks_rerun` - Re-run failed CI (capped)
- `change_request_merge` - Merge (needs `git:merge` and the expected head SHA)


### 15. Task Activities (4 tools)
- `list_task_activities` - List activities for a task (newest first, one page per call)
- `add_task_comment` - Add a comment to a task
- `update_task_comment` - Update a task comment
- `delete_task_comment` - Delete a task comment

### 16. Task GitHub (5 tools)
- `list_task_prs` - List pull requests linked to a task
- `link_pr_to_task` - Link a pull request to a task
- `unlink_pr_from_task` - Unlink a pull request from a task
- `create_branch_for_task` - Create a branch for a task
- `list_task_branches` - List branches for a task

### 17. Mail service desk (4 tools)
A project's team mailboxes and the customer requests that arrive in them. Everything here is the same REST the Mail tab uses, so the same `mail:read` / `mail:write` project actions decide what an agent may do; a project without a mailbox simply has nothing to read. See `docs/architecture/mail-service-desk.md`.
- `mail_list_mailboxes` - List the project's mailboxes, with whether each may send
- `mail_list_threads` - List requests one page at a time, filtered by triage state, mailbox, task or a subject/subject-line search
- `mail_get_thread` - Read one request: its letters oldest first, bodies included where the store keeps them
- `mail_send_reply` - Answer a request through the mailbox it arrived at; `idempotencyKey` is required, so a retry queues one letter and not two

A request is a customer's letter, not a task: `task_id` says whether one was made from it. Letters kept as `headers_only` are reported as "not stored" rather than empty - their contents must not be guessed. Automatic replies (out of office, bounces) are labelled.

### 18. Sites (17 tools)
The project's Astro sites - the Sites section in the web UI. The two read tools are what makes a site findable without a human pasting a UUID: every other site tool addresses one by id. Creation is the agent entry over the same `POST /api/v1/projects/:projectId/sites` the wizard posts to, so both funnels share one service path; the project's `sites:write` action decides who may write, `sites:read` who may read.
- `list_sites` - One page of the project's sites - name, id, slug, status, starter, where it serves, hosting, languages, repository and environment - optionally narrowed by `search` (name/slug) or `statuses`. This is where a site id comes from
- `get_site` - One site's full state: status, provisioning error, linked repository and environment, hosting mode, custom domain, public address, languages, auto-deploy, plus the brand colors, typography slots, theme switch and favicon the owner chose, and the slugs of the lead forms its pages can render. The way to check a create/duplicate finished before telling anyone a site is live. The kit itself is derived state, so this view cannot say whether it is installed — `apply_site_kit` answers that
- `create_site` - Scaffold a site from an official Astro starter (`minimal`, `blog`, `portfolio`, `marks`), optionally linked to a repository from `list_repositories`; provisioning runs asynchronously and the reply carries the site's status (`creating`/`provisioning` - in progress, `ready` - live, `error` - the failure and where to retry it)
- `duplicate_site` - Copy a ready site's project files into a new site with its own environment; the copy keeps the starter and gets none of the original's domain, public address, auto-deploy switch or lead intake, and its repository has to be one the user created beforehand (`SITE_NOT_READY` when the source is still provisioning, `SITE_SLUG_TAKEN` on a slug the project already uses)
- `commit_site` - Commit the site workspace, the landing step of an editing turn. The workspace's own git **is** the site's version store, so no linked repository is needed: on a platform-hosted site with auto-publish on, the commit itself schedules the rebuild of `{slug}.{base domain}` a few seconds later. A linked repository only mirrors the commit, and a refused push (expired token, protected branch) never undoes it. Returns `{committed, sha, pushed}`; `committed: false` means the tree already matched its last commit. Do not call `git_push` for a site and never ask the user to link a repository to publish
- `apply_site_kit` - Install or refresh the site kit — the shared chrome every page builds on: `src/paca-kit` with `SiteLayout`, `SiteHead`, `SiteHeader`, `SiteFooter`, `SitePage`, `PageHero`, `PageSection`, `Button`, `LeadForm`, `site-kit.css`, the `site` **and `pages`** collections, `forms.json`, `kit.manifest.json` and `README.md`. Idempotent and safe to call at any time: product-owned files are rewritten, while the owner's content, `src/content/site/site.json`, the pages entries and the site's own pages are never touched, and the write is committed into the workspace. The answer says whether the kit reached the tree (`installed`), how many files this pass changed (`files`, 0 on a re-apply that found the kit in place), how many lead forms `forms.json` holds, whether `src/pages/[...route].astro` was written or kept and which routes the site's own files shadow. **Read `src/paca-kit/README.md` before restyling a kit component** — it states the `data-paca-field`/`data-paca-kind` marker contract the studio's inline editor depends on. Needs a site in status `ready`; one still provisioning gets its kit from the provisioner
- `generate_site_image` - Draw a picture with the instance's image provider into the site's `public/images` library and return its url for content to reference; `IMAGE_PROVIDER_NOT_CONFIGURED` means the admin has to configure a provider first
- `list_site_collections` - The site's Astro content collections with the fields each one expects (its real Zod schema, dumped to JSON-Schema) and the entry files it holds - the CMS editor's own view, and the starting point for any content edit. The kit contributes `site` (the site's identity: menu, contacts, call to action, legal line) and `pages` (one JSON entry per route, what the studio edits inline); a `pages` collection means an entry rewrite can undo what the owner typed, so read it first
- `read_site_entry` - One entry's data: the JSON payload of a `.json` file or the frontmatter fields of a markdown one (`src/content/<collection>/...` paths from `list_site_collections` are accepted as they are)
- `write_site_entry` - Create or update one entry's data. The site's own schema validates it inside the environment before anything is written, and the change is committed into the workspace, which schedules the republish (`CONTENT_ENTRY_INVALID` quotes the field the schema refused). A markdown file's body is left untouched - write prose as a workspace file. A `pages` entry is saved whole: send every field you read, or a section disappears from the page
- `list_site_forms` - The site's named lead forms - each one with its own slug, fields, webhook node, credential and destination. The slug is what a page renders it under (`<LeadForm form="slug" />`), so this is how an agent knows a form exists before putting one on a page; the site's `main` form is the primary one the legacy `/leads` routes serve. Every site has at least one. The webhook credential is deliberately absent from the answer
- `create_site_form` - Add a named form: an immutable URL-safe `slug`, a name, up to 12 fields (`text`, `email`, `tel`, `textarea`, `select` with options, `checkbox`), an optional submit label and success message. The write rewrites `src/paca-kit/forms.json` and commits it, so `<LeadForm form="slug" />` finds the form on the site's next build. A site carries at most 10 forms, and a new one has no intake until `set_site_form_destination` says where submissions go
- `update_site_form` - Change a form's name, fields, submit label or success text. The slug is required and must be the one the form already has (it is immutable; a different one is refused, because a page already renders it). `fields` REPLACES the whole field list, so read the form first and send every field to keep
- `list_site_form_destinations` - The automations a form's submissions can feed, each with its status and the webhook nodes it already exposes - the candidates `set_site_form_destination` draws from. Only the site's own project's automations are offered
- `set_site_form_destination` - Point a form at where its submissions go. `lead_task` turns a submission into a routed task (project, tags, default assignee) and provisions the form's own intake; `automation` posts it to an automation's webhook node, and `nodeId: null` lets the service create the node. The write revokes the previous credential and rewrites `forms.json`. Never post to `webhook_path` yourself and never echo a token - a page renders the form with `<LeadForm form="slug" />`
- `list_site_pages` - The site's route inventory, split by what a route is made of: `template` is a `pages` collection entry (`src/content/pages/<route>.json`, `home` answering the root) that the kit's `SitePage` renders — the line names its `entry`, and those fields are what the owner clicks in the studio, so change them with `write_site_entry`; `custom` is an `src/pages/*.astro` file the kit does not own, whose text lives in code and which wins over the generated catch-all. Each line also carries the title and description read from the file and whether the site's menu already links there. The walk runs live inside the site's environment, so hand-written and agent-written pages appear alike. Read it before adding a page and before linking to one - internal links should only point at routes that exist
- `create_site_page` - Add a page as **data, not markup**: a `pages` collection entry rendered through `SitePage`, so the owner can still edit every word inline. A lowercase `route` (`about`, `blog/post`), a `title`, an optional meta `description`, a `template` (`page` - the default hero plus a text block, `landing` - a hero whose call-to-action button opens the site's `main` form when it exists, plus three feature cards, `contacts` - the body with the site's main form inline) and `addToMenu` to append the page to the `site` collection's menu. An existing entry is refused (`SITE_PAGE_EXISTS`), and so is a route the site's own `.astro` file already answers, since the entry would be unreachable; the answer says whether `src/pages/[...route].astro` is in place to serve the new page. The write is committed into the workspace, so auto-publish republishes. Markup the section blocks cannot express goes into `src/pages/<route>.astro` in the workspace instead, and the studio then lists that page as custom

### 19. Meetings (3 tools)
A project's video meetings - the Meetings page and the calendar's meeting chips in the web UI. The tools post the same `/api/v1/projects/:projectId/meetings` routes the page uses, so the project's `meetings:write` action decides what an agent may do and a workspace with meetings switched off refuses every call.
- `create_meeting` - Book a meeting: `create_meeting({ projectId, title, scheduledAt?, durationMinutes?, sourceTaskId?, description? })`. `scheduledAt` is an RFC 3339 instant with an explicit offset (`2026-11-25T11:00:00+01:00`) - omit it for a meeting that starts now. `durationMinutes` runs from 5 to the server's ceiling (`MEETING_MAX_DURATION_MINUTES`, 480 by default) and defaults to 60. `sourceTaskId` must be a task of this same project: it is where the protocol lands later, and another project's id is refused rather than silently dropped. The meeting is scheduled and not live - nobody is called, the room waits for the first person who joins it, and the recording has to be started from the meeting page
- `list_meetings` - One page of a project's meetings, soonest first, with `filter` (`upcoming` / `live` / `past` / `cancelled`, the page's tabs) and `sourceTaskId`; when more remain the reply names the `cursor` for the next call. This is where a meeting id comes from
- `get_meeting` - One meeting: its start, length, source task and room, plus how far the recording, the transcript and the protocol have got

Booking and reading is the whole surface here: joining a room, recording, the transcript and the protocol stay with the people in the meeting.

## Statistics

- **Total Tools**: 160 MCP tools
- **Categories**: 20 different categories
- **API Endpoints Covered**: 80+ endpoints

## API Endpoints by Category

### Projects
- GET /api/v1/projects
- POST /api/v1/projects
- GET /api/v1/projects/:projectId
- PATCH /api/v1/projects/:projectId
- DELETE /api/v1/projects/:projectId

### Tasks
- GET /api/v1/projects/:projectId/tasks
- POST /api/v1/projects/:projectId/tasks
- GET /api/v1/projects/:projectId/tasks/:taskId
- GET /api/v1/projects/:projectId/tasks/by-number/:taskNumber
- PATCH /api/v1/projects/:projectId/tasks/:taskId
- DELETE /api/v1/projects/:projectId/tasks/:taskId

### Sprints
- GET /api/v1/projects/:projectId/sprints
- POST /api/v1/projects/:projectId/sprints
- GET /api/v1/projects/:projectId/sprints/:sprintId
- PATCH /api/v1/projects/:projectId/sprints/:sprintId
- DELETE /api/v1/projects/:projectId/sprints/:sprintId
- POST /api/v1/projects/:projectId/sprints/:sprintId/complete

### Documents
- GET /api/v1/projects/:projectId/docs
- POST /api/v1/projects/:projectId/docs
- GET /api/v1/projects/:projectId/docs/:docId
- PATCH /api/v1/projects/:projectId/docs/:docId
- DELETE /api/v1/projects/:projectId/docs/:docId

### Project Members
- GET /api/v1/projects/:projectId/members
- POST /api/v1/projects/:projectId/members
- GET /api/v1/projects/:projectId/members/me/permissions
- PUT /api/v1/projects/:projectId/members/:memberId/roles
- DELETE /api/v1/projects/:projectId/members/:userId

### Project Roles
- GET /api/v1/projects/:projectId/roles
- POST /api/v1/projects/:projectId/roles
- PUT /api/v1/projects/:projectId/roles/:roleId
- DELETE /api/v1/projects/:projectId/roles/:roleId

### Task Types
- GET /api/v1/projects/:projectId/task-types
- POST /api/v1/projects/:projectId/task-types
- PATCH /api/v1/projects/:projectId/task-types/:typeId
- DELETE /api/v1/projects/:projectId/task-types/:typeId
- PUT /api/v1/projects/:projectId/task-types/:typeId/set-default

### Task Statuses
- GET /api/v1/projects/:projectId/task-statuses
- POST /api/v1/projects/:projectId/task-statuses
- PATCH /api/v1/projects/:projectId/task-statuses/:statusId
- DELETE /api/v1/projects/:projectId/task-statuses/:statusId

### Views
- GET /api/v1/projects/:projectId/views
- POST /api/v1/projects/:projectId/views
- PUT /api/v1/projects/:projectId/views/positions
- GET /api/v1/projects/:projectId/views/:viewId
- PATCH /api/v1/projects/:projectId/views/:viewId
- DELETE /api/v1/projects/:projectId/views/:viewId
- GET /api/v1/projects/:projectId/views/:viewId/task-positions
- PUT /api/v1/projects/:projectId/views/:viewId/task-positions
- PUT /api/v1/projects/:projectId/views/:viewId/task-positions/:taskId

### Custom Fields
- GET /api/v1/projects/:projectId/custom-fields
- POST /api/v1/projects/:projectId/custom-fields
- GET /api/v1/projects/:projectId/custom-fields/:fieldId
- PATCH /api/v1/projects/:projectId/custom-fields/:fieldId
- DELETE /api/v1/projects/:projectId/custom-fields/:fieldId

### Attachments
- GET /api/v1/projects/:projectId/tasks/:taskId/attachments
- GET /api/v1/projects/:projectId/tasks/:taskId/attachments/:attachmentId/download-url
- GET /api/v1/projects/:projectId/tasks/:taskId/attachments/:attachmentId/content
- DELETE /api/v1/projects/:projectId/tasks/:taskId/attachments/:attachmentId

### Document Folders
- GET /api/v1/projects/:projectId/docs/folders
- POST /api/v1/projects/:projectId/docs/folders
- PATCH /api/v1/projects/:projectId/docs/folders/:folderId
- DELETE /api/v1/projects/:projectId/docs/folders/:folderId

### Document Snapshots
- GET /api/v1/projects/:projectId/docs/:docId/snapshots
- GET /api/v1/projects/:projectId/docs/:docId/snapshots/:snapshotId

### Memory
- GET /api/v1/agents/me/memories?project_id=
- POST /api/v1/agents/me/memories
- POST /api/v1/agents/me/memories/files (multipart: file, content?, project_id?)
- GET /api/v1/agents/me/memories/files/:fileId/content
- DELETE /api/v1/agents/me/memories/:memoryId

### SQL data connectors
- GET /api/v1/agents/me/sql/connections
- GET /api/v1/agents/me/sql/:connectionId/tables
- GET /api/v1/agents/me/sql/:connectionId/columns?schema=&table=
- POST /api/v1/agents/me/sql/:connectionId/query

### Web search
- POST /api/v1/agents/me/web/search
- POST /api/v1/agents/me/web/fetch
- POST /api/v1/agents/me/rag/sources

### Mail service desk
- GET /api/v1/projects/:projectId/mailboxes
- GET /api/v1/projects/:projectId/mail/threads?status=&mailbox=&task=&q=&limit=&offset=
- GET /api/v1/projects/:projectId/mail/threads/:threadId
- POST /api/v1/projects/:projectId/mail/threads/:threadId/messages

### Sites
- GET /api/v1/projects/:projectId/sites/?page=&page_size=&search=&statuses=
- POST /api/v1/projects/:projectId/sites
- GET /api/v1/projects/:projectId/sites/:siteId
- POST /api/v1/projects/:projectId/sites/:siteId/duplicate
- POST /api/v1/projects/:projectId/sites/:siteId/commit
- POST /api/v1/projects/:projectId/sites/:siteId/kit/apply
- POST /api/v1/projects/:projectId/sites/:siteId/images/generate
- GET /api/v1/projects/:projectId/sites/:siteId/content/collections
- GET /api/v1/projects/:projectId/sites/:siteId/content/:collection/entry?path=
- PUT /api/v1/projects/:projectId/sites/:siteId/content/:collection/entry?path=

### Meetings
- GET /api/v1/projects/:projectId/meetings/?filter=&source_task_id=&limit=&cursor=
- POST /api/v1/projects/:projectId/meetings
- GET /api/v1/projects/:projectId/meetings/:meetingId

### Git

```typescript
// 1. List the repositories linked to the project
list_repositories({ projectId: "project-id" })

// 2. Prepare a checkout on a new branch
workspace_prepare({
  projectId: "project-id",
  repoId: "repository-id",
  createBranch: "fix/bug-123"
})

// 3. Commit and push
git_commit({ message: "Fix bug 123", all: true })
git_push({ projectId: "project-id", repoId: "repository-id" })
```

### Ask the user (1 tool)
Batch every question you need into ONE call. The tool returns immediately without answers - after calling it, stop and wait for them. Several calls in one turn are a mistake: answers arrive only after the first question and the rest are lost, so you have to ask again.
- `ask_user_question` - Show up to 6 multiple-choice questions (2-10 options each) as one card the user answers together, then sends as one submission: `ask_user_question({ questions: [{ question: "Which format?", options: ["Markdown", "PDF"] }, { question: "Who should review it?", options: ["Alice", "Bob"], multiSelect: true }] })`. In a chat conversation omit `projectId`/`taskId`/`docId`: the card is shown under the tool call (several calls made in one turn are folded into that same card) and the answers arrive as the user's next message, carrying a `interstorm-ask-answer` block with one entry per question - `null` where the user skipped it. With `projectId` plus `taskId` (or `docId`) all questions go into ONE task or document comment and the answers come back as a single reply comment that @-mentions the agent, which is what wakes it; `mention` names who to ask and defaults to whoever started the conversation. The legacy single form (`question` + `options`) still works. The user can always type their own answer, so do not add an "Other" option.

### Image generation (1 tool)
The workspace-wide image provider an administrator configures in Admin -> Settings -> Image generation: an OpenAI-compatible `/images/generations` endpoint. The API renders the picture server-side and stores it as a conversation attachment, so the key never reaches the model and no image bytes travel through the tool result. See the admin section's "Test connection" button — it really renders one image.
- `generate_image` - Draw a picture and attach it to the current conversation, where the person you are chatting with sees it as an image card: `generate_image({ prompt: "a red fox in fresh snow, watercolour", size?: "1792x1024", fileName?: "fox.png" })`. The prompt must be self-contained — the generator cannot see the conversation. A `IMAGE_PROVIDER_NOT_CONFIGURED` failure means no administrator has filled the settings page in yet.

### Office files (3 tools)
Word, PDF, Excel, CSV and PowerPoint files, rendered inside the MCP server and attached to the current conversation: no sandbox, no filesystem, no code execution. The writers are `docx`, `pdfkit` (with the bundled DejaVu Sans, so Cyrillic and Latin both render), `exceljs` and `pptxgenjs` (see `src/office/`). The file appears in the thread as a downloadable card, exactly like an artifact a sandbox turn attached; calling a tool again under a new `fileName` revises it and keeps the earlier file. A request for a документ, отчёт, таблицу or презентацию is a request for one of these - `write_doc` writes an Interstorm PRO page, not a file.

- `create_document` - Word (.docx) or PDF from blocks: `create_document({ fileName: "Q3 report", title: "Q3", format: "docx", blocks: [{ type: "heading", text: "What shipped", level: 2 }, { type: "paragraph", text: "…" }, { type: "bullets", items: ["…"] }, { type: "table", header: ["Line", "Plan"], rows: [["Infra", "1200"]] }] })`. Blocks: `heading` (level 1-3), `paragraph`, `bullets`, `numbered`, `quote`, `table`, `page_break`; every string is plain text. At most 200 blocks and 60 000 characters.
- `create_spreadsheet` - Excel (.xlsx, up to 20 sheets) or CSV (exactly one sheet, UTF-8 with a BOM so Excel opens it, cells that start with `=`, `+`, `-` or `@` prefixed with `'`): `create_spreadsheet({ fileName: "Budget 2026", sheets: [{ name: "Budget", header: ["Line", "Plan", "Actual"], rows: [["Infrastructure", 1200, 1180]] }] })`. JSON numbers stay numeric in the workbook; every row must be as wide as the header.
- `create_presentation` - PowerPoint (.pptx, 16:9, at most 60 slides and 12 bullets per slide): `create_presentation({ title: "Quarterly review", subtitle: "Q3 2026", accentColor: "2563EB", slides: [{ layout: "section", title: "Where we are" }, { title: "Revenue", bullets: ["ARR grew 18%"], notes: "Speaker notes" }] })`

A rendered file over the 10 MB conversation attachment limit is refused with a message saying so: shorten the content or split it into several files.

### Memory (5 tools)
The agent's own long-term memory, scoped to the conversation's project (`INTERSTORM_PROJECT_ID`; absent in a global chat). See `docs/ai-agent/chat-agent.md`.
- `memory_save` - Save one fact worth carrying into future conversations (1–4000 characters)
- `memory_list` - List what this agent remembers in the current scope, including any files each memory holds
- `memory_delete` - Forget one memory by id
- `memory_save_file` - Store a file (template, logo, reference document) in memory so it is available in later conversations without being re-uploaded; reads the file at `filePath` from the machine this MCP server runs on
- `get_memory_file` - Read one of the files your memories hold: text inline (≤2 MB), images as a viewable picture (≤5 MB), anything else as a download address

### Knowledge bases (2 tools)
Search the knowledge bases bound to this agent (`kb-db`, see `docs/architecture/knowledge-base.md`). Both run as the agent's own API key, so an agent never sees a base it isn't bound to.
- `rag_search` - Search the bound knowledge bases and return matching passages with their text, score and source: `rag_search({ query: "how do we release a hotfix?", kb_id?: "…", top_k?: 5 })`
- `rag_list_documents` - List the documents behind the bound bases, with chunk counts and ingestion status (`queued` / `processing` / `ready` / `failed`)

### SQL data connectors (4 tools)
Read-only access to a team's own PostgreSQL, MySQL or SQL Server, through connections bound to this agent. Every call runs as the agent's own API key, so an unbound or disabled connection is a 404 — an agent cannot see what it isn't bound to. Statements pass a read-only lexer before any server is opened: one statement per call, `SELECT` / `WITH` / `SHOW` / `EXPLAIN` only, and the row count comes back capped with a `truncated` flag.
- `sql_list_connections` - List the databases bound to this agent, with the engine (the dialect to write in) and the `connection_id` the other tools need
- `sql_list_tables` - List tables and views of one connection as `schema.name`: `sql_list_tables({ connection_id: "…" })`
- `sql_table_schema` - List one table's columns with data types and nullability: `sql_table_schema({ connection_id: "…", schema: "public", table: "orders" })`
- `sql_query` - Run one read-only statement and get its rows as a Markdown table: `sql_query({ connection_id: "…", query: "select count(*) from orders" })`

A workspace administrator creates the connection and binds it to an agent in the agent's settings ("Знания и данные" → databases). The database account itself should be read-only: that is the real guarantee, the lexer is the second line.

### 1C data connectors (3 tools)
Read-only access to a team's own 1C through its OData publication, through publications bound to this agent. Every call runs as the agent's own API key, so an unbound or disabled publication is a 404 — an agent cannot see what it isn't bound to. The connector has no write path at all: the API behind it only issues OData `GET` requests, the entity sets come from the publication's `$metadata` (cached for a day), and a page is cached for 60 seconds.
- `onec_list_connections` - List the 1C publications bound to this agent, with the `connection_id` the other tools need
- `onec_list_entities` - List the entity sets of one publication with their 1C family (`Catalog_` → справочник, `Document_` → документ, `InformationRegister_` → регистр сведений, `AccumulationRegister_` → регистр накопления, `Constant_` → константа): `onec_list_entities({ connection_id: "…" })`
- `onec_entity_data` - Read one page of one entity set as a Markdown table, with an optional OData `$filter` and a `top`/`skip` window (`top` defaults to 100, at most 1000): `onec_entity_data({ connection_id: "…", entity: "Catalog_Номенклатура", filter: "Description eq 'Кофе'", top: 50 })`

A reference field (`Владелец`, `Номенклатура`) arrives as JSON with `Ref_Key` and `Description`: the Description is what to show, the Ref_Key is what `$filter` compares. Nothing is written to 1C — the publication's account should be read-only too.

### Web (3 tools)
Searching and reading the open web. The **platform** makes every request (`services/api`, not the sandbox), so the result is the same whether the agent runs in a chat turn, a goose sandbox or a provider CLI — and the guards (rate limit, cache, private-address refusal, size cap) are the ones that make the answer citable instead of lucky. Access is on for every agent by default; the agent's own "Доступ в интернет" switch and the deployment-wide switch in Admin → Settings → LLM turn it off, and an off switch answers `disabled` rather than hiding the tool. The engine (DuckDuckGo, SearXNG or Yandex) is picked by a superadmin on the same page.
- `web_search` - Titled, linked snippets, citable as `[N]`: `web_search({ query: "SearXNG release notes 2026", top?: 5, fetch_top?: 0 })` — `top` at most 10, `fetch_top` (0-2) also reads those pages' text in the same call. A page that could not be read does not fail the search: it is marked, the rest still arrive.
- `web_fetch` - The text of one specific page: `web_fetch({ url: "https://example.com/spec" })`. Private and internal addresses are refused, and a long page comes back cut at a fixed cap with `truncated` set, so a half-read page is never quoted as a whole one.
- `save_page_to_knowledge` - Store one page as a source of a knowledge base bound to this agent, so `rag_search` finds it later: `save_page_to_knowledge({ kb_id: "…", url: "https://example.com/spec" })`. A base the agent is not bound to is a 403, a daily save budget applies, ingestion is queued rather than instant — and the tool is for being asked, never for archiving a search that happened to work.

Every web call answers with a `status` that the tool text spells out as the next action, because the three ways to get nothing are three different problems: `empty` (the engine answered and found nothing — rephrase), `blocked` (rate limit, captcha or an empty results page — do not retry in a loop), `not_configured` (no engine is set up on this deployment — say so, searching cannot fix it), plus `disabled`, `limited`, `failed`. Successful results are cached for 15 minutes per engine, query and locale.

## Notes

- All tools support API key authentication
- Markdown descriptions are automatically converted to BlockNote format
- BlockNote content is automatically converted to Markdown when reading
- All operations require appropriate project permissions
- File uploads require a two-step process: initiate upload → complete upload
