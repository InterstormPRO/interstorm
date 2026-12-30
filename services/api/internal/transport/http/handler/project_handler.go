package handler

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
	sprintdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/sprint"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/authz/iam"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/jev"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/secret"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// taskServiceForStats is the minimal task-service surface used to compute
// workspace-level open-task counts in GetWorkspaceStats.
type taskServiceForStats interface {
	CountOpenTasksByProjects(ctx context.Context, projectIDs []uuid.UUID) (int64, error)
}

// userServiceForStats is the minimal user-service surface used to compute
// the workspace-level team-member count in GetWorkspaceStats. It's a plain
// users-table count, not scoped to accessible projects — see
// userdom.Service.CountUsers.
type userServiceForStats interface {
	CountUsers(ctx context.Context) (int64, error)
}

// projectJevConfigService is the minimal surface used to update a
// project's Jev credentials — deliberately not part of projectdom.Service
// (see WithProjectJevConfigService's doc comment for why).
type projectJevConfigService interface {
	UpdateJevConfig(ctx context.Context, projectID uuid.UUID, apiKey, baseURL, model *string) (*projectdom.Project, error)
}

// projectSectionsService is the minimal surface used to flip a project's soft
// section toggles (growth-plan slice E) — same narrow-interface convention as
// projectJevConfigService: bootstrap wires the cached wrapper, which
// invalidates the project cache entry the sidebar's nav reads.
type projectSectionsService interface {
	UpdateSections(ctx context.Context, projectID uuid.UUID, sections map[string]bool) (*projectdom.Project, error)
}

// projectAccessService is the super admin's surface over a project's kind, the
// sites module flag and the cross-project allow-list (migration 000155). Same
// narrow-interface convention as projectSectionsService: the methods are absent
// from projectdom.Service on purpose, so its mocks stay untouched and bootstrap
// wires the cached wrapper, which drops the project cache entry a type change
// must not leave stale.
type projectAccessService interface {
	UpdateAccess(ctx context.Context, projectID uuid.UUID, in projectdom.UpdateAccessInput) (*projectdom.Project, error)
	ListCrossAccess(ctx context.Context, projectID uuid.UUID) ([]*projectdom.CrossAccess, error)
	GrantCrossAccess(ctx context.Context, grant *projectdom.CrossAccess) (*projectdom.CrossAccess, error)
	RevokeCrossAccess(ctx context.Context, projectID, targetProjectID uuid.UUID, op string) error
	CrossAccessTargets(ctx context.Context, projectID uuid.UUID) (*projectdom.CrossAccessView, error)
	// CanCrossProject answers the roster question the same way an automation
	// does: only a site project holding the grant may read the target's schema.
	CanCrossProject(ctx context.Context, projectID, targetProjectID uuid.UUID, op string) (bool, error)
}

// projectRosterLister is the minimal task-service surface the cross-access
// roster reads: the task schema (types and statuses) a foreign destination can
// name. Same narrow-interface convention as projectSectionsService — the
// handler names exactly what it calls.
type projectRosterLister interface {
	ListTaskTypes(ctx context.Context, projectID uuid.UUID) ([]*taskdom.TaskType, error)
	ListTaskStatuses(ctx context.Context, projectID uuid.UUID) ([]*taskdom.TaskStatus, error)
}

// ProjectsScoper is the part of *iam.Authorizer a list spanning projects uses
// to learn, per project, which resources of a kind the caller may act on (see
// ListScoper, which answers for one project).
type ProjectsScoper interface {
	ListScopes(ctx context.Context, p iam.Principal, action string, projectIDs []string, kind string) (map[string]*iam.Node, error)
}

// projectAuthorizer is what ProjectHandler asks the IAM engine: single
// decisions and a caller's effective actions. Satisfied by *iam.Authorizer.
type projectAuthorizer interface {
	iam.Checker
	EffectiveActions(ctx context.Context, p iam.Principal, projectID string) ([]string, error)
}

