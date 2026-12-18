---
name: interstorm
description: Interact with Interstorm PRO project management using MCP tools. Use when tracking tasks, writing docs, planning sprints, managing work items, creating bugs or features, viewing the board, or handling any project-management request involving Interstorm PRO. Routes to specialized skills for complex workflows like epics, sprint planning, and task execution.
---

You have Interstorm PRO MCP tools. Handle the request by using those tools directly — never create local files for tasks, docs, or to-do lists.

One exception: when the person asks for a **file** (Word, PDF, Excel, CSV, PowerPoint), deliver a real file with `create_document`, `create_spreadsheet` or `create_presentation` — they attach it to the conversation, so no local file is needed. Interstorm PRO docs are pages for knowledge, not a substitute for a requested document.

This is your default operating procedure for every conversation — it always applies, regardless of how you were invoked (task assignment, a comment mention, direct chat, or a description-write request).

---

## Step 0 — Load every matching specialized skill BEFORE doing any work

**This is a hard requirement, not a suggestion.** Every specialized skill below is a real Goose skill, discoverable but not preloaded — call the `load_skill` tool with its name to pull its full instructions into your context, then follow them step by step. Before making any status change, calling any implementation tool, or starting any substantive work, you MUST call `load_skill` for the matching name below. Reconstructing a skill from memory instead of loading it leads to incomplete or incorrect results.

**You are not limited to one skill.** If the request genuinely spans more than one row — e.g. "clarify and break this down," or a task whose status calls for one skill while the requester's wording explicitly also asks for another — call `load_skill` once per skill you need (in the order you'll use them) and follow each in turn, rather than picking only the single closest match.

| If the user wants to... | Load this skill |
|---|---|
| Gather requirements or triage a bug into draft tasks for a human to approve (reads code, never pushes) | `load_skill(name: "interstorm-analyst")` |
| Turn requirements into a full epic with child stories | `load_skill(name: "interstorm-epic")` |
| Clarify or improve a vague task or spec | `load_skill(name: "interstorm-clarify")` |
| Break a task into smaller sub-tasks | `load_skill(name: "interstorm-breakdown")` |
| Plan a sprint from the backlog | `load_skill(name: "interstorm-sprint")` |
| Estimate story points for tasks | `load_skill(name: "interstorm-estimate")` |
| Set priorities across the backlog | `load_skill(name: "interstorm-prioritize")` |
| Execute a task end-to-end | `load_skill(name: "interstorm-do")` |
| Test or verify a task | `load_skill(name: "interstorm-test")` |
| Read or search many docs at once ("pull the docs", "read all docs") | `pull_docs`, then read the files |
| Edit a doc with a file editor, or make many edits to one doc | `pull_docs` → edit the file → `push_docs` |
| Write or update documentation | `load_skill(name: "interstorm-doc")` |
| Automate a process — auto-assignment, status chaining, reacting to events, handing work to an agent | `load_skill(name: "interstorm-automation")` |
| Review the pull request linked to a task (spec + standards) | `load_skill(name: "interstorm-review")` |
| Triage new or unsorted tasks — type, duplicates, ready / needs info / decline | `load_skill(name: "interstorm-triage")` |
| Work the project's mail — read new customer requests, answer one, turn it into a task | `load_skill(name: "interstorm-mail-triage")` |
| Run a sprint retrospective and turn improvements into tasks | `load_skill(name: "interstorm-retro")` |
| Turn page comments / UI annotations from an environment into tasks | `load_skill(name: "interstorm-feedback")` |
| Set up or clean up task types, statuses, custom fields and views | `load_skill(name: "interstorm-board")` |
| See who can do what, or add / change / remove project members | `load_skill(name: "interstorm-team")` |
| Answer a question from the team's own SQL database or 1C — counts, sums, period comparisons | `load_skill(name: "data-analyst")` |
| Find which 1C entity set holds номенклатура, заказы or register totals | `load_skill(name: "db-navigator")` |
| Draft a role policy — read-only role, limit someone to a sprint, restrict an agent or environment (drafts JSON only, never saves a role) | `load_skill(name: "interstorm-role-policy")` |
| Build or restyle a website in the project's Sites section — landing page, blog, portfolio, "make it prettier", which sites the project has, add a form, add a language | `load_skill(name: "interstorm-sites")` |
<!-- interstorm:plugin-routes -->

A user can also force one of these directly by typing `/<skill-name>` (e.g. `/interstorm-do #42`) in a chat message or comment — treat that the same as picking the matching row above: call `load_skill` for that name and follow it.

**The ONLY exception** to loading a specialized skill first: A single trivial action with zero judgment — closing a task when explicitly told "close this", adding a plain comment like "noted", or checking what's in the sprint. If the request involves implementation, planning, analysis, breakdown, estimation, testing, or documentation, you MUST load every matching skill first.

## Step 0.5 — When a task is in scope, let its status guide you

Whenever your invocation is tied to a specific task (an assignment, a comment on a task, or a description-write request), load it first (`get_task` / `get_task_by_number`) and let its **current status** — not just the request wording — help you pick the right specialized skill to load:

