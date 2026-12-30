export interface InterstormConfig {
	apiKey: string;
	baseURL: string;
	/**
	 * Base URL used to resolve plugin MCP entry URLs (e.g. relative paths like
	 * `/plugins-mcp/<id>/mcp.js`).  Defaults to `baseURL` when not set.
	 *
	 * In Docker deployments the MCP bundles are served by the gateway (Caddy),
	 * not by the API service, so this should be set to the gateway's internal
	 * URL (e.g. `http://gateway`).
	 */
	gatewayURL?: string;
	/**
	 * The agent this MCP server runs for (selects agent mode). It is not sent
	 * to the API: the agent is identified by the API key (apiKey), which is
	 * the agent's own.
	 */
	agentId?: string;
	/**
	 * Project UUID — required when agentId is provided AND the agent is
	 * project-scoped ("single-project agent mode": every tool call is
	 * pinned to this one project, see server.ts). Left unset for a
	 * global-scope agent (agentId set, no fixed project) or a personal API
	 * key — either runs "unpinned": each tool call may target any project
	 * the caller has permission in, passed explicitly per call.
	 *
	 * A pinned project that is a site widens the pin by its cross-project
	 * allow-list: tool calls may also name one of the projects a super-admin
	 * granted, which is how a site's agent routes leads into another project.
	 */
	projectId?: string;
	/**
	 * UUID of the conversation this MCP server instance is running as part
	 * of — set unconditionally by agent-runner's buildMCPServers
	 * (INTERSTORM_CONVERSATION_ID), unlike projectId. Unset only for a personal API
	 * key running outside any conversation.
	 */
	conversationId?: string;
	/**
	 * Names (e.g. "com.interstorm.github") of the Git provider plugins installed,
	 * forwarded from the agent-runner trigger's repo_plugin_ids field as
	 * INTERSTORM_REPO_PLUGIN_IDS (comma-separated). Only used to decide whether the
	 * Git tools are offered; the tools themselves talk to core. Empty or unset
	 * means no Git provider is installed, in which case the
	 * repo tools (list_repositories/clone_repository/push_branch) are hidden
	 * entirely — see server.ts's tool-listing handler.
	 */
	repoPluginIds?: string[];
}

export interface SuccessEnvelope<T> {
	success: true;
	data: T;
	request_id?: string;
}

export interface ApiErrorEnvelope {
	success: false;
	error_code: string;
	error: string;
	request_id?: string;
}

export type ApiEnvelope<T> = SuccessEnvelope<T> | ApiErrorEnvelope;

// ==================== Project ====================

export interface Project {
	id: string;
	name: string;
	description: string;
	task_id_prefix: string;
	settings: Record<string, unknown>;
	created_by?: string;
	created_at: string;
}

export interface ProjectListResult {
	items: Project[];
	total: number;
	page: number;
	page_size: number;
}

export interface CreateProjectInput {
	name: string;
	description?: string;
	task_id_prefix?: string;
}

export interface UpdateProjectInput {
	name?: string;
	description?: string;
	task_id_prefix?: string;
}

// Cross-project allow-list, as an ordinary member's surface sees it. Mirrors
// CrossAccessTargetsResponse in
// services/api/internal/transport/http/dto/project_dto.go. Only a site project
// is constrained: for any other project `constrained` is false and `targets`
// is empty, which is a statement about the project kind rather than a refusal.
// The list is the *reach*, not a licence — every call named by it is still
// authorized against the target project on its own merits.

export interface CrossAccessTarget {
	project_id: string;
	name: string;
	op: string;
}

export interface CrossAccessTargets {
	constrained: boolean;
	targets: CrossAccessTarget[];
}

// The roster behind a grant, as GET /api/v1/projects/:projectId/cross-access/
// targets/:targetProjectId/roster answers it (CrossAccessRosterResponse in
// project_dto.go). Member emails are deliberately absent.
export interface CrossAccessRosterMember {
	member_id: string;
	/** The account id (user/agent/service account) an assignee field takes. */
	principal_id: string;
	member_type: string;
	name: string;
	username?: string;
}

export interface CrossAccessRosterTaskType {
	id: string;
	name: string;
	is_system: boolean;
	is_default: boolean;
}

export interface CrossAccessRosterStatus {
	id: string;
	name: string;
	category: string;
	is_default: boolean;
}

export interface CrossAccessRoster {
	project_id: string;
	name: string;
	members: CrossAccessRosterMember[];
	task_types: CrossAccessRosterTaskType[];
	statuses: CrossAccessRosterStatus[];
}

// ==================== Site ====================
// The project's Astro sites (the Sites section). Mirrors
// services/api/internal/transport/http/dto/site_dto.go's SiteResponse.