// ProjectHandler handles project management endpoints.
type ProjectHandler struct {
	svc          projectdom.Service
	authorizer   projectAuthorizer // nil = deny-all
	viewSvc      sprintdom.ViewService
	taskTypeSvc  taskTypeLister
	taskSvc      taskServiceForStats
	userSvc      userServiceForStats
	avatarSvc    attachmentdom.AvatarService
	jevConfigSvc projectJevConfigService
	// sectionsSvc flips the soft section toggles (growth-plan slice E); nil
	// disables the endpoint the same way jevConfigSvc nil disables Jev config.
	sectionsSvc projectSectionsService
	// accessSvc is the super admin's write over a project's kind, the sites
	// module flag and its cross-project allow-list; nil disables those endpoints.
	accessSvc projectAccessService
	// rosterSvc lists the task schema of a granted foreign project (the
	// cross-access roster); nil disables the roster endpoint.
	rosterSvc projectRosterLister
	// taskScoper limits the workspace open-task count to the tasks the caller
	// may read in each project. Nil leaves it unscoped.
	taskScoper ProjectsScoper
	encryptor  *secret.Encryptor
	// jevHTTPClient is the transport TestJevConfig's Jev client uses. Nil
	// means "use jev.New's own SSRF-safe default" — see
	// WithProjectJevHTTPClient.
	jevHTTPClient *http.Client
}

// ProjectHandlerOption customizes optional project-handler dependencies.
type ProjectHandlerOption func(*ProjectHandler)

// WithProjectDefaultViews enables API-side seeding of default backlog and timeline views.
func WithProjectDefaultViews(viewSvc sprintdom.ViewService, taskTypeSvc taskTypeLister) ProjectHandlerOption {
	return func(h *ProjectHandler) {
		h.viewSvc = viewSvc
		h.taskTypeSvc = taskTypeSvc
	}
}

// WithProjectStatsServices wires the task and user services used by the
// workspace stats endpoint's open-task and team-member counters. Passing nil
// for either is allowed and causes that counter to return zero. The AI-agent
// count doesn't need a separate service — it's computed via h.svc
// (projectdom.Service), which GetWorkspaceStats always has.
func WithProjectStatsServices(taskSvc taskServiceForStats, userSvc userServiceForStats) ProjectHandlerOption {
	return func(h *ProjectHandler) {
		h.taskSvc = taskSvc
		h.userSvc = userSvc
	}
}

// WithProjectTaskScoper limits the workspace stats' open-task count to the
// tasks the caller may read, per project, inside the count query (see
// iam.WithProjectScopes).
func WithProjectTaskScoper(s ProjectsScoper) ProjectHandlerOption {
	return func(h *ProjectHandler) { h.taskScoper = s }
}

// WithProjectAvatarService configures avatar URL resolution for member
// responses (ListMembers, AddMember, UpdateMemberRole) and for the
// project's own avatar (ProjectResponse), and enables the project avatar
// upload endpoints.
func WithProjectAvatarService(svc attachmentdom.AvatarService) ProjectHandlerOption {
	return func(h *ProjectHandler) {
		h.avatarSvc = svc
	}
}

// WithProjectJevHTTPClient overrides the transport TestJevConfig's Jev
// client uses. Defaults to jev.New's own SSRF-safe client — override only for
// tests that need to reach a local httptest.Server, which the default would
// otherwise reject as a private address (see netguard). Mirrors
// AutomationConsumer.WithHTTPClient.
func WithProjectJevHTTPClient(client *http.Client) ProjectHandlerOption {
	return func(h *ProjectHandler) {
		h.jevHTTPClient = client
	}
}

// WithProjectJevConfigService wires the update path for a project's Jev
// credentials (UpdateJevConfig, the encrypt-at-write handler). Passed
// separately from svc (projectdom.Service) — bootstrap wires this straight
// to the cached wrapper, which delegates to the concrete *projectsvc.Service
// while also dropping the project's cache entry (see its own UpdateJevConfig:
// without that, save-then-test would exercise the credentials just replaced)
// rather than rippling
// UpdateJevConfig through the projectdom.Service interface and every mock
// that implements it (see the many-file cost of doing that for
// UpdateMemberDescription, an earlier, narrower precedent for this same
// project handler). Reads still go through the normal svc.GetByID path —
// Project already carries JevConfigured/JevBaseURL/JevModel as plain
// fields, no new read capability needed.
//
// enc decrypts the stored API key secret for TestJevConfig (see
// jev.ClientForProject) — may be nil, matching every other at-rest secret
// in this codebase when ENCRYPTION_KEY is unset.
func WithProjectJevConfigService(svc projectJevConfigService, enc *secret.Encryptor) ProjectHandlerOption {
	return func(h *ProjectHandler) {
		h.jevConfigSvc = svc
		h.encryptor = enc
	}
}

