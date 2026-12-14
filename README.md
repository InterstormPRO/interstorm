<p align="center">
  <img src="docs/assets/interstorm-logo.svg" alt="Interstorm PRO logo" width="256" />
</p>

<h1 align="center">Interstorm PRO</h1>

<p align="center"><strong>AI-native. Lightweight. Open-source.<br/>The fully customizable alternative to Jira, Trello, ClickUp, and Monday.</strong></p>

<p align="center"><strong>Self-hosted project management where AI agents and humans work as one Scrum team — your data, your infrastructure, your rules.</strong></p>

<p align="center">
  <a href="https://github.com/InterstormPRO/interstorm/blob/master/LICENSE"><img src="https://img.shields.io/badge/license-Apache%202.0-blue" alt="License" /></a>
  <a href="https://github.com/InterstormPRO/interstorm/releases"><img src="https://img.shields.io/github/v/release/InterstormPRO/interstorm" alt="Latest Release" /></a>
  <a href="https://github.com/InterstormPRO/interstorm/stargazers"><img src="https://img.shields.io/github/stars/InterstormPRO/interstorm?style=social" alt="Stars" /></a>
  <a href="https://artifacthub.io/packages/helm/interstorm/interstorm"><img src="https://img.shields.io/endpoint?url=https://artifacthub.io/badge/repository/interstorm" alt="Artifact Hub" /></a>
</p>

<p align="center">
  <a href="#getting-started">Getting Started</a>
  ·
  <a href="#mcp-server--connect-any-ai-agent-to-interstorm-pro">MCP Server</a>
  ·
  <a href="#interstorm-skills--claude-code-gemini-cli-cursor-and-more">Interstorm PRO Skills</a>
  ·
  <a href="docs/architecture/overview.md">Architecture</a>
  ·
  <a href="CONTRIBUTING.md">Contributing</a>
  ·
  <a href="ROADMAP.md">Roadmap</a>
</p>

---

## What is Interstorm PRO?

Interstorm PRO is a **self-hosted project management platform** where AI agents and humans collaborate as equal teammates inside a Scrum team — not as chatbots bolted on the side.

Jira gives you a backlog. ClickUp gives you automations. Monday gives you dashboards. **Interstorm PRO gives your AI agents a seat at the table.** They join sprint planning, pick up tasks from the board, write BDD specs, and adapt alongside humans in real time.

Everything about Interstorm PRO — its workflow, its data model, its UI — is **configurable and extendable via plugins**.

---

## Why Interstorm PRO?

| | Jira / Trello / ClickUp / Monday | **Interstorm PRO** |
|:--|:--|:--|
| **AI integration** | Chatbot add-ons, peripheral automation | AI agents as first-class Scrum teammates |
| **Collaboration model** | Human-only by default | Human + AI, side by side on the same board |
| **Hosting** | Vendor cloud (your data, their servers) | Self-hosted, you own everything |
| **Cost** | $8–$20+ per seat/month | **Self-hosted — no per-seat pricing** |
| **Customization** | Limited; locked behind enterprise tiers | **Fully open: configuration + plugins** |
| **Weight** | Bloated feature sprawl | Lightweight core; extend only what you need |
| **Source** | Closed / proprietary | **100% open-source (Apache 2.0)** |

---

## Open Source, Self-Hosted

Interstorm PRO is developed by Interstorm and released under the Apache License 2.0.

- **Apache 2.0, and it stays that way.** The source is open: you can read it, change it and redistribute it under the same license.
- **Self-hosted by design.** Your data, your database, your object storage, your infrastructure. Nothing is proxied through a vendor cloud.
- **No per-seat pricing.** You run it on your own hardware, so licensing does not grow with your team size.
- **Extensible.** Workflow, data model and UI are configurable and extendable through plugins — see [docs/plugins](docs/plugins).
- **Contributions welcome.** Code, docs, translations, plugins, bug reports and ideas all count. Start with [CONTRIBUTING.md](CONTRIBUTING.md).

---

## Core Idea: Humans and AI Agents, One Scrum Team

The central insight behind Interstorm PRO is that **AI agents should participate in the Scrum process**, not just generate output in isolation.

In Interstorm PRO, AI agents:

- Are **assigned to sprints** and appear on the Scrumban board alongside human teammates
- **Pick up tasks** from the backlog and update their status in real time
- **Collaborate on BDD specs** — helping Product Owners and BAs write Gherkin scenarios
- **Contribute to System Design Documents** — keeping the architecture visible to the whole team
- **Probe, sense, and respond** to emerging complexity, just like a human would

