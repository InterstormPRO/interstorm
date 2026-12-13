import {
	type APIRequest,
	type APIRequestContext,
	expect,
	type Page,
} from "@playwright/test";

type Playwright = { request: Pick<APIRequest, "newContext"> };

export const BASE_URL = process.env.E2E_BASE_URL ?? "http://localhost";
export const API_URL = `${BASE_URL}/api/v1`;
export const USERNAME = process.env.E2E_USERNAME ?? "admin";
export const PASSWORD = process.env.E2E_PASSWORD ?? "e2e-admin-password";

const TEMP_PASSWORD = "TempPassword123!";
export const RESTRICTED_PASSWORD = "E2eRestricted123!";

/**
 * mock-llm's OpenAI-compatible endpoint as the API container sees it. A chat
 * agent pointing here gets an answer in milliseconds with no provider call: the
 * service parses the request's prompt and replies with whatever it finds (see
 * scripts/perf/mock-llm.py), which is what the journey specs assert on.
 */
export const MOCK_LLM_BASE_URL =
	process.env.E2E_MOCK_LLM_URL ?? "http://mock-llm:8000/v1";

export function newRunId(): string {
	return Date.now().toString(36).slice(-5).toUpperCase();
}

export async function authRequest(request: APIRequestContext): Promise<void> {
	const response = await request.post(`${API_URL}/auth/login`, {
		data: { username: USERNAME, password: PASSWORD, rememberMe: false },
	});
	expect(response.ok()).toBeTruthy();
}

/**
 * Waits for the login form after a navigation. The app shell occasionally boots
 * to a blank page while the API is busy with other workers; one reload fixes it.
 */
export async function ensureLoginForm(page: Page): Promise<void> {
	try {
		await page
			.getByRole("textbox", { name: "Username" })
			.waitFor({ state: "visible", timeout: 10_000 });
	} catch {
		await page.reload();
	}
}

export async function signIn(
	page: Page,
	username = USERNAME,
	password = PASSWORD,
): Promise<void> {
	await page.goto(`${BASE_URL}/`);
	await ensureLoginForm(page);
	await page.getByRole("textbox", { name: "Username" }).fill(username);
	await page.getByRole("textbox", { name: "Password" }).fill(password);
	await page.getByRole("button", { name: "Sign in" }).click();
	await expect(
		page.getByRole("heading", { name: /Good (morning|afternoon|evening)/i }),
	).toBeVisible();
}

async function listAllPages<T>(
	request: APIRequestContext,
	path: string,
): Promise<T[]> {
	const all: T[] = [];
	for (let page = 1; ; page++) {
		const response = await request.get(
			`${API_URL}${path}?page=${page}&page_size=100`,
		);
		if (!response.ok()) break;
		const body = await response.json();
		const items: T[] = body?.data?.items ?? [];
		if (items.length === 0) break;
		all.push(...items);
		const {
			page: current,
			page_size,
			total,
		} = body.data as {
			page: number;
			page_size: number;
			total: number;
		};
		if (current * page_size >= total) break;
	}
	return all;
}

// ─── Projects ────────────────────────────────────────────────────────────────

export async function cleanupProjectsByPrefix(
	request: APIRequestContext,
	prefix: string,
): Promise<void> {
	await authRequest(request);
	const projects = await listAllPages<{ id: string; name: string }>(
		request,
		"/projects",
	);
	await Promise.all(
		projects
			.filter((p) => p.name.startsWith(prefix))
			.map((p) => request.delete(`${API_URL}/projects/${p.id}`)),
	);
}

export async function createProject(
	request: APIRequestContext,
	name: string,
): Promise<string> {
	const response = await request.post(`${API_URL}/projects`, {
		data: { name },
	});
	expect(response.ok()).toBeTruthy();
	const body = await response.json();
	return body.data.id as string;
}

export interface ApiRole {
	id: string;
	name: string;
	description?: string;
	project_id: string | null;
	is_system?: boolean;
	is_default?: boolean;
}

/**
 * The id of the role called `roleName` that belongs to `projectId`. Every
 * project starts with the roles Admin, Analyst, Editor and Viewer, owned by the
 * project (the project's role list can also show platform roles, which are not
 * what this means).
 */
export async function projectRoleIdByName(
	request: APIRequestContext,
	projectId: string,
	roleName: string,
): Promise<string> {
	const response = await request.get(
		`${API_URL}/projects/${projectId}/roles?page_size=100&search=${encodeURIComponent(roleName)}`,
	);
	expect(response.ok()).toBeTruthy();
	const roles: ApiRole[] = (await response.json()).data.items ?? [];
	const role = roles.find(
		(r) => r.project_id === projectId && r.name === roleName,
	);
	expect(role, `project role ${roleName} exists`).toBeTruthy();
	return role?.id ?? "";
}

/** The id of a project's built-in Admin role (the one its creator holds). */
export async function firstProjectRoleId(
	request: APIRequestContext,
	projectId: string,
): Promise<string> {
	return projectRoleIdByName(request, projectId, "Admin");
}

// ─── Users / roles ───────────────────────────────────────────────────────────

export interface PolicyStatement {
	/** Optional label, shown when a request is simulated. */
	sid?: string;
	effect: "Allow" | "Deny";
	actions: string[];
	resources: string[];
	conditions?: Record<string, Record<string, unknown>>;
}

export interface RolePolicy {
	version: string;
	statements: PolicyStatement[];
}

export const POLICY_VERSION = "2026-10-01";

/** The resources the role editor's simple view writes for a workspace role. */
const PLATFORM_RESOURCES = [
	"user",
	"user/*",
	"role",
	"role/*",
	"plugin",
	"plugin/*",
	"settings",
	"sso",
	"agent",
	"agent/*",
	"service_account",
	"service_account/*",
	"git_identity/*",
	"project",
];

/**
 * The policy a role gets from the editor's simple view when exactly `actions`
 * are switched on: one Allow statement over the workspace resources (or, for a
 * project role, over everything in that project). `*` is full access.
 */