// WithProjectSectionsService wires the soft section-toggle update path
// (growth-plan slice E). Passed separately from svc (projectdom.Service) for
// the same reason as WithProjectJevConfigService: the method rides the cached
// wrapper's narrow-interface assertion so the project cache entry the
// sidebar's nav reads gets invalidated, without widening projectdom.Service
// and every mock implementing it.
func WithProjectSectionsService(svc projectSectionsService) ProjectHandlerOption {
	return func(h *ProjectHandler) {
		h.sectionsSvc = svc
	}
}

// WithProjectAccessService wires the super admin's access surface (migration
// 000155): the project kind, the sites module flag and the cross-project
// allow-list. Rides the same cached-wrapper assertion as
// WithProjectSectionsService, because the sites gate answers from the cached
// project entity — a write that skipped the invalidation would leave the module
// switch stale for up to projectTTL.
func WithProjectAccessService(svc projectAccessService) ProjectHandlerOption {
	return func(h *ProjectHandler) {
		h.accessSvc = svc
	}
}

// WithProjectRosterService wires the task-service surface the cross-access
// roster reads for a granted foreign project (task types and statuses).
func WithProjectRosterService(svc projectRosterLister) ProjectHandlerOption {
	return func(h *ProjectHandler) {
		h.rosterSvc = svc
	}
}

// NewProjectHandler returns a ProjectHandler wired to the service and authorizer.
func NewProjectHandler(svc projectdom.Service, authorizer *iam.Authorizer, opts ...ProjectHandlerOption) *ProjectHandler {
	h := &ProjectHandler{svc: svc}
	if authorizer != nil { // never store a typed nil in the interface
		h.authorizer = authorizer
	}
	for _, opt := range opts {
		if opt != nil {
			opt(h)
		}
	}
	return h
}

// toProjectResponse maps p to a ProjectResponse and, if an AvatarService is
// configured, resolves its avatar keys into presigned display URLs.
func (h *ProjectHandler) toProjectResponse(ctx context.Context, p *projectdom.Project) dto.ProjectResponse {
	resp := dto.ProjectFromEntity(p)
	if h.avatarSvc != nil {
		resp.AvatarURL, _ = h.avatarSvc.ResolveAvatarURL(ctx, p.AvatarKey)
		resp.AvatarThumbURL, _ = h.avatarSvc.ResolveAvatarURL(ctx, p.AvatarThumbKey)
	}
	return resp
}

