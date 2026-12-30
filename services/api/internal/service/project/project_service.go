// Package projectsvc implements project management application services.
package projectsvc

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/bootstrap/defaultroles"
	accountdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/account"
	agentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/agent"
	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/secret"
	activitysvc "github.com/InterstormPRO/interstorm/services/api/internal/service/activity"
)

// prefixRe validates that a task ID prefix contains only uppercase letters and digits.
var prefixRe = regexp.MustCompile(`^[A-Z0-9]{1,10}$`)

// validatePrefix returns ErrPrefixInvalid if the provided prefix is non-empty
// but does not match the allowed pattern.
func validatePrefix(p string) error {
	if p != "" && !prefixRe.MatchString(p) {
		return projectdom.ErrPrefixInvalid
	}
	return nil
}

// suggestPrefix derives an ASCII prefix using the same word boundaries as the
// create form. Non-ASCII names fall back to PROJ so automatic creation always
// produces a valid key. Create allocates a free suffix using the unique index.
func suggestPrefix(name string) string {
	clean := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return ' '
	}, name)
	words := strings.Fields(clean)
	if len(words) == 0 {
		return "PROJ"
	}
	if len(words) == 1 {
		return strings.ToUpper(words[0][:min(4, len(words[0]))])
	}
	var prefix strings.Builder
	for _, word := range words[:min(4, len(words))] {
		prefix.WriteByte(word[0])
	}
	return strings.ToUpper(prefix.String())
}

// taskBootstrapper is the minimal persistence interface the project service
// needs to seed default task types and statuses at project creation time.
type taskBootstrapper interface {
	CreateTaskType(ctx context.Context, t *taskdom.TaskType) error
	CreateTaskStatus(ctx context.Context, s *taskdom.TaskStatus) error
}

// agentLookup is the minimal interface AddMember needs to validate and
// resolve an agent being invited into a project. Satisfied directly by
// *postgres.AgentRepository — this package depends only on the small
// agentdom domain type, not on the agentsvc service package, so there is no
// import cycle with agentsvc (which itself depends on projectsvc for member
// cache invalidation).
type agentLookup interface {
	FindAgentByID(ctx context.Context, id uuid.UUID) (*agentdom.Agent, error)
}

// Service is the concrete implementation of projectdom.Service.
type Service struct {
	repo     projectdom.Repository
	taskRepo taskBootstrapper
	agents   agentLookup
	// serviceAccounts resolves a service account being invited into a project.
	serviceAccounts serviceAccountLookup
	avatarSvc       attachmentdom.AvatarService
	encryptor       *secret.Encryptor
	activity        activitysvc.Recorder
	// roles is told which roles' attachments changed (see roleGrantsChanged).
	roles RoleInvalidator
	// onDelete runs after a project is deleted, to release what other services
	// hold for it (Git connections). Best effort: the project is gone either way.
	onDelete func(ctx context.Context, id uuid.UUID)
}

// RoleInvalidator drops cached role policies; *iam.Authorizer implements it.
type RoleInvalidator interface {
	Invalidate(roleIDs ...string)
}

// WithRoleInvalidator wires in the policy cache invalidation called after
// role attachments change (a member or agent added to a project).
func (s *Service) WithRoleInvalidator(inv RoleInvalidator) *Service {
	s.roles = inv
	return s
}

// WithDeleteHook sets a callback run after a project is deleted.
func (s *Service) WithDeleteHook(fn func(ctx context.Context, id uuid.UUID)) *Service {
	s.onDelete = fn
	return s
}

// roleGrantsChanged tells the policy cache which roles gained an attachment.
// Called after the transaction that wrote the attachments has committed.
func (s *Service) roleGrantsChanged(roleIDs []uuid.UUID) {
	if s.roles == nil || len(roleIDs) == 0 {
		return
	}
	ids := make([]string, 0, len(roleIDs))
	for _, id := range roleIDs {
		ids = append(ids, id.String())
	}
	s.roles.Invalidate(ids...)
}

// accessRevoked tells the policy cache that an account lost its project
// attachments (a removed member) or that a whole project is gone. Which roles it held does not matter to the subscribers (the
// announcement means "recheck everyone"), so no ids are passed. Called after
// the removal has committed.
func (s *Service) accessRevoked() {
	if s.roles == nil {
		return
	}
	s.roles.Invalidate()
}

