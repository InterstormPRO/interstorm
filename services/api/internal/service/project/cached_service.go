package projectsvc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/cache"
)

// CachedService decorates a projectdom.Service with a Valkey/Redis-backed
// cache.
//
// # What is cached
//
//   - GetByID        – project detail; keyed by project ID.
//   - ListAllMembers    – project member list; keyed by project ID.
//
// List/ListAccessible are NOT cached because they are paginated, potentially
// user-scoped, and have high result-set cardinality.
//
// Cache errors are non-fatal: read errors fall through to the real service;
// write/delete errors are logged so mutations always succeed.
type CachedService struct {
	svc        projectdom.Service
	jevConfig  projectJevConfigWriter
	sections   projectSectionsWriter
	access     projectAccessWriter
	st         *cache.Store
	projectTTL time.Duration
	log        *slog.Logger
}

// projectJevConfigWriter is the one method this decorator adds on top of
// projectdom.Service. UpdateJevConfig is deliberately absent from that
// interface (see the handler's WithProjectJevConfigService doc comment), so
// it's picked up here by assertion against the concrete service rather than
// by widening projectdom.Service and every mock implementing it.
type projectJevConfigWriter interface {
	UpdateJevConfig(ctx context.Context, projectID uuid.UUID, apiKey, baseURL, model *string) (*projectdom.Project, error)
}

// projectSectionsWriter is the same trick for the soft section toggles
// (growth-plan slice E): UpdateSections lives on the concrete service and is
// picked up by assertion here, so projectdom.Service and its mocks stay
// untouched. The wrapper's job is the cache drop — the sidebar reads the
// project through GetByID, so a toggle that didn't invalidate would leave the
// nav stale for up to projectTTL.
type projectSectionsWriter interface {
	UpdateSections(ctx context.Context, projectID uuid.UUID, sections map[string]bool) (*projectdom.Project, error)
}

// projectAccessWriter is the same assertion trick for the super admin's access
// surface (migration 000155): the project's kind, the sites module flag and the
// cross-project allow-list. They stay off projectdom.Service so its mocks and
// the cached wrapper's contract don't widen; the handler and the site/task gates
// name the methods they need.
type projectAccessWriter interface {
	UpdateAccess(ctx context.Context, projectID uuid.UUID, in projectdom.UpdateAccessInput) (*projectdom.Project, error)
	ListCrossAccess(ctx context.Context, projectID uuid.UUID) ([]*projectdom.CrossAccess, error)
	GrantCrossAccess(ctx context.Context, grant *projectdom.CrossAccess) (*projectdom.CrossAccess, error)
	RevokeCrossAccess(ctx context.Context, projectID, targetProjectID uuid.UUID, op string) error
	CanCrossProject(ctx context.Context, projectID, targetProjectID uuid.UUID, op string) (bool, error)
	EnsureCrossProject(ctx context.Context, projectID, targetProjectID uuid.UUID, op string) error
	CrossAccessTargets(ctx context.Context, projectID uuid.UUID) (*projectdom.CrossAccessView, error)
}

// ErrJevConfigUnsupported is returned by UpdateJevConfig when the service
// this decorator wraps doesn't implement projectJevConfigWriter. Only the
// concrete production service does; test doubles that don't care about Jev
// credentials can leave it unimplemented.
var ErrJevConfigUnsupported = errors.New("project svc: jev config updates are not supported by the underlying service")

// ErrSectionsUnsupported is returned by UpdateSections when the wrapped
// service doesn't implement projectSectionsWriter — same convention as
// ErrJevConfigUnsupported.
var ErrSectionsUnsupported = errors.New("project svc: section toggles are not supported by the underlying service")

// ErrAccessUnsupported is returned by the super-admin access methods when the
// wrapped service doesn't implement projectAccessWriter — same convention as
// ErrSectionsUnsupported.
var ErrAccessUnsupported = errors.New("project svc: project access updates are not supported by the underlying service")

