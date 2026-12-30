import type {
	CompleteSprintInput,
	CreateDocumentInput,
	CreateProjectInput,
	CreateSiteInput,
	CreateSprintInput,
	CreateTaskInput,
	CrossAccessRoster,
	CrossAccessRosterMember,
	CrossAccessRosterStatus,
	CrossAccessRosterTaskType,
	CrossAccessTarget,
	CrossAccessTargets,
	Document,
	DuplicateSiteInput,
	GitCredential,
	GitRepository,
	InterstormConfig,
	Project,
	Site,
	SiteContentCollection,
	SiteContentEntry,
	SiteForm,
	SiteFormDestinationKind,
	SiteFormDestinationOption,
	SiteFormField,
	SiteFormInput,
	SiteImage,
	SiteKitResult,
	SitePage,
	SitePageInput,
	Sprint,
	SuccessEnvelope,
	Task,
	UpdateDocumentInput,
	UpdateProjectInput,
	UpdateSprintInput,
	UpdateTaskInput,
} from "../types/index.js";
import { formatApiRequestError, markdownToBlocknote } from "../utils/index.js";
import { jsonApiHeaders } from "./headers.js";
import {
	LIST_PAGE_SIZE,
	type Page,
	type PageOptions,
	toPage,
	withPaging,
} from "./paginate.js";

/**
 * Interstorm PRO API client for interacting with the Interstorm PRO backend.
 * Handles authentication, HTTP requests, and format conversions.
 */
export class InterstormAPIClient {
	private config: InterstormConfig;

	constructor(config: InterstormConfig) {
		this.config = config;
	}

	/**
	 * Makes an HTTP request to the Interstorm PRO API.
	 * Handles SuccessEnvelope wrapper by extracting data.data.
	 * @param method - HTTP method
	 * @param path - API path
	 * @param body - Request body (optional)
	 * @returns Response data (extracted from SuccessEnvelope)
	 */
	private async request(
		method: string,
		path: string,
		body?: any,
	): Promise<any> {
		const url = `${this.config.baseURL}${path}`;
		const headers = jsonApiHeaders(this.config);

		const options: RequestInit = {
			method,
			headers,
		};

		if (body) {
			options.body = JSON.stringify(body);
		}

		const response = await fetch(url, options);

		if (!response.ok) {
			const errorText = await response.text();
			throw new Error(
				formatApiRequestError(response.status, response.statusText, errorText),
			);
		}

		if (response.status === 204) {
			return undefined;
		}

		const jsonResponse = await response.json();

		// Handle SuccessEnvelope wrapper
		if (
			jsonResponse &&
			typeof jsonResponse === "object" &&
			"success" in jsonResponse
		) {
			const envelope = jsonResponse as SuccessEnvelope<any>;
			if (envelope.success) {
				return envelope.data;
			}
		}

		// Fallback for responses not wrapped in SuccessEnvelope
		return jsonResponse;
	}

	private async get(path: string): Promise<any> {
		return this.request("GET", path);
	}

	private async post(path: string, body: any): Promise<any> {
		return this.request("POST", path, body);
	}

	private async patch(path: string, body: any): Promise<any> {
		return this.request("PATCH", path, body);
	}

	private async put(path: string, body: any): Promise<any> {
		return this.request("PUT", path, body);
	}

	private async delete(path: string): Promise<any> {
		return this.request("DELETE", path);
	}

	// ==================== Project Methods ====================

	/** One page of the projects the caller can access. Projects page by
	 *  number, so the cursor here is the next page number. */
	async listProjects(opts: PageOptions = {}): Promise<Page<Project>> {
		const pageSize = opts.pageSize ?? LIST_PAGE_SIZE;
		const pageNumber = Math.max(
			1,
			Number.parseInt(opts.cursor ?? "1", 10) || 1,
		);
		const response = await this.get(
			`/api/v1/projects?page=${pageNumber}&page_size=${pageSize}`,
		);
		if (Array.isArray(response)) return { items: response, nextCursor: null };
		const items: Project[] =
			response.items || response.projects || response.data || [];
		const total =
			typeof response.total === "number" ? response.total : undefined;
		const more = total !== undefined && pageNumber * pageSize < total;
		return {
			items,
			nextCursor: more ? String(pageNumber + 1) : null,
			...(total !== undefined ? { total } : {}),
		};
	}

