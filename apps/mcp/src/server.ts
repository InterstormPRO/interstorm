import { Server } from "@modelcontextprotocol/sdk/server/index.js";
import {
	CallToolRequestSchema,
	ListToolsRequestSchema,
} from "@modelcontextprotocol/sdk/types.js";
import {
	InterstormAPIAnnotationClient,
	InterstormAPIAutomationClient,
	InterstormAPIClient,
	InterstormAPIConversationClient,
	InterstormAPIDocClient,
	InterstormAPIExtendedClient,
	InterstormAPIMailClient,
	InterstormAPIMeetingClient,
	InterstormAPIMemoryClient,
	InterstormAPIOnecClient,
	InterstormAPIRAGClient,
	InterstormAPISQLClient,
	InterstormAPITaskExtendedClient,
	InterstormAPIViewsClient,
	InterstormAPIWebClient,
} from "./api/index.js";
import { loadPlugins, type PluginContextSection } from "./plugin-loader.js";
import { GIT_TOOL_NAMES } from "./tools/git-tools.js";
import { getAllTools, handleToolCall } from "./tools/index.js";
import { WORKSPACE_TOOL_NAMES } from "./tools/workspace-tools.js";
import type { CrossAccessTargets, InterstormConfig } from "./types/index.js";

const REPO_TOOL_NAMES = new Set([
	"list_repositories",
	"clone_repository",
	"push_branch",
	...WORKSPACE_TOOL_NAMES,
	...GIT_TOOL_NAMES,
]);

/** What the single-project pin decided about one requested project id. */
export type PinVerdict = { ok: true } | { ok: false; message: string };

/**
 * Builds the check behind the single-project pin (INTERSTORM_PROJECT_ID).
 *
 * The pin exists to stop a project-scoped agent from wandering into another
 * project because some text in its context mentioned one — it is a guardrail on
 * the model, not a security boundary. The boundary is the API: a call naming a
 * foreign project passes the cross-project gate (which needs the conversation's
 * origin project, an allow-list row for the operation and IAM in the target) and
 * comes back a 403 that formatApiRequestError turns into a readable tool error.
 *
 * So the pin releases exactly the projects a super-admin named in the pinned
 * project's cross-project allow-list and nothing else, and it never decides on
 * its own: the list is read from the same endpoint the web pickers read, lazily
 * on the first call that leaves the pinned project, so an ordinary pinned agent
 * pays no request. Anything the API would refuse stays refused here, including
 * when the lookup itself fails — the pin has no reason to get creative about a
 * question it could not ask.
 *
 * Exported for testing; `fetchTargets` is the only I/O, so a test can hand in a
 * counter and never touch the network.
 */