export function allowPolicy(
	actions: string[],
	scope: { projectId?: string } = {},
): RolePolicy {
	if (actions.length === 0) {
		return { version: POLICY_VERSION, statements: [] };
	}
	// A project role may only name resources inside its own project:
	// "project/<projectId>/*" is what the role editor writes for it.
	const resources = scope.projectId
		? [`project/${scope.projectId}/*`]
		: actions.includes("*")
			? ["*"]
			: PLATFORM_RESOURCES;
	return {
		version: POLICY_VERSION,
		statements: [{ effect: "Allow", actions, resources }],
	};
}

/** The actions switched on in a `{ action: boolean }` map. */
export function grantedActions(permissions: Record<string, boolean>): string[] {
	return Object.keys(permissions).filter((key) => permissions[key]);
}

export async function createGlobalRole(
	request: APIRequestContext,
	name: string,
	policy: RolePolicy,
): Promise<ApiRole> {
	const response = await request.post(`${API_URL}/admin/roles`, {
		data: { name, description: "", policy },
	});
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data as ApiRole;
}

export async function createProjectRole(
	request: APIRequestContext,
	projectId: string,
	name: string,
	policy: RolePolicy,
	description = "",
): Promise<ApiRole> {
	const response = await request.post(
		`${API_URL}/projects/${projectId}/roles`,
		{ data: { name, description, policy } },
	);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data as ApiRole;
}

/** The id of the workspace role called `roleName` (built-ins: SUPER_ADMIN, ADMIN, USER). */
export async function globalRoleIdByName(
	request: APIRequestContext,
	roleName: string,
): Promise<string> {
	const list = await request.get(
		`${API_URL}/admin/roles?page_size=100&search=${encodeURIComponent(roleName)}`,
	);
	expect(list.ok()).toBeTruthy();
	const roles: ApiRole[] = (await list.json()).data.items ?? [];
	const role = roles.find((r) => r.name === roleName);
	expect(role, `global role ${roleName} exists`).toBeTruthy();
	return role?.id ?? "";
}

/**
 * Sets the workspace roles a user holds, by name. A user holds any number of
 * roles; this replaces the whole set (`roles:assign`), so the user ends up with
 * exactly these.
 */
export async function assignGlobalRoles(
	request: APIRequestContext,
	userId: string,
	roleNames: string[],
): Promise<void> {
	const roleIds = await Promise.all(
		roleNames.map((name) => globalRoleIdByName(request, name)),
	);
	const assigned = await request.put(`${API_URL}/admin/users/${userId}/roles`, {
		data: { role_ids: roleIds },
	});
	expect(assigned.ok()).toBeTruthy();
}

/** Sets a user's one workspace role by name. */
export async function assignGlobalRole(
	request: APIRequestContext,
	userId: string,
	roleName: string,
): Promise<void> {
	await assignGlobalRoles(request, userId, [roleName]);
}

/**
 * Sets the workspace roles a global agent holds, by name, on the agent's own
 * endpoint (`agents:write` + `roles:assign`): creating an agent never carries
 * any, it starts with the default role.
 */
export async function bindGlobalAgentRole(
	request: APIRequestContext,
	agentId: string,
	roleName: string,
): Promise<void> {
	const bound = await request.put(`${API_URL}/admin/agents/${agentId}/roles`, {
		data: { role_ids: [await globalRoleIdByName(request, roleName)] },
	});
	expect(bound.ok()).toBeTruthy();
}

/** Replaces the roles a project member holds in that project. */
export async function replaceMemberRoles(
	request: APIRequestContext,
	projectId: string,
	memberId: string,
	roleIds: string[],
): Promise<void> {
	const response = await request.put(
		`${API_URL}/projects/${projectId}/members/${memberId}/roles`,
		{ data: { role_ids: roleIds } },
	);
	expect(response.ok()).toBeTruthy();
}

/** Adds a user to a project with the given roles; returns the member id. */
export async function addProjectMember(
	request: APIRequestContext,
	projectId: string,
	userId: string,
	roleIds: string[],
): Promise<string> {
	const response = await request.post(
		`${API_URL}/projects/${projectId}/members`,
		{ data: { user_id: userId, role_ids: roleIds } },
	);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data.id as string;
}

export async function createUserWithPassword(
	request: APIRequestContext,
	playwright: Playwright,
	user: { username: string; fullName: string; roles?: string[] },
): Promise<string> {
	const created = await request.post(`${API_URL}/admin/users`, {
		data: {
			username: user.username,
			full_name: user.fullName,
			password: TEMP_PASSWORD,
		},
	});
	expect(created.ok()).toBeTruthy();
	const userId = (await created.json()).data.id as string;
	if (user.roles && user.roles.length > 0) {
		await assignGlobalRoles(request, userId, user.roles);
	}

	// A freshly created account must change its temporary password before
	// it can do anything else; do that over the API so UI tests can sign in
	// directly with RESTRICTED_PASSWORD.
	const userContext = await playwright.request.newContext();
	try {
		const login = await userContext.post(`${API_URL}/auth/login`, {
			data: {
				username: user.username,
				password: TEMP_PASSWORD,
				rememberMe: false,
			},
		});
		expect(login.ok()).toBeTruthy();
		const changed = await userContext.patch(`${API_URL}/users/me/password`, {
			data: {
				current_password: TEMP_PASSWORD,
				new_password: RESTRICTED_PASSWORD,
			},
		});
		expect(changed.ok()).toBeTruthy();
	} finally {
		await userContext.dispose();
	}
	return userId;
}

export async function cleanupUsersByPrefix(
	request: APIRequestContext,
	prefix: string,
): Promise<void> {
	await authRequest(request);
	const users = await listAllPages<{ id: string; username: string }>(
		request,
		"/admin/users",
	);
	await Promise.all(
		users
			.filter((u) => u.username.startsWith(prefix))
			.map((u) => request.delete(`${API_URL}/admin/users/${u.id}`)),
	);
}

