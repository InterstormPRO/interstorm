import { queryOptions } from "@tanstack/react-query";
import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";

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
	// Names the automation webhook trigger node that receives this site's
	// form submissions (leads); null until the leads slice wires it.
	ingest_node_id: string | null;
	error_message: string | null;
	created_by: string | null;
	created_at: string;
	updated_at: string;
}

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
	},
): Promise<Site> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<Site>>(
		`/projects/${projectId}/sites`,
		payload,
	);
	return data.data;
}

// updateSite patches the name and the Git repository link. repository_id
// keeps three distinct shapes: omitted (unchanged), null (unlink) and a
// uuid (link) — the same double-pointer contract UpdateSiteRequest has on
// the Go side.
export async function updateSite(
	projectId: string,
	siteId: string,
	payload: {
		name?: string;
		repository_id?: string | null;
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
	});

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
		enabled: path.length > 0,
	});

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

export function slugifySiteName(name: string): string {
	return name
		.toLowerCase()
		.normalize("NFKD")
		.replace(/[\u0300-\u036f]/g, "")
		.replace(/[^a-z0-9]+/g, "-")
		.replace(/^-+|-+$/g, "")
		.slice(0, 63)
		.replace(/-+$/g, "");
}
