import { queryOptions } from "@tanstack/react-query";
import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";
import { addFolder, listFolders } from "./environment-api";

// Mirrors environment-api.ts's structure: types, REST functions, and
// queryOptions(...) factories — the Sites section of a project's Astro
// sites (see the Astro Sites architecture plan). Base path
// `/projects/{projectId}/sites`, under the existing `/api/v1` prefix
// api-client.ts already applies. The list is page-based (page/page_size/
// total_count), not cursor-based like environments'.

// ── Shapes ────────────────────────────────────────────────────────────────────

// Status values a Site moves through — mirrors sitedom's constants (and the
// sites.status CHECK constraint in migration 000132_sites.sql) exactly.
export type SiteStatus =
	// Written by CreateSite; kept until the provisioning worker claims it.
	| "creating"
	// The worker's lease state while the starter is scaffolded and pushed.
	| "provisioning"
	// Scaffolded and (when a repository is linked) pushed.
	| "ready"
	// Terminal until the user acts — carries error_message, retryable.
	| "error";

// The official Astro starters the provisioning worker knows how to
// scaffold (decision 9 of the architecture plan); the service defaults to
// "minimal" when the caller doesn't pick one.
export type SiteStarter = "minimal" | "blog" | "portfolio" | "marks";

export const SITE_STARTERS: readonly SiteStarter[] = [
	"minimal",
	"blog",
	"portfolio",
	"marks",
];

// Mirrors dto.SiteResponse. repository_id stays null while no Git
// repository is linked, environment_id stays null until provisioning has
// created the site's static environment, and error_message carries the
// provisioning failure when status is "error".
export interface Site {
	id: string;
	project_id: string;
	name: string;
	slug: string;
	starter: SiteStarter;
	repository_id: string | null;
	environment_id: string | null;
	status: SiteStatus;
	// Where the built site is served from (slice F): 'interstorm' — the
	// instance's own gateway, which answers on {slug}.<base domain> plus the
	// site's domain once that is connected; 'external' — a user-managed server
	// through the publish targets. domain stays null until the site is given
	// one; public_url follows the address the site actually serves.
	hosting_mode: SiteHostingMode;
	domain: string | null;
	public_url: string | null;
	// The site's language set (slice L, decision 15): empty for a
	// single-language site, otherwise the languages Astro routes ("/" for
	// default_locale, "/<tag>/" for the rest) and the CMS picker offers.
	locales: string[];
	default_locale: string;
	// The site's identity (migration 000144): the five branding colors, the
	// auto/light/dark theme switch and the favicon's preview URL — the API
	// route serving the stored bytes, null until one is set (the storage key
	// itself never travels).
	branding: SiteBranding;
	themes_enabled: boolean;
	favicon_url: string | null;
	// Rebuild and ship on every push to the site's Git repository once the
	// first manual deploy succeeded (growth-plan slice G); toggled through
	// updateSite.
	auto_deploy: boolean;
	// Names the automation webhook trigger node that receives this site's
	// form submissions (leads); null until the leads slice wires it.
	ingest_node_id: string | null;
	error_message: string | null;
	created_by: string | null;
	created_at: string;
	updated_at: string;
}

// The two hosting variants (decision 1 of the growth plan): 'interstorm' hosts
// the built site on this instance; 'external' serves it from the user's own
// server through the publish targets.
export type SiteHostingMode = "interstorm" | "external";

export const SITE_HOSTING_MODES: readonly SiteHostingMode[] = [
	"interstorm",
	"external",
];

/** One page of a project's sites — the handler's list envelope. */
export interface SiteListPage {
	items: Site[];
	page_size: number;
	page: number;
	total_count: number;
}

export const SITES_PAGE_SIZE = 30;

export interface SiteListOptions {
	/** Words that must all appear in the name or slug. */
	search?: string;
	/** Only sites in these statuses. */
	statuses?: SiteStatus[];
	/** 1-indexed page (default 1). */
	page?: number;
	pageSize?: number;
}

function listParams(opts: SiteListOptions): Record<string, string | number> {
	const params: Record<string, string | number> = {
		page_size: opts.pageSize ?? SITES_PAGE_SIZE,
		page: opts.page ?? 1,
	};
	if (opts.search?.trim()) params.search = opts.search.trim();
	if (opts.statuses?.length) params.statuses = opts.statuses.join(",");
	return params;
}

// ── Sites ─────────────────────────────────────────────────────────────────────

/** One page of a project's sites, newest first. */
export async function listSites(
	projectId: string,
	opts: SiteListOptions = {},
): Promise<SiteListPage> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<SiteListPage>>(
		`/projects/${projectId}/sites`,
		{ params: listParams(opts) },
	);
	return data.data;
}

export async function getSite(
	projectId: string,
	siteId: string,
): Promise<Site> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<Site>>(
		`/projects/${projectId}/sites/${siteId}`,
	);
	return data.data;
}

// createSite is the single creation entry both the UI wizard and the agent
// API / MCP tools funnel through: the row lands in "creating" and the
// provisioning worker scaffolds the starter off the request path, so the
// response is a site that is not ready yet — poll siteQueryOptions until
// status "ready"/"error".
export async function createSite(
	projectId: string,
	payload: {
		name: string;
		slug: string;
		starter?: SiteStarter;
		repository_id?: string;
		// The creation wizard's language and theme choices (block 3 of the
		// branding plan): locales land on the row and the provisioner's
		// first pass writes them like the languages panel does; themes_enabled
		// switches the auto/light/dark toggle on before the site ever served.
		locales?: string[];
		default_locale?: string;
		themes_enabled?: boolean;
	},
): Promise<Site> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<Site>>(
		`/projects/${projectId}/sites`,
		payload,
	);
	return data.data;
}

// duplicateSite is the UI half of the shared duplication entry (the MCP
// duplicate_site tool posts the same route — growth-plan slice L, decision
// 12). Only a "ready" site can be copied (SITE_NOT_READY otherwise); the
// reply is a fresh row in "creating" whose provisioning transfers the
// source's workspace files into its own new environment, falling back to a
// shallow clone of the source's repository when the workspace is gone. The
// copy carries the starter and the files and nothing else: hosting mode
// 'interstorm' with no domain, no public URL, no auto-deploy and a lead intake
// that is provisioned fresh on first read. repository_id, when given, must
// be a repository the user created first — Interstorm cannot mint one.
export async function duplicateSite(
	projectId: string,
	siteId: string,
	payload: { name: string; slug: string; repository_id?: string },
): Promise<Site> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<Site>>(
		`/projects/${projectId}/sites/${siteId}/duplicate`,
		payload,
	);
	return data.data;
}

// updateSite patches the name, the Git repository link and the auto-deploy
// switch. repository_id keeps three distinct shapes: omitted (unchanged),
// null (unlink) and a uuid (link) — the same double-pointer contract
// UpdateSiteRequest has on the Go side; auto_deploy is a plain bool flag
// (growth-plan slice G).
export async function updateSite(
	projectId: string,
	siteId: string,
	payload: {
		name?: string;
		repository_id?: string | null;
		auto_deploy?: boolean;
	},
): Promise<Site> {
	const { data } = await apiClient.instance.patch<SuccessEnvelope<Site>>(
		`/projects/${projectId}/sites/${siteId}`,
		payload,
	);
	return data.data;
}

// deleteSite is a soft delete of the row only — the environment and the
// Git repository are deliberately not touched.
export async function deleteSite(
	projectId: string,
	siteId: string,
): Promise<void> {
	await apiClient.instance.delete(`/projects/${projectId}/sites/${siteId}`);
}

// retrySite moves an errored site back to "creating" so the provisioning
// worker picks it up again — only status "error" sites are retryable (the
// service rejects the rest with SITE_NOT_RETRYABLE).
export async function retrySite(
	projectId: string,
	siteId: string,
): Promise<Site> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<Site>>(
		`/projects/${projectId}/sites/${siteId}/retry`,
	);
	return data.data;
}

// Where a site's Astro project lives inside its environment — mirrors the
// service's siteProjectDirRoot (one directory per site, named by its slug).
// The "edit with AI" entry quotes it so the agent works on the real project
// instead of the environment's default folder.
export const SITE_WORKSPACE_DIR = "/home/interstorm/workspaces";

// The site's own project directory inside its environment — one per site,
// named by its slug (the provisioner's `siteProjectDirRoot + "/" + slug`).
export function siteWorkspaceDir(site: Pick<Site, "slug">): string {
	return `${SITE_WORKSPACE_DIR}/${site.slug}`;
}

// ensureSiteWorkspaceFolder returns the id of the environment folder row that
// points at the site's project, creating it when it is missing.
//
// A chat session on a static environment needs exactly one folder: the API
// auto-selects the environment's sole folder and otherwise fails with
// ErrFolderNotFound ("environment folder not found") — for a site provisioned
// before the workspace registration existed (no folder row at all) and for an
// environment whose user added a second folder (ambiguous). Passing the site's
// folder explicitly answers both, and creating the row repairs old sites the
// first time anybody hands one to an agent.
//
// Throws with the API's own error when the folder can be neither read nor
// created — the caller decides whether to start the session without it.
export async function ensureSiteWorkspaceFolder(
	projectId: string,
	site: Site,
): Promise<string | null> {
	if (!site.environment_id) return null;
	const dir = siteWorkspaceDir(site);
	let cursor: string | undefined;
	// Folders page by cursor; the bound only stops a malformed next_cursor
	// from spinning, since no real environment carries this many folders.
	for (let page = 0; page < 5; page += 1) {
		const list = await listFolders(projectId, site.environment_id, {
			pageSize: 100,
			...(cursor ? { cursor } : {}),
		});
		const existing = list.items.find((folder) => folder.path === dir);
		if (existing) return existing.id;
		if (!list.next_cursor) break;
		cursor = list.next_cursor;
	}
	const created = await addFolder(projectId, site.environment_id, {
		path: dir,
	});
	return created.id;
}

// ── Content (the CMS editor over the site's Astro content collections) ────────

// Mirrors dto.ContentCollectionResponse: the collection's Zod schema dumped
// into JSON-Schema form (the editor renders its forms from it) plus the
// entry file list — paths relative to the project root, sorted.
export interface ContentCollection {
	name: string;
	// JSON-Schema form of the collection's Zod schema — see the dump
	// script's inspect() on the Go side for the exact shape.
	schema: ContentSchemaNode;
	entry_paths: string[];
}

/** A node of the dumped schema — the subset the form renderer understands. */
export interface ContentSchemaNode {
	type?: "string" | "number" | "integer" | "boolean" | "object" | "array";
	format?: string;
	description?: string;
	enum?: string[];
	const?: unknown;
	properties?: Record<string, ContentSchemaNode>;
	required?: string[];
	items?: ContentSchemaNode;
	additionalProperties?: ContentSchemaNode;
	anyOf?: ContentSchemaNode[];
}

/** One content entry read live from the environment (mirrors the handler). */
export interface ContentEntry {
	collection: string;
	path: string;
	data: Record<string, unknown>;
}

export interface ContentCollectionsPage {
	collections: ContentCollection[];
	dumped_at?: string;
}