export async function cleanupGlobalRolesByPrefix(
	request: APIRequestContext,
	prefix: string,
): Promise<void> {
	await authRequest(request);
	const response = await request.get(
		`${API_URL}/admin/roles?page_size=100&search=${encodeURIComponent(prefix)}`,
	);
	if (!response.ok()) return;
	const roles: Array<{ id: string; name: string }> =
		(await response.json()).data.items ?? [];
	await Promise.all(
		roles
			.filter((r) => r.name.startsWith(prefix))
			.map((r) => request.delete(`${API_URL}/admin/roles/${r.id}`)),
	);
}

/**
 * Creates a user whose only workspace role grants exactly `permissions`, a map
 * of IAM actions ("users:read", "roles:*") to true.
 */
export async function createUserWithGlobalPermissions(
	request: APIRequestContext,
	playwright: Playwright,
	opts: {
		username: string;
		roleName: string;
		permissions: Record<string, boolean>;
	},
): Promise<void> {
	await createGlobalRole(
		request,
		opts.roleName,
		allowPolicy(grantedActions(opts.permissions)),
	);
	await createUserWithPassword(request, playwright, {
		username: opts.username,
		fullName: opts.username,
		roles: [opts.roleName],
	});
}

/**
 * Creates a user who is a member of `projectId` whose only role there grants
 * `permissions`, a map of IAM actions ("tasks:read", "agents:*") to true, plus
 * projects:read so the member can open the project. Returns the user, member
 * and role ids.
 */
export async function createUserWithProjectPermissions(
	request: APIRequestContext,
	playwright: Playwright,
	opts: {
		projectId: string;
		username: string;
		roleName: string;
		permissions: Record<string, boolean>;
	},
): Promise<{ userId: string; memberId: string; roleId: string }> {
	const userId = await createUserWithPassword(request, playwright, {
		username: opts.username,
		fullName: opts.username,
	});
	const role = await createProjectRole(
		request,
		opts.projectId,
		opts.roleName,
		// Opening the project needs projects:read on it, which only a role can
		// give (the built-in project roles all include it); keep it so that a
		// role "granting exactly" the permissions under test still lets the
		// member in.
		allowPolicy(
			[...new Set(["projects:read", ...grantedActions(opts.permissions)])],
			{ projectId: opts.projectId },
		),
	);
	const memberId = await addProjectMember(request, opts.projectId, userId, [
		role.id,
	]);
	return { userId, memberId, roleId: role.id };
}

/**
 * A policy that denies `actions` on one agent or environment of a project.
 * Restricting a resource is nothing special: it is an ordinary role with a
 * Deny statement, and Deny always wins over whatever other roles allow. The
 * trailing `/*` also covers what hangs off the resource (chat sessions, SSH
 * keys, port forwards).
 */
export function denyResourcePolicy(
	projectId: string,
	kind: "agent" | "environment",
	resourceId: string,
	actions: string[],
): RolePolicy {
	return {
		version: POLICY_VERSION,
		statements: [
			{
				effect: "Deny",
				actions,
				resources: [`project/${projectId}/${kind}/${resourceId}/*`],
			},
		],
	};
}

/**
 * Restricts an agent or environment for one member: creates a project role
 * that denies `actions` on it and adds that role to the member's roles
 * (`keepRoleIds` are the roles they hold already, which a role replacement
 * would otherwise drop).
 */
export async function denyResourceToMember(
	request: APIRequestContext,
	opts: {
		projectId: string;
		memberId: string;
		keepRoleIds: string[];
		roleName: string;
		kind: "agent" | "environment";
		resourceId: string;
		actions: string[];
	},
): Promise<ApiRole> {
	const role = await createProjectRole(
		request,
		opts.projectId,
		opts.roleName,
		denyResourcePolicy(
			opts.projectId,
			opts.kind,
			opts.resourceId,
			opts.actions,
		),
	);
	await replaceMemberRoles(request, opts.projectId, opts.memberId, [
		...opts.keepRoleIds,
		role.id,
	]);
	return role;
}

// ─── Agents ──────────────────────────────────────────────────────────────────

export interface SeededAgent {
	id: string;
	name: string;
	handle: string;
	/** The agent's own project_members row — what a trigger_ai_agent automation
	 *  action targets. Absent for a global agent, which joins a project later. */
	memberId?: string;
}

export function handleFor(name: string): string {
	return name
		.toLowerCase()
		.replace(/[^a-z0-9]+/g, "-")
		.replace(/^-+|-+$/g, "");
}

export type SeededAgentKind = "llm" | "acp" | "chat";

/**
 * An agent's type-specific creation fields. "chat" runs every turn inside the
 * backend (no environment, no ACP client), which is why it is the only kind a
 * journey can drive end to end without a real provider — point its model API at
 * MOCK_LLM_BASE_URL and every turn still produces real conversation events.
 */
function agentTypeFields(
	kind: SeededAgentKind,
	opts: {
		llmProvider?: string;
		llmModel?: string;
		llmApiKey?: string;
		llmBaseURL?: string;
		acpProvider?: string;
	},
) {
	if (kind === "acp") {
		return {
			agent_type: "acp",
			acp_provider: opts.acpProvider ?? "claude-code",
		};
	}
	return {
		agent_type: kind,
		llm_provider: opts.llmProvider ?? "anthropic",
		llm_model: opts.llmModel ?? "claude-sonnet-4-6",
		llm_api_key: opts.llmApiKey ?? "sk-ant-e2e-placeholder-key",
		llm_base_url: opts.llmBaseURL ?? "https://api.anthropic.com",
	};
}

export async function createProjectAgent(
	request: APIRequestContext,
	projectId: string,
	name: string,
	kind: SeededAgentKind = "llm",
	opts: {
		llmProvider?: string;
		llmModel?: string;
		llmApiKey?: string;
		llmBaseURL?: string;
		acpProvider?: string;
	} = {},
): Promise<SeededAgent> {
	const response = await request.post(
		`${API_URL}/projects/${projectId}/agents`,
		{
			data: {
				name,
				handle: handleFor(name),
				role_ids: [await firstProjectRoleId(request, projectId)],
				...agentTypeFields(kind, opts),
			},
		},
	);
	expect(response.ok()).toBeTruthy();
	const agent = (await response.json()).data;
	return {
		id: agent.id,
		name,
		handle: agent.handle,
		memberId: agent.member_id ?? undefined,
	};
}

