import type { CallToolRequest, Tool } from "@modelcontextprotocol/sdk/types.js";
import type {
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
} from "../api/index.js";
import { convertersReady, formatToolError } from "../utils/index.js";
import {
	getAnnotationTools,
	handleAnnotationTool,
} from "./annotation-tools.js";
import { ASK_TOOL_NAMES, getAskTools, handleAskTool } from "./ask-tools.js";
import {
	getAttachmentTools,
	handleAttachmentTool,
} from "./attachment-tools.js";
import {
	getAutomationTools,
	handleAutomationTool,
} from "./automation-tools.js";
import {
	CONVERSATION_TOOL_NAMES,
	getConversationTools,
	handleConversationTool,
} from "./conversation-tools.js";
import {
	getDocActivityTools,
	handleDocActivityTool,
} from "./doc-activity-tools.js";
import {
	DOC_MIRROR_TOOL_NAMES,
	getDocMirrorTools,
	handleDocMirrorTool,
} from "./doc-mirror-tools.js";
import {
	getFilesystemDocTools,
	handleFilesystemDocTool,
} from "./filesystem-doc-tools.js";
import { GIT_TOOL_NAMES, getGitTools, handleGitTool } from "./git-tools.js";
import {
	getImageTools,
	handleImageTool,
	IMAGE_TOOL_NAMES,
} from "./image-tools.js";
import { getMailTools, handleMailTool, MAIL_TOOL_NAMES } from "./mail-tools.js";
import {
	getMeetingTools,
	handleMeetingTool,
	MEETING_TOOL_NAMES,
} from "./meeting-tools.js";
import {
	getProjectMemberTools,
	getProjectRoleTools,
	handleProjectMemberTool,
} from "./member-tools.js";
import {
	getMemoryTools,
	handleMemoryTool,
	MEMORY_TOOL_NAMES,
} from "./memory-tools.js";
import {
	getOfficeTools,
	handleOfficeTool,
	OFFICE_TOOL_NAMES,
} from "./office-tools.js";
import { getOnecTools, handleOnecTool, ONEC_TOOL_NAMES } from "./onec-tools.js";
import { getProjectTools, handleProjectTool } from "./project-tools.js";
import { getRAGTools, handleRAGTool, RAG_TOOL_NAMES } from "./rag-tools.js";
import { getRepoTools, handleRepoTool } from "./repo-tools.js";
import { getSearchTools, handleSearchTool } from "./search-tools.js";
import { getSiteTools, handleSiteTool, SITE_TOOL_NAMES } from "./site-tools.js";
import { getSprintTools, handleSprintTool } from "./sprint-tools.js";
import { getSQLTools, handleSQLTool, SQL_TOOL_NAMES } from "./sql-tools.js";
import {
	getTaskActivityTools,
	handleTaskActivityTool,
} from "./task-activity-tools.js";
import { getTaskLinkTools, handleTaskLinkTool } from "./task-link-tools.js";
import { getTaskTools, handleTaskTool } from "./task-tools.js";
import {
	getTaskStatusTools,
	getTaskTypeTools,
	handleTaskTypeTool,
} from "./task-type-tools.js";
import {
	getCustomFieldTools,
	getViewTools,
	handleViewTool,
} from "./view-tools.js";
import { getWebTools, handleWebTool, WEB_TOOL_NAMES } from "./web-tools.js";
import {
	getWorkspaceTools,
	handleWorkspaceTool,
	WORKSPACE_TOOL_NAMES,
} from "./workspace-tools.js";

/**
 * Returns all available MCP tools.
 */
export function getAllTools(): Tool[] {
	return [
		...getProjectTools(),
		...getTaskTools(),
		...getSprintTools(),
		...getFilesystemDocTools(),
		...getSearchTools(),
		...getSiteTools(),
		...getProjectMemberTools(),
		...getProjectRoleTools(),
		...getTaskTypeTools(),
		...getTaskStatusTools(),
		...getViewTools(),
		...getCustomFieldTools(),
		...getAttachmentTools(),
		...getTaskActivityTools(),
		...getTaskLinkTools(),
		...getAutomationTools(),
		...getDocActivityTools(),
		...getDocMirrorTools(),
		...getRepoTools(),
		...getWorkspaceTools(),
		...getGitTools(),
		...getConversationTools(),
		...getOfficeTools(),
		...getImageTools(),
		...getAnnotationTools(),
		...getAskTools(),
		...getMemoryTools(),
		...getRAGTools(),
		...getSQLTools(),
		...getOnecTools(),
		...getWebTools(),
		...getMailTools(),
		...getMeetingTools(),
	];
}

/**
 * Handles incoming tool calls.
 * Routes the call to the appropriate handler based on tool name.
 */
