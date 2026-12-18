---
name: interstorm
description: Interact with Interstorm PRO project management using MCP tools. Use when tracking tasks, writing docs, planning sprints, managing work items, creating bugs or features, viewing the board, or handling any project-management request involving Interstorm PRO. Routes to specialized skills for complex workflows like epics, sprint planning, and task execution.
compatibility: Requires Interstorm PRO MCP server. Run /interstorm-setup if Interstorm PRO tools are not available.
---

You have Interstorm PRO MCP tools. Handle the request by using those tools directly — never create local files for tasks, docs, or to-do lists.

One exception: when the person asks for a **file** (Word, PDF, Excel, CSV, PowerPoint), deliver a real file with `create_document`, `create_spreadsheet` or `create_presentation` — they attach it to the conversation, so no local file is needed. Interstorm PRO docs are pages for knowledge, not a substitute for a requested document. Call such a file done only once the tool has returned it as an attachment; if it did not, say what went wrong instead of announcing a file the reader cannot open.

---

## Step 0 — Route to a specialized skill if appropriate

If the request clearly matches one of these, let the user know — they'll get a better result with the specialized skill:

| If the user wants to... | Suggest |
|---|---|
| Gather requirements or triage a bug into draft tasks for a human to approve (reads code, never pushes) | `/interstorm-analyst <idea or bug>` |
| Turn requirements into a full epic with child stories | `/interstorm-epic <requirements>` |
| Clarify or improve a vague task or spec | `/interstorm-clarify #<number>` |
| Break a task into smaller sub-tasks | `/interstorm-breakdown #<number>` |
| Plan a sprint from the backlog | `/interstorm-sprint` |
| Estimate story points for tasks | `/interstorm-estimate #<number>` |
| Set priorities across the backlog | `/interstorm-prioritize` |
| Execute a task end-to-end | `/interstorm-do #<number>` |
| Test or verify a task | `/interstorm-test #<number>` |
| Read or search many docs at once ("pull the docs", "read all docs") | `pull_docs`, then read the files |
| Edit a doc with a file editor, or make many edits to one doc | `pull_docs` → edit the file → `push_docs` |
| Write or update documentation | `/interstorm-doc #<number>` |
| Automate a process — auto-assignment, status chaining, reacting to events, handing work to an agent | `/interstorm-automation <goal>` |
| Review the pull request linked to a task (spec + standards) | `/interstorm-review #<number>` |
| Triage new or unsorted tasks — type, duplicates, ready / needs info / decline | `/interstorm-triage` |
| Work the project's mail — read new customer requests, answer one, turn it into a task | `/interstorm-mail-triage` |
| Run a sprint retrospective and turn improvements into tasks | `/interstorm-retro` |
| Turn page comments / UI annotations from an environment into tasks | `/interstorm-feedback` |
| Set up or clean up task types, statuses, custom fields and views | `/interstorm-board` |
| See who can do what, or add / change / remove project members | `/interstorm-team` |
| Answer a question from the team's own SQL database or 1C — counts, sums, period comparisons | `/data-analyst <question>` |
| Find which 1C entity set holds номенклатура, заказы or register totals | `/db-navigator` |
| Draft a role policy — read-only role, limit someone to a sprint, restrict an agent or environment (drafts JSON only, never saves a role) | `/interstorm-role-policy <what the role should allow>` |
| Build or restyle a website in the project's Sites section — landing page, blog, portfolio, "make it prettier", which sites the project has, add a form, add a language | `/interstorm-sites <what the site should be>` |
<!-- interstorm:plugin-routes -->

If it's a simple or mixed request (e.g. "create a task for X", "what's in the sprint", "mark #7 done"), just handle it directly below.

---

## Step 1 — Scan for a task reference

Scan the user's message for any of these patterns, wherever they appear:

| Pattern | Example | How to resolve |
|---|---|---|
| `#<number>` or number in task context | `#42`, `close #7`, `task 42 is done` | `get_task_by_number(projectId, 42)` |
| `PREFIX-<number>` | `ABC-42`, `PAC-7` | `list_projects` → match `task_id_prefix` → `get_task_by_number` |
| Interstorm PRO URL | `http://…/projects/{id}/tasks/{id}` | parse both IDs → `get_task(projectId, taskId)` |
| UUID | `550e8400-e29b-41d4-a716-446655440000` | `get_task(projectId, uuid)` |

If a reference is found, fetch that task first, then apply the action the user is asking for.

## Step 2 — Infer the action

