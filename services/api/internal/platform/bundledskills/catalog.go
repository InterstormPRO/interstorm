package bundledskills

import (
	"embed"
	"fmt"
)

//go:embed content/*.md
var contentFS embed.FS

// skillEntry is one bundled skill. Its Markdown lives in content/; see the
// package doc comment for the file naming rules.
type skillEntry struct {
	Name string
	// AgentVariant means content/<name>.agent.md exists and is used verbatim
	// as the agent flavor instead of deriveAgentContent's output.
	AgentVariant bool
	// AgentPath overrides the default "<name>/SKILL.md" agent-flavor path.
	// Needed only for the one legacy bare-file exception, paca.md.
	AgentPath string
	// CLIOnly means this skill has no agent-flavor equivalent at all.
	CLIOnly bool
	// AgentOnly means this skill has no cli-flavor equivalent at all — the
	// mirror of CLIOnly, for scaffolding that only makes sense where Paca
	// owns the execution environment. Today `self-verify` (whose whole
	// instruction is "run your own check with the sandbox's tools") and
	// `artifact-builder` (build the deliverable file in that sandbox):
	// a Claude Code / Cursor install has no Paca-managed sandbox to point
	// at, and Paca's chat agent only gets them while a conversation is
	// escalated into one (see services/agent-runner's
	// handler.escalationConfig). Their content/<name>.md files are still
	// required — they are the single source both flavors would derive from
	// if a cli variant is ever wanted — but the cli flavor never serves
	// them.
	AgentOnly bool

	cliContent   string
	variantAgent string
}

func (e skillEntry) agentPath() string {
	if e.AgentPath != "" {
		return e.AgentPath
	}
	return e.Name + "/SKILL.md"
}

func (e skillEntry) agentContent() string {
	if e.AgentVariant {
		return e.variantAgent
	}
	return deriveAgentContent(e.Name, e.cliContent)
}

// skillEntries is the bundled catalog. Order is irrelevant: List sorts.
var skillEntries = loadEntries([]skillEntry{
	{Name: "paca", AgentVariant: true, AgentPath: "paca.md"},
	{Name: "paca-analyst"},
	{Name: "paca-automation"},
	{Name: "paca-board"},
	{Name: "paca-breakdown"},
	{Name: "paca-clarify"},
	{Name: "paca-do", AgentVariant: true},
	{Name: "paca-doc"},
	{Name: "paca-epic"},
	{Name: "paca-estimate"},
	{Name: "paca-feedback"},
	{Name: "paca-mail-triage"},
	{Name: "paca-prioritize"},
	{Name: "paca-retro"},
	{Name: "paca-review"},
	{Name: "paca-role-policy"},
	{Name: "paca-setup", CLIOnly: true},
	{Name: "paca-sprint"},
	{Name: "paca-team"},
	{Name: "paca-test"},
	{Name: "paca-triage"},
	// Code Interpreter's bundled self-check instruction — see AgentOnly's
	// own doc comment. Auto-applied by agent-runner to an escalated
	// conversation's sandbox, and droppable per chat agent via
	// agents.self_verify_enabled (migration 000097_chat_mode.sql).
	{Name: "self-verify", AgentOnly: true},
	// Phase 4.8's artifact workflow: plan the steps, build the file with the
	// sandbox's Python libraries, read it back to check it, leave it for the
	// runner to attach. AgentOnly for the same reason as self-verify — there
	// is no file to build without a sandbox Paca owns.
	{Name: "artifact-builder", AgentOnly: true},
	// Phase 5's data connectors: the analyst instruction for the sql_*/
	// onec_* read-only tools, and the 1C entity glossary it refers to.
	// Both flavors — a Claude Code install reaches the same tools through
	// the Paca MCP server.
	{Name: "data-analyst"},
	{Name: "db-navigator"},
})

// loadEntries reads each entry's embedded Markdown. A missing file is a
// build-time authoring mistake, so it panics at init rather than shipping a
// skill with empty content.
func loadEntries(entries []skillEntry) []skillEntry {
	read := func(name string) string {
		b, err := contentFS.ReadFile("content/" + name)
		if err != nil {
			panic(fmt.Sprintf("bundledskills: %v", err))
		}
		return string(b)
	}
	for i := range entries {
		entries[i].cliContent = read(entries[i].Name + ".md")
		if entries[i].AgentVariant {
			entries[i].variantAgent = read(entries[i].Name + ".agent.md")
		}
	}
	return entries
}