	async getProject(projectId: string): Promise<Project> {
		return this.get(`/api/v1/projects/${projectId}`);
	}

	async createProject(input: CreateProjectInput): Promise<Project> {
		return this.post("/api/v1/projects", input);
	}

	async updateProject(
		projectId: string,
		input: UpdateProjectInput,
	): Promise<Project> {
		return this.patch(`/api/v1/projects/${projectId}`, input);
	}

	async deleteProject(projectId: string): Promise<void> {
		await this.delete(`/api/v1/projects/${projectId}`);
	}

	/** The projects this one may work with across its own borders, and whether
	 *  the allow-list binds it at all (only a site project is constrained).
	 *  Readable with plain projects:read — it is the list a writing surface
	 *  offers as choices, not the super-admin's edit view. */
	async getCrossAccessTargets(
		projectId: string,
	): Promise<CrossAccessTargets> {
		const response = await this.get(
			`/api/v1/projects/${projectId}/cross-access/targets`,
		);
		const targets: CrossAccessTarget[] = Array.isArray(response?.targets)
			? response.targets
			: [];
		return {
			constrained: response?.constrained === true,
			targets: targets.map((t) => ({
				project_id: String(t.project_id),
				name: t.name ?? "",
				op: t.op ?? "",
			})),
		};
	}

	/** The roster behind a cross-project grant: the members (principal id and
	 *  display name — never email), task types and statuses of the target
	 *  project. Only a site project holding the grant may read it; every other
	 *  caller gets a 403 from the API. */
	async getCrossAccessRoster(
		projectId: string,
		targetProjectId: string,
	): Promise<CrossAccessRoster> {
		const response = await this.get(
			`/api/v1/projects/${projectId}/cross-access/targets/${targetProjectId}/roster`,
		);
		const members: CrossAccessRosterMember[] = Array.isArray(
			response?.members,
		)
			? response.members
			: [];
		const taskTypes: CrossAccessRosterTaskType[] = Array.isArray(
			response?.task_types,
		)
			? response.task_types
			: [];
		const statuses: CrossAccessRosterStatus[] = Array.isArray(
			response?.statuses,
		)
			? response.statuses
			: [];
		return {
			project_id: String(response?.project_id ?? targetProjectId),
			name: response?.name ?? "",
			members: members.map((m) => ({
				member_id: String(m.member_id),
				principal_id: String(m.principal_id),
				member_type: m.member_type ?? "",
				name: m.name ?? "",
				...(m.username ? { username: m.username } : {}),
			})),
			task_types: taskTypes.map((t) => ({
				id: String(t.id),
				name: t.name ?? "",
				is_system: t.is_system === true,
				is_default: t.is_default === true,
			})),
			statuses: statuses.map((s) => ({
				id: String(s.id),
				name: s.name ?? "",
				category: s.category ?? "",
				is_default: s.is_default === true,
			})),
		};
	}

	// ==================== Site Methods ====================
	// The project's Astro sites (the Sites section). Reading is what makes the
	// section visible to an agent at all — every write below is addressed by a
	// site id, and without a list the agent can only be handed one by a human.
	// Creation is the single path both the UI wizard and agents funnel through
	// (services/api site handler): it scaffolds the chosen starter into a
	// static environment, links a Git repository when one is given and opens a
	// preview once the site reaches status "ready".

	// The sites list pages by number (page/page_size/total_count) rather than
	// by cursor, so the cursor this client exposes is the next page number —
	// same shape listProjects uses.
	async listSites(
		projectId: string,
		opts: PageOptions & { search?: string; statuses?: string[] } = {},
	): Promise<Page<Site>> {
		const pageSize = opts.pageSize ?? LIST_PAGE_SIZE;
		const pageNumber = Math.max(
			1,
			Number.parseInt(opts.cursor ?? "1", 10) || 1,
		);
		const params = new URLSearchParams({
			page: String(pageNumber),
			page_size: String(pageSize),
		});
		if (opts.search) params.set("search", opts.search);
		if (opts.statuses?.length) params.set("statuses", opts.statuses.join(","));
		const response = await this.get(
			`/api/v1/projects/${projectId}/sites?${params.toString()}`,
		);
		const items: Site[] =
			response?.items ?? (Array.isArray(response) ? response : []);
		const total =
			typeof response?.total_count === "number"
				? response.total_count
				: undefined;
		const more = total !== undefined && pageNumber * pageSize < total;
		return {
			items,
			nextCursor: more ? String(pageNumber + 1) : null,
			...(total !== undefined ? { total } : {}),
		};
	}