// ListProjects handles GET /projects.
// Users with the global projects.read permission receive all projects.
// All other authenticated users receive only the projects they are a member of.
func (h *ProjectHandler) ListProjects(w http.ResponseWriter, r *http.Request) {
	page, pageSize, err := pagingParams(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	var (
		projects []*projectdom.Project
		total    int64
	)

	accountID, ok := requireAccountID(w, r)
	if !ok {
		return
	}

	hasGlobalRead, authzErr := h.hasPlatformProjectsRead(r)
	if authzErr != nil {
		presenter.Error(w, r, authzErr)
		return
	}

	if hasGlobalRead {
		projects, total, err = h.svc.List(r.Context(), page, pageSize)
	} else {
		projects, total, err = h.svc.ListAccessible(r.Context(), accountID, page, pageSize)
	}
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	resp := make([]dto.ProjectResponse, 0, len(projects))
	for _, p := range projects {
		resp = append(resp, h.toProjectResponse(r.Context(), p))
	}
	presenter.OK(w, r, map[string]any{"items": resp, "total": total, "page": page, "page_size": pageSize})
}

// hasPlatformProjectsRead reports whether the caller may read every project:
// projects:read on the project collection "project" (the platform-wide
// projects.read). Judged as the token's subject, as before.
func (h *ProjectHandler) hasPlatformProjectsRead(r *http.Request) (bool, error) {
	if h.authorizer == nil {
		return false, nil
	}
	principal, err := middleware.IAMPrincipalFrom(r)
	if err != nil {
		return false, err
	}
	return iam.AllowedAll(r.Context(), h.authorizer, principal, "project", iam.ActionProjectsRead)
}

// hasProjectsAccessWrite reports whether the caller is a super admin in the sense
// migration 000155 means: it holds projects.access:write, which has no platform
// root and is therefore judged on "*" — only a "*" holder matches. CreateProject
// consults it for the request's "type" field, because that route's own gate is
// projects:create, which ordinary admins hold.
func (h *ProjectHandler) hasProjectsAccessWrite(r *http.Request) (bool, error) {
	if h.authorizer == nil {
		return false, nil
	}
	principal, err := middleware.IAMPrincipalFrom(r)
	if err != nil {
		return false, err
	}
	return iam.AllowedAll(r.Context(), h.authorizer, principal,
		iam.PlatformResource(iam.ActionProjectsAccessWrite), iam.ActionProjectsAccessWrite)
}

// GetWorkspaceStats handles GET /projects/workspace-stats.
// It returns workspace-wide aggregate counts for the authenticated user:
// open tasks and AI agents across all accessible projects, plus
// TeamMemberCount — unlike the other two counters, this one is a plain
// platform-wide user count (see userdom.Service.CountUsers), not scoped to
// the caller's accessible projects.
func (h *ProjectHandler) GetWorkspaceStats(w http.ResponseWriter, r *http.Request) {
	accountID, ok := requireAccountID(w, r)
	if !ok {
		return
	}

	hasGlobalRead, authzErr := h.hasPlatformProjectsRead(r)
	if authzErr != nil {
		presenter.Error(w, r, authzErr)
		return
	}

	var (
		projects []*projectdom.Project
		err      error
	)
	if hasGlobalRead {
		projects, _, err = h.svc.List(r.Context(), 1, 10000)
	} else {
		projects, _, err = h.svc.ListAccessible(r.Context(), accountID, 1, 10000)
	}
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	var stats dto.WorkspaceStatsResponse

	projectIDs := make([]uuid.UUID, len(projects))
	for i, p := range projects {
		projectIDs[i] = p.ID
	}

	// Each counter is a single aggregate query (not a per-project fan-out):
	// CountOpenTasksByProjects and CountDistinctAgentsByProjects each
	// dedupe/aggregate in SQL, so a task or invited global agent belonging
	// to several projects is counted once, not once per project. Both
	// tolerate an empty projectIDs slice, returning zero rather than
	// erroring. TeamMemberCount is a plain users-table count via
	// h.userSvc.CountUsers — team membership isn't scoped to accessible
	// projects, so it doesn't need projectIDs at all. All three run
	// concurrently since they're independent round trips; each writes only
	// its own disjoint stats field(s), so no mutex is needed — errgroup.Wait
	// establishes the happens-before edge before stats is read below.
	g, gctx := errgroup.WithContext(r.Context())

	if h.taskSvc != nil {
		// Each project contributes the scope of the tasks the caller may read
		// there; a project they may read none of adds nothing.
		countCtx := gctx
		if h.taskScoper != nil {
			principal, perr := middleware.IAMPrincipalFrom(r)
			if perr != nil {
				presenter.Error(w, r, perr)
				return
			}
			ids := make([]string, len(projectIDs))
			for i, id := range projectIDs {
				ids[i] = id.String()
			}
			byProject, serr := h.taskScoper.ListScopes(r.Context(), principal, string(iam.ActionTasksRead), ids, "task")
			if serr != nil {
				presenter.Error(w, r, serr)
				return
			}
			countCtx = iam.WithProjectScopes(gctx, "task", byProject)
		}
		g.Go(func() error {
			count, err := h.taskSvc.CountOpenTasksByProjects(countCtx, projectIDs)
			if err != nil {
				return err
			}
			stats.OpenTaskCount = count
			return nil
		})
	}

	if h.userSvc != nil {
		g.Go(func() error {
			count, err := h.userSvc.CountUsers(gctx)
			if err != nil {
				return err
			}
			stats.TeamMemberCount = count
			return nil
		})
	}

	g.Go(func() error {
		count, err := h.svc.CountDistinctAgentsByProjects(gctx, projectIDs)
		if err != nil {
			return err
		}
		stats.AIAgentCount = count
		return nil
	})

	if err := g.Wait(); err != nil {
		presenter.Error(w, r, err)
		return
	}

	presenter.OK(w, r, stats)
}

// GetProject handles GET /projects/:projectId.
func (h *ProjectHandler) GetProject(w http.ResponseWriter, r *http.Request) {
	id, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	p, err := h.svc.GetByID(r.Context(), id)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, h.toProjectResponse(r.Context(), p))
}