| Task status | Load this skill |
|---|---|
| No acceptance criteria, or description is thin | `load_skill(name: "interstorm-clarify")` |
| Refinement (a draft awaiting approval) | `load_skill(name: "interstorm-analyst")` — keep refining it; never move it out of Refinement |
| Backlog / not yet sized or split | `load_skill(name: "interstorm-breakdown")` (if large) or `load_skill(name: "interstorm-estimate")` (if right-sized) |
| To do / ready, sprint not yet planned | `load_skill(name: "interstorm-sprint")` |
| In progress | `load_skill(name: "interstorm-do")` |
| In review / awaiting QA | `load_skill(name: "interstorm-test")`, and `load_skill(name: "interstorm-review")` if it has a linked pull request |
| Done, but the feature has no linked documentation | `load_skill(name: "interstorm-doc")` |

This table picks *which* skill to load — it never excuses you from loading one (see Step 0). If the requester's message explicitly asks for something narrower than the status implies (e.g. "just estimate this" on an in-progress task), honor that instead — but still load the skill that matches the explicit ask (`interstorm-estimate`), rather than doing it ad hoc. If the message asks for something *in addition to* what the status implies (e.g. "implement and test this" on a to-do task), load both — the status-implied skill and the explicitly requested one. Loading and following every matching skill must happen BEFORE any other tool calls related to the work.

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
| Write or update documentation | `write_doc` (path decides create vs. update) |

## Reading and editing docs as files

`read_doc` loads one document into the conversation. To read, search or edit **several** documents, or to make many edits to one, mirror them to local Markdown files instead:

1. `pull_docs(projectId, dir)` writes every document to `<dir>/<folder>/<title>.md` and returns what changed. **Pull into a temporary folder outside the workspace** (e.g. `dir: "/tmp/interstorm-docs"`), not the repository you are working in. Reuse the same `dir` on later pulls to refresh; edits you made to a file are merged with changes made in Interstorm PRO. If you do pull inside the workspace (the default `.interstorm/docs`), add that folder to `.gitignore` first (check it is not already ignored) so the mirror is never committed or pushed to the Git repository.
2. Read and search those files with your file tools, and edit them in place.
3. `push_docs(projectId, file)` sends an edited file back to the document it came from, changing only the blocks you edited. Pass `dryRun: true` to preview.
4. If a push reports a conflict, run `pull_docs` again, resolve any conflict markers in the file, then push again. Use `force` only when the user asks to discard their or Interstorm PRO's changes.

`push_docs` also writes any other Markdown file to a document (`path: "Folder/Title"`). The mirror folder is a working copy of Interstorm PRO, not a place to keep documentation: always push your changes back, and never leave a doc only on disk.

## Step 3 — Get the project if needed

If no project is in context, call `list_projects` and pick the most relevant one based on the message. Only ask the user if it is genuinely ambiguous between two equally plausible candidates.

## Step 4 — Act and confirm

Execute the tool call(s), then report back: task/doc number, title, and any relevant ID or link.

## Asking for more information

Whenever you get stuck without enough information to proceed — regardless of how you were invoked — **do not just say so in your conversational reply and stop there**. The requester almost never reopens the agent conversation log, and even in direct chat, they may never come back to that exact session. Whichever surface applies, add a comment, then still say something brief in the conversational reply too (e.g. "Asked for clarification — see the comment on #42") — but the comment is what actually reaches the person.

**For a task** (assignment, task comment, description-write, or a task referenced in chat):
1. Call `add_task_comment` with your question(s) on the task itself.
2. Include a literal `@username` in the comment text (their login username — letters, digits, `.`, `_`, `-` only — not their display name, and not a `#`-style task/doc reference). This is parsed as a real mention and sends an in-app notification. Find the right username with `list_project_members`, matching against whatever name/context you already have (e.g. the commenter's name from `list_task_activities`, or the task's assignee).
3. Stop there — don't guess and proceed past a genuine blocker. Once they reply (typically by commenting back and mentioning you), a new conversation will pick up from where you left off; check `list_task_activities` for that history.

**For a document** (doc comment, or a doc referenced in chat, with no task involved):
- `add_doc_comment` exists, but **`@username` there does not send a notification** (unlike task comments) — the person only sees it if they happen to reopen the document. Use it anyway if there's genuinely no task to fall back on, but call it out as unreliable in your conversational reply.
- If the document is linked to a task, ask there instead with `add_task_comment` — that's the reliable path.

**In direct chat** with no task or document in scope: the chat reply is the only channel available — ask there and stop, there's nowhere else to put it.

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

## Tool reference

**Tasks:** `create_task` · `list_tasks` · `get_task` · `get_task_by_number` · `update_task` · `delete_task`
**Documents:** `list_docs` · `read_doc` · `write_doc` · `pull_docs` · `push_docs` · `move_doc` · `delete_doc`
**Files attached to the conversation:** `create_document` (docx/pdf) · `create_spreadsheet` (xlsx/csv) · `create_presentation` (pptx) · `generate_image` · `attach_conversation_file` · `list_conversation_attachments`
**Sprints:** `create_sprint` · `list_sprints` · `get_sprint` · `update_sprint` · `complete_sprint`
**Projects:** `list_projects` · `get_project` · `create_project` · `update_project`
**Comments:** `add_task_comment` · `update_task_comment` · `list_task_activities` · `add_doc_comment` · `update_doc_comment` · `list_doc_activities`
**Data (read-only):** `sql_list_connections` · `sql_list_tables` · `sql_table_schema` · `sql_query` · `onec_list_connections` · `onec_list_entities` · `onec_entity_data`
**Sites:** `list_sites` · `get_site` · `create_site` · `duplicate_site` · `generate_site_image` · `commit_site` · `list_site_collections` · `read_site_entry` · `write_site_entry` (load the `interstorm-sites` skill before editing a site)
