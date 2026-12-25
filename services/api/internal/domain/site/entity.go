// Package sitedom defines the Site aggregate — a website managed inside a
// project: Interstorm is its CMS and backend, Astro is its frontend build engine.
// The site's content lives as structured files in its Astro Git project, the
// build and preview run in a static environment, and publishing ships the
// built dist/ to external targets (see migration 000132_sites.sql).
package sitedom

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// Status values a Site can be in. Mirrors the sites.status CHECK constraint
// (migration 000132_sites.sql) exactly — every repository INSERT passes the
// status explicitly, so a zero value is rejected by the database rather than
// silently stored.
const (
	// StatusCreating is set by CreateSite at insert time and kept until the
	// provisioning worker claims the site.
	StatusCreating = "creating"
	// StatusProvisioning is the worker's lease state: a site claimed by
	// ClaimSiteForProvisioning while its starter is scaffolded, committed
	// and (when a repository is linked) pushed. A replica crash mid-lease
	// leaves the site here; the claim statement's stale reclaim picks it up
	// again once the lease is older than the reclaim window.
	StatusProvisioning = "provisioning"
	// StatusReady means the site's workspace is scaffolded and, when a
	// repository is linked, the initial commit is pushed.
	StatusReady = "ready"
	// StatusError carries ErrorMessage — a provisioning step failed. The
	// worker retries on the next tick only while the site is still
	// creating; an error status is terminal until the user acts.
	StatusError = "error"
)

// Hosting modes. Mirrors the sites.hosting_mode CHECK constraint
// (migrations 000135_site_hosting.sql and 000142_site_interstorm_hosting.sql) exactly — every repository INSERT
// passes the column explicitly, so a zero value is rejected by the database
// rather than silently stored.
const (
	// HostingModeInterstorm means the instance itself serves the site: one Caddy
	// server entry per site, listening on {slug}.<base domain> plus the site's own
	// domain once one is connected, with automatic TLS. The default for a newly
	// created site.
	HostingModeInterstorm = "interstorm"
	// HostingModeExternal means a user-managed server — the existing SSH/HTTP
	// publish targets carry the built dist/ there. The default for sites that
	// predate Interstorm hosting (the migration backfills them with it).
	HostingModeExternal = "external"
)

// Publish target kinds. Mirrors the site_publish_targets.kind CHECK
// constraint exactly. 'ssh' places dist/ on a server over SSH; 'http' POSTs
// it to an arbitrary endpoint.
const (
	TargetKindSSH  = "ssh"
	TargetKindHTTP = "http"
)

// Deploy statuses. Mirrors the site_deploys.status CHECK constraint exactly.
const (
	DeployStatusPending = "pending"
	DeployStatusRunning = "running"
	DeployStatusSuccess = "success"
	DeployStatusFailed  = "failed"
)

// Deploy triggers — what asked for the build (sites studio plan, stage 2).
// Mirrors the site_deploys."trigger" CHECK constraint of migration 000153
// exactly; every ledger row is written with one of them explicitly, so a
// missing value is a bug rather than a silent default.
//
// The ledger's "who started it" answer: the journal shows 'manual' rows as the
// owner's publishes, 'auto' as the studio's own republish after an edit, 'push'
// as a GitHub mirror arriving from outside and 'rollback' as a restore of an
// older version.
const (
	DeployTriggerManual   = "manual"
	DeployTriggerAuto     = "auto"
	DeployTriggerPush     = "push"
	DeployTriggerRollback = "rollback"
)