/**
 * A chat agent wired to mock-llm. Its turns really run in the backend, so the
 * reply is a persisted conversation event the UI renders — the only way a
 * journey can assert an actual answer without a provider key.
 */
export async function createMockChatAgent(
	request: APIRequestContext,
	projectId: string,
	name: string,
): Promise<SeededAgent> {
	return createProjectAgent(request, projectId, name, "chat", {
		llmProvider: "openai",
		llmModel: "mock",
		llmApiKey: "e2e-mock-llm",
		llmBaseURL: MOCK_LLM_BASE_URL,
	});
}

/**
 * PATCHes an agent. This is the only way to set the chat-only switches
 * (rag_mode, self_verify_enabled): neither is part of the create payload, so a
 * create request carrying them silently drops them.
 */
export async function updateProjectAgent(
	request: APIRequestContext,
	projectId: string,
	agentId: string,
	data: Record<string, unknown>,
): Promise<void> {
	const response = await request.patch(
		`${API_URL}/projects/${projectId}/agents/${agentId}`,
		{ data },
	);
	expect(response.ok()).toBeTruthy();
}

export async function createGlobalAgent(
	request: APIRequestContext,
	name: string,
	kind: SeededAgentKind = "llm",
	opts: {
		llmProvider?: string;
		llmModel?: string;
		llmApiKey?: string;
		llmBaseURL?: string;
		acpProvider?: string;
	} = {},
): Promise<SeededAgent> {
	const response = await request.post(`${API_URL}/admin/agents`, {
		data: { name, handle: handleFor(name), ...agentTypeFields(kind, opts) },
	});
	expect(response.ok()).toBeTruthy();
	const agent = (await response.json()).data;
	return { id: agent.id, name, handle: agent.handle };
}

export async function listGlobalAgents(request: APIRequestContext): Promise<
	Array<{
		id: string;
		name: string;
		roles?: Array<{ id: string; name: string }>;
	}>
> {
	// The list is paginated, so follow its cursor to collect every agent.
	const all: Array<{
		id: string;
		name: string;
		roles?: Array<{ id: string; name: string }>;
	}> = [];
	let cursor: string | null = null;
	do {
		const params = new URLSearchParams({ page_size: "100" });
		if (cursor) params.set("cursor", cursor);
		const response = await request.get(
			`${API_URL}/admin/agents?${params.toString()}`,
		);
		expect(response.ok()).toBeTruthy();
		const data = (await response.json()).data;
		all.push(...(data.items ?? []));
		cursor = data.next_cursor ?? null;
	} while (cursor);
	return all;
}

export async function cleanupGlobalAgentsByPrefix(
	request: APIRequestContext,
	prefix: string,
): Promise<void> {
	await authRequest(request);
	const agents = await listGlobalAgents(request);
	await Promise.all(
		agents
			.filter((a) => a.name.startsWith(prefix))
			.map((a) => request.delete(`${API_URL}/admin/agents/${a.id}`)),
	);
}

// ─── Knowledge bases ────────────────────────────────────────────────────────
//
// Bases are workspace-wide, not project-scoped: a base is a library of
// documents, and an agent reaches it only through a binding on the agent.

export interface SeededKnowledgeBase {
	id: string;
	name: string;
	description: string;
	chunk_size: number;
	chunk_overlap: number;
	document_count: number;
	chunk_count: number;
}

export async function listKnowledgeBases(
	request: APIRequestContext,
): Promise<SeededKnowledgeBase[]> {
	const response = await request.get(`${API_URL}/knowledge-bases`);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data.items;
}

export async function createKnowledgeBase(
	request: APIRequestContext,
	data: {
		name: string;
		description?: string;
		chunk_size?: number;
		chunk_overlap?: number;
	},
): Promise<SeededKnowledgeBase> {
	await authRequest(request);
	const response = await request.post(`${API_URL}/knowledge-bases`, {
		data: {
			description: "",
			chunk_size: 800,
			chunk_overlap: 150,
			...data,
		},
	});
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data;
}

/** Deletes every base whose name starts with `prefix`; the workspace may hold
 * bases created by other specs, so the filter is the only safe cleanup. */
export async function cleanupKnowledgeBasesByPrefix(
	request: APIRequestContext,
	prefix: string,
): Promise<void> {
	await authRequest(request);
	const bases = await listKnowledgeBases(request);
	await Promise.all(
		bases
			.filter((b) => b.name.startsWith(prefix))
			.map((b) => request.delete(`${API_URL}/knowledge-bases/${b.id}`)),
	);
}

// ─── SQL connections ────────────────────────────────────────────────────────
//
// Connections are workspace-wide, like knowledge bases: an agent reaches one
// only through a binding on the agent, never through the connection itself.

export interface SeededSqlConnection {
	id: string;
	name: string;
	engine: "postgresql" | "mysql" | "sqlserver";
	host: string;
	port: number;
	database: string;
	username: string;
	has_password: boolean;
	tls_mode: "disable" | "require";
	read_only: boolean;
}

export interface SeededSqlBinding {
	agent_id: string;
	connection_id: string;
	name: string;
	engine: string;
	enabled: boolean;
}

export async function listSqlConnections(
	request: APIRequestContext,
): Promise<SeededSqlConnection[]> {
	const response = await request.get(`${API_URL}/sql-connections`);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data.items;
}

/**
 * Creates a connection. The defaults point at nothing reachable on purpose:
 * creating one only stores it, and the test button is the only thing that
 * opens a socket.
 */
export async function createSqlConnection(
	request: APIRequestContext,
	data: {
		name: string;
		engine?: SeededSqlConnection["engine"];
		host?: string;
		port?: number;
		database?: string;
		username?: string;
		password?: string;
		tls_mode?: SeededSqlConnection["tls_mode"];
	},
): Promise<SeededSqlConnection> {
	await authRequest(request);
	const response = await request.post(`${API_URL}/sql-connections`, {
		data: {
			engine: "postgresql",
			host: "127.0.0.1",
			port: 5432,
			database: "e2e",
			username: "e2e_reader",
			password: "e2e-placeholder-password",
			tls_mode: "disable",
			...data,
		},
	});
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data;
}