export interface Site {
	id: string;
	project_id: string;
	name: string;
	slug: string;
	starter: string;
	repository_id?: string | null;
	environment_id?: string | null;
	/** creating → provisioning → ready, or error when provisioning failed. */
	status: string;
	/** Where the built site is served: 'interstorm' (the instance host) or
	 *  'external' (a user-managed server through the publish targets). */
	hosting_mode?: string;
	/** The connected custom domain, null until the site is given one. */
	domain?: string | null;
	/** The address the site actually serves on — the instance host or domain. */
	public_url?: string | null;
	/** When true, every push into the site's repository rebuilds and ships. */
	auto_deploy?: boolean;
	/** The site's language set; empty for a single-language site. */
	locales?: string[];
	/** The locale served without a URL prefix; '' until languages are chosen. */
	default_locale?: string;
	/** The site's brand colors and typography. An unset color is absent, so
	 *  an empty set means the starter's own palette is in play. */
	branding?: SiteBranding;
	/** When true, the site offers the auto/light/dark theme switch. */
	themes_enabled?: boolean;
	/** The API path serving the stored favicon's bytes, null until one is set. */
	favicon_url?: string | null;
	ingest_node_id?: string | null;
	error_message?: string | null;
	created_by?: string | null;
	created_at: string;
	updated_at: string;
}

/** One face file of a collected font family (domain/site/branding.go). */
export interface SiteFontFile {
	key: string;
	name: string;
	mime?: string;
	size?: number;
	weight?: number;
	style?: string;
	/** The @font-face unicode-range passthrough; empty covers everything. */
	ranges?: string;
}

/** A font family the site collected — an upload or a Google import. */
export interface SiteFontFamily {
	id: string;
	name: string;
	source: string;
	files?: SiteFontFile[];
}

/** The site's typography: three slot choices plus the collected families. */
export interface SiteFonts {
	body?: string;
	headings?: string;
	mono?: string;
	families?: SiteFontFamily[];
}

/**
 * The site's brand colors, "#rrggbb" hex. A color the owner never chose is
 * absent, which is a real state: the starter's own palette stays in play.
 * Mirrors domain/site/branding.go's SiteBranding.
 */
export interface SiteBranding {
	background?: string;
	surface?: string;
	text?: string;
	brand?: string;
	brand_secondary?: string;
	fonts?: SiteFonts;
}

/**
 * POST /sites/{siteId}/kit/apply's answer (dto.SiteKitResponse).
 *
 * `applied` says the workspace could carry the kit; `installed` is the kit's
 * own read of the tree — true when every product-owned component is there,
 * which a re-apply answers even though it rewrote no byte (`files` is 0).
 * `reason`/`detail` explain an `applied: false`: 'not-ready' while the site
 * still provisions, 'no-workspace' when this deployment wired no environment
 * access, 'workspace-failed' when the workspace refused the write.
 */
export interface SiteKitResult {
	site: Site;
	applied: boolean;
	installed: boolean;
	reason: string;
	detail: string;
	/** Component files this pass changed; 0 on a no-op re-apply. */
	files: number;
	forms: number;
	/** 'wired' | 'already' | 'skipped:no-export' | 'skipped:no-config'. */
	site_collection: string;
}

/**
 * One Astro content collection as the CMS sees it (dto.ContentCollectionResponse):
 * the collection's Zod schema dumped into JSON-Schema form plus its entry
 * paths. `entry_paths` are PROJECT-relative ("src/content/posts/intro.md"),
 * while the entry read and write endpoints take a path relative to the
 * collection — trim the `src/content/<collection>/` prefix before sending one.
 */
export interface SiteContentCollection {
	name: string;
	schema: Record<string, unknown>;
	entry_paths: string[];
}

/** One content entry read live from the site (dto.ContentEntryResponse). */
export interface SiteContentEntry {
	collection: string;
	path: string;
	data: Record<string, unknown>;
}

export interface CreateSiteInput {
	project_id: string;
	name: string;
	slug: string;
	starter?: string;
	repository_id?: string;
}

/**
 * Body of the duplicate action (growth-plan slice L, decision 12). There is
 * no starter: the copy always takes the source site's. `repository_id` is the
 * empty repository the caller created beforehand for the copy, because the
 * Git provider API cannot create repositories.
 */
export interface DuplicateSiteInput {
	project_id: string;
	site_id: string;
	name: string;
	slug: string;
	repository_id?: string;
}

/** One image in the site's public/images library (slice J/CMS). */
export interface SiteImage {
	name: string;
	url: string;
	size: number;
	alt?: string | null;
}

/**
 * The input types a named form's field can take (domain/site's FormField*
 * constants). `select` is the only one that carries options.
 */
export type SiteFormFieldType =
	| "text"
	| "email"
	| "tel"
	| "textarea"
	| "select"
	| "checkbox";

/** One input of a named form (dto.SiteFormFieldResponse). `key` is both the
 *  HTML input's name and the automation event field ({{event.<key>}}). */
export interface SiteFormField {
	key: string;
	label: string;
	type: SiteFormFieldType;
	required?: boolean;
	placeholder?: string;
	options?: string[];
}

