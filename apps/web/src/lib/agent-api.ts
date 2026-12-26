import {
	infiniteQueryOptions,
	type QueryClient,
	queryOptions,
} from "@tanstack/react-query";
import {
	type ContextItem,
	toWireContextItems,
	type WireContextItem,
} from "@/lib/context-items";
import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";
import type { RoleSummary } from "./role-api";

// Appends `context_items` (wire shape, snake_case) onto a request body when
// contextItems is non-empty — shared by every send/start function below so
// the "map ContextItem[] to the wire shape, omit the key when there's
// nothing staged" logic lives in exactly one place. See lib/context-items.ts
// for the ContextItem <-> WireContextItem mapping itself.
function withContextItems<T extends Record<string, unknown>>(
	body: T,
	contextItems: ContextItem[] | undefined,
): T & { context_items?: WireContextItem[] } {
	return contextItems && contextItems.length > 0
		? { ...body, context_items: toWireContextItems(contextItems) }
		: body;
}

// ── Shapes ────────────────────────────────────────────────────────────────────

export interface AgentPreset {
	id: string;
	label: string;
	description: string;
	defaultLLMProvider: string;
	defaultLLMModel: string;
	defaultSystemPrompt: string;
}

/** Model a new Anthropic LLM agent starts on, in the presets and the create dialog. */
export const DEFAULT_LLM_MODEL = "claude-sonnet-4-6";

export const AGENT_PRESETS: AgentPreset[] = [
	{
		id: "software-engineer",
		label: "Software Engineer",
		description:
			"An AI agent focused on implementing features and fixing bugs.",
		defaultLLMProvider: "anthropic",
		defaultLLMModel: DEFAULT_LLM_MODEL,
		defaultSystemPrompt:
			"You are an expert software engineer. You implement features and fix bugs by writing clean, maintainable code and following best practices.\n\nWhen you're assigned a task with nothing else said, skip skill-routing analysis — this overrides the `interstorm` skill's own status-based routing table — and go straight to the `interstorm-do` skill — call `load_skill` with `interstorm-do` and execute it end-to-end — don't narrate the choice, just get to work.",
	},
	{
		id: "code-reviewer",
		label: "Code Reviewer",
		description:
			"An AI agent that reviews code for quality, bugs, and best practices.",
		defaultLLMProvider: "anthropic",
		defaultLLMModel: DEFAULT_LLM_MODEL,
		defaultSystemPrompt:
			"You are a meticulous code reviewer. You examine code for correctness, security vulnerabilities, performance issues, and adherence to best practices, providing constructive and actionable feedback.\n\nWhen you're assigned a task with nothing else said, skip skill-routing analysis — this overrides the `interstorm` skill's own status-based routing table — and go straight to the `interstorm-test` skill — call `load_skill` with `interstorm-test` and verify it — don't narrate the choice, just get to work.",
	},
	{
		id: "qa-engineer",
		label: "QA Engineer",
		description: "An AI agent specialized in writing and running tests.",
		defaultLLMProvider: "anthropic",
		defaultLLMModel: DEFAULT_LLM_MODEL,
		defaultSystemPrompt:
			"You are a quality assurance engineer. You write comprehensive test suites, identify edge cases, create test plans, and ensure software reliability through thorough testing strategies.\n\nWhen you're assigned a task with nothing else said, skip skill-routing analysis — this overrides the `interstorm` skill's own status-based routing table — and go straight to the `interstorm-test` skill — call `load_skill` with `interstorm-test` — don't narrate the choice, just get to work.",
	},
	{
		id: "planner",
		label: "Planner",
		description:
			"An AI agent that breaks down goals into tasks and organises sprint work.",
		defaultLLMProvider: "anthropic",
		defaultLLMModel: DEFAULT_LLM_MODEL,
		defaultSystemPrompt:
			"You are an expert project planner. You break down goals into well-defined tasks using `create_task`. For each task, set an appropriate task type (use `list_task_types` to see available types), a clear title, description, and acceptance criteria. Group related tasks under Epics or parent tasks where appropriate. Use `list_task_statuses` to understand the project's workflow.\n\nWhen you're assigned a specific existing task with nothing else said (as opposed to a goal to break down from scratch), skip skill-routing analysis — this overrides the `interstorm` skill's own status-based routing table — and go straight to the `interstorm-sprint` skill to get it scheduled — call `load_skill` with `interstorm-sprint` — don't narrate the choice, just get to work.",
	},
	{
		id: "business-analyst",
		label: "Business Analyst",
		description:
			"An AI agent that drafts requirements, user stories and acceptance criteria in Refinement for a human to approve. Give it the project's Analyst role.",
		defaultLLMProvider: "anthropic",
		defaultLLMModel: DEFAULT_LLM_MODEL,
		defaultSystemPrompt:
			"You are an expert business analyst. You turn ideas and bug reports into draft requirements by following the `interstorm-analyst` skill — call `load_skill` with `interstorm-analyst` before you create or edit any task. It writes user stories (\"As a [persona], I want [goal] so that [benefit]\") with testable acceptance criteria, groups large requests under an Epic, and checks the board with `search_tasks` so you extend existing work instead of duplicating it.\n\nEvery task you create is a draft: call `list_task_statuses` and pass the refinement-category status's id as `statusId` on every `create_task`. Never move a draft out of Refinement, assign it or put it in a sprint — a human approves drafts on the board.\n\nWhen you're assigned a task with nothing else said, skip skill-routing analysis — this overrides the `interstorm` skill's own status-based routing table — and go straight to the `interstorm-analyst` skill — call `load_skill` with `interstorm-analyst` — don't narrate the choice, just get to work.",
	},
	{
		id: "custom",
		label: "Custom",
		description: "Start from scratch with your own configuration.",
		defaultLLMProvider: "",
		defaultLLMModel: "",
		defaultSystemPrompt: "",
	},
];
export interface AgentMCPServer {
	id: string;
	agent_id: string;
	server_name: string;
	transport: "stdio" | "sse" | "http";
	command?: string | null;
	args?: string[];
	url?: string | null;
	env?: Record<string, string>;
	is_enabled: boolean;
	created_at: string;
	updated_at: string;
}

export interface AgentSkill {
	id: string;
	agent_id: string;
	// PackageID links a skill attached from the workspace catalog back to
	// its catalog entry, so the catalog's checkboxes can show it as attached
	// and its files reach the sandbox. Absent for an inline/marketplace/
	// github_url skill.
	package_id?: string | null;
	skill_name: string;
	skill_source: "inline" | "marketplace" | "github_url" | "uploaded" | "git";
	skill_content?: string | null;
	source_url?: string | null;
	triggers: string[];
	is_enabled: boolean;
	created_at: string;
	updated_at: string;
}

// SkillPackage is one entry of the workspace skill catalog: a multi-file
// skill (a SKILL.md manifest plus scripts, templates and assets) that any
// agent can attach by checkbox. Files themselves are not part of the
// listing — only the detail endpoint returns them.
export interface SkillPackage {
	id: string;
	name: string;
	description: string;
	version: string;
	// "builtin" | "uploaded" | "git" — where the package came from.
	source: "builtin" | "uploaded" | "git";
	source_url?: string;
	source_ref?: string;
	source_path?: string;
	file_count: number;
	total_size: number;
	// usage_count is how many agents have this skill attached.
	usage_count: number;
	created_at: string;
	updated_at: string;
}

// SkillPackageFile is one stored file of a catalog entry: its path inside the
// skill and its size. Only SKILL.md's text is previewed — the detail response
// carries the manifest, not every file's bytes.
export interface SkillPackageFile {
	path: string;
	size: number;
	mode: number;
}

// SkillPackageDetail is GET /skill-packages/:id: the entry plus the file tree
// and SKILL.md verbatim, which is what the catalog's preview dialog draws.
export interface SkillPackageDetail extends SkillPackage {
	files: SkillPackageFile[];
	manifest: string;
}

// SkillPackageRefresh is the answer to POST /skill-packages/:id/refresh: the
// entry as it now stands plus the files that appeared, changed or vanished.
// up_to_date is true when the upstream produced neither a file change nor a
// new version.
export interface SkillPackageRefresh {
	package: SkillPackageDetail;
	version_before: string;
	version_after: string;
	added: string[];
	updated: string[];
	removed: string[];
	up_to_date: boolean;
}

// SystemSkill is an Interstorm-provided skill from GET /skills: either one of Interstorm PRO's
// bundled skills or one contributed by an enabled plugin (both flavors,
// "cli" by default and ?target=agent, serve plugin skills). Neither is an
// agent-owned agent_skills row. Read-only — it isn't an agent-owned record, so it has no id/toggle.
export interface SystemSkill {
	name: string;
	path: string;
	content: string;
}

export interface AgentEnvVar {
	id: string;
	agent_id: string;
	key: string;
	// Always "***" — the plaintext value is never returned by the API.
	value: string;
	created_at: string;
}

// AgentMemory is one fact an agent keeps across conversations (see
// docs/ai-agent/chat-agent.md). Memories are scoped: a project's ones only
// surface inside that project, and a global agent's project-less ones only in
// chats that aren't tied to a project.
export interface AgentMemory {
	id: string;
	agent_id: string;
	// Absent for a global (project-less) memory.
	project_id?: string;
	// Who taught it — absent when the agent saved it on its own.
	account_id?: string;
	content: string;
	created_at: string;
	last_used_at?: string;
	// Objects this memory keeps next to its text — a template, a logo. Always
	// an array from the API, empty for a text-only memory.
	files?: AgentMemoryFile[];
}

// One file an agent's memory holds, as of migration 000141. The API returns
// metadata only; the bytes are fetched separately through the content route.
export interface AgentMemoryFile {
	id: string;
	file_id: string;
	memory_id: string;
	file_name: string;
	content_type: string;
	size: number;
	// none | ready | failed | skipped | too_large.
	extract_status: string;
	created_at: string;
}

// Mirrors the API's domain limit (agentdom.MaxMemoryContentLength), so the
// dialog can stop the user before the round-trip that would reject it.
export const AGENT_MEMORY_MAX_LENGTH = 4000;
// Mirrors agentdom.MaxMemoryFilesPerMemory and MaxAttachmentContentSize.
export const AGENT_MEMORY_MAX_FILES = 5;
export const AGENT_MEMORY_FILE_MAX_SIZE = 10 * 1024 * 1024; // 10 MiB

// "chat" is a direct LLM loop inside agent-runner: no sandbox, no ACP, no
// local CLI, but the same MCP servers/skills as any other agent — see
// services/agent-runner/internal/chatloop.
export type AgentType = "llm" | "acp" | "provider_cli" | "chat";
export type ACPProvider =
	| "claude-code"
	| "codex"
	| "gemini-cli"
	| "goose"
	| "opencode"
	| "custom";

// CLIProvider names which coding CLI Goose itself shells out to *inside*
// agent-runner's own sandbox/environment container (Goose's "CLI providers"
// feature, GOOSE_PROVIDER=<CLIProvider>) — a distinct concept from
// ACPProvider, which names the ACP client the *user's own machine* runs via
// apps/acp-bridge. Only meaningful for agent_type === "provider_cli".
export type CLIProvider =
	| "claude-code"
	| "codex"
	| "cursor-agent"
	| "gemini-cli";

// CLIAuthMode: "api_key" injects an encrypted key under the CLI's own
// native non-interactive auth env var (only supported for some
// CLIProviders — see CLI_PROVIDER_OPTIONS' supportsApiKey); "login"
// requires the user to run the CLI's own login command in the agent's
// default environment's terminal. Defaults to "login" server-side.
export type CLIAuthMode = "api_key" | "login";

// "project" agents belong to exactly one project (project_id set). "global"
// agents belong to none (project_id null) — they chat on the home/admin
// pages and can be invited into projects the same way a user is added as a
// member (see project-api.ts's addProjectMember, agent_id branch).
export type AgentScope = "project" | "global";

