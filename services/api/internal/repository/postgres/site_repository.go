package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// itoa is strconv.Itoa under the name the placeholder builders below use.
func itoa(n int) string { return strconv.Itoa(n) }

// -------------------------------------------------------------------------
// sqlx record types
// -------------------------------------------------------------------------

type siteRecord struct {
	ID        string `db:"id"`
	ProjectID string `db:"project_id"`
	Name      string `db:"name"`
	Slug      string `db:"slug"`
	Starter   string `db:"starter"`
	// CloneFromSiteID (slice L, migration 000138) marks a duplicated site:
	// the workspace the provisioning worker copies instead of scaffolding a
	// starter. Immutable — never part of UpdateSite.
	CloneFromSiteID *string `db:"clone_from_site_id"`
	RepositoryID    *string `db:"repository_id"`
	EnvironmentID   *string `db:"environment_id"`
	Status          string  `db:"status"`
	// Hosting (slice F, migration 000135): where the built site is served
	// from, its domain and its public address.
	HostingMode string  `db:"hosting_mode"`
	Domain      *string `db:"domain"`
	PublicURL   *string `db:"public_url"`
	// AutoDeploy (slice G, migration 000136): the per-site push-triggered
	// deploy switch — opt-in, FALSE by default.
	AutoDeploy   bool    `db:"auto_deploy"`
	IngestNodeID *string `db:"ingest_node_id"`
	// Lead intake (slice D): the automation owning the webhook node and the
	// sealed webhook token (migration 000134).
	LeadAutomationID *string `db:"lead_automation_id"`
	LeadSealedToken  *string `db:"lead_sealed_token"`
	// Lead routing (slice H, migration 000137): the receiving project (nil —
	// the site's own), the extra lead tags and the default assignee.
	// lead_tags is nullable JSONB — a pointer, like every other nullable
	// JSONB column in this package; a plain json.RawMessage cannot hold a
	// NULL and every sites SELECT would fail with a scan error.
	LeadProjectID  *string          `db:"lead_project_id"`
	LeadTags       *json.RawMessage `db:"lead_tags"`
	LeadAssigneeID *string          `db:"lead_assignee_id"`
	// Languages (slice L, migration 000140): the site's language set in
	// display order and the one served without a URL prefix. An empty array
	// is a real state — a single-language site.
	Locales       json.RawMessage `db:"locales"`
	DefaultLocale string          `db:"default_locale"`
	// Branding (migration 000144): the site's brand colors as JSONB —
	// {background, surface, text, brand, brand_secondary}, '{}' when none
	// were set. NOT NULL, so an unparsed column degrades to the empty set
	// rather than failing the read.
	Branding json.RawMessage `db:"branding"`
	// ThemesEnabled (migration 000144) offers the site the auto/light/dark
	// switch; opt-in, FALSE by default.
	ThemesEnabled bool `db:"themes_enabled"`
	// Favicon (migration 000144): the object-storage key of the canonical
	// favicon bytes plus its name and MIME type. All nil/empty until a
	// favicon is set — the workspace copy is what brand.mjs writes.
	FaviconKey   *string    `db:"favicon_key"`
	FaviconName  string     `db:"favicon_name"`
	FaviconMime  string     `db:"favicon_mime"`
	ErrorMessage *string    `db:"error_message"`
	CreatedBy    *string    `db:"created_by"`
	CreatedAt    time.Time  `db:"created_at"`
	UpdatedAt    time.Time  `db:"updated_at"`
	DeletedAt    *time.Time `db:"deleted_at"`
}

type sitePublishTargetRecord struct {
	ID        string          `db:"id"`
	ProjectID *string         `db:"project_id"`
	Name      string          `db:"name"`
	Kind      string          `db:"kind"`
	Config    json.RawMessage `db:"config"`
	Secret    string          `db:"secret"`
	CreatedBy *string         `db:"created_by"`
	CreatedAt time.Time       `db:"created_at"`
	UpdatedAt time.Time       `db:"updated_at"`
	DeletedAt *time.Time      `db:"deleted_at"`
}

type siteDeployRecord struct {
	ID        string  `db:"id"`
	SiteID    string  `db:"site_id"`
	TargetID  *string `db:"target_id"`
	CommitSHA string  `db:"commit_sha"`
	// RollbackOf (slice G, migration 000136) links a rollback's row to the
	// successful deploy it rolls back to — nil on regular publishes.
	RollbackOf *string `db:"rollback_of"`
	// Trigger (migration 000153) is what asked for the build: 'manual', 'auto',
	// 'push' or 'rollback'. Quoted in every statement because the word is a
	// keyword in both Postgres and the sqlite the repository tests run on.
	Trigger      string    `db:"trigger"`
	Status       string    `db:"status"`
	ErrorMessage *string   `db:"error_message"`
	CreatedBy    *string   `db:"created_by"`
	CreatedAt    time.Time `db:"created_at"`
	UpdatedAt    time.Time `db:"updated_at"`
}

// siteImportRecord is one row of the import ledger (slice L, migration
// 000139). Pages is the per-page report as JSONB — the shape the wizard
// renders while the pass runs.
type siteImportRecord struct {
	ID         string `db:"id"`
	SiteID     string `db:"site_id"`
	SourceURL  string `db:"source_url"`
	Collection string `db:"collection"`
	// Mode (migration 000145) is the import kind — 'content' (the original
	// behaviour) or 'html' (raw pages with their scripts). Mirrors the
	// CHECK constraint; every INSERT passes it explicitly.
	Mode          string          `db:"mode"`
	Status        string          `db:"status"`
	TotalCount    int             `db:"total_count"`
	ImportedCount int             `db:"imported_count"`
	Pages         json.RawMessage `db:"pages"`
	ErrorMessage  *string         `db:"error_message"`
	CreatedBy     *string         `db:"created_by"`
	CreatedAt     time.Time       `db:"created_at"`
	UpdatedAt     time.Time       `db:"updated_at"`
}

