import { describe, expect, it, vi } from "vitest";

// Mock all domain tool modules so we test routing, not tool implementations.
vi.mock("../../tools/project-tools.js", () => ({
	getProjectTools: vi.fn(() => [
		{ name: "list_projects" },
		{ name: "get_project" },
	]),
	handleProjectTool: vi
		.fn()
		.mockResolvedValue({ content: [{ type: "text", text: "ok" }] }),
}));
vi.mock("../../tools/task-tools.js", () => ({
	getTaskTools: vi.fn(() => [
		{ name: "list_tasks" },
		{ name: "get_task" },
		{ name: "create_task" },
	]),
	handleTaskTool: vi
		.fn()
		.mockResolvedValue({ content: [{ type: "text", text: "ok" }] }),
}));
vi.mock("../../tools/sprint-tools.js", () => ({
	getSprintTools: vi.fn(() => [
		{ name: "list_sprints" },
		{ name: "complete_sprint" },
	]),
	handleSprintTool: vi
		.fn()
		.mockResolvedValue({ content: [{ type: "text", text: "ok" }] }),
}));
vi.mock("../../tools/doc-mirror-tools.js", () => ({
	DOC_MIRROR_TOOL_NAMES: new Set(["pull_docs", "push_docs"]),
	getDocMirrorTools: vi.fn(() => [
		{ name: "pull_docs" },
		{ name: "push_docs" },
	]),
	handleDocMirrorTool: vi
		.fn()
		.mockResolvedValue({ content: [{ type: "text", text: "ok" }] }),
}));
vi.mock("../../tools/filesystem-doc-tools.js", () => ({
	getFilesystemDocTools: vi.fn(() => [
		{ name: "list_docs" },
		{ name: "read_doc" },
	]),
	handleFilesystemDocTool: vi
		.fn()
		.mockResolvedValue({ content: [{ type: "text", text: "ok" }] }),
}));
vi.mock("../../tools/search-tools.js", () => ({
	getSearchTools: vi.fn(() => [
		{ name: "search_docs" },
		{ name: "search_tasks" },
	]),
	handleSearchTool: vi
		.fn()
		.mockResolvedValue({ content: [{ type: "text", text: "ok" }] }),
}));
vi.mock("../../tools/site-tools.js", () => ({
	SITE_TOOL_NAMES: [
		"list_sites",
		"get_site",
		"create_site",
		"duplicate_site",
		"commit_site",
		"apply_site_kit",
		"generate_site_image",
		"list_site_collections",
		"read_site_entry",
		"write_site_entry",
		"list_site_forms",
		"create_site_form",
		"update_site_form",
		"list_site_form_destinations",
		"set_site_form_destination",
		"list_site_pages",
		"create_site_page",
	],
	getSiteTools: vi.fn(() => [
		{ name: "list_sites" },
		{ name: "get_site" },
		{ name: "create_site" },
		{ name: "duplicate_site" },
		{ name: "commit_site" },
		{ name: "apply_site_kit" },
		{ name: "generate_site_image" },
		{ name: "list_site_collections" },
		{ name: "read_site_entry" },
		{ name: "write_site_entry" },
		{ name: "list_site_forms" },
		{ name: "create_site_form" },
		{ name: "update_site_form" },
		{ name: "list_site_form_destinations" },
		{ name: "set_site_form_destination" },
		{ name: "list_site_pages" },
		{ name: "create_site_page" },
	]),
	handleSiteTool: vi
		.fn()
		.mockResolvedValue({ content: [{ type: "text", text: "ok" }] }),
}));
vi.mock("../../tools/member-tools.js", () => ({
	getProjectMemberTools: vi.fn(() => [{ name: "list_project_members" }]),
	getProjectRoleTools: vi.fn(() => [{ name: "list_project_roles" }]),
	handleProjectMemberTool: vi
		.fn()
		.mockResolvedValue({ content: [{ type: "text", text: "ok" }] }),
}));
vi.mock("../../tools/task-type-tools.js", () => ({
	getTaskTypeTools: vi.fn(() => [{ name: "list_task_types" }]),
	getTaskStatusTools: vi.fn(() => [{ name: "list_task_statuses" }]),
	handleTaskTypeTool: vi
		.fn()
		.mockResolvedValue({ content: [{ type: "text", text: "ok" }] }),
}));
vi.mock("../../tools/view-tools.js", () => ({
	getViewTools: vi.fn(() => [{ name: "list_views" }, { name: "create_view" }]),
	getCustomFieldTools: vi.fn(() => [{ name: "list_custom_fields" }]),
	handleViewTool: vi
		.fn()
		.mockResolvedValue({ content: [{ type: "text", text: "ok" }] }),
}));
vi.mock("../../tools/attachment-tools.js", () => ({
	getAttachmentTools: vi.fn(() => [{ name: "list_task_attachments" }]),
	handleAttachmentTool: vi
		.fn()
		.mockResolvedValue({ content: [{ type: "text", text: "ok" }] }),
}));
vi.mock("../../tools/task-activity-tools.js", () => ({
	getTaskActivityTools: vi.fn(() => [
		{ name: "list_task_activities" },
		{ name: "add_task_comment" },
	]),
	handleTaskActivityTool: vi
		.fn()
		.mockResolvedValue({ content: [{ type: "text", text: "ok" }] }),
}));
vi.mock("../../tools/automation-tools.js", () => ({
	getAutomationTools: vi.fn(() => [
		{ name: "get_automation" },
		{ name: "create_automation" },
	]),
	handleAutomationTool: vi
		.fn()
		.mockResolvedValue({ content: [{ type: "text", text: "ok" }] }),
}));
vi.mock("../../tools/conversation-tools.js", () => ({
	CONVERSATION_TOOL_NAMES: [
		"read_conversation",
		"attach_conversation_file",
		"list_conversation_attachments",
	],
	MAX_CONVERSATION_ATTACHMENT_BYTES: 10 * 1024 * 1024,
	resolveConversationId: (explicit?: string) => explicit ?? "conv-mock",
	getConversationTools: vi.fn(() => [{ name: "read_conversation" }]),
	handleConversationTool: vi
		.fn()
		.mockResolvedValue({ content: [{ type: "text", text: "ok" }] }),
}));
vi.mock("../../tools/doc-activity-tools.js", () => ({
	getDocActivityTools: vi.fn(() => [
		{ name: "list_doc_activities" },
		{ name: "add_doc_comment" },
	]),
	handleDocActivityTool: vi
		.fn()
		.mockResolvedValue({ content: [{ type: "text", text: "ok" }] }),
}));
vi.mock("../../tools/repo-tools.js", () => ({
	getRepoTools: vi.fn(() => [
		{ name: "list_repositories" },
		{ name: "clone_repository" },
		{ name: "push_branch" },
	]),
	handleRepoTool: vi
		.fn()
		.mockResolvedValue({ content: [{ type: "text", text: "ok" }] }),
}));
vi.mock("../../tools/mail-tools.js", () => ({
	MAIL_TOOL_NAMES: [
		"mail_list_mailboxes",
		"mail_list_threads",
		"mail_get_thread",
		"mail_send_reply",
	],
	getMailTools: vi.fn(() => [
		{ name: "mail_list_mailboxes" },
		{ name: "mail_list_threads" },
		{ name: "mail_get_thread" },
		{ name: "mail_send_reply" },
	]),
	handleMailTool: vi
		.fn()
		.mockResolvedValue({ content: [{ type: "text", text: "ok" }] }),
}));

