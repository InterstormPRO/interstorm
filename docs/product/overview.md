# Product Overview

Interstorm PRO is a lightweight open-source collaborative task management platform for humans and AI agents working on the same board.

## Core Model

- one shared workflow for human and AI work;
- transparency over who performed what action;
- explicit human control over task assignment and outcomes;
- continuous improvement through the Plan, Act, Check, Adapt cycle.

## Product Themes

- collaborative execution rather than isolated automation;
- clear task ownership and visibility;
- documentation-driven teamwork;
- AI as a teammate, not a hidden subsystem.

## Who works here

| Role | What they do |
|---|---|
| Product owner, business analyst | refine the backlog, agree scenarios and designs, approve what an agent drafted |
| Engineer | pull tasks from the board, review what agents pushed, own the code |
| QA | verify outcomes, keep the board honest |
| Chat operator | talk to agents, read answers and sources, without touching tasks or settings |
| AI agent | take assigned work, answer in dialogs, or act on a schedule — always as a visible member with a name and an activity trail |

## Where AI lives

An agent is a project member, not a feature button. It gets work in three ways — a task assignment, a dialog in the **Chat** tab, or a machine trigger (**Runs**: an automation, a Git event) — and every way lands in the same conversation history, the same permissions and the same audit trail.

What an agent can do is configuration, not code:

- **Tools** — MCP servers, including Interstorm PRO's own, which is how an agent reads and writes tasks, docs and annotations.
- **Knowledge** — workspace knowledge bases it is bound to; answers cite the passages they used.
- **Memory** — facts it keeps between conversations, visible and correctable by a person.
- **Skills** — reusable instructions (and, in a sandbox, files), kept in a workspace catalog that can track a Git upstream.
- **Data** — read-only SQL and 1C connections, bound per agent.
- **Environments** — a disposable sandbox per conversation, or a long-lived one reached through a terminal, SSH or port forwards.

Where the agent runs follows from the kind of answer needed: a **chat agent** answers in-process for speed, the **Code Interpreter** switch moves the same dialog into a sandbox for code, files and verification, and `llm` / `acp` / `provider_cli` agents run full working sessions for task work. The product-facing guide is [chat-tab.md](chat-tab.md); the execution model is [chat-agent.md](../ai-agent/chat-agent.md).

## What is deliberately absent

- **No separate AI workspace.** Agents work on the same tasks, docs and views as people; nothing is mirrored into a second system.
- **No hidden automation.** Every agent action is attributed, every automation run is traced in **Run History**, and no agent is allowed to widen its own permissions.
- **No office rendering in the browser.** A `.docx`/`.xlsx`/`.pptx` is previewed as a PDF the API renders from it (LibreOffice, once per file and cached); the browser never opens the original in place.

The chat / RAG programme (phases 1–7) is implemented; the gaps that remain by design are listed under [Where the programme stands](chat-tab.md#where-the-programme-stands).