export function createProjectPinGuard(
	pinnedProjectId: string,
	fetchTargets: (projectId: string) => Promise<CrossAccessTargets>,
): {
	check: (projectId: unknown) => Promise<PinVerdict>;
	checkTarget: (targetProjectId: unknown) => Promise<PinVerdict>;
} {
	const refusal = (got: unknown, mentionsAllowList: boolean) =>
		`Error: projectId must be ${pinnedProjectId} in single-project agent mode${
			mentionsAllowList ? ", or a project on its cross-project allow-list" : ""
		}. Got ${got}`;

	const targetRefusal = (got: unknown) =>
		`Error: targetProjectId must be a project on ${pinnedProjectId}'s cross-project allow-list. Got ${got}`;

	const allowListText = (view: CrossAccessTargets) =>
		view.targets.length > 0
			? view.targets.map((t) => `"${t.name}" (${t.project_id})`).join(", ")
			: "none — the allow-list for this project is empty";

	let pending: Promise<CrossAccessTargets> | null = null;
	const targets = (): Promise<CrossAccessTargets> => {
		if (!pending) {
			// A failed lookup is dropped rather than remembered: the allow-list can
			// be granted a second later, and a process that cached one transient
			// error would refuse the site's leads for its whole lifetime.
			pending = fetchTargets(pinnedProjectId).then(null, (err) => {
				pending = null;
				throw err;
			});
		}
		return pending;
	};

	return {
		async check(projectId: unknown): Promise<PinVerdict> {
			if (projectId === pinnedProjectId) return { ok: true };
			if (typeof projectId !== "string") {
				return { ok: false, message: refusal(projectId, false) };
			}
			let view: CrossAccessTargets;
			try {
				view = await targets();
			} catch {
				return { ok: false, message: refusal(projectId, false) };
			}
			// An unconstrained pinned project is not a site: it has no allow-list,
			// so the pin means exactly what it meant before sites existed.
			if (!view.constrained)
				return { ok: false, message: refusal(projectId, false) };
			if (view.targets.some((t) => t.project_id === projectId))
				return { ok: true };
			return {
				ok: false,
				message: `${refusal(projectId, true)}\nAllow-list: ${allowListText(view)}`,
			};
		},

		// A targetProjectId names the foreign project a roster is read from. It
		// is never the pinned project itself and never anything but a granted
		// target: the pin releases exactly the allow-list, same as above.
		async checkTarget(targetProjectId: unknown): Promise<PinVerdict> {
			if (typeof targetProjectId !== "string") {
				return { ok: false, message: targetRefusal(targetProjectId) };
			}
			let view: CrossAccessTargets;
			try {
				view = await targets();
			} catch {
				return { ok: false, message: targetRefusal(targetProjectId) };
			}
			if (!view.constrained) {
				return {
					ok: false,
					message: `${targetRefusal(targetProjectId)}\nThe pinned project is not a site project, so it holds no cross-project allow-list.`,
				};
			}
			if (view.targets.some((t) => t.project_id === targetProjectId)) {
				return { ok: true };
			}
			return {
				ok: false,
				message: `${targetRefusal(targetProjectId)}\nAllow-list: ${allowListText(view)}`,
			};
		},
	};
}

/**
 * Creates and configures the Interstorm PRO MCP server.
 * Loads plugin MCP modules from the Interstorm PRO API before returning.
 *
 * @param config - Interstorm PRO configuration
 * @returns Configured MCP server
 */