/** An agent's bound connections, as the agent settings tab lists them. A
 * project agent goes through the project route, a global one through /admin. */
export async function listAgentSqlBindings(
	request: APIRequestContext,
	agentId: string,
	projectId?: string,
): Promise<SeededSqlBinding[]> {
	const path = projectId
		? `/projects/${projectId}/agents/${agentId}/sql-bindings`
		: `/admin/agents/${agentId}/sql-bindings`;
	const response = await request.get(`${API_URL}${path}`);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data.items;
}

/** Replaces an agent's connection set: every listed connection is bound and
 * every other one unbound. A chat agent is offered the sql_* tools of the
 * connections bound here — with none bound the toolset has no SQL at all. */
export async function setAgentSqlBindings(
	request: APIRequestContext,
	agentId: string,
	connectionIds: string[],
	projectId?: string,
): Promise<SeededSqlBinding[]> {
	const path = projectId
		? `/projects/${projectId}/agents/${agentId}/sql-bindings`
		: `/admin/agents/${agentId}/sql-bindings`;
	const response = await request.put(`${API_URL}${path}`, {
		data: { connection_ids: connectionIds },
	});
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data.items;
}

/** Deletes every connection whose name starts with `prefix`. */
export async function cleanupSqlConnectionsByPrefix(
	request: APIRequestContext,
	prefix: string,
): Promise<void> {
	await authRequest(request);
	const connections = await listSqlConnections(request);
	await Promise.all(
		connections
			.filter((c) => c.name.startsWith(prefix))
			.map((c) => request.delete(`${API_URL}/sql-connections/${c.id}`)),
	);
}

// ─── 1C connections ────────────────────────────────────────────────────────
//
// Same shape as the SQL ones: workspace-wide, reached by an agent only
// through a binding on the agent. Creating one only stores it — the test
// button is the only thing that talks to a publication.

export interface SeededOnecConnection {
	id: string;
	name: string;
	url: string;
	database: string;
	username: string;
	has_password: boolean;
	read_only: boolean;
}

export interface SeededOnecBinding {
	agent_id: string;
	connection_id: string;
	name: string;
	database: string;
	enabled: boolean;
}

export async function listOnecConnections(
	request: APIRequestContext,
): Promise<SeededOnecConnection[]> {
	const response = await request.get(`${API_URL}/onec-connections`);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data.items;
}

/** Creates a 1C connection. The URL points at nothing reachable on purpose. */
export async function createOnecConnection(
	request: APIRequestContext,
	data: {
		name: string;
		url?: string;
		database?: string;
		username?: string;
		password?: string;
	},
): Promise<SeededOnecConnection> {
	await authRequest(request);
	const response = await request.post(`${API_URL}/onec-connections`, {
		data: {
			url: "http://127.0.0.1:8080/e2e/odata/standard.odata",
			database: "e2e",
			username: "e2e_reader",
			password: "e2e-placeholder-password",
			...data,
		},
	});
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data;
}

/** An agent's bound 1C publications. A project agent goes through the project
 * route, a global one through /admin. */
export async function listAgentOnecBindings(
	request: APIRequestContext,
	agentId: string,
	projectId?: string,
): Promise<SeededOnecBinding[]> {
	const path = projectId
		? `/projects/${projectId}/agents/${agentId}/onec-bindings`
		: `/admin/agents/${agentId}/onec-bindings`;
	const response = await request.get(`${API_URL}${path}`);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data.items;
}

/** Deletes every 1C connection whose name starts with `prefix`. */
export async function cleanupOnecConnectionsByPrefix(
	request: APIRequestContext,
	prefix: string,
): Promise<void> {
	await authRequest(request);
	const connections = await listOnecConnections(request);
	await Promise.all(
		connections
			.filter((c) => c.name.startsWith(prefix))
			.map((c) => request.delete(`${API_URL}/onec-connections/${c.id}`)),
	);
}

// ─── Conversations ───────────────────────────────────────────────────────────

export interface SeededConversation {
	id: string;
	chatSessionId: string;
}

// A chat turn ends `paused`: the dialog waits for the next message instead of
// closing, unlike a one-shot task run, which ends `finished`.
const TERMINAL_CONVERSATION_STATUSES = [
	"finished",
	"failed",
	"stopped",
	"paused",
];

export async function startProjectChat(
	request: APIRequestContext,
	projectId: string,
	agentId: string,
	message: string,
): Promise<SeededConversation> {
	const response = await request.post(
		`${API_URL}/projects/${projectId}/agents/${agentId}/chat-sessions`,
		{ data: { message } },
	);
	expect(response.ok()).toBeTruthy();
	const { conversation, session } = (await response.json()).data;
	return { id: conversation.id, chatSessionId: session.id };
}

export async function startGlobalChat(
	request: APIRequestContext,
	agentId: string,
	message: string,
): Promise<SeededConversation> {
	const response = await request.post(
		`${API_URL}/agents/${agentId}/chat-sessions`,
		{ data: { message } },
	);
	expect(response.ok()).toBeTruthy();
	const { conversation, session } = (await response.json()).data;
	return { id: conversation.id, chatSessionId: session.id };
}

/**
 * Polls a conversation until it reaches a terminal status: `paused` for a chat
 * turn that answered, `finished`/`failed`/`stopped` for a one-shot run.
 */
export async function waitForConversationTerminal(
	request: APIRequestContext,
	conversationPath: string,
): Promise<string> {
	let status = "";
	await expect
		.poll(
			async () => {
				const response = await request.get(`${API_URL}${conversationPath}`);
				status = (await response.json()).data?.status ?? "";
				return TERMINAL_CONVERSATION_STATUSES.includes(status);
			},
			{ timeout: 90_000, intervals: [1_000, 2_000] },
		)
		.toBe(true);
	return status;
}