vi.mock("../../tools/meeting-tools.js", () => ({
	MEETING_TOOL_NAMES: new Set([
		"create_meeting",
		"list_meetings",
		"get_meeting",
	]),
	getMeetingTools: vi.fn(() => [
		{ name: "create_meeting" },
		{ name: "list_meetings" },
		{ name: "get_meeting" },
	]),
	handleMeetingTool: vi
		.fn()
		.mockResolvedValue({ content: [{ type: "text", text: "ok" }] }),
}));

vi.mock("../../tools/workspace-tools.js", () => ({
	WORKSPACE_TOOL_NAMES: [
		"workspace_inspect",
		"workspace_prepare",
		"git_commit",
		"git_push",
	],
	getWorkspaceTools: vi.fn(() => [
		{ name: "workspace_inspect" },
		{ name: "workspace_prepare" },
		{ name: "git_commit" },
		{ name: "git_push" },
	]),
	handleWorkspaceTool: vi
		.fn()
		.mockResolvedValue({ content: [{ type: "text", text: "ok" }] }),
}));

import { handleAttachmentTool } from "../../tools/attachment-tools.js";
import { handleAutomationTool } from "../../tools/automation-tools.js";
import { handleConversationTool } from "../../tools/conversation-tools.js";
import { handleDocActivityTool } from "../../tools/doc-activity-tools.js";
import { handleDocMirrorTool } from "../../tools/doc-mirror-tools.js";
import { handleFilesystemDocTool } from "../../tools/filesystem-doc-tools.js";
import { getAllTools, handleToolCall } from "../../tools/index.js";
import { handleMailTool } from "../../tools/mail-tools.js";
import { handleMeetingTool } from "../../tools/meeting-tools.js";
import { handleProjectMemberTool } from "../../tools/member-tools.js";
import { handleProjectTool } from "../../tools/project-tools.js";
import { handleRepoTool } from "../../tools/repo-tools.js";
import { handleSearchTool } from "../../tools/search-tools.js";
import { handleSiteTool, SITE_TOOL_NAMES } from "../../tools/site-tools.js";
import { handleSprintTool } from "../../tools/sprint-tools.js";
import { handleTaskActivityTool } from "../../tools/task-activity-tools.js";
import { handleTaskTool } from "../../tools/task-tools.js";
import { handleTaskTypeTool } from "../../tools/task-type-tools.js";
import { handleViewTool } from "../../tools/view-tools.js";
import { handleWorkspaceTool } from "../../tools/workspace-tools.js";