// New returns a configured project service.
func New(repo projectdom.Repository, taskRepo taskBootstrapper, agents agentLookup) *Service {
	return &Service{repo: repo, taskRepo: taskRepo, agents: agents, activity: activitysvc.Discard}
}

// serviceAccountLookup is the part of the service account repository that
// inviting one into a project needs.
type serviceAccountLookup interface {
	FindByID(ctx context.Context, id uuid.UUID) (*accountdom.Account, error)
}

// WithServiceAccounts enables inviting service accounts into projects.
func (s *Service) WithServiceAccounts(lookup serviceAccountLookup) *Service {
	s.serviceAccounts = lookup
	return s
}

// WithAvatarService configures avatar upload support.
func (s *Service) WithAvatarService(svc attachmentdom.AvatarService) *Service {
	s.avatarSvc = svc
	return s
}

// WithEncryptor configures at-rest encryption for a project's Jev API key
// (Project.JevAPIKeySecret) — the same *secret.Encryptor instance used for
// agents.llm_api_key_secret, reused verbatim (see bootstrap/app.go).
func (s *Service) WithEncryptor(enc *secret.Encryptor) *Service {
	s.encryptor = enc
	return s
}

// encryptJevKey mirrors agentsvc.Service.encryptKey exactly: a nil
// encryptor (ENCRYPTION_KEY unset) falls back to storing the plaintext
// unchanged rather than erroring, and an empty key is never encrypted —
// there's nothing to protect and "" must stay recognizable as "not
// configured" (see Project.JevConfigured). Decryption for actual use
// against the Jev API happens at the call site via the same
// *secret.Encryptor instance — see platform/jev.ClientForProject.
func (s *Service) encryptJevKey(plaintext string) (string, error) {
	if s.encryptor == nil || plaintext == "" {
		return plaintext, nil
	}
	return s.encryptor.Encrypt(plaintext)
}

// UpdateJevConfig sets a project's Jev credentials. Each of apiKey/baseURL/
// model is independently optional (nil = leave unchanged); apiKey's zero
// value is the empty string, so passing a non-nil empty string explicitly
// clears/disables Jev for this project, mirroring agentsvc.Service's
// UpdateAgent semantics for LLMAPIKey.
func (s *Service) UpdateJevConfig(ctx context.Context, projectID uuid.UUID, apiKey, baseURL, model *string) (*projectdom.Project, error) {
	p, err := s.repo.FindByID(ctx, projectID)
	if err != nil {
		return nil, err
	}

	newKeySecret := p.JevAPIKeySecret
	if apiKey != nil {
		encrypted, err := s.encryptJevKey(strings.TrimSpace(*apiKey))
		if err != nil {
			return nil, fmt.Errorf("project svc: encrypt jev api key: %w", err)
		}
		newKeySecret = encrypted
	}
	newBaseURL := p.JevBaseURL
	if baseURL != nil {
		newBaseURL = strings.TrimSpace(*baseURL)
	}
	newModel := p.JevModel
	if model != nil {
		newModel = strings.TrimSpace(*model)
	}

	if err := s.repo.UpdateJevConfig(ctx, projectID, newKeySecret, newBaseURL, newModel); err != nil {
		return nil, err
	}
	p.JevAPIKeySecret = newKeySecret
	p.JevBaseURL = newBaseURL
	p.JevModel = newModel
	// Names the change only — never the key or its ciphertext.
	s.record(ctx, p.ID, events.EntityProject, p.ID, TopicProjectUpdated, map[string]any{
		"name":    p.Name,
		"changes": []string{"jev_config"},
	})
	return p, nil
}

// ErrAvatarServiceRequired indicates a missing AvatarService dependency when
// an avatar-upload path is invoked.
var ErrAvatarServiceRequired = errors.New("project svc: avatar service required")

// List returns a page of projects and the total count.
func (s *Service) List(ctx context.Context, page, pageSize int) ([]*projectdom.Project, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	offset := (page - 1) * pageSize
	return s.repo.List(ctx, offset, pageSize)
}

