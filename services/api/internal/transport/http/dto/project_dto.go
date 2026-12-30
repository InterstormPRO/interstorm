package dto

import (
	"time"

	"github.com/google/uuid"

	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
)

// --- Project DTOs -----------------------------------------------------------

// CreateProjectRequest is the body for POST /projects.
type CreateProjectRequest struct {
	Name         string         `json:"name" binding:"required"`
	Description  string         `json:"description"`
	TaskIDPrefix string         `json:"task_id_prefix"`
	Settings     map[string]any `json:"settings"`
	// Type asks for a project kind other than "standard". Only a super admin's
	// request is honored (the handler refuses the field otherwise, see
	// iam.ActionProjectsAccessWrite); an empty value creates a standard project.
	Type string `json:"type,omitempty"`
}

// UpdateProjectRequest is the body for PATCH /projects/:projectId.
type UpdateProjectRequest struct {
	Name         string         `json:"name"`
	Description  string         `json:"description"`
	TaskIDPrefix string         `json:"task_id_prefix"`
	Settings     map[string]any `json:"settings"`
}

// UpdateProjectSectionsRequest is the body for PATCH /projects/:projectId/sections
// — the soft section toggles (growth-plan slice E). Each key is one of
// projectsvc.ProjectSectionKeys ("environments", "mail"); an omitted
// key keeps its current value and an absent section means enabled. The sites
// module is not one of them: it is gated by the super admin's sites_enabled
// flag (migration 000155), so a stored "sites" key is ignored.
type UpdateProjectSectionsRequest struct {
	Sections map[string]bool `json:"sections"`
}

// UpdateProjectAccessRequest is the body for PATCH /projects/:projectId/access
// — the super admin's write over a project's kind and the sites module. A nil
// half leaves that column untouched, so the panel's single block can change
// either without the other.
type UpdateProjectAccessRequest struct {
	Type         *string `json:"type"`
	SitesEnabled *bool   `json:"sites_enabled"`
}

// GrantProjectCrossAccessRequest is the body for POST
// /projects/:projectId/cross-access — one entry of the allow-list a super admin
// builds for a site project (migration 000155). Op is optional and defaults to
// "tasks", the only operation the first cut names.
type GrantProjectCrossAccessRequest struct {
	TargetProjectID uuid.UUID `json:"target_project_id" binding:"required"`
	Op              string    `json:"op,omitempty"`
}

// ProjectCrossAccessResponse is one grant of the allow-list. TargetProjectName
// is resolved by the handler so the panel renders the list without a request per
// row; it stays empty when the target project is gone or unreadable.
type ProjectCrossAccessResponse struct {
	TargetProjectID   uuid.UUID `json:"target_project_id"`
	TargetProjectName string    `json:"target_project_name,omitempty"`
	Op                string    `json:"op"`
	CreatedAt         time.Time `json:"created_at"`
}

// ProjectCrossAccessListResponse wraps the allow-list of one project.
type ProjectCrossAccessListResponse struct {
	Items []ProjectCrossAccessResponse `json:"items"`
}

// CrossAccessTargetResponse is one destination a picker may offer: the project the
// acting project is allowed to write tasks in, named. Op is kept so a surface can
// label the entry once a second operation exists.
type CrossAccessTargetResponse struct {
	ProjectID uuid.UUID `json:"project_id"`
	Name      string    `json:"name"`
	Op        string    `json:"op"`
}

// CrossAccessTargetsResponse is GET /projects/:projectId/cross-access/targets.
// Constrained says the allow-list binds this project — a site project — and so is
// what a writing surface reads to decide between a short list and the ordinary
// project picker. Targets is empty for an unconstrained project: the caller's own
// reach is its IAM there, and nothing narrowed it.
type CrossAccessTargetsResponse struct {
	Constrained bool                        `json:"constrained"`
	Targets     []CrossAccessTargetResponse `json:"targets"`
}

// CrossAccessRosterResponse is GET /projects/:projectId/cross-access/targets/
// :targetProjectId/roster: the answer a writing surface needs to name things
// inside a project its cross-project allow-list already names — who can be
// assigned a task there, which task types and statuses exist. No email
// addresses: a grant lets work be sent there, and the roster widens that only
// to what a destination has to name.
type CrossAccessRosterResponse struct {
	ProjectID uuid.UUID                   `json:"project_id"`
	Name      string                      `json:"name"`
	Members   []CrossAccessRosterMember   `json:"members"`
	TaskTypes []CrossAccessRosterTaskType `json:"task_types"`
	Statuses  []CrossAccessRosterStatus   `json:"statuses"`
}

// CrossAccessRosterMember is one member of the target project: PrincipalID is
// the account id (user, agent or service account) a destination's assignee
// field takes; MemberID is the membership record id that notify recipients and
// member-scoped references name.
type CrossAccessRosterMember struct {
	MemberID    uuid.UUID `json:"member_id"`
	PrincipalID uuid.UUID `json:"principal_id"`
	MemberType  string    `json:"member_type"`
	Name        string    `json:"name"`
	Username    string    `json:"username,omitempty"`
}