// Stub clients – these are only passed through to domain handlers (which are mocked)
const stubClients = {
	apiClient: {} as any,
	extendedClient: {} as any,
	viewsClient: {} as any,
	taskExtendedClient: {} as any,
	docClient: {} as any,
	automationClient: {} as any,
	conversationClient: {} as any,
	sqlClient: {} as any,
	onecClient: {} as any,
	webClient: {} as any,
	mailClient: {} as any,
	meetingClient: {} as any,
};

function makeRequest(name: string, args: Record<string, unknown> = {}) {
	return { method: "tools/call", params: { name, arguments: args } } as any;
}

// ---------------------------------------------------------------------------
// getAllTools
// ---------------------------------------------------------------------------

describe("getAllTools", () => {
	it("returns a non-empty array of tools", () => {
		const tools = getAllTools();
		expect(Array.isArray(tools)).toBe(true);
		expect(tools.length).toBeGreaterThan(0);
	});

	it("includes tools from every domain module", () => {
		const names = getAllTools().map((t) => t.name);
		expect(names).toContain("list_projects");
		expect(names).toContain("list_tasks");
		expect(names).toContain("list_sprints");
		expect(names).toContain("list_docs");
		expect(names).toContain("list_project_members");
		expect(names).toContain("list_task_types");
		expect(names).toContain("list_views");
		expect(names).toContain("list_task_attachments");
		expect(names).toContain("list_task_activities");
		expect(names).toContain("get_automation");
		expect(names).toContain("list_doc_activities");
		expect(names).toContain("list_repositories");
		expect(names).toContain("create_site");
		expect(names).toContain("list_sites");
		expect(names).toContain("write_site_entry");
		expect(names).toContain("workspace_prepare");
		expect(names).toContain("read_conversation");
		expect(names).toContain("web_search");
		expect(names).toContain("web_fetch");
		expect(names).toContain("save_page_to_knowledge");
		expect(names).toContain("mail_list_threads");
		expect(names).toContain("mail_send_reply");
		expect(names).toContain("create_meeting");
		expect(names).toContain("list_meetings");
		expect(names).toContain("get_meeting");
	});
});