export async function createServer(config: InterstormConfig): Promise<Server> {
	// Initialize all API clients
	const apiClient = new InterstormAPIClient(config);
	const extendedClient = new InterstormAPIExtendedClient(config);
	const viewsClient = new InterstormAPIViewsClient(config);
	const taskExtendedClient = new InterstormAPITaskExtendedClient(config);
	const docClient = new InterstormAPIDocClient(config);
	const automationClient = new InterstormAPIAutomationClient(config);
	const conversationClient = new InterstormAPIConversationClient(config);
	const annotationClient = new InterstormAPIAnnotationClient(config);
	const memoryClient = new InterstormAPIMemoryClient(config);
	const ragClient = new InterstormAPIRAGClient(config);
	const sqlClient = new InterstormAPISQLClient(config);
	const onecClient = new InterstormAPIOnecClient(config);
	const webClient = new InterstormAPIWebClient(config);
	const mailClient = new InterstormAPIMailClient(config);
	const meetingClient = new InterstormAPIMeetingClient(config);

	// Load plugin MCP modules from the Interstorm PRO API.
	// Failures for individual plugins are logged and skipped.
	const pluginRegistry = await loadPlugins(config);

	const clients = {
		apiClient,
		extendedClient,
		viewsClient,
		taskExtendedClient,
		docClient,
		automationClient,
		conversationClient,
		annotationClient,
		memoryClient,
		ragClient,
		sqlClient,
		onecClient,
		webClient,
		mailClient,
		meetingClient,
	};

	const server = new Server(
		{
			name: "interstorm",
			version: "0.1.0",
		},
		{
			capabilities: {
				tools: {},
			},
		},
	);

	// See createProjectPinGuard: the pinned project plus whatever its
	// cross-project allow-list names. Undefined projectId means the caller runs
	// unpinned and every call is free to name any project it has permission in.
	const pin = config.projectId
		? createProjectPinGuard(config.projectId, (projectId) =>
				apiClient.getCrossAccessTargets(projectId),
			)
		: null;

	// Handler for listing available tools (core + plugins)
	server.setRequestHandler(ListToolsRequestSchema, async (_request) => {
		const allCoreTools = getAllTools();
		const allPluginTools = pluginRegistry.getAllTools();

		// All tools are always listed — permissions are enforced by the API
		// itself (a call the caller isn't allowed to make comes back as a 403,
		// which formatApiRequestError turns into a "Permission denied: ..."
		// tool error). The MCP server used to pre-filter this list by fetching
		// the caller's permissions at startup and hiding tools it predicted
		// would fail, but that duplicated the backend's own authorization
		// logic and could drift from it — e.g. an unpinned caller (no
		// INTERSTORM_PROJECT_ID) whose permission fetch returned little or nothing
		// saw almost no tools at all, even though many of those calls would
		// have succeeded.
		//
		// Repo tools are still hidden entirely when no Git provider is
		// installed for this conversation — mirrors executor.py's has_repos
		// gate, which never attaches these tools to the agent at all rather
		// than attaching them to fail against an empty plugin list. This isn't
		// a permission check: without a repo plugin these tools have no
		// backend to call at all.
		const hasRepoPlugins = (config.repoPluginIds?.length ?? 0) > 0;
		const visibleCoreTools = hasRepoPlugins
			? allCoreTools
			: allCoreTools.filter((tool) => !REPO_TOOL_NAMES.has(tool.name));

		return {
			tools: [...visibleCoreTools, ...allPluginTools],
		};
	});

	// Handler for executing tool calls
	server.setRequestHandler(CallToolRequestSchema, async (request) => {
		const { name, arguments: args } = request.params;

		// Validate projectId in single-project mode: the pinned project, or one
		// of the projects its cross-project allow-list names (sites only). A
		// call that names a targetProjectId (the foreign side of a grant) gets
		// the same gate on that id — the allow-list and nothing else.
		if (pin && args && typeof args === "object") {
			const pinRefusal = (message: string) => ({
				content: [
					{
						type: "text" as const,
						text: message,
					},
				],
				isError: true,
			});
			if ("projectId" in args) {
				const verdict = await pin.check(args.projectId);
				if (!verdict.ok) return pinRefusal(verdict.message);
			}
			if ("targetProjectId" in args) {
				const verdict = await pin.checkTarget(args.targetProjectId);
				if (!verdict.ok) return pinRefusal(verdict.message);
			}
		}

		// Try plugin registry first (plugin tool names are chosen by developers,
		// so we check plugins before falling through to core tools to make
		// routing explicit).
		const pluginResult = await pluginRegistry.handleToolCall(
			name,
			(args ?? {}) as Record<string, unknown>,
			config,
		);
		if (pluginResult !== null) {
			return pluginResult;
		}

		// Fall through to core tool handlers
		const result = await handleToolCall(request, clients);

		// Let every loaded plugin optionally attach context to this core
		// tool's response (e.g. linked GitHub branches on get_task). Skipped
		// for error results so a failure isn't buried under unrelated data.
		if (!result?.isError) {
			const sections = await pluginRegistry.getToolContext(
				name,
				(args ?? {}) as Record<string, unknown>,
				config,
			);
			if (sections.length > 0) {
				return mergePluginContext(result, sections);
			}
		}

		return result;
	});

	return server;
}

/**
 * Merge plugin-contributed context sections into a core tool's result.
 *
 * Merges into the *last* text content block rather than appending a new
 * content entry: agents reliably read the one continuous text block a core
 * tool returns, but have been observed treating a separate trailing block
 * as unrelated/easy to miss — e.g. calling a follow-up lookup right
 * after get_task despite the answer already being in a second block. Falls
 * back to appending a new text block when the result has no existing text
 * block to merge into (e.g. empty content array).
 *
 * Exported for testing; `sections` is expected to be non-empty — callers
 * should skip invoking this when there's nothing to merge.
 */
export function mergePluginContext(
	result: any,
	sections: PluginContextSection[],
): any {
	const extra = sections.map((s) => s.text).join("\n\n");
	const content = [...result.content];
	const lastIdx = content.length - 1;
	if (lastIdx >= 0 && content[lastIdx]?.type === "text") {
		content[lastIdx] = {
			...content[lastIdx],
			text: `${content[lastIdx].text}\n\n${extra}`,
		};
	} else {
		content.push({ type: "text", text: extra });
	}
	return { ...result, content };
}
