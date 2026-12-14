# Chat tab — dialogs with agents

> **Status:** implemented — phases 1–7 of the chat / RAG programme. Phase 3 added the **Code Interpreter** switch, self-verification and the sandbox library layer described below; phase 4 added **artifacts** and knowledge-base answers; phase 5 **read-only data connectors**; phase 6 the **skills catalog**; phase 7 the end-to-end journeys and the bundled knowledge-base database. Architecture: [chat-agent.md](../ai-agent/chat-agent.md); libraries: [sandbox-libs.md](../ai-agent/sandbox-libs.md); knowledge bases: [knowledge-base.md](../architecture/knowledge-base.md); connectors: [data-connectors.md](../architecture/data-connectors.md); catalog: [skills-plugin-system.md](../plugins/skills-plugin-system.md).

The chat tab is where a person talks to an agent in plain language: ask a question, attach a task or a document as context, and read the answer as it streams. Every exchange is kept as a **dialog**, so the thread is there tomorrow and the agent sees it on the next question.

## Where it lives

| Entry point | Shows | Agents you can pick |
|---|---|---|
| **Project → Conversations → Dialogs** | the project's own dialogs | the project's chat agents |
| **Administration / home → Conversations → Dialogs** | dialogs outside any project (private to you) | global agents shared with everyone |

The **Runs** tab next to it lists conversations that were *not* started by hand — a task assignment, an automation's **Trigger AI agent** action (a cron schedule, a task change, a webhook), or a Git event — so a person's own questions are not buried under machine traffic. A run opens like any dialog: the same thread, the same memory, the same knowledge bases and the same skills. Only the first question differs — a machine asked it.

A dialog is created by sending the first message. Pick the agent in the composer's agent picker (or leave **Auto** and let Jev route the message), add context with the paperclip, and press send. Titles are editable from the list's row menu; deleting a dialog deletes its history.

## Two ways to answer

A **chat agent** answers in-process: the runner calls the agent's LLM directly and the agent's MCP tools are its only way to touch Interstorm PRO. That is fast — one provider round-trip, no container — but the agent cannot execute anything.

The **Code Interpreter** switch moves an *existing* dialog onto the sandbox path:

| | Fast answer | Sandbox (Code Interpreter) |
|---|---|---|
| Runs on | the chat agent, in-process | an ordinary `llm` agent in a container |
| Can do | read/write Interstorm PRO through MCP tools | everything above **plus** python, node, bash, files, `pip` — and verifying its own answer |
| First answer | immediate | a container start (seconds, longer on a cold image) |
| History | the dialog's events | the same events — nothing is copied or lost |
| Cost | one provider call | a sandbox turn |

The switch does not create a second conversation: the same dialog continues, the same thread renders both halves, and the events are identical, so a sandbox answer looks like any other answer with its `bash`/file tool blocks.

## What the agent can draw on

A chat agent is only as good as what it is given. Four kinds of context are configured once and belong to the **agent** — not to the person typing, and not to a single dialog:

| The agent gets | Configured | Reaches it as |
|---|---|---|
| Knowledge bases | **Settings → Knowledge bases**, bound on the agent's **Knowledge** tab | passages, and the reply's sources |
| Memory | the agent's **Memory** tab | the few facts it saved earlier |
| Skills | the agent's **Skills** tab, from the workspace skill catalog | instructions, and files when a sandbox is involved |
| Connections | **Settings → Databases**, bound on the agent's **Knowledge** tab | read-only SQL and 1C data through `sql_*` / `onec_*` tools |

### Answers from a knowledge base

A knowledge base is a workspace library. An administrator creates it under **Settings → Knowledge bases**, adds documents (uploads, project docs, or pages by URL) and Interstorm PRO splits them into passages and embeds them with the provider from **Settings → Embeddings**. The built-in provider works offline and needs no key, but it matches vocabulary rather than meaning; a real embedding model is what lets *"how do we deploy"* find a passage that says *"releases ship on Fridays"*.