	async getSite(projectId: string, siteId: string): Promise<Site> {
		return this.get(`/api/v1/projects/${projectId}/sites/${siteId}`);
	}

	async createSite(input: CreateSiteInput): Promise<Site> {
		const body: any = {
			name: input.name,
			slug: input.slug,
		};
		if (input.starter !== undefined) body.starter = input.starter;
		if (input.repository_id !== undefined)
			body.repository_id = input.repository_id;
		return this.post(`/api/v1/projects/${input.project_id}/sites`, body);
	}

	// Copying a site (growth-plan slice L, decision 12): the server creates a
	// new site row with its own environment and queues the workspace copy on
	// the provisioning worker, so the reply is a site that is still creating.
	async duplicateSite(input: DuplicateSiteInput): Promise<Site> {
		const body: any = { name: input.name, slug: input.slug };
		if (input.repository_id !== undefined)
			body.repository_id = input.repository_id;
		return this.post(
			`/api/v1/projects/${input.project_id}/sites/${input.site_id}/duplicate`,
			body,
		);
	}

	// Landing an agent's edits: the server commits the environment's working
	// tree into the site's OWN git history, which needs no repository, and only
	// then pushes it to the linked repository as a mirror when there is one.
	// A mirror failure is reported through `pushed` and never loses the commit.
	async commitSiteWorkspace(
		projectId: string,
		siteId: string,
		message?: string,
	): Promise<{ committed: boolean; sha: string; pushed: boolean }> {
		return this.post(`/api/v1/projects/${projectId}/sites/${siteId}/commit`, {
			message: message ?? "",
		});
	}

	// Installing the site kit: the shared chrome every site builds pages on.
	// Idempotent on the server — product-owned files are rewritten, the
	// owner's content and pages are left alone — and the write lands on the
	// site's repository through the same auto-commit the branding pass uses.
	async applySiteKit(
		projectId: string,
		siteId: string,
	): Promise<SiteKitResult> {
		return this.post(
			`/api/v1/projects/${projectId}/sites/${siteId}/kit/apply`,
			{},
		);
	}

	// Draws a picture into the site's public/images library through the
	// admin-managed image provider.
	async generateSiteImage(
		projectId: string,
		siteId: string,
		input: { prompt: string; name?: string; size?: string },
	): Promise<SiteImage> {
		const body: any = { prompt: input.prompt };
		if (input.name !== undefined) body.name = input.name;
		if (input.size !== undefined) body.size = input.size;
		return this.post(
			`/api/v1/projects/${projectId}/sites/${siteId}/images/generate`,
			body,
		);
	}

	// The CMS content pipeline (slice B): the schema dump behind the editor's
	// forms and the entry read/write. The dump is cached server-side and
	// refreshed on the read path when it goes stale, so an entry an agent
	// wrote by hand still shows up. `path` is collection-relative here
	// ("posts/intro.md"), while the dump reports project-relative paths.
	async listSiteCollections(
		projectId: string,
		siteId: string,
	): Promise<{ collections: SiteContentCollection[]; dumped_at?: string }> {
		return this.get(
			`/api/v1/projects/${projectId}/sites/${siteId}/content/collections`,
		);
	}

	async getSiteEntry(
		projectId: string,
		siteId: string,
		collection: string,
		path: string,
	): Promise<SiteContentEntry> {
		return this.get(
			`/api/v1/projects/${projectId}/sites/${siteId}/content/${encodeURIComponent(collection)}/entry?path=${encodeURIComponent(path)}`,
		);
	}

	async saveSiteEntry(
		projectId: string,
		siteId: string,
		collection: string,
		path: string,
		data: Record<string, unknown>,
	): Promise<SiteContentEntry> {
		return this.put(
			`/api/v1/projects/${projectId}/sites/${siteId}/content/${encodeURIComponent(collection)}/entry?path=${encodeURIComponent(path)}`,
			{ path, data },
		);
	}

