import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import type { InterstormAPIClient } from "../api/index.js";
import { moreNotice, pagingFields, pagingProperties } from "../api/paginate.js";
import { formatList, formatProject } from "../utils/index.js";

const GetProjectSchema = z.object({
	projectId: z.string(),
});

const CreateProjectSchema = z.object({
	name: z.string(),
	description: z.string().optional(),
});

const UpdateProjectSchema = z.object({
	projectId: z.string(),
	name: z.string().optional(),
	description: z.string().optional(),
});

const DeleteProjectSchema = z.object({
	projectId: z.string(),
});

const GetCrossAccessRosterSchema = z.object({
	projectId: z.string(),
	targetProjectId: z.string(),
});

/**
 * Returns all project-related MCP tools.
 * @returns Array of project tools
 */
const ListProjectsSchema = z.object({ ...pagingFields });

export function getProjectTools(): Tool[] {
	return [
		{
			name: "list_projects",
			description:
				"List the projects accessible to the authenticated user, one page at a time. When more remain, the reply says so and gives a cursor to pass to the next call.",
			inputSchema: {
				type: "object",
				properties: { ...pagingProperties },
			},
		},
		{
			name: "get_project",
			description: "Get details of a specific project",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_projects to get the project ID. Do NOT use the project name.",
					},
				},
				required: ["projectId"],
			},
		},
		{
			name: "create_project",
			description: "Create a new project",
			inputSchema: {
				type: "object",
				properties: {
					name: {
						type: "string",
						description: "The name of the project",
					},
					description: {
						type: "string",
						description: "The description of the project",
					},
				},
				required: ["name"],
			},
		},
		{
			name: "update_project",
			description: "Update an existing project",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_projects to get the project ID. Do NOT use the project name.",
					},
					name: {
						type: "string",
						description: "The new name of the project",
					},
					description: {
						type: "string",
						description: "The new description of the project",
					},
				},
				required: ["projectId"],
			},
		},
		{
			name: "delete_project",
			description: "Delete a project",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_projects to get the project ID. Do NOT use the project name.",
					},
				},
				required: ["projectId"],
			},
		},
		{
			name: "get_cross_access_roster",
			description:
				"The roster behind a cross-project grant: members (principal_id + display name, never email), task types and statuses of a target project that the acting project's allow-list names. Use it when a destination in another project has to name things — e.g. set_site_form_destination with leadProjectId, or a create_task/update_task automation block with project_id: pass assignee_id = the member's principal_id, task_type_id = a task type id (the built-in system type is \"Epic\"), status_id = a status id. Only a site project holding the grant can read it; any other caller gets CROSS_PROJECT_ACCESS_DENIED. The roster is read-only and discloses no email addresses — notifyEmails are passed explicitly as addresses you already have.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The acting project (the one the grant belongs to, typically the site project). Must be the pinned project or one on its cross-project allow-list.",
					},
					targetProjectId: {
						type: "string",
						description:
							"The target project to describe — one named by the acting project's cross-access allow-list (see GET /projects/{projectId}/cross-access/targets / set_site_form_destination's leadProjectId).",
					},
				},
				required: ["projectId", "targetProjectId"],
			},
		},
	];
}

/**
 * Handles project-related tool calls.
 * @param toolName - Name of the tool being called
 * @param args - Tool arguments
 * @param client - Interstorm PRO API client instance
 * @returns Tool response
 */
export async function handleProjectTool(
	toolName: string,
	args: any,
	client: InterstormAPIClient,
): Promise<any> {
	switch (toolName) {
		case "list_projects": {
			const { cursor, pageSize } = ListProjectsSchema.parse(args ?? {});
			const page = await client.listProjects({ cursor, pageSize });
			const formatted = formatList(page.items, formatProject);
			return {
				content: [
					{
						type: "text",
						text: `Projects:\n\n${formatted}${moreNotice(page, "list_projects")}`,
					},
				],
			};
		}

		case "get_project": {
			const { projectId } = GetProjectSchema.parse(args);
			const project = await client.getProject(projectId);
			return {
				content: [
					{
						type: "text",
						text: formatProject(project),
					},
				],
			};
		}

		case "create_project": {
			const { name, description } = CreateProjectSchema.parse(args);
			const project = await client.createProject({ name, description });
			return {
				content: [
					{
						type: "text",
						text: `Project created successfully:\n\n${formatProject(project)}`,
					},
				],
			};
		}

		case "update_project": {
			const { projectId, name, description } = UpdateProjectSchema.parse(args);
			const project = await client.updateProject(projectId, {
				name,
				description,
			});
			return {
				content: [
					{
						type: "text",
						text: `Project updated successfully:\n\n${formatProject(project)}`,
					},
				],
			};
		}

		case "delete_project": {
			const { projectId } = DeleteProjectSchema.parse(args);
			await client.deleteProject(projectId);
			return {
				content: [
					{
						type: "text",
						text: `Project ${projectId} deleted successfully`,
					},
				],
			};
		}

		case "get_cross_access_roster": {
			const { projectId, targetProjectId } =
				GetCrossAccessRosterSchema.parse(args);
			const roster = await client.getCrossAccessRoster(
				projectId,
				targetProjectId,
			);
			const lines: string[] = [];
			lines.push(`Roster of project "${roster.name}" (${roster.project_id}):`);
			lines.push("");
			lines.push(`Members (${roster.members.length}):`);
			for (const m of roster.members) {
				lines.push(
					`- ${m.name}${m.username ? ` (@${m.username})` : ""} [${m.member_type}] principal_id=${m.principal_id} member_id=${m.member_id}`,
				);
			}
			if (roster.members.length === 0) lines.push("- (none)");
			lines.push("");
			lines.push(`Task types (${roster.task_types.length}):`);
			for (const t of roster.task_types) {
				const marks = [
					t.is_system ? "system" : "",
					t.is_default ? "default" : "",
				]
					.filter(Boolean)
					.join(", ");
				lines.push(
					`- ${t.name}${marks ? ` (${marks})` : ""} id=${t.id}`,
				);
			}
			if (roster.task_types.length === 0) lines.push("- (none)");
			lines.push("");
			lines.push(`Statuses (${roster.statuses.length}):`);
			for (const s of roster.statuses) {
				lines.push(
					`- ${s.name} [${s.category}]${s.is_default ? " (default)" : ""} id=${s.id}`,
				);
			}
			if (roster.statuses.length === 0) lines.push("- (none)");
			lines.push("");
			lines.push(
				"Use principal_id as an assignee id, task type id as task_type_id, status id as status_id.",
			);
			return {
				content: [
					{
						type: "text",
						text: lines.join("\n"),
					},
				],
			};
		}

		default:
			throw new Error(`Unknown project tool: ${toolName}`);
	}
}