/** The site's content collections — dumped once on the first call. */
export async function listContentCollections(
	projectId: string,
	siteId: string,
): Promise<ContentCollection[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<ContentCollectionsPage>
	>(`/projects/${projectId}/sites/${siteId}/content/collections`);
	return data.data.collections;
}

/** Re-runs the schema dump inside the site's environment and caches it. */
export async function refreshContentSchemas(
	projectId: string,
	siteId: string,
): Promise<ContentCollection[]> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<ContentCollectionsPage>
	>(`/projects/${projectId}/sites/${siteId}/content/refresh`);
	return data.data.collections;
}

/** Reads one content entry — markdown returns its frontmatter as data. */
export async function getContentEntry(
	projectId: string,
	siteId: string,
	collection: string,
	path: string,
): Promise<ContentEntry> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<ContentEntry>>(
		`/projects/${projectId}/sites/${siteId}/content/${encodeURIComponent(collection)}/entry`,
		{ params: { path } },
	);
	return data.data;
}

// saveContentEntry validates the payload against the collection's real Zod
// schema inside the environment before writing, then auto-commits/pushes
// when the site has a Git repository linked. A schema refusal comes back
// as CONTENT_ENTRY_INVALID (422) carrying the zod error.
export async function saveContentEntry(
	projectId: string,
	siteId: string,
	collection: string,
	path: string,
	payload: Record<string, unknown>,
): Promise<ContentEntry> {
	const { data } = await apiClient.instance.put<SuccessEnvelope<ContentEntry>>(
		`/projects/${projectId}/sites/${siteId}/content/${encodeURIComponent(collection)}/entry`,
		{ path, data: payload },
		{ params: { path } },
	);
	return data.data;
}

// The collection list is the CMS's first paint: the server answers it from its own
// cache of the workspace schema dump (see content_service.go), and the panel that
// needs it is opened, closed and opened again many times a session. staleTime keeps
// a read that is still young from going back to the network at all, and
// placeholderData keeps the previous list on screen across the refetch that happens
// once it is old — a sidebar that blanks to a spinner for a second is what reads as
// "the site is lagging" even when the request is fast.
export const contentCollectionsQueryOptions = (
	projectId: string,
	siteId: string,
) =>
	queryOptions({
		queryKey: [
			...sitesKey(projectId),
			siteId,
			"content",
			"collections",
		] as const,
		queryFn: () => listContentCollections(projectId, siteId),
		staleTime: 30_000,
		placeholderData: (previous) => previous,
	});

// An entry's body is what a person edits, so it is cached far more briefly than the
// list that links to it: 5s only absorbs the remounts of one panel (opening the
// editor, switching tabs), never a second visit minutes later.
export const contentEntryQueryOptions = (
	projectId: string,
	siteId: string,
	collection: string,
	path: string,
) =>
	queryOptions({
		queryKey: [
			...sitesKey(projectId),
			siteId,
			"content",
			"entry",
			collection,
			path,
		] as const,
		queryFn: () => getContentEntry(projectId, siteId, collection, path),
		staleTime: 5_000,
		enabled: path.length > 0,
	});

// ── Preview (the CMS preview — growth-plan slice J) ───────────────────────────

// ensureSitePreview brings the whole preview up on the server: the port forward
// (created and, when needed, applied by restarting the environment), the
// dev-server script and the address the browser is allowed to embed. The panel
// therefore only reads `preview_url` — it no longer assembles host:port itself.
// A server that never comes up surfaces as PREVIEW_FAILED (502).
//
// `installing` is not a failure: the workspace had no dependencies, the call
// started installing them and the dev server can only come up on the next one.
// `pending_restart` is not one either: the port is assigned but the environment
// has to be recreated before it answers, which is what the retry banner is for.
// `preview_url` is absent when there is no embeddable address — an HTTPS install
// whose preview cannot be proxied would only produce mixed content.
export async function ensureSitePreview(
	projectId: string,
	siteId: string,
): Promise<{
	ready: boolean;
	port: number;
	installing?: boolean;
	pending_restart?: boolean;
	preview_url?: string;
}> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<{
			ready: boolean;
			port: number;
			installing?: boolean;
			pending_restart?: boolean;
			preview_url?: string;
		}>
	>(`/projects/${projectId}/sites/${siteId}/preview`);
	return data.data;
}

// ── Image library (growth-plan slice J) ───────────────────────────────────────

// Mirrors sitedom.SiteImage: one library file with the details stored in its
// folder's .metadata.json (alt text, focal point and crop as percentages —
// each absent when the image carries none). `page` is the folder the picture
// belongs to: absent for public/images itself, a route slug for
// public/images/pages/<page>/.
export type SiteImageFocalPoint = { x: number; y: number };
export type SiteImageCrop = {
	x: number;
	y: number;
	width: number;
	height: number;
};
export type SiteImage = {
	name: string;
	page?: string;
	url: string;
	size: number;
	alt?: string;
	focalPoint?: SiteImageFocalPoint;
	crop?: SiteImageCrop;
};

// siteImagePageFromRoute maps a page's route onto the folder its pictures
// live in: '/' (and an empty route) is the home folder, every other route
// lowercases and turns its slashes into dashes. An empty route is what the
// library panel passes for "the whole site", where a write goes to the root.
export function siteImagePageFromRoute(route: string): string {
	const trimmed = (route ?? "").trim().replace(/^\/+|\/+$/g, "");
	if (trimmed === "") return "home";
	return trimmed
		.toLowerCase()
		.replace(/[^a-z0-9]+/g, "-")
		.replace(/^-+|-+$/g, "")
		.slice(0, 80);
}

// filterSiteImagesByPage narrows a whole-library listing to one folder. The
// server caches the whole walk, so switching pages is a client-side filter
// rather than a second fetch.
export function filterSiteImagesByPage(
	images: SiteImage[],
	page: string,
): SiteImage[] {
	if (page === "") return images;
	return images.filter((image) => (image.page ?? "") === page);
}

// listSiteImages reports the site's image library — the public/images files
// and every page folder under public/images/pages, each with its size and
// stored details. A page narrows the answer to that folder; an empty page
// reports the whole library.
export async function listSiteImages(
	projectId: string,
	siteId: string,
	page = "",
): Promise<SiteImage[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ images: SiteImage[] }>
	>(`/projects/${projectId}/sites/${siteId}/images`, {
		params: page ? { page } : undefined,
	});
	return data.data.images ?? [];
}

// uploadSiteImage lands one file into the library — in the page's folder when
// one is named, in public/images itself otherwise. The content travels
// base64-encoded (the service chunks it into the site's environment) and
// the upload auto-commits when the site has a Git repository linked. A
// refused name, a refused page or an oversized file surfaces as
// SITE_IMAGE_INVALID / SITE_IMAGE_TOO_LARGE.
export async function uploadSiteImage(
	projectId: string,
	siteId: string,
	name: string,
	contentBase64: string,
	page = "",
): Promise<SiteImage> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<SiteImage>>(
		`/projects/${projectId}/sites/${siteId}/images`,
		{
			name,
			content_base64: contentBase64,
			...(page ? { page } : {}),
		},
	);
	return data.data;
}

// updateSiteImageMetadata writes one image's details into its folder's
// .metadata.json. Only the keys the payload carries change; a null value
// clears one (the patch keys mirror the API's raw-value contract).
export async function updateSiteImageMetadata(
	projectId: string,
	siteId: string,
	name: string,
	patch: {
		alt?: string | null;
		focalPoint?: SiteImageFocalPoint | null;
		crop?: SiteImageCrop | null;
	},
	page = "",
): Promise<SiteImage> {
	const { data } = await apiClient.instance.put<SuccessEnvelope<SiteImage>>(
		`/projects/${projectId}/sites/${siteId}/images/${encodeURIComponent(name)}/metadata`,
		patch,
		{ params: page ? { page } : undefined },
	);
	return data.data;
}

// deleteSiteImage removes one image and its metadata entry from its folder.
export async function deleteSiteImage(
	projectId: string,
	siteId: string,
	name: string,
	page = "",
): Promise<void> {
	await apiClient.instance.delete<SuccessEnvelope<{ deleted: boolean }>>(
		`/projects/${projectId}/sites/${siteId}/images/${encodeURIComponent(name)}`,
		{ params: page ? { page } : undefined },
	);
}

// getSiteImageContent fetches one library image's raw bytes (base64) —
// the browser has no route to the environment's filesystem, so the
// panel's thumbnails ride this endpoint. The page names the folder the
// picture's name is read from.
export async function getSiteImageContent(
	projectId: string,
	siteId: string,
	name: string,
	page = "",
): Promise<string> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ content_base64: string }>
	>(
		`/projects/${projectId}/sites/${siteId}/images/${encodeURIComponent(name)}/content`,
		{ params: page ? { page } : undefined },
	);
	return data.data.content_base64;
}

// The image library lists the site's public/images directory and its page
// folders, which the server walks inside the site's environment — the slowest
// read in the sites UI, and the one the library panel fires every time it is
// opened. One query holds the whole library, so the panel's page selector
// filters client-side (filterSiteImagesByPage) instead of refetching.
// staleTime is the whole fix for remounts; placeholderData keeps the grid on
// screen while an older listing is being replaced. A fresh upload still shows
// up immediately, because the panels that change the library invalidate this
// key (site-images-panel.tsx,
// site-image-generate-dialog.tsx) and an invalidation refetches however young
// the data is.
export const siteImagesQueryOptions = (projectId: string, siteId: string) =>
	queryOptions({
		queryKey: [...sitesKey(projectId), siteId, "images"] as const,
		queryFn: () => listSiteImages(projectId, siteId),
		staleTime: 30_000,
		placeholderData: (previous) => previous,
	});

// generateSiteImage draws a picture with the instance's image provider
// (growth-plan slice K) and writes it into the library through the same
// staging path an upload uses, so the result is a normal library image the
// content can reference by its url — inside a page's folder when the call
// names one. An instance without a configured provider answers
// IMAGE_PROVIDER_NOT_CONFIGURED (503), a provider failure
// IMAGE_GENERATION_FAILED (502).
export async function generateSiteImage(
	projectId: string,
	siteId: string,
	body: { prompt: string; name?: string; size?: string; page?: string },
): Promise<SiteImage> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<SiteImage>>(
		`/projects/${projectId}/sites/${siteId}/images/generate`,
		body,
	);
	return data.data;
}

// commitSiteWorkspace commits the site's environment workspace and pushes it
// to the linked repository — the landing step of an "edit with AI" turn,
// which auto-deploy then rebuilds from. committed is false when the tree was
// already clean; a site with no repository answers SITE_NO_REPOSITORY.
export async function commitSiteWorkspace(
	projectId: string,
	siteId: string,
	message: string,
): Promise<{ committed: boolean }> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<{ committed: boolean }>
	>(`/projects/${projectId}/sites/${siteId}/commit`, { message });
	return data.data;
}

// ── Import by URL (growth-plan slice L, decision 13) ─────────────────────────

// Mirrors sitedom's ImportStatus* constants and the site_imports status CHECK
// (migration 000139). "pending" and "running" are the in-flight pair the wizard
// polls, and a site has at most one of them at a time — a second request is
// refused with SITE_IMPORT_IN_PROGRESS.
export type SiteImportStatus = "pending" | "running" | "success" | "failed";