// ListAccessible returns only the projects the given user is a member of.
func (s *Service) ListAccessible(ctx context.Context, accountID uuid.UUID, page, pageSize int) ([]*projectdom.Project, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	offset := (page - 1) * pageSize
	return s.repo.ListAccessible(ctx, accountID, offset, pageSize)
}

// GetByID returns the project with the given ID.
func (s *Service) GetByID(ctx context.Context, id uuid.UUID) (*projectdom.Project, error) {
	return s.repo.FindByID(ctx, id)
}

// Create defines and persists a new project. In the same transaction the
// project gets its default roles (the embedded templates Admin, Analyst,
// Editor and Viewer, instantiated as roles owned by the project, with the
// project's id in their policies) and the creator becomes a member holding
// the Admin role inside the project.
func (s *Service) Create(ctx context.Context, in projectdom.CreateProjectInput) (*projectdom.Project, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, projectdom.ErrNameInvalid
	}

	prefix := strings.ToUpper(strings.TrimSpace(in.TaskIDPrefix))
	autoPrefix := prefix == ""
	if autoPrefix {
		prefix = suggestPrefix(name)
	}
	if err := validatePrefix(prefix); err != nil {
		return nil, err
	}

	now := time.Now()
	p := &projectdom.Project{
		ID:           uuid.New(),
		Name:         name,
		Description:  strings.TrimSpace(in.Description),
		TaskIDPrefix: prefix,
		Settings:     cloneSettings(in.Settings),
		Type:         strings.TrimSpace(in.Type),
		CreatedBy:    in.CreatedBy,
		CreatedAt:    now,
	}
	if p.Type == "" {
		p.Type = projectdom.ProjectTypeStandard
	}
	if p.Type != projectdom.ProjectTypeStandard && p.Type != projectdom.ProjectTypeSite {
		return nil, projectdom.ErrTypeInvalid
	}
	// The site kind switches the sites module on once (the handler is what
	// restricts the kind to a super admin); afterwards the flag is independent.
	p.SitesEnabled = p.Type == projectdom.ProjectTypeSite

	setup := projectdom.ProjectSetup{Creator: in.CreatedBy, CreatorRole: defaultroles.ProjectAdmin}
	for _, r := range defaultroles.Instantiate(p.ID) {
		setup.Roles = append(setup.Roles, projectdom.SetupRole{
			Name: r.Name, Description: r.Description, Policy: r.Policy, System: r.System,
		})
	}
	// The index is the arbiter: a preflight availability check alone races.
	// Each failed Create rolls its transaction back, including role/member setup.
	for suffix := int64(2); ; suffix++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		err := s.repo.Create(ctx, p, setup)
		if err == nil {
			break
		}
		if !autoPrefix || !errors.Is(err, projectdom.ErrPrefixTaken) {
			return nil, err
		}
		digits := strconv.FormatInt(suffix, 10)
		if len(digits) > 10 {
			return nil, projectdom.ErrPrefixTaken
		}
		base := prefix
		if len(base)+len(digits) > 10 {
			base = base[:10-len(digits)]
		}
		p.TaskIDPrefix = base + digits
	}

	// Bootstrap default task types and statuses.
	if s.taskRepo != nil {
		if err := s.seedDefaultTaskTypes(ctx, p.ID, now); err != nil {
			return nil, err
		}
		if err := s.seedDefaultTaskStatuses(ctx, p.ID, now); err != nil {
			return nil, err
		}
	}

	return p, nil
}

func ptr[T any](v T) *T { return &v }