	// The site's named lead forms (migration 000152): each one owns its own
	// fields, webhook node, credential and destination, and the /leads routes
	// stay as the legacy shape over the site's "main" form. Every write also
	// rewrites src/paca-kit/forms.json and commits it, so a page's LeadForm
	// picks the change up on the next build. The API's token field is dropped
	// on the way out — an agent has no use for a credential it must not echo.
	async listSiteForms(projectId: string, siteId: string): Promise<SiteForm[]> {
		const response = await this.get(
			`/api/v1/projects/${projectId}/sites/${siteId}/forms`,
		);
		const items: SiteForm[] = response?.items ?? [];
		return items.map(dropSiteFormToken);
	}

	async createSiteForm(
		projectId: string,
		siteId: string,
		input: SiteFormInput,
	): Promise<SiteForm> {
		return dropSiteFormToken(
			await this.post(
				`/api/v1/projects/${projectId}/sites/${siteId}/forms`,
				toSiteFormBody(input),
			),
		);
	}

	// The slug is immutable, so a PATCH carries it only to check it: one that
	// names a different slug is refused rather than ignored, because a page
	// already renders the old one.
	async updateSiteForm(
		projectId: string,
		siteId: string,
		formId: string,
		input: SiteFormInput,
	): Promise<SiteForm> {
		return dropSiteFormToken(
			await this.patch(
				`/api/v1/projects/${projectId}/sites/${siteId}/forms/${formId}`,
				toSiteFormBody(input),
			),
		);
	}

	// Points the form at where its submissions go. kind "lead_task" routes a
	// task (project/tags/assignee); kind "automation" names one of the
	// project's automations, and nodeId null lets the service create its
	// webhook node.
	async setSiteFormDestination(
		projectId: string,
		siteId: string,
		formId: string,
		input: {
			kind: SiteFormDestinationKind;
			projectId?: string | null;
			tags?: string[];
			assigneeId?: string | null;
			taskTypeId?: string | null;
			dueDays?: number | null;
			notifyEmails?: string[];
			automationId?: string | null;
			nodeId?: string | null;
		},
	): Promise<SiteForm> {
		const body: Record<string, any> = { kind: input.kind };
		if (input.kind === "lead_task") {
			body.project_id = input.projectId ?? null;
			body.tags = input.tags ?? null;
			body.assignee_id = input.assigneeId ?? null;
			body.task_type_id = input.taskTypeId ?? null;
			body.due_days = input.dueDays ?? null;
			body.notify_emails = input.notifyEmails ?? [];
		} else {
			body.automation_id = input.automationId ?? null;
			body.node_id = input.nodeId ?? null;
		}
		return dropSiteFormToken(
			await this.put(
				`/api/v1/projects/${projectId}/sites/${siteId}/forms/${formId}/destination`,
				body,
			),
		);
	}

	// The destination picker's candidates: the project's automations and the
	// webhook nodes each one already has.
	async listSiteFormDestinations(
		projectId: string,
		siteId: string,
	): Promise<SiteFormDestinationOption[]> {
		const response = await this.get(
			`/api/v1/projects/${projectId}/sites/${siteId}/forms/destinations`,
		);
		return response?.items ?? [];
	}

	// The site's pages (slice 3): the inventory is a live walk inside the site's
	// environment over both halves of the route table — the kit's 'pages'
	// collection entries, which the studio edits inline, and the .astro files
	// under src/pages the kit does not own. A create lands a collection entry,
	// and a route the workspace already answers is refused.
	async listSitePages(projectId: string, siteId: string): Promise<SitePage[]> {
		const response = await this.get(
			`/api/v1/projects/${projectId}/sites/${siteId}/pages`,
		);
		return response?.items ?? [];
	}

	async createSitePage(
		projectId: string,
		siteId: string,
		input: SitePageInput,
	): Promise<SitePage> {
		return this.post(`/api/v1/projects/${projectId}/sites/${siteId}/pages`, {
			route: input.route,
			title: input.title,
			description: input.description ?? "",
			template: input.template ?? "page",
			add_to_menu: input.addToMenu ?? false,
		});
	}