This is not automation. It is **genuine collaboration** — rooted in the Cynefin / Stacey framework's recognition that complex domains require teams, not pipelines.

---

## Fully Customizable — Configuration and Plugins

Interstorm PRO ships as a small, focused core. Everything else is optional.

**Configuration-driven:** workflows, statuses, field definitions, board layouts, sprint rules, and agent behavior are all driven by project-level configuration files. No code needed to adapt Interstorm PRO to your team's process.

**Plugin system:** extend or replace any part of Interstorm PRO via plugins. Plugins are compiled to **WebAssembly (WASM)** for the backend (write in Go, Rust, AssemblyScript — anything with a WASM target) and standard module bundles for the frontend. Plugins run in a sandboxed environment with a capability-based permission model; they declare exactly what host functions they need, and nothing more.

```
plugins/
├── backend/        # WASM modules — add custom routes, logic, data models
└── frontend/       # UI modules — add custom pages, board views, widgets
```

Browse and install community plugins directly from the **Plugin Marketplace** inside the Interstorm PRO UI — no command line required. Go to **Settings → Plugins → Marketplace**, find a plugin, and click **Install**.

For local development or custom plugins, you can also install from the filesystem:

```bash
./scripts/install-local-plugin.sh ./my-plugin --api-key <your-api-key>
```

---

## Key Features