// -------------------------------------------------------------------------
// Repository
// -------------------------------------------------------------------------

// SiteRepository is the sqlx implementation of sitedom.Repository. Unlike
// the environment/task/doc listings it applies no IAM scope clause: the
// site schema declares no scope attributes (see iam_scope.go), so access
// control lives entirely at the route layer (sites:read / sites:write).
type SiteRepository struct {
	db *sqlx.DB
}

// NewSiteRepository returns a new SiteRepository.
func NewSiteRepository(db *sqlx.DB) *SiteRepository {
	return &SiteRepository{db: db}
}

const siteCols = `id, project_id, name, slug, starter, clone_from_site_id, repository_id, environment_id, status,
	hosting_mode, domain, public_url, auto_deploy,
	ingest_node_id, lead_automation_id, lead_sealed_token,
	lead_project_id, lead_tags, lead_assignee_id,
	locales, default_locale,
	branding, themes_enabled, favicon_key,
	-- ALTER TABLE ADD COLUMN (000144) left NULLs on the pre-branding rows
	-- while the record models name/mime as plain strings — coalesce or the
	-- scan of any old site fails with "converting NULL to string".
	COALESCE(favicon_name, '') AS favicon_name, COALESCE(favicon_mime, '') AS favicon_mime,
	error_message, created_by, created_at, updated_at, deleted_at`

const sitePublishTargetCols = `id, project_id, name, kind, config, secret, created_by, created_at, updated_at, deleted_at`

const siteDeployCols = `id, site_id, target_id, commit_sha, rollback_of, "trigger", status, error_message, created_by, created_at, updated_at`

const siteImportCols = `id, site_id, source_url, collection, mode, status, total_count, imported_count, pages,
	error_message, created_by, created_at, updated_at`

// -------------------------------------------------------------------------
// Sites
// -------------------------------------------------------------------------

// ListSites returns one page of a project's sites, newest first, offset-based.
func (r *SiteRepository) ListSites(ctx context.Context, projectID uuid.UUID, filter sitedom.SiteFilter, limit, offset int) ([]*sitedom.Site, error) {
	if limit <= 0 {
		limit = 30
	}
	q := `SELECT ` + siteCols + ` FROM sites WHERE project_id = $1 AND deleted_at IS NULL`
	args := []any{projectID.String()}
	for _, word := range strings.Fields(filter.Search) {
		args = append(args, "%"+escapeLike(word)+"%")
		p := "$" + itoa(len(args))
		q += ` AND (LOWER(name) LIKE LOWER(` + p + `) ESCAPE '\' OR LOWER(slug) LIKE LOWER(` + p + `) ESCAPE '\')`
	}
	if len(filter.Statuses) > 0 {
		args = append(args, filter.Statuses)
		q += ` AND status = ANY($` + itoa(len(args)) + `)`
	}
	args = append(args, limit, offset)
	q += ` ORDER BY created_at DESC, id DESC LIMIT $` + itoa(len(args)-1) + ` OFFSET $` + itoa(len(args))
	var recs []siteRecord
	if err := r.db.SelectContext(ctx, &recs, q, args...); err != nil {
		return nil, err
	}
	out := make([]*sitedom.Site, 0, len(recs))
	for i := range recs {
		out = append(out, siteFromRecord(recs[i]))
	}
	return out, nil
}

// CountSites returns how many sites match the filter.
func (r *SiteRepository) CountSites(ctx context.Context, projectID uuid.UUID, filter sitedom.SiteFilter) (int64, error) {
	q := `SELECT COUNT(*) FROM sites WHERE project_id = $1 AND deleted_at IS NULL`
	args := []any{projectID.String()}
	for _, word := range strings.Fields(filter.Search) {
		args = append(args, "%"+escapeLike(word)+"%")
		p := "$" + itoa(len(args))
		q += ` AND (LOWER(name) LIKE LOWER(` + p + `) ESCAPE '\' OR LOWER(slug) LIKE LOWER(` + p + `) ESCAPE '\')`
	}
	if len(filter.Statuses) > 0 {
		args = append(args, filter.Statuses)
		q += ` AND status = ANY($` + itoa(len(args)) + `)`
	}
	var n int64
	if err := r.db.GetContext(ctx, &n, q, args...); err != nil {
		return 0, err
	}
	return n, nil
}

// FindSiteByID returns a site by ID, deleted or not — the worker's lookup
// (it must see rows the request path would hide).
func (r *SiteRepository) FindSiteByID(ctx context.Context, id uuid.UUID) (*sitedom.Site, error) {
	var rec siteRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+siteCols+` FROM sites WHERE id = $1`, id.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sitedom.ErrSiteNotFound
		}
		return nil, err
	}
	return siteFromRecord(rec), nil
}

// FindVisibleSiteInProject returns a live site by ID, only if it belongs to
// projectID.
func (r *SiteRepository) FindVisibleSiteInProject(ctx context.Context, projectID, siteID uuid.UUID) (*sitedom.Site, error) {
	var rec siteRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+siteCols+` FROM sites WHERE id = $1 AND project_id = $2 AND deleted_at IS NULL`,
		siteID.String(), projectID.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sitedom.ErrSiteNotFound
		}
		return nil, err
	}
	return siteFromRecord(rec), nil
}