// seedDefaultTaskTypes creates the built-in task types for a new project.
// The "Task" type is the default. Epic is system-managed and read-only.
func (s *Service) seedDefaultTaskTypes(ctx context.Context, projectID uuid.UUID, now time.Time) error {
	defaults := []*taskdom.TaskType{
		{ID: uuid.New(), ProjectID: projectID, Name: "Task", Icon: ptr("CheckSquare"), Color: ptr("#3b82f6"), Description: ptr("A general work item that needs to be completed"), IsDefault: true, CreatedAt: now, UpdatedAt: now},
		{ID: uuid.New(), ProjectID: projectID, Name: "Bug", Icon: ptr("Bug"), Color: ptr("#ef4444"), Description: ptr("An issue or defect that needs to be fixed"), CreatedAt: now, UpdatedAt: now},
		{ID: uuid.New(), ProjectID: projectID, Name: "Story", Icon: ptr("BookOpen"), Color: ptr("#22c55e"), Description: ptr("A user-facing feature or requirement"), CreatedAt: now, UpdatedAt: now},
		{ID: uuid.New(), ProjectID: projectID, Name: "Epic", Icon: ptr("Layers"), Color: ptr("#a855f7"), Description: ptr("A large body of work that can be broken down into smaller tasks"), IsSystem: true, CreatedAt: now, UpdatedAt: now},
	}
	for _, tt := range defaults {
		if err := s.taskRepo.CreateTaskType(ctx, tt); err != nil {
			return err
		}
	}
	return nil
}

// seedDefaultTaskStatuses creates the five built-in task statuses for a new
// project. Refinement comes first: it holds draft tasks (see
// docs/ai-agent/pm-agent.md); Backlog stays the default status.
func (s *Service) seedDefaultTaskStatuses(ctx context.Context, projectID uuid.UUID, now time.Time) error {
	defaults := []*taskdom.TaskStatus{
		{ID: uuid.New(), ProjectID: projectID, Name: "Refinement", Color: ptr("#a855f7"), Position: 1, Category: taskdom.StatusCategoryRefinement, CreatedAt: now, UpdatedAt: now},
		{ID: uuid.New(), ProjectID: projectID, Name: "Backlog", Color: ptr("#64748b"), Position: 2, Category: taskdom.StatusCategoryBacklog, IsDefault: true, CreatedAt: now, UpdatedAt: now},
		{ID: uuid.New(), ProjectID: projectID, Name: "Todo", Color: ptr("#eab308"), Position: 3, Category: taskdom.StatusCategoryTodo, CreatedAt: now, UpdatedAt: now},
		{ID: uuid.New(), ProjectID: projectID, Name: "In Progress", Color: ptr("#3b82f6"), Position: 4, Category: taskdom.StatusCategoryInProgress, CreatedAt: now, UpdatedAt: now},
		{ID: uuid.New(), ProjectID: projectID, Name: "Done", Color: ptr("#22c55e"), Position: 5, Category: taskdom.StatusCategoryDone, CreatedAt: now, UpdatedAt: now},
	}
	for _, ts := range defaults {
		if err := s.taskRepo.CreateTaskStatus(ctx, ts); err != nil {
			return err
		}
	}
	return nil
}

// Update modifies an existing project's mutable fields.
func (s *Service) Update(ctx context.Context, id uuid.UUID, in projectdom.UpdateProjectInput) (*projectdom.Project, error) {
	p, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}

	name := strings.TrimSpace(in.Name)
	if name != "" {
		p.Name = name
	}
	desc := strings.TrimSpace(in.Description)
	if desc != "" {
		p.Description = desc
	}
	if rawPrefix := strings.ToUpper(strings.TrimSpace(in.TaskIDPrefix)); rawPrefix != "" {
		if err := validatePrefix(rawPrefix); err != nil {
			return nil, err
		}
		p.TaskIDPrefix = rawPrefix
	}
	if in.Settings != nil {
		p.Settings = cloneSettings(in.Settings)
	}

	if err := s.repo.Update(ctx, p); err != nil {
		return nil, err
	}
	s.record(ctx, p.ID, events.EntityProject, p.ID, TopicProjectUpdated, map[string]any{
		"name":    p.Name,
		"changes": projectChangedFields(in),
	})
	return p, nil
}

// ProjectSectionKeys are the project sections whose sidebar visibility is a
// soft toggle in the project's settings (growth-plan slice E): a false value
// hides the nav entry, nothing else — API routes, data, live deploys and lead
// webhooks keep working, and a direct URL still opens the page. An absent key
// means enabled, so existing projects need no migration.
//
// 'sites' is not one of them (migration 000155): its module is gated by the
// super admin's projects.sites_enabled flag, which refuses the API rather than
// only hiding the tab, so the soft key would be a second, weaker source of
// truth. A stored "sites" value is ignored.
var ProjectSectionKeys = []string{"environments", "mail"}