// "catalog" is a path other discovered pages live under, so the tree renders it
// as a branch; "page" is a leaf. Catalogs are offered because a blog index is a
// page too — the plan's "include catalog links, not the whole catalog".
export type SiteImportPageKind = "page" | "catalog";

// One node of the discovered tree (dto.DiscoverImportResponse.pages): path
// identifies the node inside the source site, parent is the path of the branch
// it hangs from, and depth is what the tree indents by.
export interface SiteImportPage {
	url: string;
	path: string;
	title: string;
	depth: number;
	parent: string;
	kind: SiteImportPageKind;
}

// One page's line in the ledger's report: entry_path is the content file the
// pass wrote, blocks/images say what came through, and error marks a page the
// rest of the import survived. html_path/assets/rendered belong to the html
// mode (migration 000145): the workspace file the page landed at, the
// same-origin resources localized into public/paca-imported, and whether a
// headless Chromium render produced the page's HTML.
export interface SiteImportPageResult {
	source_url: string;
	/** The site route the page answers; set by the kit's pages import, where
	 *  the entry is addressed by route rather than by a collection file. */
	route?: string;
	entry_path?: string;
	title?: string;
	blocks?: number;
	images?: number;
	html_path?: string;
	assets?: number;
	rendered?: boolean;
	warning?: string;
	error?: string;
	/** The render diagnosis of the page (slice D): what the browser found, kept
	 *  as structured text in the ledger's JSONB — no screenshot, by design. */
	report?: SiteImportPageReport;
}

// One script the page ran: where it came from, whether it lives on the source
// origin, and whether only its JavaScript knows about it (a dynamic chunk the
// served markup never mentions — the file the mirror has to carry anyway).
export interface SiteImportScriptRef {
	url: string;
	external?: boolean;
	status?: number;
	dynamic?: boolean;
}

// One complaint the page made about itself: a console error or warning, an
// uncaught exception or a request that never answered.
export interface SiteImportErrorRef {
	type: string;
	text: string;
}

// The page's visual vocabulary — the palette its styles ended up with, the
// families it renders text in, the custom properties it declares on :root and
// the shape of its layout.
export interface SiteImportVisualTokens {
	colors?: Record<string, string>;
	palette?: string[];
	fonts?: string[];
	css_vars?: Record<string, string>;
	layout?: Record<string, number>;
}

// SiteImportPageReport mirrors sitedom.SiteImportPageReport. mode is the page's
// own verdict — "server" when the source answered the markup, "client" when only
// the rendered DOM carried it, which is also the branch the html mirror chose.
export interface SiteImportPageReport {
	mode: "server" | "client";
	rendered: boolean;
	render_failed?: boolean;
	render_error?: string;
	scripts?: SiteImportScriptRef[];
	external_origins?: string[];
	api_origins?: string[];
	errors?: SiteImportErrorRef[];
	tokens?: SiteImportVisualTokens;
	warning?: string;
}

// The import kind (migration 000145): "content" writes collection entries
// under the starter's design, "html" mirrors raw pages with their scripts on
// the same routes.
export type SiteImportMode = "content" | "html";

// Mirrors dto.SiteImportResponse — one row of the site's import history.
// collection is the one the pass resolved (an empty request means "the site's
// first collection"), so it is what the content editor will show.
export interface SiteImport {
	id: string;
	site_id: string;
	source_url: string;
	collection: string;
	mode: SiteImportMode;
	status: SiteImportStatus;
	total_count: number;
	imported_count: number;
	pages: SiteImportPageResult[];
	error_message: string | null;
	created_by: string | null;
	created_at: string;
	updated_at: string;
}

// The per-pass page cap the service enforces (maxImportPages) — the wizard stops
// the user at 40 checked pages rather than letting the request fail.
export const SITE_IMPORT_MAX_PAGES = 40;

// discoverSiteImport reads the source's robots.txt and the sitemaps it declares
// and answers with the page tree, shallow-first. It fetches no page bodies, so
// re-running it on every click is cheap. Four refusals belong to the source:
// SITE_IMPORT_URL_INVALID (not a public http(s) address),
// SITE_IMPORT_UNREACHABLE (refused, timed out, non-2xx),
// SITE_IMPORT_NOTHING_DISCOVERED (no sitemap, no importable page — the wizard's
// manual page-list fallback) and SITE_IMPORT_ROBOTS_BLOCKED (disallowed).
export async function discoverSiteImport(
	projectId: string,
	siteId: string,
	sourceUrl: string,
): Promise<SiteImportPage[]> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<{ source_url: string; pages: SiteImportPage[] }>
	>(`/projects/${projectId}/sites/${siteId}/imports/discover`, {
		source_url: sourceUrl,
	});
	return data.data.pages ?? [];
}

// startSiteImport writes the ledger row and answers it straight away (201,
// status pending): the crawl-plus-write pass runs off the request path because
// the API server's write timeout is far shorter than a crawl. The row is polled
// like a deploy. pages are the absolute URLs or site paths the user checked, in
// the order they should be written. mode picks the import kind (omitted — the
// content default); an unknown one is refused with SITE_IMPORT_MODE_INVALID.
export async function startSiteImport(
	projectId: string,
	siteId: string,
	body: {
		source_url: string;
		pages: string[];
		collection?: string;
		mode?: SiteImportMode;
	},
): Promise<SiteImport> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<SiteImport>>(
		`/projects/${projectId}/sites/${siteId}/imports`,
		body,
	);
	return data.data;
}

// listSiteImports is the site's import history, newest first.
export async function listSiteImports(
	projectId: string,
	siteId: string,
	opts: { page?: number; pageSize?: number } = {},
): Promise<SiteImport[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: SiteImport[] }>
	>(`/projects/${projectId}/sites/${siteId}/imports`, {
		params: { page: opts.page ?? 1, page_size: opts.pageSize ?? 10 },
	});
	return data.data.items ?? [];
}

// getSiteImport reads one ledger row — the wizard's polling target while a pass
// runs, since a row carries both the counters and the per-page report.
export async function getSiteImport(
	projectId: string,
	siteId: string,
	importId: string,
): Promise<SiteImport> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<SiteImport>>(
		`/projects/${projectId}/sites/${siteId}/imports/${importId}`,
	);
	return data.data;
}

export const siteImportsQueryOptions = (projectId: string, siteId: string) =>
	queryOptions({
		queryKey: [...sitesKey(projectId), siteId, "imports"] as const,
		queryFn: () => listSiteImports(projectId, siteId),
	});

// ── Publish (publish targets and the deploy ledger — slice C) ─────────────────

// Mirrors dto.PublishTargetResponse. The sealed credential never travels
// here — secret_set only says whether one is stored. config is the
// non-secret half: host/port/user/path for ssh, method/url for http.
export interface PublishTarget {
	id: string;
	project_id: string | null;
	name: string;
	kind: "ssh" | "http";
	config: Record<string, unknown>;
	secret_set: boolean;
	created_at: string;
	updated_at: string;
}

export interface PublishTargetListPage {
	items: PublishTarget[];
}

/** One page of a site's deploy ledger, newest first (mirrors the handler). */
export interface SiteDeploy {
	id: string;
	site_id: string;
	// Null once the target row was deleted — the history outlives it.
	target_id: string | null;
	commit_sha: string;
	// Set on rollback passes (growth-plan slice G): the successful deploy
	// this row rebuilds from; null for regular publishes.
	rollback_of: string | null;
	// What asked for this build (sites-studio plan, stage 2): a button press,
	// the workspace publish queue, a push to the linked repository, or a
	// rollback. Old rows default to "manual".
	trigger: "manual" | "auto" | "push" | "rollback";
	status: "pending" | "running" | "success" | "failed";
	error_message: string | null;
	created_by: string | null;
	created_at: string;
	updated_at: string;
}

export interface DeployListPage {
	items: SiteDeploy[];
	page_size: number;
	page: number;
}

export const DEPLOYS_PAGE_SIZE = 30;

/** The targets visible to the project (workspace-wide rows plus its own). */
export async function listPublishTargets(
	projectId: string,
): Promise<PublishTarget[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<PublishTargetListPage>
	>(`/projects/${projectId}/publish-targets`);
	return data.data.items;
}

export async function createPublishTarget(
	projectId: string,
	payload: {
		name: string;
		kind: "ssh" | "http";
		config: Record<string, unknown>;
		secret?: string;
	},
): Promise<PublishTarget> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<PublishTarget>
	>(`/projects/${projectId}/publish-targets`, payload);
	return data.data;
}

export async function updatePublishTarget(
	projectId: string,
	targetId: string,
	payload: {
		name?: string;
		config?: Record<string, unknown>;
		secret?: string;
	},
): Promise<PublishTarget> {
	const { data } = await apiClient.instance.patch<
		SuccessEnvelope<PublishTarget>
	>(`/projects/${projectId}/publish-targets/${targetId}`, payload);
	return data.data;
}

export async function deletePublishTarget(
	projectId: string,
	targetId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`/projects/${projectId}/publish-targets/${targetId}`,
	);
}

// publishSite creates the pending ledger row and starts the build+ship pass
// off the request path — poll deploysQueryOptions for the terminal status.
// Built-in hosting publishes without a target: omit targetId and the body
// carries none (the handler accepts an empty body for that mode).
export async function publishSite(
	projectId: string,
	siteId: string,
	targetId?: string | null,
): Promise<SiteDeploy> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<SiteDeploy>>(
		`/projects/${projectId}/sites/${siteId}/publish`,
		targetId ? { target_id: targetId } : {},
	);
	return data.data;
}

export async function listDeploys(
	projectId: string,
	siteId: string,
	opts: { page?: number; pageSize?: number } = {},
): Promise<DeployListPage> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<DeployListPage>
	>(`/projects/${projectId}/sites/${siteId}/deploys`, {
		params: {
			page_size: opts.pageSize ?? DEPLOYS_PAGE_SIZE,
			page: opts.page ?? 1,
		},
	});
	return data.data;
}

// rollbackDeploy rebuilds the site from a successful deploy's commit and
// ships it to that deploy's destination — the ledger gains a new row linked
// to the source via rollback_of (growth-plan slice G, decision 5). Only
// successful rows with a commit are rollbackable; anything else is refused
// with DEPLOY_NOT_ROLLBACKABLE (409).
export async function rollbackDeploy(
	projectId: string,
	siteId: string,
	deployId: string,
): Promise<SiteDeploy> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<SiteDeploy>>(
		`/projects/${projectId}/sites/${siteId}/deploys/${deployId}/rollback`,
	);
	return data.data;
}

export const publishTargetsQueryOptions = (projectId: string) =>
	queryOptions({
		queryKey: [...sitesKey(projectId), "publish-targets"] as const,
		queryFn: () => listPublishTargets(projectId),
	});

// The ledger stays live while a pass is in flight — refetch every 3s until
// no row is pending/running, then settle.
export const deploysQueryOptions = (projectId: string, siteId: string) =>
	queryOptions({
		queryKey: [...sitesKey(projectId), siteId, "deploys"] as const,
		queryFn: () => listDeploys(projectId, siteId),
		refetchInterval: (query) =>
			query.state.data?.items.some(
				(d) => d.status === "pending" || d.status === "running",
			)
				? 3000
				: false,
	});