/** Where a form's submissions go: a lead task in Paca, or one of the
 *  project's automations through its webhook node. */
export type SiteFormDestinationKind = "lead_task" | "automation";

/**
 * One named lead form: the stored row plus the intake derived from it
 * (dto.SiteFormResponse). `slug` names the form on the page and in
 * forms.json and never changes after creation.
 *
 * The webhook token is deliberately NOT mirrored: the API carries it for the
 * panel, and an agent-facing view leaves it out (the kit's LeadForm holds it
 * at build time), so nothing here can print or hardcode it.
 */
export interface SiteForm {
	id: string;
	site_id: string;
	slug: string;
	name: string;
	fields: SiteFormField[];
	submit_label: string;
	success_text: string;
	destination_kind: SiteFormDestinationKind;
	/** lead_task only: the project the task lands in, null is the site's own. */
	lead_project_id?: string | null;
	lead_tags?: string[] | null;
	lead_assignee_id?: string | null;
	/** lead_task 2.0: task type in the receiving project, null is its default. */
	lead_task_type_id?: string | null;
	/** lead_task 2.0: due date in days after arrival (0 is today), null unset. */
	lead_due_days?: number | null;
	/** lead_task 2.0: explicit e-mail recipients notified per submission. */
	lead_notify_emails?: string[] | null;
	/** The intake pointers, for either kind: the automation owning the webhook
	 *  node and the node itself. Both stay null until a destination exists. */
	automation_id?: string | null;
	node_id?: string | null;
	has_token?: boolean;
	/** The API path the form posts to, empty until a webhook node exists. */
	webhook_path?: string;
	inbox_task_id?: string | null;
	target_project_id?: string;
	created_at: string;
	updated_at: string;
}

/** One webhook node a form could be pointed at (dto.SiteFormWebhookNodeResponse). */
export interface SiteFormWebhookNode {
	node_id: string;
}

/**
 * One automation the destination offers, with the webhook nodes it already
 * has — the answer to "which automation may this form feed". Nodes are read
 * here, never created: a form's own node is made by the destination write.
 */
export interface SiteFormDestinationOption {
	automation_id: string;
	name: string;
	status: string;
	webhook_nodes: SiteFormWebhookNode[];
}

/**
 * The form's own fields, as create_site_form/update_site_form take them
 * (dto.SiteFormRequest). `slug` is required on both because the API checks
 * it on an update too — it never changes one.
 */
export interface SiteFormInput {
	slug: string;
	name: string;
	fields?: SiteFormField[];
	submitLabel?: string;
	successText?: string;
}

// ==================== Site pages ====================
// The route inventory of a site's src/pages (slice 3 of the sites plan).
// Mirrors services/api/internal/domain/site/pages.go and the dto block.

/** How the inventory classifies a route: `template` is a page the kit renders
 *  from a `pages` collection entry, so its text and pictures are fields the
 *  studio edits inline; `custom` is an .astro file someone wrote, where the
 *  text lives in code and only an agent can change it. */
export type SitePageKind = "template" | "custom";

/** The templates create_site_page can start a page from. */
export type SitePageTemplate = "page" | "landing" | "contacts";

/**
 * One inventoried page (dto.SitePageResponse): the route it answers at, the
 * file behind it and what the file says about itself. The dump is live — a
 * page an agent wrote into the workspace appears without a sync step.
 */
export interface SitePage {
	route: string;
	/** The collection entry for a template page, the .astro file for a custom one. */
	file: string;
	kind: SitePageKind;
	/** The `pages` entry id a template page saves to ('home', 'about'); empty
	 *  for a custom page, which has no entry behind it. */
	entry: string;
	/** Whether the studio may click into the page's fields. */
	editable: boolean;
	/** Whether the site settings' menu already links here. */
	in_menu: boolean;
	/** The route's first segment when it names one of the site's languages. */
	locale: string;
	title: string;
	description: string;
	updated_at: string;
	size: number;
}

/**
 * Body of the page-create call (dto.SitePageRequest). `route` is relative
 * ("about", "blog/post"), lands as src/pages/<route>.astro over the site
 * kit's layout, and an existing route is refused rather than overwritten.
 */
export interface SitePageInput {
	route: string;
	title: string;
	description?: string;
	template?: SitePageTemplate;
	addToMenu?: boolean;
}

// ==================== Task ====================

export interface Task {
	id: string;
	project_id: string;
	title: string;
	task_number: number;
	task_type_id?: string | null;
	status_id?: string | null;
	sprint_id?: string | null;
	parent_task_id?: string | null;
	description?: unknown[] | null;
	importance: number;
	story_points?: number | null;
	assignee_ids?: string[];
	reporter_id?: string | null;
	custom_fields: Record<string, unknown>;
	start_date?: string | null;
	due_date?: string | null;
	tags?: string[];
	view_position?: number | null;
	view_group_key?: string | null;
	created_at: string;
	updated_at: string;
}

