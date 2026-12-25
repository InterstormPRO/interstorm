package sitedom

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Repository is the storage contract for the Site aggregate — the tables
// of migration 000132_sites.sql plus the content-schema cache of
// migration 000133_site_content_schemas.sql, the image-listing cache of
// migration 000143_site_images_cache.sql and the named forms of
// migration 000152_site_forms.sql.
type Repository interface {
	SiteRepository
	SitePublishTargetRepository
	SiteDeployRepository
	SiteImportRepository
	ContentSchemaRepository
	SiteImagesCacheRepository
	SiteAIDocumentRepository
	SiteFormRepository
}

// SiteFilter narrows a site listing. Zero values match everything.
type SiteFilter struct {
	// Search is split on whitespace; every word must appear (case-insensitive)
	// in the site's name or slug.
	Search string
	// Statuses, when non-empty, keeps only sites in these statuses.
	Statuses []string
}

// SiteRepository defines storage operations for sites.
type SiteRepository interface {
	// ListSites returns one page of a project's sites, newest first
	// (created_at DESC, id DESC), offset-based — the site list is small by
	// nature (a project hosts a handful of sites), so a cursor would add
	// machinery without a use case.
	ListSites(ctx context.Context, projectID uuid.UUID, filter SiteFilter, limit, offset int) ([]*Site, error)
	// CountSites returns how many sites match the filter — the list screen's
	// total, kept separate so ListSites stays a plain page query.
	CountSites(ctx context.Context, projectID uuid.UUID, filter SiteFilter) (int64, error)
	FindSiteByID(ctx context.Context, id uuid.UUID) (*Site, error)
	// FindVisibleSiteInProject returns a single site by ID, but only if it
	// belongs to projectID — the environment counterpart to
	// FindVisibleEnvironmentInProject. Returns ErrSiteNotFound otherwise.
	FindVisibleSiteInProject(ctx context.Context, projectID, siteID uuid.UUID) (*Site, error)
	// ClaimSiteForProvisioning atomically takes one site awaiting
	// provisioning (StatusCreating, or a StatusProvisioning lease older than
	// staleAfter — a replica that crashed mid-provision) and flips it to
	// StatusProvisioning, returning the row or (nil, nil) when nothing is
	// awaiting. It is a workspace-wide scan by nature (the worker has no
	// project scope), so it takes no project filter.
	ClaimSiteForProvisioning(ctx context.Context, staleAfter time.Duration) (*Site, error)
	CreateSite(ctx context.Context, s *Site) error
	UpdateSite(ctx context.Context, s *Site) error
	// UpdateSiteStatus sets status (and, when non-nil, errMsg) in one call —
	// the common transition the provisioning worker reports back.
	UpdateSiteStatus(ctx context.Context, id uuid.UUID, status string, errMsg *string) error
	// SetSiteEnvironment persists the environment link once provisioning
	// has created it, so a worker restart resumes against the same
	// environment instead of provisioning a second one.
	SetSiteEnvironment(ctx context.Context, id uuid.UUID, environmentID *uuid.UUID) error
	// SetSiteRepository links or unlinks the site's Git repository.
	SetSiteRepository(ctx context.Context, id uuid.UUID, repositoryID *uuid.UUID) error
	// SetSiteIngestNode records the automation webhook trigger node that
	// receives the site's form submissions (leads).
	SetSiteIngestNode(ctx context.Context, id uuid.UUID, nodeID *uuid.UUID) error
	// SetSiteLeadIntake records the whole lead intake in one write: the
	// automation owning the webhook node, the node itself and the sealed
	// webhook token (nil keeps no token). Provisioning writes it once; a
	// token regeneration writes it again with the same ids.
	SetSiteLeadIntake(ctx context.Context, id uuid.UUID, automationID, nodeID *uuid.UUID, sealedToken *string) error
	// SetSiteLeadRouting persists the site's lead routing configuration in
	// one write (slice H): the receiving project (nil — the site's own
	// project), the extra lead tags and the default assignee.
	SetSiteLeadRouting(ctx context.Context, id uuid.UUID, projectID *uuid.UUID, tags []string, assigneeID *uuid.UUID) error
	// FindSiteByRepository returns the live site whose Git repository is
	// repositoryID (nil, nil when none) — the auto-deploy trigger's lookup
	// (slice G): a push event names the repository, the site behind it is
	// what auto-deploys.
	FindSiteByRepository(ctx context.Context, repositoryID uuid.UUID) (*Site, error)
	// ListAutoPublishSites returns every live site that opted into auto-
	// publishing on the instance's own hosting (sites studio plan, stage 2) —
	// the startup reconcile's scan. Deliberately unpaginated: it is one query
	// at process start over a set the plan keeps small (a handful of sites per
	// instance), and its caller only walks it to decide which workspaces need
	// one cheap git probe.
	ListAutoPublishSites(ctx context.Context) ([]*Site, error)
	SoftDeleteSite(ctx context.Context, id uuid.UUID) error
	// SlugTaken reports whether slug is already used by a live site of the
	// instance — the address {slug}.<base domain> is instance-wide, so the
	// check is too.
	SlugTaken(ctx context.Context, slug string) (bool, error)
}

