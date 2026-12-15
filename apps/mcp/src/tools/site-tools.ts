import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import type { InterstormAPIClient } from "../api/index.js";
import { formatSite } from "../utils/index.js";

const CreateSiteSchema = z.object({
	projectId: z.string(),
	name: z.string(),
	slug: z.string(),
	starter: z.enum(["minimal", "blog", "portfolio", "marks"]).optional(),
	repositoryId: z.string().optional(),
});

/**
 * Returns the site-related MCP tools. The Sites section is the project's
 * Astro sites; creation is the one entry both the UI wizard and agents
 * funnel through (the same POST /projects/{id}/sites the Sites screens
 * call), gated server-side on sites:write.
 */
export function getSiteTools(): Tool[] {
	return [
		{
			name: "create_site",
			description:
				"Create a new Astro site in the project. The site starts in " +
				"status 'creating': Interstorm PRO scaffolds the chosen Astro " +
				"starter into a static environment, links it to a Git " +
				"repository when one is given, and opens a preview once the " +
				"site reaches status 'ready'. The reply carries the site's " +
				"status — read it before telling anyone the site is live. Use " +
				"list_repositories first when the site should be linked to a " +
				"repository from the start.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project. Use list_projects to get the project ID. Do NOT use the project name.",
					},
					name: {
						type: "string",
						description: "The display name of the site.",
					},
					slug: {
						type: "string",
						description:
							"The URL slug, unique within the project: lowercase letters, " +
							"digits and single dashes between them, 1-63 characters " +
							"(e.g. 'my-blog').",
					},
					starter: {
						type: "string",
						enum: ["minimal", "blog", "portfolio", "marks"],
						description:
							"The official Astro starter to scaffold from. Defaults to 'minimal'.",
					},
					repositoryId: {
						type: "string",
						description:
							"Optional repository ID from list_repositories to link the site to. A site can also be created without one and linked later.",
					},
				},
				required: ["projectId", "name", "slug"],
			},
		},
	];
}

/**
 * Handles site-related tool calls.
 * @param toolName - Name of the tool being called
 * @param args - Tool arguments
 * @param client - Interstorm PRO API client instance
 * @returns Tool response
 */
export async function handleSiteTool(
	toolName: string,
	args: any,
	client: InterstormAPIClient,
): Promise<any> {
	switch (toolName) {
		case "create_site": {
			const { projectId, name, slug, starter, repositoryId } =
				CreateSiteSchema.parse(args);
			const site = await client.createSite({
				project_id: projectId,
				name,
				slug,
				starter,
				repository_id: repositoryId,
			});
			// Provisioning is asynchronous: the site comes back still
			// creating (or already ready / error), and only the Sites screens
			// show the progress. Say which of the three it is so the agent
			// never reports a half-built site as live.
			const next =
				site.status === "ready"
					? "The site is ready — its preview is open in the project's Sites section."
					: site.status === "error"
						? `Provisioning ended in an error: ${site.error_message || "no reason given"}. It can be retried from the project's Sites section.`
						: "Provisioning is in progress: the starter is being scaffolded into the site's environment. The site shows up in the project's Sites section once it reaches 'ready'.";
			return {
				content: [
					{
						type: "text",
						text: `Site created successfully:\n\n${formatSite(site)}\n\n${next}`,
					},
				],
			};
		}

		default:
			throw new Error(`Unknown site tool: ${toolName}`);
	}
}
