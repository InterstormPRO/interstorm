# AI Agent — Default Skill Set

> **How `services/agent-runner` gets these skills today**: at the start of each
> `llm`-type conversation it fetches `GET /api/v1/skills?target=agent` (Interstorm PRO's
> bundled skills plus those of enabled plugins, with the `interstorm` router rows
> plugins declare — cached for 30 seconds, last good copy served if a refresh
> fails; see `internal/bundledskills`), prepends them to the agent's own
> `agent_skills` rows, and writes them to the sandbox as skills. **Remaining
> gaps:** `agent-runner` has no equivalent of the fixed per-trigger-type skills
> described below — `internal/executor/prompt.go`'s `buildInitialMessage` adds
> only an "Action type: …" line plus trigger IDs — and no trigger-based
> (keyword-activated) skill selection, so every skill reaches the sandbox
> unconditionally.

Every agent is *meant* to automatically get Interstorm PRO's default skill set, in addition to whatever skills the user configures for that agent (`agent_skills` table, edited from the agent's Skills tab) and whatever skills are contributed by enabled plugins (see [skills-plugin-system.md](../plugins/skills-plugin-system.md)). Neither `ai-agent` nor `agent-runner` has a local skills directory of its own — all default skill content lives as embedded Markdown in `services/api/internal/platform/bundledskills/content/` and is served over `GET /api/v1/skills?target=agent`. This endpoint, and the merge-at-conversation-start behavior described below, are unchanged by the migration — they're `services/api`'s own responsibility either way; `agent-runner` calls this endpoint at the start of each conversation (see the notice above).