// ── Publish status (sites studio plan, stage 1) ───────────────────────────────

// Mirrors dto.PublishStatusResponse — the studio header's single read: where the
// site is published, whether the workspace is ahead of that, and what the
// publishing pass is doing right now. Unlike the site row it is computed on
// demand (dist directory + the deploy ledger + the workspace's local git), so
// the header can poll it instead of refetching everything.
export interface SitePublishStatus {
	hosting_mode: SiteHostingMode;
	/** The address the site is actually served on; empty when it isn't. */
	public_url: string;
	/** `{slug}.{base domain}` once built-in hosting is configured. */
	platform_host: string;
	/** The connected custom domain, empty when there is none. */
	custom_domain: string;
	/** Built output exists in the instance's hosting directory. */
	has_dist: boolean;
	/** Something has been published (a successful deploy or a dist). */
	published: boolean;
	/** HEAD of the workspace's local git; empty when there is no repository. */
	head_sha: string;
	/** Commit time of HEAD, so staleness survives a rollback. */
	head_committed_at: string | null;
	/** Uncommitted workspace changes. */
	dirty: boolean;
	/** Commit the last successful deploy shipped. */
	published_sha: string;
	/** Publishing would change what the address serves. */
	needs_publish: boolean;
	/** The pass in flight (pending/running), null when nothing is building. */
	active_deploy: SiteDeploy | null;
	/** The newest ledger row, whatever its status. */
	last_deploy: SiteDeploy | null;
}

export async function getSitePublishStatus(
	projectId: string,
	siteId: string,
): Promise<SitePublishStatus> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<SitePublishStatus>
	>(`/projects/${projectId}/sites/${siteId}/publish-status`);
	return data.data;
}

// Live while a pass is in flight (3s), otherwise a slow background poll keeps
// the header honest about edits landed by the agent or MCP tools.
export const sitePublishStatusQueryOptions = (
	projectId: string,
	siteId: string,
) =>
	queryOptions({
		queryKey: [...sitesKey(projectId), siteId, "publish-status"] as const,
		queryFn: () => getSitePublishStatus(projectId, siteId),
		refetchInterval: (query) =>
			query.state.data?.active_deploy ? 3000 : 10000,
	});

// ── Hosting (slice F — Interstorm hosting, the connect-domain wizard, the SSH master)

// One DNS instruction of the wizard — the row the UI renders with a copy
// button. Mirrors dto.SiteDNSRecordResponse. A subdomain gets a CNAME on the
// platform host (it survives the instance moving) with the address records
// beside it as the fallback providers that refuse a CNAME accept.
export interface SiteDNSRecord {
	name: string;
	type: "A" | "AAAA" | "CNAME";
	value: string;
	ttl: number;
}

// Mirrors dto.SiteDomainStatusResponse: the wizard's view of an
// Interstorm-hosted site — the platform address it answers on out of the box,
// its own domain and whether that already reaches this instance, the records
// that would point it here, what it resolves to now and the certificate state.
export interface SiteDomainStatus {
	site_id: string;
	hosting_mode: SiteHostingMode;
	platform_host: string;
	custom_domain: string;
	domain_connected: boolean;
	instance_ips: string[];
	records: SiteDNSRecord[];
	resolved_ips: string[];
	resolves_to_instance: boolean;
	awaits_dns: boolean;
	certificate_issued: boolean;
}

// Mirrors dto.TargetWebServerSetupResponse: the SSH wizard's result (slice
// F, variant B) — which server was found, what was configured and the
// certificate state.
export interface SiteWebServerSetup {
	target_id: string;
	kind: "caddy" | "nginx" | "apache";
	domain: string;
	docroot: string;
	reloaded: boolean;
	certificate_issued: boolean;
	certificate_note: string;
}

// updateSiteHosting patches the site's hosting configuration. The three
// fields are independent: omitted leaves the field unchanged, null clears
// it (domain, public_url) and a value sets it — the same double-pointer
// contract UpdateSiteHostingRequest has on the Go side.
export async function updateSiteHosting(
	projectId: string,
	siteId: string,
	payload: {
		hosting_mode?: SiteHostingMode;
		domain?: string | null;
		public_url?: string | null;
	},
): Promise<Site> {
	const { data } = await apiClient.instance.patch<SuccessEnvelope<Site>>(
		`/projects/${projectId}/sites/${siteId}/hosting`,
		payload,
	);
	return data.data;
}

/** The connect-domain wizard's status — only 'interstorm'-hosted sites answer.
 * Reading it is also what brings the gateway's entry in step with the site's
 * addresses, so the panel never patches hosting state itself. */
export async function getSiteDomainStatus(
	projectId: string,
	siteId: string,
): Promise<SiteDomainStatus> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<SiteDomainStatus>
	>(`/projects/${projectId}/sites/${siteId}/hosting/status`);
	return data.data;
}

// setupTargetWebServer runs the SSH wizard on one ssh publish target:
// fingerprint the server, write the domain's vhost with the target's
// publish path as its docroot, reload and attempt the ACME certificate.
export async function setupTargetWebServer(
	projectId: string,
	targetId: string,
	domain: string,
): Promise<SiteWebServerSetup> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<SiteWebServerSetup>
	>(`/projects/${projectId}/publish-targets/${targetId}/webserver/setup`, {
		domain,
	});
	return data.data;
}

// The wizard's status stays live while a custom domain awaits DNS — the read
// is what reconciles the gateway entry, so polling it is how a freshly saved
// domain starts being served. A site with no domain of its own is already
// reachable on the platform address and needs no polling at all.
export const siteDomainStatusQueryOptions = (
	projectId: string,
	siteId: string,
	enabled: boolean,
) =>
	queryOptions({
		queryKey: [...sitesKey(projectId), siteId, "hosting", "status"] as const,
		queryFn: () => getSiteDomainStatus(projectId, siteId),
		enabled,
		refetchInterval: (query) => {
			const st = query.state.data;
			return st?.awaits_dns ? 10000 : false;
		},
	});

// ── Languages (slice L — one site, several languages) ────────────────────────

// sitedom's reasons a write leaves the files untouched. A site that is still
// provisioning is not a failure: the provisioner replays the same pass before
// its initial commit.
export type SiteLanguagesReason =
	| "not-ready"
	| "no-workspace"
	| "workspace-failed";

// Mirrors dto.SiteLanguagesResponse: the set is always persisted, `applied`
// says whether the site's workspace was configured by the same call, and
// `reason` says why it was not — one of those machine tokens, with `detail`
// carrying the diagnosis for 'workspace-failed'.
export interface SiteLanguagesResult {
	site: Site;
	applied: boolean;
	reason: SiteLanguagesReason | "";
	detail: string;
}

// A language tag the service accepts — localeTagPattern in
// service/site/languages.go. Tags become URL segments (/<locale>/) and
// directory names, so nothing looser than a 2-3 letter language with optional
// script/region subtags gets through.
export const SITE_LOCALE_PATTERN = /^[A-Za-z]{2,3}(-[A-Za-z0-9]{2,8})*$/;

/** sitedom.MaxSiteLocales — how many languages one site can serve. */
export const SITE_MAX_LOCALES = 20;

// updateSiteLanguages submits the site's whole language set, not a patch —
// the panel always sends what it shows, and an empty set returns the site to a
// single language (the i18n block leaves the Astro config, the picker leaves
// the CMS forms).
export async function updateSiteLanguages(
	projectId: string,
	siteId: string,
	payload: { locales: string[]; default_locale: string },
): Promise<SiteLanguagesResult> {
	const { data } = await apiClient.instance.patch<
		SuccessEnvelope<SiteLanguagesResult>
	>(`/projects/${projectId}/sites/${siteId}/languages`, payload);
	return data.data;
}

// ── Branding, themes and favicon (migration 000144) ──────────────────────────

// The five identity colors — "#rrggbb" or "" (empty leaves the starter's own
// palette in play) — plus the typography set. Mirrors sitedom.SiteBranding's
// json shape.
export interface SiteBranding {
	background: string;
	surface: string;
	text: string;
	brand: string;
	brand_secondary: string;
	fonts?: SiteFonts;
}

// ── Site fonts (the branding panel's typography section) ─────────────────────

// The three roles a font is chosen for: body text, headings (h1–h6) and code.
// A slot is "" (the starter's font stays), "std:<id>" (a built-in CSS stack)
// or the id of one of the site's collected families. Mirrors sitedom.SiteFonts.
export interface SiteFonts {
	body: string;
	headings: string;
	mono: string;
	families: SiteFontFamily[];
}

// One collected family: uploaded by the user or imported from the open-font
// catalog. The object-storage keys never travel — `files` carries the
// workspace file names and face metadata only.
export interface SiteFontFamily {
	id: string;
	name: string;
	source: "upload" | "google";
	files: SiteFontFile[];
}

export interface SiteFontFile {
	name: string;
	weight: number;
	style: "normal" | "italic";
	size?: number;
}

// One built-in typography choice (dto.StdFontStackResponse): an id the slot
// stores as "std:<id>" and the CSS stack the panel previews with.
export interface StdFontStack {
	id: string;
	stack: string;
}

// One open-catalog hit (dto.FontSearchResponse.results).
export interface FontSearchItem {
	family: string;
	category: string;
	subsets?: string[];
}

/** An empty typography set — what a site the panel never touched carries. */
export const EMPTY_SITE_FONTS: SiteFonts = {
	body: "",
	headings: "",
	mono: "",
	families: [],
};

/** An empty set — what a site the panel has never touched carries. */
export const EMPTY_SITE_BRANDING: SiteBranding = {
	background: "",
	surface: "",
	text: "",
	brand: "",
	brand_secondary: "",
	fonts: EMPTY_SITE_FONTS,
};

// The favicon's ceiling the service enforces (maxSiteFaviconBytes) — the
// picker refuses a bigger file before any byte travels.
export const SITE_FAVICON_MAX_BYTES = 512 * 1024;

// The per-face ceiling the font service enforces (MaxSiteFontBytes). A .zip
// archive is unpacked by the service and checked against this bar per entry,
// so the archive itself is bounded by SITE_FONT_ARCHIVE_MAX_BYTES instead.
export const SITE_FONT_MAX_BYTES = 4 * 1024 * 1024;

// The ceiling for one uploaded package (MaxSiteFontsTotalBytes): the sum of a
// .zip archive's unpacked font bytes or of the single files picked together.
export const SITE_FONT_ARCHIVE_MAX_BYTES = 32 * 1024 * 1024;

// Mirrors dto.SiteBrandingResponse: the set is always persisted; `applied`
// says whether the workspace was configured by the same call, `reason` why
// it was not — the same tokens the languages result uses.
export interface SiteBrandingResult {
	site: Site;
	applied: boolean;
	reason: SiteLanguagesReason | "";
	detail: string;
}

// Mirrors dto.SiteFaviconResponse (favicon upload, from-url and clear): the
// row and object storage always carry the change; `applied` says whether the
// workspace copy followed in the same call and `reason` why not — the same
// tokens branding uses.
export interface SiteFaviconResult {
	site: Site;
	applied: boolean;
	reason: SiteLanguagesReason | "";
	detail: string;
}