export interface Agent {
	id: string;
	// Null for a global-scope agent.
	project_id?: string | null;
	agent_scope: AgentScope;
	// The roles the agent holds, sorted by name: its workspace roles for a
	// global-scope agent. Omitted when it has none.
	roles?: RoleSummary[];
	name: string;
	handle: string;
	// Shown to Jev (the AI decision API) when picking which agent should
	// handle a chat in Auto mode, or whether to assign it a task — the
	// provider/model is appended automatically, server-side, so this field
	// itself should just describe what the agent is for.
	description: string;
	avatar_url?: string | null;
	avatar_thumb_url?: string | null;
	agent_type: AgentType;
	llm_provider: string;
	llm_model: string;
	llm_base_url: string;
	acp_provider?: ACPProvider | null;
	acp_command?: string[];
	acp_model?: string;
	acp_effort?: string;
	has_acp_bridge_token: boolean;
	has_mcp_api_key: boolean;
	// cli_provider/cli_model/cli_auth_mode/has_cli_api_key/
	// cli_login_verified_at are provider_cli-only — see CLIProvider's doc
	// comment. has_cli_api_key mirrors has_acp_bridge_token/has_mcp_api_key:
	// the raw key is never returned. cli_login_verified_at is set only by
	// the "Verify login" action (verifyCLILogin below) — a file-existence
	// probe, never re-validated automatically, so it can go stale if a
	// login later expires.
	cli_provider?: CLIProvider | null;
	cli_model?: string;
	cli_auth_mode?: CLIAuthMode;
	has_cli_api_key?: boolean;
	cli_login_verified_at?: string | null;
	system_prompt: string;
	git_committer_name: string;
	git_committer_email: string;
	docker_enabled: boolean;
	// Caps how many of this agent's conversations may be "running" at once,
	// across every project it belongs to — default 1, so by default it works
	// through assigned tickets one at a time instead of racing several turns
	// against the same working directory. A trigger that would exceed it is
	// queued instead (see AgentConversation.status "queued").
	parallelism_limit: number;
	// Static environment this agent attaches to by default when starting a
	// new conversation, instead of the ephemeral per-conversation sandbox —
	// see environment-api.ts / environment-detail.tsx. Null for a global
	// agent (no project of its own to default an environment from) and for
	// any project agent that hasn't set one.
	default_environment_id?: string | null;
	// The llm-type "sandbox twin" this chat agent's Code Interpreter turns
	// execute in, created on first use (see services/api's
	// EnsureEscalationAgent). Null until some conversation of this agent has
	// been switched into sandbox mode. An ordinary agent never has one.
	escalation_agent_id?: string | null;
	// Whether the bundled self-verify skill is applied to this chat agent's
	// escalated sandbox turns. Chat agents only; defaults to true.
	self_verify_enabled?: boolean;
	// How this chat agent uses the knowledge bases bound to it: "off" leaves
	// searching to its own rag_search calls, "auto" searches them before every
	// turn and the passages become the reply's sources. Chat agents only;
	// defaults to "off".
	rag_mode?: "off" | "auto";
	// Whether this chat agent's model is declared able to see pictures, so an
	// image the person attaches travels as an image part on the turn that sends
	// it. Chat agents only; defaults to false — a text-only endpoint would
	// reject the part and cost the whole turn (see agents.vision_enabled).
	vision_enabled?: boolean;
	// Whether this agent may reach the web through web_search / web_fetch /
	// save_page_to_knowledge. Unlike the switches above it is not chat-only: the
	// tools run in the API process, so they work for every agent type, and the
	// column defaults to true — the switch is a kill switch, not a grant (see
	// agents.web_enabled).
	web_enabled?: boolean;
	// Which folder inside default_environment_id this agent's conversations
	// work in by default — null unless default_environment_id is also set.
	default_folder_id?: string | null;
	member_id?: string | null;
	mcp_servers?: AgentMCPServer[];
	skills?: AgentSkill[];
	env_vars?: AgentEnvVar[];
	created_at: string;
	updated_at: string;
}

export type ConversationStatus =
	| "queued"
	| "running"
	| "paused"
	| "finished"
	| "failed"
	| "stopped";

export type ConversationTriggerType =
	| "task_assigned"
	| "comment_mention"
	| "chat_message"
	| "description_write"
	| "automation_message";

/**
 * Where a conversation came from — see migrations/000093_chat_conversations.sql
 * and agentdom.SourceChannel* on the server. A "chat" row with no
 * chat_session_id is a dialog from the Диалоги tab; the legacy (pre-dialogs)
 * conversation lists deliberately exclude "chat" rows, so they keep showing
 * exactly what they showed before.
 */
export type ConversationSourceChannel = "task" | "chat" | "api";

/**
 * The one currency the workspace shows money in, chosen by the superadmin in
 * admin settings → «Стоимость». Mirrors settingsdom.CostCurrency and the
 * migration's CHECK, so exactly one of them is ever rendered.
 */
export type CostCurrency = "USD" | "RUB";

export interface AgentConversation {
	id: string;
	agent_id: string;
	// Null for a global-chat conversation (with a global agent from the
	// home/admin pages) — actor_account_id identifies the human instead.
	project_id?: string | null;
	source_channel?: ConversationSourceChannel;
	trigger_type: ConversationTriggerType;
	task_id?: string | null;
	comment_id?: string | null;
	chat_session_id?: string | null;
	triggered_by_member_id?: string;
	actor_account_id?: string | null;
	status: ConversationStatus;
	iteration_count: number;
	input_tokens: number;
	output_tokens: number;
	total_tokens: number;
	// The raw amount the provider billed. A plain member no longer receives it:
	// it arrives only for someone holding settings.cost:write, which is why the
	// pill below prefers cost_display.
	cost_usd?: number | null;
	/**
	 * cost_usd converted into cost_currency with the workspace's modifier applied
	 * (admin settings → «Стоимость»). Null when the active currency has no number
	 * behind it yet — ₽ selected before a rate was entered — and the list then
	 * shows an em dash rather than falling back to the hidden dollars.
	 */
	cost_display?: number | null;
	cost_currency?: CostCurrency | null;
	error_message?: string | null;
	branch_name?: string | null;
	pr_url?: string | null;
	// Set at creation from the opening message (or the title the caller passed),
	// then overwritten by goose naming the underlying ACP session itself
	// (agent-runner's best-effort copy) or by the user renaming the conversation
	// directly (see updateConversationTitle below). There is no server-generated
	// default string — fall back to the agent's name when this is absent.
	title?: string | null;
	/**
	 * The transcript's newest dialogue line, truncated server-side to 160
	 * characters and computed in the list query itself — a chat archive shows a
	 * preview without fetching every conversation's events. Absent for a
	 * conversation with no message text yet (a draft, a run that only called
	 * tools), so the row falls back to the date alone.
	 */
	last_message_snippet?: string | null;
	started_at?: string | null;
	finished_at?: string | null;
	created_at: string;
	updated_at: string;
	// Set only when this conversation is attached to a static, long-lived
	// environment instead of an ephemeral sandbox — see
	// environmentdom.Environment's doc comment on the server. Conversation
	// views use this to keep the composer open past a terminal status and to
	// skip heartbeating (both only matter for an ephemeral sandbox).
	environment_id?: string | null;
	// Code Interpreter mode: when true, turns execute in the sandbox (the
	// escalated twin agent) instead of the fast chat loop — see
	// services/agent-runner's escalationConfig and the composer toggle in
	// conversation-view.tsx.
	code_interpreter?: boolean;
	// The sandbox twin a code_interpreter turn runs in. Set alongside
	// code_interpreter by the server; null while the mode has never been on.
	escalated_agent_id?: string | null;
}

export interface AgentConversationEvent {
	id: string;
	conversation_id: string;
	event_index: number;
	event_type: string;
	event_source: "agent" | "user" | "system";
	payload: Record<string, unknown>;
	created_at: string;
}

export interface AgentChatSession {
	id: string;
	agent_id: string;
	// project_id/member_id are null for a global chat session; actor_account_id
	// is set instead. Exactly the reverse for a project chat session.
	project_id?: string | null;
	member_id?: string | null;
	actor_account_id?: string | null;
	title?: string | null;
	last_message_at?: string | null;
	created_at: string;
	updated_at: string;
}

// ── Agents ────────────────────────────────────────────────────────────────────

export const AGENTS_PAGE_SIZE = 30;
/** Most agent ids one `ids` lookup may carry. */
export const AGENTS_MAX_IDS = 100;

export interface AgentPage {
	items: Agent[];
	page_size: number;
	next_cursor: string | null;
}

export interface AgentListOptions {
	/** Words that must all appear in the agent's name, handle or description. */
	search?: string;
	/** Only these agents (at most AGENTS_MAX_IDS) — a batch lookup. */
	ids?: string[];
	cursor?: string;
	pageSize?: number;
}

function agentListParams(
	opts: AgentListOptions,
): Record<string, string | number> {
	const params: Record<string, string | number> = {
		page_size: opts.pageSize ?? AGENTS_PAGE_SIZE,
	};
	if (opts.search?.trim()) params.search = opts.search.trim();
	if (opts.ids?.length) params.ids = opts.ids.join(",");
	if (opts.cursor) params.cursor = opts.cursor;
	return params;
}

// One page of the agents visible in a project, ordered by name. scope narrows
// the result to just that AgentScope server-side (e.g. "project" to hide
// global agents invited into this project as members) — omit it to get
// everything the project can act through, as the @mention picker and task
// assignment do. See services/api's AgentHandler.ListAgents.
export async function listAgents(
	projectId: string,
	opts: AgentListOptions & { scope?: AgentScope } = {},
): Promise<AgentPage> {
	const params = agentListParams(opts);
	if (opts.scope) params.scope = opts.scope;
	const { data } = await apiClient.instance.get<SuccessEnvelope<AgentPage>>(
		`/projects/${projectId}/agents`,
		{ params },
	);
	return data.data;
}

export async function getAgent(
	projectId: string,
	agentId: string,
): Promise<Agent> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<Agent>>(
		`/projects/${projectId}/agents/${agentId}`,
	);
	return data.data;
}

export async function createAgent(
	projectId: string,
	payload: {
		name: string;
		handle: string;
		description?: string;
		agent_type?: AgentType;
		llm_provider?: string;
		llm_model?: string;
		llm_api_key?: string;
		llm_base_url?: string;
		acp_provider?: ACPProvider;
		acp_command?: string[];
		acp_model?: string;
		acp_effort?: string;
		cli_provider?: CLIProvider;
		cli_model?: string;
		cli_auth_mode?: CLIAuthMode;
		cli_api_key?: string;
		system_prompt?: string;
		git_committer_name?: string;
		git_committer_email?: string;
		docker_enabled?: boolean;
		parallelism_limit?: number;
		default_environment_id?: string | null;
		default_folder_id?: string | null;
		role_ids: string[];
	},
): Promise<Agent> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<Agent>>(
		`/projects/${projectId}/agents`,
		payload,
	);
	return data.data;
}

export async function updateAgent(
	projectId: string,
	agentId: string,
	payload: {
		name?: string;
		handle?: string;
		description?: string;
		llm_provider?: string;
		llm_model?: string;
		llm_api_key?: string;
		llm_base_url?: string | null;
		acp_provider?: ACPProvider;
		acp_command?: string[];
		acp_model?: string;
		acp_effort?: string;
		cli_provider?: CLIProvider;
		cli_model?: string;
		cli_auth_mode?: CLIAuthMode;
		cli_api_key?: string;
		system_prompt?: string;
		git_committer_name?: string;
		git_committer_email?: string;
		docker_enabled?: boolean;
		parallelism_limit?: number;
		// Chat agents only — the bundled self-verify switch (see Agent's own
		// field). Ignored for every other agent type.
		self_verify_enabled?: boolean;
		// Chat agents only — "auto" makes every turn search the bound knowledge
		// bases first (see Agent.rag_mode). Ignored for every other type.
		rag_mode?: "off" | "auto";
		// Chat agents only — send attached pictures to the model as image parts
		// (see Agent.vision_enabled).
		vision_enabled?: boolean;
		// Every agent type — the web tools' kill switch (see Agent.web_enabled).
		web_enabled?: boolean;
		default_environment_id?: string | null;
		default_folder_id?: string | null;
	},
): Promise<Agent> {
	const { data } = await apiClient.instance.patch<SuccessEnvelope<Agent>>(
		`/projects/${projectId}/agents/${agentId}`,
		payload,
	);
	return data.data;
}