// ClaimSiteForProvisioning atomically takes one site awaiting provisioning:
// a single UPDATE ... SELECT ... FOR UPDATE SKIP LOCKED flips it to
// StatusProvisioning and returns the row, so every API replica can run the
// provisioning worker without coordination and no site is provisioned twice.
// A lease older than staleAfter (a replica crashed mid-provision) is
// reclaimed by the same statement — the WHERE picks stale 'provisioning'
// rows back up alongside fresh 'creating' ones.
func (r *SiteRepository) ClaimSiteForProvisioning(ctx context.Context, staleAfter time.Duration) (*sitedom.Site, error) {
	var rec siteRecord
	err := r.db.GetContext(ctx, &rec, `
		UPDATE sites SET status = $1, updated_at = NOW()
		WHERE id = (
			SELECT id FROM sites
			WHERE deleted_at IS NULL
			  AND (status = $2 OR (status = $1 AND updated_at < NOW() - $3 * INTERVAL '1 second'))
			ORDER BY created_at ASC
			FOR UPDATE SKIP LOCKED
			LIMIT 1
		)
		RETURNING `+siteCols,
		sitedom.StatusProvisioning, sitedom.StatusCreating, int(staleAfter.Seconds()))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil // nothing to claim
		}
		return nil, err
	}
	return siteFromRecord(rec), nil
}

// CreateSite inserts a site row. Every column is written explicitly — the
// status CHECK never sees a Go zero value (the meetings-protocol incident's
// lesson: a migration's DEFAULT never applies when the INSERT lists the
// column).
func (r *SiteRepository) CreateSite(ctx context.Context, s *sitedom.Site) error {
	rec := siteToRecord(s)
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO sites (id, project_id, name, slug, starter, clone_from_site_id, repository_id, environment_id, status,
		  hosting_mode, domain, public_url, auto_deploy,
		  ingest_node_id, lead_automation_id, lead_sealed_token,
		  lead_project_id, lead_tags, lead_assignee_id,
		  locales, default_locale,
		  branding, themes_enabled, favicon_key, favicon_name, favicon_mime,
		  error_message, created_by, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30)`,
		rec.ID, rec.ProjectID, rec.Name, rec.Slug, rec.Starter, rec.CloneFromSiteID, rec.RepositoryID, rec.EnvironmentID, rec.Status,
		rec.HostingMode, rec.Domain, rec.PublicURL, rec.AutoDeploy,
		rec.IngestNodeID, rec.LeadAutomationID, rec.LeadSealedToken,
		rec.LeadProjectID, rec.LeadTags, rec.LeadAssigneeID,
		rec.Locales, rec.DefaultLocale,
		string(rec.Branding), rec.ThemesEnabled, rec.FaviconKey, rec.FaviconName, rec.FaviconMime,
		rec.ErrorMessage, rec.CreatedBy, rec.CreatedAt, rec.UpdatedAt,
	)
	if err != nil {
		if _, ok := uniqueViolationConstraint(err); ok {
			return sitedom.ErrSiteSlugTaken
		}
		return err
	}
	return nil
}

// UpdateSite writes the mutable fields of a site row.
func (r *SiteRepository) UpdateSite(ctx context.Context, s *sitedom.Site) error {
	rec := siteToRecord(s)
	_, err := r.db.ExecContext(ctx, `
		UPDATE sites SET name = $2, slug = $3, starter = $4, repository_id = $5, environment_id = $6,
		  status = $7, hosting_mode = $8, domain = $9, public_url = $10, auto_deploy = $15,
		  ingest_node_id = $11, lead_automation_id = $12, lead_sealed_token = $13,
		  lead_project_id = $16, lead_tags = $17, lead_assignee_id = $18,
		  locales = $19, default_locale = $20,
		  branding = $21::jsonb, themes_enabled = $22, favicon_key = $23, favicon_name = $24, favicon_mime = $25,
		  error_message = $14, updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL`,
		rec.ID, rec.Name, rec.Slug, rec.Starter, rec.RepositoryID, rec.EnvironmentID,
		rec.Status, rec.HostingMode, rec.Domain, rec.PublicURL,
		rec.IngestNodeID, rec.LeadAutomationID, rec.LeadSealedToken, rec.ErrorMessage,
		rec.AutoDeploy, rec.LeadProjectID, rec.LeadTags, rec.LeadAssigneeID,
		rec.Locales, rec.DefaultLocale,
		string(rec.Branding), rec.ThemesEnabled, rec.FaviconKey, rec.FaviconName, rec.FaviconMime,
	)
	return err
}

// UpdateSiteStatus sets status (and, when non-nil, errMsg) in one call.
func (r *SiteRepository) UpdateSiteStatus(ctx context.Context, id uuid.UUID, status string, errMsg *string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE sites SET status = $2, error_message = $3, updated_at = NOW() WHERE id = $1`,
		id.String(), status, errMsg)
	return err
}

// SetSiteEnvironment persists the environment link once provisioning has
// created it.
func (r *SiteRepository) SetSiteEnvironment(ctx context.Context, id uuid.UUID, environmentID *uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `UPDATE sites SET environment_id = $2, updated_at = NOW() WHERE id = $1`,
		id.String(), uuidPtrString(environmentID))
	return err
}