// The probe's suggestion (dto.BrandingProposalResponse — colors flat beside
// favicon_urls/source_url): nothing is persisted until the panel's Save puts
// the set through updateSiteBranding.
export interface SiteBrandingProposal {
	colors: SiteBranding;
	favicon_urls: string[];
	source_url: string;
}

// updateSiteBranding submits the site's whole branding set, not a patch —
// the panel always sends what it shows, including the theme switch.
export async function updateSiteBranding(
	projectId: string,
	siteId: string,
	payload: { branding: SiteBranding; themes_enabled: boolean },
): Promise<SiteBrandingResult> {
	const { data } = await apiClient.instance.put<
		SuccessEnvelope<SiteBrandingResult>
	>(`/projects/${projectId}/sites/${siteId}/branding`, payload);
	return data.data;
}

// proposeSiteBranding renders the URL inside the site's environment and
// answers with the colors and favicon candidates it found — SITE_NOT_READY
// (409) until the site has a workspace to render in.
export async function proposeSiteBranding(
	projectId: string,
	siteId: string,
	url: string,
): Promise<SiteBrandingProposal> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<{
			background: string;
			surface: string;
			text: string;
			brand: string;
			brand_secondary: string;
			favicon_urls: string[];
			source_url: string;
		}>
	>(`/projects/${projectId}/sites/${siteId}/branding/propose`, { url });
	return {
		colors: {
			background: data.data.background,
			surface: data.data.surface,
			text: data.data.text,
			brand: data.data.brand,
			brand_secondary: data.data.brand_secondary,
		},
		favicon_urls: data.data.favicon_urls ?? [],
		source_url: data.data.source_url,
	};
}

// uploadSiteFavicon stores one icon (png/ico/svg/webp ≤ SITE_FAVICON_MAX_BYTES)
// as base64 JSON — the same posture the image library's upload takes. A bad
// name, content or size is refused with SITE_FAVICON_INVALID /
// SITE_FAVICON_TOO_LARGE; a missing object store answers SITE_STORAGE_UNAVAILABLE.
export async function uploadSiteFavicon(
	projectId: string,
	siteId: string,
	payload: { name: string; content_base64: string; content_type?: string },
): Promise<SiteFaviconResult> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<SiteFaviconResult>
	>(`/projects/${projectId}/sites/${siteId}/favicon`, payload);
	return data.data;
}

// setSiteFaviconFromURL downloads the icon from an absolute http(s) address
// through the service's SSRF-safe client.
export async function setSiteFaviconFromURL(
	projectId: string,
	siteId: string,
	url: string,
): Promise<SiteFaviconResult> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<SiteFaviconResult>
	>(`/projects/${projectId}/sites/${siteId}/favicon/from-url`, { url });
	return data.data;
}

// clearSiteFavicon removes the row's favicon; the answer reports whether the
// workspace copy followed in the same call.
export async function clearSiteFavicon(
	projectId: string,
	siteId: string,
): Promise<SiteFaviconResult> {
	const { data } = await apiClient.instance.delete<
		SuccessEnvelope<SiteFaviconResult>
	>(`/projects/${projectId}/sites/${siteId}/favicon`);
	return data.data;
}

// siteFaviconContentUrl is the favicon's raw-bytes route — the cookie-
// authorized <img src> (same pattern the conversation attachments' preview
// takes). The site row's favicon_url already carries this absolute path.
export function siteFaviconContentUrl(
	projectId: string,
	siteId: string,
): string {
	return `/api/v1/projects/${projectId}/sites/${siteId}/favicon`;
}

// ── The site kit (the shared chrome every page is built from) ──

// Mirrors dto.SiteKitResponse. The kit is derived state — nothing is stored for
// it — so the two halves of its report answer different questions: `installed`
// is the workspace's own read (every component present and marked
// product-owned), while `files` counts only what this pass changed — 9 on a
// starter that had no chrome, 0 on a re-apply that found the kit in place.
// `site_collection` reports how the 'site' collection's wiring went ('wired',
// 'already', 'skipped:no-export', 'skipped:no-config'), and `forms` how many
// lead forms forms.json now holds. applied false is never an error, exactly as
// in the branding write: `reason` carries one of SiteLanguagesReason's tokens
// and `detail` the diagnosis.
export interface SiteKitResult {
	site: Site;
	applied: boolean;
	installed: boolean;
	reason: SiteLanguagesReason | "";
	detail: string;
	files: number;
	forms: number;
	site_collection: string;
}

// applySiteKit installs or refreshes the kit inside the site's workspace and
// commits it to the linked repository. Idempotent and safe on a ready site:
// product-owned files are rewritten, the owner's own files are left alone, and
// a site still provisioning answers 'not-ready' because the provisioner applies
// the kit before its initial commit.
export async function applySiteKit(
	projectId: string,
	siteId: string,
): Promise<SiteKitResult> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<SiteKitResult>
	>(`/projects/${projectId}/sites/${siteId}/kit/apply`);
	return data.data;
}

// ── Site font calls ──────────────────────────────────────────────────────────
// The slot values themselves travel inside the branding PUT (the panel always
// submits the whole set); these five calls are the immediate mutations the
// typography section performs on the family collection, mirroring the
// favicon's upload/delete posture. A rejected package answers SITE_FONT_INVALID,
// a cap SITE_FONT_LIMIT / SITE_FONT_TOO_LARGE, a vanished family
// SITE_FONT_NOT_FOUND, an unreachable catalog SITE_FONT_SEARCH_FAILED.

// fetchStdFontStacks returns the built-in CSS stacks the domain owns — the
// panel never hard-codes a stack, so a future addition needs no web change.
export async function fetchStdFontStacks(
	projectId: string,
	siteId: string,
): Promise<StdFontStack[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ stacks: StdFontStack[] }>
	>(`/projects/${projectId}/sites/${siteId}/branding/fonts/standard`);
	return data.data.stacks ?? [];
}

// uploadSiteFonts sends one package: single face files and/or .zip archives,
// each base64-encoded under its own name. The service reads the family, weight
// and style out of the names and answers the refreshed site.
export async function uploadSiteFonts(
	projectId: string,
	siteId: string,
	files: { name: string; content_base64: string }[],
): Promise<Site> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<Site>>(
		`/projects/${projectId}/sites/${siteId}/branding/fonts`,
		{ files },
	);
	return data.data;
}

// addGoogleFont imports the chosen weights of one catalog family (italics
// optional) and answers the refreshed site.
export async function addGoogleFont(
	projectId: string,
	siteId: string,
	payload: { family: string; weights: number[]; include_italic: boolean },
): Promise<Site> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<Site>>(
		`/projects/${projectId}/sites/${siteId}/branding/fonts/google`,
		payload,
	);
	return data.data;
}

// searchGoogleFonts looks one query up in the open-font catalog.
export async function searchGoogleFonts(
	projectId: string,
	siteId: string,
	query: string,
): Promise<FontSearchItem[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ results: FontSearchItem[] }>
	>(`/projects/${projectId}/sites/${siteId}/branding/fonts/search`, {
		params: { q: query },
	});
	return data.data.results ?? [];
}

// deleteSiteFont drops one collected family, its stored bytes and any slot
// that pointed at it.
export async function deleteSiteFont(
	projectId: string,
	siteId: string,
	familyId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`/projects/${projectId}/sites/${siteId}/branding/fonts/${familyId}`,
	);
}

// ── AI documents (migration 000146 — the materials the site's AI editing receives)

// One uploaded material's metadata view (dto.SiteAIDocumentResponse): the
// storage key never travels, extracted_text is a ≤200 KB preview and
// extract_error says why an extraction failed.
export interface SiteAIDocument {
	id: string;
	site_id: string;
	name: string;
	content_type: string;
	size_bytes: number;
	extract_status: "extracted" | "skipped" | "failed";
	extract_error: string | null;
	extracted_text: string | null;
	created_by: string | null;
	created_at: string;
	updated_at: string;
}

/** sitedom.maxSiteAIDocuments — how many materials one site can hold. */
export const SITE_AI_DOCUMENTS_MAX = 20;

/** The service's per-document ceiling (maxSiteDocumentBytes, 25 MiB). */
export const SITE_AI_DOCUMENT_MAX_BYTES = 25 * 1024 * 1024;

export interface SiteAIDocumentPage {
	items: SiteAIDocument[];
	page_size: number;
	page: number;
}

// listSiteAIDocuments pages the site's materials, newest first.
export async function listSiteAIDocuments(
	projectId: string,
	siteId: string,
	opts: { page?: number; pageSize?: number } = {},
): Promise<SiteAIDocumentPage> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<SiteAIDocumentPage>
	>(`/projects/${projectId}/sites/${siteId}/ai-documents`, {
		params: { page: opts.page ?? 1, page_size: opts.pageSize ?? 30 },
	});
	return data.data;
}

// uploadSiteAIDocument lands one material (multipart, like the conversation
// composer's upload): the policy refusals are SITE_AI_DOCUMENT_INVALID /
// SITE_AI_DOCUMENT_TOO_LARGE / SITE_AI_DOCUMENT_LIMIT_REACHED (409) /
// SITE_AI_DOCUMENT_STORE_UNAVAILABLE. An extraction failure is never a
// rejected upload — it rides the row's status.
export async function uploadSiteAIDocument(
	projectId: string,
	siteId: string,
	file: File,
): Promise<SiteAIDocument> {
	const form = new FormData();
	form.append("file", file);
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<SiteAIDocument>
	>(`/projects/${projectId}/sites/${siteId}/ai-documents`, form);
	return data.data;
}

/** One document's metadata — the text-preview dialog's read. */
export async function getSiteAIDocument(
	projectId: string,
	siteId: string,
	documentId: string,
): Promise<SiteAIDocument> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<SiteAIDocument>
	>(`/projects/${projectId}/sites/${siteId}/ai-documents/${documentId}`);
	return data.data;
}

/** The document's raw-bytes route — cookie-authorized, like the favicon's. */
export function siteAIDocumentContentUrl(
	projectId: string,
	siteId: string,
	documentId: string,
): string {
	return `/api/v1/projects/${projectId}/sites/${siteId}/ai-documents/${documentId}/content`;
}

// deleteSiteAIDocument removes the row and, best effort, its stored bytes.
export async function deleteSiteAIDocument(
	projectId: string,
	siteId: string,
	documentId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`/projects/${projectId}/sites/${siteId}/ai-documents/${documentId}`,
	);
}

// attachSiteDocument copies the material's bytes into a conversation as an
// attachment — the id sendChatMessage's attachment_ids carry, so the agent's
// turn gets both the prompt-side text and the file in the sandbox.
export async function attachSiteDocument(
	projectId: string,
	siteId: string,
	documentId: string,
	conversationId: string,
): Promise<string> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<{ attachment_id: string }>
	>(
		`/projects/${projectId}/sites/${siteId}/ai-documents/${documentId}/attach`,
		{ conversation_id: conversationId },
	);
	return data.data.attachment_id;
}