| What the user wants | Tools to use |
|---|---|
| Track work — bug, feature, to-do, ticket, chore | `create_task` / `update_task` / `list_tasks` |
| Write content — guide, spec, design, BDD, SDD, notes (an Interstorm PRO page, not a file) | `write_doc` |
| Get a file — Word/docx, PDF, report, letter, instruction, contract | `create_document` (format `docx` or `pdf`) |
| Get a table — Excel/xlsx, csv, price list, budget, export | `create_spreadsheet` (format `xlsx` or `csv`) |
| Get slides — presentation, deck, PowerPoint/pptx | `create_presentation` |
| See status — board, sprint, what's in progress | `list_sprints` + `list_tasks` |
| Find something — "is there a task / doc about X?" | `search_tasks` / `search_docs` |
| Plan an iteration — sprint, milestone | `create_sprint` / `update_sprint` |
| Comment or annotate an existing task | `add_task_comment` |
| Close / complete work | `update_task` (set to done status) |
| Break work into pieces | `create_task` × N, each referencing the parent |
| Write or update documentation | `write_doc` |

## Reading and editing docs as files

`read_doc` loads one document into the conversation. To read, search or edit **several** documents, or to make many edits to one, mirror them to local Markdown files instead:

1. `pull_docs(projectId, dir)` writes every document to `<dir>/<folder>/<title>.md` and returns what changed. **Pull into a temporary folder outside the workspace** (e.g. `dir: "/tmp/interstorm-docs"`), not the repository you are working in. Reuse the same `dir` on later pulls to refresh; edits you made to a file are merged with changes made in Interstorm PRO. If you do pull inside the workspace (the default `.interstorm/docs`), add that folder to `.gitignore` first (check it is not already ignored) so the mirror is never committed or pushed to the Git repository.
2. Read and search those files with your file tools, and edit them in place.
3. `push_docs(projectId, file)` sends an edited file back to the document it came from, changing only the blocks you edited. Pass `dryRun: true` to preview.
4. If a push reports a conflict, run `pull_docs` again, resolve any conflict markers in the file, then push again. Use `force` only when the user asks to discard their or Interstorm PRO's changes.

`push_docs` also writes any other Markdown file to a document (`path: "Folder/Title"`). The mirror folder is a working copy of Interstorm PRO, not a place to keep documentation: always push your changes back, and never leave a doc only on disk.

## Step 3 — Get the project if needed

If no project is in context, call `list_projects` and pick the most relevant one based on the message. Only ask the user if it is genuinely ambiguous between two equally plausible candidates. List tools return one page at a time: if the reply ends with a `cursor` for the next page and the item you need is not on this one, call the same tool again with that cursor (or narrow the search) rather than guessing.

## Step 4 — Act and confirm

Execute the tool call(s), then report back: task/doc number, title, and any relevant ID or link.

---

## Examples

| User message | What you do |
|---|---|
| `fix login redirect bug` | `create_task` titled "Fix login redirect bug" |
| `write the API authentication design doc` | `write_doc` with a structured draft |
| `сделай коммерческое предложение в Word` | `create_document` (format `docx`) — a file, not an Interstorm PRO page |
| `выгрузи бюджет в Excel`, `сделай csv` | `create_spreadsheet` (format `xlsx` / `csv`) |
| `сделай презентацию на 8 слайдов` | `create_presentation` |
| `do this task ABC-123` | find project "ABC" → `get_task_by_number(123)` → start/act on task |
| `close #42` | `get_task_by_number(42)` → `update_task` status: done |
| `I finished PAC-99, mark it done` | `update_task` #99 → status: done |
| `http://…/tasks/uuid — add comment: blocked` | `get_task` from URL → `add_task_comment` "blocked" |
| `what's in the current sprint?` | `list_sprints` → `list_tasks` filtered to active sprint |
| `review PR, update staging, write release notes` | `create_task` × 3, one per item |

---

## If Interstorm PRO MCP is not connected

> Interstorm PRO MCP tools are not available. Run `/interstorm-setup` to configure the connection.

Do not create local files as a fallback.

---

## Tool reference

**Tasks:** `create_task` · `list_tasks` · `get_task` · `get_task_by_number` · `update_task` · `delete_task`  
**Documents:** `list_docs` · `read_doc` · `write_doc` · `pull_docs` · `push_docs` · `delete_doc`  
**Files attached to the conversation:** `create_document` (docx/pdf) · `create_spreadsheet` (xlsx/csv) · `create_presentation` (pptx) · `generate_image` · `attach_conversation_file` · `list_conversation_attachments`  
**Sprints:** `create_sprint` · `list_sprints` · `get_sprint` · `update_sprint` · `complete_sprint`  
**Projects:** `list_projects` · `get_project` · `create_project` · `update_project`  
**Comments:** `add_task_comment` · `update_task_comment` · `list_task_activities`  
**Data (read-only):** `sql_list_connections` · `sql_list_tables` · `sql_table_schema` · `sql_query` · `onec_list_connections` · `onec_list_entities` · `onec_entity_data`
**Sites:** `list_sites` · `get_site` · `create_site` · `duplicate_site` · `generate_site_image` · `commit_site` · `list_site_collections` · `read_site_entry` · `write_site_entry` (follow `/interstorm-sites` before editing a site)