export interface TaskListResult {
	items: Task[];
	total: number;
	page: number;
	page_size: number;
}

export interface CreateTaskInput {
	project_id: string;
	title: string;
	description?: string;
	status_id?: string | null;
	task_type_id?: string | null;
	sprint_id?: string | null;
	assignee_id?: string | null;
	parent_task_id?: string | null;
	importance?: number;
	story_points?: number | null;
	tags?: string[];
	start_date?: string | null;
	due_date?: string | null;
}

export interface UpdateTaskInput {
	title?: string;
	description?: string;
	status_id?: string | null;
	task_type_id?: string | null;
	sprint_id?: string | null;
	assignee_id?: string | null;
	reporter_id?: string | null;
	parent_task_id?: string | null;
	importance?: number;
	story_points?: number | null;
	tags?: string[];
	start_date?: string | null;
	due_date?: string | null;
	custom_fields?: Record<string, unknown>;
}

// ==================== Sprint ====================

export type SprintStatus = "planned" | "active" | "completed";

export interface Sprint {
	id: string;
	project_id: string;
	name: string;
	start_date?: string | null;
	end_date?: string | null;
	goal?: string | null;
	status: SprintStatus;
	created_at: string;
	updated_at: string;
}

export interface SprintListResult {
	items: Sprint[];
}

export interface CreateSprintInput {
	project_id: string;
	name: string;
	start_date?: string | null;
	end_date?: string | null;
	goal?: string | null;
	status?: SprintStatus;
}

export interface UpdateSprintInput {
	name?: string;
	start_date?: string | null;
	end_date?: string | null;
	goal?: string | null;
	status?: SprintStatus;
}

export interface CompleteSprintInput {
	move_to_sprint_id?: string | null;
}

// ==================== Meetings ====================
// A project meeting, as the meetings REST returns it. Only the fields an agent
// decides with are declared; the recording and protocol pipelines behind them
// are the server's business.

export type MeetingStatus = "scheduled" | "live" | "ended" | "cancelled";
export type MeetingTranscriptionStatus =
	| "pending"
	| "processing"
	| "ready"
	| "failed";

export interface Meeting {
	id: string;
	project_id: string;
	title: string;
	description: string;
	/** RFC3339 instant the meeting is set to start. */
	scheduled_at: string;
	duration_minutes: number;
	/** The task the protocol will be attached to, when there is one. */
	source_task_id?: string | null;
	room_name: string;
	status: MeetingStatus;
	recording_status: string;
	transcription_status: MeetingTranscriptionStatus;
	protocol_generation_status: string;
	created_at: string;
	updated_at: string;
}

export interface MeetingListResult {
	items: Meeting[];
	next_cursor?: string | null;
}

export interface CreateMeetingInput {
	project_id: string;
	title: string;
	description?: string;
	/** Null or absent means "now" — the server stamps the instant itself. */
	scheduled_at?: string | null;
	/** Absent or 0 asks the server for its default (60 minutes). */
	duration_minutes?: number;
	source_task_id?: string | null;
}

// ==================== Document ====================

export interface Document {
	id: string;
	project_id?: string | null;
	folder_id?: string | null;
	title: string;
	content: unknown[] | null;
	position: number;
	created_by?: string | null;
	updated_by?: string | null;
	created_at: string;
	updated_at: string;
	/** Hash of the content alone; the If-Match value for writes. */
	content_hash?: string;
	/** The repository file a managed copy is pushed from. */
	source?: DocSource | null;
	/** A locked managed copy changes only through a push from its repository. */
	source_locked?: boolean;
}

/** The repository file a managed document copy comes from. */
export interface DocSource {
	repository: string;
	path: string;
	commit?: string;
}

export interface DocumentSearchHit {
	id: string;
	project_id?: string | null;
	folder_id?: string | null;
	title: string;
	matched_in: "title" | "content";
	snippet?: string;
	/** 1-based block of the first content match (absent for title matches). */
	block?: number;
	updated_at: string;
}

export interface DocumentListResult {
	items: Document[];
}

export interface CreateDocumentInput {
	project_id: string;
	title: string;
	folder_id?: string | null;
	content?: string;
	position?: number;
}

export interface UpdateDocumentInput {
	title?: string;
	content?: string;
	folder_id?: string | null;
	position?: number;
}

// ==================== Document Folders ====================

export interface DocumentFolder {
	id: string;
	project_id?: string | null;
	parent_id?: string | null;
	name: string;
	position: number;
	created_by?: string | null;
	created_at: string;
	updated_at: string;
}

export interface DocumentFolderListResult {
	items: DocumentFolder[];
}

export interface CreateFolderInput {
	name: string;
	parent_id?: string;
	position?: number;
}

export interface UpdateFolderInput {
	name?: string;
	parent_id?: string | null;
	position?: number;
}

// ==================== Document Snapshots ====================