describe("handleToolCall – mail tool routing", () => {
	it("routes every mail tool to the mail client", async () => {
		for (const name of [
			"mail_list_mailboxes",
			"mail_list_threads",
			"mail_get_thread",
			"mail_send_reply",
		]) {
			await handleToolCall(makeRequest(name, { projectId: "p1" }), stubClients);
			expect(handleMailTool).toHaveBeenCalledWith(
				name,
				{ projectId: "p1" },
				stubClients.mailClient,
			);
		}
	});
});

describe("handleToolCall – meeting tool routing", () => {
	it("routes every meeting tool to the meeting client", async () => {
		for (const name of ["create_meeting", "list_meetings", "get_meeting"]) {
			await handleToolCall(makeRequest(name, { projectId: "p1" }), stubClients);
			expect(handleMeetingTool).toHaveBeenCalledWith(
				name,
				{ projectId: "p1" },
				stubClients.meetingClient,
			);
		}
	});
});

// ---------------------------------------------------------------------------
// handleToolCall – routing
// ---------------------------------------------------------------------------

describe("handleToolCall – project tool routing", () => {
	it("routes list_projects to handleProjectTool", async () => {
		await handleToolCall(makeRequest("list_projects"), stubClients);
		expect(handleProjectTool).toHaveBeenCalledWith(
			"list_projects",
			{},
			stubClients.apiClient,
		);
	});

	it("routes get_project to handleProjectTool", async () => {
		await handleToolCall(
			makeRequest("get_project", { project_id: "p1" }),
			stubClients,
		);
		expect(handleProjectTool).toHaveBeenCalledWith(
			"get_project",
			{ project_id: "p1" },
			stubClients.apiClient,
		);
	});
});

describe("handleToolCall – task tool routing", () => {
	it("routes list_tasks to handleTaskTool", async () => {
		await handleToolCall(makeRequest("list_tasks"), stubClients);
		expect(handleTaskTool).toHaveBeenCalledWith(
			"list_tasks",
			{},
			stubClients.apiClient,
			stubClients.taskExtendedClient,
			stubClients.viewsClient,
		);
	});

	it("routes create_task to handleTaskTool", async () => {
		await handleToolCall(
			makeRequest("create_task", { title: "T" }),
			stubClients,
		);
		expect(handleTaskTool).toHaveBeenCalledWith(
			"create_task",
			{ title: "T" },
			stubClients.apiClient,
			stubClients.taskExtendedClient,
			stubClients.viewsClient,
		);
	});
});

describe("handleToolCall – sprint tool routing", () => {
	it("routes list_sprints to handleSprintTool", async () => {
		await handleToolCall(makeRequest("list_sprints"), stubClients);
		expect(handleSprintTool).toHaveBeenCalledWith(
			"list_sprints",
			{},
			stubClients.apiClient,
		);
	});

	it("routes complete_sprint to handleSprintTool", async () => {
		await handleToolCall(makeRequest("complete_sprint"), stubClients);
		expect(handleSprintTool).toHaveBeenCalledWith(
			"complete_sprint",
			{},
			stubClients.apiClient,
		);
	});
});

describe("handleToolCall – document tool routing", () => {
	it.each([
		"list_docs",
		"read_doc",
		"grep_docs",
		"edit_doc",
	])("routes %s to handleFilesystemDocTool", async (name) => {
		await handleToolCall(makeRequest(name), stubClients);
		expect(handleFilesystemDocTool).toHaveBeenCalledWith(
			name,
			{},
			stubClients.apiClient,
			stubClients.docClient,
			stubClients.extendedClient,
		);
	});
});

describe("handleToolCall – document mirror tool routing", () => {
	it.each([
		"pull_docs",
		"push_docs",
	])("lists %s and routes it to handleDocMirrorTool only", async (name) => {
		expect(getAllTools().map((t) => t.name)).toContain(name);
		vi.mocked(handleDocMirrorTool).mockClear();
		vi.mocked(handleFilesystemDocTool).mockClear();
		await handleToolCall(makeRequest(name), stubClients);
		expect(handleDocMirrorTool).toHaveBeenCalledWith(
			name,
			{},
			stubClients.docClient,
		);
		expect(handleFilesystemDocTool).not.toHaveBeenCalled();
	});
});