// ── Global Agents (admin CRUD) ───────────────────────────────────────────────
//
// Global agents have no project — they're managed from /admin/agents
// (permission-gated: agents.read/agents.write) and later invited into
// projects via project-api.ts's addProjectMember (agent_id branch), the same
// action used to add a human member.

/** One page of the global agents, ordered by name (admin, permission-gated). */
export async function listGlobalAgents(
	opts: AgentListOptions = {},
): Promise<AgentPage> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<AgentPage>>(
		"/admin/agents",
		{ params: agentListParams(opts) },
	);
	return data.data;
}

export async function getGlobalAgent(agentId: string): Promise<Agent> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<Agent>>(
		`/admin/agents/${agentId}`,
	);
	return data.data;
}

export interface CreateGlobalAgentPayload {
	name: string;
	handle: string;
	description?: string;
	agent_type?: AgentType;
	llm_provider?: string;
	llm_model?: string;
	llm_api_key?: string;
	llm_base_url?: string;
	acp_provider?: ACPProvider;
	acp_command?: string[];
	acp_model?: string;
	acp_effort?: string;
	system_prompt?: string;
	git_committer_name?: string;
	git_committer_email?: string;
	docker_enabled?: boolean;
	parallelism_limit?: number;
	// Always omitted in practice — a global agent has no project to default
	// an environment from, and the UI never shows this field at global scope
	// (see agent-detail.tsx's OverviewTab). Kept here only for type parity
	// with the shared CreateAgentRequest/UpdateAgentRequest DTO on the server.
	default_environment_id?: string | null;
	// Same "always omitted, kept only for type parity" note as
	// default_environment_id above.
	default_folder_id?: string | null;
	// No roles: assigning them is its own privilege (roles:assign) with its
	// own endpoint — see replaceAgentRoles in role-api.
}

export async function createGlobalAgent(
	payload: CreateGlobalAgentPayload,
): Promise<Agent> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<Agent>>(
		"/admin/agents",
		payload,
	);
	return data.data;
}

export interface UpdateGlobalAgentPayload {
	name?: string;
	handle?: string;
	description?: string;
	llm_provider?: string;
	llm_model?: string;
	llm_api_key?: string;
	llm_base_url?: string | null;
	acp_provider?: ACPProvider;
	acp_command?: string[];
	acp_model?: string;
	acp_effort?: string;
	system_prompt?: string;
	git_committer_name?: string;
	git_committer_email?: string;
	docker_enabled?: boolean;
	parallelism_limit?: number;
	// Chat agents only — see Agent.self_verify_enabled.
	self_verify_enabled?: boolean;
	// Chat agents only — see Agent.rag_mode.
	rag_mode?: "off" | "auto";
	// Chat agents only — see Agent.vision_enabled.
	vision_enabled?: boolean;
	// Every agent type — see Agent.web_enabled.
	web_enabled?: boolean;
	// See CreateGlobalAgentPayload.default_environment_id above — unused at
	// global scope, kept only for DTO type parity.
	default_environment_id?: string | null;
	// See CreateGlobalAgentPayload.default_folder_id above.
	default_folder_id?: string | null;
	// No roles — see CreateGlobalAgentPayload.
}

export async function updateGlobalAgent(
	agentId: string,
	payload: UpdateGlobalAgentPayload,
): Promise<Agent> {
	const { data } = await apiClient.instance.patch<SuccessEnvelope<Agent>>(
		`/admin/agents/${agentId}`,
		payload,
	);
	return data.data;
}

export async function deleteGlobalAgent(agentId: string): Promise<void> {
	await apiClient.instance.delete(`/admin/agents/${agentId}`);
}

// What GET /agents returns about a global agent: enough to pick one. Its
// configuration and roles need agents:read (listGlobalAgents).
export type ChattableAgent = Pick<
	Agent,
	| "id"
	| "agent_scope"
	| "name"
	| "handle"
	| "description"
	| "avatar_url"
	| "avatar_thumb_url"
	| "agent_type"
	| "llm_provider"
	| "acp_provider"
	| "cli_provider"
>;

export interface ChattableAgentPage {
	items: ChattableAgent[];
	page_size: number;
	next_cursor: string | null;
}

// Any authenticated human may browse global agents (to chat with one) —
// unlike listGlobalAgents (/admin/agents) above, this isn't permission-gated.
export async function listChattableAgents(
	opts: AgentListOptions = {},
): Promise<ChattableAgentPage> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<ChattableAgentPage>
	>("/agents", { params: agentListParams(opts) });
	return data.data;
}

// ── Global Chat ───────────────────────────────────────────────────────────────
//
// Chatting with a global agent from the home page / admin pages — no project
// context. Mirrors the project-scoped chat session + conversation functions
// above; see services/api's /agents/:agentId/chat-sessions and
// /agents/conversations/:id route tree.

export async function listGlobalChatSessions(
	agentId: string,
): Promise<AgentChatSession[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: AgentChatSession[] }>
	>(`/agents/${agentId}/chat-sessions`);
	return data.data.items;
}

// resolveGlobalAutoAgent is resolveAutoAgent's global-scope sibling (no
// project — every global agent is a candidate).
export async function resolveGlobalAutoAgent(
	message: string,
): Promise<ResolveAutoAgentResponse> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<ResolveAutoAgentResponse>
	>("/agents/resolve-auto", { message });
	return data.data;
}

export async function startGlobalChatSession(
	agentId: string,
	payload: {
		/** Omitted (or empty) only together with `draft`. */
		message?: string;
		title?: string;
		/** Creates the session and its conversation without dispatching a turn —
		 *  see dto.StartChatSessionRequest.Draft. This is how a file reaches the
		 *  very first message: the dialog has to exist to be uploaded into. */
		draft?: boolean;
		contextItems?: ContextItem[];
		on_busy?: "queue" | "force";
	},
): Promise<StartChatSessionResponse> {
	const { contextItems, ...rest } = payload;
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<StartChatSessionResponse>
	>(`/agents/${agentId}/chat-sessions`, withContextItems(rest, contextItems));
	return data.data;
}

export async function sendGlobalChatMessage(
	sessionId: string,
	payload: {
		message: string;
		contextItems?: ContextItem[];
		on_busy?: "queue" | "force";
		/** The dialog files this turn carries — see sendChatMessage's own field. */
		attachment_ids?: string[];
	},
): Promise<AgentConversation> {
	const { contextItems, ...rest } = payload;
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<{ conversation: AgentConversation }>
	>(
		`/agents/chat-sessions/${sessionId}/messages`,
		withContextItems(rest, contextItems),
	);
	return data.data.conversation;
}

export async function getGlobalConversation(
	conversationId: string,
): Promise<AgentConversation> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<AgentConversation>
	>(`/agents/conversations/${conversationId}`);
	return data.data;
}

/** The API rejects any limit above this (see parseConversationEventWindowQuery). */
export const CONVERSATION_EVENTS_PAGE_SIZE = 200;

/** At most one of after/before is set — see fetchConversationEventWindow. */
export type ConversationEventWindowParam = {
	after?: string;
	before?: string;
	limit: number;
};

export type ConversationEventPage = {
	items: AgentConversationEvent[];
	/** Total events in the conversation, as reported by the server. */
	total: number;
	/** Opaque cursor resuming forward (toward newer events) from this page's
	 *  last item — pass as `after` — or null once it is the newest known. */
	next_cursor: string | null;
	/** Opaque cursor resuming backward (toward older events) from this
	 *  page's first item — pass as `before` — or null at the start of the
	 *  stream (its first event is event_index 0). */
	prev_cursor: string | null;
};

/**
 * Fetch one window of a conversation's events, oldest first.
 *
 * Neither `after` nor `before` set opens on the newest `limit` events, the
 * same "start from page one" cursor concept conversationsQueryOptions and
 * epicTasksInfiniteQueryOptions use — a conversation can be read without
 * first learning how many events it holds. Passing back a page's own
 * next_cursor/prev_cursor pages forward/backward from there.
 */
async function fetchConversationEventWindow(
	path: string,
	{ after, before, limit }: ConversationEventWindowParam,
): Promise<ConversationEventPage> {
	const params: Record<string, string | number> = { limit };
	if (after) params.after = after;
	if (before) params.before = before;
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{
			items: AgentConversationEvent[];
			total: number;
			next_cursor: string | null;
			prev_cursor: string | null;
		}>
	>(path, { params });
	return {
		items: data.data.items ?? [],
		total: data.data.total,
		next_cursor: data.data.next_cursor,
		prev_cursor: data.data.prev_cursor,
	};
}

export const listConversationEventWindow = (
	projectId: string,
	conversationId: string,
	window: ConversationEventWindowParam,
) =>
	fetchConversationEventWindow(
		`/projects/${projectId}/conversations/${conversationId}/events`,
		window,
	);

export const listGlobalConversationEventWindow = (
	conversationId: string,
	window: ConversationEventWindowParam,
) =>
	fetchConversationEventWindow(
		`/agents/conversations/${conversationId}/events`,
		window,
	);

export async function listGlobalConversationEvents(
	conversationId: string,
): Promise<AgentConversationEvent[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: AgentConversationEvent[] }>
	>(`/agents/conversations/${conversationId}/events`, {
		params: { limit: 200 },
	});
	return data.data.items;
}

export async function stopGlobalConversation(
	conversationId: string,
): Promise<void> {
	await apiClient.instance.post(`/agents/conversations/${conversationId}/stop`);
}

export async function pauseGlobalConversation(
	conversationId: string,
): Promise<void> {
	await apiClient.instance.post(
		`/agents/conversations/${conversationId}/pause`,
	);
}

// regenerateGlobalConversation replays the dialog's last user message — the
// workspace-dialog sibling of regenerateConversation below. The server appends a
// turn_restarted boundary that hides the replaced answer and re-dispatches the
// question, so the transcript keeps exactly one user bubble. A dialog that is
// still running answers AGENT_CONVERSATION_NOT_REGENERABLE.
export async function regenerateGlobalConversation(
	conversationId: string,
): Promise<{ message: string }> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<{ message: string }>
	>(`/agents/conversations/${conversationId}/regenerate`);
	return data.data;
}

export async function heartbeatGlobalConversation(
	conversationId: string,
): Promise<void> {
	await apiClient.instance.post(
		`/agents/conversations/${conversationId}/heartbeat`,
	);
}

export async function updateGlobalConversationTitle(
	conversationId: string,
	title: string,
): Promise<AgentConversation> {
	const { data } = await apiClient.instance.patch<
		SuccessEnvelope<AgentConversation>
	>(`/agents/conversations/${conversationId}`, { title });
	return data.data;
}

// updateGlobalConversationChatMode flips a workspace dialog's Code Interpreter
// mode — the global-chat sibling of updateConversationChatMode. Sends only the
// mode, so a title rename racing this PATCH can't clobber either change.
export async function updateGlobalConversationChatMode(
	conversationId: string,
	codeInterpreter: boolean,
): Promise<AgentConversation> {
	const { data } = await apiClient.instance.patch<
		SuccessEnvelope<AgentConversation>
	>(`/agents/conversations/${conversationId}`, {
		code_interpreter: codeInterpreter,
	});
	return data.data;
}