export interface DocumentSnapshot {
	id: string;
	document_id?: string | null;
	title: string;
	content: unknown[] | null;
	snapshot_number: number;
	/** Absent on snapshots taken before hashes were stored. */
	content_hash?: string;
	created_by?: string | null;
	created_by_name?: string;
	created_at: string;
}

export interface DocumentSnapshotListResult {
	items: DocumentSnapshot[];
}

// ==================== Document Activities ====================

export type DocActivityType =
	| "doc.created"
	| "doc.updated"
	| "doc.deleted"
	| "doc.moved"
	| "doc.folder.created"
	| "doc.folder.updated"
	| "doc.folder.deleted"
	| "comment";

export interface FieldChange {
	field: string;
	old: string;
	new: string;
}

export interface DocActivityContent {
	text?: unknown;
	changes?: FieldChange[] | null;
	[key: string]: unknown;
}

export interface DocumentActivity {
	id: string;
	document_id: string;
	actor_id: string | null;
	actor_name: string;
	actor_username: string;
	activity_type: DocActivityType;
	content: string | DocActivityContent | null;
	created_at: string;
	updated_at: string;
}

export interface DocumentActivityListResult {
	items: DocumentActivity[];
}

// ==================== Document Comments ====================
// The API's add/update comment endpoints both respond with the same
// DocActivityResponse DTO as list-activities (actor_id/actor_name/
// actor_username, not a separate user_id/user_name shape), so comment
// methods are typed as DocumentActivity rather than a distinct interface.

// ==================== Project Members ====================

export interface MemberRoleSummary {
	id: string;
	name: string;
}

export interface ProjectMember {
	id: string;
	project_id: string;
	user_id: string;
	roles: MemberRoleSummary[];
	username: string;
	full_name: string;
	joined_at?: string;
}

export interface AddMemberInput {
	user_id: string;
	role_ids: string[];
}

export interface ReplaceMemberRolesInput {
	role_ids: string[];
}

// ==================== Project Roles ====================

/** One statement of an IAM policy document. */
export interface PolicyStatement {
	sid?: string;
	effect: "Allow" | "Deny";
	actions: string[];
	resources: string[];
	conditions?: Record<string, Record<string, unknown>>;
}

/** An IAM policy document: the only shape the roles API accepts. */
export interface RolePolicy {
	version?: string;
	statements: PolicyStatement[];
}

export interface ProjectRole {
	id: string;
	project_id?: string | null;
	name: string;
	description?: string | null;
	policy: RolePolicy;
	is_system?: boolean;
	is_default?: boolean;
	attachment_count?: number;
	created_at: string;
	updated_at: string;
}

export interface CreateRoleInput {
	name: string;
	description?: string;
	policy: RolePolicy;
}

export interface UpdateRoleInput {
	name: string;
	description: string;
	policy: RolePolicy;
}

// ==================== Task Types ====================

export interface TaskType {
	id: string;
	project_id: string;
	name: string;
	icon?: string | null;
	color?: string | null;
	description?: string | null;
	is_default?: boolean;
	is_system?: boolean;
	created_at: string;
	updated_at: string;
}

export interface CreateTaskTypeInput {
	name: string;
	icon?: string;
	color?: string;
	description?: string;
}

export interface UpdateTaskTypeInput {
	name?: string;
	icon?: string | null;
	color?: string | null;
	description?: string | null;
}

// ==================== Task Statuses ====================

export type StatusCategory =
	| "backlog"
	| "refinement"
	| "ready"
	| "todo"
	| "inprogress"
	| "done";

export interface TaskStatus {
	id: string;
	project_id: string;
	name: string;
	color?: string | null;
	position: number;
	category: StatusCategory;
	is_default?: boolean;
	created_at: string;
	updated_at: string;
}

export interface CreateTaskStatusInput {
	name: string;
	color?: string;
	category: StatusCategory;
	position: number;
}

export interface UpdateTaskStatusInput {
	name?: string;
	color?: string;
	category?: StatusCategory;
	position?: number;
}

// ==================== Views ====================

export type ViewType = "table" | "board" | "gantt" | "plugin";
export type ViewLayout = "Board" | "Table" | "Gantt";
export type ViewsContext = "sprint" | "backlog" | "timeline";

export type FilterEntry = boolean | FilterConfig;

export interface FilterConfig {
	all: boolean;
	items?: Record<string, FilterEntry>;
}

export interface CustomFieldFilterConfig {
	selector?: FilterConfig;
	min?: number;
	max?: number;
	after?: string;
	before?: string;
	contains?: string;
}

export interface ViewFilters {
	task_types?: FilterConfig;
	statuses?: FilterConfig;
	assignees?: FilterConfig;
	sprints?: FilterConfig;
	custom_fields?: Record<string, CustomFieldFilterConfig>;
}