describe("handleToolCall – search tool routing", () => {
	it.each([
		"search_docs",
		"search_tasks",
	])("routes %s to handleSearchTool", async (name) => {
		await handleToolCall(makeRequest(name), stubClients);
		expect(handleSearchTool).toHaveBeenCalledWith(
			name,
			{},
			stubClients.apiClient,
			stubClients.docClient,
		);
	});
});

describe("handleToolCall – site tool routing", () => {
	it.each(
		SITE_TOOL_NAMES,
	)("routes %s to handleSiteTool on the api client", async (name) => {
		// One list drives it: a site tool declared but not routed would
		// answer "Unknown tool" to an agent that can see it in the list.
		expect(getAllTools().map((t) => t.name)).toContain(name);
		vi.mocked(handleSiteTool).mockClear();
		await handleToolCall(makeRequest(name, { projectId: "p1" }), stubClients);
		expect(handleSiteTool).toHaveBeenCalledWith(
			name,
			{ projectId: "p1" },
			stubClients.apiClient,
		);
	});

	it("routes create_site to handleSiteTool", async () => {
		await handleToolCall(
			makeRequest("create_site", {
				projectId: "p1",
				name: "Alpha",
				slug: "alpha",
			}),
			stubClients,
		);
		expect(handleSiteTool).toHaveBeenCalledWith(
			"create_site",
			{ projectId: "p1", name: "Alpha", slug: "alpha" },
			stubClients.apiClient,
		);
	});

	it("routes duplicate_site to handleSiteTool", async () => {
		await handleToolCall(
			makeRequest("duplicate_site", {
				projectId: "p1",
				siteId: "s1",
				name: "Beta",
				slug: "beta",
			}),
			stubClients,
		);
		expect(handleSiteTool).toHaveBeenCalledWith(
			"duplicate_site",
			{ projectId: "p1", siteId: "s1", name: "Beta", slug: "beta" },
			stubClients.apiClient,
		);
	});

	it("routes commit_site to handleSiteTool", async () => {
		await handleToolCall(
			makeRequest("commit_site", { projectId: "p1", siteId: "s1" }),
			stubClients,
		);
		expect(handleSiteTool).toHaveBeenCalledWith(
			"commit_site",
			{ projectId: "p1", siteId: "s1" },
			stubClients.apiClient,
		);
	});

	it("routes generate_site_image to handleSiteTool", async () => {
		await handleToolCall(
			makeRequest("generate_site_image", {
				projectId: "p1",
				siteId: "s1",
				prompt: "a lighthouse at dusk",
			}),
			stubClients,
		);
		expect(handleSiteTool).toHaveBeenCalledWith(
			"generate_site_image",
			{ projectId: "p1", siteId: "s1", prompt: "a lighthouse at dusk" },
			stubClients.apiClient,
		);
	});
});

describe("handleToolCall – member/role tool routing", () => {
	it("routes list_project_members to handleProjectMemberTool", async () => {
		await handleToolCall(makeRequest("list_project_members"), stubClients);
		expect(handleProjectMemberTool).toHaveBeenCalledWith(
			"list_project_members",
			{},
			stubClients.extendedClient,
		);
	});

	it("routes list_project_roles to handleProjectMemberTool", async () => {
		await handleToolCall(makeRequest("list_project_roles"), stubClients);
		expect(handleProjectMemberTool).toHaveBeenCalledWith(
			"list_project_roles",
			{},
			stubClients.extendedClient,
		);
	});
});

describe("handleToolCall – task type/status routing", () => {
	it("routes list_task_types to handleTaskTypeTool", async () => {
		await handleToolCall(makeRequest("list_task_types"), stubClients);
		expect(handleTaskTypeTool).toHaveBeenCalledWith(
			"list_task_types",
			{},
			stubClients.extendedClient,
		);
	});

	it("routes list_task_statuses to handleTaskTypeTool", async () => {
		await handleToolCall(makeRequest("list_task_statuses"), stubClients);
		expect(handleTaskTypeTool).toHaveBeenCalledWith(
			"list_task_statuses",
			{},
			stubClients.extendedClient,
		);
	});
});