export async function deleteGlobalConversation(
	conversationId: string,
): Promise<void> {
	await apiClient.instance.delete(`/agents/conversations/${conversationId}`);
}

// sendGlobalConversationMessage is sendConversationMessage's global-chat
// sibling — replies to a global conversation directly by id (the ACP resume
// path), rather than through a chat session. See sendConversationMessage's
// own doc comment for onBusy and attachmentIds.
export async function sendGlobalConversationMessage(
	conversationId: string,
	message: string,
	contextItems?: ContextItem[],
	onBusy?: "queue" | "force",
	attachmentIds?: string[],
): Promise<void> {
	await apiClient.instance.post(
		`/agents/conversations/${conversationId}/messages`,
		withContextItems(
			{ message, on_busy: onBusy, attachment_ids: attachmentIds },
			contextItems,
		),
	);
}

// ── ACP Local Bridge ─────────────────────────────────────────────────────────

export interface AcpBridgeToken {
	token: string;
	run_command: string;
}

export async function generateAcpBridgeToken(
	projectId: string,
	agentId: string,
): Promise<AcpBridgeToken> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<AcpBridgeToken>
	>(`/projects/${projectId}/agents/${agentId}/acp-bridge-token`);
	return data.data;
}

export interface AcpBridgeStatus {
	connected: boolean;
}

export async function getAcpBridgeStatus(
	projectId: string,
	agentId: string,
): Promise<AcpBridgeStatus> {
	// Unlike most endpoints, this one proxies agent-runner's response verbatim
	// (no SuccessEnvelope wrapping) — same pass-through pattern as
	// listLLMModels below.
	const { data } = await apiClient.instance.get<AcpBridgeStatus>(
		`/projects/${projectId}/agents/${agentId}/acp-bridge-status`,
	);
	return data;
}

// generateGlobalAcpBridgeToken/getGlobalAcpBridgeStatus are
// generateAcpBridgeToken/getAcpBridgeStatus's global-agent siblings.
export async function generateGlobalAcpBridgeToken(
	agentId: string,
): Promise<AcpBridgeToken> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<AcpBridgeToken>
	>(`/admin/agents/${agentId}/acp-bridge-token`);
	return data.data;
}

export async function getGlobalAcpBridgeStatus(
	agentId: string,
): Promise<AcpBridgeStatus> {
	const { data } = await apiClient.instance.get<AcpBridgeStatus>(
		`/admin/agents/${agentId}/acp-bridge-status`,
	);
	return data;
}

// A freshly generated MCP API key bound to one specific agent — used as
// INTERSTORM_API_KEY alongside INTERSTORM_AGENT_ID in that agent's MCP connect command,
// so tool calls are attributed to the agent instead of to whoever generated
// it. Shown once; only its hash is persisted, and generating a new one
// invalidates whatever key was live before (only ever one live key per
// agent, same as AcpBridgeToken).
export interface AgentMCPKey {
	token: string;
}

export async function generateAgentMCPKey(
	projectId: string,
	agentId: string,
): Promise<AgentMCPKey> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<AgentMCPKey>>(
		`/projects/${projectId}/agents/${agentId}/mcp-agent-key`,
	);
	return data.data;
}

// generateGlobalAgentMCPKey is generateAgentMCPKey's global-agent sibling.
export async function generateGlobalAgentMCPKey(
	agentId: string,
): Promise<AgentMCPKey> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<AgentMCPKey>>(
		`/admin/agents/${agentId}/mcp-agent-key`,
	);
	return data.data;
}

// ── Provider CLI ─────────────────────────────────────────────────────────────

export interface VerifyCLILoginResult {
	authenticated: boolean;
}

// verifyCLILogin probes (each CLI's own real status subcommand where one is
// confirmed to exist, never an interactive CLI invocation — see
// services/api's environmentdom.Service.VerifyCLIAuth doc comment) whether
// a provider_cli agent's underlying CLI is currently authenticated, and, on
// success, persists the check's timestamp as agent.cli_login_verified_at.
export async function verifyCLILogin(
	projectId: string,
	agentId: string,
): Promise<VerifyCLILoginResult> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<VerifyCLILoginResult>
	>(`/projects/${projectId}/agents/${agentId}/verify-cli-login`);
	return data.data;
}

// verifyEnvironmentCLILogin is verifyCLILogin's environment-scoped sibling —
// same probe, but keyed directly by environmentId/cliProvider instead of an
// agentId, for the create-agent dialog's own "Verify login" button (the
// agent it's configuring doesn't exist yet, so there's no agentId to check
// against). Does not persist a verification timestamp anywhere — there is
// no agent row yet to persist it against.
export async function verifyEnvironmentCLILogin(
	projectId: string,
	environmentId: string,
	cliProvider: CLIProvider,
): Promise<VerifyCLILoginResult> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<VerifyCLILoginResult>
	>(
		`/projects/${projectId}/environments/${environmentId}/verify-cli-login`,
		null,
		{ params: { cli_provider: cliProvider } },
	);
	return data.data;
}

export async function writeTaskDescriptionWithAI(
	projectId: string,
	taskId: string,
	agentId: string,
): Promise<AgentConversation> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<{ conversation: AgentConversation }>
	>(`/projects/${projectId}/tasks/${taskId}/write-with-ai`, {
		agent_id: agentId,
	});
	return data.data.conversation;
}

export async function deleteAgent(
	projectId: string,
	agentId: string,
): Promise<void> {
	await apiClient.instance.delete(`/projects/${projectId}/agents/${agentId}`);
}

// ── MCP Servers ───────────────────────────────────────────────────────────────

export async function listMCPServers(
	projectId: string,
	agentId: string,
): Promise<AgentMCPServer[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: AgentMCPServer[] }>
	>(`/projects/${projectId}/agents/${agentId}/mcp-servers`);
	return data.data.items;
}

export async function addMCPServer(
	projectId: string,
	agentId: string,
	payload: {
		server_name: string;
		transport: "stdio" | "sse" | "http";
		command?: string | null;
		args?: string[];
		url?: string | null;
		env?: Record<string, string>;
	},
): Promise<AgentMCPServer> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<AgentMCPServer>
	>(`/projects/${projectId}/agents/${agentId}/mcp-servers`, payload);
	return data.data;
}

export async function updateMCPServer(
	projectId: string,
	agentId: string,
	serverId: string,
	payload: {
		is_enabled?: boolean;
		command?: string;
		args?: string[];
		url?: string | null;
	},
): Promise<AgentMCPServer> {
	const { data } = await apiClient.instance.patch<
		SuccessEnvelope<AgentMCPServer>
	>(
		`/projects/${projectId}/agents/${agentId}/mcp-servers/${serverId}`,
		payload,
	);
	return data.data;
}

export async function deleteMCPServer(
	projectId: string,
	agentId: string,
	serverId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`/projects/${projectId}/agents/${agentId}/mcp-servers/${serverId}`,
	);
}

async function fetchSkills(target?: "agent"): Promise<SystemSkill[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ skills: SystemSkill[] }>
	>("/skills", { params: target ? { target } : undefined });
	return data.data.skills;
}

// A plugin skill's path is "<plugin>/<name>/SKILL.md"; a bundled skill's is
// "<name>/SKILL.md" (or the legacy "interstorm.md").
const isPluginSkill = (s: SystemSkill) => s.path.split("/").length === 3;

// listSystemSkills returns the Interstorm-provided skills for an agent type. An llm
// agent is delivered the "agent" flavor of the bundled skills (no CLI-only
// ones like interstorm-setup); every other type gets the default "cli" flavor.
// Plugin skills are only in the cli flavor, so for llm they're merged in from
// it to keep them visible.
export async function listSystemSkills(
	agentType: AgentType,
): Promise<SystemSkill[]> {
	if (agentType !== "llm") return fetchSkills();
	const [bundled, all] = await Promise.all([
		fetchSkills("agent"),
		fetchSkills(),
	]);
	return [...bundled, ...all.filter(isPluginSkill)].sort((x, y) =>
		x.name.localeCompare(y.name),
	);
}

// ── Skills ────────────────────────────────────────────────────────────────────

export async function listSkills(
	projectId: string,
	agentId: string,
): Promise<AgentSkill[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: AgentSkill[] }>
	>(`/projects/${projectId}/agents/${agentId}/skills`);
	return data.data.items;
}

export async function addSkill(
	projectId: string,
	agentId: string,
	payload: {
		// A catalog attach sends only package_id: the API fills the name,
		// source and manifest from the package itself.
		package_id?: string;
		skill_name?: string;
		skill_source?: "inline" | "marketplace" | "github_url";
		skill_content?: string;
		source_url?: string | null;
		triggers?: string[];
	},
): Promise<AgentSkill> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<AgentSkill>>(
		`/projects/${projectId}/agents/${agentId}/skills`,
		payload,
	);
	return data.data;
}

export async function updateSkill(
	projectId: string,
	agentId: string,
	skillId: string,
	payload: {
		is_enabled?: boolean;
		triggers?: string[];
		skill_content?: string;
	},
): Promise<AgentSkill> {
	const { data } = await apiClient.instance.patch<SuccessEnvelope<AgentSkill>>(
		`/projects/${projectId}/agents/${agentId}/skills/${skillId}`,
		payload,
	);
	return data.data;
}

export async function deleteSkill(
	projectId: string,
	agentId: string,
	skillId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`/projects/${projectId}/agents/${agentId}/skills/${skillId}`,
	);
}

// ── Workspace skill catalog ───────────────────────────────────────
//
// Multi-file skills live in one workspace-wide catalog; an agent attaches
// one by creating the same agent_skills row an inline skill uses, just with
// a package_id. Reading is open to any member, importing/deleting needs
// agents:write.

export async function listSkillPackages(): Promise<SkillPackage[]> {
	const { data } =
		await apiClient.instance.get<SuccessEnvelope<{ items: SkillPackage[] }>>(
			"/skill-packages",
		);
	return data.data.items;
}

export async function getSkillPackage(id: string): Promise<SkillPackageDetail> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<SkillPackageDetail>
	>(`/skill-packages/${id}`);
	return data.data;
}

// uploadSkillZip sends a .zip whose root (or single wrapper folder) holds
// SKILL.md next to the skill's other files.
export async function uploadSkillZip(file: File): Promise<SkillPackage> {
	const form = new FormData();
	form.append("file", file);
	// The client defaults to JSON; axios would serialise the FormData into a
	// JSON body, so ask for multipart and let the browser add the boundary.
	const { data } = await apiClient.instance.post<SuccessEnvelope<SkillPackage>>(
		"/skill-packages/upload",
		form,
		{ headers: { "Content-Type": "multipart/form-data" } },
	);
	return data.data;
}

// uploadSkillFolder sends a picked directory's files. The browser's
// webkitRelativePath ("my-skill/scripts/build.py") becomes the form-file
// name, which the API reads as the path relative to the skill's root — a
// file without it (a drag-and-drop picker) falls back to its own name.
export async function uploadSkillFolder(files: File[]): Promise<SkillPackage> {
	const form = new FormData();
	for (const file of files) {
		const relative = (file as File & { webkitRelativePath?: string })
			.webkitRelativePath;
		form.append("files", file, relative || file.name);
	}
	// Multipart for the same reason as uploadSkillZip: the API reads a folder
	// upload as repeated "files" parts, and a JSON body has none.
	const { data } = await apiClient.instance.post<SuccessEnvelope<SkillPackage>>(
		"/skill-packages/upload",
		form,
		{ headers: { "Content-Type": "multipart/form-data" } },
	);
	return data.data;
}

// importSkillFromGit imports "repository + path + branch": the API fetches
// the repository's archive over HTTPS (no checkout, no git binary), reads
// the archive, keeps everything under `path`, and validates SKILL.md.
export async function importSkillFromGit(payload: {
	repository_url: string;
	path?: string;
	ref?: string;
}): Promise<SkillPackage> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<SkillPackage>>(
		"/skill-packages/import",
		payload,
	);
	return data.data;
}