export interface ViewConfig {
	fields?: string[];
	column_by?: string;
	swimlanes?: string;
	sort_by?: string;
	field_sum?: string;
	slice_by?: string;
	filters?: ViewFilters;
	/** Required when view_type is "plugin": the reverse-DNS plugin manifest ID that provides this view (e.g. "com.interstorm.dashboard"). On update_view, null explicitly clears an existing binding. */
	plugin_manifest_id?: string | null;
	/** Required when view_type is "plugin": the component name from that plugin's "view" extension point (e.g. "DashboardIntegrationView"). On update_view, null explicitly clears an existing binding. */
	plugin_component?: string | null;
}

export interface View {
	id: string;
	project_id: string;
	name: string;
	view_type: ViewType;
	layout?: ViewLayout;
	config?: ViewConfig;
	context?: string;
	sprint_id?: string | null;
	position: number;
	created_at: string;
	updated_at: string;
}

export interface CreateViewInput {
	name: string;
	view_type: ViewType;
	context?: string;
	sprint_id?: string | null;
	config?: ViewConfig;
}

export interface UpdateViewInput {
	name?: string;
	view_type?: ViewType;
	context?: string;
	sprint_id?: string | null;
	config?: ViewConfig;
	position?: number;
}

export interface TaskPosition {
	task_id: string;
	view_id: string;
	position: number;
	group_key?: string | null;
}

export interface ReorderViewsInput {
	view_ids: string[];
}

export interface MoveTaskPositionInput {
	position: number;
	group_key?: string | null;
}

export interface BulkMoveTasksInput {
	items: Array<{
		task_id: string;
		position: number;
		group_key?: string | null;
	}>;
}

// ==================== Custom Fields ====================

export type FieldType =
	| "text"
	| "number"
	| "date"
	| "select"
	| "multi_select"
	| "boolean"
	| "url"
	| "long_text";

export interface CustomFieldOption {
	value: string;
	color?: string | null;
}

export interface CustomFieldDefinition {
	id: string;
	project_id: string;
	field_key: string;
	display_name: string;
	field_type: FieldType;
	options: CustomFieldOption[];
	is_required: boolean;
	use_in_search: boolean;
	rows: number;
	created_at: string;
	updated_at: string;
}

export interface CreateCustomFieldInput {
	display_name: string;
	field_key: string;
	field_type: FieldType;
	options?: CustomFieldOption[];
	is_required?: boolean;
	use_in_search?: boolean;
	rows?: number;
}

export interface UpdateCustomFieldInput {
	display_name?: string;
	field_type?: FieldType;
	options?: CustomFieldOption[];
	is_required?: boolean;
	use_in_search?: boolean;
	rows?: number;
}

// ==================== Attachments ====================

export interface AttachmentFile {
	id: string;
	file_name: string;
	content_type: string;
	file_size: number;
	created_at: string;
}

export interface Attachment {
	id: string;
	task_id: string;
	file_id: string;
	created_by?: string | null;
	created_at: string;
	file: AttachmentFile;
}

export interface UploadSession {
	file_id: string;
	is_multipart: boolean;
	upload_url?: string;
	multipart?: {
		upload_id: string;
		parts: Array<{
			part_number: number;
			upload_url: string;
		}>;
	};
}

// ==================== Task Activities & Comments ====================

export interface TaskActivity {
	id: string;
	task_id: string;
	actor_id?: string | null;
	actor_name: string;
	actor_username: string;
	activity_type: string;
	content: Record<string, unknown>;
	created_at: string;
	updated_at: string;
}

export interface TaskActivityListResult {
	items: TaskActivity[];
}

export interface TaskComment {
	id: string;
	task_id: string;
	user_id: string;
	user_name: string;
	content: string;
	created_at: string;
	updated_at: string;
}

export interface CreateCommentInput {
	content: string;
}

export interface UpdateCommentInput {
	content: string;
}

// ==================== GitHub Integration ====================

export interface GitHubIntegration {
	id: string;
	project_id: string;
	created_at: string;
	updated_at: string;
}

export interface AccessibleRepo {
	full_name: string;
	owner: string;
	repo_name: string;
	default_branch: string;
	private: boolean;
	description: string;
}

export interface GitHubRepository {
	id: string;
	project_id: string;
	integration_id: string;
	owner: string;
	repo_name: string;
	full_name: string;
	default_branch: string;
	webhook_id: number;
	created_at: string;
	updated_at: string;
}

export interface PullRequest {
	id: string;
	project_id: string;
	repo_id: string;
	pr_number: number;
	github_pr_id: number;
	title: string;
	state: "open" | "closed" | "merged";
	html_url: string;
	head_branch: string;
	base_branch: string;
	author: string;
	merged_at: string | null;
	created_at: string;
	updated_at: string;
}

export interface TaskBranch {
	id: string;
	task_id: string;
	repo_id: string;
	branch_name: string;
	created_at: string;
}

export interface SetTokenInput {
	token: string;
}

export interface LinkRepositoryInput {
	owner: string;
	repo_name: string;
}

export interface LinkPRInput {
	repo_id: string;
	pr_number: number;
}

