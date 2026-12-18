import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import type { InterstormAPIClient } from "../api/index.js";
import { moreNotice, pagingFields, pagingProperties } from "../api/paginate.js";
import type { Site } from "../types/index.js";
import {
	formatList,
	formatSite,
	formatSiteImage,
	formatSiteListItem,
} from "../utils/index.js";

/**
 * Every tool this module answers for: the two reads that let an agent find a
 * site on its own, the four writes on the site itself, and the CMS content
 * trio. The router dispatches on it, so a new tool has to be listed here too.
 */
export const SITE_TOOL_NAMES = [
	"list_sites",
	"get_site",
	"create_site",
	"duplicate_site",
	"commit_site",
	"generate_site_image",
	"list_site_collections",
	"read_site_entry",
	"write_site_entry",
] as const;

const ListSitesSchema = z.object({
	projectId: z.string(),
	search: z.string().optional(),
	statuses: z.array(z.string()).optional(),
	...pagingFields,
});

const SiteRefSchema = z.object({
	projectId: z.string(),
	siteId: z.string(),
});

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

const ListSiteCollectionsSchema = z.object({
	projectId: z.string(),
	siteId: z.string(),
});

const SiteEntrySchema = z.object({
	projectId: z.string(),
	siteId: z.string(),
	collection: z.string(),
	path: z.string(),
});

const WriteSiteEntrySchema = SiteEntrySchema.extend({
	data: z.record(z.string(), z.unknown()),
});

/**
 * Returns the site-related MCP tools. The Sites section holds the project's
 * Astro sites: the two read tools are what lets an agent find a site on its
 * own — every other site tool addresses one by ID, so without them a human
 * has to paste a UUID — creation is the entry both the UI wizard and agents
 * funnel through (the same POST /projects/{id}/sites the Sites screens call),
 * the duplicate tool copies an existing site instead of scaffolding one, the
 * commit tool lands an agent's workspace edits on the site's repository, and
 * the image tool draws into the site's picture library through the
 * admin-managed provider. The content tools read and write the site's Astro
 * content collections through the same endpoints as the in-product CMS editor.
 * The reads are gated on sites:read, the writes on sites:write.
 */
export function getSiteTools(): Tool[] {
	return [
		{
			name: "list_sites",
			description:
				"List the project's Astro sites, one page at a time, each with " +
				"the ID every other site tool needs. Always call this first: " +
				"never invent or guess a site ID, and never ask the user for one " +
				"when it can be read here. Narrow with search (name or slug) or " +
				"statuses when the project holds many sites; duplicate_site, " +
				"commit_site and the content tools need a site in status " +
				"'ready'.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project. Use list_projects to get the project ID. Do NOT use the project name.",
					},
					search: {
						type: "string",
						description:
							"Optional text matched against the site's name and slug.",
					},
					statuses: {
						type: "array",
						items: {
							type: "string",
							enum: ["creating", "provisioning", "ready", "error"],
						},
						description:
							"Optional statuses to keep (e.g. ['ready']). Empty means all.",
					},
					...pagingProperties,
				},
				required: ["projectId"],
			},
		},
		{
			name: "get_site",
			description:
				"Read one site's full state: status, provisioning error, starter, " +
				"linked repository and environment, hosting mode, custom domain and " +
				"public address, languages, auto-deploy switch. Use it to check " +
				"whether a create_site/duplicate_site has finished ('ready') or " +
				"failed ('error' carries the reason) before reporting the site as " +
				"live, and to confirm a domain or auto-deploy setting.",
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
							"The technical UUID of the site, from list_sites or create_site.",
					},
				},
				required: ["projectId", "siteId"],
			},
		},
		{
			name: "create_site",
			description:
				"Create a brand new Astro site in the project, scaffolded from an " +
				"Astro starter. To copy a site that already exists use " +
				"duplicate_site instead. The site starts in " +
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
				"Copy an existing Astro site into a new one — the way to branch a " +
				"site into a variant, a new language market or a staged copy. Find " +
				"the source with list_sites first. The copy gets the " +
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
							"The technical UUID of the site to copy, from list_sites.",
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
						description: "The technical UUID of the site, from list_sites.",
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
						description: "The technical UUID of the site, from list_sites.",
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
		{
			name: "list_site_collections",
			description:
				"List the site's Astro content collections (blog posts, pages, " +
				"projects — whatever the site's src/content.config defines) with " +
				"the field schema each one expects and the entry files it holds. " +
				"Call this before read_site_entry or write_site_entry: it gives the " +
				"collection names and the exact entry paths the CMS endpoints take. " +
				"An empty list means the site has no content collections yet - say " +
				"so instead of inventing one.",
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
						description: "The technical UUID of the site, from list_sites.",
					},
				},
				required: ["projectId", "siteId"],
			},
		},
		{
			name: "read_site_entry",
			description:
				"Read one CMS content entry's data — the JSON payload of a .json " +
				"file or the frontmatter fields of a markdown one. This is the CMS's " +
				"own view and the base for an edit: pass the collection name and the " +
				"entry path exactly as list_site_collections reports it. The markdown " +
				"body is not part of this payload - for the prose of an article read " +
				"the file in the site workspace.",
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
						description: "The technical UUID of the site, from list_sites.",
					},
					collection: {
						type: "string",
						description:
							"The collection name, from list_site_collections (e.g. 'posts').",
					},
					path: {
						type: "string",
						description:
							"The entry's file path, as reported by list_site_collections ('src/content/posts/hello.md') or relative to the collection ('hello.md'). Extension included.",
					},
				},
				required: ["projectId", "siteId", "collection", "path"],
			},
		},
		{
			name: "write_site_entry",
			description:
				"Create or update one CMS content entry: the data is validated " +
				"against the collection's real schema inside the site's environment " +
				"before anything is written, the file is saved, and when the site has " +
				"a repository linked the change is committed and pushed (auto-deploy " +
				"then republishes). Send every field the schema requires — a missing " +
				"required field comes back as a validation error quoting the field. " +
				"The markdown body of an existing entry is left untouched; write the " +
				"prose as a workspace file. Prefer this over hand-editing content " +
				"files when the site has collections.",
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
							"The technical UUID of the site, from list_sites. Must be in status 'ready'.",
					},
					collection: {
						type: "string",
						description: "The collection name, from list_site_collections.",
					},
					path: {
						type: "string",
						description:
							"Entry file path inside the collection ('hello.md', 'guides/setup.json'); a project-relative path from list_site_collections is accepted too. New entries are created when the file does not exist.",
					},
					data: {
						type: "object",
						description:
							"The entry's fields as one JSON object — frontmatter fields for markdown, the whole payload for .json files. Must satisfy the collection's schema.",
					},
				},
				required: ["projectId", "siteId", "collection", "path", "data"],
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
 * Summarises one collection's dumped JSON-Schema as a field list an agent can
 * write against: `name: type` per property, `?` for optional ones, enum values
 * spelled out. The dump comes from the site's real Zod schema, so this is the
 * contract `write_site_entry` is validated against — reading it beats guessing
 * field names.
 * @param schema - The collection's JSON-Schema form
 * @returns One-line field summary, empty when the collection declares none
 */