- **Unified Scrumban Board** — humans and AI agents share a single real-time board; no separate "AI workspace"
- **In-app AI chat** — chat with AI agents at the project level to plan work, create or update epics, stories, tasks, and documentation in plain English
- **Code Interpreter chat** — flip one switch in a dialog and the same conversation continues inside an agent sandbox that runs and verifies its answer in code, keeping the whole history; the image ships a data stack (pandas, matplotlib, openpyxl, python-docx) so the agent rarely installs anything. See [Chat tab](docs/product/chat-tab.md) and [Sandbox libraries](docs/ai-agent/sandbox-libs.md)
- **Answers with sources** — bind a knowledge base to an agent and its replies cite what they used: inline `[1]` markers, a **Sources** block with a relevance score, and a preview of the exact passage the model was given. See [Knowledge base](docs/architecture/knowledge-base.md)
- **Agent memory** — an agent remembers facts across conversations, recalls the few relevant ones per turn, and a person can read, add or forget them on the agent's **Memory** tab
- **Skills catalog** — upload a multi-file skill or import one from a Git repository, attach it per agent, and refresh it with a per-file diff; deleting a skill an agent still uses is refused instead of silently detaching it. See [Skills plugin system](docs/plugins/skills-plugin-system.md)
- **Read-only data connectors** — give an agent a PostgreSQL, MySQL or SQL Server database, or a 1C publication over OData: one guarded `SELECT` per call and GET-only OData, with access decided by the agent's binding rather than a role. See [Data connectors](docs/architecture/data-connectors.md)
- **Activity diff & revert** — see a visual diff for every field change in the activity pane and revert any change with one click
- **BDD Collaboration** — Gherkin scenario editor co-authored by POs, BAs, and AI agents
- **System Design Documents (SDD)** — living architecture docs that keep AI agents contextually grounded
- **MCP Server** — connect Claude, custom agents, or any MCP-compatible tool directly into Interstorm PRO's data layer
- **Claude Code skill** — `/interstorm` slash command for Claude Code; manage tasks, docs, and sprints in plain English without leaving your editor
- **Real-time updates** — Socket.IO delivery; everyone sees changes the moment they happen
- **OpenHands-powered agents** — AI agents run on the [OpenHands](https://github.com/All-Hands-AI/OpenHands) SDK; each agent executes inside its own isolated sandbox container so your host environment is never touched
- **WASM plugin sandbox** — extend Interstorm PRO safely; plugins cannot escape their declared permissions
- **Self-hosted** — runs on a single Docker Compose command; your data never leaves your infrastructure
- **Lightweight by default** — minimal core, no feature bloat; add only what your team actually needs

---

## Getting Started

### Option 1 — Interactive install script (recommended for production)

Runs on any Linux server with Docker. No repository clone required.

```bash
curl -fsSL https://github.com/InterstormPRO/interstorm/releases/latest/download/install.sh | bash
```

To install from a fork's `master` branch instead:

```bash
curl -fsSL https://raw.githubusercontent.com/InterstormPRO/interstorm/master/scripts/install.sh | \
  INTERSTORM_SOURCE_REPO=InterstormPRO/interstorm INTERSTORM_SOURCE_REF=master bash
```

The script walks you through configuration interactively and starts the full stack. Open `http://your-server-ip` when it finishes. Branch installs read the deployment files from that branch and record the source in `.env`; container images still come from the official repositories unless `INTERSTORM_IMAGE_PREFIX` and `INTERSTORM_AGENT_SERVER_IMAGE_PREFIX` are set — to run the branch's own code, build it locally with `scripts/build-images.sh` ([deploy/README.md](deploy/README.md#building-images-from-your-own-fork)). Video meetings are opt-in: answer the installer's "Enable video meetings?" prompt or set `INTERSTORM_MEETINGS=1` ([deploy/README.md](deploy/README.md#video-meetings-optional)).

**Non-interactive (CI, scripts, AI coding agents):** set `INTERSTORM_YES=1` — required for
unattended use, since without it the script can block on a prompt with nobody there
to answer it. Every other setting (database, storage, domain/HTTPS, AI agent, secrets)
can be steered with an environment variable instead of accepting its default:

```bash
INTERSTORM_YES=1 bash <(curl -fsSL https://github.com/InterstormPRO/interstorm/releases/latest/download/install.sh)
```

> **If you are an AI agent installing Interstorm PRO on someone's behalf:** use this script
> rather than hand-writing `docker-compose.yml` / `.env` yourself — it pins
> compatible image tags and generates every secret in the format the services
> expect, so it's far less likely to drift from what a given release needs. See
> [deploy/README.md](deploy/README.md#non-interactive-install-ci-scripts-ai-coding-agents)
> for the full environment variable reference, or the comment header at the top of
> [`scripts/install.sh`](scripts/install.sh) for the same reference inline with the script.
>
> Prefer a manual Docker Compose setup, or a local dev environment instead? See
> [deploy/README.md](deploy/README.md#manual-setup) and
> [docs/guides/local-development.md](docs/guides/local-development.md).

---

### Upgrading to a new version

From the directory where your `docker-compose.yml` and `.env` live, run the upgrade
script published with each release — it refreshes `docker-compose.yml` and the
Caddyfile (with backups) and restarts the stack:

```bash
curl -fsSL https://github.com/InterstormPRO/interstorm/releases/latest/download/upgrade.sh -o upgrade.sh
bash upgrade.sh
```

To upgrade from your fork's `master` branch, run this from the installation directory:

```bash
curl -fsSL https://raw.githubusercontent.com/InterstormPRO/interstorm/master/scripts/upgrade.sh -o upgrade.sh
INTERSTORM_SOURCE_REPO=InterstormPRO/interstorm INTERSTORM_SOURCE_REF=master bash upgrade.sh
```

Database migrations run automatically on API startup. Non-interactive (CI, AI agents): set `INTERSTORM_YES=1`, same as `install.sh` — see [deploy/README.md](deploy/README.md#upgrading-to-a-new-version) for the full env var reference, pinning a specific version, or passing through `--scale` flags.

---

### Option 2 — Kubernetes (Helm chart)

For running Interstorm PRO on an existing Kubernetes cluster instead of a single Docker host. No repository clone required — the chart is published as an OCI artifact alongside every other release image.

```bash
kubectl create namespace interstorm
helm install interstorm oci://ghcr.io/interstormpro/charts/interstorm --version <release-version> -n interstorm -f my-values.yaml
```

`<release-version>` is a [release](https://github.com/InterstormPRO/interstorm/releases) tag without its leading `v` (e.g. `1.0.0` for `v1.0.0`); omit `--version` to install the newest chart published. At minimum, `my-values.yaml` needs `publicUrl` and the required secrets (`jwtSecret`, `adminPassword`, `encryptionKey`, and others) — there are no guessable defaults, so the chart refuses to render without them.

See [Artifact Hub](https://artifacthub.io/packages/helm/interstorm/interstorm) for the full values reference, exposing the app via Ingress/TLS or a LoadBalancer, what's bundled vs. pointing at managed Postgres/Redis/S3, the AI agent sandbox's Kubernetes-specific RBAC, and troubleshooting.

---

## MCP Server — Connect Any AI Agent to Interstorm PRO

Interstorm PRO ships an [MCP (Model Context Protocol)](https://modelcontextprotocol.io) server that gives any compatible AI agent direct, structured access to your workspace — projects, tasks, sprints, documents, members, and more. No scraping, no custom APIs to wire up.

The server is published as **`@interstormpro/interstorm-mcp`** on npm. You run it with `npx`; your MCP client handles the rest.

### Claude Desktop

1. Open (or create) the Claude Desktop config file:
   - **macOS**: `~/Library/Application Support/Claude/claude_desktop_config.json`
   - **Windows**: `%APPDATA%\Claude\claude_desktop_config.json`

2. Add the `interstorm` entry:

```json
{
  "mcpServers": {
    "interstorm": {
      "command": "npx",
      "args": ["-y", "@interstormpro/interstorm-mcp"],
      "env": {
        "INTERSTORM_API_KEY": "your-api-key-here",
        "INTERSTORM_API_URL": "http://localhost:8080"
      }
    }
  }
}
```

3. Restart Claude Desktop. Claude now has access to all Interstorm PRO tools and can answer requests like:
   - *"List all active sprints in project X"*
   - *"Create a task for implementing OAuth and assign it to sprint 3"*
   - *"Add a comment to task #42 with my progress update"*

### Other MCP-Compatible Clients

Any client that speaks MCP works. Typical configuration:

```json
{
  "name": "interstorm",
  "command": "npx",
  "args": ["-y", "@interstormpro/interstorm-mcp"],
  "env": {
    "INTERSTORM_API_KEY": "your-api-key-here",
    "INTERSTORM_API_URL": "http://your-interstorm-instance:8080"
  }
}
```

### Environment Variables

| Variable | Required | Default | Description |
|:--|:--|:--|:--|
| `INTERSTORM_API_KEY` | Yes | — | API key from your Interstorm PRO instance (Settings → API Keys) |
| `INTERSTORM_API_URL` | No | `http://localhost:8080` | URL of your Interstorm PRO API |

### Available Tools

The server exposes tools across these categories:

| Category | Tools |
|:--|:--|
| Projects | `list_projects`, `get_project`, `create_project`, `update_project`, `delete_project` |
| Tasks | `list_tasks`, `get_task`, `create_task`, `update_task`, `delete_task`, + more |
| Sprints | `list_sprints`, `create_sprint`, `update_sprint`, `complete_sprint`, + more |
| Documents | `list_documents`, `get_document`, `create_document`, `update_document`, `delete_document` |
| Members & Roles | `list_project_members`, `add_project_member`, `list_project_roles`, + more |
| Task Types & Statuses | `list_task_types`, `create_task_type`, `list_task_statuses`, + more |
| Views & Custom Fields | `list_views`, `create_view`, `list_custom_fields`, `create_custom_field`, + more |
| Attachments | `list_task_attachments`, `get_attachment_download_url`, `delete_task_attachment` |
| Activity & Comments | `list_task_activities`, `add_task_comment`, `update_task_comment`, `delete_task_comment` |
| Plugin tools | Installed plugins can register additional tools at runtime |

For a complete reference and advanced configuration (agent-mode, plugin tools, programmatic usage), see [docs/guides/mcp-server-setup.md](docs/guides/mcp-server-setup.md).

---

## `/interstorm` skills — Claude Code, Gemini CLI, Cursor, and more

Install the Interstorm PRO skill set and manage your entire Interstorm PRO workspace through natural-language slash commands — without leaving your editor and without creating local files. Every command reads your Interstorm PRO documentation first to understand the project before acting.

Skills use the [Agent Skills](https://agentskills.io/specification) format (YAML frontmatter + instructions) and are served by a running Interstorm PRO instance's own API (`GET /api/v1/skills`), not read from a checked-out directory — so installed content always matches the exact version that instance runs. The install script fetches and installs them to [Claude Code](https://claude.ai/code) (`~/.claude/commands/`), Gemini CLI (`~/.gemini/commands/`), Cursor (`.cursor/commands/`, project-scoped), and any AGENTS.md-reading tool (project-scoped) in one pass, and also pulls in skills contributed by your installed plugins. See [docs/guides/install-skills.md](docs/guides/install-skills.md) for details.

### Install

Point the installer at a running Interstorm PRO instance and run this once in your terminal to install all skills to every supported platform found on this machine:

```bash
INTERSTORM_API_URL=http://localhost:8080 \
  curl -fsSL https://raw.githubusercontent.com/InterstormPRO/interstorm/master/scripts/install-interstorm-skills.sh | bash
```

Then connect the Interstorm PRO MCP server to Claude Code:

```bash
claude mcp add interstorm \
  --env INTERSTORM_API_KEY=<your-api-key> \
  --env INTERSTORM_API_URL=<your-interstorm-url> \
  -- npx -y @interstormpro/interstorm-mcp
```

Run `/interstorm-setup` inside a Claude Code session for a guided interactive walkthrough instead.

### Available commands

| Command | What it does |
|:--|:--|
| `/interstorm <request>` | General task, doc, and sprint operations in plain English |
| `/interstorm-analyst <idea or bug>` | Talk a request or bug through and draft tasks in Refinement for a human to approve |
| `/interstorm-epic <requirements>` | Turn requirements into an epic with child stories and a spec doc |
| `/interstorm-clarify <task-or-doc>` | Identify ambiguities, ask questions, and update the spec in Interstorm PRO |
| `/interstorm-breakdown <task>` | Decompose a task into independent, estimable sub-tasks |
| `/interstorm-sprint` | Plan a sprint from the backlog against capacity and goals |
| `/interstorm-estimate <task(s)>` | Estimate story points and write them back to tasks |
| `/interstorm-prioritize` | Score and set priorities across the backlog |
| `/interstorm-do <task>` | Execute a task, update its status, and keep docs current |
| `/interstorm-test <task>` | Derive test cases, run them, and record results as a comment |
| `/interstorm-doc <task-or-topic>` | Write or update documentation in Interstorm PRO Docs |
| `/interstorm-review <task>` | Review a task's pull request on spec and standards axes, read CI, submit a verdict |
| `/interstorm-triage` | Triage unsorted tasks: type, duplicates, ready / needs info / decline |
| `/interstorm-retro` | Sprint retrospective from the record, with improvements turned into tasks |
| `/interstorm-feedback` | Turn page comments from the browser extension into tasks |
| `/interstorm-board` | Audit and set up task types, statuses, custom fields and views |
| `/interstorm-team` | See who can do what; add, re-role or remove project members |
| `/interstorm-automation <goal>` | Design and build event-driven automations (trigger → condition → action) |
| `/interstorm-setup` | Interactive MCP connection wizard |

For full setup options and command reference, see [docs/guides/install-skills.md](docs/guides/install-skills.md).

---

## Architecture

```
apps/web              React + TanStack Start + shadcn/ui — user interface
apps/mcp              @interstormpro/interstorm-mcp — MCP server for AI agent integration
services/api          Go + Gin — core business logic and REST API
services/realtime     Node.js + Socket.IO — real-time event fan-out
services/agent-runner Go — AI agent execution (Goose over ACP)
services/agent-server Docker image for the Goose sandbox agent-runner spawns per conversation
apps/e2e              Playwright — end-to-end test suite

PostgreSQL        Persistent store
Valkey            Cache + async event streams between services
```

See [docs/architecture/overview.md](docs/architecture/overview.md) for detail.

---

## Documentation

| Document | Description |
|:--|:--|
| [docs/architecture/overview.md](docs/architecture/overview.md) | High-level system architecture |
| [docs/guides/getting-started.md](docs/guides/getting-started.md) | Getting started (install, Docker, local dev) |
| [docs/guides/local-development.md](docs/guides/local-development.md) | Contributor dev environment setup |
| [docs/guides/mcp-server-setup.md](docs/guides/mcp-server-setup.md) | Connect AI agents via MCP |
| [docs/guides/install-skills.md](docs/guides/install-skills.md) | `/interstorm` skill for Claude Code — manage Interstorm PRO from your editor |
| [apps/extension/README.md](apps/extension/README.md) | Browser extension — comment on environment preview pages, turn comments into tasks |
| [docs/plugins/](docs/plugins/) | Plugin system: backend (WASM) and frontend |
| [deploy/README.md](deploy/README.md) | Full deployment reference |
| [CONTRIBUTING.md](CONTRIBUTING.md) | How to contribute |
| [SECURITY.md](SECURITY.md) | Security policy |

---

## Contributors

Thanks to everyone who has helped build Interstorm PRO. 💛

<a href="https://github.com/InterstormPRO/interstorm/graphs/contributors">
  <img src="https://contrib.rocks/image?repo=InterstormPRO/interstorm" alt="Interstorm PRO contributors" />
</a>

Want to see your face here? Read [CONTRIBUTING.md](CONTRIBUTING.md) and open a pull request.

---

## License

Distributed under the **Apache License 2.0**. See [LICENSE](LICENSE) for details.