// NewCachedService wraps svc with a caching layer backed by st.
//
//   - projectTTL governs project detail and member data.
//
// Pass zero to disable caching.
// log receives non-fatal cache warnings.
func NewCachedService(svc projectdom.Service, st *cache.Store, projectTTL time.Duration, log *slog.Logger) *CachedService {
	// UpdateJevConfig isn't part of projectdom.Service, so it's picked up by
	// assertion — production passes the concrete service, which has it; test
	// doubles that don't care simply leave it unset and UpdateJevConfig then
	// reports ErrJevConfigUnsupported.
	config, _ := svc.(projectJevConfigWriter)
	sec, _ := svc.(projectSectionsWriter)
	acc, _ := svc.(projectAccessWriter)
	return &CachedService{
		svc:        svc,
		jevConfig:  config,
		sections:   sec,
		access:     acc,
		st:         st,
		projectTTL: projectTTL,
		log:        log,
	}
}

// --- cache key helpers -------------------------------------------------------

func projectKey(id uuid.UUID) string {
	return fmt.Sprintf("project:%s", id)
}

func membersKey(projectID uuid.UUID) string {
	return fmt.Sprintf("project:%s:members", projectID)
}

// --- Project -----------------------------------------------------------------

// List delegates directly to the underlying service (not cached).
func (c *CachedService) List(ctx context.Context, page, pageSize int) ([]*projectdom.Project, int64, error) {
	return c.svc.List(ctx, page, pageSize)
}

// ListAccessible delegates directly to the underlying service (not cached).
func (c *CachedService) ListAccessible(ctx context.Context, accountID uuid.UUID, page, pageSize int) ([]*projectdom.Project, int64, error) {
	return c.svc.ListAccessible(ctx, accountID, page, pageSize)
}

// GetByID returns a project by its ID, reading from cache when available and
// populating it on a miss.
func (c *CachedService) GetByID(ctx context.Context, id uuid.UUID) (*projectdom.Project, error) {
	if c.projectTTL == 0 {
		return c.svc.GetByID(ctx, id)
	}
	key := projectKey(id)
	var result projectdom.Project
	if ok, err := c.st.Get(ctx, key, &result); ok {
		return &result, nil
	} else if err != nil {
		c.log.WarnContext(ctx, "cache: GetProject get", "err", err)
	}

	p, err := c.svc.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := c.st.Set(ctx, key, p, c.projectTTL); err != nil {
		c.log.WarnContext(ctx, "cache: GetProject set", "err", err)
	}
	return p, nil
}

// Create delegates directly to the underlying service (not cached).
func (c *CachedService) Create(ctx context.Context, in projectdom.CreateProjectInput) (*projectdom.Project, error) {
	return c.svc.Create(ctx, in)
}

// Update delegates to the underlying service and invalidates the project cache entry.
func (c *CachedService) Update(ctx context.Context, id uuid.UUID, in projectdom.UpdateProjectInput) (*projectdom.Project, error) {
	p, err := c.svc.Update(ctx, id, in)
	if err != nil {
		return nil, err
	}
	if err := c.st.Delete(ctx, projectKey(id)); err != nil {
		c.log.WarnContext(ctx, "cache: UpdateProject delete", "err", err)
	}
	return p, nil
}

// Delete delegates to the underlying service and invalidates all related cache entries.
func (c *CachedService) Delete(ctx context.Context, id uuid.UUID) error {
	if err := c.svc.Delete(ctx, id); err != nil {
		return err
	}
	if err := c.st.Delete(ctx, projectKey(id), membersKey(id)); err != nil {
		c.log.WarnContext(ctx, "cache: DeleteProject delete", "err", err)
	}
	return nil
}

// InitiateAvatarUpload delegates directly to the underlying service (nothing to cache).
func (c *CachedService) InitiateAvatarUpload(ctx context.Context, projectID uuid.UUID, fileName, contentType string, fileSize int64, uploadedBy uuid.UUID) (*attachmentdom.UploadSession, error) {
	return c.svc.InitiateAvatarUpload(ctx, projectID, fileName, contentType, fileSize, uploadedBy)
}

// CompleteAvatarUpload delegates to the underlying service and invalidates the project cache entry.
func (c *CachedService) CompleteAvatarUpload(ctx context.Context, projectID, fileID uuid.UUID) (*projectdom.Project, error) {
	p, err := c.svc.CompleteAvatarUpload(ctx, projectID, fileID)
	if err != nil {
		return nil, err
	}
	if err := c.st.Delete(ctx, projectKey(projectID)); err != nil {
		c.log.WarnContext(ctx, "cache: CompleteAvatarUpload delete", "err", err)
	}
	return p, nil
}