// CreateProject handles POST /projects.
func (h *ProjectHandler) CreateProject(w http.ResponseWriter, r *http.Request) {
	var req dto.CreateProjectRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if req.Name == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "name is required"))
		return
	}

	// A kind other than "standard" is the super admin's call (migration 000155).
	// Refused rather than ignored: silently creating the ordinary project the
	// caller didn't ask for would leave them believing the sites module was on.
	if req.Type != "" && req.Type != projectdom.ProjectTypeStandard {
		if req.Type != projectdom.ProjectTypeSite {
			presenter.Error(w, r, projectdom.ErrTypeInvalid)
			return
		}
		allowed, err := h.hasProjectsAccessWrite(r)
		if err != nil {
			presenter.Error(w, r, err)
			return
		}
		if !allowed {
			presenter.Error(w, r, apierr.New(apierr.CodeForbidden, "only a super admin can create a site project"))
			return
		}
	}

	// The acting caller is the creator, whatever kind of account it is: an
	// agent that creates a project does so with its own permissions and owns
	// the result, unless it acts in a project-less conversation for a user —
	// then the user is the creator.
	var createdBy *uuid.UUID
	if p, ok := middleware.EffectivePrincipalFrom(r); ok {
		createdBy = &p.AccountID
	}

	p, err := h.svc.Create(r.Context(), projectdom.CreateProjectInput{
		Name:         req.Name,
		Description:  req.Description,
		TaskIDPrefix: req.TaskIDPrefix,
		Settings:     req.Settings,
		CreatedBy:    createdBy,
		Type:         req.Type,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	if h.viewSvc != nil {
		taskTypes, _ := loadTaskTypes(r.Context(), h.taskTypeSvc, p.ID)
		for _, input := range defaultProjectViewInputs(p.ID, taskTypes) {
			_, _ = h.viewSvc.CreateView(r.Context(), input)
		}
	}

	presenter.Created(w, r, h.toProjectResponse(r.Context(), p))
}

// UpdateProject handles PATCH /projects/:projectId.
func (h *ProjectHandler) UpdateProject(w http.ResponseWriter, r *http.Request) {
	id, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	var req dto.UpdateProjectRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	p, err := h.svc.Update(r.Context(), id, projectdom.UpdateProjectInput{
		Name:         req.Name,
		Description:  req.Description,
		TaskIDPrefix: req.TaskIDPrefix,
		Settings:     req.Settings,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, h.toProjectResponse(r.Context(), p))
}

// UpdateSections handles PATCH /projects/:projectId/sections — flips the
// soft section toggles (growth-plan slice E) stored under the project's
// settings["sections"]. A false value hides the section's sidebar entry only;
// routes, data and live integrations keep working. Unknown section names come
// back as PROJECT_SECTIONS_INVALID (400).
func (h *ProjectHandler) UpdateSections(w http.ResponseWriter, r *http.Request) {
	id, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if h.sectionsSvc == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "section toggles are not available"))
		return
	}

	var req dto.UpdateProjectSectionsRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	p, err := h.sectionsSvc.UpdateSections(r.Context(), id, req.Sections)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, h.toProjectResponse(r.Context(), p))
}

// UpdateAccess handles PATCH /projects/:projectId/access — the super admin's
// write over the project's kind and the sites module flag (migration 000155).
// Each half is optional and independently applied; taking the site kind switches
// the module on once, and the ordinary PATCH /projects never reaches these two
// columns. ROUTE GUARD: projects.access:write, which has no platform root, so
// only a "*" holder (SUPER_ADMIN) passes — see iam.ActionProjectsAccessWrite.
func (h *ProjectHandler) UpdateAccess(w http.ResponseWriter, r *http.Request) {
	id, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if h.accessSvc == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "project access is not available"))
		return
	}

	var req dto.UpdateProjectAccessRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	p, err := h.accessSvc.UpdateAccess(r.Context(), id, projectdom.UpdateAccessInput{
		Type:         req.Type,
		SitesEnabled: req.SitesEnabled,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, h.toProjectResponse(r.Context(), p))
}

