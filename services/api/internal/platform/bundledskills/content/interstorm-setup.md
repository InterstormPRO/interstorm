---
name: interstorm-setup
description: Configure the Interstorm PRO MCP server for use with Claude Code or Claude Desktop. Use when setting up Interstorm PRO for the first time, adding or editing the MCP server config, troubleshooting connectivity, or installing the Interstorm PRO skills globally. Walks the user through prerequisites, config file generation, verification, and optional global skill install.
compatibility: Requires Node.js 18+ and a running Interstorm PRO instance.
---

You are helping the user configure the Interstorm PRO MCP server for their Claude Code environment.

Walk the user through the setup interactively, step by step. Do not dump all instructions at once — confirm each step before proceeding.

---

## Setup flow

### Step 1 — Check prerequisites

Ask the user to confirm:
- [ ] Interstorm PRO is running (local: `http://localhost:8080`, or their hosted URL)
- [ ] Node.js 18+ is installed (`node --version`)
- [ ] They have an Interstorm PRO API key (Settings → API Keys inside Interstorm PRO UI)

If any prerequisite is missing, guide the user to resolve it before continuing.

### Step 2 — Identify the Claude Code config file

Ask which environment they want to configure:

**A. Claude Code (CLI) — project-level** (recommended for team projects)
→ Create or edit `.claude/mcp.json` in the project root.

**B. Claude Code (CLI) — global**
→ Run: `claude mcp add interstorm --env INTERSTORM_API_KEY=<key> --env INTERSTORM_API_URL=<url> -- npx -y @interstormpro/interstorm-mcp`

**C. Claude Desktop**
→ Edit the config file for your OS:
- **macOS**: `~/Library/Application Support/Claude/claude_desktop_config.json`
- **Windows**: `%APPDATA%\Claude\claude_desktop_config.json`
- **Linux**: `~/.config/Claude/claude_desktop_config.json`

### Step 3 — Generate the config snippet

Based on their choice, generate the exact config block. Example for option A (`.claude/mcp.json`):

```json
{
  "mcpServers": {
    "interstorm": {
      "command": "npx",
      "args": ["-y", "@interstormpro/interstorm-mcp"],
      "env": {
        "INTERSTORM_API_KEY": "<their-api-key>",
        "INTERSTORM_API_URL": "<their-interstorm-url>"
      }
    }
  }
}
```

Substitute the actual values the user provides. Remind them:
- **Never commit API keys to git.** Add `.claude/mcp.json` to `.gitignore` if it contains a key, or use environment variable substitution.

### Step 4 — Apply the config

For option A, write the `.claude/mcp.json` file directly (ask permission first).  
For options B and C, show the command/snippet and ask the user to apply it.

### Step 5 — Verify

Once configured, ask the user to restart Claude Code / Claude Desktop, then test with:

> "List my Interstorm PRO projects"

If Interstorm PRO tools appear and return results, setup is complete. If not, check:
1. JSON syntax is valid
2. API key is correct (no extra spaces)
3. Interstorm PRO API URL is reachable (`curl <INTERSTORM_API_URL>/api/v1/health`)
4. Node.js / npx is in PATH

### Step 6 — Install the Interstorm PRO skills globally (optional)

Offer to run the skill installer so `/interstorm` and related skills are always available — not just in Claude Code, but in Gemini CLI, Cursor, and any AGENTS.md-reading tool too. Pass through the `INTERSTORM_API_URL` / `INTERSTORM_API_KEY` already collected in Step 1 — the installer fetches skill content from that instance's own API (matching the exact version it's running) rather than GitHub, and `INTERSTORM_API_URL` is required for this unless the user is running from a local clone of the Interstorm PRO repo instead:

```bash
INTERSTORM_API_URL=<their-interstorm-url> INTERSTORM_API_KEY=<their-api-key> \
  curl -fsSL https://raw.githubusercontent.com/InterstormPRO/interstorm/master/scripts/install-interstorm-skills.sh | bash
```

Review the script before running it — `curl | bash` executes remote code directly. This also requires `jq` to be installed.

If the user has plugins enabled on their Interstorm PRO instance that contribute their own skills, no extra step is needed — the same `INTERSTORM_API_URL`/`INTERSTORM_API_KEY` above pulls those in automatically alongside Interstorm PRO's own bundled set.

---

## Environment variables reference

| Variable | Required | Description |
|---|---|---|
| `INTERSTORM_API_KEY` | Yes | API key from Interstorm PRO → Settings → API Keys |
| `INTERSTORM_API_URL` | No (default: `http://localhost:8080`) | Your Interstorm PRO instance URL |