// SitePublishTargetRepository defines storage for publish targets.
type SitePublishTargetRepository interface {
	// ListPublishTargets returns the targets visible to projectID: the
	// workspace-wide rows (project_id IS NULL) plus the project's own,
	// newest first.
	ListPublishTargets(ctx context.Context, projectID uuid.UUID) ([]*SitePublishTarget, error)
	FindPublishTargetByID(ctx context.Context, id uuid.UUID) (*SitePublishTarget, error)
	// FindVisiblePublishTarget returns a target by ID when it is workspace-
	// wide or belongs to projectID — ErrPublishTargetNotFound otherwise.
	FindVisiblePublishTarget(ctx context.Context, projectID, targetID uuid.UUID) (*SitePublishTarget, error)
	CreatePublishTarget(ctx context.Context, t *SitePublishTarget) error
	UpdatePublishTarget(ctx context.Context, t *SitePublishTarget) error
	SoftDeletePublishTarget(ctx context.Context, id uuid.UUID) error
}

// SiteDeployRepository defines storage for the deploy ledger.
type SiteDeployRepository interface {
	// ListDeploys returns one page of a site's deploys, newest first.
	ListDeploys(ctx context.Context, siteID uuid.UUID, limit, offset int) ([]*SiteDeploy, error)
	// FindLatestSuccessfulDeploy returns the site's newest successful ledger
	// row (nil, nil when the site never deployed successfully) — the
	// auto-deploy's destination source (slice G): the last successful
	// publish says where the site ships to.
	FindLatestSuccessfulDeploy(ctx context.Context, siteID uuid.UUID) (*SiteDeploy, error)
	// FindDeployByID returns one ledger row by ID (ErrDeployNotFound when
	// missing) — the rollback's source row.
	FindDeployByID(ctx context.Context, id uuid.UUID) (*SiteDeploy, error)
	CreateDeploy(ctx context.Context, d *SiteDeploy) error
	// FailInterruptedDeploys lands every ledger row still parked in pending or
	// running on 'failed' with the given message and returns how many rows
	// changed (sites studio plan, stage 2). The publish queue lives in this
	// process, so a restart abandons whatever it was building: the reconcile at
	// startup closes those rows instead of leaving the studio's header
	// reporting a build that no longer exists.
	FailInterruptedDeploys(ctx context.Context, message string) (int64, error)
	// UpdateDeployStatus moves a deploy to a terminal status with the
	// outcome message — the worker's report-back, the same shape as
	// UpdateSiteStatus.
	UpdateDeployStatus(ctx context.Context, id uuid.UUID, status string, errMsg *string) error
}