// SetSiteRepository links or unlinks the site's Git repository.
func (r *SiteRepository) SetSiteRepository(ctx context.Context, id uuid.UUID, repositoryID *uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `UPDATE sites SET repository_id = $2, updated_at = NOW() WHERE id = $1`,
		id.String(), uuidPtrString(repositoryID))
	return err
}

// SetSiteIngestNode records the site's lead-ingestion webhook node.
func (r *SiteRepository) SetSiteIngestNode(ctx context.Context, id uuid.UUID, nodeID *uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `UPDATE sites SET ingest_node_id = $2, updated_at = NOW() WHERE id = $1`,
		id.String(), uuidPtrString(nodeID))
	return err
}

// SetSiteLeadIntake records the whole lead intake in one write — the
// automation owning the webhook node, the node itself and the sealed token
// (nil leaves no token). Provisioning and token regeneration share it.
func (r *SiteRepository) SetSiteLeadIntake(ctx context.Context, id uuid.UUID, automationID, nodeID *uuid.UUID, sealedToken *string) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE sites SET lead_automation_id = $2, ingest_node_id = $3, lead_sealed_token = $4, updated_at = NOW()
		WHERE id = $1`,
		id.String(), uuidPtrString(automationID), uuidPtrString(nodeID), sealedToken)
	return err
}

// SetSiteLeadRouting persists the site's lead routing configuration in one
// write (slice H): the receiving project (nil — the site's own project),
// the extra lead tags and the default assignee.
func (r *SiteRepository) SetSiteLeadRouting(ctx context.Context, id uuid.UUID, projectID *uuid.UUID, tags []string, assigneeID *uuid.UUID) error {
	raw, err := leadTagsJSON(tags)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `
		UPDATE sites SET lead_project_id = $2, lead_tags = $3, lead_assignee_id = $4, updated_at = NOW()
		WHERE id = $1`,
		id.String(), uuidPtrString(projectID), raw, uuidPtrString(assigneeID))
	return err
}

// ListAutoPublishSites returns the live sites the startup reconcile re-checks
// (stage 2): ready, opted into auto-publishing and served from this instance.
// Ordered oldest first so a small instance republishes in the order its sites
// were made. Unpaginated on purpose — one query at process start.
func (r *SiteRepository) ListAutoPublishSites(ctx context.Context) ([]*sitedom.Site, error) {
	var recs []siteRecord
	err := r.db.SelectContext(ctx, &recs, `SELECT `+siteCols+` FROM sites
		WHERE deleted_at IS NULL AND status = $1 AND auto_deploy = TRUE AND hosting_mode = $2
		ORDER BY created_at ASC`,
		sitedom.StatusReady, sitedom.HostingModeInterstorm)
	if err != nil {
		return nil, err
	}
	out := make([]*sitedom.Site, 0, len(recs))
	for i := range recs {
		out = append(out, siteFromRecord(recs[i]))
	}
	return out, nil
}

// FindSiteByRepository returns the live site whose Git repository is
// repositoryID (nil, nil when none) — the auto-deploy trigger's lookup
// (slice G). A site's repository belongs to it alone (the provisioner mints
// it per site), so the first live match is the site; deleted rows never
// match.
func (r *SiteRepository) FindSiteByRepository(ctx context.Context, repositoryID uuid.UUID) (*sitedom.Site, error) {
	var rec siteRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+siteCols+` FROM sites
		WHERE repository_id = $1 AND deleted_at IS NULL ORDER BY created_at ASC, id ASC LIMIT 1`,
		repositoryID.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return siteFromRecord(rec), nil
}

// SoftDeleteSite stamps deleted_at — the slug frees for reuse via the
// partial unique index.
func (r *SiteRepository) SoftDeleteSite(ctx context.Context, id uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `UPDATE sites SET deleted_at = NOW(), updated_at = NOW() WHERE id = $1 AND deleted_at IS NULL`,
		id.String())
	return err
}

// SlugTaken reports whether slug is already used by a live site of the
// instance — the shape of the uq_sites_slug_live index, asked before the
// INSERT so a collision surfaces as SITE_SLUG_TAKEN rather than as a database
// error.
func (r *SiteRepository) SlugTaken(ctx context.Context, slug string) (bool, error) {
	var n int
	err := r.db.GetContext(ctx, &n, `SELECT COUNT(*) FROM sites WHERE lower(slug) = lower($1) AND deleted_at IS NULL`,
		slug)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// -------------------------------------------------------------------------
// Publish targets
// -------------------------------------------------------------------------

// ListPublishTargets returns the targets visible to projectID: workspace-wide
// rows plus the project's own, newest first.
func (r *SiteRepository) ListPublishTargets(ctx context.Context, projectID uuid.UUID) ([]*sitedom.SitePublishTarget, error) {
	var recs []sitePublishTargetRecord
	err := r.db.SelectContext(ctx, &recs, `SELECT `+sitePublishTargetCols+` FROM site_publish_targets
		WHERE deleted_at IS NULL AND (project_id IS NULL OR project_id = $1)
		ORDER BY created_at DESC, id DESC`, projectID.String())
	if err != nil {
		return nil, err
	}
	out := make([]*sitedom.SitePublishTarget, 0, len(recs))
	for i := range recs {
		out = append(out, sitePublishTargetFromRecord(recs[i]))
	}
	return out, nil
}

// FindPublishTargetByID returns a target by ID, deleted or not.
func (r *SiteRepository) FindPublishTargetByID(ctx context.Context, id uuid.UUID) (*sitedom.SitePublishTarget, error) {
	var rec sitePublishTargetRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+sitePublishTargetCols+` FROM site_publish_targets WHERE id = $1`, id.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sitedom.ErrPublishTargetNotFound
		}
		return nil, err
	}
	return sitePublishTargetFromRecord(rec), nil
}

// FindVisiblePublishTarget returns a target when it is workspace-wide or
// belongs to projectID.
func (r *SiteRepository) FindVisiblePublishTarget(ctx context.Context, projectID, targetID uuid.UUID) (*sitedom.SitePublishTarget, error) {
	var rec sitePublishTargetRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+sitePublishTargetCols+` FROM site_publish_targets
		WHERE id = $1 AND deleted_at IS NULL AND (project_id IS NULL OR project_id = $2)`,
		targetID.String(), projectID.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sitedom.ErrPublishTargetNotFound
		}
		return nil, err
	}
	return sitePublishTargetFromRecord(rec), nil
}

// CreatePublishTarget inserts a target row.
func (r *SiteRepository) CreatePublishTarget(ctx context.Context, t *sitedom.SitePublishTarget) error {
	rec := sitePublishTargetToRecord(t)
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO site_publish_targets (id, project_id, name, kind, config, secret, created_by, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5::jsonb,$6,$7,$8,$9)`,
		rec.ID, rec.ProjectID, rec.Name, rec.Kind, string(rec.Config), rec.Secret, rec.CreatedBy, rec.CreatedAt, rec.UpdatedAt,
	)
	if err != nil {
		if _, ok := uniqueViolationConstraint(err); ok {
			return sitedom.ErrPublishTargetNameTaken
		}
		return err
	}
	return nil
}