export const siteAIDocumentsQueryOptions = (
	projectId: string,
	siteId: string,
) =>
	queryOptions({
		queryKey: [...sitesKey(projectId), siteId, "ai-documents"] as const,
		queryFn: () => listSiteAIDocuments(projectId, siteId),
		staleTime: 30_000,
		placeholderData: (previous) => previous,
	});

// ── Leads (a lead is a task — slice D) ────────────────────────────────────────

// Mirrors dto.LeadIntakeResponse: the site's form intake — the automation
// and webhook node that receive the site form's submissions, the webhook
// path under /api/v1 (the absolute URL is built from window.location.origin
// client-side, like the automation builder shows it) and the token. The
// first GET provisions the intake; token arrives unsealed only while the
// caller may hold it. inbox_task_id is the task every lead becomes a child
// of; null when the graph cannot be read back.
export interface LeadIntake {
	automation_id: string;
	node_id: string;
	webhook_path: string;
	has_token: boolean;
	// Present only on the response that minted it or for readers allowed to
	// see it — omitted otherwise.
	token?: string;
	inbox_task_id: string | null;
	// Routing (growth-plan slice H): the project the intake lives in — the
	// site's own unless routing points elsewhere — plus the extra lead tags
	// and the default assignee account.
	target_project_id: string;
	tags: string[];
	assignee_id: string | null;
	runs: LeadRun[];
	page_size: number;
}

// One run of the intake automation — one form submission walking the graph.
// task_id is the run's fixed target (the inbox task), never the lead task
// the walk created.
export interface LeadRun {
	id: string;
	status: "running" | "completed" | "failed";
	task_id: string | null;
	started_at: string;
	finished_at: string | null;
}

export const LEADS_PAGE_SIZE = 20;

/** The site's lead intake — provisions it on the first call. */
export async function getLeadIntake(
	projectId: string,
	siteId: string,
	pageSize: number = LEADS_PAGE_SIZE,
): Promise<LeadIntake> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<LeadIntake>>(
		`/projects/${projectId}/sites/${siteId}/leads`,
		{ params: { page_size: pageSize } },
	);
	return data.data;
}

// regenerateLeadToken revokes the intake's current webhook token and
// returns the new one's plaintext — the only time it is available.
export async function regenerateLeadToken(
	projectId: string,
	siteId: string,
): Promise<string> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<{ token: string }>
	>(`/projects/${projectId}/sites/${siteId}/leads/token`);
	return data.data.token;
}

// Lead routing configuration (growth-plan slice H, decision 8): the
// receiving project (null — the site's own), the extra lead tags and the
// default assignee account. Full replacement — the PUT sends the whole
// configuration.
export interface UpdateLeadRoutingInput {
	project_id?: string | null;
	tags?: string[];
	assignee_id?: string | null;
}

// updateLeadRouting reconfigures where the site's leads land. Any routing
// change re-provisions the intake, so the response carries the new webhook
// token's plaintext — the only time it is available.
export async function updateLeadRouting(
	projectId: string,
	siteId: string,
	input: UpdateLeadRoutingInput,
): Promise<LeadIntake> {
	const { data } = await apiClient.instance.put<SuccessEnvelope<LeadIntake>>(
		`/projects/${projectId}/sites/${siteId}/leads/routing`,
		input,
	);
	return data.data;
}

export const leadsQueryOptions = (projectId: string, siteId: string) =>
	queryOptions({
		queryKey: [...sitesKey(projectId), siteId, "leads"] as const,
		queryFn: () => getLeadIntake(projectId, siteId),
		// Runs stay live while one is in flight — refetch every 3s until no
		// run is running, then settle (same posture as the deploy ledger).
		refetchInterval: (query) =>
			query.state.data?.runs.some((r) => r.status === "running") ? 3000 : false,
	});

// ── Named forms (migration 000152) ────────────────────────────────────────────

// The field types the site kit's <LeadForm> renders — mirrors sitedom's
// FormField* constants, so a type outside this set would render as a text
// input and silently lose its meaning.
export type SiteFormFieldType =
	| "text"
	| "email"
	| "tel"
	| "textarea"
	| "select"
	| "checkbox";

export const SITE_FORM_FIELD_TYPES: readonly SiteFormFieldType[] = [
	"text",
	"email",
	"tel",
	"textarea",
	"select",
	"checkbox",
];

// The destinations a form can have: a lead task behind its own provisioned
// graph, or a webhook node of one of the project's automations.
export type SiteFormDestinationKind = "lead_task" | "automation";

export const SITE_FORM_DESTINATION_KINDS: readonly SiteFormDestinationKind[] = [
	"lead_task",
	"automation",
];

// One input of a named form. The keys are the payload's names and the
// automation's {{event.<key>}} at once, so they stay bare lowercase
// identifiers; "honeypot" and "lead_seconds" are reserved by the anti-spam
// graph and refused.
export interface SiteFormField {
	key: string;
	label: string;
	type: SiteFormFieldType;
	required?: boolean;
	placeholder?: string;
	options?: string[];
}

// Mirrors dto.SiteFormResponse: one named form plus the intake derived from
// it. token is the unsealed webhook credential, carried exactly as LeadIntake
// carries the site's — the panel shows and copies it.
export interface SiteForm {
	id: string;
	site_id: string;
	// The name <LeadForm form="slug"> puts on the page and the forms.json key;
	// unique per site and never changed after creation.
	slug: string;
	name: string;
	fields: SiteFormField[];
	// Empty keeps the component's localized defaults.
	submit_label: string;
	success_text: string;
	destination_kind: SiteFormDestinationKind;
	// Lead routing (lead_task only): null project is the site's own.
	lead_project_id: string | null;
	lead_tags: string[];
	lead_assignee_id: string | null;
	// lead_task 2.0 (migration 000156): the task type in the receiving project
	// (null keeps its default), the due date in days after arrival (0 is today,
	// null leaves it unset) and explicit e-mail recipients notified per lead.
	lead_task_type_id: string | null;
	lead_due_days: number | null;
	lead_notify_emails: string[];
	// The intake pointers, for either kind; null until a destination is set.
	automation_id: string | null;
	node_id: string | null;
	has_token: boolean;
	token?: string;
	// The public automation entry the form posts to, empty until a node exists.
	webhook_path: string;
	inbox_task_id: string | null;
	target_project_id: string;
	created_at: string;
	updated_at: string;
}

// The create/update payload. The slug is immutable after creation, so an
// update carries it only to check it — one naming a different slug is refused.
export interface SiteFormInput {
	slug: string;
	name: string;
	fields: SiteFormField[];
	submit_label?: string;
	success_text?: string;
}

// The destination payload: which kind the form posts to and, for lead_task,
// where its task lands. automation_id is set only when the caller picked an
// existing automation; node_id names one of its webhook nodes, and omitting
// it lets the service create one.
export interface SiteFormDestinationInput {
	kind: SiteFormDestinationKind;
	project_id?: string | null;
	tags?: string[];
	assignee_id?: string | null;
	task_type_id?: string | null;
	due_days?: number | null;
	notify_emails?: string[];
	automation_id?: string | null;
	node_id?: string | null;
}

// One automation the destination picker offers, with the webhook nodes it
// already has. Nodes are read, never created here.
export interface SiteFormDestinationOption {
	automation_id: string;
	name: string;
	status: string;
	webhook_nodes: { node_id: string }[];
}

// The caps the service enforces — carried here so the panel can say so while
// the user is still typing (same posture as SITE_SLUG_MAX_LENGTH above).
export const SITE_FORM_MAX_FORMS = 10;
export const SITE_FORM_MAX_FIELDS = 12;
export const SITE_FORM_MAX_OPTIONS = 20;
export const SITE_FORM_MAX_TAGS = 20;
export const SITE_FORM_MAX_NOTIFY_EMAILS = 10;
export const SITE_FORM_MAX_DUE_DAYS = 365;
export const SITE_FORM_NAME_MAX_LENGTH = 100;
export const SITE_FORM_SLUG_MAX_LENGTH = 40;
export const SITE_FORM_LABEL_MAX_LENGTH = 120;

// The slug shape the service validates: a bare lowercase word or a dashed pair
// of them, because it names a page anchor (#paca-form-<slug>) and a forms.json
// key.
export const SITE_FORM_SLUG_PATTERN = /^[a-z0-9]+(?:-[a-z0-9]+)*$/;

// The slug of the site's primary form: the row the lazy creation and the
// migration's backfill hand to, and the one /leads is still served from — so
// it cannot be deleted, only re-pointed.
export const SITE_FORM_PRIMARY_SLUG = "main";

export function isPrimarySiteForm(form: SiteForm): boolean {
	return form.slug === SITE_FORM_PRIMARY_SLUG;
}

export function isValidSiteFormSlug(slug: string): boolean {
	return (
		slug.length > 0 &&
		slug.length <= SITE_FORM_SLUG_MAX_LENGTH &&
		SITE_FORM_SLUG_PATTERN.test(slug)
	);
}

export const SITE_FORM_RUNS_PAGE_SIZE = 20;

/**
 * The site's named forms, the primary one first. The first call over a site
 * that holds none creates its 'main' row, so the listing never answers empty
 * for a site that collects leads.
 */
export async function listSiteForms(
	projectId: string,
	siteId: string,
): Promise<SiteForm[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: SiteForm[] }>
	>(`/projects/${projectId}/sites/${siteId}/forms`);
	return data.data.items ?? [];
}

/** Adds one named form; it starts without a destination. */
export async function createSiteForm(
	projectId: string,
	siteId: string,
	input: SiteFormInput,
): Promise<SiteForm> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<SiteForm>>(
		`/projects/${projectId}/sites/${siteId}/forms`,
		input,
	);
	return data.data;
}

/** Rewrites the labels and the field set; the slug stays. */
export async function updateSiteForm(
	projectId: string,
	siteId: string,
	formId: string,
	input: SiteFormInput,
): Promise<SiteForm> {
	const { data } = await apiClient.instance.patch<SuccessEnvelope<SiteForm>>(
		`/projects/${projectId}/sites/${siteId}/forms/${formId}`,
		input,
	);
	return data.data;
}

/** Removes one form and takes its provisioned graph down with it. */
export async function deleteSiteForm(
	projectId: string,
	siteId: string,
	formId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`/projects/${projectId}/sites/${siteId}/forms/${formId}`,
	);
}

/**
 * Decides where the form's submissions go. The response carries the form and
 * its credential; token is empty when the write kept the one the form already
 * had, because minting would revoke a token the live page may be using.
 */
export async function setSiteFormDestination(
	projectId: string,
	siteId: string,
	formId: string,
	input: SiteFormDestinationInput,
): Promise<SiteForm> {
	const { data } = await apiClient.instance.put<SuccessEnvelope<SiteForm>>(
		`/projects/${projectId}/sites/${siteId}/forms/${formId}/destination`,
		input,
	);
	return data.data;
}

/** Revokes the form's current token and returns the new one's plaintext. */
export async function regenerateSiteFormToken(
	projectId: string,
	siteId: string,
	formId: string,
): Promise<string> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<{ token: string }>
	>(`/projects/${projectId}/sites/${siteId}/forms/${formId}/token`);
	return data.data.token;
}

/** One form submission per run — the journal next to the form. */
export interface SiteFormRunsPage {
	items: LeadRun[];
	page_size: number;
}

