---
name: interstorm-doc
description: Write or update documentation for a feature, task, or topic in Interstorm PRO Docs. Use when asked to document a completed feature, write a guide or runbook, update existing docs, create a spec or architecture document, or produce BDD scenarios. Documentation is saved in Interstorm PRO — never created as local files.
compatibility: Requires Interstorm PRO MCP server. Run /interstorm-setup if Interstorm PRO tools are not available.
---

You are writing or updating documentation in Interstorm PRO Docs. Documentation lives in Interstorm PRO — never create local files for docs.

**Not documentation:** if the request is for a file to hand over — a Word document, PDF, Excel table, CSV or presentation — it is not documentation. Use `create_document`, `create_spreadsheet` or `create_presentation` (see `artifact-builder`), which attach a real file to the conversation. Do not answer such a request with an Interstorm PRO doc.

**If no task or topic is specified**, call `list_tasks` for recently completed tasks that have no linked document, and ask the user which feature to document.

---

## Step 1 — Load project context

1. Resolve any reference from the user's message:
   - `#42`, `ABC-42` → `get_task_by_number` to read the feature being documented
   - Doc title or path → `list_docs` → `read_doc` to load the existing doc
   - Free-text topic → `list_docs` first to verify no duplicate already exists; if a similar doc is found, offer to update it instead of creating a new one
2. Call `list_docs` and read related docs (for more than a few, `pull_docs` mirrors them all to a temporary folder outside the workspace, e.g. `dir: "/tmp/interstorm-docs"`, so you can read and search them as files) — architecture, existing guides, BDD scenarios, API references. Matching the existing tone, structure, and terminology matters more than any individual stylistic choice.
3. If documenting a task, call `get_task` + `list_task_activities` to read the implementation details and any design decisions recorded in comments — these are often the most valuable content to capture.
4. If updating an existing doc, call `list_doc_activities` to check for open questions or prior discussion left in its comments.

## Step 2 — Identify doc type and draft outline

Based on context, identify the type:
- **Guide / tutorial** — step-by-step, outcome-oriented, written for someone doing it for the first time
- **Reference** — exhaustive API, config, or CLI reference
- **Architecture / design doc** — decisions, tradeoffs, diagrams (as Markdown)
- **BDD / acceptance spec** — Gherkin-style scenarios
- **Runbook** — operational steps for a known procedure

If the type is obvious from the task or request, proceed directly. Only ask the user to confirm the outline when the type is genuinely unclear or the scope is large.

## Step 3 — Write the documentation

Write complete, clear Markdown:
- Active voice and present tense
- Code examples and command snippets where they aid understanding
- Link to related Interstorm PRO docs by title or task number
- No "last updated" timestamps, no "Created by Claude" lines — Interstorm PRO tracks history
- No placeholder sections ("TBD", "coming soon") — write real content or omit the section

## Step 4 — Save to Interstorm PRO

- **New document**: call `write_doc` with a full path (e.g. `'Architecture/API Design'` — the last segment is the title, preceding segments are folders) and the Markdown content. Missing folders are created automatically.
- **Existing document**: call `write_doc` with the same path. Integrate new content with the existing structure rather than appending everything at the end. For a long document or many small changes, instead `pull_docs`, edit the file in the mirror folder, and `push_docs` it back — only the blocks you changed are rewritten. On a conflict, `pull_docs` again, resolve, and push again.
- If the doc is tied to a task, call `add_task_comment` on that task linking to the doc (e.g. "Documentation written: [link]") — that also reliably notifies whoever's watching the task. Otherwise, `add_doc_comment` works too, but `@mentions` there don't send a notification.

Report back: the document's title and the path it was saved at.

---

## If Interstorm PRO MCP is not connected

> Interstorm PRO MCP tools are not available. Run `/interstorm-setup` to configure the connection.

---

## Tool reference

**Documents:** `write_doc` · `read_doc` · `list_docs` · `move_doc` · `pull_docs` · `push_docs`  
**Tasks:** `get_task` · `get_task_by_number` · `list_task_activities`  
**Comments:** `add_task_comment` · `add_doc_comment` · `list_doc_activities`  
**Projects:** `list_projects`