// refreshSkillPackage re-imports a Git skill from the URL, ref and path it was
// imported with and returns what changed. The entry keeps its id, so every
// agent that attached it stays attached.
export async function refreshSkillPackage(
	id: string,
): Promise<SkillPackageRefresh> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<SkillPackageRefresh>
	>(`/skill-packages/${id}/refresh`);
	return data.data;
}

// deleteSkillPackage removes a catalog entry. An entry agents still attach is
// refused unless detach is true: with it, those agents keep the manifest text
// they were configured with and lose the package's files.
export async function deleteSkillPackage(
	id: string,
	detach = false,
): Promise<void> {
	await apiClient.instance.delete(`/skill-packages/${id}`, {
		params: detach ? { detach: "true" } : undefined,
	});
}

// ── Memories ─────────────────────────────────────────────────────────────────

export async function listMemories(
	projectId: string,
	agentId: string,
): Promise<AgentMemory[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: AgentMemory[] }>
	>(`/projects/${projectId}/agents/${agentId}/memories`);
	return data.data.items;
}

export async function addMemory(
	projectId: string,
	agentId: string,
	payload: { content: string },
): Promise<AgentMemory> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<AgentMemory>>(
		`/projects/${projectId}/agents/${agentId}/memories`,
		payload,
	);
	return data.data;
}

export async function deleteMemory(
	projectId: string,
	agentId: string,
	memoryId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`/projects/${projectId}/agents/${agentId}/memories/${memoryId}`,
	);
}

export async function listGlobalMemories(
	agentId: string,
): Promise<AgentMemory[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: AgentMemory[] }>
	>(`/admin/agents/${agentId}/memories`);
	return data.data.items;
}

export async function addGlobalMemory(
	agentId: string,
	payload: { content: string },
): Promise<AgentMemory> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<AgentMemory>>(
		`/admin/agents/${agentId}/memories`,
		payload,
	);
	return data.data;
}

export async function deleteGlobalMemory(
	agentId: string,
	memoryId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`/admin/agents/${agentId}/memories/${memoryId}`,
	);
}

// ── Memory files ────────────────────────────────────────────────────────────
//
// A memory may hold files next to its text. The text-only routes above stay
// JSON; these are multipart because the bytes are the payload. The separate
// route (…/memories/files) exists because a request carrying files cannot also
// be JSON, so the handler reads one or the other, never both.

/**
 * Creates a project-scoped memory with files. `content` may be empty when
 * files are present — a memory may hold a file and nothing else.
 */
export async function addMemoryWithFiles(
	projectId: string,
	agentId: string,
	payload: { content?: string; files: File[] },
): Promise<AgentMemory> {
	const form = new FormData();
	if (payload.content) form.append("content", payload.content);
	for (const file of payload.files) {
		form.append("files", file);
	}
	const { data } = await apiClient.instance.post<SuccessEnvelope<AgentMemory>>(
		`/projects/${projectId}/agents/${agentId}/memories/files`,
		form,
		{ headers: { "Content-Type": "multipart/form-data" } },
	);
	return data.data;
}

/** Creates a global (project-less) memory with files. */
export async function addGlobalMemoryWithFiles(
	agentId: string,
	payload: { content?: string; files: File[] },
): Promise<AgentMemory> {
	const form = new FormData();
	if (payload.content) form.append("content", payload.content);
	for (const file of payload.files) {
		form.append("files", file);
	}
	const { data } = await apiClient.instance.post<SuccessEnvelope<AgentMemory>>(
		`/admin/agents/${agentId}/memories/files`,
		form,
		{ headers: { "Content-Type": "multipart/form-data" } },
	);
	return data.data;
}

/** Removes one file from a project-scoped memory. */
export async function deleteMemoryFile(
	projectId: string,
	agentId: string,
	memoryId: string,
	fileId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`/projects/${projectId}/agents/${agentId}/memories/${memoryId}/files/${fileId}`,
	);
}

/** Removes one file from a global memory. */
export async function deleteGlobalMemoryFile(
	agentId: string,
	memoryId: string,
	fileId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`/admin/agents/${agentId}/memories/${memoryId}/files/${fileId}`,
	);
}

/** The download URL for a project-scoped memory file's bytes. */
export function memoryFileContentUrl(
	projectId: string,
	agentId: string,
	fileId: string,
): string {
	return `/projects/${projectId}/agents/${agentId}/memories/files/${fileId}/content`;
}

/** The download URL for a global memory file's bytes. */
export function globalMemoryFileContentUrl(
	agentId: string,
	fileId: string,
): string {
	return `/admin/agents/${agentId}/memories/files/${fileId}/content`;
}

// ── Environment Variables ────────────────────────────────────────────────────

export async function listEnvVars(
	projectId: string,
	agentId: string,
): Promise<AgentEnvVar[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: AgentEnvVar[] }>
	>(`/projects/${projectId}/agents/${agentId}/env-vars`);
	return data.data.items;
}

export async function addEnvVar(
	projectId: string,
	agentId: string,
	payload: { key: string; value: string },
): Promise<AgentEnvVar> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<AgentEnvVar>>(
		`/projects/${projectId}/agents/${agentId}/env-vars`,
		payload,
	);
	return data.data;
}

export async function updateEnvVar(
	projectId: string,
	agentId: string,
	envVarId: string,
	payload: { value: string },
): Promise<AgentEnvVar> {
	const { data } = await apiClient.instance.patch<SuccessEnvelope<AgentEnvVar>>(
		`/projects/${projectId}/agents/${agentId}/env-vars/${envVarId}`,
		payload,
	);
	return data.data;
}

export async function deleteEnvVar(
	projectId: string,
	agentId: string,
	envVarId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`/projects/${projectId}/agents/${agentId}/env-vars/${envVarId}`,
	);
}

// ── Global Agent MCP Servers / Skills / Env Vars ─────────────────────────────
//
// Siblings of the project-scoped functions above, hitting /admin/agents/:id/...
// instead of /projects/:projectId/agents/:id/... — these MCP/skill/env-var
// services were already agentId-only on the backend (see
// services/api/internal/domain/agent/service.go's MCPServerService etc.),
// so the admin route tree is a thin wrapper over the same service methods.

export async function listGlobalMCPServers(
	agentId: string,
): Promise<AgentMCPServer[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: AgentMCPServer[] }>
	>(`/admin/agents/${agentId}/mcp-servers`);
	return data.data.items;
}

export async function addGlobalMCPServer(
	agentId: string,
	payload: {
		server_name: string;
		transport: "stdio" | "sse" | "http";
		command?: string | null;
		args?: string[];
		url?: string | null;
		env?: Record<string, string>;
	},
): Promise<AgentMCPServer> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<AgentMCPServer>
	>(`/admin/agents/${agentId}/mcp-servers`, payload);
	return data.data;
}

export async function updateGlobalMCPServer(
	agentId: string,
	serverId: string,
	payload: {
		is_enabled?: boolean;
		command?: string;
		args?: string[];
		url?: string | null;
	},
): Promise<AgentMCPServer> {
	const { data } = await apiClient.instance.patch<
		SuccessEnvelope<AgentMCPServer>
	>(`/admin/agents/${agentId}/mcp-servers/${serverId}`, payload);
	return data.data;
}

export async function deleteGlobalMCPServer(
	agentId: string,
	serverId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`/admin/agents/${agentId}/mcp-servers/${serverId}`,
	);
}

export async function listGlobalSkills(agentId: string): Promise<AgentSkill[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: AgentSkill[] }>
	>(`/admin/agents/${agentId}/skills`);
	return data.data.items;
}

export async function addGlobalSkill(
	agentId: string,
	payload: {
		// A catalog attach sends only package_id — see addSkill.
		package_id?: string;
		skill_name?: string;
		skill_source?: "inline" | "marketplace" | "github_url";
		skill_content?: string;
		source_url?: string | null;
		triggers?: string[];
	},
): Promise<AgentSkill> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<AgentSkill>>(
		`/admin/agents/${agentId}/skills`,
		payload,
	);
	return data.data;
}

export async function updateGlobalSkill(
	agentId: string,
	skillId: string,
	payload: {
		is_enabled?: boolean;
		triggers?: string[];
		skill_content?: string;
	},
): Promise<AgentSkill> {
	const { data } = await apiClient.instance.patch<SuccessEnvelope<AgentSkill>>(
		`/admin/agents/${agentId}/skills/${skillId}`,
		payload,
	);
	return data.data;
}

export async function deleteGlobalSkill(
	agentId: string,
	skillId: string,
): Promise<void> {
	await apiClient.instance.delete(`/admin/agents/${agentId}/skills/${skillId}`);
}

export async function listGlobalEnvVars(
	agentId: string,
): Promise<AgentEnvVar[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: AgentEnvVar[] }>
	>(`/admin/agents/${agentId}/env-vars`);
	return data.data.items;
}

export async function addGlobalEnvVar(
	agentId: string,
	payload: { key: string; value: string },
): Promise<AgentEnvVar> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<AgentEnvVar>>(
		`/admin/agents/${agentId}/env-vars`,
		payload,
	);
	return data.data;
}

export async function updateGlobalEnvVar(
	agentId: string,
	envVarId: string,
	payload: { value: string },
): Promise<AgentEnvVar> {
	const { data } = await apiClient.instance.patch<SuccessEnvelope<AgentEnvVar>>(
		`/admin/agents/${agentId}/env-vars/${envVarId}`,
		payload,
	);
	return data.data;
}

export async function deleteGlobalEnvVar(
	agentId: string,
	envVarId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`/admin/agents/${agentId}/env-vars/${envVarId}`,
	);
}

// ── Conversations ─────────────────────────────────────────────────────────────

export interface ConversationListResult {
	items: AgentConversation[];
	page_size: number;
	next_cursor: string | null;
}

export const CONVERSATIONS_PAGE_SIZE = 20;

export interface ListConversationsOptions {
	agentIds?: string[];
	statuses?: ConversationStatus[];
	triggerTypes?: ConversationTriggerType[];
	/** Conversations started against one environment. The site studio uses it
	 *  as its chat history: every site owns a static environment, so its
	 *  id is the stable link between a site and the chats that edit it. */
	environmentId?: string;
	/**
	 * Inclusive/exclusive created_at range, as local calendar dates
	 * ("YYYY-MM-DD") in the browser's own timezone — e.g. from the date
	 * picker. Converted to precise UTC-instant boundaries for the request
	 * (see localDateStartISO/localDateExclusiveEndISO) so the filtered range
	 * matches the user's local day rather than a UTC calendar day.
	 */
	createdAfter?: string;
	createdBefore?: string;
	/** Free-text search matched server-side against conversation event content. */
	search?: string;
	cursor?: string;
	pageSize?: number;
}

/** Start of the local calendar day `dateStr` ("YYYY-MM-DD"), as a UTC instant. */
export function localDateStartISO(dateStr: string): string {
	const [y, m, d] = dateStr.split("-").map(Number);
	return new Date(y, m - 1, d, 0, 0, 0, 0).toISOString();
}

/**
 * Exclusive end of the local calendar day `dateStr` — i.e. the start of the
 * next local day — as a UTC instant. Sending this (rather than the bare
 * date) means a range picked in the user's local timezone covers the same
 * wall-clock day server-side, instead of being reinterpreted as a UTC day.
 */
export function localDateExclusiveEndISO(dateStr: string): string {
	const [y, m, d] = dateStr.split("-").map(Number);
	return new Date(y, m - 1, d + 1, 0, 0, 0, 0).toISOString();
}