	// ==================== Task Methods ====================

	async listTasks(
		projectId: string,
		options: {
			sprintId?: string | null;
			statusId?: string;
			assigneeId?: string;
			taskTypeIds?: string[];
			parentTaskId?: string;
			search?: string;
			searchContent?: boolean;
			pageSize?: number;
			cursor?: string;
		} = {},
	): Promise<{
		items: Task[];
		nextCursor?: string | null;
		total?: number;
	}> {
		const params: string[] = [];
		if (options.pageSize !== undefined)
			params.push(`page_size=${options.pageSize}`);
		if (options.cursor)
			params.push(`cursor=${encodeURIComponent(options.cursor)}`);
		if (options.sprintId !== undefined)
			params.push(`sprint_id=${options.sprintId}`);
		if (options.statusId !== undefined)
			params.push(`status_id=${options.statusId}`);
		if (options.assigneeId !== undefined)
			params.push(`assignee_id=${options.assigneeId}`);
		if (options.taskTypeIds && options.taskTypeIds.length > 0)
			params.push(`task_type_ids=${options.taskTypeIds.join(",")}`);
		if (options.parentTaskId !== undefined)
			params.push(`parent_task_id=${options.parentTaskId}`);
		if (options.search) {
			params.push(`search=${encodeURIComponent(options.search)}`);
			if (options.searchContent) params.push("search_content=true");
		}

		const queryString = params.length > 0 ? `?${params.join("&")}` : "";
		const response = await this.get(
			`/api/v1/projects/${projectId}/tasks${queryString}`,
		);
		if (Array.isArray(response)) {
			return { items: response, nextCursor: null };
		}
		const total = response.total_count ?? response.total;
		return {
			items: response.items || response.tasks || response.data || [],
			nextCursor: response.next_cursor ?? null,
			...(typeof total === "number" ? { total } : {}),
		};
	}

	async getTask(projectId: string, taskId: string): Promise<Task> {
		return this.get(`/api/v1/projects/${projectId}/tasks/${taskId}`);
	}

	async getTaskByNumber(projectId: string, taskNumber: number): Promise<Task> {
		return this.get(
			`/api/v1/projects/${projectId}/tasks/by-number/${taskNumber}`,
		);
	}

	async createTask(input: CreateTaskInput): Promise<Task> {
		const descriptionBlocks = input.description
			? markdownToBlocknote(input.description)
			: null;

		const body: any = {
			project_id: input.project_id,
			title: input.title,
			description: descriptionBlocks,
		};

		if (input.status_id !== undefined) body.status_id = input.status_id;
		if (input.task_type_id !== undefined)
			body.task_type_id = input.task_type_id;
		if (input.sprint_id !== undefined) body.sprint_id = input.sprint_id;
		if (input.assignee_id !== undefined)
			body.assignee_ids = input.assignee_id ? [input.assignee_id] : [];
		if (input.parent_task_id !== undefined)
			body.parent_task_id = input.parent_task_id;
		if (input.importance !== undefined) body.importance = input.importance;
		if (input.story_points !== undefined)
			body.story_points = input.story_points;
		if (input.tags) body.tags = input.tags;
		if (input.start_date !== undefined) body.start_date = input.start_date;
		if (input.due_date !== undefined) body.due_date = input.due_date;

		return this.post(`/api/v1/projects/${input.project_id}/tasks`, body);
	}

	async updateTask(
		projectId: string,
		taskId: string,
		input: UpdateTaskInput,
	): Promise<Task> {
		const body: any = {};

		if (input.title !== undefined) body.title = input.title;
		if (input.description !== undefined) {
			body.description = input.description
				? markdownToBlocknote(input.description)
				: null;
		}
		if (input.status_id !== undefined) body.status_id = input.status_id;
		if (input.task_type_id !== undefined)
			body.task_type_id = input.task_type_id;
		if (input.sprint_id !== undefined) body.sprint_id = input.sprint_id;
		if (input.assignee_id !== undefined)
			body.assignee_ids = input.assignee_id ? [input.assignee_id] : [];
		if (input.reporter_id !== undefined) body.reporter_id = input.reporter_id;
		if (input.parent_task_id !== undefined)
			body.parent_task_id = input.parent_task_id;
		if (input.importance !== undefined) body.importance = input.importance;
		if (input.story_points !== undefined)
			body.story_points = input.story_points;
		if (input.tags !== undefined) body.tags = input.tags;
		if (input.start_date !== undefined) body.start_date = input.start_date;
		if (input.due_date !== undefined) body.due_date = input.due_date;
		if (input.custom_fields !== undefined)
			body.custom_fields = input.custom_fields;

		return this.patch(`/api/v1/projects/${projectId}/tasks/${taskId}`, body);
	}