export async function listSiteFormRuns(
	projectId: string,
	siteId: string,
	formId: string,
	pageSize: number = SITE_FORM_RUNS_PAGE_SIZE,
): Promise<SiteFormRunsPage> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<SiteFormRunsPage>
	>(`/projects/${projectId}/sites/${siteId}/forms/${formId}/runs`, {
		params: { page_size: pageSize },
	});
	return data.data;
}

/** The destination picker's candidates: the project's automations and their nodes. */
export async function listSiteFormDestinations(
	projectId: string,
	siteId: string,
): Promise<SiteFormDestinationOption[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: SiteFormDestinationOption[] }>
	>(`/projects/${projectId}/sites/${siteId}/forms/destinations`);
	return data.data.items ?? [];
}

export const siteFormsQueryOptions = (projectId: string, siteId: string) =>
	queryOptions({
		queryKey: [...sitesKey(projectId), siteId, "forms"] as const,
		queryFn: () => listSiteForms(projectId, siteId),
		// The listing carries no runs, so it settles; the runs ledger below is
		// what stays live while one is in flight.
		staleTime: 30_000,
		placeholderData: (previous) => previous,
	});

export const siteFormDestinationsQueryOptions = (
	projectId: string,
	siteId: string,
) =>
	queryOptions({
		queryKey: [
			...sitesKey(projectId),
			siteId,
			"forms",
			"destinations",
		] as const,
		queryFn: () => listSiteFormDestinations(projectId, siteId),
		staleTime: 30_000,
		placeholderData: (previous) => previous,
	});

export const siteFormRunsQueryOptions = (
	projectId: string,
	siteId: string,
	formId: string,
) =>
	queryOptions({
		queryKey: [
			...sitesKey(projectId),
			siteId,
			"forms",
			formId,
			"runs",
		] as const,
		queryFn: () => listSiteFormRuns(projectId, siteId, formId),
		// Same posture as the leads ledger: refetch every 3s while a run is in
		// flight, then settle.
		refetchInterval: (query) =>
			query.state.data?.items.some((r) => r.status === "running")
				? 3000
				: false,
	});

// ── Pages (slice 3) ───────────────────────────────────────────────────────────

// The kinds the inventory reports, and the only distinction the studio makes: a
// template page is a 'pages' collection entry the kit renders, so its texts and
// pictures are fields you click into; a custom page is someone's .astro file —
// listed, previewed, edited through chat rather than inline.
// Mirrors sitedom's PageKind* constants.
export type SitePageKind = "template" | "custom";

// The templates a new page starts from: the plain body, the hero's call to
// action, and the page that carries the site's primary form inline.
export type SitePageTemplate = "page" | "landing" | "contacts";

export const SITE_PAGE_TEMPLATES: readonly SitePageTemplate[] = [
	"page",
	"landing",
	"contacts",
];

// Mirrors dto.SitePageResponse: one inventoried route — where it lives, what
// it is and what it says about itself. The inventory is a live dump of the
// workspace inside the site's environment, so routes created by hand or by an
// agent appear without a sync step.
export interface SitePage {
	route: string;
	// A collection entry for a template page (src/content/pages/about.json), an
	// .astro file for a custom one.
	file: string;
	kind: SitePageKind;
	// The 'pages' entry's id ('home', 'about') — the address the inline editor
	// saves to. Empty for a custom page.
	entry: string;
	// Whether the studio may click into this page's fields.
	editable: boolean;
	// Whether the site settings' menu already links here.
	in_menu: boolean;
	// The route's first segment when it names one of the site's languages.
	locale: string;
	title: string;
	description: string;
	updated_at: string;
	size: number;
	// Whether this page hides the site header or footer — the flags live in
	// the page's own entry, so one route can drop the chrome the rest keeps.
	hide_header: boolean;
	hide_footer: boolean;
	// Whether the chrome flags can be changed for this page: true for a
	// template page, false for a custom .astro file the studio only lists.
	toggleable: boolean;
}

// The create payload. The route becomes an entry in the kit's 'pages'
// collection, written in the site's own language; an existing route is refused
// rather than overwritten, and add_to_menu appends the page to the site
// settings' menu.
export interface SitePageInput {
	route: string;
	title: string;
	description?: string;
	template?: SitePageTemplate;
	add_to_menu?: boolean;
	// Existing page markup: when present the page is created as a custom file
	// under src/pages instead of a kit template, and source_ext picks its
	// extension (.astro when omitted). Mirrors sitedom.SitePageInput.
	source?: string;
	source_ext?: string;
}

// The caps the service enforces — carried here so the panel can say so while
// the user is still typing (same posture as SITE_FORM_* above).
export const SITE_PAGE_ROUTE_MAX_LENGTH = 120;
export const SITE_PAGE_TITLE_MAX_LENGTH = 100;
export const SITE_PAGE_DESCRIPTION_MAX_LENGTH = 200;

// One route segment's shape: a bare lowercase word, dashes allowed — the same
// URL-safe alphabet the site's slug follows, because the segment names a
// folder under src/pages.
export const SITE_PAGE_SEGMENT_PATTERN = /^[a-z0-9][a-z0-9_-]*$/;

export function isValidSitePageRoute(route: string): boolean {
	const cleaned = route.trim().replace(/^\/+/, "").replace(/\/+$/, "");
	if (!cleaned || cleaned.length > SITE_PAGE_ROUTE_MAX_LENGTH) return false;
	if (cleaned.includes("..") || cleaned.includes("//")) return false;
	return cleaned.split("/").every((s) => SITE_PAGE_SEGMENT_PATTERN.test(s));
}

/** The site's routes, sorted: the kit's 'pages' entries and the .astro files the
 * kit does not own. The walk runs inside the site's environment. */
export async function listSitePages(
	projectId: string,
	siteId: string,
): Promise<SitePage[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: SitePage[] }>
	>(`/projects/${projectId}/sites/${siteId}/pages`);
	return data.data.items ?? [];
}

/** Lands one new page; a route the workspace already answers is refused. */
export async function createSitePage(
	projectId: string,
	siteId: string,
	input: SitePageInput,
): Promise<SitePage> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<SitePage>>(
		`/projects/${projectId}/sites/${siteId}/pages`,
		input,
	);
	return data.data;
}

// The chrome payload: the page's 'pages' collection entry ('home' for the
// root) and the two flags. A false flag removes it from the entry, so a page
// that was never customised keeps the JSON it started with.
export interface SitePageChromeInput {
	entry: string;
	hide_header: boolean;
	hide_footer: boolean;
}

/** Toggles the header and the footer on one template page. */
export async function setSitePageChrome(
	projectId: string,
	siteId: string,
	input: SitePageChromeInput,
): Promise<SitePage> {
	const { data } = await apiClient.instance.patch<SuccessEnvelope<SitePage>>(
		`/projects/${projectId}/sites/${siteId}/pages/chrome`,
		input,
	);
	return data.data;
}

// The caps and shapes one page source file follows — shared by the create
// dialog's upload and the code view's save, and mirrored by the service.
export const SITE_PAGE_SOURCE_MAX_BYTES = 256 * 1024;
export const SITE_PAGE_SOURCE_EXTENSIONS = [
	".astro",
	".html",
	".md",
	".mdx",
] as const;

// Mirrors dto.SitePageSourceResponse: one page file's whole text as the code
// view sees it. A template page's content is its 'pages' collection entry
// (still JSON); a custom page's is the markup under src/pages.
export interface SitePageSource {
	file: string;
	content: string;
	kind: SitePageKind;
	size: number;
	updated_at: string;
}

export interface SitePageSourceInput {
	file: string;
	content: string;
}

// Why a source file cannot be used, checked before the request so the dialog
// and the editor can say so inline. Mirrors the service's own refusals.
export type SitePageSourceProblem = "empty" | "tooLarge" | "badJson";

/** Checks one page source draft against the service's caps and shapes: a
 * non-empty body under the byte ceiling, and a JSON object when the path is a
 * 'pages' collection entry the kit parses as one. */
export function validateSitePageSource(
	file: string,
	content: string,
): SitePageSourceProblem | null {
	if (content.trim() === "") return "empty";
	if (new TextEncoder().encode(content).length > SITE_PAGE_SOURCE_MAX_BYTES) {
		return "tooLarge";
	}
	if (file.startsWith("src/content/pages/")) {
		try {
			const parsed: unknown = JSON.parse(content);
			if (
				parsed === null ||
				typeof parsed !== "object" ||
				Array.isArray(parsed)
			) {
				return "badJson";
			}
		} catch {
			return "badJson";
		}
	}
	return null;
}

/** The extension of a picked file name ('.astro', '.html', ...), or null when
 * the file is not one of the page markup formats the service accepts. */
export function sitePageSourceExtension(fileName: string): string | null {
	const dot = fileName.lastIndexOf(".");
	if (dot < 0) return null;
	const ext = fileName.slice(dot).toLowerCase();
	return (SITE_PAGE_SOURCE_EXTENSIONS as readonly string[]).includes(ext)
		? ext
		: null;
}

/** One page's own source text, read from the site's workspace. */
export async function getSitePageSource(
	projectId: string,
	siteId: string,
	file: string,
): Promise<SitePageSource> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<SitePageSource>
	>(`/projects/${projectId}/sites/${siteId}/pages/source`, {
		params: { file },
	});
	return data.data;
}

/** Replaces one page's file content; the workspace commits the change. */
export async function saveSitePageSource(
	projectId: string,
	siteId: string,
	input: SitePageSourceInput,
): Promise<SitePageSource> {
	const { data } = await apiClient.instance.put<
		SuccessEnvelope<SitePageSource>
	>(`/projects/${projectId}/sites/${siteId}/pages/source`, input);
	return data.data;
}

// Mirrors dto.SitePageDeletionResponse: the file the workspace lost, the kind of
// page it was and the route that stopped answering — the route the studio leaves.
export interface SitePageDeletion {
	file: string;
	kind: SitePageKind;
	route: string;
}

const SITE_PAGE_ENTRY_DIR = "src/content/pages/";
const SITE_PAGE_OWNER_DIR = "src/pages/";

/** Whether one page file answers the site's root, which the service refuses to
 * delete (409 SITE_PAGE_HOME_PROTECTED). Mirrors the domain's own rule: the kit's
 * `home`/`index` entry, or a top-level index file in src/pages — while a nested
 * index belongs to its own folder and stays deletable. The studio reads it to
 * explain a missing danger zone instead of offering a call that must fail. */
export function isSiteHomePageFile(file: string): boolean {
	const clean = file.trim();
	if (clean.startsWith(SITE_PAGE_ENTRY_DIR)) {
		const id = clean.slice(SITE_PAGE_ENTRY_DIR.length);
		const entry = id.endsWith(".json") ? id.slice(0, -".json".length) : id;
		return entry === "home" || entry === "index";
	}
	if (clean.startsWith(SITE_PAGE_OWNER_DIR)) {
		const rest = clean.slice(SITE_PAGE_OWNER_DIR.length);
		if (rest.includes("/")) return false;
		const dot = rest.lastIndexOf(".");
		if (dot <= 0) return false;
		const ext = rest.slice(dot).toLowerCase();
		if (!(SITE_PAGE_SOURCE_EXTENSIONS as readonly string[]).includes(ext)) {
			return false;
		}
		return rest.slice(0, dot).toLowerCase() === "index";
	}
	return false;
}