describe("handleToolCall – view/custom-field routing", () => {
	it("routes list_views to handleViewTool", async () => {
		await handleToolCall(makeRequest("list_views"), stubClients);
		expect(handleViewTool).toHaveBeenCalledWith(
			"list_views",
			{},
			stubClients.viewsClient,
		);
	});

	it("routes list_custom_fields to handleViewTool", async () => {
		await handleToolCall(makeRequest("list_custom_fields"), stubClients);
		expect(handleViewTool).toHaveBeenCalledWith(
			"list_custom_fields",
			{},
			stubClients.viewsClient,
		);
	});
});

describe("handleToolCall – attachment routing", () => {
	it("routes list_task_attachments to handleAttachmentTool", async () => {
		await handleToolCall(makeRequest("list_task_attachments"), stubClients);
		expect(handleAttachmentTool).toHaveBeenCalledWith(
			"list_task_attachments",
			{},
			stubClients.viewsClient,
		);
	});
});

describe("handleToolCall – activity routing", () => {
	it("routes list_task_activities to handleTaskActivityTool", async () => {
		await handleToolCall(makeRequest("list_task_activities"), stubClients);
		expect(handleTaskActivityTool).toHaveBeenCalledWith(
			"list_task_activities",
			{},
			stubClients.taskExtendedClient,
		);
	});

	it("routes add_task_comment to handleTaskActivityTool", async () => {
		await handleToolCall(makeRequest("add_task_comment"), stubClients);
		expect(handleTaskActivityTool).toHaveBeenCalledWith(
			"add_task_comment",
			{},
			stubClients.taskExtendedClient,
		);
	});
});

describe("handleToolCall – automation tool routing", () => {
	it("routes get_automation to handleAutomationTool", async () => {
		await handleToolCall(makeRequest("get_automation"), stubClients);
		expect(handleAutomationTool).toHaveBeenCalledWith(
			"get_automation",
			{},
			stubClients.automationClient,
		);
	});

	it("routes create_automation to handleAutomationTool", async () => {
		await handleToolCall(makeRequest("create_automation"), stubClients);
		expect(handleAutomationTool).toHaveBeenCalledWith(
			"create_automation",
			{},
			stubClients.automationClient,
		);
	});

	it("routes update_automation to handleAutomationTool", async () => {
		await handleToolCall(makeRequest("update_automation"), stubClients);
		expect(handleAutomationTool).toHaveBeenCalledWith(
			"update_automation",
			{},
			stubClients.automationClient,
		);
	});

	it("routes delete_automation to handleAutomationTool", async () => {
		await handleToolCall(makeRequest("delete_automation"), stubClients);
		expect(handleAutomationTool).toHaveBeenCalledWith(
			"delete_automation",
			{},
			stubClients.automationClient,
		);
	});

	it("routes list_plugin_node_types to handleAutomationTool", async () => {
		await handleToolCall(makeRequest("list_plugin_node_types"), stubClients);
		expect(handleAutomationTool).toHaveBeenCalledWith(
			"list_plugin_node_types",
			{},
			stubClients.automationClient,
		);
	});

	it("routes list_docauto_forms to handleAutomationTool", async () => {
		await handleToolCall(makeRequest("list_docauto_forms"), stubClients);
		expect(handleAutomationTool).toHaveBeenCalledWith(
			"list_docauto_forms",
			{},
			stubClients.automationClient,
		);
	});
});

describe("handleToolCall – doc activity routing", () => {
	it("routes list_doc_activities to handleDocActivityTool", async () => {
		await handleToolCall(makeRequest("list_doc_activities"), stubClients);
		expect(handleDocActivityTool).toHaveBeenCalledWith(
			"list_doc_activities",
			{},
			stubClients.docClient,
		);
	});

	it("routes add_doc_comment to handleDocActivityTool", async () => {
		await handleToolCall(makeRequest("add_doc_comment"), stubClients);
		expect(handleDocActivityTool).toHaveBeenCalledWith(
			"add_doc_comment",
			{},
			stubClients.docClient,
		);
	});
});