export async function listProjectConversationIds(
	request: APIRequestContext,
	projectId: string,
): Promise<string[]> {
	const response = await request.get(
		`${API_URL}/projects/${projectId}/conversations?page_size=100`,
	);
	expect(response.ok()).toBeTruthy();
	const items: Array<{ id: string }> = (await response.json()).data.items ?? [];
	return items.map((c) => c.id);
}

/**
 * Starts a project-scoped dialog: a source_channel='chat' conversation with no
 * chat session, shared with the whole project and titled after its first
 * message (see agent.CreateChatDialog). Returns the conversation id.
 */
export async function createProjectChatDialog(
	request: APIRequestContext,
	projectId: string,
	agentId: string,
	message: string,
	opts: { codeInterpreter?: boolean } = {},
): Promise<string> {
	const response = await request.post(
		`${API_URL}/projects/${projectId}/chat/dialogs`,
		{
			data: {
				agent_id: agentId,
				message,
				...(opts.codeInterpreter ? { code_interpreter: true } : {}),
			},
		},
	);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data.id as string;
}

export interface SeededConversationDetail extends SeededConversationSummary {
	escalated_agent_id?: string | null;
	code_interpreter?: boolean;
	error_message?: string | null;
	total_tokens?: number;
}

export async function getProjectConversation(
	request: APIRequestContext,
	projectId: string,
	conversationId: string,
): Promise<SeededConversationDetail> {
	const response = await request.get(
		`${API_URL}/projects/${projectId}/conversations/${conversationId}`,
	);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data;
}

/** createProjectChatDialog's workspace-level sibling: private to its creator. */
export async function createGlobalChatDialog(
	request: APIRequestContext,
	agentId: string,
	message: string,
): Promise<string> {
	const response = await request.post(`${API_URL}/agents/chat/dialogs`, {
		data: { agent_id: agentId, message },
	});
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data.id as string;
}

/** Ids of the project's dialogs — the list the legacy conversations one excludes. */
export async function listProjectChatDialogIds(
	request: APIRequestContext,
	projectId: string,
): Promise<string[]> {
	const response = await request.get(
		`${API_URL}/projects/${projectId}/chat/dialogs?page_size=100`,
	);
	expect(response.ok()).toBeTruthy();
	const items: Array<{ id: string }> = (await response.json()).data.items ?? [];
	return items.map((c) => c.id);
}

/** Ids of the caller's own workspace dialogs. */
export async function listGlobalChatDialogIds(
	request: APIRequestContext,
): Promise<string[]> {
	const response = await request.get(
		`${API_URL}/agents/chat/dialogs?page_size=100`,
	);
	expect(response.ok()).toBeTruthy();
	const items: Array<{ id: string }> = (await response.json()).data.items ?? [];
	return items.map((c) => c.id);
}

/**
 * Soft-deletes every global conversation the admin has with an agent whose
 * name starts with `agentPrefix` — chat session runs and chat dialogs alike.
 */
export async function cleanupGlobalConversationsByAgentPrefix(
	request: APIRequestContext,
	agentPrefix: string,
): Promise<void> {
	await authRequest(request);
	// Narrow server-side by the prefix, which the search matches within names.
	const agentsResponse = await request.get(
		`${API_URL}/agents?search=${encodeURIComponent(agentPrefix)}&page_size=100`,
	);
	if (!agentsResponse.ok()) return;
	const agents: Array<{ id: string; name: string }> =
		(await agentsResponse.json()).data.items ?? [];
	const agentIds = new Set(
		agents.filter((a) => a.name.startsWith(agentPrefix)).map((a) => a.id),
	);
	if (agentIds.size === 0) return;

	// Dialogs have their own cursor-paginated list (the legacy one excludes
	// source_channel 'chat'), so both have to be walked to leave no rows behind.
	await deleteGlobalConversationsForAgents(
		request,
		"/agents/conversations",
		agentIds,
	);
	await deleteGlobalConversationsForAgents(
		request,
		"/agents/chat/dialogs",
		agentIds,
	);
}

async function deleteGlobalConversationsForAgents(
	request: APIRequestContext,
	path: string,
	agentIds: Set<string>,
): Promise<void> {
	let cursor: string | null = null;
	do {
		const url: string = `${API_URL}${path}?page_size=100${
			cursor ? `&cursor=${encodeURIComponent(cursor)}` : ""
		}`;
		const response = await request.get(url);
		if (!response.ok()) return;
		const data: {
			items?: Array<{ id: string; agent_id: string }>;
			next_cursor?: string | null;
		} = (await response.json()).data;
		await Promise.all(
			(data.items ?? [])
				.filter((c) => agentIds.has(c.agent_id))
				.map((c) => request.delete(`${API_URL}/agents/conversations/${c.id}`)),
		);
		cursor = data.next_cursor ?? null;
	} while (cursor);
}

// ─── Chat turns: memory, knowledge, replies ──────────────────────────────────
//
// A chat agent answers inside the backend, so a turn's whole output is its
// conversation's event log: `agent_message_chunk` carries the reply text and
// `rag_sources` the passages an auto-mode knowledge search found. These helpers
// seed a turn's inputs (a memory, a document, a binding) and read that log back.

export interface ChatConversationEvent {
	event_index: number;
	event_type: string;
	payload: {
		content?: { text?: string; type?: string };
		fragments?: Array<Record<string, unknown>>;
		stopReason?: string;
	} | null;
}

/** Saves a memory the agent carries into every later turn. */
export async function addProjectAgentMemory(
	request: APIRequestContext,
	projectId: string,
	agentId: string,
	content: string,
): Promise<void> {
	const response = await request.post(
		`${API_URL}/projects/${projectId}/agents/${agentId}/memories`,
		{ data: { content } },
	);
	expect(response.ok()).toBeTruthy();
}

/**
 * Uploads one text document to a base. Ingestion runs in the background, so the
 * document is only searchable after waitForKnowledgeDocumentReady.
 */
export async function uploadKnowledgeDocument(
	request: APIRequestContext,
	kbId: string,
	name: string,
	content: string,
): Promise<string> {
	await authRequest(request);
	const response = await request.post(
		`${API_URL}/knowledge-bases/${kbId}/documents`,
		{
			multipart: {
				file: {
					name,
					mimeType: "text/plain",
					buffer: Buffer.from(content, "utf8"),
				},
			},
		},
	);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data.document.id as string;
}