function describeCollectionFields(
	schema: Record<string, unknown> | undefined,
): string {
	const properties = schema?.properties;
	if (!properties || typeof properties !== "object") return "";
	const required = Array.isArray(schema?.required) ? schema.required : [];
	return Object.entries(properties as Record<string, any>)
		.map(([name, def]) => {
			const kind = def?.enum
				? (def.enum as unknown[]).join("|")
				: (def?.format ?? def?.type ?? "any");
			return `${required.includes(name) ? "" : "?"}${name}: ${kind}`;
		})
		.join(", ");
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
		case "list_sites": {
			const { projectId, search, statuses, cursor, pageSize } =
				ListSitesSchema.parse(args ?? {});
			const page = await client.listSites(projectId, {
				cursor,
				pageSize,
				...(search ? { search } : {}),
				...(statuses?.length ? { statuses } : {}),
			});
			return {
				content: [
					{
						type: "text",
						text: `Sites:\n\n${formatList(page.items, formatSiteListItem)}${moreNotice(page, "list_sites")}`,
					},
				],
			};
		}

		case "get_site": {
			const { projectId, siteId } = SiteRefSchema.parse(args);
			const site = await client.getSite(projectId, siteId);
			return {
				content: [
					{
						type: "text",
						text: `${formatSite(site)}\n\n${provisioningNote(site)}`,
					},
				],
			};
		}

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

		case "list_site_collections": {
			const { projectId, siteId } = ListSiteCollectionsSchema.parse(args);
			const dump = await client.listSiteCollections(projectId, siteId);
			const collections = dump.collections ?? [];
			if (collections.length === 0) {
				return {
					content: [
						{
							type: "text",
							text: "This site has no content collections yet — its Astro config declares none, so there is nothing for the CMS tools to read or write. Content has to be added as files in the site workspace.",
						},
					],
				};
			}
			const lines = collections.map((collection) => {
				const paths = collection.entry_paths ?? [];
				return [
					`Collection: ${collection.name}`,
					`  fields: ${describeCollectionFields(collection.schema) || "(none declared)"}`,
					`  entries (${paths.length}): ${paths.length ? paths.join(", ") : "(none yet)"}`,
				].join("\n");
			});
			return {
				content: [
					{
						type: "text",
						text: `Content collections:\n\n${lines.join("\n\n")}\n\nPass a collection name and one of its entry paths to read_site_entry or write_site_entry.`,
					},
				],
			};
		}

		case "read_site_entry": {
			const { projectId, siteId, collection, path } =
				SiteEntrySchema.parse(args);
			const entry = await client.getSiteEntry(
				projectId,
				siteId,
				collection,
				path,
			);
			return {
				content: [
					{
						type: "text",
						text: `Entry ${collection}/${entry?.path ?? path}:\n\n${JSON.stringify(entry?.data ?? {}, null, 2)}\n\nThis is the entry's data only — the markdown body lives in the file itself, read it from the site workspace.`,
					},
				],
			};
		}

		case "write_site_entry": {
			const { projectId, siteId, collection, path, data } =
				WriteSiteEntrySchema.parse(args);
			const entry = await client.saveSiteEntry(
				projectId,
				siteId,
				collection,
				path,
				data,
			);
			return {
				content: [
					{
						type: "text",
						text: `Entry saved:\n\nCollection: ${collection}\nPath: ${entry?.path ?? path}\nData:\n${JSON.stringify(entry?.data ?? data, null, 2)}\n\nThe collection's own schema accepted the data. The site's repository, when one is linked, got a commit for it — with auto-deploy on, the rebuild is already queued.`,
					},
				],
			};
		}

		default:
			throw new Error(`Unknown site tool: ${toolName}`);
	}
}