describe("handleToolCall – conversation tool routing", () => {
	it("routes read_conversation to handleConversationTool", async () => {
		await handleToolCall(
			makeRequest("read_conversation", { conversationId: "c1" }),
			stubClients,
		);
		expect(handleConversationTool).toHaveBeenCalledWith(
			"read_conversation",
			{ conversationId: "c1" },
			stubClients.conversationClient,
		);
	});
});

describe("handleToolCall – repo tool routing", () => {
	it.each([
		"list_repositories",
		"clone_repository",
		"push_branch",
	])("routes %s to handleRepoTool", async (name) => {
		await handleToolCall(makeRequest(name), stubClients);
		expect(handleRepoTool).toHaveBeenCalledWith(
			name,
			{},
			stubClients.apiClient,
		);
	});
});

// This one is not mocked: the point is the real handler, formatting included.
describe("handleToolCall – SQL connector routing", () => {
	it.each([
		["sql_list_connections", {}, "listConnections"],
		["sql_list_tables", { connection_id: "c-1" }, "listTables"],
		[
			"sql_table_schema",
			{ connection_id: "c-1", schema: "public", table: "orders" },
			"tableSchema",
		],
		["sql_query", { connection_id: "c-1", query: "select 1" }, "query"],
	])("lists %s and routes it to the SQL client", async (name, args, method) => {
		expect(getAllTools().map((t) => t.name)).toContain(name);

		const sqlClient = {
			listConnections: vi.fn(async () => []),
			listTables: vi.fn(async () => []),
			tableSchema: vi.fn(async () => []),
			query: vi.fn(async () => ({
				columns: [],
				rows: [],
				truncated: false,
				row_limit: 100,
			})),
		};
		const result = await handleToolCall(makeRequest(name, args), {
			...stubClients,
			sqlClient,
		} as any);

		expect(result.isError).toBeUndefined();
		expect((sqlClient as any)[method]).toHaveBeenCalled();
	});

	it("tells the model when no database is bound", async () => {
		const sqlClient = {
			listConnections: vi.fn(async () => []),
		};
		const result = await handleToolCall(makeRequest("sql_list_connections"), {
			...stubClients,
			sqlClient,
		} as any);
		expect(result.content[0].text).toContain("No databases are bound");
	});
});

// This one is not mocked either: the point is the real handler, formatting
// included, and the three read-only calls it makes.
describe("handleToolCall – 1C connector routing", () => {
	it.each([
		["onec_list_connections", {}, "listConnections"],
		["onec_list_entities", { connection_id: "c-1" }, "listEntities"],
		[
			"onec_entity_data",
			{ connection_id: "c-1", entity: "Catalog_Номенклатура", top: 10 },
			"entityData",
		],
	])("lists %s and routes it to the 1C client", async (name, args, method) => {
		expect(getAllTools().map((t) => t.name)).toContain(name);

		const onecClient = {
			listConnections: vi.fn(async () => []),
			listEntities: vi.fn(async () => []),
			entityData: vi.fn(async () => ({
				columns: [],
				rows: [],
				top: 100,
				skip: 0,
				has_more: false,
				cached: false,
			})),
		};
		const result = await handleToolCall(makeRequest(name, args), {
			...stubClients,
			onecClient,
		} as any);

		expect(result.isError).toBeUndefined();
		expect((onecClient as any)[method]).toHaveBeenCalled();
	});

	it("tells the model when no 1C publication is bound", async () => {
		const onecClient = {
			listConnections: vi.fn(async () => []),
		};
		const result = await handleToolCall(makeRequest("onec_list_connections"), {
			...stubClients,
			onecClient,
		} as any);
		expect(result.content[0].text).toContain("No 1C publications are bound");
	});
});