// UpdatePublishTarget writes the mutable fields of a target row.
func (r *SiteRepository) UpdatePublishTarget(ctx context.Context, t *sitedom.SitePublishTarget) error {
	rec := sitePublishTargetToRecord(t)
	_, err := r.db.ExecContext(ctx, `
		UPDATE site_publish_targets SET name = $2, kind = $3, config = $4::jsonb, secret = $5, updated_at = NOW()
		WHERE id = $1 AND deleted_at IS NULL`,
		rec.ID, rec.Name, rec.Kind, string(rec.Config), rec.Secret,
	)
	return err
}

// SoftDeletePublishTarget stamps deleted_at — the name frees for reuse and
// existing deploys keep their history via the SET NULL link.
func (r *SiteRepository) SoftDeletePublishTarget(ctx context.Context, id uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `UPDATE site_publish_targets SET deleted_at = NOW(), updated_at = NOW() WHERE id = $1 AND deleted_at IS NULL`,
		id.String())
	return err
}

// -------------------------------------------------------------------------
// Deploys
// -------------------------------------------------------------------------

// ListDeploys returns one page of a site's deploys, newest first.
func (r *SiteRepository) ListDeploys(ctx context.Context, siteID uuid.UUID, limit, offset int) ([]*sitedom.SiteDeploy, error) {
	if limit <= 0 {
		limit = 30
	}
	var recs []siteDeployRecord
	err := r.db.SelectContext(ctx, &recs, `SELECT `+siteDeployCols+` FROM site_deploys
		WHERE site_id = $1 ORDER BY created_at DESC, id DESC LIMIT $2 OFFSET $3`,
		siteID.String(), limit, offset)
	if err != nil {
		return nil, err
	}
	out := make([]*sitedom.SiteDeploy, 0, len(recs))
	for i := range recs {
		out = append(out, siteDeployFromRecord(recs[i]))
	}
	return out, nil
}

// FindLatestSuccessfulDeploy returns the site's newest successful ledger row
// (nil, nil when the site never deployed successfully) — the auto-deploy's
// destination source (slice G): the last successful publish says where the
// site ships to.
func (r *SiteRepository) FindLatestSuccessfulDeploy(ctx context.Context, siteID uuid.UUID) (*sitedom.SiteDeploy, error) {
	var rec siteDeployRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+siteDeployCols+` FROM site_deploys
		WHERE site_id = $1 AND status = $2 ORDER BY created_at DESC, id DESC LIMIT 1`,
		siteID.String(), sitedom.DeployStatusSuccess)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return siteDeployFromRecord(rec), nil
}

// FindDeployByID returns one ledger row by ID — the rollback's source row
// (slice G). ErrDeployNotFound when missing.
func (r *SiteRepository) FindDeployByID(ctx context.Context, id uuid.UUID) (*sitedom.SiteDeploy, error) {
	var rec siteDeployRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+siteDeployCols+` FROM site_deploys WHERE id = $1`, id.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sitedom.ErrDeployNotFound
		}
		return nil, err
	}
	return siteDeployFromRecord(rec), nil
}

// CreateDeploy inserts a deploy ledger row.
func (r *SiteRepository) CreateDeploy(ctx context.Context, d *sitedom.SiteDeploy) error {
	rec := siteDeployToRecord(d)
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO site_deploys (id, site_id, target_id, commit_sha, rollback_of, "trigger", status, error_message, created_by, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		rec.ID, rec.SiteID, rec.TargetID, rec.CommitSHA, rec.RollbackOf, rec.Trigger, rec.Status, rec.ErrorMessage, rec.CreatedBy, rec.CreatedAt, rec.UpdatedAt,
	)
	return err
}