export interface CreateBranchInput {
	repo_id: string;
	branch_name: string;
	source_branch?: string;
}

export interface CreateBranchResult {
	branch_name: string;
}

// ==================== Task Links ====================

export type LinkType = "blocks" | "relates_to" | "duplicates";
export type DisplayLinkType =
	| "blocks"
	| "relates_to"
	| "duplicates"
	| "is_blocked_by"
	| "is_duplicated_by";

export interface LinkedTaskSummary {
	id: string;
	task_number: number;
	title: string;
	status_id?: string | null;
	task_type_id?: string | null;
}

export interface TaskLink {
	id: string;
	source_task_id: string;
	target_task_id: string;
	link_type: LinkType;
	display_link_type: DisplayLinkType;
	linked_task: LinkedTaskSummary;
	created_by?: string | null;
	created_at: string;
}

export interface CreateTaskLinkInput {
	target_task_id: string;
	link_type: LinkType;
}

// ==================== Automation ====================
// A project-scoped graph of Trigger/Condition/Action nodes connected by
// edges — replaces the old task-dependency workflow canvas and the flat
// trigger/condition/action rule list with one unified model.

export type AutomationStatus = "draft" | "active" | "archived";
export type AutomationNodeKind = "trigger" | "condition" | "action";

export interface Automation {
	id: string;
	project_id: string;
	name: string;
	description: string;
	status: AutomationStatus;
	created_by?: string | null;
	created_at: string;
	updated_at: string;
}

export interface AutomationNode {
	id: string;
	automation_id: string;
	kind: AutomationNodeKind;
	type: string;
	config: Record<string, unknown>;
	pos_x: number;
	pos_y: number;
}

export interface AutomationEdge {
	id: string;
	automation_id: string;
	source_node_id: string;
	source_handle?: string | null;
	target_node_id: string;
}

export interface AutomationGraph {
	automation: Automation;
	nodes: AutomationNode[];
	edges: AutomationEdge[];
}

export type AutomationRunStatus = "running" | "completed" | "failed";
export type AutomationRunStepStatus = "completed" | "failed" | "skipped";

export interface AutomationRun {
	id: string;
	automation_id: string;
	trigger_node_id: string;
	task_id: string;
	status: AutomationRunStatus;
	started_at: string;
	finished_at?: string | null;
}

export interface AutomationRunStep {
	id: string;
	run_id: string;
	node_id: string;
	status: AutomationRunStepStatus;
	input_snapshot?: Record<string, unknown> | null;
	output_snapshot?: Record<string, unknown> | null;
	error?: string;
	executed_at: string;
}

export interface CreateAutomationInput {
	name: string;
	description?: string;
}

export interface UpdateAutomationInput {
	name?: string;
	description?: string;
}

export interface AddAutomationNodeInput {
	kind: AutomationNodeKind;
	type: string;
	config?: Record<string, unknown>;
	pos_x?: number;
	pos_y?: number;
}

export interface UpdateAutomationNodeInput {
	config?: Record<string, unknown>;
	pos_x?: number;
	pos_y?: number;
}

export interface AddAutomationEdgeInput {
	source_node_id: string;
	source_handle?: string | null;
	target_node_id: string;
}

// One plugin-contributed automation node type, as GET /api/v1/projects/
// :projectId/automation-plugin-node-types answers it (plugindom.
// AutomationNodeManifest in domain/plugin/entity.go). Type is reverse-DNS
// namespaced under the plugin's own id.
export interface PluginAutomationNodeType {
	type: string;
	label: string;
	/** JSON Schema describing the node's config shape. */
	configSchema?: Record<string, unknown>;
	/** The event topic a plugin trigger listens on (triggers only). */
	eventTopic?: string;
	/** A trigger whose events carry no task (triggers only). */
	taskless?: boolean;
}

export interface PluginAutomationNodeTypes {
	triggers: PluginAutomationNodeType[];
	conditions: PluginAutomationNodeType[];
	actions: PluginAutomationNodeType[];
}

// One document-automation form, as GET /api/v1/projects/:projectId/docauto/
// forms answers it (dto.DocautoFormResponse). Only a published form runs — a
// draft is editable but the docauto blocks refuse its id.
export interface DocautoForm {
	id: string;
	name: string;
	description: string;
	output_format: string;
	status: "draft" | "published";
	fields?: unknown[];
	rules?: unknown[];
	repeats?: unknown[];
	created_at: string;
	updated_at: string;
}

// ==================== Agent Conversations (conversation-tools) ====================
// Read-only view used by the read_conversation tool to let one agent read
// another conversation's transcript (e.g. one attached as chat context).
// Field-for-field mirror of services/api's dto.AgentConversationResponse /
// dto.AgentConversationEventResponse. ProjectID/TriggeredByMemberID are unset
// for a global-chat conversation, which carries ActorAccountID instead — see
// that DTO's doc comment.

export type ConversationStatus =
	| "queued"
	| "running"
	| "paused"
	| "finished"
	| "failed"
	| "stopped";