// ---------------------------------------------------------------------------
// handleToolCall – error handling
// ---------------------------------------------------------------------------

describe("handleToolCall – error handling", () => {
	it("returns isError response for an unknown tool name", async () => {
		const result = await handleToolCall(
			makeRequest("completely_unknown_tool"),
			stubClients,
		);
		expect(result.isError).toBe(true);
		expect(result.content[0].text).toContain("Unknown tool");
	});

	it("returns isError response when a domain handler throws synchronously", async () => {
		// The try-catch in handleToolCall catches synchronous throws but not async rejections
		// (because handlers are called with `return`, not `return await`).
		vi.mocked(handleProjectTool).mockImplementationOnce(() => {
			throw new Error("Sync error from handler");
		});
		const result = await handleToolCall(
			makeRequest("list_projects"),
			stubClients,
		);
		expect(result.isError).toBe(true);
		expect(result.content[0].text).toContain("Sync error from handler");
	});

	it("propagates rejection when a domain handler rejects asynchronously", async () => {
		vi.mocked(handleProjectTool).mockRejectedValueOnce(
			new Error("Async API down"),
		);
		await expect(
			handleToolCall(makeRequest("list_projects"), stubClients),
		).rejects.toThrow("Async API down");
	});
});

describe("handleToolCall – workspace tool routing", () => {
	it.each([
		"workspace_inspect",
		"workspace_prepare",
		"git_commit",
		"git_push",
	])("routes %s to handleWorkspaceTool", async (name) => {
		await handleToolCall(makeRequest(name, { projectId: "p1" }), stubClients);
		expect(handleWorkspaceTool).toHaveBeenCalledWith(
			name,
			{ projectId: "p1" },
			stubClients.apiClient,
		);
	});
});

// The web tools run their real handler here (like rag/sql/onec above) and only
// fake the API client: what this has to prove is that the three names reach the
// web client at all, since a tool that is listed but never routed would fail
// every agent's first search with "Unknown tool".
describe("handleToolCall – web tool routing", () => {
	function fakeWebClient() {
		return {
			search: vi.fn(async () => ({
				status: "ok",
				provider: "ddg",
				results: [
					{
						title: "First hit",
						url: "https://example.com/a",
						snippet: "alpha",
					},
				],
			})),
			fetchPage: vi.fn(async () => ({
				status: "ok",
				url: "https://example.com/a",
				title: "A page",
				text: "body text",
				truncated: false,
			})),
			savePage: vi.fn(async () => ({
				status: "ok",
				document_id: "doc-1",
				kb_id: "kb-1",
				changed: true,
				remaining: 19,
			})),
		};
	}

	it("routes web_search to the web client", async () => {
		const webClient = fakeWebClient();
		const result = await handleToolCall(
			makeRequest("web_search", { query: "interstorm release notes", top: 3 }),
			{ ...stubClients, webClient },
		);

		expect(result.isError).toBeUndefined();
		expect(webClient.search).toHaveBeenCalledWith(
			"interstorm release notes",
			3,
			0,
		);
		expect(result.content[0].text).toContain(
			"[1] First hit — https://example.com/a",
		);
	});

	it("routes web_fetch to the web client", async () => {
		const webClient = fakeWebClient();
		const result = await handleToolCall(
			makeRequest("web_fetch", { url: "https://example.com/a" }),
			{ ...stubClients, webClient },
		);

		expect(result.isError).toBeUndefined();
		expect(webClient.fetchPage).toHaveBeenCalledWith("https://example.com/a");
		expect(result.content[0].text).toContain("body text");
	});

	it("routes save_page_to_knowledge to the web client", async () => {
		const webClient = fakeWebClient();
		const result = await handleToolCall(
			makeRequest("save_page_to_knowledge", {
				kb_id: "kb-1",
				url: "https://example.com/a",
			}),
			{ ...stubClients, webClient },
		);

		expect(result.isError).toBeUndefined();
		expect(webClient.savePage).toHaveBeenCalledWith(
			"kb-1",
			"https://example.com/a",
		);
		expect(result.content[0].text).toContain("document_id: doc-1");
	});
});