/** Removes one page's own file from the site's workspace. The removal commits
 * like every other page write and publishes nothing: the live site keeps serving
 * the old page until the owner publishes again. */
export async function deleteSitePage(
	projectId: string,
	siteId: string,
	file: string,
): Promise<SitePageDeletion> {
	const { data } = await apiClient.instance.delete<
		SuccessEnvelope<SitePageDeletion>
	>(`/projects/${projectId}/sites/${siteId}/pages`, {
		params: { file },
	});
	return data.data;
}

export const sitePageSourceQueryOptions = (
	projectId: string,
	siteId: string,
	file: string,
) =>
	queryOptions({
		queryKey: [
			...sitesKey(projectId),
			siteId,
			"pages",
			"source",
			file,
		] as const,
		queryFn: () => getSitePageSource(projectId, siteId, file),
		// The file changes only when someone writes it — the studio's own saves
		// and the page's invalidation keep the cache fresh — so a short window
		// keeps a page switch cheap without hiding a fresh edit.
		staleTime: 30_000,
	});

export const sitePagesQueryOptions = (projectId: string, siteId: string) =>
	queryOptions({
		queryKey: [...sitesKey(projectId), siteId, "pages"] as const,
		queryFn: () => listSitePages(projectId, siteId),
		// The inventory is a walk inside the environment — seconds of latency
		// for an answer that changes only when someone changes a page, and the
		// panel invalidates it after its own write.
		staleTime: 30_000,
		placeholderData: (previous) => previous,
	});

// entryStem is the file name without its directory and its extension — the kit
// stores a 'pages' record as src/content/pages/<stem>.json, so the stem is what
// names the entry.
function entryStem(path: string): string {
	return (path ?? "")
		.replace(/^.*\//, "")
		.replace(/\.[a-z0-9]+$/i, "")
		.toLowerCase();
}

/** The picture folder one inventoried page owns: the entry's file stem, with
 * 'index' and 'home' both naming the site's root page, and the route spelling
 * itself when the record is a custom .astro page. */
export function imagePageForSitePage(page: SitePage): string {
	const stem = entryStem(page.entry || page.file);
	if (stem === "index" || stem === "home") return "home";
	if (stem !== "") return siteImagePageFromRoute(stem);
	const route = (page.route ?? "").replace(/^\/+|\/+$/g, "");
	return route === "" ? "home" : siteImagePageFromRoute(route);
}

/** The picture folder of the 'pages' entry the editor has open — the same stem
 * rule, so a field and the library panel name one folder the same way. */
export function imagePageForEntry(entryPath: string): string {
	const stem = entryStem(entryPath);
	if (stem === "") return "";
	return stem === "index" || stem === "home"
		? "home"
		: siteImagePageFromRoute(stem);
}

// ── Kit manifest (studio stage 3) ─────────────────────────────────────────────

// The kit's editable-field contract, written next to the components as
// src/paca-kit/kit.manifest.json and read back through the API. Keyed by the
// same path the preview marks with data-paca-field
// ("pages/home/hero.title", "site/site/name"), so a click in the iframe is one
// map lookup away from a label and an editor kind.
export type KitFieldKind = "text" | "multiline" | "image" | "list";

export interface KitFieldSpec {
	kind: string;
	label?: Record<string, string>;
	required?: boolean;
}

export interface KitManifest {
	version: number;
	fields: Record<string, KitFieldSpec>;
}

/** The site kit's field contract. A site whose kit carries no manifest answers an
 * empty set — never an error — and the editor falls back to the field paths. */
export async function getKitManifest(
	projectId: string,
	siteId: string,
): Promise<KitManifest> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<KitManifest>>(
		`/projects/${projectId}/sites/${siteId}/kit/manifest`,
	);
	const fields = data.data?.fields;
	return {
		version: data.data?.version ?? 0,
		fields: fields && typeof fields === "object" ? fields : {},
	};
}

// The manifest changes only when the kit is re-applied, which is rarer than any
// of the panel's other reads, and the studio needs it before the first click
// rather than on it — so it is cached like the page inventory and refreshed when
// a turn settles or a kit apply lands.
export const kitManifestQueryOptions = (projectId: string, siteId: string) =>
	queryOptions({
		queryKey: [...sitesKey(projectId), siteId, "kit", "manifest"] as const,
		queryFn: () => getKitManifest(projectId, siteId),
		staleTime: 60_000,
		placeholderData: (previous) => previous,
	});

/** One field's display name: the manifest's label for the language, then its
 * English, then the path itself — which always reads as an address. */
export function kitFieldLabel(
	manifest: KitManifest | undefined,
	field: string,
	locale: string,
): string {
	const label = manifest?.fields?.[field]?.label;
	if (label) {
		const base = locale.split(/[-_]/)[0] ?? locale;
		const exact = label[locale]?.trim();
		if (exact) return exact;
		const shortened = label[base]?.trim();
		if (shortened) return shortened;
		const english = label.en?.trim();
		if (english) return english;
	}
	return field;
}

// ── Query options ─────────────────────────────────────────────────────────────

// The "sites" key prefix is what project-event-rules.ts's site rule
// invalidates on site.* events, so the list and every per-site query hang
// under it.
export const sitesKey = (projectId: string) =>
	["projects", projectId, "sites"] as const;

export const sitesQueryOptions = (
	projectId: string,
	opts: SiteListOptions = {},
) =>
	queryOptions({
		queryKey: [
			...sitesKey(projectId),
			"list",
			opts.search?.trim() ?? "",
			opts.statuses?.join(",") ?? "",
			opts.page ?? 1,
		] as const,
		queryFn: () => listSites(projectId, opts),
	});

// Kept live via useProjectRealtime's socket-driven invalidation on
// site.* events (the site rule in project-event-rules.ts) rather than a
// fallback poll while a site is provisioning — same posture as every
// other socket-covered query in this app.
export const siteQueryOptions = (projectId: string, siteId: string) =>
	queryOptions({
		queryKey: [...sitesKey(projectId), siteId] as const,
		queryFn: () => getSite(projectId, siteId),
		// A site is created in "creating" and provisioned off the request path.
		// The realtime channel is the fast path; this is the fallback that keeps
		// the card moving when an event is missed (a reconnect, a closed socket).
		refetchInterval: (query) => {
			const status = query.state.data?.status;
			return status === "creating" || status === "provisioning" ? 3000 : false;
		},
	});

export const SITE_STATUS_COLORS: Record<SiteStatus, string> = {
	creating: "text-amber-500",
	provisioning: "text-amber-500",
	ready: "text-emerald-500",
	error: "text-destructive",
};

// ── Wizard helpers ────────────────────────────────────────────────────────────

// The slug shape the service validates (1-63 lowercase letters, digits and
// single dashes) — derived from the name as the user types it in the
// wizard, editable before submit.
export const SITE_SLUG_PATTERN = /^[a-z0-9]+(-[a-z0-9]+)*$/;

// A slug is the leftmost label of the address the site is served on, so its
// length is DNS's limit rather than a style choice; a site's name has the
// ceiling the DTO enforces.
export const SITE_SLUG_MAX_LENGTH = 63;
export const SITE_NAME_MAX_LENGTH = 100;

export function isValidSiteSlug(slug: string): boolean {
	return (
		slug.length > 0 &&
		slug.length <= SITE_SLUG_MAX_LENGTH &&
		SITE_SLUG_PATTERN.test(slug)
	);
}

// Host labels the deployment answers on itself. The service owns this list
// (reservedSiteSlugs in service/site/site_service.go) and rejects a site that
// would shadow one; carrying it here is only so the dialog says so while the
// user is still typing.
export const RESERVED_SITE_SLUGS: ReadonlySet<string> = new Set([
	"www",
	"apex",
	"api",
	"admin",
	"auth",
	"sso",
	"oidc",
	"login",
	"mail",
	"smtp",
	"imap",
	"pop",
	"mx",
	"dmarc",
	"gateway",
	"ws",
	"wss",
	"livekit",
	"rtc",
	"storage",
	"rustfs",
	"minio",
	"s3",
	"files",
	"kb",
	"db",
	"pg",
	"postgres",
	"redis",
	"valkey",
	"git",
	"registry",
	"internal",
	"intranet",
	"status",
	"healthz",
	"plugins",
	"plugins-mcp",
	"plugins-skills",
	"agent-bridge",
]);

export function isReservedSiteSlug(slug: string): boolean {
	return RESERVED_SITE_SLUGS.has(slug.toLowerCase());
}

// Cyrillic is the common case here, and a hostname cannot carry it: folding
// «Маркетинг» to "marketing" beats handing the user an empty field to retype.
// Signs that carry no sound (ъ, ь) drop out; everything outside the table stays
// for the normalization below to discard.
const CYRILLIC_TRANSLIT: Record<string, string> = {
	а: "a",
	б: "b",
	в: "v",
	г: "g",
	д: "d",
	е: "e",
	ё: "yo",
	ж: "zh",
	з: "z",
	и: "i",
	й: "y",
	і: "i",
	ї: "yi",
	є: "ye",
	к: "k",
	л: "l",
	м: "m",
	н: "n",
	о: "o",
	п: "p",
	р: "r",
	с: "s",
	т: "t",
	у: "u",
	ф: "f",
	х: "h",
	ц: "ts",
	ч: "ch",
	ш: "sh",
	щ: "sch",
	ъ: "",
	ы: "y",
	ь: "",
	э: "e",
	ю: "yu",
	я: "ya",
};

export function slugifySiteName(name: string): string {
	const folded = Array.from(name.toLowerCase())
		.map((ch) => CYRILLIC_TRANSLIT[ch] ?? ch)
		.join("");
	return folded
		.normalize("NFKD")
		.replace(/[\u0300-\u036f]/g, "")
		.replace(/[^a-z0-9]+/g, "-")
		.replace(/^-+|-+$/g, "")
		.slice(0, SITE_SLUG_MAX_LENGTH)
		.replace(/-+$/g, "");
}

// A copy's default slug: the source's with a "-copy" tail. The tail loses to
// the label's ceiling, never the other way round — the 409 the service answers
// when even this is taken leaves the dialog open for the user to rename.
export function duplicateSlug(sourceSlug: string): string {
	const suffix = "-copy";
	const base = sourceSlug
		.slice(0, SITE_SLUG_MAX_LENGTH - suffix.length)
		.replace(/-+$/g, "");
	return `${base}${suffix}`;
}

// The schema dump reports entry_paths project-relative ("src/content/posts/
// intro.md") while the entry read/write endpoints take a path relative to the
// collection — the shape the editor's «New entry» dialog asks for too. Picking
// a listed entry trims the prefix here; unsent, the API would prepend its own
// and the write would land in src/content/<collection>/src/content/<collection>/.
export function collectionRelativeEntry(
	path: string,
	collection: string,
): string {
	const prefix = `src/content/${collection}/`;
	return path.startsWith(prefix) ? path.slice(prefix.length) : path;
}