// UpdateSections flips the soft section toggles stored under the project's
// settings["sections"] map. It merges rather than replaces: keys the caller
// omits keep their current value, and any other settings key is untouched.
// Naming a section outside ProjectSectionKeys is ErrSectionsInvalid.
func (s *Service) UpdateSections(ctx context.Context, id uuid.UUID, sections map[string]bool) (*projectdom.Project, error) {
	p, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	for name := range sections {
		known := false
		for _, key := range ProjectSectionKeys {
			if name == key {
				known = true
				break
			}
		}
		if !known {
			return nil, projectdom.ErrSectionsInvalid
		}
	}
	if len(sections) == 0 {
		return p, nil
	}

	next := make(map[string]any, len(sections)+2)
	if current, ok := p.Settings["sections"].(map[string]any); ok {
		for k, v := range current {
			next[k] = v
		}
	}
	for k, v := range sections {
		next[k] = v
	}
	if p.Settings == nil {
		p.Settings = map[string]any{}
	}
	p.Settings["sections"] = next

	if err := s.repo.Update(ctx, p); err != nil {
		return nil, err
	}
	s.record(ctx, p.ID, events.EntityProject, p.ID, TopicProjectUpdated, map[string]any{
		"name":    p.Name,
		"changes": []string{"sections"},
	})
	return p, nil
}

// UpdateAccess writes the super-admin half of the project: its kind and the
// sites module flag. Assigning the site kind switches the module on once; the
// caller may still turn the flag off afterwards, and taking the kind back
// leaves the project's sites and their data untouched — the module gate is what
// decides whether they are reachable.
func (s *Service) UpdateAccess(ctx context.Context, id uuid.UUID, in projectdom.UpdateAccessInput) (*projectdom.Project, error) {
	p, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	newType := p.Type
	if in.Type != nil {
		newType = strings.TrimSpace(*in.Type)
		if newType == "" {
			newType = projectdom.ProjectTypeStandard
		}
		if newType != projectdom.ProjectTypeStandard && newType != projectdom.ProjectTypeSite {
			return nil, projectdom.ErrTypeInvalid
		}
	}
	newSites := p.SitesEnabled
	if newType == projectdom.ProjectTypeSite && in.Type != nil && p.Type != projectdom.ProjectTypeSite {
		// The kind switches the module on once, unless the request names the
		// flag explicitly — an admin pausing a site in the same write means it.
		newSites = true
	}
	if in.SitesEnabled != nil {
		newSites = *in.SitesEnabled
	}
	if newType == p.Type && newSites == p.SitesEnabled {
		return p, nil
	}

	sites := newSites
	typ := newType
	if err := s.repo.UpdateAccess(ctx, id, &typ, &sites); err != nil {
		return nil, err
	}
	p.Type = newType
	p.SitesEnabled = newSites

	var changes []string
	if typ != "" {
		changes = append(changes, "type")
	}
	changes = append(changes, "sites_enabled")
	s.record(ctx, p.ID, events.EntityProject, p.ID, TopicProjectUpdated, map[string]any{
		"name":    p.Name,
		"changes": changes,
	})
	return p, nil
}

// SitesEnabled reports whether the project's sites module is on. A project that
// cannot be read answers the closed state, so a gate never fails open on a
// deleted or missing row.
func (s *Service) SitesEnabled(ctx context.Context, id uuid.UUID) (bool, error) {
	p, err := s.repo.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, projectdom.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	return p.SitesEnabled, nil
}

// ListCrossAccess returns the project's cross-project allow-list.
func (s *Service) ListCrossAccess(ctx context.Context, projectID uuid.UUID) ([]*projectdom.CrossAccess, error) {
	return s.repo.ListCrossAccess(ctx, projectID)
}