export async function handleToolCall(
	request: CallToolRequest,
	clients: {
		apiClient: InterstormAPIClient;
		extendedClient: InterstormAPIExtendedClient;
		viewsClient: InterstormAPIViewsClient;
		taskExtendedClient: InterstormAPITaskExtendedClient;
		docClient: InterstormAPIDocClient;
		automationClient: InterstormAPIAutomationClient;
		conversationClient: InterstormAPIConversationClient;
		annotationClient: InterstormAPIAnnotationClient;
		memoryClient: InterstormAPIMemoryClient;
		ragClient: InterstormAPIRAGClient;
		sqlClient: InterstormAPISQLClient;
		onecClient: InterstormAPIOnecClient;
		webClient: InterstormAPIWebClient;
		mailClient: InterstormAPIMailClient;
		meetingClient: InterstormAPIMeetingClient;
	},
): Promise<any> {
	// The Markdown editor the document tools convert with loads in the
	// background (see utils/converters.ts): a call that lands before that
	// warm-up finishes has to wait for it here, or the conversion throws.
	await convertersReady();
	const { name, arguments: args } = request.params;

	try {
		// Project tools
		if (
			name === "list_projects" ||
			name === "get_project" ||
			name === "create_project" ||
			name === "update_project" ||
			name === "delete_project" ||
			name === "get_cross_access_roster"
		) {
			return handleProjectTool(name, args, clients.apiClient);
		}

		// Task tools
		if (
			name === "list_tasks" ||
			name === "get_task" ||
			name === "get_task_by_number" ||
			name === "create_task" ||
			name === "update_task" ||
			name === "delete_task"
		) {
			return handleTaskTool(
				name,
				args,
				clients.apiClient,
				clients.taskExtendedClient,
				clients.viewsClient,
			);
		}

		// Sprint tools
		if (
			name === "list_sprints" ||
			name === "get_sprint" ||
			name === "create_sprint" ||
			name === "update_sprint" ||
			name === "delete_sprint" ||
			name === "complete_sprint"
		) {
			return handleSprintTool(name, args, clients.apiClient);
		}

		// Filesystem document tools
		if (
			name === "list_docs" ||
			name === "read_doc" ||
			name === "write_doc" ||
			name === "delete_doc" ||
			name === "move_doc" ||
			name === "grep_docs" ||
			name === "edit_doc"
		) {
			return handleFilesystemDocTool(
				name,
				args,
				clients.apiClient,
				clients.docClient,
				clients.extendedClient,
			);
		}

		// Document mirror tools (pull_docs, push_docs)
		if (DOC_MIRROR_TOOL_NAMES.has(name)) {
			return handleDocMirrorTool(name, args, clients.docClient);
		}

		// Search tools
		if (name === "search_docs" || name === "search_tasks") {
			return handleSearchTool(name, args, clients.apiClient, clients.docClient);
		}

		// Site tools (the project's Astro sites — the Sites section). The reads
		// come first because they are what makes a site findable: every write
		// addresses one by ID. create_site scaffolds a new site over the same
		// endpoint the UI wizard posts to, duplicate_site copies an existing one,
		// commit_site lands an editing turn on the repository,
		// generate_site_image draws into the site's picture library, and the
		// content trio reads/writes the CMS collections through the endpoints the
		// in-product editor uses.
		if ((SITE_TOOL_NAMES as readonly string[]).includes(name)) {
			return handleSiteTool(name, args, clients.apiClient);
		}

		// Project member and role tools
		if (
			name === "list_project_members" ||
			name === "add_project_member" ||
			name === "get_my_project_permissions" ||
			name === "update_project_member_role" ||
			name === "remove_project_member" ||
			name === "list_project_roles" ||
			name === "create_project_role" ||
			name === "update_project_role" ||
			name === "delete_project_role"
		) {
			return handleProjectMemberTool(name, args, clients.extendedClient);
		}

		// Task type and status tools
		if (
			name === "list_task_types" ||
			name === "create_task_type" ||
			name === "update_task_type" ||
			name === "delete_task_type" ||
			name === "set_default_task_type" ||
			name === "list_task_statuses" ||
			name === "create_task_status" ||
			name === "update_task_status" ||
			name === "delete_task_status" ||
			name === "set_default_task_status"
		) {
			return handleTaskTypeTool(name, args, clients.extendedClient);
		}

		// View and custom field tools
		if (
			name === "list_views" ||
			name === "create_view" ||
			name === "reorder_views" ||
			name === "get_view" ||
			name === "update_view" ||
			name === "delete_view" ||
			name === "list_task_positions" ||
			name === "bulk_move_tasks" ||
			name === "move_task" ||
			name === "list_custom_fields" ||
			name === "create_custom_field" ||
			name === "get_custom_field" ||
			name === "update_custom_field" ||
			name === "delete_custom_field"
		) {
			return handleViewTool(name, args, clients.viewsClient);
		}

		// Attachment tools
		if (
			name === "upload_task_attachment" ||
			name === "list_task_attachments" ||
			name === "get_attachment_download_url" ||
			name === "read_task_attachment" ||
			name === "delete_task_attachment"
		) {
			return handleAttachmentTool(name, args, clients.viewsClient);
		}

		// Task activity tools
		if (
			name === "list_task_activities" ||
			name === "add_task_comment" ||
			name === "update_task_comment" ||
			name === "delete_task_comment"
		) {
			return handleTaskActivityTool(name, args, clients.taskExtendedClient);
		}

		// Task link tools
		if (
			name === "list_task_links" ||
			name === "create_task_link" ||
			name === "delete_task_link"
		) {
			return handleTaskLinkTool(name, args, clients.taskExtendedClient);
		}

		// Automation tools
		if (
			name === "get_automation" ||
			name === "create_automation" ||
			name === "update_automation" ||
			name === "delete_automation" ||
			name === "list_plugin_node_types" ||
			name === "list_docauto_forms"
		) {
			return handleAutomationTool(name, args, clients.automationClient);
		}

		// Document activity tools
		if (
			name === "list_doc_activities" ||
			name === "add_doc_comment" ||
			name === "update_doc_comment" ||
			name === "delete_doc_comment"
		) {
			return handleDocActivityTool(name, args, clients.docClient);
		}

		// Repository tools
		if (
			name === "list_repositories" ||
			name === "clone_repository" ||
			name === "push_branch"
		) {
			return handleRepoTool(name, args, clients.apiClient);
		}

		// Git review / comment / issue / CI tools
		if ((GIT_TOOL_NAMES as readonly string[]).includes(name)) {
			return handleGitTool(name, args, clients.apiClient);
		}

		// Workspace tools (inspect/prepare a checkout, commit, push)
		if ((WORKSPACE_TOOL_NAMES as readonly string[]).includes(name)) {
			return handleWorkspaceTool(name, args, clients.apiClient);
		}

		// Conversation tools (read / attach / list)
		if ((CONVERSATION_TOOL_NAMES as readonly string[]).includes(name)) {
			return handleConversationTool(name, args, clients.conversationClient);
		}

		// Image generation through the workspace's configured provider
		if ((IMAGE_TOOL_NAMES as readonly string[]).includes(name)) {
			return handleImageTool(name, args, clients.conversationClient);
		}

		// Office files (docx/pdf/xlsx/csv/pptx) built here and attached to the
		// conversation — the fast path has no filesystem to write them to.
		if ((OFFICE_TOOL_NAMES as readonly string[]).includes(name)) {
			return handleOfficeTool(name, args, clients.conversationClient);
		}

		// Page annotation ("comment") tools
		if (name === "list_annotations" || name === "get_annotation") {
			return handleAnnotationTool(name, args, clients.annotationClient);
		}

		// Ask-the-user (multiple-choice question) tool
		if ((ASK_TOOL_NAMES as readonly string[]).includes(name)) {
			return handleAskTool(
				name,
				args,
				clients.taskExtendedClient,
				clients.docClient,
			);
		}

		// Long-term memory (memory_save / memory_list / memory_delete / memory_save_file / get_memory_file)
		if ((MEMORY_TOOL_NAMES as readonly string[]).includes(name)) {
			return handleMemoryTool(name, args, clients.memoryClient);
		}

		// Knowledge bases (rag_search / rag_list_documents)
		if ((RAG_TOOL_NAMES as readonly string[]).includes(name)) {
			return handleRAGTool(name, args, clients.ragClient);
		}

		// Bound SQL databases (sql_list_connections / sql_list_tables /
		// sql_table_schema / sql_query)
		if ((SQL_TOOL_NAMES as readonly string[]).includes(name)) {
			return handleSQLTool(name, args, clients.sqlClient);
		}

		// Bound 1C publications (onec_list_connections / onec_list_entities /
		// onec_entity_data)
		if ((ONEC_TOOL_NAMES as readonly string[]).includes(name)) {
			return handleOnecTool(name, args, clients.onecClient);
		}

		// The web (web_search / web_fetch / save_page_to_knowledge). The API
		// process makes every request, so the switch that turns these off can
		// live there rather than in the sandbox.
		if ((WEB_TOOL_NAMES as readonly string[]).includes(name)) {
			return handleWebTool(name, args, clients.webClient);
		}

		// The project's mail service desk: reading requests and answering them
		// through a team mailbox. Gated by mail:read / mail:write server-side, the
		// same as the screens are.
		if ((MAIL_TOOL_NAMES as readonly string[]).includes(name)) {
			return handleMailTool(name, args, clients.mailClient);
		}

		// Project meetings: booking one and reading what is booked. The same
		// routes the Meetings page uses, so meetings:write decides server-side.
		if (MEETING_TOOL_NAMES.has(name)) {
			return handleMeetingTool(name, args, clients.meetingClient);
		}

		throw new Error(`Unknown tool: ${name}`);
	} catch (error) {
		return {
			content: [
				{
					type: "text",
					text: `Error: ${formatToolError(error)}`,
				},
			],
			isError: true,
		};
	}
}
