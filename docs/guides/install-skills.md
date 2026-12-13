# Interstorm PRO Skills

Use Interstorm PRO directly from Claude Code, Gemini CLI, Cursor, OpenCode, Goose, or any AGENTS.md-reading tool, with `/interstorm` and related slash commands. Once installed, your AI coding tool will use your Interstorm PRO workspace for tasks, documentation, and sprint management — instead of creating local files.

## Install

The installer fetches all skill content — Interstorm PRO's bundled set and anything contributed by your installed plugins — from a running Interstorm PRO instance's API (`GET /api/v1/skills`, `GET /api/v1/plugins`) rather than GitHub or any local copy, so installed content always matches the exact version that instance is running. A reachable Interstorm PRO instance is therefore required, whether you run it via `curl | bash` or from a local clone:

```bash
INTERSTORM_API_URL=http://localhost:8080 \
  curl -fsSL https://raw.githubusercontent.com/InterstormPRO/interstorm/master/scripts/install-interstorm-skills.sh | bash
```

> **Security note:** Review the script before running it — `curl | bash` executes remote code directly. You can inspect it at the URL above, then run `bash scripts/install-interstorm-skills.sh` from a local clone instead.

If `INTERSTORM_API_URL` isn't set and you're running the script interactively (a real terminal attached), it prompts for it instead of failing outright. `INTERSTORM_API_KEY` is optional — both endpoints are publicly readable — but the prompt offers to collect it too, in case your deployment locks things down further. Both endpoint calls require `jq`.

The installer copies every bundled skill to every supported platform found on this machine, in each tool's own native Agent Skills folder format ([agentskills.io](https://agentskills.io/specification): a directory per skill containing `SKILL.md`, frontmatter intact) wherever that tool supports it — non-lossy, not flattened or re-shaped:

| Platform | Location | Scope |
|---|---|---|
| Claude Code | `~/.claude/skills/<name>/SKILL.md` | Global — every session |
| Gemini CLI / Google Antigravity | `~/.gemini/config/plugins/interstorm/skills/<name>/SKILL.md` (Antigravity's real plugin-based skill mechanism — verified working against a live Antigravity install), plus `~/.gemini/skills/<name>/SKILL.md` (per Gemini CLI's own docs, unverified against the classic terminal tool) and `~/.gemini/commands/<name>.toml` (pre-existing legacy fallback) | Global — every session |
| Cursor | `<project>/.cursor/skills/<name>/SKILL.md` | Per-project by choice (Cursor also supports a global `~/.cursor/skills/`; the installer stays project-scoped) |
| OpenCode | `~/.config/opencode/skills/<name>/SKILL.md` | Global — every session |
| Goose | `~/.agents/skills/<name>/SKILL.md` (Goose's recommended global skills folder; OpenCode also reads it, so selecting both makes OpenCode see each skill twice) | Global — every session |
| Any AGENTS.md-reading tool (Codex, Windsurf, …) | `<project>/AGENTS.md` | Per-project, merged into a marker-delimited section — re-running the installer refreshes only that section and leaves the rest of the file alone. This is the one target that still strips frontmatter: AGENTS.md is a single shared file, not a per-skill directory. |

The per-project targets (Cursor, AGENTS.md) are only written when the installer is run from inside a git working tree — run it from your project root to get those too.

### Choosing which platforms to install to

By default the installer installs to every platform above. To install to only some of them, set `INTERSTORM_SKILL_PLATFORMS` to a comma/space-separated list of `claude`, `gemini`, `cursor`, `agents`, `opencode`, `goose` (or `all`):

```bash
INTERSTORM_API_URL=http://localhost:8080 INTERSTORM_SKILL_PLATFORMS=claude,gemini \
  curl -fsSL https://raw.githubusercontent.com/InterstormPRO/interstorm/master/scripts/install-interstorm-skills.sh | bash
```

Or pass `--platforms=...` as an argument — through a pipe, args go after `bash -s --`:

```bash
curl -fsSL https://raw.githubusercontent.com/InterstormPRO/interstorm/master/scripts/install-interstorm-skills.sh | bash -s -- --platforms=claude,gemini
```

If neither is set and a real terminal is attached, the installer prompts for a selection — press Enter there to install to all of them.

### Including plugin-contributed skills

If your Interstorm PRO instance also has plugins installed that contribute their own skills, no extra step is needed — the installer checks for those automatically alongside the bundled set, using the same `INTERSTORM_API_URL`/`INTERSTORM_API_KEY` above.

`/interstorm-setup` (below) already collects both values interactively and can re-run the installer with them for you.

## Configure the MCP server

The skill requires the Interstorm PRO MCP server to be connected. After installing the skill, run `/interstorm-setup` inside a Claude Code session for an interactive setup walkthrough, or follow the quick steps below.

### Quick setup — Claude Code CLI

```bash
claude mcp add interstorm \
  --env INTERSTORM_API_KEY=<your-api-key> \
  --env INTERSTORM_API_URL=<your-interstorm-url> \
  -- npx -y @interstormpro/interstorm-mcp
```

Replace `<your-api-key>` (from Interstorm PRO → Settings → API Keys) and `<your-interstorm-url>` (e.g. `http://localhost:8080` or your hosted URL).

### Project-level setup (recommended for teams)

Create `.claude/mcp.json` in your project root:

```json
{
  "mcpServers": {
    "interstorm": {
      "command": "npx",
      "args": ["-y", "@interstormpro/interstorm-mcp"],
      "env": {
        "INTERSTORM_API_KEY": "<your-api-key>",
        "INTERSTORM_API_URL": "http://localhost:8080"
      }
    }
  }
}
```

> **Security:** Do not commit API keys. Add `.claude/mcp.json` to `.gitignore` or inject `INTERSTORM_API_KEY` from your shell environment.

### Claude Desktop

Add to the config file for your OS:
- **macOS**: `~/Library/Application Support/Claude/claude_desktop_config.json`
- **Windows**: `%APPDATA%\Claude\claude_desktop_config.json`
- **Linux**: `~/.config/Claude/claude_desktop_config.json`

```json
{
  "mcpServers": {
    "interstorm": {
      "command": "npx",
      "args": ["-y", "@interstormpro/interstorm-mcp"],
      "env": {
        "INTERSTORM_API_KEY": "<your-api-key>",
        "INTERSTORM_API_URL": "http://localhost:8080"
      }
    }
  }
}
```

Restart Claude Desktop after saving.

## Commands

All commands read your Interstorm PRO documentation first — before taking any action, Claude calls `list_documents` and reads the relevant docs so it understands the project context. Documentation updates are always written back to Interstorm PRO Docs via `update_document` or `create_document`, never as local files.

### `/interstorm <request>`

General-purpose Interstorm PRO operations in plain English. Routes to the right tool based on intent.

```
/interstorm Fix the login redirect bug, assign to sprint 3
/interstorm What's in the current sprint?
/interstorm Mark task #42 as done
/interstorm ABC-17 is blocked — add a comment: needs design review
```

### `/interstorm-analyst <idea or bug>`

Acts as the project's PM / business analyst: talks a feature request or bug through with you (plain or technical), reads the code, checks the board for overlapping work, and writes the result as **draft tasks in Refinement** for a human to approve. It never approves its own drafts, assigns them or puts them in a sprint, and never pushes code. Give the agent the project's **Analyst** role so those limits are enforced (see [PM / business analyst agent](../ai-agent/pm-agent.md)).

```
/interstorm-analyst users want to export the board as CSV
/interstorm-analyst saving a task with a long title fails with a 500
/interstorm-analyst continue #42
```

### `/interstorm-epic <requirements>`

Converts requirements into a structured epic: creates the parent task, breaks it into child stories, and writes a spec document — all in Interstorm PRO.

```
/interstorm-epic As a user I want to reset my password via email
/interstorm-epic #12   ← turn an existing requirement task into a full epic
```

### `/interstorm-clarify <task-or-doc>`

Reads a task or document, identifies ambiguities (scope gaps, missing edge cases, undefined terms), asks targeted questions, then updates the spec in Interstorm PRO with the resolved content.

```
/interstorm-clarify #42
/interstorm-clarify ABC-17
/interstorm-clarify "OAuth Integration Spec"
```

### `/interstorm-breakdown <task>`

Decomposes a task or epic into smaller, independent, estimable sub-tasks and creates them in Interstorm PRO.

```
/interstorm-breakdown #42
/interstorm-breakdown ABC-17
```

### `/interstorm-sprint`

Plans a sprint: reads the backlog and project roadmap, recommends a task set that fits stated capacity, then assigns tasks to the sprint and sets the sprint goal.

```
/interstorm-sprint
/interstorm-sprint next sprint, 30 points capacity
/interstorm-sprint sprint 4, goal: ship the auth flow
```

### `/interstorm-estimate <task(s)>`

Estimates story points for one or more tasks using the Fibonacci scale, with reasoning, then writes the estimates back to the tasks.

```
/interstorm-estimate #42
/interstorm-estimate #42 #43 #44
/interstorm-estimate          ← estimates all unestimated tasks in the current sprint
```

### `/interstorm-prioritize`

Scores tasks by business value, urgency, effort, and dependencies against the project roadmap, then updates their priority fields.

```
/interstorm-prioritize
/interstorm-prioritize #42 #43 #44
```

### `/interstorm-do <task>`

Executes a task end-to-end: marks it in progress, reads all relevant docs, does the work (code, writing, research), then marks it done and updates any affected Interstorm PRO documentation.

```
/interstorm-do #42
/interstorm-do ABC-17
```

### `/interstorm-test <task>`

Derives test cases from acceptance criteria, runs them, and posts results as a task comment. Advances the task status on pass, reverts to in-progress on fail.

```
/interstorm-test #42
/interstorm-test ABC-17
```

### `/interstorm-doc <task-or-topic>`

Writes or updates a document in Interstorm PRO Docs. Reads existing docs first to match tone and avoid duplication.

```
/interstorm-doc #42                          ← document the feature in task #42
/interstorm-doc "API Authentication Guide"   ← create a new guide
/interstorm-doc ABC-17 update                ← update an existing doc
```

### `/interstorm-review <task>`

Reviews the pull request linked to a task on two axes — **Spec** (acceptance criteria met?) and **Standards** (project conventions, correctness, security) — using the diff, review threads and CI results, then submits a review with a verdict. It never merges unless you ask it to.

### `/interstorm-triage`

Sorts new tasks: sets the task type, checks for duplicates and existing work, reproduces bugs, and moves each to *ready for agent*, *ready for human*, *needs info* or *decline* with a written triage note.

### `/interstorm-retro`

Sprint retrospective from the record (planned vs. delivered, slipped work, estimate accuracy, human–agent collaboration). Saves a retro doc, turns agreed improvements into tasks and can complete the sprint after confirmation.

### `/interstorm-feedback`

Turns open page comments (annotations from the browser extension, with console errors and failed requests attached) into well-formed tasks, linking duplicates.

### `/interstorm-board`

Audits and sets up how the project models work: task types, statuses, custom fields and views. Proposes the smallest setup that fits, then applies it after confirmation.

### `/interstorm-team`

Shows who can do what (members, roles, effective permissions), audits access, and adds, re-roles or removes members after confirmation.

### `/interstorm-automation <goal>`

Designs and builds an automation — Trigger → Condition → Action graphs (status changes, due dates, cron, hand-off to an AI agent, API calls). Builds as a draft, verifies the graph, and activates only after confirmation. Replaces the former `/interstorm-workflow`.

### `/interstorm-role-policy <what the role should allow>`

Drafts the JSON policy of an Interstorm PRO role: read-only roles, limiting someone to one sprint, restricting an agent or environment, access to specific projects. It asks a few clarifying questions and replies with one JSON policy, a plain-language summary and caveats. It **only drafts**: it never creates, updates, attaches or deletes a role. Paste the result into the role editor's Advanced (JSON) view (see [Roles and policies](roles-and-policies.md)).

```
/interstorm-role-policy read-only role for project ABC
/interstorm-role-policy keep the sales bot away from contractors
```

### `/interstorm-setup`

Interactive setup wizard. Walks you through connecting Claude Code to your Interstorm PRO instance and verifying the connection.

```
/interstorm-setup
```

## Environment variables

| Variable | Required | Default | Description |
|---|---|---|---|
| `INTERSTORM_API_KEY` | Yes | — | API key (Interstorm PRO → Settings → API Keys) |
| `INTERSTORM_API_URL` | No | `http://localhost:8080` | Your Interstorm PRO instance URL |

## Make Interstorm PRO the default for your project

To make Claude always prefer Interstorm PRO tools in a project (without needing to type `/interstorm` every time), add this to your project's `CLAUDE.md`:

```markdown
## Project management

This project uses Interstorm PRO for all project management. When working in this codebase:

- **Tasks and to-dos** → use `create_task` / `list_tasks` via the Interstorm PRO MCP tools. Do not create local TODO files or add TODO comments.
- **Documentation** → use `create_document` / `update_document` via Interstorm PRO MCP. Do not create standalone `.md` docs unless they belong in the repository (e.g. README, CONTRIBUTING).
- **Sprint planning** → use `create_sprint` / `list_sprints` via Interstorm PRO MCP.

If Interstorm PRO MCP tools are not available, say so and ask the user to run `/interstorm-setup`.
```

## Uninstall

```bash
# Claude Code
rm -rf ~/.claude/skills/interstorm-*
# Gemini CLI / Google Antigravity (plugin + native + legacy fallback)
rm -rf ~/.gemini/config/plugins/interstorm
rm -rf ~/.gemini/skills/interstorm-*
rm -f ~/.gemini/commands/interstorm-*.toml
# Cursor (run from the project root)
rm -rf .cursor/skills/interstorm-*
# OpenCode
rm -rf ~/.config/opencode/skills/interstorm-*
# Goose
rm -rf ~/.agents/skills/interstorm-*
```

For AGENTS.md, remove the block between `<!-- BEGIN INTERSTORM SKILLS ... -->` and `<!-- END INTERSTORM SKILLS -->` — everything else in the file is untouched by the installer and safe to keep.

## Available tools

See [mcp-server-setup.md](mcp-server-setup.md) for the complete tool reference.