// GrantCrossAccess adds one target project to the allow-list. The target has to
// exist: a dangling grant would read as a permission for a project nobody can
// see. Granting the same pair twice is idempotent.
func (s *Service) GrantCrossAccess(ctx context.Context, grant *projectdom.CrossAccess) (*projectdom.CrossAccess, error) {
	if grant.Op == "" {
		grant.Op = projectdom.CrossOpTasks
	}
	if !projectdom.ValidCrossOp(grant.Op) {
		return nil, projectdom.ErrCrossAccessOpInvalid
	}
	if grant.ProjectID == grant.TargetProjectID {
		return nil, projectdom.ErrCrossAccessSelf
	}
	if _, err := s.repo.FindByID(ctx, grant.TargetProjectID); err != nil {
		if errors.Is(err, projectdom.ErrNotFound) {
			return nil, projectdom.ErrCrossAccessTargetMissing
		}
		return nil, err
	}
	if grant.ID == uuid.Nil {
		grant.ID = uuid.New()
	}
	if grant.CreatedAt.IsZero() {
		grant.CreatedAt = time.Now()
	}
	return s.repo.GrantCrossAccess(ctx, grant)
}

// RevokeCrossAccess removes one grant from the allow-list.
func (s *Service) RevokeCrossAccess(ctx context.Context, projectID, targetProjectID uuid.UUID, op string) error {
	if op == "" {
		op = projectdom.CrossOpTasks
	}
	if !projectdom.ValidCrossOp(op) {
		return projectdom.ErrCrossAccessOpInvalid
	}
	return s.repo.RevokeCrossAccess(ctx, projectID, targetProjectID, op)
}