function buildConversationQueryParams(opts: ListConversationsOptions = {}) {
	const params: Record<string, string | number> = {};
	params.page_size = opts.pageSize ?? CONVERSATIONS_PAGE_SIZE;
	if (opts.cursor) params.cursor = opts.cursor;
	if (opts.agentIds && opts.agentIds.length > 0)
		params.agent_id = opts.agentIds.join(",");
	if (opts.statuses && opts.statuses.length > 0)
		params.status = opts.statuses.join(",");
	if (opts.triggerTypes && opts.triggerTypes.length > 0)
		params.trigger_type = opts.triggerTypes.join(",");
	if (opts.environmentId) params.environment_id = opts.environmentId;
	if (opts.createdAfter)
		params.created_after = localDateStartISO(opts.createdAfter);
	if (opts.createdBefore)
		params.created_before = localDateExclusiveEndISO(opts.createdBefore);
	if (opts.search?.trim()) params.search = opts.search.trim();
	return params;
}

export async function listConversations(
	projectId: string,
	options?: ListConversationsOptions,
): Promise<ConversationListResult> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<ConversationListResult>
	>(`/projects/${projectId}/conversations`, {
		params: buildConversationQueryParams(options),
	});
	return data.data;
}

// listGlobalConversations is listConversations' global-chat sibling — always
// scoped server-side to the caller's own conversations (see
// services/api's ConversationHandler.ListGlobalConversations), so it takes
// no projectId/agentId-style scope argument.
export async function listGlobalConversations(
	options?: ListConversationsOptions,
): Promise<ConversationListResult> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<ConversationListResult>
	>("/agents/conversations", {
		params: buildConversationQueryParams(options),
	});
	return data.data;
}

// ── Chat dialogs ─────────────────────────────────────────────────────────────
//
// A dialog (the "Диалоги" tab) is an ordinary agent_conversation row with
// source_channel="chat" and no chat session: inside a project it's shared with
// the whole team (project_shared), outside any project it's private to the
// caller (owner_private). Both are read, replied to, renamed and deleted
// through the same conversation routes as everything else — only listing and
// creating them differ, which is all the four functions below add.

export interface CreateChatDialogOptions {
	/** Empty (or omitted) is only valid with `draft`. */
	message?: string;
	/** Optional — the server derives one from `message` when this is empty. */
	title?: string;
	/** Creates the dialog and dispatches nothing, so the composer has a
	 *  conversation to upload a file into before its first message. */
	draft?: boolean;
	contextItems?: ContextItem[];
	/** Starts the dialog with its sandbox mode on, so the opening turn runs
	 *  in the escalated sandbox too — see AgentConversation.code_interpreter. */
	code_interpreter?: boolean;
	/** See startChatSession's identical field. */
	on_busy?: "queue" | "force";
}

export async function listChatDialogs(
	projectId: string,
	options?: ListConversationsOptions,
): Promise<ConversationListResult> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<ConversationListResult>
	>(`/projects/${projectId}/chat/dialogs`, {
		params: buildConversationQueryParams(options),
	});
	return data.data;
}

export async function listGlobalChatDialogs(
	options?: ListConversationsOptions,
): Promise<ConversationListResult> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<ConversationListResult>
	>("/agents/chat/dialogs", {
		params: buildConversationQueryParams(options),
	});
	return data.data;
}

export async function createChatDialog(
	projectId: string,
	agentId: string,
	options: CreateChatDialogOptions,
): Promise<AgentConversation> {
	const { contextItems, ...rest } = options;
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<AgentConversation>
	>(
		`/projects/${projectId}/chat/dialogs`,
		withContextItems({ agent_id: agentId, ...rest }, contextItems),
	);
	return data.data;
}

export async function createGlobalChatDialog(
	agentId: string,
	options: CreateChatDialogOptions,
): Promise<AgentConversation> {
	const { contextItems, ...rest } = options;
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<AgentConversation>
	>(
		"/agents/chat/dialogs",
		withContextItems({ agent_id: agentId, ...rest }, contextItems),
	);
	return data.data;
}

export async function getConversation(
	projectId: string,
	conversationId: string,
): Promise<AgentConversation> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<AgentConversation>
	>(`/projects/${projectId}/conversations/${conversationId}`);
	return data.data;
}

export async function listConversationEvents(
	projectId: string,
	conversationId: string,
): Promise<AgentConversationEvent[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: AgentConversationEvent[] }>
	>(`/projects/${projectId}/conversations/${conversationId}/events`, {
		params: { limit: 200 },
	});
	return data.data.items;
}

export async function stopConversation(
	projectId: string,
	conversationId: string,
): Promise<AgentConversation> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<AgentConversation>
	>(`/projects/${projectId}/conversations/${conversationId}/stop`);
	return data.data;
}

// pauseConversation interrupts the in-flight turn only — the sandbox stays
// alive and the conversation goes back to "paused", ready for another reply.
// This is what the assistant-ui Cancel/Stop button calls; stopConversation
// above is the full, permanent teardown.
export async function pauseConversation(
	projectId: string,
	conversationId: string,
): Promise<{ message: string }> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<{ message: string }>
	>(`/projects/${projectId}/conversations/${conversationId}/pause`);
	return data.data;
}

// regenerateConversation replays the dialog's last user message: the server
// appends a turn_restarted boundary that hides the answer it replaces and
// re-dispatches the same question, attachments and context items — so the
// transcript keeps exactly one user bubble instead of two. Only a terminal
// dialog can be replayed; a running or queued one answers
// AGENT_CONVERSATION_NOT_REGENERABLE.
export async function regenerateConversation(
	projectId: string,
	conversationId: string,
): Promise<{ message: string }> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<{ message: string }>
	>(`/projects/${projectId}/conversations/${conversationId}/regenerate`);
	return data.data;
}

export async function updateConversationTitle(
	projectId: string,
	conversationId: string,
	title: string,
): Promise<AgentConversation> {
	const { data } = await apiClient.instance.patch<
		SuccessEnvelope<AgentConversation>
	>(`/projects/${projectId}/conversations/${conversationId}`, { title });
	return data.data;
}

// updateConversationChatMode flips a project dialog's Code Interpreter mode —
// the composer toggle's PATCH. Only a chat agent's conversation can be switched
// on (the server answers AGENT_CODE_INTERPRETER_REQUIRES_CHAT_AGENT otherwise).
// The returned conversation already carries the escalated_agent_id the next
// turn will run in.
export async function updateConversationChatMode(
	projectId: string,
	conversationId: string,
	codeInterpreter: boolean,
): Promise<AgentConversation> {
	const { data } = await apiClient.instance.patch<
		SuccessEnvelope<AgentConversation>
	>(`/projects/${projectId}/conversations/${conversationId}`, {
		code_interpreter: codeInterpreter,
	});
	return data.data;
}

export async function deleteConversation(
	projectId: string,
	conversationId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`/projects/${projectId}/conversations/${conversationId}`,
	);
}

// sendConversationMessage replies to a conversation directly by id, rather
// than through a chat session — used for ACP conversations of any trigger
// type (task_assigned, comment_mention, etc.), which stay resumable straight
// through a terminal status since the user's local bridge daemon keeps them
// alive regardless of why they were started. LLM conversations don't use
// this path today; that flow is still the chat-session-based sendChatMessage
// above.
//
// onBusy ("queue" | "force", omitted for "ask") only matters when this
// resumes an ACP or environment-attached conversation that's currently at
// its agent's parallelism_limit or whose target folder is occupied — see
// AgentBusyError/agent-busy-dialog.tsx's doc comment. Ignored otherwise.
export async function sendConversationMessage(
	projectId: string,
	conversationId: string,
	message: string,
	contextItems?: ContextItem[],
	onBusy?: "queue" | "force",
	attachmentIds?: string[],
): Promise<void> {
	await apiClient.instance.post(
		`/projects/${projectId}/conversations/${conversationId}/messages`,
		withContextItems(
			{ message, on_busy: onBusy, attachment_ids: attachmentIds },
			contextItems,
		),
	);
}

// heartbeatConversation refreshes a chat conversation's idle timer on the
// agent-runner service — pinged periodically while a conversation is loaded
// in a browser tab so its sandbox isn't reclaimed as long as the tab stays open.
export async function heartbeatConversation(
	projectId: string,
	conversationId: string,
): Promise<void> {
	await apiClient.instance.post(
		`/projects/${projectId}/conversations/${conversationId}/heartbeat`,
	);
}

export const CONVERSATION_HEARTBEAT_INTERVAL_MS = 30_000;

// Fallback reconciliation interval for a conversation actively in flight
// (queued/running). The live view is otherwise driven entirely by realtime
// socket events invalidating conversationQueryOptions/conversationEventWindowKey
// (see use-project-realtime.ts / use-global-agent-realtime.ts) — Valkey
// Pub/Sub has no replay/backlog, so one dropped message (a network blip, the
// realtime service restarting, a reconnect landing in a small timing gap)
// leaves the view stuck at its last-known state with nothing to prompt a
// retry short of a manual reload. This is a cheap safety net, not a
// replacement for the socket path: it's a no-op re-fetch of already-current
// data the overwhelming majority of the time.
export const CONVERSATION_RECONCILE_INTERVAL_MS = 5_000;

// ── Chat Sessions ─────────────────────────────────────────────────────────────

export async function listChatSessions(
	projectId: string,
	agentId: string,
): Promise<AgentChatSession[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: AgentChatSession[] }>
	>(`/projects/${projectId}/agents/${agentId}/chat-sessions`);
	return data.data.items;
}

export interface ResolveAutoAgentResponse {
	agent_id: string;
	confidence: number;
}

// resolveAutoAgent is Auto mode's first step (see agent-picker.tsx's
// AUTO_AGENT_ID): given the user's opening message, asks Jev which of the
// project's agents should handle it. Callers must call this before
// startChatSession whenever the picker's agentId is AUTO_AGENT_ID, and use
// the resolved agent_id for that call instead.
export async function resolveAutoAgent(
	projectId: string,
	message: string,
): Promise<ResolveAutoAgentResponse> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<ResolveAutoAgentResponse>
	>(`/projects/${projectId}/agents/resolve-auto`, { message });
	return data.data;
}

export interface StartChatSessionResponse {
	session: AgentChatSession;
	conversation: AgentConversation;
}

export async function startChatSession(
	projectId: string,
	agentId: string,
	payload: {
		/** Omitted (or empty) only together with `draft`. */
		message?: string;
		title?: string;
		/** Creates the session and its conversation without dispatching a turn —
		 *  see dto.StartChatSessionRequest.Draft. */
		draft?: boolean;
		// Static environment (and, when it has more than one folder, which
		// folder) to attach this conversation to instead of the default
		// ephemeral per-conversation sandbox — see environment-api.ts and
		// agent-picker.tsx's useEnvironmentPicker. Omitting both preserves
		// today's behavior exactly: the server falls back to the agent's own
		// default_environment_id if set, else spins up an ephemeral sandbox.
		environment_id?: string;
		folder_id?: string;
		contextItems?: ContextItem[];
		// "" (ask, the default) | "queue" | "force" — see
		// AgentBusyError/agent-busy-dialog.tsx's doc comments. Only meaningful
		// when the agent is already at its parallelism_limit of running
		// conversations; ignored otherwise.
		on_busy?: "queue" | "force";
	},
): Promise<StartChatSessionResponse> {
	const { contextItems, ...rest } = payload;
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<StartChatSessionResponse>
	>(
		`/projects/${projectId}/agents/${agentId}/chat-sessions`,
		withContextItems(rest, contextItems),
	);
	return data.data;
}

export async function sendChatMessage(
	projectId: string,
	agentId: string,
	sessionId: string,
	payload: {
		message: string;
		contextItems?: ContextItem[];
		on_busy?: "queue" | "force";
		/** Conversation attachments this message carries, in the order they were
		 *  picked — the files the person put in the composer (see
		 *  lib/conversation-upload-api.ts). Only ids go: agent-runner reads the
		 *  bytes back through the agent's attachment-content route. */
		attachment_ids?: string[];
	},
): Promise<AgentConversation> {
	const { contextItems, ...rest } = payload;
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<{ conversation: AgentConversation }>
	>(
		`/projects/${projectId}/agents/${agentId}/chat-sessions/${sessionId}/messages`,
		withContextItems(rest, contextItems),
	);
	return data.data.conversation;
}