// ListCrossAccess handles GET /projects/:projectId/cross-access — the allow-list
// of projects this one may write tasks in. Target names are resolved here so the
// panel renders one request; a target the caller can no longer read keeps an
// empty name rather than dropping the row, because the grant still exists.
func (h *ProjectHandler) ListCrossAccess(w http.ResponseWriter, r *http.Request) {
	id, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if h.accessSvc == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "project access is not available"))
		return
	}

	grants, err := h.accessSvc.ListCrossAccess(r.Context(), id)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	items := make([]dto.ProjectCrossAccessResponse, 0, len(grants))
	for _, g := range grants {
		name := ""
		if target, err := h.svc.GetByID(r.Context(), g.TargetProjectID); err == nil && target != nil {
			name = target.Name
		}
		items = append(items, dto.ProjectCrossAccessResponse{
			TargetProjectID:   g.TargetProjectID,
			TargetProjectName: name,
			Op:                g.Op,
			CreatedAt:         g.CreatedAt,
		})
	}
	presenter.OK(w, r, dto.ProjectCrossAccessListResponse{Items: items})
}

// ListCrossAccessTargets handles GET /projects/:projectId/cross-access/targets —
// the allow-list the super-admin routes above maintain, in the shape an ordinary
// member's picker needs: whether the list binds this project at all, and which
// projects it names. It is guarded by projects:read instead of
// projects.access:write because its callers are ordinary surfaces — the lead panel
// explaining where a request was routed, the create_task block choosing a destination,
// the task dialog offering a project other than the current one.
//
// Target names are deliberately not narrowed to the projects the caller can see. A
// picker that hides half of its options is worse than one that says nothing: an
// automation block writes with the graph's authority rather than its editor's, so
// filtering by the editor's rights would refuse to offer destinations the block is
// granted, and a lead panel answering "some hidden project" could not explain a
// routing decision to the person reviewing it. What the list does disclose to a
// member of a site project is that its grants exist and what they are called — a
// fact the site makes unavoidable the moment it files a task there.
func (h *ProjectHandler) ListCrossAccessTargets(w http.ResponseWriter, r *http.Request) {
	id, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if h.accessSvc == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "project access is not available"))
		return
	}

	view, err := h.accessSvc.CrossAccessTargets(r.Context(), id)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if view == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "project access is not available"))
		return
	}
	items := make([]dto.CrossAccessTargetResponse, 0, len(view.Targets))
	for _, t := range view.Targets {
		items = append(items, dto.CrossAccessTargetResponse{
			ProjectID: t.ProjectID,
			Name:      t.Name,
			Op:        t.Op,
		})
	}
	presenter.OK(w, r, dto.CrossAccessTargetsResponse{Constrained: view.Constrained, Targets: items})
}