// RemoveAvatar delegates to the underlying service and invalidates the project cache entry.
func (c *CachedService) RemoveAvatar(ctx context.Context, projectID uuid.UUID) (*projectdom.Project, error) {
	p, err := c.svc.RemoveAvatar(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if err := c.st.Delete(ctx, projectKey(projectID)); err != nil {
		c.log.WarnContext(ctx, "cache: RemoveAvatar delete", "err", err)
	}
	return p, nil
}

// UpdateJevConfig delegates to the underlying service and invalidates the
// project cache entry.
//
// The invalidation is the whole reason this wrapper exists. Jev credentials
// are read back off a cached *projectdom.Project (GetByID caches the entity
// whole, JevAPIKeySecret/JevBaseURL/JevModel included) by this handler's own
// TestJevConfig/GetProject and by every Jev-dependent worker, so a write that
// didn't drop the entry would leave the save-then-test flow — the two
// endpoints are adjacent in the router — testing the credentials the caller
// just replaced, for up to projectTTL.
func (c *CachedService) UpdateJevConfig(ctx context.Context, projectID uuid.UUID, apiKey, baseURL, model *string) (*projectdom.Project, error) {
	if c.jevConfig == nil {
		return nil, ErrJevConfigUnsupported
	}
	p, err := c.jevConfig.UpdateJevConfig(ctx, projectID, apiKey, baseURL, model)
	if err != nil {
		return nil, err
	}
	if err := c.st.Delete(ctx, projectKey(projectID)); err != nil {
		c.log.WarnContext(ctx, "cache: UpdateJevConfig delete", "err", err)
	}
	return p, nil
}

// UpdateSections delegates to the underlying service and invalidates the
// project cache entry — the sidebar's nav visibility reads the project's
// settings through the cached GetByID, so a toggle that didn't drop the entry
// would leave the nav stale for up to projectTTL (same reasoning as
// UpdateJevConfig's).
func (c *CachedService) UpdateSections(ctx context.Context, projectID uuid.UUID, sections map[string]bool) (*projectdom.Project, error) {
	if c.sections == nil {
		return nil, ErrSectionsUnsupported
	}
	p, err := c.sections.UpdateSections(ctx, projectID, sections)
	if err != nil {
		return nil, err
	}
	if err := c.st.Delete(ctx, projectKey(projectID)); err != nil {
		c.log.WarnContext(ctx, "cache: UpdateSections delete", "err", err)
	}
	return p, nil
}

// --- Super-admin access (migration 000155) ----------------------------------

// UpdateAccess delegates to the underlying service and invalidates the project
// cache entry. The drop is the point: the sites gate answers from the cached
// project (SitesEnabled below), so a module the admin just switched off has to
// refuse the next request rather than the one after projectTTL.
func (c *CachedService) UpdateAccess(ctx context.Context, projectID uuid.UUID, in projectdom.UpdateAccessInput) (*projectdom.Project, error) {
	if c.access == nil {
		return nil, ErrAccessUnsupported
	}
	p, err := c.access.UpdateAccess(ctx, projectID, in)
	if err != nil {
		return nil, err
	}
	if err := c.st.Delete(ctx, projectKey(projectID)); err != nil {
		c.log.WarnContext(ctx, "cache: UpdateAccess delete", "err", err)
	}
	return p, nil
}

// SitesEnabled answers the sites module gate from the cached project, so the
// gate costs no extra query on a site request. A project that cannot be read is
// closed: the gate never fails open on a deleted or missing row.
func (c *CachedService) SitesEnabled(ctx context.Context, projectID uuid.UUID) (bool, error) {
	p, err := c.GetByID(ctx, projectID)
	if err != nil {
		if errors.Is(err, projectdom.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	return p.SitesEnabled, nil
}

// ListCrossAccess delegates to the underlying service. The allow-list is its own
// table, not part of the cached project, so reads pass straight through.
func (c *CachedService) ListCrossAccess(ctx context.Context, projectID uuid.UUID) ([]*projectdom.CrossAccess, error) {
	if c.access == nil {
		return nil, ErrAccessUnsupported
	}
	return c.access.ListCrossAccess(ctx, projectID)
}

// GrantCrossAccess delegates to the underlying service.
func (c *CachedService) GrantCrossAccess(ctx context.Context, grant *projectdom.CrossAccess) (*projectdom.CrossAccess, error) {
	if c.access == nil {
		return nil, ErrAccessUnsupported
	}
	return c.access.GrantCrossAccess(ctx, grant)
}

// RevokeCrossAccess delegates to the underlying service. No cache drop is
// needed: the allow-list is its own table and CanCrossProject reads it per
// call, so a revoked grant stops working with the next decision.
func (c *CachedService) RevokeCrossAccess(ctx context.Context, projectID, targetProjectID uuid.UUID, op string) error {
	if c.access == nil {
		return ErrAccessUnsupported
	}
	return c.access.RevokeCrossAccess(ctx, projectID, targetProjectID, op)
}

// CanCrossProject delegates to the underlying service, which answers from the
// project row and the grant rather than from the cache — the second half of the
// decision is the acting account's IAM rights in the target project, which the
// caller checks separately.
func (c *CachedService) CanCrossProject(ctx context.Context, projectID, targetProjectID uuid.UUID, op string) (bool, error) {
	if c.access == nil {
		return false, ErrAccessUnsupported
	}
	return c.access.CanCrossProject(ctx, projectID, targetProjectID, op)
}

// EnsureCrossProject is the gate's read: the acting project's kind comes from the
// cached row, so a project the list does not bind costs no extra query, and only a
// site project pays for the grant lookup. A project that cannot be read is refused
// rather than waved through — the gate never fails open on a missing row.
func (c *CachedService) EnsureCrossProject(ctx context.Context, projectID, targetProjectID uuid.UUID, op string) error {
	if projectID == targetProjectID {
		return nil
	}
	if c.access == nil {
		return ErrAccessUnsupported
	}
	p, err := c.GetByID(ctx, projectID)
	if err != nil {
		if errors.Is(err, projectdom.ErrNotFound) {
			return projectdom.ErrCrossProjectNotAllowed
		}
		return err
	}
	if !p.IsSiteType() {
		return nil
	}
	return c.access.EnsureCrossProject(ctx, projectID, targetProjectID, op)
}

// CrossAccessTargets delegates: the grants live in their own table, and an
// unchecked one is worth one read on a panel that opens once.
func (c *CachedService) CrossAccessTargets(ctx context.Context, projectID uuid.UUID) (*projectdom.CrossAccessView, error) {
	if c.access == nil {
		return nil, ErrAccessUnsupported
	}
	return c.access.CrossAccessTargets(ctx, projectID)
}

// --- Members -----------------------------------------------------------------

// ListAllMembers returns all members of a project, reading from cache when
// available and populating it on a miss.
func (c *CachedService) ListAllMembers(ctx context.Context, projectID uuid.UUID) ([]*projectdom.ProjectMember, error) {
	if c.projectTTL == 0 {
		return c.svc.ListAllMembers(ctx, projectID)
	}
	key := membersKey(projectID)
	var result []*projectdom.ProjectMember
	if ok, err := c.st.Get(ctx, key, &result); ok {
		return result, nil
	} else if err != nil {
		c.log.WarnContext(ctx, "cache: ListAllMembers get", "err", err)
	}

	result, err := c.svc.ListAllMembers(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if err := c.st.Set(ctx, key, result, c.projectTTL); err != nil {
		c.log.WarnContext(ctx, "cache: ListAllMembers set", "err", err)
	}
	return result, nil
}

// CountMembers delegates to the underlying service without caching.
func (c *CachedService) CountMembers(ctx context.Context, projectID uuid.UUID, filter projectdom.MemberFilter) (int64, error) {
	return c.svc.CountMembers(ctx, projectID, filter)
}

// ListMembers delegates to the underlying service without caching —
// pages are keyed by filter and cursor, which doesn't fit the per-project key.
func (c *CachedService) ListMembers(ctx context.Context, projectID uuid.UUID, limit int, cursorAfter *string, filter projectdom.MemberFilter) ([]*projectdom.ProjectMember, bool, error) {
	return c.svc.ListMembers(ctx, projectID, limit, cursorAfter, filter)
}

// CountDistinctAgentsByProjects delegates to the underlying service without
// caching — an arbitrary-project-ID-set
// aggregate isn't a good fit for this cache's per-project key scheme.
func (c *CachedService) CountDistinctAgentsByProjects(ctx context.Context, projectIDs []uuid.UUID) (int64, error) {
	return c.svc.CountDistinctAgentsByProjects(ctx, projectIDs)
}

// AddMember delegates to the underlying service and invalidates the members cache.
func (c *CachedService) AddMember(ctx context.Context, projectID uuid.UUID, in projectdom.AddMemberInput) (*projectdom.ProjectMember, error) {
	m, err := c.svc.AddMember(ctx, projectID, in)
	if err != nil {
		return nil, err
	}
	if err := c.st.Delete(ctx, membersKey(projectID)); err != nil {
		c.log.WarnContext(ctx, "cache: AddMember delete", "err", err)
	}
	return m, nil
}

// UpdateMemberDescription delegates to the underlying service and invalidates the members cache.
func (c *CachedService) UpdateMemberDescription(ctx context.Context, projectID, memberID uuid.UUID, description string) (*projectdom.ProjectMember, error) {
	m, err := c.svc.UpdateMemberDescription(ctx, projectID, memberID, description)
	if err != nil {
		return nil, err
	}
	if err := c.st.Delete(ctx, membersKey(projectID)); err != nil {
		c.log.WarnContext(ctx, "cache: UpdateMemberDescription delete", "err", err)
	}
	return m, nil
}

// RemoveMember delegates to the underlying service and invalidates the members cache.
func (c *CachedService) RemoveMember(ctx context.Context, projectID, accountID uuid.UUID) error {
	if err := c.svc.RemoveMember(ctx, projectID, accountID); err != nil {
		return err
	}
	if err := c.st.Delete(ctx, membersKey(projectID)); err != nil {
		c.log.WarnContext(ctx, "cache: RemoveMember delete", "err", err)
	}
	return nil
}

// RemoveMemberByMemberID delegates to the underlying service and invalidates the members cache.
func (c *CachedService) RemoveMemberByMemberID(ctx context.Context, projectID, memberID uuid.UUID) error {
	if err := c.svc.RemoveMemberByMemberID(ctx, projectID, memberID); err != nil {
		return err
	}
	if err := c.st.Delete(ctx, membersKey(projectID)); err != nil {
		c.log.WarnContext(ctx, "cache: RemoveMemberByMemberID delete", "err", err)
	}
	return nil
}

// AddAgentMember delegates to the underlying service and invalidates the members cache.
func (c *CachedService) AddAgentMember(ctx context.Context, memberID, projectID, agentID uuid.UUID, roleIDs []uuid.UUID, createdBy *uuid.UUID) error {
	if err := c.svc.AddAgentMember(ctx, memberID, projectID, agentID, roleIDs, createdBy); err != nil {
		return err
	}
	if err := c.st.Delete(ctx, membersKey(projectID)); err != nil {
		c.log.WarnContext(ctx, "cache: AddAgentMember delete", "err", err)
	}
	return nil
}

// RemoveAgentMember delegates to the underlying service and invalidates the members cache.
func (c *CachedService) RemoveAgentMember(ctx context.Context, projectID, agentID uuid.UUID) error {
	if err := c.svc.RemoveAgentMember(ctx, projectID, agentID); err != nil {
		return err
	}
	if err := c.st.Delete(ctx, membersKey(projectID)); err != nil {
		c.log.WarnContext(ctx, "cache: RemoveAgentMember delete", "err", err)
	}
	return nil
}

// InvalidateMembersCache removes the cached member list for projectID.
// It is called after transactional agent mutations to ensure the next read
// fetches fresh data from the database.
func (c *CachedService) InvalidateMembersCache(ctx context.Context, projectID uuid.UUID) error {
	return c.st.Delete(ctx, membersKey(projectID))
}