Binding is the whole authorization story: on its **Knowledge** tab an agent is given the bases it may search, and it never reads any other. With **Answer from the knowledge base** on — the switch on the agent's **Overview** tab, `auto` in the API — the message is searched against those bases *before* the model is called, and the five best passages, within a character budget, are placed ahead of the question as evidence with the instruction to cite them by number and to treat the question as outranking them. The agent can still call `rag_search` itself when different wording would retrieve more.

What the answer was built from stays visible: an inline **[1]** is a button, and the **Sources (n)** block under the reply lists each passage with its document, base and relevance, and opens the exact text the model was given — plus a link to the original when there is one. Only passages from the automatic search are listed; something the agent found on its own with `rag_search` can be quoted in the text but has no entry to open.

A search that fails costs no answer: the turn goes ahead without a Sources block, and the agent can search again itself.

### Memory

Each agent carries a small store of facts between conversations. It writes there itself with its `memory_save` tool — a preference it was told once, a decision it keeps needing — and the few facts closest to the current message (three, within a budget) are added to the prompt as background, labelled as remembered facts rather than instructions.

The **Memory** tab on the agent shows the same rows with when each was added and last recalled, lets a person write one, and offers **Forget** on each. That is the place to correct something the agent got wrong: editing or deleting a row changes the very next turn. Project chats recall what the agent learned in that project; a global agent's chats outside a project use its global rows.

### Skills, from the catalog

A skill is a folder with `SKILL.md` and whatever it references. The workspace keeps them in a catalog — uploaded as a `.zip` or a folder, or imported **From Git** (GitHub, GitLab, Bitbucket, Codeberg over HTTPS, with a path and a branch, tag or commit) — and an agent gets the ones checked on its **Skills** tab. Three things are worth knowing:

- **Refresh** re-imports a Git-sourced skill in place and shows what changed: the version (`1.4.0 → 1.5.0`), the files added, updated and removed, or *up to date*. Agents that attached it stay attached, because the entry keeps its id.
- **Delete** is refused while an agent still attaches the skill, and says how many. The dialog's **Detach and delete** is the two-step version: detach everywhere, then delete.
- Re-uploading or re-importing a skill with the same name **replaces** it — that is how a skill without a Git upstream is updated by hand.

A chat agent receives a skill's *instructions* only. Scripts, templates and assets need a filesystem, which the fast path does not have — turn on **Code Interpreter** when the skill has to run something. Skills can also be written inline on the agent, without the catalog, for instructions that need no files.

### Databases and 1C

An administrator adds connections under **Settings → Databases**: a SQL database (PostgreSQL, MySQL, SQL Server) or a 1C publication over OData, with a **Test** action that shows what the server answered. Both are read-only by contract, and the guarantee is enforced below the UI:

- **SQL** — one statement per call, starting with `SELECT`, `WITH`, `SHOW` or `EXPLAIN`; the guard is a lexer, not a keyword search; a `LIMIT` is added when the statement has none, and an answer stops at 200 rows and 10 seconds.
- **1C** — GET against `$metadata` and entity sets only; the connector has no write verb at all.

The agent binds what it may reach on its **Knowledge** tab (the *Databases* and *1C* blocks), and its `sql_*` / `onec_*` tools see nothing else. Bind deliberately: this is the one place where access is decided by the **agent's** binding rather than by the person's role — a chat operator talking to a bound agent can read data no role of theirs names.

## The sandbox switch

The switch is a pill with a flask icon in the composer, next to the agent picker:

- **Where it appears.** On every dialog — a new one and an open one — the pill stays on screen rather than vanishing; it can only be switched on where the server would honor it, meaning a **chat agent** with no static **default environment** on a dialog that is not itself attached to an environment. Every other case shows it disabled with the reason in its tooltip: an `llm` or `provider_cli` agent is sandboxed on every turn already, an ACP agent runs on your own machine, a chat agent pinned to a static environment already runs in a container (there is nothing to escalate), and an unpicked agent asks you to pick one first. A "runs" conversation (not a dialog) keeps the composer it had before this feature — no pill at all.
- **Turning it on.** The first time, the API creates a **sandbox twin**: an `llm` agent named `<agent name> (sandbox)` that copies the chat agent's provider, model, API key, system prompt, iteration / timeout limits, MCP servers, skills, environment variables, roles and project memberships. The dialog is bound to that twin, and the *next* message runs in its container. Enabling the switch before a dialog's first message does the same thing at creation time, so the opening answer already runs in the sandbox.
- **What you see.** A strip above the composer — *"Sandbox: answers are executed and verified in code"* — and an **in sandbox** chip on the dialog's row in the list. Until the container reports ready, the pending answer reads *"Bringing up the sandbox…"* instead of *"Thinking…"*; once a sandbox is warm, later messages skip that state.
- **Turning it off.** The next message is a fast chat answer again. Nothing is moved back: the history stayed in the same conversation all along, and the conversation simply stops escalating.
- **Between replies.** The sandbox is kept alive (a paused container, not a stopped one) so a follow-up question does not pay the cold start again. It is torn down after **3 minutes** of idleness (`CHAT_SANDBOX_IDLE_TIMEOUT_MINUTES`), when the dialog is stopped or deleted, or when the runner restarts — files left in its working directory go with it.
- **The twin stays visible** in the project's agent list, marked as a sandbox. It is a snapshot: later edits to the chat agent's model, prompt, MCP servers or skills do **not** reach it. Edit the twin directly, or delete it and turn the switch off and on again to re-snapshot from the chat agent.

## Self-verification

Sandbox answers are checked before you see them. The bundled `self-verify` skill tells the agent to:

1. write the calculation as a script and **run** it rather than compute it in its head;
2. open the files it produced (docx, xlsx, PNG, CSV, PDF) and read values / row counts back;
3. run the code it changed, or the closest test;
4. fix and re-check if something does not match, up to **3 attempts**, then say plainly what it checked and what remains uncertain;
5. end the answer with one short check line, e.g. *"Checked: reran the totals over all 12 rows in `report.xlsx` — they match."*

**The switch for it** is **Self-verify** on the chat agent's settings page (chat agents only, on by default). It is read per turn from the chat agent, so turning it off applies to the very next message:

- **On** — the escalated sandbox loads `self-verify` and must show its check.
- **Off** — the skill is not offered; answers come faster and are not verified. Use it for exploratory questions where a wrong first number is cheap.

The skill's text is a bundled resource: editing it and redeploying the API changes every agent's behavior without rebuilding the sandbox image.

## What the sandbox can run

The image ships a working Python data stack — matplotlib, pandas, openpyxl, python-docx, pdfminer.six and friends — plus Node, `git`, `jq`, `ripgrep` and a full C toolchain, so an agent rarely needs to install anything. The exact list, the size it costs and the extension policy are in [sandbox-libs.md](../ai-agent/sandbox-libs.md).

## Artifacts

An answer can hand back more than text — a diagram, a page, a file. What the thread renders:

| The reply contains | The thread shows |
|---|---|
| a ` ```mermaid ` fence | the diagram itself, drawn from the code with Mermaid's `securityLevel: strict`; the source stays hidden |
| a ` ```html ` fence | the page in a sandboxed iframe, with a **Preview** button for the full-size view |
| files the agent produced | a card per file under the reply — name, size and kind, with **Preview** (images, SVG, PDF, HTML, Markdown, text, JSON, and Office documents as a converted PDF) or **Download** |
| a request for a document, a table or a deck | the file itself, built on the spot — Word, PDF, Excel, CSV or PowerPoint — and attached as one of those cards; no sandbox needed (see [Asking for a file](#asking-for-a-file)) |

Every card carries its own **Download** link, and the preview offers it too. It points at the API's content endpoint, so the bytes travel with the reader's own session; the response says whether the browser may show the file inline or must save it. An Office document (`.docx`, `.xlsx`, `.pptx` and their legacy/ODF siblings) is converted to PDF by LibreOffice inside the API, cached in the object store and shown in the same viewer — the conversion happens once per file, on first preview. A failed or unsupported conversion says so in the dialog and leaves the download link in place.

**On a phone** the preview opens as a bottom sheet that is dismissed by swiping it down (or tapping outside); on a desktop it is a centred dialog. The body is the same: an image, a PDF viewer, a sandboxed HTML frame, rendered Markdown or plain text — and, for an Office document, the PDF the API rendered from it. It is sized with `dvh` units so it fits without clipping.

**Sandbox.** HTML — from a fence or from an attached `.html` file — runs in an iframe with `sandbox="allow-scripts"` and without `allow-same-origin`, so it gets an opaque origin: it cannot read Interstorm PRO's cookies, storage or DOM, navigate the top window or open popups. The API adds the same guarantee with a CSP `sandbox` header, so opening the content URL directly is no looser. Text kinds (Markdown, text, JSON) are fetched by the app and rendered by React, never injected as HTML.

### Plan mode

**Request a plan** (the checklist button in the composer) calls no separate API: it appends a directive to the message — *"Work in plan mode: first give me a numbered plan of the steps, then execute them one by one in the sandbox, check the result and attach the files you produced."* Whatever was already typed stays above it, so a request can be half-typed first and completed with the button.

With **Code Interpreter** on, that directive is the "plan, then build" workflow: the reply opens with a numbered plan, the tool blocks show each step, and the results arrive as attachment cards under the same reply. The sandbox-side instructions come from the bundled `artifact-builder` skill — see [chat-agent.md](../ai-agent/chat-agent.md#artifacts).

### Asking for a file

*"Сделай презентацию для инвестора"*, *"собери отчёт в Word"*, *"выгрузи бюджет в Excel"* — ask in the dialog and the file comes back attached to the answer. The agent builds it with its office tools (`create_document`, `create_spreadsheet`, `create_presentation`), which render the bytes inside the agent runtime and attach them to the same thread as any other artifact: a card with the name, the kind, a preview and a direct download. No switch is needed and nothing is executed: it works in a plain dialog, in a sandbox dialog and in a run alike.

- **Formats.** Word (`.docx`) and PDF from headings, paragraphs, bullet and numbered lists, quotes, tables and page breaks; Excel (`.xlsx`, several sheets, real numbers so formulas work) or CSV (UTF-8 with a BOM, so Excel opens it without a locale dance); PowerPoint (`.pptx`, 16:9, speaker notes). Russian and English text both render — the PDF writer ships its own Cyrillic-capable font.
- **It is a file, not a page.** The request never becomes a document in the project's **Docs** tab: that is what `write_doc` does, and a deliverable you hand over is not that. If you want an Interstorm PRO page *and* a file, ask for both.
- **Revising.** Ask for changes in the same dialog: the agent builds the file again under a new name, so the earlier version stays in the thread. A file over the 10 MB attachment limit is refused with an explanation rather than silently truncated.
- **When the sandbox is still the better tool.** Content that has to be computed or drawn first — numbers from a database, a matplotlib chart, a picture to embed — is built in the sandbox and attached from there; the office tools remain available in that turn for the final packaging. Turn **Code Interpreter** on for that kind of request (see [Plan mode](#plan-mode)).

## Files from your own machine

The composer's **paperclip** takes a file off your disk into the dialog — by the button, by dragging it onto the input, or by pasting a screenshot. It then behaves like any other file in the conversation: a card with the name, the size, a preview and a download; visible to everyone who can read the dialog; and readable by the agent.

| Where the file turns up | |
|---|---|
| **In the thread** | a card under your message, rendered by the same viewer as an agent's artifact — image, PDF, Office, Markdown, text |
| **In what the model reads** | its text is extracted while the file goes up: plain text, Markdown, CSV/TSV/JSON, HTML, the paragraphs of a `.docx`, the cells of an `.xlsx`, the text layer of a PDF, and a picture's description when the agent may use a vision model. A fast answer has no filesystem, so this text is the only thing it sees; the card says so when nothing was read. |
| **In the sandbox** | with **Code Interpreter** on, the bytes are copied into `.attachments/` in the working directory before the turn runs, so `pd.read_excel(".attachments/budget.xlsx")` works. See [sandbox-libs.md](../ai-agent/sandbox-libs.md). |

**Two ways up.** Up to the policy's per-file limit the browser posts the file to the API, which stores and reads it in one request. A larger file goes straight from the browser to the file store in 5 MiB parts, so the API never buffers it — that transfer is resumable (a part the store already accepted is not sent again, and the chip's **retry** continues where it stopped) and reaches a second, higher ceiling. Such a file is past the inline read, so its text is not extracted: the agent gets the file itself instead.

**What is allowed is a policy.** A superadmin sets the blocked extensions, the largest file on each path, how many files one message may carry and their combined size — in **Admin → Settings → Security → Attachment limits**. The composer refuses a forbidden file before its bytes leave the machine, and the server refuses it again anyway.

- **Removal is the author's.** Only the person who attached a file can delete it from the dialog; the rest see it.
- **A project dialog is shared**, so the tray says the file will be visible to the team before the upload starts.
- **A pasted screenshot** is an ordinary file, named `screenshot-<date>.png`.
- **A file can go to a task.** Each card offers **Attach to task**, which puts the same file on a task without copying its bytes.

## Roles

- **Chat operator** is the project role for someone who only talks to agents: it grants `projects:read`, `agents:read`, `conversations:read`, `conversations:write` and `docs:read` inside the project — and nothing else: no tasks, no sprints, no Git, no environments, no agent configuration. Assign it on **Project → Team** or **Project → Roles**. Anyone who may already edit project content (Editor, Admin) does not need it.
- A sandbox turn runs as the **twin**, which holds copies of the chat agent's roles. An agent that may read a document in a fast answer may read it from the sandbox too; one that may not, cannot — the tool call fails server-side exactly as it would in a fast answer.

**Data connectors are the one exception to that rule.** A database or a 1C publication is workspace-level and has no IAM action of its own: what decides access is the *agent's* binding (see [Databases and 1C](#databases-and-1c)), not the role of the person typing. The chat operator role therefore gains nothing when a connection is added — and binding one to an agent whose dialogs operators can reach hands them that data.

## Limits and caveats

- Escalation applies to **chat agents only**. `llm` and `acp` agents already run in a sandbox or an environment and are started from tasks, not from the dialogs composer.
- The turn's timeout, iteration budget and parallelism come from the chat agent's settings, snapshotted into the twin when it is created.
- A sandbox answer costs more and takes longer than a fast one; keep the switch on for questions that need a calculation, a file or a verification, and off for reading Interstorm PRO's own data.
- Answers are text, tool output and artifacts: diagrams and HTML pages render from the reply itself, files the agent produced arrive as attachment cards with a preview and a download link (see [Artifacts](#artifacts)). A fast answer has no filesystem, but it can still build a document, a workbook or a deck on the fly (see [Asking for a file](#asking-for-a-file)) — what it cannot do is compute over data or run code, so a chart drawn from live numbers needs the switch on.
- **A skill's files need the sandbox too.** Without **Code Interpreter** the agent gets the instructions and nothing else; a skill whose value is a script or a template only works escalated.
- **Your own file is read, not opened.** A fast answer sees the extracted text within a per-file and per-message budget — the whole file, and anything the extraction could not read, is only reachable with **Code Interpreter** on, in `.attachments/` (see [Files from your own machine](#files-from-your-own-machine)).
- **An answer without a Sources block is not a sourced answer.** The block lists what the automatic search retrieved, so a reply with no block was built from the agent's tools and its own knowledge — check it where the answer must be traceable, and turn on **Answer from the knowledge base** for questions the library should settle.

## Where the programme stands

Phases 1–7 are implemented and covered by the end-to-end journeys in `apps/e2e/tests/journeys` (see [its README](../../apps/e2e/README.md#chat-journeys)). What is deliberately still missing, so nobody goes looking for it:

- **Connectors have no IAM actions.** Reaching a database or a 1C publication is decided by the agent's binding, not by the person's role — see [Roles](#roles).
- **Only PostgreSQL is exercised end to end.** MySQL and SQL Server support is implemented and unit-tested, but no server of either runs in the test stack; **1C** is tested against fixture `$metadata` and JSON pages, not a live infobase.
- **An Office preview is a rendering, not the original.** `.docx`/`.xlsx`/`.pptx` are converted to PDF by LibreOffice inside the API image; complex layouts, macros and embedded objects can look different from what Word or Excel shows, and the converted PDF is what the dialog displays. The original file is always one **Download** away.
- **A knowledge base is one workspace library.** Bases are not scoped per project yet; the project boundary is drawn by which bases an agent may bind.