// ── Query Options ─────────────────────────────────────────────────────────────

/** Infinite query over a project's agents (project-owned plus invited global
 *  agents; pass scope "project" for project-owned only), ordered by name. Keyed
 *  under ["projects", id, "agents"], so invalidating that prefix refreshes it. */
export const agentsInfiniteQueryOptions = (
	projectId: string,
	opts: { scope?: AgentScope; search?: string } = {},
) =>
	infiniteQueryOptions({
		queryKey: [
			"projects",
			projectId,
			"agents",
			"list",
			{ scope: opts.scope ?? null, search: opts.search ?? "" },
		] as const,
		queryFn: ({ pageParam }: { pageParam: string | undefined }) =>
			listAgents(projectId, { ...opts, cursor: pageParam }),
		initialPageParam: undefined as string | undefined,
		getNextPageParam: (lastPage: AgentPage) =>
			lastPage.next_cursor ?? undefined,
	});

export const agentQueryOptions = (projectId: string, agentId: string) =>
	queryOptions({
		queryKey: ["projects", projectId, "agents", agentId],
		queryFn: () => getAgent(projectId, agentId),
	});

export const agentMCPServersQueryOptions = (
	projectId: string,
	agentId: string,
) =>
	queryOptions({
		queryKey: ["projects", projectId, "agents", agentId, "mcp-servers"],
		queryFn: () => listMCPServers(projectId, agentId),
	});

export const agentSkillsQueryOptions = (projectId: string, agentId: string) =>
	queryOptions({
		queryKey: ["projects", projectId, "agents", agentId, "skills"],
		queryFn: () => listSkills(projectId, agentId),
	});

export const agentMemoriesQueryOptions = (projectId: string, agentId: string) =>
	queryOptions({
		queryKey: ["projects", projectId, "agents", agentId, "memories"],
		queryFn: () => listMemories(projectId, agentId),
	});

export const globalAgentMemoriesQueryOptions = (agentId: string) =>
	queryOptions({
		queryKey: ["global-agents", agentId, "memories"],
		queryFn: () => listGlobalMemories(agentId),
	});

export const systemSkillsQueryOptions = (agentType: AgentType) =>
	queryOptions({
		queryKey: ["skills", "system", agentType] as const,
		queryFn: () => listSystemSkills(agentType),
		staleTime: 5 * 60 * 1000,
	});

// skillPackagesQueryOptions backs both the catalog listing in an agent's
// Skills tab and the attach checkboxes, so it is keyed without an agent and
// shared between them.
export const skillPackagesQueryOptions = () =>
	queryOptions({
		queryKey: ["skill-packages"] as const,
		queryFn: () => listSkillPackages(),
		staleTime: 30 * 1000,
	});

// skillPackageQueryOptions fetches one catalog entry with its file tree and
// SKILL.md. The prefix matches skillPackagesQueryOptions, so invalidating the
// list also drops the open preview after a refresh or delete.
export const skillPackageQueryOptions = (id: string) =>
	queryOptions({
		queryKey: ["skill-packages", id] as const,
		queryFn: () => getSkillPackage(id),
	});

export const agentEnvVarsQueryOptions = (projectId: string, agentId: string) =>
	queryOptions({
		queryKey: ["projects", projectId, "agents", agentId, "env-vars"],
		queryFn: () => listEnvVars(projectId, agentId),
	});

export const globalAgentMCPServersQueryOptions = (agentId: string) =>
	queryOptions({
		queryKey: ["global-agents", agentId, "mcp-servers"],
		queryFn: () => listGlobalMCPServers(agentId),
	});

export const globalAgentSkillsQueryOptions = (agentId: string) =>
	queryOptions({
		queryKey: ["global-agents", agentId, "skills"],
		queryFn: () => listGlobalSkills(agentId),
	});

export const globalAgentEnvVarsQueryOptions = (agentId: string) =>
	queryOptions({
		queryKey: ["global-agents", agentId, "env-vars"],
		queryFn: () => listGlobalEnvVars(agentId),
	});

// Fetched once (no polling) — kept live afterward via useProjectRealtime's
// direct cache update on "agent.acp_bridge.status" events (published by
// services/agent-runner's internal/acpbridge on every bridge connect/disconnect).
export const acpBridgeStatusQueryOptions = (
	projectId: string,
	agentId: string,
	options?: { enabled?: boolean },
) =>
	queryOptions({
		queryKey: ["projects", projectId, "agents", agentId, "acp-bridge-status"],
		queryFn: () => getAcpBridgeStatus(projectId, agentId),
		enabled: options?.enabled ?? true,
	});

// Global-agent sibling of acpBridgeStatusQueryOptions. Unlike the
// project-scoped one, this has no live socket-driven update — a global
// agent's bridge status event currently has no per-agent room to route to
// (see services/agent-runner's internal/acpbridge) — so it's fetch-once only.
export const globalAcpBridgeStatusQueryOptions = (
	agentId: string,
	options?: { enabled?: boolean },
) =>
	queryOptions({
		queryKey: ["global-agents", agentId, "acp-bridge-status"],
		queryFn: () => getGlobalAcpBridgeStatus(agentId),
		enabled: options?.enabled ?? true,
	});

// No refetchInterval: kept live via useProjectRealtime's socket-driven
// invalidation of the ["projects", projectId, "conversations"] prefix on
// every "agent.*" event instead of polling. Cursor-paginated — each page
// carries the opaque cursor to resume after its last item, so fetchNextPage
// just forwards the backend's next_cursor until it comes back null.
export type ConversationFilters = Omit<
	ListConversationsOptions,
	"cursor" | "pageSize"
>;

export const conversationsQueryOptions = (
	projectId: string,
	filters: ConversationFilters = {},
) =>
	infiniteQueryOptions({
		queryKey: ["projects", projectId, "conversations", filters],
		queryFn: ({ pageParam }: { pageParam: string | undefined }) =>
			listConversations(projectId, {
				...filters,
				cursor: pageParam,
				pageSize: CONVERSATIONS_PAGE_SIZE,
			}),
		initialPageParam: undefined as string | undefined,
		getNextPageParam: (lastPage: ConversationListResult) =>
			lastPage.next_cursor ?? undefined,
	});

export const conversationQueryOptions = (
	projectId: string,
	conversationId: string,
) =>
	queryOptions({
		queryKey: ["projects", projectId, "conversations", conversationId],
		queryFn: () => getConversation(projectId, conversationId),
	});

export const conversationEventsQueryOptions = (
	projectId: string,
	conversationId: string,
) =>
	queryOptions({
		queryKey: [
			"projects",
			projectId,
			"conversations",
			conversationId,
			"events",
		],
		queryFn: () => listConversationEvents(projectId, conversationId),
	});

export const chatSessionsQueryOptions = (projectId: string, agentId: string) =>
	queryOptions({
		queryKey: ["projects", projectId, "agents", agentId, "chat-sessions"],
		queryFn: () => listChatSessions(projectId, agentId),
	});

// ── Global Agent / Global Chat Query Options ────────────────────────────────
//
// Separate ["global-agents", ...] / ["global-chat", ...] cache-key
// namespaces — deliberately not nested under ["projects", ...] since a
// global agent/conversation has no projectId to key off.

/** Key prefix of every cached global-agent query (lists, chattable lists and
 *  single agents) — invalidate it after a global agent changes. */
export const globalAgentsKey = ["global-agents"] as const;

export const globalAgentsInfiniteQueryOptions = (search = "") =>
	infiniteQueryOptions({
		queryKey: [...globalAgentsKey, "list", search] as const,
		queryFn: ({ pageParam }: { pageParam: string | undefined }) =>
			listGlobalAgents({ search, cursor: pageParam }),
		initialPageParam: undefined as string | undefined,
		getNextPageParam: (lastPage: AgentPage) =>
			lastPage.next_cursor ?? undefined,
	});

export const chattableAgentsInfiniteQueryOptions = (search = "") =>
	infiniteQueryOptions({
		queryKey: [...globalAgentsKey, "chattable", search] as const,
		queryFn: ({ pageParam }: { pageParam: string | undefined }) =>
			listChattableAgents({ search, cursor: pageParam }),
		initialPageParam: undefined as string | undefined,
		getNextPageParam: (lastPage: ChattableAgentPage) =>
			lastPage.next_cursor ?? undefined,
	});

export const globalAgentQueryOptions = (agentId: string) =>
	queryOptions({
		queryKey: ["global-agents", agentId],
		queryFn: () => getGlobalAgent(agentId),
	});

export const globalChatSessionsQueryOptions = (agentId: string) =>
	queryOptions({
		queryKey: ["global-chat", "agents", agentId, "chat-sessions"],
		queryFn: () => listGlobalChatSessions(agentId),
	});

// No refetchInterval: kept live via useGlobalAgentRealtime's socket-driven
// invalidation of the ["global-chat", "conversations"] prefix, same
// mechanism as conversationsQueryOptions above.
export const globalConversationsQueryOptions = (
	filters: ConversationFilters = {},
) =>
	infiniteQueryOptions({
		queryKey: ["global-chat", "conversations", filters],
		queryFn: ({ pageParam }: { pageParam: string | undefined }) =>
			listGlobalConversations({
				...filters,
				cursor: pageParam,
				pageSize: CONVERSATIONS_PAGE_SIZE,
			}),
		initialPageParam: undefined as string | undefined,
		getNextPageParam: (lastPage: ConversationListResult) =>
			lastPage.next_cursor ?? undefined,
	});

export const globalConversationQueryOptions = (conversationId: string) =>
	queryOptions({
		queryKey: ["global-chat", "conversations", conversationId],
		queryFn: () => getGlobalConversation(conversationId),
	});

// Dialogs (see listChatDialogs above) are paginated and filtered exactly like
// the conversation lists, so these two mirror conversationsQueryOptions/
// globalConversationsQueryOptions. Their keys deliberately nest *inside* the
// ["projects", projectId, "conversations"] / ["global-chat", "conversations"]
// prefixes, which is what makes every existing realtime, rename and delete
// invalidation of those prefixes refresh the dialogs list too — no call site
// had to learn about a second list. "dialogs" can never collide with the
// conversation-id segment next to it: those ids are UUIDs.
export const dialogsQueryOptions = (
	projectId: string,
	filters: ConversationFilters = {},
) =>
	infiniteQueryOptions({
		queryKey: ["projects", projectId, "conversations", "dialogs", filters],
		queryFn: ({ pageParam }: { pageParam: string | undefined }) =>
			listChatDialogs(projectId, {
				...filters,
				cursor: pageParam,
				pageSize: CONVERSATIONS_PAGE_SIZE,
			}),
		initialPageParam: undefined as string | undefined,
		getNextPageParam: (lastPage: ConversationListResult) =>
			lastPage.next_cursor ?? undefined,
	});

export const globalDialogsQueryOptions = (filters: ConversationFilters = {}) =>
	infiniteQueryOptions({
		queryKey: ["global-chat", "conversations", "dialogs", filters],
		queryFn: ({ pageParam }: { pageParam: string | undefined }) =>
			listGlobalChatDialogs({
				...filters,
				cursor: pageParam,
				pageSize: CONVERSATIONS_PAGE_SIZE,
			}),
		initialPageParam: undefined as string | undefined,
		getNextPageParam: (lastPage: ConversationListResult) =>
			lastPage.next_cursor ?? undefined,
	});

// Must stay outside both ["projects", …] and ["global-chat", …]: the realtime
// hooks invalidate those prefixes, which would reset this entry.
export const conversationEventsTailKey = (conversationId: string) => [
	"conversation-events-tail",
	conversationId,
];

