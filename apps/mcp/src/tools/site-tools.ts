import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import type { InterstormAPIClient } from "../api/index.js";
import { moreNotice, pagingFields, pagingProperties } from "../api/paginate.js";
import type { Site, SiteKitResult } from "../types/index.js";
import {
	formatList,
	formatSite,
	formatSiteForm,
	formatSiteFormDestinations,
	formatSiteFormList,
	formatSiteImage,
	formatSiteListItem,
	formatSitePageList,
} from "../utils/index.js";

/**
 * Every tool this module answers for: the two reads that let an agent find a
 * site on its own, the five writes on the site itself, the CMS content trio,
 * the named lead forms and where their submissions go, the pages inventory
 * and create, and the image tool.
 * The router dispatches on it, so a new tool has to be listed here too.
 */
export const SITE_TOOL_NAMES = [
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

/** One field of a named form, in the tool's own vocabulary. */
const SiteFormFieldSchema = z.object({
	key: z
		.string()
		.regex(
			/^[a-z][a-z0-9_]*$/,
			"a bare lowercase identifier: it is the input's name and the automation event field ({{event.<key>}})",
		),
	label: z.string().max(120),
	type: z.enum(["text", "email", "tel", "textarea", "select", "checkbox"]),
	required: z.boolean().optional(),
	placeholder: z.string().max(120).optional(),
	options: z.array(z.string().max(120)).max(20).optional(),
});

/** The form's own fields, shared by create and update — the slug goes with both because the API checks it on a PATCH too. */
const SiteFormFieldsSchema = z.object({
	projectId: z.string(),
	siteId: z.string(),
	slug: z
		.string()
		.regex(
			/^[a-z0-9]+(?:-[a-z0-9]+)*$/,
			"lowercase letters, digits and single dashes between them (no leading, trailing or doubled dash)",
		)
		.max(40),
	name: z.string().max(100),
	fields: z.array(SiteFormFieldSchema).max(12).optional(),
	submitLabel: z.string().max(60).optional(),
	successText: z.string().max(200).optional(),
});

const CreateSiteFormSchema = SiteFormFieldsSchema;

const UpdateSiteFormSchema = SiteFormFieldsSchema.extend({
	formId: z.string(),
});

const SetSiteFormDestinationSchema = z.object({
	projectId: z.string(),
	siteId: z.string(),
	formId: z.string(),
	kind: z.enum(["lead_task", "automation"]),
	leadProjectId: z.string().nullable().optional(),
	tags: z.array(z.string()).max(20).optional(),
	assigneeId: z.string().nullable().optional(),
	taskTypeId: z.string().nullable().optional(),
	dueDays: z.number().int().min(0).max(365).nullable().optional(),
	notifyEmails: z.array(z.string()).max(10).optional(),
	automationId: z.string().nullable().optional(),
	nodeId: z.string().nullable().optional(),
});

// The route shape the service enforces: lowercase segments of latin letters,
// digits and dashes, joined by single slashes, no traversal. Checked here so
// the agent gets the complaint before a round trip.
const SitePageRouteSchema = z
	.string()
	.min(1)
	.max(120)
	.refine(
		(route) =>
			!route.includes("..") &&
			!route.includes("//") &&
			route
				.replace(/^\/+|\/+$/g, "")
				.split("/")
				.every((segment) => /^[a-z0-9][a-z0-9_-]*$/.test(segment)),
		"lowercase latin letters, digits and dashes per segment, e.g. 'about' or 'blog/post'",
	);

const ListSitePagesSchema = z.object({
	projectId: z.string(),
	siteId: z.string(),
});

const CreateSitePageSchema = z.object({
	projectId: z.string(),
	siteId: z.string(),
	route: SitePageRouteSchema,
	title: z.string().min(1).max(100),
	description: z.string().max(200).optional(),
	template: z.enum(["page", "landing", "contacts"]).optional(),
	addToMenu: z.boolean().optional(),
});

/**
 * Returns the site-related MCP tools. The Sites section holds the project's
 * Astro sites: the two read tools are what lets an agent find a site on its
 * own — every other site tool addresses one by ID, so without them a human
 * has to paste a UUID — creation is the entry both the UI wizard and agents
 * funnel through (the same POST /projects/{id}/sites the Sites screens call),
 * the duplicate tool copies an existing site instead of scaffolding one, the
 * commit tool lands an agent's workspace edits in the site's own git
 * history, the
 * kit tool installs the shared chrome every page builds on, and the image
 * tool draws into the site's picture library through the
 * admin-managed provider. The content tools read and write the site's Astro
 * content collections through the same endpoints as the in-product CMS editor.
 * The forms group is the site's intake: what a page can render, what it
 * collects and where a submission lands — the same routes the "Forms and
 * leads" panel posts to, minus the credential, which the client strips.
 * The pages pair is the route inventory and one new page; a page is a 'pages'
 * collection entry, which is why an agent's copy lands as content the owner can
 * still click in the studio — src/paca-kit/README.md states that contract, and
 * the kit's data-paca-field markers are what the preview reads.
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
				"'ready'. Every site tool needs the caller to hold sites:read " +
				"(403 FORBIDDEN otherwise) and answers 403 SITE_MODULE_DISABLED " +
				"while the project's sites module is switched off — only a super " +
				"admin turns it on and published sites keep working; a 403 is not " +
				"a missing site, so don't retry with another ID.",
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
				"Commit the site workspace into the site's own git history. Use " +
				"this as the last step of an editing turn: the workspace commit IS " +
				"the site's version, so no linked repository is required. When the " +
				"site does have one, the commit is pushed there as a mirror and a " +
				"refused push never undoes the commit. On a site hosted by the " +
				"platform with auto-publish on, the commit itself schedules the " +
				"rebuild of its subdomain a few seconds later — do not call " +
				"git_push and do not ask the user to link a repository. Needs only " +
				"a site in status 'ready'. Returns {committed, sha, pushed}; " +
				"committed=false means the tree already matched its last commit.",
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
			name: "apply_site_kit",
			description:
				"Install or refresh the site kit: the shared chrome every site's pages build on — " +
				"src/paca-kit with SiteLayout, SiteHead, SiteHeader, SiteFooter, SitePage, PageHero, " +
				"PageSection, Button, LeadForm, the `site` and `pages` collections, forms.json, " +
				"kit.manifest.json and README.md. Idempotent and safe to call at any " +
				"time: product-owned files are rewritten, while the owner's content, " +
				"src/content/site/site.json, the pages entries and the site's own pages are never touched, and the " +
				"write is committed into the site's own git history. Call it before writing a page (so " +
				"the page can use SiteLayout), after importing a starter or duplicating a site, " +
				"and whenever the answer has to say whether the chrome is in the tree: " +
				"installed=true means every component is present and files is what this pass " +
				"rewrote — 0 on a no-op re-apply. Read src/paca-kit/README.md before restyling a kit " +
				"component: it states the contract the studio's inline editor depends on (keep every " +
				"data-paca-field and data-paca-kind marker). Needs a site in status 'ready'; a site still " +
				"provisioning gets the kit from its provisioner.",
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
			name: "generate_site_image",
			description:
				"Generate an image with the instance's configured image provider " +
				"and write it into the site's public/images library, committing it " +
				"into the site's own git history, and pushed to its mirror when one is " +
				"linked. Reference the result " +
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
				"List the site's Astro content collections (the kit's `site` settings and " +
				"`pages` entries, plus blog posts, " +
				"projects — whatever the site's src/content.config defines) with " +
				"the field schema each one expects and the entry files it holds. " +
				"Call this before read_site_entry or write_site_entry: it gives the " +
				"collection names and the exact entry paths the CMS endpoints take. " +
				"A `pages` collection means the site's pages are inline-editable in the " +
				"studio, so a wholesale rewrite of one entry's data can undo what the " +
				"owner typed there — read the entry first. An empty list means the site has no content collections yet - say " +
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
				"before anything is written, the file is saved, and the change is " +
				"always committed into the site's own git history — on a platform-hosted " +
				"site that by itself schedules a republish. Send every field the schema " +
				"requires — a missing " +
				"required field comes back as a validation error quoting the field. " +
				"The markdown body of an existing entry is left untouched; write the " +
				"prose as a workspace file. The kit's `pages` entries are what the site's " +
				"template pages and the studio's inline editor read, so send the whole " +
				"entry (read_site_entry first, then change the fields you were asked " +
				"about) — dropping a section silently removes it from the page. Prefer this over hand-editing content " +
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
		{
			name: "list_site_forms",
			description:
				"List the site's named lead forms — each one carries its own slug, " +
				"fields, webhook node, credential and destination. The slug is what " +
				'a page renders it under (<LeadForm form="slug" />), so this is ' +
				"how an agent knows a form exists before putting one on a page: a " +
				"slug that is not here has nothing behind it. The site's 'main' " +
				"form is the primary one the legacy /leads routes serve, and every " +
				"site has at least one. Read it before writing a page with a form " +
				"and before create_site_form, which refuses a slug already taken. " +
				"Needs the caller to hold sites:read; a project whose sites " +
				"module is switched off answers 403 SITE_MODULE_DISABLED (only a " +
				"super admin turns it on).",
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
			name: "create_site_form",
			description:
				"Add a named lead form to the site. Give it a slug: lowercase " +
				"letters, digits and single dashes, at most 40 characters, unique " +
				"on the site, and it NEVER changes afterwards — pages and " +
				"forms.json refer to it. A form collects the fields it declares " +
				"(at most 12; 'text', 'email', 'tel', 'textarea', 'select' with " +
				"options, 'checkbox'), an optional submit button label and " +
				"success message. The write also rewrites src/paca-kit/forms.json " +
				'and commits it, so <LeadForm form="slug" /> finds the form on ' +
				"the site's next build. A site carries at most 10 forms. The new " +
				"form has no intake yet: call set_site_form_destination next, or " +
				"submissions have nowhere to go.",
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
					slug: {
						type: "string",
						description:
							"The form's name on the page: lowercase letters, digits and " +
							"single dashes between them, 1-40 characters, unique on the site " +
							"(e.g. 'demo-request'). Immutable once created.",
					},
					name: {
						type: "string",
						description: "The form's display name, at most 100 characters.",
					},
					fields: {
						type: "array",
						items: { type: "object" },
						description:
							"The inputs the form collects, at most 12. Each one: key " +
							"(a bare lowercase identifier — the payload field and the " +
							"automation's {{event.<key>}}), label, type ('text', 'email', " +
							"'tel', 'textarea', 'select', 'checkbox'), optional required, " +
							"placeholder and options (a select's choices). Omit it and the " +
							"form posts whatever the page sends.",
					},
					submitLabel: {
						type: "string",
						description:
							"Optional text on the submit button, at most 60 characters.",
					},
					successText: {
						type: "string",
						description:
							"Optional message shown after a submission, at most 200 characters.",
					},
				},
				required: ["projectId", "siteId", "slug", "name"],
			},
		},
		{
			name: "update_site_form",
			description:
				"Change a form's name, fields, submit label or success text. The " +
				"slug is required and must be the one the form already has — it " +
				"is immutable, and a different one is refused rather than ignored " +
				"because a page already renders the old slug. 'fields' REPLACES " +
				"the whole field list, so read the form with list_site_forms and " +
				"send every field you want to keep. The destination, the webhook " +
				"node and the credential are untouched, and forms.json is rewritten " +
				"and committed with the change.",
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
					formId: {
						type: "string",
						description:
							"The technical UUID of the form, from list_site_forms.",
					},
					slug: {
						type: "string",
						description:
							"The form's existing slug, unchanged. A different value is refused.",
					},
					name: {
						type: "string",
						description: "The form's display name, at most 100 characters.",
					},
					fields: {
						type: "array",
						items: { type: "object" },
						description:
							"The complete field list to keep (at most 12), same shape as " +
							"create_site_form. Omitted fields are gone from the form.",
					},
					submitLabel: {
						type: "string",
						description:
							"Optional text on the submit button, at most 60 characters.",
					},
					successText: {
						type: "string",
						description:
							"Optional message shown after a submission, at most 200 characters.",
					},
				},
				required: ["projectId", "siteId", "formId", "slug", "name"],
			},
		},
		{
			name: "list_site_form_destinations",
			description:
				"List the automations a site form's submissions can feed, each with " +
				"its status and the webhook nodes it already exposes — the " +
				"candidates set_site_form_destination draws from. Read this first " +
				"when kind is 'automation': an automationId has to be one of these, " +
				"the automation has to belong to the site's own project, and a node " +
				"named here must be one of its webhook nodes. Only the automations " +
				"the project has are offered; the list is empty when it has none. " +
				"Each entry carries the automation's id, name, lifecycle status " +
				"(a draft exists but never fires until activated) and its existing " +
				"api_trigger (webhook) trigger nodes, if any — " +
				"set_site_form_destination creates a webhook node itself when the " +
				"form needs one, so a node named here is a preference, not a " +
				"prerequisite. This read never creates or changes anything. The " +
				"list covers the site's own project only: an automation in another " +
				"project cannot be a form destination — for a lead that must land " +
				"in another project use kind 'lead_task' with leadProjectId. When " +
				"the list is empty the project has no automations yet, so point " +
				"the form at kind 'lead_task' (which provisions its own intake " +
				"graph) or build an automation first. Needs the caller to hold " +
				"sites:read; a project whose sites module is switched off answers " +
				"403 SITE_MODULE_DISABLED.",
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
			name: "set_site_form_destination",
			description:
				"Point a form at where its submissions go — a form with no " +
				"destination collects nothing. kind 'lead_task' turns a submission " +
				"into a task in Interstorm PRO behind the provisioned anti-spam " +
				"graph, routed by leadProjectId (null is the site's own project), " +
				"tags, assigneeId, taskTypeId, dueDays (0 is today, up to 365 days " +
				"after arrival) and notifyEmails (explicit e-mail recipients); the " +
				"intake automation and its inbox task are " +
				"created for the form, with the type, the arrival-relative due date " +
				"and, when notifyEmails is non-empty, a mail_send node writing through " +
				"a sendable mailbox of the receiving project baked into the " +
				"provisioned graph — a receiver with no sendable mailbox refuses the " +
				"write with LEAD_NOTIFY_MAILBOX_MISSING. A type the receiver does " +
				"not own answers LEAD_TASK_TYPE_INVALID, dueDays outside 0..365 " +
				"LEAD_DUE_DAYS_INVALID, and a bad or over-10 address list " +
				"LEAD_NOTIFY_EMAILS_INVALID. A site may file leads in another project only " +
				"while that project sits on the site's cross-project allow-list, which " +
				"only a super admin edits (the project's Access settings); past it the " +
				"write answers CROSS_PROJECT_ACCESS_DENIED, and the receiver's own " +
				"membership and assignee rules answer " +
				"LEAD_ROUTING_TARGET_FORBIDDEN and LEAD_ASSIGNEE_INVALID — a grant " +
				"opens the door to write, it never lets the receiver's tasks be read. " +
				"kind 'automation' posts the submission to an " +
				"automation's webhook node: automationId has to come from " +
				"list_site_form_destinations, and nodeId null lets the service " +
				"create the node itself (omit it unless the form must join an " +
				"existing entry point). The write provisions the credential, " +
				"revokes the previous one and rewrites forms.json, which is " +
				"committed into the site's own git history. Never post to webhook_path " +
				"yourself and never echo a token: a page renders the form with " +
				'<LeadForm form="slug" />, which carries the credential at build ' +
				"time.",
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
					formId: {
						type: "string",
						description:
							"The technical UUID of the form, from list_site_forms.",
					},
					kind: {
						type: "string",
						enum: ["lead_task", "automation"],
						description:
							"'lead_task' makes the submission a routed task; 'automation' " +
							"posts it to an automation's webhook node.",
					},
					leadProjectId: {
						type: "string",
						description:
							"lead_task only: the project the task lands in, which a site " +
							"project may pick only from its cross-project allow-list. " +
							"Null (the default) is the site's own project.",
					},
					tags: {
						type: "array",
						items: { type: "string" },
						description:
							"lead_task only: extra tags added to the task, at most 20.",
					},
					assigneeId: {
						type: "string",
						description:
							"lead_task only: the member the task is assigned to by default, " +
							"taken from the receiving project's members.",
					},
					taskTypeId: {
						type: "string",
						description:
							"lead_task only: the task type in the receiving project (null is " +
							"that project's default type). A type the receiver does not own " +
							"is refused with LEAD_TASK_TYPE_INVALID.",
					},
					dueDays: {
						type: "number",
						description:
							"lead_task only: due date in whole days after the submission " +
							"arrives — 0 is today, at most 365. Null leaves the due date " +
							"unset. Out of range answers LEAD_DUE_DAYS_INVALID.",
					},
					notifyEmails: {
						type: "array",
						items: { type: "string" },
						description:
							"lead_task only: e-mail addresses notified on every submission, " +
							"at most 10 valid addresses. A non-empty list adds a mail_send " +
							"node to the provisioned graph, writing through a sendable " +
							"mailbox of the receiving project. A bad address answers " +
							"LEAD_NOTIFY_EMAILS_INVALID; a receiver without a sendable " +
							"mailbox answers LEAD_NOTIFY_MAILBOX_MISSING — connect one in " +
							"that project's Mail settings or drop the list.",
					},
					automationId: {
						type: "string",
						description:
							"automation only: the automation to feed, from " +
							"list_site_form_destinations. Required with kind 'automation'.",
					},
					nodeId: {
						type: "string",
						description:
							"automation only: one of that automation's webhook nodes. Null lets " +
							"the service create one.",
					},
				},
				required: ["projectId", "siteId", "formId", "kind"],
			},
		},
		{
			name: "list_site_pages",
			description:
				"Inventory the site's routes, split by what they are made of. A " +
				"'template' page is a JSON entry of the kit's `pages` collection " +
				"(src/content/pages/<route>.json, 'home' answering the site root) that " +
				"SitePage renders — the answer names its entry, and its words and " +
				"pictures are fields the owner edits inline in the studio, so change " +
				"them with write_site_entry rather than by writing a file. A 'custom' " +
				"page is an .astro file under src/pages the kit does not own: it answers " +
				"its route, wins over the generated catch-all, and its text lives in " +
				"code, so it is editable only through the workspace. Each line carries " +
				"the route, the title and description read from the file itself and " +
				"whether the site's menu already links there. The dump is live, so pages added " +
				"by hand or in an earlier run show up too. Read this BEFORE adding " +
				"a page or linking to one: internal links should only point at " +
				"routes listed here, and create_site_page refuses a route the " +
				"workspace already answers.",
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
			name: "create_site_page",
			description:
				"Add one page to the site as data, not markup: a JSON entry of the kit's " +
				"`pages` collection (src/content/pages/<route>.json), rendered by the " +
				"kit's SitePage through its generated catch-all route, so every headline, " +
				"paragraph and picture on it stays clickable for the owner in the studio. " +
				"The route is lowercase latin segments (" +
				"'about', 'blog/post') and an existing one is refused — re-read " +
				"list_site_pages instead of overwriting; a route an owner's own .astro " +
				"file already answers is refused too, since the entry would be invisible. " +
				"Three templates: 'page' " +
				"is a hero plus one text block, 'landing' adds a call-to-action button (it " +
				"opens the site's 'main' form when one exists, links home " +
				"otherwise) and three feature cards, 'contacts' carries the site's main form " +
				"inline. add_to_menu appends the page to the site " +
				"collection's menu — leave it off when the page should not be in " +
				"the chrome. The write is committed into the site's own git " +
				"history, which schedules a republish; a page needing markup the " +
				"section blocks cannot express is written as src/pages/<route>.astro " +
				"in the workspace instead, and the studio then lists it as custom.",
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
					route: {
						type: "string",
						description:
							"The page's path without the leading slash: 'about', " +
							"'blog/post'. Lowercase latin letters, digits and dashes per " +
							"segment, at most 120 characters, not already in the inventory.",
					},
					title: {
						type: "string",
						description:
							"The page's <h1> and title tag, at most 100 characters.",
					},
					description: {
						type: "string",
						description: "Optional meta description, at most 200 characters.",
					},
					template: {
						type: "string",
						enum: ["page", "landing", "contacts"],
						description:
							"What the page starts from: 'page' (the default, a plain " +
							"body), 'landing' (a hero with a call-to-action button), " +
							"'contacts' (the body plus the site's main form inline).",
					},
					addToMenu: {
						type: "boolean",
						description:
							"When true, append the page to the site collection's menu " +
							"(the chrome both the UI and the agent manage). Default false.",
					},
				},
				required: ["projectId", "siteId", "route", "title"],
			},
		},
	];
}

/**
 * Turns the kit apply's answer into what an agent acts on: whether the chrome
 * reached the workspace, whether it was already there, and what the site looks
 * like now. applied false is never an error — reason says which posture the
 * site is in ('not-ready' while it provisions, 'no-workspace' when this
 * deployment wired no environment access, 'workspace-failed' with detail).
 * @param result - The kit apply answer
 * @returns One report text
 */
function formatSiteKitResult(result: SiteKitResult): string {
	const line = result.applied
		? `Site kit ${result.installed ? "already in the tree and verified" : "written into src/paca-kit"}: ${result.files} file(s) changed by this pass, ${result.forms} lead form(s).`
		: `Site kit not applied (${result.reason || "unknown reason"})${result.detail ? `: ${result.detail}` : ""}.`;
	const wiring =
		result.site_collection === "wired"
			? "The 'site' collection (name, menu, call to action, contacts, legal line) is now wired into the site's content config."
			: result.site_collection === "already"
				? "The 'site' collection was already wired into the site's content config."
				: `The 'site' collection was left as it was (${result.site_collection}).`;
	return `${line}\n${wiring}\n\n${formatSite(result.site)}\n\n${provisioningNote(result.site)}`;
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
			// The form slugs are what a page needs to render one, so the
			// one-stop site read carries them too — briefly, not the full
			// definition. A not-ready site has no intake to read yet, and that
			// is the site's normal state early on, so the read degrades rather
			// than failing the whole summary.
			let formsNote = "";
			try {
				const forms = await client.listSiteForms(projectId, siteId);
				formsNote = forms.length
					? `\n\nForms on this site: ${forms
							.map((form) => form.slug)
							.join(
								", ",
							)} — render one with <LeadForm form="slug" /> (list_site_forms for the fields).`
					: "";
			} catch {
				// No workspace yet: the forms will be listed once the site is
				// ready, and the page reports provisioning anyway.
			}
			return {
				content: [
					{
						type: "text",
						text: `${formatSite(site)}\n\n${provisioningNote(site)}${formsNote}`,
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
			if (!result.committed) {
				return {
					content: [
						{
							type: "text",
							text: "Nothing to commit: the site workspace already matches its last commit, so no new version was recorded.",
						},
					],
				};
			}
			const mirror = result.pushed
				? "It was also pushed to the linked repository as a mirror."
				: "The site has no linked repository, so the version lives in the workspace git only — that is the normal setup.";
			return {
				content: [
					{
						type: "text",
						text: `Site workspace committed as ${result.sha}. ${mirror} On a platform-hosted site with auto-publish on, this commit schedules the rebuild on its own.`,
					},
				],
			};
		}

		case "apply_site_kit": {
			const { projectId, siteId } = SiteRefSchema.parse(args);
			const result = await client.applySiteKit(projectId, siteId);
			return {
				content: [
					{
						type: "text",
						text: formatSiteKitResult(result),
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

		case "list_site_forms": {
			const { projectId, siteId } = ListSiteCollectionsSchema.parse(args);
			const forms = await client.listSiteForms(projectId, siteId);
			if (forms.length === 0) {
				return {
					content: [
						{
							type: "text",
							text: "This site has no forms yet. A site's first form is created when its intake is first read, so call list_site_forms again once the site is ready, or add one with create_site_form.",
						},
					],
				};
			}
			return {
				content: [
					{
						type: "text",
						text: `Site forms (${forms.length}):\n\n${formatSiteFormList(forms)}\n\nPass a formId to update_site_form or set_site_form_destination. A page renders one with <LeadForm form="slug" />.`,
					},
				],
			};
		}

		case "create_site_form": {
			const parsed = CreateSiteFormSchema.parse(args);
			const { projectId, siteId, ...input } = parsed;
			const form = await client.createSiteForm(
				projectId,
				siteId,
				siteFormInput(input),
			);
			return {
				content: [
					{
						type: "text",
						text: `Form created:\n\n${formatSiteForm(form)}\n\nsrc/paca-kit/forms.json now lists it and the write is committed, so <LeadForm form="${form.slug}" /> renders it once the site rebuilds. It has no intake yet: call set_site_form_destination to say where submissions go.`,
					},
				],
			};
		}

		case "update_site_form": {
			const parsed = UpdateSiteFormSchema.parse(args);
			const { projectId, siteId, formId, ...input } = parsed;
			const form = await client.updateSiteForm(
				projectId,
				siteId,
				formId,
				siteFormInput(input),
			);
			return {
				content: [
					{
						type: "text",
						text: `Form updated:\n\n${formatSiteForm(form)}\n\nThe field list is whatever was just sent — fields left out are gone from the form. forms.json was rewritten and committed with it.`,
					},
				],
			};
		}

		case "list_site_form_destinations": {
			const { projectId, siteId } = ListSiteCollectionsSchema.parse(args);
			const options = await client.listSiteFormDestinations(projectId, siteId);
			if (options.length === 0) {
				return {
					content: [
						{
							type: "text",
							text: "The project has no automations to feed. Point the form at kind 'lead_task' instead — that route creates its own intake — or ask for an automation to be built first.",
						},
					],
				};
			}
			return {
				content: [
					{
						type: "text",
						text: `Automations a form can feed:\n\n${formatSiteFormDestinations(options)}\n\nPass one of these ids as automationId to set_site_form_destination with kind 'automation'; a node is created when the form needs one it does not have yet.`,
					},
				],
			};
		}

		case "set_site_form_destination": {
			const parsed = SetSiteFormDestinationSchema.parse(args);
			const { projectId, siteId, formId, ...input } = parsed;
			const form = await client.setSiteFormDestination(
				projectId,
				siteId,
				formId,
				siteFormDestinationInput(input),
			);
			return {
				content: [
					{
						type: "text",
						text: `Destination set:\n\n${formatSiteForm(form)}\n\nThe form's intake is provisioned and forms.json was rewritten and committed. Submissions are live now; the previous credential was revoked.`,
					},
				],
			};
		}

		case "list_site_pages": {
			const { projectId, siteId } = ListSitePagesSchema.parse(args);
			const pages = await client.listSitePages(projectId, siteId);
			if (pages.length === 0) {
				return {
					content: [
						{
							type: "text",
							text: "This site has no pages yet. Add the first one with create_site_page — it writes a 'pages' collection entry the kit renders, so the owner can edit every word of it in the studio afterwards; the site's root route is the entry 'home'.",
						},
					],
				};
			}
			return {
				content: [
					{
						type: "text",
						text: `Site pages (${pages.length}):\n\n${formatSitePageList(pages)}\n\nLink to these routes only. A template page's words are a 'pages' collection entry — edit it with write_site_entry, since the studio lets the owner click the same fields; a custom page is an .astro file, editable in the workspace. The site menu lives in the 'site' collection, not in the page, and src/paca-kit/README.md states the marker contract to keep.`,
					},
				],
			};
		}

		case "create_site_page": {
			const {
				projectId,
				siteId,
				route,
				title,
				description,
				template,
				addToMenu,
			} = CreateSitePageSchema.parse(args);
			const page = await client.createSitePage(projectId, siteId, {
				route,
				title,
				description,
				template,
				addToMenu,
			});
			return {
				content: [
					{
						type: "text",
						text: `Page created:\n\n${formatSitePageList([page])}\n\n${page.file} is an entry of the kit's 'pages' collection, rendered through SitePage${addToMenu ? " and the page is now in the site's menu" : ""}. The write is committed into the site's git history, so auto-publish schedules the rebuild. Refine the words with write_site_entry — or leave them for the owner, who can click each field on the studio's preview; src/paca-kit/README.md lists the section blocks a page can carry.`,
					},
				],
			};
		}

		default:
			throw new Error(`Unknown site tool: ${toolName}`);
	}
}

/**
 * Maps the tool's destination arguments onto the API's payload, keeping the
 * two kinds apart: a lead_task carries the routing and an automation carries
 * the entry point, and sending the other kind's fields would be ignored by
 * the server rather than refused.
 * @param input - The parsed destination arguments
 * @returns The API's destination body
 */
function siteFormDestinationInput(input: {
	kind: "lead_task" | "automation";
	leadProjectId?: string | null;
	tags?: string[];
	assigneeId?: string | null;
	taskTypeId?: string | null;
	dueDays?: number | null;
	notifyEmails?: string[];
	automationId?: string | null;
	nodeId?: string | null;
}) {
	return {
		kind: input.kind,
		...(input.kind === "lead_task"
			? {
					projectId: input.leadProjectId ?? null,
					tags: input.tags ?? [],
					assigneeId: input.assigneeId ?? null,
					taskTypeId: input.taskTypeId ?? null,
					dueDays: input.dueDays ?? null,
					notifyEmails: input.notifyEmails ?? [],
				}
			: {
					automationId: input.automationId ?? null,
					nodeId: input.nodeId ?? null,
				}),
	};
}

/**
 * Builds the create/update input the client expects from the tool's arguments.
 * @param args - The parsed form arguments
 * @returns The form input
 */
function siteFormInput(args: {
	slug: string;
	name: string;
	fields?: any[];
	submitLabel?: string;
	successText?: string;
}) {
	return {
		slug: args.slug,
		name: args.name,
		fields: args.fields ?? [],
		submitLabel: args.submitLabel,
		successText: args.successText,
	};
}
