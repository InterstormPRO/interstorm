import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import type { InterstormAPIClient } from "../api/index.js";
import type { Site } from "../types/index.js";
import { formatSite, formatSiteImage } from "../utils/index.js";

const CreateSiteSchema = z.object({
	projectId: z.string(),
	name: z.string(),
	slug: z.string(),
	starter: z.enum(["minimal", "blog", "portfolio", "marks"]).optional(),
	repositoryId: z.string().optional(),
});

const DuplicateSiteSchema = z.object({
	projectId: z.string(),
	siteId: z.string(),
	name: z.string(),
	slug: z.string(),
	repositoryId: z.string().optional(),
});

const CommitSiteSchema = z.object({
	projectId: z.string(),
	siteId: z.string(),
	message: z.string().optional(),
});

const GenerateSiteImageSchema = z.object({
	projectId: z.string(),
	siteId: z.string(),
	prompt: z.string(),
	name: z.string().optional(),
	size: z.string().optional(),
});

/**
 * Returns the site-related MCP tools. The Sites section holds the project's
 * Astro sites: creation is the entry both the UI wizard and agents funnel
 * through (the same POST /projects/{id}/sites the Sites screens call), the
 * duplicate tool copies an existing site instead of scaffolding one, the
 * commit tool lands an agent's workspace edits on the site's repository, and
 * the image tool draws into the site's picture library through the
 * admin-managed provider. All four are gated server-side on sites:write.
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
		{
			name: "duplicate_site",
			description:
				"Copy an existing Astro site into a new one. The copy gets the " +
				"source site's project files (its Astro sources, content " +
				"collections and image library) and its starter, plus a brand " +
				"new environment: it does NOT inherit the original's domain, " +
				"public address, auto-deploy switch or lead intake, so form " +
				"submissions never get diverted. The source must be in status " +
				"'ready'. Give repositoryId only for a repository the user " +
				"created beforehand and wants the copy pushed to - Interstorm " +
				"PRO cannot create repositories - and the copy is provisioned " +
				"asynchronously, so read the status in the reply.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project. Do NOT use the project name.",
					},
					siteId: {
						type: "string",
						description:
							"The technical UUID of the site to copy, from create_site or the Sites screens.",
					},
					name: {
						type: "string",
						description: "Display name for the copy.",
					},
					slug: {
						type: "string",
						description:
							"URL slug for the copy, unique within the project: lowercase letters, " +
							"digits and single dashes between them, 1-63 characters.",
					},
					repositoryId: {
						type: "string",
						description:
							"Optional ID of an EMPTY repository from list_repositories the copy is linked to and pushed to. The user creates it first.",
					},
				},
				required: ["projectId", "siteId", "name", "slug"],
			},
		},
		{
			name: "commit_site",
			description:
				"Commit the site workspace and push it to the site's linked Git " +
				"repository. Use this as the last step of an editing turn: the " +
				"repository is the source of truth for the site, and auto-deploy " +
				"(when enabled) rebuilds and republishes from the pushed commit. " +
				"Unlike git_push this is allowed on the site's default branch, " +
				"because the push IS the release step. Requires a repository " +
				"linked to the site (SITE_NO_REPOSITORY otherwise) and a site in " +
				"status 'ready'. Reports committed=false when the working tree " +
				"was already clean.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project. Do NOT use the project name.",
					},
					siteId: {
						type: "string",
						description:
							"The technical UUID of the site, from create_site or the Sites screens.",
					},
					message: {
						type: "string",
						description:
							"Commit message describing the edits. Defaults to a generic 'ai: update site'.",
					},
				},
				required: ["projectId", "siteId"],
			},
		},
		{
			name: "generate_site_image",
			description:
				"Generate an image with the instance's configured image provider " +
				"and write it into the site's public/images library, committing it " +
				"to the site's repository when one is linked. Reference the result " +
				"in Astro content as the returned url (e.g. '/images/hero.png') — " +
				"never invent a filename. Fails with IMAGE_PROVIDER_NOT_CONFIGURED " +
				"when the instance has no image provider: then tell the user to " +
				"configure it in the admin settings instead of retrying.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project. Do NOT use the project name.",
					},
					siteId: {
						type: "string",
						description: "The technical UUID of the site.",
					},
					prompt: {
						type: "string",
						description:
							"Text description of the picture to draw, in the language the provider handles best.",
					},
					name: {
						type: "string",
						description:
							"Optional exact filename in the library, extension included (e.g. 'hero.png'). A name without an extension gets the provider's; when omitted a timestamped 'generated-...' name is used.",
					},
					size: {
						type: "string",
						description:
							"Optional 'WxH' size (e.g. '1024x1024'). Empty uses the provider default.",
					},
				},
				required: ["projectId", "siteId", "prompt"],
			},
		},
	];
}

/**
 * The status sentence both asynchronous creations end with. A reply is never
 * "live" until the site's own status says so: provisioning is queued, runs on
 * the worker, and can end in an error the site page can retry.
 */
function provisioningNote(site: Site): string {
	if (site.status === "ready") {
		return "The site is ready — its preview is open in the project's Sites section.";
	}
	if (site.status === "error") {
		return `Provisioning ended in an error: ${site.error_message || "no reason given"}. It can be retried from the project's Sites section.`;
	}
	return "Provisioning is in progress: the site's environment is being prepared. It shows up in the project's Sites section once it reaches 'ready'.";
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
			return {
				content: [
					{
						type: "text",
						text: `Site created successfully:\n\n${formatSite(site)}\n\n${provisioningNote(site)}`,
					},
				],
			};
		}

		case "duplicate_site": {
			const { projectId, siteId, name, slug, repositoryId } =
				DuplicateSiteSchema.parse(args);
			const site = await client.duplicateSite({
				project_id: projectId,
				site_id: siteId,
				name,
				slug,
				repository_id: repositoryId,
			});
			// The copy is queued, not built: the worker archives the source
			// workspace into the copy's own environment off the request path.
			return {
				content: [
					{
						type: "text",
						text: `Site duplicated successfully:\n\n${formatSite(site)}\n\n${provisioningNote(site)}\n\nThe copy has its own domain slot and its own lead intake - set them up separately; nothing points at the source site.`,
					},
				],
			};
		}

		case "commit_site": {
			const { projectId, siteId, message } = CommitSiteSchema.parse(args);
			const result = await client.commitSiteWorkspace(
				projectId,
				siteId,
				message,
			);
			return {
				content: [
					{
						type: "text",
						text: result.committed
							? "Site workspace committed and pushed to the linked repository. Auto-deploy, when the site has it on, picks the push up and republishes."
							: "Nothing to commit: the site workspace already matches its last commit, so no push happened.",
					},
				],
			};
		}

		case "generate_site_image": {
			const { projectId, siteId, prompt, name, size } =
				GenerateSiteImageSchema.parse(args);
			const image = await client.generateSiteImage(projectId, siteId, {
				prompt,
				name,
				size,
			});
			return {
				content: [
					{
						type: "text",
						text: `Image generated into the site library:\n\n${formatSiteImage(image)}`,
					},
				],
			};
		}

		default:
			throw new Error(`Unknown site tool: ${toolName}`);
	}
}