	async deleteTask(projectId: string, taskId: string): Promise<void> {
		await this.delete(`/api/v1/projects/${projectId}/tasks/${taskId}`);
	}

	// ==================== Sprint Methods ====================

	async listSprints(
		projectId: string,
		opts: PageOptions & { status?: string; search?: string } = {},
	): Promise<Page<Sprint>> {
		const filters = new URLSearchParams();
		if (opts.status) filters.set("status", opts.status);
		if (opts.search) filters.set("search", opts.search);
		const qs = filters.toString();
		return toPage<Sprint>(
			await this.get(
				withPaging(
					`/api/v1/projects/${projectId}/sprints${qs ? `?${qs}` : ""}`,
					opts,
				),
			),
		);
	}

	async getSprint(projectId: string, sprintId: string): Promise<Sprint> {
		return this.get(`/api/v1/projects/${projectId}/sprints/${sprintId}`);
	}

	async createSprint(input: CreateSprintInput): Promise<Sprint> {
		const body: any = {
			project_id: input.project_id,
			name: input.name,
		};

		if (input.start_date !== undefined) body.start_date = input.start_date;
		if (input.end_date !== undefined) body.end_date = input.end_date;
		if (input.goal !== undefined) body.goal = input.goal;
		if (input.status !== undefined) body.status = input.status;

		return this.post(`/api/v1/projects/${input.project_id}/sprints`, body);
	}

	async updateSprint(
		projectId: string,
		sprintId: string,
		input: UpdateSprintInput,
	): Promise<Sprint> {
		const body: any = {};
		if (input.name !== undefined) body.name = input.name;
		if (input.start_date !== undefined) body.start_date = input.start_date;
		if (input.end_date !== undefined) body.end_date = input.end_date;
		if (input.goal !== undefined) body.goal = input.goal;
		if (input.status !== undefined) body.status = input.status;

		return this.patch(
			`/api/v1/projects/${projectId}/sprints/${sprintId}`,
			body,
		);
	}

	async deleteSprint(projectId: string, sprintId: string): Promise<void> {
		await this.delete(`/api/v1/projects/${projectId}/sprints/${sprintId}`);
	}

	async completeSprint(
		projectId: string,
		sprintId: string,
		input: CompleteSprintInput = {},
	): Promise<Sprint> {
		return this.post(
			`/api/v1/projects/${projectId}/sprints/${sprintId}/complete`,
			input,
		);
	}

	// ==================== Document Methods ====================

	/** One page of documents; `folderId` narrows to one folder ("null" for
	 *  the top level), `title` to an exact, case-insensitive title. */
	async listDocuments(
		projectId: string,
		opts: PageOptions & { folderId?: string; title?: string } = {},
	): Promise<Page<Document>> {
		const filters = new URLSearchParams();
		if (opts.folderId) filters.set("folder_id", opts.folderId);
		if (opts.title) filters.set("title", opts.title);
		const qs = filters.toString();
		return toPage<Document>(
			await this.get(
				withPaging(
					`/api/v1/projects/${projectId}/docs${qs ? `?${qs}` : ""}`,
					opts,
				),
			),
		);
	}

	async getDocument(projectId: string, docId: string): Promise<Document> {
		return this.get(`/api/v1/projects/${projectId}/docs/${docId}`);
	}

	async createDocument(input: CreateDocumentInput): Promise<Document> {
		const contentBlocks = input.content
			? markdownToBlocknote(input.content)
			: null;

		const body: any = {
			project_id: input.project_id,
			title: input.title,
			content: contentBlocks,
		};

		if (input.folder_id !== undefined) body.folder_id = input.folder_id;
		if (input.position !== undefined) body.position = input.position;

		return this.post(`/api/v1/projects/${input.project_id}/docs`, body);
	}