/** Polls the base's document list until the upload is ingested (or failed). */
export async function waitForKnowledgeDocumentReady(
	request: APIRequestContext,
	kbId: string,
	documentId: string,
): Promise<string> {
	let status = "pending";
	await expect
		.poll(
			async () => {
				const response = await request.get(
					`${API_URL}/knowledge-bases/${kbId}/documents?page_size=100`,
				);
				const items: Array<{ id: string; status: string }> =
					(await response.json()).data.items ?? [];
				status = items.find((d) => d.id === documentId)?.status ?? "pending";
				return status;
			},
			{ timeout: 60_000, intervals: [500, 1_000] },
		)
		.toMatch(/^(ready|failed)$/);
	return status;
}

/** Replaces the set of bases an agent searches (the "binding-first" rule: a
 *  base is only reachable through an agent's own binding). */
export async function setAgentKnowledgeBindings(
	request: APIRequestContext,
	projectId: string,
	agentId: string,
	kbIds: string[],
): Promise<void> {
	const response = await request.put(
		`${API_URL}/projects/${projectId}/agents/${agentId}/kb-bindings`,
		{ data: { kb_ids: kbIds } },
	);
	expect(response.ok()).toBeTruthy();
}

/** Sends the next message of an existing dialog (a turn on the same conversation). */
export async function sendProjectConversationMessage(
	request: APIRequestContext,
	projectId: string,
	conversationId: string,
	message: string,
): Promise<void> {
	const response = await request.post(
		`${API_URL}/projects/${projectId}/conversations/${conversationId}/messages`,
		{ data: { message } },
	);
	expect(response.ok()).toBeTruthy();
}

export async function listConversationEvents(
	request: APIRequestContext,
	projectId: string,
	conversationId: string,
): Promise<ChatConversationEvent[]> {
	const response = await request.get(
		`${API_URL}/projects/${projectId}/conversations/${conversationId}/events?page_size=200`,
	);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data.items ?? [];
}

/** A workspace dialog's own transcript — same window as the project route's. */
export async function listGlobalConversationEvents(
	request: APIRequestContext,
	conversationId: string,
): Promise<ChatConversationEvent[]> {
	const response = await request.get(
		`${API_URL}/agents/conversations/${conversationId}/events?page_size=200`,
	);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data.items ?? [];
}

/** The reply a turn produced: every agent_message_chunk joined in order. */
export function conversationReplyText(events: ChatConversationEvent[]): string {
	return events
		.filter((event) => event.event_type === "agent_message_chunk")
		.map((event) => event.payload?.content?.text ?? "")
		.join("");
}

export interface SeededConversationSummary {
	id: string;
	agent_id: string;
	trigger_type: string;
	status: string;
	title?: string;
}

/** A project's conversations — what the "Runs" tab lists, automation-triggered
 *  runs included (the "Dialogs" tab lists source_channel='chat' only). */
export async function listProjectConversations(
	request: APIRequestContext,
	projectId: string,
): Promise<SeededConversationSummary[]> {
	const response = await request.get(
		`${API_URL}/projects/${projectId}/conversations?page_size=100`,
	);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data.items ?? [];
}

export interface SeededProjectMember {
	id: string;
	member_type: string;
	agent_id?: string;
	agent_name?: string;
	user_id?: string;
}

/** The project's members. Filtered to `member_type=agent`, this is where a
 *  trigger_ai_agent action's target (member_id) comes from. */
export async function listProjectMembers(
	request: APIRequestContext,
	projectId: string,
	memberType?: "human" | "agent" | "service_account",
): Promise<SeededProjectMember[]> {
	const params = new URLSearchParams({ page_size: "100" });
	if (memberType) params.set("member_type", memberType);
	const response = await request.get(
		`${API_URL}/projects/${projectId}/members?${params.toString()}`,
	);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data.items ?? [];
}

// ─── Skill catalog ───────────────────────────────────────────────────────────

export interface SeededSkillPackage {
	id: string;
	name: string;
	version: string;
}

/**
 * Uploads a multi-file skill through the folder form: one "files" part per
 * file, its name carrying the path inside the skill. The API treats those
 * names as the skill's relative paths, so no zip container is needed.
 */
export async function uploadSkillPackage(
	request: APIRequestContext,
	files: { path: string; content: string }[],
): Promise<SeededSkillPackage> {
	// The form must be a real FormData to repeat the "files" field: the plain
	// object form of `multipart` holds one part per key.
	const form = new FormData();
	for (const file of files) {
		form.append(
			"files",
			new Blob([file.content], { type: "text/plain" }),
			file.path,
		);
	}
	const response = await request.post(`${API_URL}/skill-packages/upload`, {
		multipart: form,
	});
	expect(response.ok()).toBeTruthy();
	const pkg = (await response.json()).data;
	return { id: pkg.id, name: pkg.name, version: pkg.version };
}

/**
 * Deletes every catalog entry whose name starts with `prefix`. The catalog is
 * workspace-wide, so a test that forgets this leaves rows every later run —
 * and every other spec — sees. Attached entries are deleted with detach so
 * that a failed assertion mid-test cannot make cleanup itself fail.
 */
export async function cleanupSkillPackagesByPrefix(
	request: APIRequestContext,
	prefix: string,
): Promise<void> {
	await authRequest(request);
	const response = await request.get(`${API_URL}/skill-packages`);
	if (!response.ok()) return;
	const items: Array<{ id: string; name: string }> = (await response.json())
		.data.items;
	await Promise.all(
		items
			.filter((pkg) => pkg.name.startsWith(prefix))
			.map((pkg) =>
				request.delete(`${API_URL}/skill-packages/${pkg.id}?detach=true`),
			),
	);
}

/**
 * The fixture repository the e2e stack serves through mock-git: the API's
 * SKILL_IMPORT_ARCHIVE_MIRROR rewrites every archive request onto that service,
 * so an import exercises the real host-allowlist/tar/root-strip path against
 * apps/e2e/fixtures/skill-git instead of a public repository.
 */
