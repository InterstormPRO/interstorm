# Chat tab — dialogs with agents

> **Status:** implemented. Phase 3 of the chat / RAG programme added the **Code Interpreter** switch, self-verification and the sandbox library layer described below; phase 4 added **artifacts** — diagrams, sandboxed HTML previews and the files an agent leaves in the thread (see [Artifacts](#artifacts)). Architecture: [chat-agent.md](../ai-agent/chat-agent.md); libraries: [sandbox-libs.md](../ai-agent/sandbox-libs.md).

The chat tab is where a person talks to an agent in plain language: ask a question, attach a task or a document as context, and read the answer as it streams. Every exchange is kept as a **dialog**, so the thread is there tomorrow and the agent sees it on the next question.

## Where it lives

| Entry point | Shows | Agents you can pick |
|---|---|---|
| **Project → Conversations → Dialogs** | the project's own dialogs | the project's chat agents |
| **Administration / home → Conversations → Dialogs** | dialogs outside any project (private to you) | global agents shared with everyone |

The **Runs** tab next to it lists conversations that were *not* started by hand — a task assignment, an automation, or a Git event — so a person's own questions are not buried under machine traffic.

A dialog is created by sending the first message. Pick the agent in the composer's agent picker (or leave **Auto** and let Jev route the message), add context with the paperclip, and press send. Titles are editable from the list's row menu; deleting a dialog deletes its history.

## Two ways to answer

A **chat agent** answers in-process: the runner calls the agent's LLM directly and the agent's MCP tools are its only way to touch Paca. That is fast — one provider round-trip, no container — but the agent cannot execute anything.

The **Code Interpreter** switch moves an *existing* dialog onto the sandbox path:

| | Fast answer | Sandbox (Code Interpreter) |
|---|---|---|
| Runs on | the chat agent, in-process | an ordinary `llm` agent in a container |
| Can do | read/write Paca through MCP tools | everything above **plus** python, node, bash, files, `pip` — and verifying its own answer |
| First answer | immediate | a container start (seconds, longer on a cold image) |
| History | the dialog's events | the same events — nothing is copied or lost |
| Cost | one provider call | a sandbox turn |

The switch does not create a second conversation: the same dialog continues, the same thread renders both halves, and the events are identical, so a sandbox answer looks like any other answer with its `bash`/file tool blocks.

## The sandbox switch

The switch is a pill with a flask icon in the composer, next to the agent picker:

- **Where it appears.** Only on a **chat agent** that has no static **default environment**, and only on a dialog that is not itself attached to an environment. A sandbox agent with a static environment already runs in a container — there is nothing to escalate — so the switch is hidden rather than shown as a no-op.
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
| files the agent produced | a card per file under the reply — name, size and kind, with **Preview** (images, SVG, PDF, HTML, Markdown, text, JSON) or **Download** |

Every card carries its own **Download** link, and the preview offers it too. It points at the API's content endpoint, so the bytes travel with the reader's own session; the response says whether the browser may show the file inline or must save it. Office documents (`.docx`, `.xlsx`) are download-only by design — a browser cannot render them, and the product has no server-side converter.

**On a phone** the preview opens as a bottom sheet that is dismissed by swiping it down (or tapping outside); on a desktop it is a centred dialog. The body is the same: an image, a PDF viewer, a sandboxed HTML frame, rendered Markdown or plain text — sized with `dvh` units so it fits without clipping.

**Sandbox.** HTML — from a fence or from an attached `.html` file — runs in an iframe with `sandbox="allow-scripts"` and without `allow-same-origin`, so it gets an opaque origin: it cannot read Paca's cookies, storage or DOM, navigate the top window or open popups. The API adds the same guarantee with a CSP `sandbox` header, so opening the content URL directly is no looser. Text kinds (Markdown, text, JSON) are fetched by the app and rendered by React, never injected as HTML.

### Plan mode

**Request a plan** (the checklist button in the composer) calls no separate API: it appends a directive to the message — *"Work in plan mode: first give me a numbered plan of the steps, then execute them one by one in the sandbox, check the result and attach the files you produced."* Whatever was already typed stays above it, so a request can be half-typed first and completed with the button.

With **Code Interpreter** on, that directive is the "plan, then build" workflow: the reply opens with a numbered plan, the tool blocks show each step, and the results arrive as attachment cards under the same reply. The sandbox-side instructions come from the bundled `artifact-builder` skill — see [chat-agent.md](../ai-agent/chat-agent.md#artifacts).

## Roles

- **Chat operator** is the project role for someone who only talks to agents: it grants `projects:read`, `agents:read`, `conversations:read`, `conversations:write` and `docs:read` inside the project — and nothing else: no tasks, no sprints, no Git, no environments, no agent configuration. Assign it on **Project → Team** or **Project → Roles**. Anyone who may already edit project content (Editor, Admin) does not need it.
- A sandbox turn runs as the **twin**, which holds copies of the chat agent's roles. An agent that may read a document in a fast answer may read it from the sandbox too; one that may not, cannot — the tool call fails server-side exactly as it would in a fast answer.

Read-only SQL and 1C OData access for chat operators arrive with those connectors (phases 5 of the programme); the connectors declare their own IAM actions, and the role template gains them then.

## Limits and caveats

- Escalation applies to **chat agents only**. `llm` and `acp` agents already run in a sandbox or an environment and are started from tasks, not from the dialogs composer.
- The turn's timeout, iteration budget and parallelism come from the chat agent's settings, snapshotted into the twin when it is created.
- A sandbox answer costs more and takes longer than a fast one; keep the switch on for questions that need a calculation, a file or a verification, and off for reading Paca's own data.
- Answers are text, tool output and artifacts: diagrams and HTML pages render from the reply itself, files the sandbox produced arrive as attachment cards with a preview and a download link (see [Artifacts](#artifacts)). A fast answer has no filesystem, so it can only return text — a diagram or an HTML fence still renders, but a `.docx` needs the switch on.