	async updateDocument(
		projectId: string,
		docId: string,
		input: UpdateDocumentInput,
	): Promise<Document> {
		const body: any = {};

		if (input.title !== undefined) body.title = input.title;
		if (input.content !== undefined) {
			body.content = input.content ? markdownToBlocknote(input.content) : null;
		}
		if (input.folder_id !== undefined) body.folder_id = input.folder_id;
		if (input.position !== undefined) body.position = input.position;

		return this.patch(`/api/v1/projects/${projectId}/docs/${docId}`, body);
	}

	async deleteDocument(projectId: string, docId: string): Promise<void> {
		await this.delete(`/api/v1/projects/${projectId}/docs/${docId}`);
	}

	// ==================== Git Methods ====================
	// Core's platform-neutral Git API (services/api git handler); the provider
	// plugin behind a repository is never called directly.

	async listGitRepositories(projectId: string): Promise<GitRepository[]> {
		const response = await this.get(
			`/api/v1/projects/${projectId}/git/repositories`,
		);
		return Array.isArray(response) ? response : [];
	}

	/**
	 * Calls one of core's per-repository Git endpoints
	 * (`/projects/{id}/git/repositories/{repoId}/…`): change requests, reviews,
	 * comments, issues and CI. Core resolves the provider and the identity.
	 */
	async gitRepo(
		method: "GET" | "POST" | "PATCH" | "PUT",
		projectId: string,
		repoId: string,
		path: string,
		opts: {
			query?: Record<string, string | number | undefined>;
			body?: any;
		} = {},
	): Promise<any> {
		const params = new URLSearchParams();
		for (const [k, v] of Object.entries(opts.query ?? {})) {
			if (v !== undefined && v !== "") params.set(k, String(v));
		}
		const qs = params.toString();
		const url = `/api/v1/projects/${encodeURIComponent(projectId)}/git/repositories/${encodeURIComponent(repoId)}${path}${qs ? `?${qs}` : ""}`;
		return this.request(
			method,
			url,
			method === "GET" ? undefined : (opts.body ?? {}),
		);
	}

	/** Mints a short-lived credential for ONE git command; a write credential needs git:write. */
	async getGitCredential(
		projectId: string,
		repoId: string,
		access: "read" | "write",
	): Promise<GitCredential | undefined> {
		return this.post(
			`/api/v1/projects/${projectId}/git/repositories/${repoId}/credential/${access}`,
			{},
		);
	}
}

/**
 * The webhook credential the forms API carries alongside a form. It is there
 * for the panel, which shows and copies it; a tool answer must never repeat
 * it, so every form read through this client is stripped before it is
 * returned. `has_token` survives — it is the fact an agent needs ("the form
 * has an intake already") without the secret.
 * @param form - The form as the API answered it
 * @returns The same form without the token field
 */
function dropSiteFormToken(form: SiteForm): SiteForm {
	if (!form || typeof form !== "object" || !("token" in form)) return form;
	const { token: _token, ...rest } = form as SiteForm & { token?: string };
	return rest;
}

/**
 * Builds the create/update body from the tool's input. The API's payload is
 * the same shape for both because the slug is immutable, and a field's
 * optional members are only sent when the caller set them — an empty string
 * would otherwise clear a placeholder that was already there.
 * @param input - The form's fields as the tool received them
 * @returns The request body
 */
function toSiteFormBody(input: SiteFormInput): Record<string, any> {
	return {
		slug: input.slug,
		name: input.name,
		fields: (input.fields ?? []).map(toSiteFormFieldBody),
		submit_label: input.submitLabel ?? "",
		success_text: input.successText ?? "",
	};
}

/**
 * Maps one field onto the API's json tags, dropping the members that are not
 * set so an omitted placeholder is left alone rather than blanked.
 * @param field - The field as the tool received it
 * @returns The field in wire shape
 */
function toSiteFormFieldBody(field: SiteFormField): Record<string, any> {
	const body: Record<string, any> = {
		key: field.key,
		label: field.label,
		type: field.type,
	};
	if (field.required) body.required = true;
	if (field.placeholder) body.placeholder = field.placeholder;
	if (field.options?.length) body.options = field.options;
	return body;
}