export const SKILL_GIT_REPOSITORY_URL =
	process.env.E2E_SKILL_GIT_REPOSITORY_URL ??
	"https://github.com/InterstormPRO/interstorm-e2e-skills";
export const SKILL_GIT_REF = process.env.E2E_SKILL_GIT_REF ?? "v1.4.0";
export const SKILL_GIT_PATH =
	process.env.E2E_SKILL_GIT_PATH ?? "skills/release-notes";
/** Every file the fixture skill carries below its root, paths included. */
export const SKILL_GIT_FILES = [
	"SKILL.md",
	"scripts/render.py",
	"templates/notes.md",
];

export interface SeededGitSkillPackage extends SeededSkillPackage {
	source: string;
	sourceUrl: string;
	sourceRef: string;
	sourcePath: string;
	fileCount: number;
	files: Array<{ path: string; size: number; mode: number }>;
}

/**
 * Imports a skill from a Git repository through the same route the catalog's
 * "From Git" dialog posts to — the dialog is only the form in front of it.
 */
export async function importSkillPackageFromGit(
	request: APIRequestContext,
	opts: {
		repositoryUrl?: string;
		path?: string;
		ref?: string;
	} = {},
): Promise<SeededGitSkillPackage> {
	const response = await request.post(`${API_URL}/skill-packages/import`, {
		data: {
			repository_url: opts.repositoryUrl ?? SKILL_GIT_REPOSITORY_URL,
			path: opts.path ?? SKILL_GIT_PATH,
			ref: opts.ref ?? SKILL_GIT_REF,
		},
	});
	expect(response.ok()).toBeTruthy();
	const pkg = (await response.json()).data;
	return {
		id: pkg.id,
		name: pkg.name,
		version: pkg.version,
		source: pkg.source,
		sourceUrl: pkg.source_url,
		sourceRef: pkg.source_ref,
		sourcePath: pkg.source_path,
		fileCount: pkg.file_count,
		files: pkg.files ?? [],
	};
}

/** Attaches a catalog package to an agent — the call behind a catalog row's
 *  connect switch. */
export async function attachSkillPackage(
	request: APIRequestContext,
	projectId: string,
	agentId: string,
	packageId: string,
): Promise<void> {
	const response = await request.post(
		`${API_URL}/projects/${projectId}/agents/${agentId}/skills`,
		{ data: { package_id: packageId } },
	);
	expect(response.ok()).toBeTruthy();
}

export interface SeededAgentSkill {
	id: string;
	package_id?: string;
	skill_name: string;
	skill_source: string;
	is_enabled: boolean;
}

export async function listAgentSkills(
	request: APIRequestContext,
	projectId: string,
	agentId: string,
): Promise<SeededAgentSkill[]> {
	const response = await request.get(
		`${API_URL}/projects/${projectId}/agents/${agentId}/skills`,
	);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data.items ?? [];
}

// ─── Automations ─────────────────────────────────────────────────────────────
//
// A graph: trigger node → action nodes, joined by edges, activated once. The
// engine then records a run per firing and a step per visited node. Actions
// that need no task (call_api, trigger_ai_agent) are the only ones a task-less
// trigger like cron may reach.

export interface SeededAutomationNode {
	id: string;
	kind: string;
	type: string;
	config?: Record<string, unknown>;
}

export async function createAutomation(
	request: APIRequestContext,
	projectId: string,
	name: string,
	description = "",
): Promise<string> {
	const response = await request.post(
		`${API_URL}/projects/${projectId}/automations`,
		{ data: { name, description } },
	);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data.id as string;
}

export async function addAutomationNode(
	request: APIRequestContext,
	projectId: string,
	automationId: string,
	node: {
		kind: string;
		type: string;
		config?: Record<string, unknown>;
	},
): Promise<SeededAutomationNode> {
	const response = await request.post(
		`${API_URL}/projects/${projectId}/automations/${automationId}/nodes`,
		{
			data: {
				kind: node.kind,
				type: node.type,
				config: node.config ?? {},
				pos_x: 0,
				pos_y: 0,
			},
		},
	);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data;
}

export async function addAutomationEdge(
	request: APIRequestContext,
	projectId: string,
	automationId: string,
	sourceNodeId: string,
	targetNodeId: string,
	sourceHandle?: string,
): Promise<void> {
	const data: Record<string, unknown> = {
		source_node_id: sourceNodeId,
		target_node_id: targetNodeId,
	};
	if (sourceHandle !== undefined) data.source_handle = sourceHandle;
	const response = await request.post(
		`${API_URL}/projects/${projectId}/automations/${automationId}/edges`,
		{ data },
	);
	expect(response.ok()).toBeTruthy();
}

/** Switches a graph on. Nothing fires before this call. */
export async function activateAutomation(
	request: APIRequestContext,
	projectId: string,
	automationId: string,
): Promise<void> {
	const response = await request.post(
		`${API_URL}/projects/${projectId}/automations/${automationId}/activate`,
	);
	expect(response.ok()).toBeTruthy();
}

export interface SeededAutomationRun {
	id: string;
	status: string;
	trigger_node_id: string;
	task_id?: string | null;
	started_at: string;
	finished_at?: string | null;
}

export async function listAutomationRuns(
	request: APIRequestContext,
	projectId: string,
	automationId: string,
): Promise<SeededAutomationRun[]> {
	const response = await request.get(
		`${API_URL}/projects/${projectId}/automations/${automationId}/runs`,
	);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data.items ?? [];
}

export interface SeededAutomationRunStep {
	id: string;
	run_id: string;
	node_id: string;
	status: string;
	output_snapshot?: unknown;
	error?: string;
	executed_at: string;
}

export async function listAutomationRunSteps(
	request: APIRequestContext,
	projectId: string,
	automationId: string,
	runId: string,
): Promise<SeededAutomationRunStep[]> {
	const response = await request.get(
		`${API_URL}/projects/${projectId}/automations/${automationId}/runs/${runId}/steps`,
	);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data.items ?? [];
}