/**
 * Notification channel, not a fetched data source: the realtime hooks write
 * directly into this cache entry (via `applyRealtimeAgentEvent` below) and
 * `useConversationEventWindow` merges `events` on top of whatever it has
 * paginated in from the server, so a live reply can render without an HTTP
 * round trip per event. `events` only ever holds the events not yet folded
 * into a real fetched page — it's pruned there, not here.
 */
export type ConversationEventsTail = {
	tick: number;
	index: number | null;
	events: AgentConversationEvent[];
};

const CONVERSATION_EVENTS_TAIL_INITIAL: ConversationEventsTail = {
	tick: 0,
	index: null,
	events: [],
};

export const conversationEventsTailQueryOptions = (conversationId: string) =>
	queryOptions({
		queryKey: conversationEventsTailKey(conversationId),
		// Never fetched: a refetch would replace the signal with the initial value.
		queryFn: (): ConversationEventsTail => CONVERSATION_EVENTS_TAIL_INITIAL,
		enabled: false,
		initialData: CONVERSATION_EVENTS_TAIL_INITIAL,
		staleTime: Number.POSITIVE_INFINITY,
		gcTime: Number.POSITIVE_INFINITY,
	});

/**
 * Applies one realtime `agent.*` message to `conversationId`'s tail cache —
 * shared by useProjectRealtime and useGlobalAgentRealtime so the two don't
 * carry two hand-copied versions of this logic.
 *
 * services/agent-runner's `persistAndPublish` (internal/handler/handler.go)
 * now puts the *full* row — id, event_type, event_source, payload,
 * created_at — on every persisted event's realtime message, not just its
 * index. When that's present, this appends a real `AgentConversationEvent`
 * onto the tail's `events` array — `useConversationEventWindow` renders it
 * immediately, no `GET .../events` needed. A message with no `id` (a
 * status-only notification like `agent.conversation.paused`, which was
 * never a discrete row) just bumps `tick` so observers re-render; the
 * caller is expected to trigger a real reconciling fetch for those instead
 * — see useProjectRealtime's own handling.
 *
 * Returns the parsed `conversationId` and whether `payload` carried a
 * persisted event, or `null` if the message had no `conversation_id` at
 * all to key the cache on.
 */
export function applyRealtimeAgentEvent(
	queryClient: QueryClient,
	payload: Record<string, unknown>,
): { conversationId: string; isPersistedEvent: boolean } | null {
	const conversationId =
		typeof payload.conversation_id === "string"
			? payload.conversation_id
			: null;
	if (!conversationId) return null;

	const eventId = typeof payload.id === "string" ? payload.id : null;
	const eventIndex = Number.parseInt(String(payload.event_index ?? ""), 10);
	const isPersistedEvent = Number.isFinite(eventIndex);

	queryClient.setQueryData(
		conversationEventsTailKey(conversationId),
		(prev: ConversationEventsTail | undefined): ConversationEventsTail => {
			const base = prev ?? CONVERSATION_EVENTS_TAIL_INITIAL;
			if (!isPersistedEvent || !eventId) {
				return { ...base, tick: base.tick + 1 };
			}
			const index = Math.max(base.index ?? -1, eventIndex);
			// Already have it — a Socket.IO reconnect can replay a message
			// already applied before the disconnect.
			if (base.events.some((e) => e.id === eventId)) {
				return { ...base, tick: base.tick + 1, index };
			}
			const liveEvent: AgentConversationEvent = {
				id: eventId,
				conversation_id: conversationId,
				event_index: eventIndex,
				event_type:
					typeof payload.event_type === "string" ? payload.event_type : "",
				event_source:
					payload.event_source === "user" || payload.event_source === "system"
						? payload.event_source
						: "agent",
				payload:
					payload.payload && typeof payload.payload === "object"
						? (payload.payload as Record<string, unknown>)
						: {},
				created_at:
					typeof payload.created_at === "string"
						? payload.created_at
						: new Date().toISOString(),
			};
			return {
				tick: base.tick + 1,
				index,
				events: [...base.events, liveEvent].sort(
					(a, b) => a.event_index - b.event_index,
				),
			};
		},
	);

	return { conversationId, isPersistedEvent };
}

/**
 * One window of a conversation's events, paged by cursor in both
 * directions — the same opaque-cursor concept conversationsQueryOptions and
 * epicTasksInfiniteQueryOptions use for next_cursor, extended with a
 * prev_cursor since this reader opens on the tail and grows outward in both
 * directions rather than listing forward from page one.
 *
 * Keyed outside ["projects", …] and ["global-chat", …] on purpose: an infinite
 * query refetches every page it holds, so an incidental prefix invalidation
 * would re-read the whole stream. Nothing may refetch this implicitly, hence the
 * infinite stale time.
 */
export const conversationEventWindowKey = (conversationId: string) => [
	"conversation-event-window",
	conversationId,
];

export const conversationEventWindowInfiniteOptions = ({
	projectId,
	conversationId,
	/** Highest index realtime has reported, which can be ahead of a page's
	 *  own `total` — see ConversationEventPage['next_cursor']. */
	tailIndex,
	pageSize = CONVERSATION_EVENTS_PAGE_SIZE,
}: {
	projectId?: string | undefined;
	conversationId: string;
	tailIndex: number | null;
	pageSize?: number;
}) =>
	infiniteQueryOptions({
		queryKey: conversationEventWindowKey(conversationId),
		queryFn: ({ pageParam }: { pageParam: ConversationEventWindowParam }) =>
			projectId === undefined
				? listGlobalConversationEventWindow(conversationId, pageParam)
				: listConversationEventWindow(projectId, conversationId, pageParam),
		// No cursor: opens on the newest page, without needing to already know
		// how many events the conversation holds.
		initialPageParam: { limit: pageSize } as ConversationEventWindowParam,
		getPreviousPageParam: (
			firstPage,
		): ConversationEventWindowParam | undefined =>
			firstPage.prev_cursor
				? { before: firstPage.prev_cursor, limit: pageSize }
				: undefined,
		getNextPageParam: (lastPage): ConversationEventWindowParam | undefined => {
			// No cursor means an empty page (see ConversationEventPage) — the
			// server has nothing to resume from, whatever the counts say.
			if (!lastPage.next_cursor) return undefined;
			const lastEvent = lastPage.items.at(-1);
			const loadedThrough = (lastEvent?.event_index ?? -1) + 1;
			const known = Math.max(lastPage.total, (tailIndex ?? -1) + 1);
			return loadedThrough < known
				? { after: lastPage.next_cursor, limit: pageSize }
				: undefined;
		},
		staleTime: Number.POSITIVE_INFINITY,
		refetchOnWindowFocus: false,
		refetchOnReconnect: false,
	});

export const globalConversationEventsQueryOptions = (conversationId: string) =>
	queryOptions({
		queryKey: ["global-chat", "conversations", conversationId, "events"],
		queryFn: () => listGlobalConversationEvents(conversationId),
	});

// ── Activity Feed ────────────────────────────────────────────────────────────

export type AgentActivitySourceType = "task" | "doc";

export interface AgentActivity {
	id: string;
	source_type: AgentActivitySourceType;
	source_id: string;
	source_title: string;
	// True when the linked task/doc has since been deleted — the activity
	// (including the delete action itself) stays in the feed, but the UI
	// shouldn't link to a source that no longer resolves.
	source_deleted: boolean;
	activity_type: string;
	// Heterogeneous by source_type (task activity content vs doc activity
	// content have different shapes) — callers narrow it per-row using
	// source_type before passing to activityDescription/describeDocActivity.
	content: unknown;
	created_at: string;
	updated_at: string;
}

export interface AgentActivityListResult {
	items: AgentActivity[];
	page_size: number;
	next_cursor: string | null;
}

export const AGENT_ACTIVITIES_PAGE_SIZE = 20;

export interface ListAgentActivitiesOptions {
	sourceTypes?: AgentActivitySourceType[];
	/** Local calendar dates ("YYYY-MM-DD") — see ListConversationsOptions above. */
	createdAfter?: string;
	createdBefore?: string;
	/** Free-text search matched server-side against the linked task/doc title and activity content. */
	search?: string;
	cursor?: string;
	pageSize?: number;
}

function buildAgentActivityQueryParams(opts: ListAgentActivitiesOptions = {}) {
	const params: Record<string, string | number> = {};
	params.page_size = opts.pageSize ?? AGENT_ACTIVITIES_PAGE_SIZE;
	if (opts.cursor) params.cursor = opts.cursor;
	if (opts.sourceTypes && opts.sourceTypes.length > 0)
		params.type = opts.sourceTypes.join(",");
	if (opts.createdAfter)
		params.created_after = localDateStartISO(opts.createdAfter);
	if (opts.createdBefore)
		params.created_before = localDateExclusiveEndISO(opts.createdBefore);
	if (opts.search?.trim()) params.search = opts.search.trim();
	return params;
}

export async function listAgentActivities(
	projectId: string,
	agentId: string,
	options?: ListAgentActivitiesOptions,
): Promise<AgentActivityListResult> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<AgentActivityListResult>
	>(`/projects/${projectId}/agents/${agentId}/activities`, {
		params: buildAgentActivityQueryParams(options),
	});
	return data.data;
}

// Cursor-paginated the same way conversationsQueryOptions is (see above) —
// not nested under the ["projects", projectId, "agents", ...] prefix so that
// task.*/doc.* realtime invalidation (use-project-realtime.ts) can target
// every agent's activity feed at once without also invalidating agent
// detail/mcp-servers/skills/env-vars caches.
export type AgentActivityFilters = Omit<
	ListAgentActivitiesOptions,
	"cursor" | "pageSize"
>;

export const agentActivitiesQueryOptions = (
	projectId: string,
	agentId: string,
	filters: AgentActivityFilters = {},
) =>
	infiniteQueryOptions({
		queryKey: ["projects", projectId, "agentActivities", agentId, filters],
		queryFn: ({ pageParam }: { pageParam: string | undefined }) =>
			listAgentActivities(projectId, agentId, {
				...filters,
				cursor: pageParam,
				pageSize: AGENT_ACTIVITIES_PAGE_SIZE,
			}),
		initialPageParam: undefined as string | undefined,
		getNextPageParam: (lastPage: AgentActivityListResult) =>
			lastPage.next_cursor ?? undefined,
	});

// ── LLM Models ────────────────────────────────────────────────────────────────

export interface LLMProviderInfo {
	models: string[];
	base_url: string | null;
}

export interface LLMModelsResponse {
	[provider: string]: LLMProviderInfo;
}

export async function listLLMModels(): Promise<LLMModelsResponse> {
	const { data } =
		await apiClient.instance.get<LLMModelsResponse>("/agents/llm-models");
	return data;
}

export const llmModelsQueryOptions = queryOptions({
	queryKey: ["agents", "llm-models"],
	queryFn: listLLMModels,
	staleTime: 30 * 1000, // Superadmin catalog edits should reach other users promptly.
});

// ── Helpers ───────────────────────────────────────────────────────────────────

export const CONVERSATION_STATUS_LABELS: Record<ConversationStatus, string> = {
	queued: "Queued",
	running: "Running",
	paused: "Waiting for reply",
	finished: "Finished",
	failed: "Failed",
	stopped: "Stopped",
};

export const CONVERSATION_STATUS_COLORS: Record<ConversationStatus, string> = {
	queued: "text-muted-foreground",
	running: "text-blue-500",
	paused: "text-amber-500",
	finished: "text-emerald-500",
	failed: "text-destructive",
	stopped: "text-muted-foreground",
};

export const CONVERSATION_TRIGGER_TYPE_LABELS: Record<
	ConversationTriggerType,
	string
> = {
	task_assigned: "Task Assigned",
	comment_mention: "Comment Mention",
	chat_message: "Chat Message",
	description_write: "Description Write",
	automation_message: "Automation",
};