// FailInterruptedDeploys closes every ledger row a restart abandoned. The
// publish queue lives in this process, so a pass that was building when the API
// stopped is never going to report back: leaving it 'pending' would hold the
// studio header on «Публикуется…» forever.
func (r *SiteRepository) FailInterruptedDeploys(ctx context.Context, message string) (int64, error) {
	res, err := r.db.ExecContext(ctx, `UPDATE site_deploys
		SET status = 'failed', error_message = $1, updated_at = NOW()
		WHERE status IN ('pending', 'running')`, message)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// UpdateDeployStatus moves a deploy to a terminal status with the outcome
// message.
func (r *SiteRepository) UpdateDeployStatus(ctx context.Context, id uuid.UUID, status string, errMsg *string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE site_deploys SET status = $2, error_message = $3, updated_at = NOW() WHERE id = $1`,
		id.String(), status, errMsg)
	return err
}

// -------------------------------------------------------------------------
// Imports (slice L)
// -------------------------------------------------------------------------

// CreateSiteImport inserts an import ledger row in its initial status. Every
// column is listed explicitly — the status CHECK would reject the empty
// string the Go zero value carries, and relying on the column default would
// hide that from the caller.
func (r *SiteRepository) CreateSiteImport(ctx context.Context, imp *sitedom.SiteImport) error {
	rec := siteImportToRecord(imp)
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO site_imports (id, site_id, source_url, collection, mode, status, total_count, imported_count, pages, error_message, created_by, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		rec.ID, rec.SiteID, rec.SourceURL, rec.Collection, rec.Mode, rec.Status, rec.TotalCount, rec.ImportedCount, rec.Pages, rec.ErrorMessage, rec.CreatedBy, rec.CreatedAt, rec.UpdatedAt,
	)
	return err
}

// UpdateSiteImport writes the pass's progress: status, counts, the resolved
// collection, the page report and the outcome message.
func (r *SiteRepository) UpdateSiteImport(ctx context.Context, imp *sitedom.SiteImport) error {
	rec := siteImportToRecord(imp)
	_, err := r.db.ExecContext(ctx, `
		UPDATE site_imports
		SET status = $2, collection = $3, total_count = $4, imported_count = $5,
		    pages = $6, error_message = $7, updated_at = $8
		WHERE id = $1`,
		imp.ID.String(), rec.Status, rec.Collection, rec.TotalCount, rec.ImportedCount, rec.Pages, rec.ErrorMessage, rec.UpdatedAt,
	)
	return err
}

// FindSiteImportByID returns one ledger row (ErrImportNotFound when missing).
func (r *SiteRepository) FindSiteImportByID(ctx context.Context, id uuid.UUID) (*sitedom.SiteImport, error) {
	var rec siteImportRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+siteImportCols+` FROM site_imports WHERE id = $1`, id.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sitedom.ErrImportNotFound
		}
		return nil, err
	}
	return siteImportFromRecord(rec), nil
}

// ListSiteImports returns one page of a site's imports, newest first.
func (r *SiteRepository) ListSiteImports(ctx context.Context, siteID uuid.UUID, limit, offset int) ([]*sitedom.SiteImport, error) {
	if limit <= 0 {
		limit = 30
	}
	var recs []siteImportRecord
	err := r.db.SelectContext(ctx, &recs, `SELECT `+siteImportCols+` FROM site_imports
		WHERE site_id = $1 ORDER BY created_at DESC, id DESC LIMIT $2 OFFSET $3`,
		siteID.String(), limit, offset)
	if err != nil {
		return nil, err
	}
	out := make([]*sitedom.SiteImport, 0, len(recs))
	for i := range recs {
		out = append(out, siteImportFromRecord(recs[i]))
	}
	return out, nil
}

// HasRunningSiteImport reports whether the site has a row awaiting or mid-
// pass — the second import request's refusal (ErrImportInFlight).
func (r *SiteRepository) HasRunningSiteImport(ctx context.Context, siteID uuid.UUID) (bool, error) {
	var count int
	err := r.db.GetContext(ctx, &count, `SELECT COUNT(*) FROM site_imports WHERE site_id = $1 AND status = ANY($2)`,
		siteID.String(), []string{sitedom.ImportStatusPending, sitedom.ImportStatusRunning})
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// FailStaleSiteImports settles the import rows no live pass will finish —
// see sitedom.SiteImportRepository's own doc comment on the method for why
// only a sweep can do this. Bounded by updated_at rather than created_at: a
// pass writes the row after every page, so a working import keeps pushing its
// own deadline out, and one that stopped moving is one that stopped existing.
// Rows already terminal are untouched by construction (the status filter), so
// this is safe to run on every tick.
func (r *SiteRepository) FailStaleSiteImports(ctx context.Context, updatedBefore time.Time, message string) (int64, error) {
	res, err := r.db.ExecContext(ctx, `
		UPDATE site_imports
		SET status = $3, error_message = $4, updated_at = NOW()
		WHERE status = ANY($1) AND updated_at < $2
	`, []string{sitedom.ImportStatusPending, sitedom.ImportStatusRunning}, updatedBefore,
		sitedom.ImportStatusFailed, message)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// -------------------------------------------------------------------------
// record <-> domain
// -------------------------------------------------------------------------

func siteFromRecord(rec siteRecord) *sitedom.Site {
	return &sitedom.Site{
		ID:               mustParseUUID(rec.ID),
		ProjectID:        mustParseUUID(rec.ProjectID),
		Name:             rec.Name,
		Slug:             rec.Slug,
		Starter:          rec.Starter,
		CloneFromSiteID:  parseUUIDPtr(rec.CloneFromSiteID),
		RepositoryID:     parseUUIDPtr(rec.RepositoryID),
		EnvironmentID:    parseUUIDPtr(rec.EnvironmentID),
		Status:           rec.Status,
		HostingMode:      rec.HostingMode,
		Domain:           rec.Domain,
		PublicURL:        rec.PublicURL,
		AutoDeploy:       rec.AutoDeploy,
		IngestNodeID:     parseUUIDPtr(rec.IngestNodeID),
		LeadAutomationID: parseUUIDPtr(rec.LeadAutomationID),
		LeadSealedToken:  rec.LeadSealedToken,
		LeadProjectID:    parseUUIDPtr(rec.LeadProjectID),
		LeadTags:         leadTagsFromJSON(rec.LeadTags),
		LeadAssigneeID:   parseUUIDPtr(rec.LeadAssigneeID),
		Locales:          localesFromJSON(rec.Locales),
		DefaultLocale:    rec.DefaultLocale,
		Branding:         brandingFromJSON(rec.Branding),
		ThemesEnabled:    rec.ThemesEnabled,
		FaviconKey:       rec.FaviconKey,
		FaviconName:      rec.FaviconName,
		FaviconMime:      rec.FaviconMime,
		ErrorMessage:     rec.ErrorMessage,
		CreatedBy:        parseUUIDPtr(rec.CreatedBy),
		CreatedAt:        rec.CreatedAt,
		UpdatedAt:        rec.UpdatedAt,
		DeletedAt:        rec.DeletedAt,
	}
}

func siteToRecord(s *sitedom.Site) siteRecord {
	return siteRecord{
		ID:               s.ID.String(),
		ProjectID:        s.ProjectID.String(),
		Name:             s.Name,
		Slug:             s.Slug,
		Starter:          s.Starter,
		CloneFromSiteID:  uuidPtrString(s.CloneFromSiteID),
		RepositoryID:     uuidPtrString(s.RepositoryID),
		EnvironmentID:    uuidPtrString(s.EnvironmentID),
		Status:           s.Status,
		HostingMode:      s.HostingMode,
		Domain:           s.Domain,
		PublicURL:        s.PublicURL,
		AutoDeploy:       s.AutoDeploy,
		IngestNodeID:     uuidPtrString(s.IngestNodeID),
		LeadAutomationID: uuidPtrString(s.LeadAutomationID),
		LeadSealedToken:  s.LeadSealedToken,
		LeadProjectID:    uuidPtrString(s.LeadProjectID),
		LeadTags:         leadTagsJSONPtr(s.LeadTags),
		LeadAssigneeID:   uuidPtrString(s.LeadAssigneeID),
		Locales:          localesJSON(s.Locales),
		DefaultLocale:    s.DefaultLocale,
		Branding:         brandingJSON(s.Branding),
		ThemesEnabled:    s.ThemesEnabled,
		FaviconKey:       s.FaviconKey,
		FaviconName:      s.FaviconName,
		FaviconMime:      s.FaviconMime,
		ErrorMessage:     s.ErrorMessage,
		CreatedBy:        uuidPtrString(s.CreatedBy),
		CreatedAt:        s.CreatedAt,
		UpdatedAt:        s.UpdatedAt,
		DeletedAt:        s.DeletedAt,
	}
}

// leadTagsJSON marshals the routing tags into the JSONB column — nil (not
// an empty array) when there are none, so "never configured" stays
// distinguishable from "configured with nothing".
func leadTagsJSON(tags []string) (json.RawMessage, error) {
	if len(tags) == 0 {
		return nil, nil
	}
	raw, err := json.Marshal(tags)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(raw), nil
}

// leadTagsJSONPtr is the non-erroring variant used by siteToRecord — the
// record copy never fails the surrounding write. Empty tags stay NULL (a
// nil pointer), matching the write path of leadTagsJSON.
func leadTagsJSONPtr(tags []string) *json.RawMessage {
	raw, _ := leadTagsJSON(tags)
	if len(raw) == 0 {
		return nil
	}
	return &raw
}

// leadTagsFromJSON reverses leadTagsJSON; a NULL column yields nil.
func leadTagsFromJSON(raw *json.RawMessage) []string {
	if raw == nil || len(*raw) == 0 {
		return nil
	}
	var tags []string
	if err := json.Unmarshal(*raw, &tags); err != nil {
		return nil
	}
	return tags
}

// localesJSON marshals a site's language set into its JSONB column. Unlike
// lead_tags the column is NOT NULL and an empty set is a real state (a
// single-language site), so nil travels as [] rather than NULL. The order is
// the display order the service normalised — never sorted here.
func localesJSON(locales []string) json.RawMessage {
	if len(locales) == 0 {
		return json.RawMessage("[]")
	}
	raw, err := json.Marshal(locales)
	if err != nil {
		return json.RawMessage("[]")
	}
	return json.RawMessage(raw)
}

// localesFromJSON reverses localesJSON; a NULL or unparsable column reads as
// a single-language site, which is what every pre-000140 row is.
func localesFromJSON(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var locales []string
	if err := json.Unmarshal(raw, &locales); err != nil {
		return nil
	}
	return locales
}

// brandingJSON marshals the site's brand colors into its JSONB column. Like
// locales the column is NOT NULL, so the empty set travels as {} rather than
// a NULL — the service only ever writes validated "#rrggbb" values.
func brandingJSON(b sitedom.SiteBranding) json.RawMessage {
	raw, err := json.Marshal(b)
	if err != nil || len(raw) == 0 || string(raw) == "null" {
		return json.RawMessage("{}")
	}
	return json.RawMessage(raw)
}

// brandingFromJSON reverses brandingJSON; a NULL or unparsable column reads
// as the empty set, which is what every pre-000144 row is.
func brandingFromJSON(raw json.RawMessage) sitedom.SiteBranding {
	var branding sitedom.SiteBranding
	if len(raw) == 0 {
		return branding
	}
	if err := json.Unmarshal(raw, &branding); err != nil {
		return sitedom.SiteBranding{}
	}
	return branding
}

func sitePublishTargetFromRecord(rec sitePublishTargetRecord) *sitedom.SitePublishTarget {
	config := rec.Config
	if len(config) == 0 {
		config = json.RawMessage(`{}`)
	}
	return &sitedom.SitePublishTarget{
		ID:        mustParseUUID(rec.ID),
		ProjectID: parseUUIDPtr(rec.ProjectID),
		Name:      rec.Name,
		Kind:      rec.Kind,
		Config:    config,
		Secret:    rec.Secret,
		CreatedBy: parseUUIDPtr(rec.CreatedBy),
		CreatedAt: rec.CreatedAt,
		UpdatedAt: rec.UpdatedAt,
		DeletedAt: rec.DeletedAt,
	}
}

func sitePublishTargetToRecord(t *sitedom.SitePublishTarget) sitePublishTargetRecord {
	config := t.Config
	if len(config) == 0 {
		config = json.RawMessage(`{}`)
	}
	return sitePublishTargetRecord{
		ID:        t.ID.String(),
		ProjectID: uuidPtrString(t.ProjectID),
		Name:      t.Name,
		Kind:      t.Kind,
		Config:    config,
		Secret:    t.Secret,
		CreatedBy: uuidPtrString(t.CreatedBy),
		CreatedAt: t.CreatedAt,
		UpdatedAt: t.UpdatedAt,
		DeletedAt: t.DeletedAt,
	}
}

func siteDeployFromRecord(rec siteDeployRecord) *sitedom.SiteDeploy {
	return &sitedom.SiteDeploy{
		ID:           mustParseUUID(rec.ID),
		SiteID:       mustParseUUID(rec.SiteID),
		TargetID:     parseUUIDPtr(rec.TargetID),
		CommitSHA:    rec.CommitSHA,
		RollbackOf:   parseUUIDPtr(rec.RollbackOf),
		Trigger:      rec.Trigger,
		Status:       rec.Status,
		ErrorMessage: rec.ErrorMessage,
		CreatedBy:    parseUUIDPtr(rec.CreatedBy),
		CreatedAt:    rec.CreatedAt,
		UpdatedAt:    rec.UpdatedAt,
	}
}

func siteDeployToRecord(d *sitedom.SiteDeploy) siteDeployRecord {
	return siteDeployRecord{
		ID:           d.ID.String(),
		SiteID:       d.SiteID.String(),
		TargetID:     uuidPtrString(d.TargetID),
		CommitSHA:    d.CommitSHA,
		RollbackOf:   uuidPtrString(d.RollbackOf),
		Trigger:      d.Trigger,
		Status:       d.Status,
		ErrorMessage: d.ErrorMessage,
		CreatedBy:    uuidPtrString(d.CreatedBy),
		CreatedAt:    d.CreatedAt,
		UpdatedAt:    d.UpdatedAt,
	}
}

// siteImportFromRecord decodes one ledger row; a malformed pages column
// degrades to an empty report rather than failing the read — the wizard would
// rather show the counters than error out.
func siteImportFromRecord(rec siteImportRecord) *sitedom.SiteImport {
	pages := make([]sitedom.SiteImportPageResult, 0)
	if len(rec.Pages) > 0 {
		_ = json.Unmarshal(rec.Pages, &pages)
	}
	return &sitedom.SiteImport{
		ID:            mustParseUUID(rec.ID),
		SiteID:        mustParseUUID(rec.SiteID),
		SourceURL:     rec.SourceURL,
		Collection:    rec.Collection,
		Mode:          rec.Mode,
		Status:        rec.Status,
		TotalCount:    rec.TotalCount,
		ImportedCount: rec.ImportedCount,
		Pages:         pages,
		ErrorMessage:  rec.ErrorMessage,
		CreatedBy:     parseUUIDPtr(rec.CreatedBy),
		CreatedAt:     rec.CreatedAt,
		UpdatedAt:     rec.UpdatedAt,
	}
}

// siteImportToRecord encodes the page report; the column is NOT NULL, so an
// unfinished report writes "[]" instead of a NULL.
func siteImportToRecord(imp *sitedom.SiteImport) siteImportRecord {
	pages, err := json.Marshal(imp.Pages)
	if err != nil || len(pages) == 0 || string(pages) == "null" {
		pages = []byte("[]")
	}
	return siteImportRecord{
		ID:            imp.ID.String(),
		SiteID:        imp.SiteID.String(),
		SourceURL:     imp.SourceURL,
		Collection:    imp.Collection,
		Mode:          imp.Mode,
		Status:        imp.Status,
		TotalCount:    imp.TotalCount,
		ImportedCount: imp.ImportedCount,
		Pages:         json.RawMessage(pages),
		ErrorMessage:  imp.ErrorMessage,
		CreatedBy:     uuidPtrString(imp.CreatedBy),
		CreatedAt:     imp.CreatedAt,
		UpdatedAt:     imp.UpdatedAt,
	}
}