The same `bundledskills` package also serves a second flavor — `GET /api/v1/skills` (default, `target=cli` or omitted) — consumed by `scripts/install-interstorm-skills.sh` for Claude Code/Gemini CLI/Cursor/AGENTS.md installs and by ACP-bridge agents. Each skill is authored **once** as `content/<name>.md` (the cli-flavor content); `List()` derives the agent-flavor variant mechanically by condition: a `compatibility: …` frontmatter line becomes a `triggers: […]` one, and a "if Interstorm PRO MCP is not connected" fallback section (irrelevant to a conversation that's always connected) is dropped. Only two skills have a `content/<name>.agent.md`, hand-authoring a separate agent-flavor body, because their *content* genuinely differs — `interstorm` (the agent flavor is meant to use an `invoke_skill`-style tool for routing; the cli flavor suggests slash commands, since external CLIs have no equivalent tool) and `interstorm-do` (the agent flavor adds a clone/push/PR section, since the sandboxed agent has no local git checkout the way an external CLI session already does) — plus `interstorm-setup`, which is `CLIOnly` (the in-product agent's MCP server is always auto-configured, so there's nothing to set up). See that file's package doc comment for the exact rule.

## Two formats, two behaviors

- **`interstorm.md`** — a plain Markdown file (not named `SKILL.md`), Interstorm PRO's baseline operating procedure. It has no `triggers:` frontmatter, so it's meant to be treated as *legacy format with `trigger=None`*: its full content always injected into every conversation's system prompt, regardless of how the agent was invoked. It routes to the specialized skills below and includes a task-status → skill routing table (e.g. in-progress → `interstorm-do`, in-review → `interstorm-test`) so the model picks the right one once it reads the task via the Interstorm PRO MCP tool.
- **`interstorm-do/`, `interstorm-clarify/`, `interstorm-breakdown/`, `interstorm-doc/`, `interstorm-epic/`, `interstorm-estimate/`, `interstorm-prioritize/`, `interstorm-role-policy/`, `interstorm-analyst/`, `interstorm-sprint/`, `interstorm-test/`, `interstorm-automation/`, `interstorm-review/`, `interstorm-triage/`, `interstorm-retro/`, `interstorm-feedback/`, `interstorm-board/`, `interstorm-team/`, `data-analyst/`, `db-navigator/`, `interstorm-sites/`** — each a `<name>/SKILL.md` directory (the AgentSkills standard). These are meant to be *model-selectable*: listed by name and description in `<available_skills>`, full content read on demand (progressive disclosure), auto-injected on typing e.g. `/interstorm-do #42` via each one's `triggers: ["/<name>"]`. `services/agent-runner` has no equivalent to trigger-based (keyword-activated) skill selection at all yet — see `agent.Skill`'s doc comment in the Go source — so even an agent with these skills explicitly attached would get every enabled one injected unconditionally on every turn, not selected on demand.

`interstorm-role-policy` helps a user *draft* the JSON policy of a role (see [Roles and policies](../guides/roles-and-policies.md)): it clarifies who/what/where, then outputs one JSON policy plus a plain-language summary for the user to paste into the role editor's Advanced (JSON) view. It is draft-only by design and its content forbids creating, updating, attaching or deleting a role or claiming it did. It embeds the built-in action list, resource forms, condition keys and scope rules; a bundled-skills test checks every action and JSON example in it against the real IAM registry and validator, so adding an action to `iam.BuiltinActions()` requires listing it in the skill. It has only a cli-flavor file (agent flavor derived) and is routed to from the `interstorm` skill.

`interstorm-analyst` is the PM / business-analyst workflow: it runs feature and bug intake in chat (references, fit check, confirmed examples; repro steps, evidence and a code check), searches the board for overlap, and writes drafts only in a refinement-category status — editing a matching draft directly, or creating a linked `Addendum to #N` draft when the match is past Refinement. It never commits, pushes or approves. The guarantees come from the project **Analyst** role, not the skill; see [pm-agent.md](pm-agent.md).

`interstorm-setup` (used to wire the Interstorm PRO MCP server into a Claude Code session) is intentionally **not** ported to the agent flavor — the in-product agent always has its MCP server auto-configured, so there's nothing to set up.

`artifact-builder` is the "plan → build → check → attach" instruction for turning a request into a real file: number the steps, build the file with the sandbox's Python libraries, read the result back, then attach it to the conversation (or let the runner collect it). Its first section names the two ways to the same file — a deliverable that needs no computation goes straight through the `create_document` / `create_spreadsheet` / `create_presentation` MCP tools, while content that has to be computed or drawn first is built in the sandbox — and it forbids answering either with an Interstorm PRO page (`write_doc`). The skill itself stays `AgentOnly` like `self-verify`, because the procedure it describes is the sandbox one: `services/agent-runner` drops it from a plain chat turn's bundled set and keeps it for an escalated (Code Interpreter) turn and for every `llm` agent's own conversation. A plain chat turn needs no skill to get a file — the office tools are MCP tools, offered to it like any other. `executor/hints.go` points at the skill only when it is in the turn's set. See [chat-agent.md](chat-agent.md#artifacts) and [chat-tab.md](../product/chat-tab.md#artifacts).

The two `AgentOnly` skills (`self-verify`, `artifact-builder`) are also the reason the catalog distinguishes "agent flavor" from "CLI flavor": the CLI list never offers them, and an escalated turn gets them prepended to both the chat agent's and the twin's skill sets.

`data-analyst` and `db-navigator` are phase 5's data-connector skills, served in both flavors because an external CLI reaches the same read-only tools through the Interstorm PRO MCP server. `data-analyst` is the analyst procedure for `sql_*` / `onec_*`: call both `*_list_connections` tools first, discover the schema before querying (`sql_list_tables` → `sql_table_schema`, `onec_list_entities`), keep one read-only statement per call, treat a capped or truncated answer as a slice, compare periods on the same calendar window and the same query shape, answer with the number first and a table of at most 15 rows under it, and offer a chart — a mermaid sketch or an `artifact-builder` file, since the chat has no recharts widget — only for a time series or a wide comparison. `db-navigator` is the text glossary it defers to for 1C: the `Catalog_` / `Document_` / `InformationRegister_` / `AccumulationRegister_` / `Constant_` prefix map, the typical entity sets of a Russian configuration (номенклатура, контрагенты, заказы, реализации, регистры), the field glossary (`Ref_Key` versus `Description`, `DeletionMark`, `IsFolder`, `Period`, `Recorder`, `Posted`), and the rule that standard OData exposes register records rather than 1C's balance/turnover tables, so a balance is a computed sum. Both are routed to from the `interstorm` router, and the connections they talk to are bound to the agent in its settings, not through the skill list.

`interstorm-sites` is the Astro Sites instruction for the `create_site` / `duplicate_site` / `generate_site_image` / `commit_site` tools. It fixes where a site's files live (the site's own static environment, `/home/interstorm/workspaces/<slug>`), states that the Git repository rather than the workspace is what publishes, tells the agent to branch a variant with `duplicate_site` instead of rebuilding it (the copy keeps the files and the starter, not the original's domain, auto-deploy or lead intake), requires a picture to be referenced only by the url `generate_site_image` returned, and carries the design rules (type scale, one accent used sparingly, section rhythm, no reflexive card row, AA contrast, focus and hover states, mobile as the base case) whose absence is what makes a generated page read as a template. Both flavors: an external CLI reaches the same four tools through the Interstorm PRO MCP server.

## Action-type context, not free-text prompts

The old per-agent `task_trigger_prompt` / `doc_comment_trigger_prompt` / `chat_trigger_prompt` / `description_write_trigger_prompt` columns are gone. `services/ai-agent` replaced them with fixed constants in `trigger_skills.py`, appended as an always-active skill named `interstorm-trigger-task-assigned` / `interstorm-trigger-doc-comment` / `interstorm-trigger-chat` / `interstorm-trigger-description-write` depending on the trigger type — deterministic scaffolding for the current conversation, not something users, plugins, or the model could edit or discover on its own. `services/agent-runner` has no equivalent: `internal/executor/prompt.go`'s `buildInitialMessage` appends only a plain "Action type: …" line (task assignment vs. comment vs. chat vs. description-write) plus whatever trigger IDs are present, with no per-trigger-type skill content injected.

The reserved-name mechanism this relied on is still live and enforced in `services/api` regardless: the API rejects any user-created skill or plugin-declared skill using one of the four `interstorm-trigger-*` names (`agentdom.ReservedSkillNames` in `internal/domain/agent`, checked from both `agent_service.go`'s skill validation and the `plugin` domain's manifest validation) — so a future port of this mechanism to `agent-runner` has that name collision already guarded against at the API layer.

## Adding or changing a default skill

Each skill is a Markdown file in `services/api/internal/platform/bundledskills/content/`, embedded into the binary with `go:embed`. Edit `content/<name>.md` (the cli-flavor body); `List()` derives the agent-flavor variant automatically, so most skills need nothing else. To add a skill, write `content/<name>.md` and add one line to `skillEntries` in `catalog.go`. Only add `content/<name>.agent.md` (and set `AgentVariant`, plus `AgentPath` for the one legacy-format exception) when a skill's content genuinely needs to differ by agent type — today `interstorm` and `interstorm-do`. A missing file panics at init and is caught by the package tests.

This requires only a `services/api` rebuild/redeploy to take effect for the `target=cli`/`install-interstorm-skills.sh` and ACP-bridge paths — those fetch this content live over HTTP. For `llm`-type agents run through `services/agent-runner` it takes effect on a conversation started after the runner's 30-second skill cache expires.

For a plugin author wanting to contribute a skill instead of editing this bundled set, see [skills-plugin-system.md](../plugins/skills-plugin-system.md).

## Engineering practices and Interstorm-feature skills

The skill set follows [mattpocock/skills](https://github.com/mattpocock/skills/tree/main/skills/engineering): small, single-purpose skills that interview before building, work in thin vertical slices, and leave a written record. Two layers:

**Practices inside existing skills.** `interstorm-do` builds code test-first in vertical slices, diagnoses non-obvious bugs feedback-loop-first (reproduce, ranked hypotheses, regression test) and opens PRs with a summary / evidence / risk body; `interstorm-breakdown` favors tracer-bullet slices and records order as real `blocks` task links; `interstorm-clarify` asks one recommended-answer question at a time, verifies before asking, records glossary terms and decisions in docs and writes agent-ready briefs; `interstorm-test` records exact reproductions.

**Skills built on Interstorm PRO's own features.**

| Skill | Interstorm PRO feature | Engineering analogue |
|---|---|---|
| `interstorm-review` | linked change requests, review threads, CI checks | code-review, pr |
| `interstorm-triage` | task types, statuses, links, search | triage |
| `interstorm-retro` | sprints, activities, docs, estimates | retro |
| `interstorm-feedback` | page comments (annotations) from the browser extension | triage of reported issues |
| `interstorm-board` | task types, statuses, custom fields, views | setup |
| `interstorm-team` | project members, roles, permissions | — |
| `interstorm-automation` | automations (Trigger → Condition → Action graphs) | — |
| `interstorm-sites` | Sites (the site's Astro workspace, its image library, `commit_site`) | — |

`interstorm-automation` **replaces `interstorm-workflow`**, which described the removed workflow-node tools (`get_workflow` / `create_workflow`); the MCP server now exposes `get/create/update/delete_automation`. Machines that ran the installer earlier keep a stale `interstorm-workflow` directory until they remove it (`rm -rf ~/.claude/skills/interstorm-workflow`).

`TestList_EngineeringPractices` and `TestList_InterstormFeatureSkills` guard all of this.

## Plugin skills in the `interstorm` router

`GET /api/v1/skills` (both flavors) also serves skills from enabled plugins and adds each plugin's declared `routes` as rows of the `interstorm` router's "Route to a specialized skill" table, via a marker line in `content/interstorm.md` / `content/interstorm.agent.md` (`bundledskills.ListWithRoutes`). With no plugin routes the marker disappears and the router is unchanged, so the router never names a plugin skill that is not installed. See [skills-plugin-system.md](../plugins/skills-plugin-system.md) for the manifest field.