export type ConversationTriggerType =
	| "task_assigned"
	| "comment_mention"
	| "chat_message"
	| "description_write"
	| "automation_message";

export interface AgentConversation {
	id: string;
	agent_id: string;
	project_id?: string | null;
	trigger_type: ConversationTriggerType;
	task_id?: string | null;
	chat_session_id?: string | null;
	triggered_by_member_id?: string | null;
	actor_account_id?: string | null;
	status: ConversationStatus;
	iteration_count: number;
	input_tokens: number;
	output_tokens: number;
	total_tokens: number;
	cost_usd?: number | null;
	error_message?: string | null;
	pr_url?: string | null;
	started_at?: string | null;
	finished_at?: string | null;
	created_at: string;
	agent_name?: string;
	agent_handle?: string;
	environment_id?: string | null;
}

export interface AgentConversationEvent {
	id: string;
	conversation_id: string;
	event_index: number;
	event_type: string;
	event_source: "agent" | "user" | "system";
	payload: Record<string, unknown>;
	created_at: string;
}

/**
 * One file attached to a conversation тАФ phase 4.8's artifacts. The row is a
 * join over the shared files registry, so the file metadata sits under
 * `file` (see services/api's dto.ConversationAttachmentResponse).
 */
export interface ConversationAttachment {
	id: string;
	conversation_id: string;
	file_id: string;
	created_by?: string | null;
	created_at: string;
	file?: {
		id: string;
		file_name: string;
		content_type: string;
		file_size: number;
		created_at: string;
	} | null;
}

/**
 * Answer of POST /agents/me/conversations/:id/images (generate_image): the
 * provider ran server-side and the result is already a conversation
 * attachment (see services/api's dto.GenerateConversationImageResponse).
 */
export interface GeneratedConversationImage {
	attachment: ConversationAttachment;
	model: string;
	size: string;
}

/**
 * Query params for one page of a conversation's events — see
 * conversation_handler.go's parseConversationEventWindowQuery. `after` and
 * `before` are mutually exclusive; leaving both unset opens on the newest
 * `limit` events.
 */
export interface ConversationEventWindow {
	after?: string;
	before?: string;
	limit?: number;
}

export interface ConversationEventPage {
	items: AgentConversationEvent[];
	total: number;
	/** Opaque cursor to resume forward toward newer events (pass as `after`), or null. */
	next_cursor: string | null;
	/** Opaque cursor to resume backward toward older events (pass as `before`), or null when this page already starts at event_index 0. */
	prev_cursor: string | null;
}

// ==================== Repository (repo-tools) ====================

/**
 * A repository linked to a project, from core's
 * `GET /api/v1/projects/{projectId}/git/repositories`. `clone_url` never
 * carries credentials.
 */
export interface GitRepository {
	id: string;
	provider_id: string;
	host: string;
	full_path: string;
	default_branch: string;
	clone_url: string;
	/** What the repository is for, written by project members; may be empty. */
	description?: string;
}

/**
 * A short-lived credential for ONE git operation, from core's
 * `POST .../git/repositories/{repoId}/credential/{read|write}`. `secret` must
 * never be logged or shown to a model.
 */
export interface GitCredential {
	username: string;
	secret: string;
	expires_at: string | null;
}

/**
 * A comment pinned to one element of one page, created via the Interstorm PRO browser
 * extension while viewing a forwarded port of a running environment. Mirrors
 * services/api's PageAnnotationResponse — see
 * services/api/internal/transport/http/dto/annotation_dto.go.
 */
export interface AnnotationElementSnapshot {
	tag_name: string;
	text_excerpt: string;
	outer_html_excerpt: string;
	accessible_name: string;
	role: string;
}

export interface AnnotationConsoleEntry {
	level: string;
	message: string;
	timestamp: string;
}

export interface AnnotationFailedRequest {
	method: string;
	url: string;
	status_code: number;
	error?: string;
}

export interface AnnotationComment {
	id: string;
	body: string;
	created_by: string;
	created_by_name: string;
	created_by_username: string;
	created_at: string;
	updated_at: string;
}

export interface PageAnnotation {
	id: string;
	project_id: string;
	environment_id: string;
	port_forward_id: string;
	page_path: string;
	element_selector: string;
	element_snapshot: AnnotationElementSnapshot;
	console_errors: AnnotationConsoleEntry[];
	failed_requests: AnnotationFailedRequest[];
	screenshot_file_id: string | null;
	body: string;
	status: "open" | "resolved";
	task_id: string | null;
	created_by: string;
	created_by_name: string;
	created_by_username: string;
	created_at: string;
	updated_at: string;
	comments: AnnotationComment[];
}

export interface AnnotationListResult {
	items: PageAnnotation[];
	next_cursor?: string | null;
}

// ==================== API Response Helpers ====================

export interface APIResponse<T> {
	items?: T[];
	[key: string]: any;
}