// CrossAccessRosterTaskType is one task type of the target project.
type CrossAccessRosterTaskType struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	IsSystem  bool      `json:"is_system"`
	IsDefault bool      `json:"is_default"`
}

// CrossAccessRosterStatus is one workflow status of the target project.
type CrossAccessRosterStatus struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Category  string    `json:"category"`
	IsDefault bool      `json:"is_default"`
}

// ProjectResponse is the public representation of a project.
type ProjectResponse struct {
	ID           uuid.UUID      `json:"id"`
	Name         string         `json:"name"`
	Description  string         `json:"description"`
	TaskIDPrefix string         `json:"task_id_prefix"`
	Settings     map[string]any `json:"settings"`
	// Type/SitesEnabled are the super admin's access fields (migration 000155).
	// They are readable by anyone who can see the project: the web needs them to
	// draw the sites section and the type badge, and neither is a secret —
	// writing them is what is gated.
	Type         string `json:"type"`
	SitesEnabled bool   `json:"sites_enabled"`
	// JevConfigured/JevBaseURL/JevModel describe this project's Jev setup
	// without ever exposing the API key itself (same has_*-boolean
	// convention as AgentResponse's has_cli_api_key etc.) — see
	// projectdom.Project.JevAPIKeySecret's doc comment.
	JevConfigured bool   `json:"jev_configured"`
	JevBaseURL    string `json:"jev_base_url"`
	JevModel      string `json:"jev_model"`
	// AvatarURL/AvatarThumbURL are presigned GET URLs, populated by the
	// handler (not this mapper) via attachmentdom.AvatarService — nil when
	// no avatar has been uploaded.
	AvatarURL      *string    `json:"avatar_url,omitempty"`
	AvatarThumbURL *string    `json:"avatar_thumb_url,omitempty"`
	CreatedBy      *uuid.UUID `json:"created_by,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
}

// WorkspaceStatsResponse is the public representation of workspace-level
// statistics shown on the authenticated home page.
type WorkspaceStatsResponse struct {
	OpenTaskCount   int64 `json:"open_task_count"`
	TeamMemberCount int64 `json:"team_member_count"`
	AIAgentCount    int64 `json:"ai_agent_count"`
}

// ProjectFromEntity maps a domain Project to a ProjectResponse DTO.
func ProjectFromEntity(p *projectdom.Project) ProjectResponse {
	settings := p.Settings
	if settings == nil {
		settings = map[string]any{}
	}
	projectType := p.Type
	if projectType == "" {
		projectType = projectdom.ProjectTypeStandard
	}
	return ProjectResponse{
		ID:            p.ID,
		Name:          p.Name,
		Description:   p.Description,
		TaskIDPrefix:  p.TaskIDPrefix,
		Settings:      settings,
		Type:          projectType,
		SitesEnabled:  p.SitesEnabled,
		JevConfigured: p.JevConfigured(),
		JevBaseURL:    p.JevBaseURL,
		JevModel:      p.JevModel,
		CreatedBy:     p.CreatedBy,
		CreatedAt:     p.CreatedAt,
	}
}

// UpdateProjectJevConfigRequest is the body for PATCH
// /projects/:projectId/jev-config. Each field is independently optional
// (nil = leave unchanged); ApiKey's zero value is the empty string, so an
// explicit "" clears/disables Jev for this project — see projectsvc.
// Service.UpdateJevConfig.
type UpdateProjectJevConfigRequest struct {
	APIKey  *string `json:"api_key"`
	BaseURL *string `json:"base_url"`
	Model   *string `json:"model"`
}

// ProjectJevConfigResponse is the response for both PATCH and (via
// ProjectResponse) GET reads of a project's Jev setup. The API key itself
// is never included.
type ProjectJevConfigResponse struct {
	Configured bool   `json:"configured"`
	BaseURL    string `json:"base_url"`
	Model      string `json:"model"`
}

// TestJevConfigResponse is the response for POST
// /projects/:projectId/jev-config/test — a successful response means Jev
// answered the throwaway connectivity question, i.e. this project's stored
// credentials/host/model actually work.
type TestJevConfigResponse struct {
	Success bool `json:"success"`
}

// CursorProjectMembersResponse is a keyset-paginated page of project members.
// NextCursor is nil when this is the last page.
type CursorProjectMembersResponse struct {
	Items      []ProjectMemberResponse `json:"items"`
	PageSize   int                     `json:"page_size"`
	NextCursor *string                 `json:"next_cursor"`
	// TotalCount is how many members match the filters across all pages. It
	// is set on the first page only (no cursor) and omitted afterwards.
	TotalCount *int64 `json:"total_count,omitempty"`
}