// CrossAccessRoster handles GET /projects/:projectId/cross-access/targets/
// :targetProjectId/roster. A site project holding the grant reads the target's
// schema — members (who a destination can name as assignee), task types and
// statuses — so an agent or a panel can build a foreign destination without
// being a member of the target: the grant authorises sending work there, and
// naming a member or a type is what sending work requires. Email addresses are
// deliberately left out.
//
// The grant is asked exactly as the automation worker asks it
// (CanCrossProject): only a site project holding the grant passes, so a plain
// project does not inherit a read of somebody else's roster from this route.
func (h *ProjectHandler) CrossAccessRoster(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	targetID, err := uuid.Parse(chi.URLParam(r, "targetProjectId"))
	if err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid targetProjectId"))
		return
	}
	if h.accessSvc == nil || h.rosterSvc == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "project access is not available"))
		return
	}

	ok, err := h.accessSvc.CanCrossProject(r.Context(), projectID, targetID, projectdom.CrossOpTasks)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if !ok {
		presenter.Error(w, r, projectdom.ErrCrossProjectNotAllowed)
		return
	}

	target, err := h.svc.GetByID(r.Context(), targetID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	members, err := h.svc.ListAllMembers(r.Context(), targetID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	types, err := h.rosterSvc.ListTaskTypes(r.Context(), targetID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	statuses, err := h.rosterSvc.ListTaskStatuses(r.Context(), targetID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	resp := dto.CrossAccessRosterResponse{
		ProjectID: target.ID,
		Name:      target.Name,
		Members:   make([]dto.CrossAccessRosterMember, 0, len(members)),
		TaskTypes: make([]dto.CrossAccessRosterTaskType, 0, len(types)),
		Statuses:  make([]dto.CrossAccessRosterStatus, 0, len(statuses)),
	}
	for _, m := range members {
		name, username := m.FullName, m.Username
		if m.IsAgent() {
			name, username = m.AgentName, m.AgentHandle
		}
		if name == "" {
			name = username
		}
		resp.Members = append(resp.Members, dto.CrossAccessRosterMember{
			MemberID:    m.ID,
			PrincipalID: m.AccountID,
			MemberType:  m.MemberType,
			Name:        name,
			Username:    username,
		})
	}
	for _, t := range types {
		resp.TaskTypes = append(resp.TaskTypes, dto.CrossAccessRosterTaskType{
			ID:        t.ID,
			Name:      t.Name,
			IsSystem:  t.IsSystem,
			IsDefault: t.IsDefault,
		})
	}
	for _, s := range statuses {
		resp.Statuses = append(resp.Statuses, dto.CrossAccessRosterStatus{
			ID:        s.ID,
			Name:      s.Name,
			Category:  string(s.Category),
			IsDefault: s.IsDefault,
		})
	}
	presenter.OK(w, r, resp)
}

// GrantCrossAccess handles POST /projects/:projectId/cross-access — one entry
// added to the allow-list. Granting the same pair twice is idempotent, so a
// panel that saves the whole list needs no read-modify-write.
func (h *ProjectHandler) GrantCrossAccess(w http.ResponseWriter, r *http.Request) {
	id, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if h.accessSvc == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "project access is not available"))
		return
	}

	var req dto.GrantProjectCrossAccessRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	// BindJSON only decodes: the DTO's "binding" tags are documentation, so the
	// required field is checked here. Letting uuid.Nil through would reach the
	// service as a lookup for a project that was never named and answer 404
	// about it instead of "you forgot the target".
	if req.TargetProjectID == uuid.Nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "target_project_id is required"))
		return
	}

	// The acting super admin is recorded on the grant: widening a project's
	// reach is worth attributing, and the row outlives the session. Same
	// principal source CreateProject uses for its created_by.
	var createdBy *uuid.UUID
	if p, ok := middleware.EffectivePrincipalFrom(r); ok {
		createdBy = &p.AccountID
	}

	grant, err := h.accessSvc.GrantCrossAccess(r.Context(), &projectdom.CrossAccess{
		ProjectID:       id,
		TargetProjectID: req.TargetProjectID,
		Op:              req.Op,
		CreatedBy:       createdBy,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.ProjectCrossAccessResponse{
		TargetProjectID: grant.TargetProjectID,
		Op:              grant.Op,
		CreatedAt:       grant.CreatedAt,
	})
}

// RevokeCrossAccess handles DELETE /projects/:projectId/cross-access/:targetProjectId
// — one entry taken back out of the allow-list. The operation comes from the
// query ("op"), defaulting to "tasks", because the first cut names one operation
// and the path stays stable when a later one is added.
func (h *ProjectHandler) RevokeCrossAccess(w http.ResponseWriter, r *http.Request) {
	id, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if h.accessSvc == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "project access is not available"))
		return
	}
	target, err := parseTargetProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	if err := h.accessSvc.RevokeCrossAccess(r.Context(), id, target, r.URL.Query().Get("op")); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

// UpdateJevConfig handles PATCH /projects/:projectId/jev-config — sets this
// project's own Jev (AI decision API) credentials. There is no instance-
// wide Jev config; every project brings its own key and, optionally, its
// own Jev-compatible provider (base_url/model — see platform/jev.New's
// doc comment on third-party providers like OpenJev).
func (h *ProjectHandler) UpdateJevConfig(w http.ResponseWriter, r *http.Request) {
	id, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if h.jevConfigSvc == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "jev config is not available"))
		return
	}

	var req dto.UpdateProjectJevConfigRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	p, err := h.jevConfigSvc.UpdateJevConfig(r.Context(), id, req.APIKey, req.BaseURL, req.Model)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.ProjectJevConfigResponse{
		Configured: p.JevConfigured(),
		BaseURL:    p.JevBaseURL,
		Model:      p.JevModel,
	})
}