// Site is one website of a project. The Git repository is the source of
// truth; the environment is a disposable workspace (its volume survives
// restarts but not a host migration — after a loss the site is recreated by
// clone + npm install, which is exactly what the provisioning worker does
// for a fresh site anyway).
type Site struct {
	ID        uuid.UUID
	ProjectID uuid.UUID
	Name      string
	// Slug is unique per project among live rows (uq_sites_project_slug) —
	// the user-facing identifier, the same convention environments.slug
	// follows.
	Slug string
	// Starter is the Astro starter the site was scaffolded from. It stays on
	// the row as provenance: the project itself is plain Astro afterwards.
	Starter string
	// CloneFromSiteID is the duplication's provenance (growth-plan slice L,
	// decision 12): the site whose workspace the provisioning worker copies
	// instead of scaffolding a starter. Nil on every regular site. A copy
	// gets its own environment, its own domain and its own lead intake —
	// only the project files carry over.
	CloneFromSiteID *uuid.UUID
	// RepositoryID links the site's Git repository through the existing Git
	// integration (git_repositories). Nil until a repository is linked — a
	// site can be scaffolded before one exists.
	RepositoryID *uuid.UUID
	// EnvironmentID is the static environment the Astro project is built and
	// previewed in. Nil until provisioning creates it.
	EnvironmentID *uuid.UUID
	Status        string
	// HostingMode is where the built site is served from — 'interstorm' (the
	// instance host, Caddy site block, automatic TLS) or 'external' (a
	// user-managed server through the publish targets). Mirrors
	// ck_sites_hosting_mode; set explicitly on every insert.
	HostingMode string
	// Domain is the site's own hostname (slice F) — nil until the site is
	// given one. It is added beside the derived {slug}.<base domain> address,
	// it never replaces it: a site keeps answering on both.
	Domain *string
	// PublicURL is the address the site answers on — nil until the site has
	// been published/configured.
	PublicURL *string
	// AutoDeploy is the per-site auto-deploy switch (slice G): once the site
	// has had its first successful deploy, every push into its Git repository
	// rebuilds and ships to the last successful destination. Opt-in — the
	// site card's toggle is the only writer.
	AutoDeploy bool
	// IngestNodeID names the automation webhook trigger node that receives
	// this site's form submissions (leads). Bare uuid — the node belongs to
	// the automation engine's own tables.
	IngestNodeID *uuid.UUID
	// LeadAutomationID is the automation owning IngestNodeID, kept on the row
	// so the leads ledger can list its runs without an engine-side lookup.
	// Both ingest pointers stay nil until the intake is provisioned.
	LeadAutomationID *uuid.UUID
	// LeadSealedToken is the webhook token sealed through the platform secret
	// encryptor (same treatment as a publish target's secret). Nil until a
	// token has been generated; the plaintext is decryptable by the service
	// layer only and never leaves it unsealed.
	LeadSealedToken *string
	// Lead routing (growth-plan slice H, decision 8): the project that
	// receives the site's lead intake (nil — the site's own project, the
	// default routing), the extra tags every lead task carries and the
	// default assignee account (migration 000137).
	LeadProjectID  *uuid.UUID
	LeadTags       []string
	LeadAssigneeID *uuid.UUID
	// Locales is the site's language set (growth-plan slice L, decision 15) in
	// display order — ["en","ru"]. Empty means a single-language site, which
	// is every site that predates migration 000140. The set is what the CMS
	// renders its language picker from and what the workspace's Astro i18n
	// config is written to match.
	Locales []string
	// DefaultLocale is the language served without a URL prefix and the one a
	// new entry starts in; '' when the site is single-language. Always a
	// member of Locales when that set is non-empty — the service normalises
	// the two together.
	DefaultLocale string
	// Branding holds the site's brand colors (migration 000144) — the
	// branding panel's source of truth: {background, surface, text, brand,
	// brand_secondary} in "#rrggbb". The zero value is an empty set; the
	// workspace's brand stylesheet is written to match it (brand.mjs).
	Branding SiteBranding
	// ThemesEnabled offers the site the auto/light/dark theme switch
	// (migration 000144): the workspace gains a theme script and the CSS
	// gains a dark palette derived from the brand colors. Opt-in — a site
	// predating the migration stays without themes until the panel turns
	// them on.
	ThemesEnabled bool
	// FaviconKey is the object-storage key of the canonical favicon bytes
	// (migration 000144, the platform favicon's model): the workspace copy
	// is what brand.mjs writes, the key is what the API serves. Nil until
	// a favicon is set; FaviconName/FaviconMime describe the stored file.
	FaviconKey   *string
	FaviconName  string
	FaviconMime  string
	ErrorMessage *string
	CreatedBy    *uuid.UUID
	CreatedAt    time.Time
	UpdatedAt    time.Time
	DeletedAt    *time.Time
}

// SitePublishTarget is one place a built site can be published to. The shape
// follows the connectors of migration 000102/000104/000113/000115 and
// mail_mailboxes: ProjectID nil keeps the target workspace-wide, a non-nil
// value scopes it to one project.
type SitePublishTarget struct {
	ID        uuid.UUID
	ProjectID *uuid.UUID
	Name      string
	Kind      string
	// Config is the non-secret half of the configuration (host/port/user/
	// path for 'ssh', method/url/headers for 'http'), validated by the
	// service layer against the kind.
	Config json.RawMessage
	// Secret is the sealed credential (an SSH private key or password, a
	// bearer token) — sealed by internal/platform/secret, never returned
	// through DTOs. Empty means "no credential".
	Secret string
	// SecretSet is transient (never persisted): the service sets it before
	// clearing Secret, so the HTTP layer can tell the UI "a credential is
	// stored" without the sealed value ever crossing the boundary.
	SecretSet bool
	CreatedBy *uuid.UUID
	CreatedAt time.Time
	UpdatedAt time.Time
	DeletedAt *time.Time
}

// SiteDeploy is one publish attempt — the ledger row that makes "what is
// live and since when" answerable. Append-only history: nothing updates a
// row after it reaches a terminal status.
type SiteDeploy struct {
	ID     uuid.UUID
	SiteID uuid.UUID
	// TargetID is nil once the target row was deleted (SET NULL) — the
	// history of "what was published where" outlives the target.
	TargetID *uuid.UUID
	// CommitSHA is the repository commit that was built and shipped; empty
	// when the publish ran against uncommitted working-tree state.
	CommitSHA string
	// RollbackOf links a rollback's row to the successful deploy it rolls
	// back to (slice G, decision 5) — nil on every regular publish and
	// auto-deploy. SET NULL in the migration so the journal outlives the row
	// it points at.
	RollbackOf *uuid.UUID
	// Trigger says what asked for this build (migration 000153): 'manual',
	// 'auto', 'push' or 'rollback'. The studio's journal shows it as the row's
	// source, so an owner can tell their own «Опубликовать» from a publish the
	// pipeline ran after an edit.
	Trigger      string
	Status       string
	ErrorMessage *string
	CreatedBy    *uuid.UUID
	CreatedAt    time.Time
	UpdatedAt    time.Time
}