// CanCrossProject reports the project-side half of a cross-project write: the
// acting project must carry the site kind and hold a grant naming the target.
// The caller still has to authorize the acting account's action inside the
// target project — both halves are required.
func (s *Service) CanCrossProject(ctx context.Context, projectID, targetProjectID uuid.UUID, op string) (bool, error) {
	if op == "" {
		op = projectdom.CrossOpTasks
	}
	if projectID == targetProjectID || !projectdom.ValidCrossOp(op) {
		return false, nil
	}
	p, err := s.repo.FindByID(ctx, projectID)
	if err != nil {
		if errors.Is(err, projectdom.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	if !p.IsSiteType() {
		return false, nil
	}
	return s.repo.HasCrossAccess(ctx, projectID, targetProjectID, op)
}

// EnsureCrossProject is CanCrossProject turned into a decision instead of a flag.
// Writing in one's own project is never gated; a project outside the site kind
// keeps the reach its members' and agents' IAM gives it, which is the behavior the
// allow-list did not change; a site project needs the grant naming the target. An
// unreadable acting project fails closed — a refusal the super admin can see and
// fix is cheaper than a task that landed in the wrong place.
func (s *Service) EnsureCrossProject(ctx context.Context, projectID, targetProjectID uuid.UUID, op string) error {
	if projectID == targetProjectID {
		return nil
	}
	if op == "" {
		op = projectdom.CrossOpTasks
	}
	if !projectdom.ValidCrossOp(op) {
		return projectdom.ErrCrossProjectNotAllowed
	}
	p, err := s.repo.FindByID(ctx, projectID)
	if err != nil {
		if errors.Is(err, projectdom.ErrNotFound) {
			return projectdom.ErrCrossProjectNotAllowed
		}
		return err
	}
	if !p.IsSiteType() {
		return nil
	}
	allowed, err := s.repo.HasCrossAccess(ctx, projectID, targetProjectID, op)
	if err != nil {
		return err
	}
	if !allowed {
		return projectdom.ErrCrossProjectNotAllowed
	}
	return nil
}

// CrossAccessTargets answers the pickers that offer a cross-project target: is the
// list binding this project at all, and which projects does it name. A site keeps
// its grants in one small super-admin-typed list, so each target is read by id
// rather than joined; a target whose project is gone is dropped instead of
// answered, because the grant cannot be used and must not be offered.
func (s *Service) CrossAccessTargets(ctx context.Context, projectID uuid.UUID) (*projectdom.CrossAccessView, error) {
	p, err := s.repo.FindByID(ctx, projectID)
	if err != nil {
		return nil, err
	}
	view := &projectdom.CrossAccessView{Constrained: p.IsSiteType()}
	if !view.Constrained {
		return view, nil
	}
	grants, err := s.repo.ListCrossAccess(ctx, projectID)
	if err != nil {
		return nil, err
	}
	for _, grant := range grants {
		target, err := s.repo.FindByID(ctx, grant.TargetProjectID)
		if err != nil {
			if errors.Is(err, projectdom.ErrNotFound) {
				continue
			}
			return nil, err
		}
		view.Targets = append(view.Targets, projectdom.CrossProjectTarget{
			ProjectID: target.ID,
			Name:      target.Name,
			Op:        grant.Op,
		})
	}
	return view, nil
}

// projectChangedFields lists the fields an update touched, for the activity
// log. Settings are not diffed — the log only says they changed.
func projectChangedFields(in projectdom.UpdateProjectInput) []string {
	var out []string
	if strings.TrimSpace(in.Name) != "" {
		out = append(out, "name")
	}
	if strings.TrimSpace(in.Description) != "" {
		out = append(out, "description")
	}
	if strings.TrimSpace(in.TaskIDPrefix) != "" {
		out = append(out, "task_id_prefix")
	}
	if in.Settings != nil {
		out = append(out, "settings")
	}
	return out
}

// Delete soft-deletes a project by setting deleted_at.
func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	_, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if err := s.repo.Delete(ctx, id); err != nil {
		return err
	}
	if s.onDelete != nil {
		s.onDelete(ctx, id)
	}
	// Every member's sockets in the project must leave its rooms.
	s.accessRevoked()
	return nil
}

// InitiateAvatarUpload starts an avatar upload for the project.
func (s *Service) InitiateAvatarUpload(ctx context.Context, projectID uuid.UUID, fileName, contentType string, fileSize int64, uploadedBy uuid.UUID) (*attachmentdom.UploadSession, error) {
	if s.avatarSvc == nil {
		return nil, ErrAvatarServiceRequired
	}
	if _, err := s.repo.FindByID(ctx, projectID); err != nil {
		return nil, err
	}
	return s.avatarSvc.InitiateAvatarUpload(ctx, attachmentdom.AvatarUploadInput{
		OwnerKind:   attachmentdom.AvatarOwnerProject,
		OwnerID:     projectID,
		FileName:    fileName,
		ContentType: contentType,
		FileSize:    fileSize,
		UploadedBy:  uploadedBy,
	})
}

// CompleteAvatarUpload finishes an avatar upload, replacing any previous avatar.
func (s *Service) CompleteAvatarUpload(ctx context.Context, projectID, fileID uuid.UUID) (*projectdom.Project, error) {
	if s.avatarSvc == nil {
		return nil, ErrAvatarServiceRequired
	}
	p, err := s.repo.FindByID(ctx, projectID)
	if err != nil {
		return nil, err
	}

	keys, err := s.avatarSvc.CompleteAvatarUpload(ctx, attachmentdom.AvatarCompleteInput{
		OwnerKind: attachmentdom.AvatarOwnerProject,
		OwnerID:   projectID,
		FileID:    fileID,
	})
	if err != nil {
		return nil, err
	}

	oldKey, oldThumbKey := p.AvatarKey, p.AvatarThumbKey
	p.AvatarKey = &keys.Key
	p.AvatarThumbKey = &keys.ThumbKey
	if err := s.repo.Update(ctx, p); err != nil {
		return nil, err
	}

	s.avatarSvc.DeleteAvatarObjects(ctx, oldKey, oldThumbKey)
	return p, nil
}

// RemoveAvatar clears the project's avatar, deleting the underlying objects.
func (s *Service) RemoveAvatar(ctx context.Context, projectID uuid.UUID) (*projectdom.Project, error) {
	if s.avatarSvc == nil {
		return nil, ErrAvatarServiceRequired
	}
	p, err := s.repo.FindByID(ctx, projectID)
	if err != nil {
		return nil, err
	}

	oldKey, oldThumbKey := p.AvatarKey, p.AvatarThumbKey
	if oldKey == nil && oldThumbKey == nil {
		return p, nil
	}
	p.AvatarKey = nil
	p.AvatarThumbKey = nil
	if err := s.repo.Update(ctx, p); err != nil {
		return nil, err
	}

	s.avatarSvc.DeleteAvatarObjects(ctx, oldKey, oldThumbKey)
	return p, nil
}

func cloneSettings(in map[string]any) map[string]any {
	if in == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