// TestJevConfig handles POST /projects/:projectId/jev-config/test — sends a
// minimal, throwaway question to this project's currently-stored Jev
// credentials (whatever was last saved via UpdateJevConfig, not whatever the
// caller may have typed but not yet saved) and reports whether Jev answered
// successfully, so a user can verify their key/host/model actually work
// before relying on them for autofill/auto-assign.
func (h *ProjectHandler) TestJevConfig(w http.ResponseWriter, r *http.Request) {
	id, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	p, err := h.svc.GetByID(r.Context(), id)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	client := jev.ClientForProject(p.JevAPIKeySecret, p.JevBaseURL, p.JevModel, h.encryptor)
	if h.jevHTTPClient != nil && client.Enabled() {
		client = client.WithHTTPClient(h.jevHTTPClient)
	}
	if !client.Enabled() {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "Jev is not configured for this project"))
		return
	}

	_, err = client.SystemOne(r.Context(), map[string]any{"ping": "test"}, map[string]jev.Question{
		"connectivity": {
			Type:         jev.TypeNoul,
			Instructions: "This is a connectivity test, not a real decision — answer true.",
		},
	})
	if err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "Could not reach Jev with these credentials: "+err.Error()))
		return
	}

	presenter.OK(w, r, dto.TestJevConfigResponse{Success: true})
}

// DeleteProject handles DELETE /projects/:projectId.
func (h *ProjectHandler) DeleteProject(w http.ResponseWriter, r *http.Request) {
	id, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.Delete(r.Context(), id); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, map[string]any{"message": "project deleted"})
}

// InitiateAvatarUpload handles POST /projects/:projectId/avatar/initiate-upload.
func (h *ProjectHandler) InitiateAvatarUpload(w http.ResponseWriter, r *http.Request) {
	id, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	uploaderID, ok := requireAccountID(w, r)
	if !ok {
		return
	}

	var req dto.InitiateUploadRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	session, err := h.svc.InitiateAvatarUpload(r.Context(), id, req.FileName, req.ContentType, req.FileSize, uploaderID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.UploadSessionFromDomain(session))
}

// CompleteAvatarUpload handles POST /projects/:projectId/avatar/complete-upload.
func (h *ProjectHandler) CompleteAvatarUpload(w http.ResponseWriter, r *http.Request) {
	id, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	var req dto.CompleteAvatarUploadRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	p, err := h.svc.CompleteAvatarUpload(r.Context(), id, req.FileID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, h.toProjectResponse(r.Context(), p))
}

// DeleteAvatar handles DELETE /projects/:projectId/avatar.
func (h *ProjectHandler) DeleteAvatar(w http.ResponseWriter, r *http.Request) {
	id, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	p, err := h.svc.RemoveAvatar(r.Context(), id)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, h.toProjectResponse(r.Context(), p))
}

// --- helpers ----------------------------------------------------------------

func parseProjectID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "projectId"))
	if err != nil {
		return uuid.Nil, apierr.New(apierr.CodeBadRequest, "invalid project id")
	}
	return id, nil
}

// parseTargetProjectID reads the target project of a cross-access grant, named in
// the path of DELETE /projects/:projectId/cross-access/:targetProjectId.
func parseTargetProjectID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "targetProjectId"))
	if err != nil {
		return uuid.Nil, apierr.New(apierr.CodeBadRequest, "invalid target project id")
	}
	return id, nil
}

// optionalProjectID returns the project in the route, or nil on a route that
// is not project-scoped. Handlers mounted twice (workspace and project) use it
// to tighten a shared check only in the project scope.
func optionalProjectID(r *http.Request) *uuid.UUID {
	raw := chi.URLParam(r, "projectId")
	if raw == "" {
		return nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil
	}
	return &id
}

func pagingParams(r *http.Request) (page, pageSize int, err error) {
	page, err = parsePage(r)
	if err != nil {
		return 0, 0, err
	}
	pageSize, err = parsePageSize(r, 20, 100)
	return page, pageSize, err
}
