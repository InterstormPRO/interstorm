package sitedom

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
)

// Service defines the Site use cases. Provisioning (scaffolding the starter,
// the initial commit, the push) happens off the request path in the
// site-provisioning worker — CreateSite only writes the row, creates the
// environment and queues the work by leaving the site in StatusCreating.
type Service interface {
	// ListSites returns one page of a project's sites plus the total count.
	ListSites(ctx context.Context, projectID uuid.UUID, filter SiteFilter, limit, offset int) ([]*Site, int64, error)
	GetSite(ctx context.Context, projectID, siteID uuid.UUID) (*Site, error)
	// CreateSite writes the site row (StatusCreating), creates its static
	// environment through the environment service and returns. The worker
	// then scaffolds, commits and pushes; failures land on StatusError with
	// ErrorMessage.
	CreateSite(ctx context.Context, projectID uuid.UUID, in CreateSiteInput) (*Site, error)
	// DuplicateSite creates a copy of an existing site (growth-plan slice L,
	// decision 12): the same starter and the same project files, a NEW
	// environment, and no inheritance of the original's domain, hosting
	// address, auto-deploy switch or lead intake. Only a ready site has a
	// workspace to copy. The copy is queued like any new site — the
	// provisioning worker copies the workspace instead of scaffolding, so the
	// caller polls the returned site's status.
	DuplicateSite(ctx context.Context, projectID, siteID uuid.UUID, in DuplicateSiteInput) (*Site, error)
	// UpdateSite patches the mutable fields (name, repository link, the
	// auto-deploy switch).
	UpdateSite(ctx context.Context, projectID, siteID uuid.UUID, in UpdateSiteInput) (*Site, error)
	// UpdateSiteHosting patches the site's hosting configuration (slice F):
	// the hosting mode selector, the domain and the public URL. The three
	// fields are independent — an absent one is left unchanged, a JSON null
	// clears it (the double pointers keep the two JSON shapes distinct).
	UpdateSiteHosting(ctx context.Context, projectID, siteID uuid.UUID, in UpdateSiteHostingInput) (*Site, error)
	// GetSiteDomainStatus returns the connect-domain wizard's view of an
	// Interstorm-hosted site (slice F3): the platform address the site answers on
	// out of the box, its own domain and the DNS records that would point it at
	// this instance, and the certificate state. Reading it also brings the
	// gateway entry and the advertised public URL in step with the site's
	// addresses. 'external' sites are refused — their DNS points at the
	// user's own server.
	GetSiteDomainStatus(ctx context.Context, projectID, siteID uuid.UUID) (*SiteDomainStatus, error)
	// SetSiteLanguages stores the site's language set (growth-plan slice L,
	// decision 15) and carries it into the workspace: the Astro config gets
	// Astro's own i18n block, the content collections get a locale field the
	// CMS renders as a language picker. An empty set returns the site to one
	// language and removes both. The set is always persisted; the workspace
	// half runs only for a ready site — otherwise the result reports
	// Applied=false and provisioning writes the config when the workspace
	// exists.
	SetSiteLanguages(ctx context.Context, projectID, siteID uuid.UUID, in SetSiteLanguagesInput) (*SetSiteLanguagesResult, error)
	// SetSiteBranding stores the site's branding set (migration 000144) and
	// carries it into the workspace: brand.mjs writes public/paca-brand.css
	// from the colors, public/paca-theme.js when themes are enabled, the
	// favicon copy and the head injection in src/**. The set is always
	// persisted; the workspace half runs only for a ready site — otherwise
	// the result reports Applied=false and the provisioner applies the same
	// pass before the initial commit.
	SetSiteBranding(ctx context.Context, projectID, siteID uuid.UUID, in SetSiteBrandingInput) (*SiteBrandingResult, error)
	// ApplySiteKit writes the site kit into the workspace (sites-kit plan,
	// slice 1): src/paca-kit/ — the shared head/header/footer/layout and the
	// Button/LeadForm components, the stylesheet that reads the brand tokens,
	// forms.json with the site's named lead forms — plus the 'site' content
	// collection's seed entry and its wiring into the site's own content
	// config. Nothing is stored: the kit is derived from the site's row, and
	// both the branding save and the provisioner re-apply it, so this is the
	// explicit retry the panel and the site's AI agent call.
	ApplySiteKit(ctx context.Context, projectID, siteID uuid.UUID) (*SiteKitResult, error)
	// ProposeSiteBranding renders a URL inside the site's environment and
	// returns the branding it suggests (colors + favicon candidates) — a
	// proposal the panel shows before the user applies it. Nothing is
	// persisted; ErrSiteNotReady when the site has no workspace to render
	// in.
	ProposeSiteBranding(ctx context.Context, projectID, siteID uuid.UUID, rawURL string) (*BrandingProposal, error)
	// SetSiteFavicon stores the favicon's canonical bytes in object storage
	// and applies them into the workspace (row first, then the workspace
	// copy + head injection when the site is ready); the result says whether
	// that pass happened and why not.
	SetSiteFavicon(ctx context.Context, projectID, siteID uuid.UUID, in SetSiteFaviconInput) (*SiteFaviconResult, error)
	// SetSiteFaviconFromURL downloads a favicon from an absolute http(s)
	// URL and stores it the same way an upload does.
	SetSiteFaviconFromURL(ctx context.Context, projectID, siteID uuid.UUID, rawURL string) (*SiteFaviconResult, error)
	// ClearSiteFavicon removes the favicon from the row, the object storage
	// and the workspace; the result says whether the workspace pass happened.
	ClearSiteFavicon(ctx context.Context, projectID, siteID uuid.UUID) (*SiteFaviconResult, error)
	// GetSiteFavicon returns the stored favicon's bytes with their MIME
	// type — the panel's preview and the published page's icon source.
	GetSiteFavicon(ctx context.Context, projectID, siteID uuid.UUID) (*SiteFaviconContent, error)
	// --- Site fonts (the branding panel's typography section) -----------
	// UploadSiteFonts stores one font package (zip archives and/or single
	// font files), registers the families it parses into the branding set
	// and re-applies the branding best effort, like the favicon writes.
	UploadSiteFonts(ctx context.Context, projectID, siteID uuid.UUID, in UploadSiteFontsInput) (*Site, error)
	// AddGoogleFont imports one open-licensed family from the Google Fonts
	// catalog: the chosen weights (latin + cyrillic faces) are downloaded,
	// stored and registered like an upload.
	AddGoogleFont(ctx context.Context, projectID, siteID uuid.UUID, in AddGoogleFontInput) (*Site, error)
	// DeleteSiteFont drops one collected family: its stored bytes, the row's
	// entry, and any slot that used it.
	DeleteSiteFont(ctx context.Context, projectID, siteID, familyID uuid.UUID) error
	// SearchSiteFonts reads the open-font catalog (cached server-side) and
	// answers the panel's search box.
	SearchSiteFonts(ctx context.Context, query string) ([]FontSearchItem, error)
	// --- Site AI documents (migration 000146 — the materials the site's
	// AI editing receives as conversation attachments) ---

	// ListSiteAIDocuments returns one page of the site's documents, newest
	// first.
	ListSiteAIDocuments(ctx context.Context, projectID, siteID uuid.UUID, limit, offset int) ([]*SiteAIDocument, error)
	// StoreSiteDocument validates the policy (type, size, per-site cap),
	// stores the bytes in object storage and extracts the text synchronously
	// (pdf — doc-worker, docx — in place), landing the status on the row.
	StoreSiteDocument(ctx context.Context, projectID, siteID uuid.UUID, in StoreSiteDocumentInput) (*SiteAIDocument, error)
	// GetSiteAIDocument returns one document's metadata (ErrSiteAIDocumentNotFound
	// when it belongs to another site).
	GetSiteAIDocument(ctx context.Context, projectID, siteID, documentID uuid.UUID) (*SiteAIDocument, error)
	// GetSiteAIDocumentContent returns the document's bytes with their MIME
	// type — the preview download and the attach copy read it.
	GetSiteAIDocumentContent(ctx context.Context, projectID, siteID, documentID uuid.UUID) ([]byte, string, error)
	// DeleteSiteAIDocument removes one document row (the stored bytes are
	// dropped best-effort).
	DeleteSiteAIDocument(ctx context.Context, projectID, siteID, documentID uuid.UUID) error
	// AttachSiteDocument copies the document's bytes into a conversation as
	// an attachment through the attachment service and returns the new
	// attachment's ID — the composer's first-message pattern for the site's
	// AI panel.
	AttachSiteDocument(ctx context.Context, projectID, siteID uuid.UUID, in AttachSiteDocumentInput) (uuid.UUID, error)
	// DeleteSite soft-deletes the site row. The environment and the
	// repository are NOT touched — a site deletion must never destroy the
	// user's code; the environment keeps living as a normal environment.
	DeleteSite(ctx context.Context, projectID, siteID uuid.UUID) error
	// RetryProvisioning moves an errored site back to StatusCreating so the
	// worker picks it up again — the user-facing "try again" after a failed
	// provisioning.
	RetryProvisioning(ctx context.Context, projectID, siteID uuid.UUID) (*Site, error)

	// ListPublishTargets returns the targets visible to projectID (workspace
	// rows plus the project's own). Secrets are never part of the returned
	// entities' DTO path — the service clears Secret before returning.
	ListPublishTargets(ctx context.Context, projectID uuid.UUID) ([]*SitePublishTarget, error)
	CreatePublishTarget(ctx context.Context, projectID uuid.UUID, in CreatePublishTargetInput) (*SitePublishTarget, error)
	UpdatePublishTarget(ctx context.Context, projectID, targetID uuid.UUID, in UpdatePublishTargetInput) (*SitePublishTarget, error)
	DeletePublishTarget(ctx context.Context, projectID, targetID uuid.UUID) error
	// SetupTargetWebServer is the SSH wizard (slice F, variant B): fingerprint
	// the target's web server, write a vhost for the domain with the target's
	// publish path as its docroot, reload the server and attempt the ACME
	// certificate. Only 'ssh' targets qualify; the manual target stays the
	// fallback either way.
	SetupTargetWebServer(ctx context.Context, projectID, targetID uuid.UUID, in SSHWebServerSetupInput) (*SSHWebServerSetup, error)

	// ListDeploys returns one page of a site's deploy ledger, newest first.
	ListDeploys(ctx context.Context, projectID, siteID uuid.UUID, limit, offset int) ([]*SiteDeploy, error)
	// GetPublishStatus is the studio header's read: the site's live address,
	// whether the workspace has content the live site does not, and what the
	// pipeline is doing now. The workspace's git state is read best-effort —
	// an environment that cannot be reached leaves the git half empty instead
	// of failing the read, because the header must still show the address.
	GetPublishStatus(ctx context.Context, projectID, siteID uuid.UUID) (*PublishStatus, error)
	// Publish builds the site in its environment (astro build) and ships the
	// dist/ to the target, recording the attempt in the deploy ledger. The
	// build+ship runs off the request path — Publish returns as soon as the
	// pending ledger row exists and the caller polls the ledger for the
	// terminal status.
	Publish(ctx context.Context, projectID, siteID uuid.UUID, in PublishInput) (*SiteDeploy, error)
	// RollbackDeploy rebuilds the site from a past successful deploy's
	// commit (slice G, decision 5): a git worktree checks the CommitSHA out
	// beside the workspace, astro build runs in it and the dist ships to the
	// deploy's destination. The new ledger row links back via RollbackOf;
	// the main workspace is never detached. Off the request path like
	// Publish.
	RollbackDeploy(ctx context.Context, projectID, siteID, deployID uuid.UUID, createdBy *uuid.UUID) (*SiteDeploy, error)
	// AutoDeployOnPush is the auto-deploy trigger (slice G): called from the
	// Git router's push handling, best-effort — it deploys the site behind
	// repositoryID when the site opted in (AutoDeploy), is ready and had at
	// least one successful deploy, shipping to that deploy's destination.
	// ref is the pushed branch (the workspace fast-forwards onto it) and sha
	// the pushed tip (recorded on the ledger row); both may be empty.
	// Anything else is a no-op; errors are the caller's to log.
	AutoDeployOnPush(ctx context.Context, repositoryID uuid.UUID, ref, sha string) error

	// --- Leads (slice D — a lead is a task) ---

	// LeadIntake returns the site's lead intake: the automation and webhook
	// node that receive the site form's submissions, the webhook path under
	// /api/v1 and the current token (unsealed for the caller). The first call
	// provisions the intake — the inbox task, the api_trigger → create_task
	// automation and its token — when it does not exist yet.
	LeadIntake(ctx context.Context, projectID, siteID uuid.UUID) (*SiteLeadIntake, error)
	// RegenerateLeadToken revokes the site's current webhook token and mints
	// a new one, returning its plaintext — the only time it is available.
	RegenerateLeadToken(ctx context.Context, projectID, siteID uuid.UUID) (string, error)
	// ListLeadRuns returns the newest page of the intake automation's runs —
	// the leads ledger (the engine's listing is cursor-based; the page is
	// always the newest `limit` runs). Provisioning happens on the first
	// call, like LeadIntake.
	ListLeadRuns(ctx context.Context, projectID, siteID uuid.UUID, limit int) ([]*automationdom.Run, error)
	// UpdateLeadRouting reconfigures where the site's leads land (slice H,
	// decision 8): the receiving project (nil — the site's own), the extra
	// tags every lead task carries and the default assignee account. A
	// cross-project target provisions the intake in the receiver project
	// (its own webhook + token) and deactivates the previous intake; the
	// returned intake carries the fresh plaintext token.
	UpdateLeadRouting(ctx context.Context, projectID, siteID, actorID uuid.UUID, in SiteLeadRoutingInput) (*SiteLeadIntake, error)

	// --- Named forms (migration 000152) ---

	// ListSiteForms returns the site's forms, the primary one first. The first
	// call over a site that has none creates its 'main' row and adopts whatever
	// intake the legacy sites columns carry, so the listing never answers empty
	// for a site that collects leads.
	ListSiteForms(ctx context.Context, projectID, siteID uuid.UUID) ([]*SiteFormRead, error)
	// CreateSiteForm adds one named form. The slug is the page's anchor and the
	// forms.json key, so it is validated strictly and never reused; the form
	// starts without a destination until SetFormDestination names one.
	CreateSiteForm(ctx context.Context, projectID, siteID uuid.UUID, in SiteFormInput) (*SiteFormRead, error)
	// UpdateSiteForm rewrites the labels and the field set. The slug is
	// immutable — a payload that carries a different one is refused rather than
	// silently ignored, because a page already renders the old one.
	UpdateSiteForm(ctx context.Context, projectID, siteID, formID uuid.UUID, in SiteFormInput) (*SiteFormRead, error)
	// DeleteSiteForm removes one form and takes its provisioned graph down with
	// it. The site's primary form is protected: the /leads endpoints are served
	// from it, so it is re-pointed instead of deleted.
	DeleteSiteForm(ctx context.Context, projectID, siteID, formID uuid.UUID) error
	// SetFormDestination decides where the form posts: a lead task behind its
	// own provisioned graph, or a webhook node of one of the project's
	// automations. actorID is checked against the routing target's membership.
	// The returned plaintext token is the only time the credential is available;
	// it is empty when the write kept the credential the form already had.
	SetFormDestination(ctx context.Context, projectID, siteID, actorID, formID uuid.UUID, in SiteFormDestinationInput) (*SiteFormRead, string, error)
	// RegenerateFormToken revokes the form's current webhook token and mints a
	// new one, returning its plaintext. A form with no destination yet is
	// provisioned first, so the call always ends with a usable credential.
	RegenerateFormToken(ctx context.Context, projectID, siteID, formID uuid.UUID) (string, error)
	// ListFormRuns returns the newest page of the form's intake automation's
	// runs — one submission per run. A form with no destination has none.
	ListFormRuns(ctx context.Context, projectID, siteID, formID uuid.UUID, limit int) ([]*automationdom.Run, error)
	// ListFormDestinations offers the destination picker its candidates: the
	// project's automations and the webhook nodes each already has.
	ListFormDestinations(ctx context.Context, projectID, siteID uuid.UUID) ([]*SiteFormDestinationOption, error)

	// --- Pages (slice 3 — the route inventory and one new page's write) ---

	// ListSitePages inventories the site's routes live: the kit's 'pages'
	// collection plus the .astro files under src/pages the kit does not own,
	// read inside the site's environment, so routes created by hand, by an
	// agent or by the studio all appear without a row to keep in sync. The site
	// must be StatusReady — a workspace that isn't scaffolded has no pages.
	ListSitePages(ctx context.Context, projectID, siteID uuid.UUID) ([]SitePage, error)
	// CreateSitePage lands one new page: the route becomes an entry in the
	// kit's 'pages' collection, written in the site's default locale, an
	// existing route is refused rather than overwritten, and AddToMenu appends
	// the page to the site settings' menu when the settings exist. The entry
	// auto-commits when the site has a Git repository linked.
	CreateSitePage(ctx context.Context, projectID, siteID, actorID uuid.UUID, in SitePageInput) (*SitePage, error)
	// SetSitePageChrome toggles the header and the footer on one template
	// page: the flags are written into its 'pages' collection entry, so the
	// page drops the chrome the rest of the site keeps. The kit is re-applied
	// first when its schema predates the flags, because an older schema would
	// strip them on the next content read. The entry auto-commits when the
	// site has a Git repository linked.
	SetSitePageChrome(ctx context.Context, projectID, siteID, actorID uuid.UUID, in SitePageChromeInput) (*SitePage, error)
	// GetSitePageSource reads one page's own file text live from the
	// workspace: a template page's 'pages' collection entry or a custom
	// page's markup under src/pages. The path is the one the inventory
	// reported; a file the workspace does not have is refused, and so is
	// the kit's own generated markup, which the kit re-applies from its
	// templates.
	GetSitePageSource(ctx context.Context, projectID, siteID uuid.UUID, file string) (*SitePageSource, error)
	// SaveSitePageSource replaces one page's file text and auto-commits it
	// when the site has a Git repository linked — the code view's save. A
	// collection entry must still be a JSON object; a custom page's body
	// must not carry the kit's marker; an existing page is edited, never
	// created here.
	SaveSitePageSource(ctx context.Context, projectID, siteID, actorID uuid.UUID, in SitePageSourceInput) (*SitePageSource, error)
	// DeleteSitePage unlinks one page's own file — the code view's danger zone.
	// The path is the one the inventory reported; the page answering the site's
	// root is refused (ErrSitePageHomeProtected), as is the kit's own markup. The
	// removal auto-commits when the site has a Git repository linked and publishes
	// nothing: menu links, footer links and the page's picture folder are left as
	// they were, and the live site keeps serving the old page until the owner
	// publishes again.
	DeleteSitePage(ctx context.Context, projectID, siteID, actorID uuid.UUID, in SitePageDeleteInput) (*SitePageDeletion, error)
	// GetKitManifest reads the kit's editable-field contract from
	// src/paca-kit/kit.manifest.json inside the site's environment. A workspace
	// whose kit carries no manifest answers an empty one rather than an error —
	// the inline editor still works, it just labels fields by their path.
	GetKitManifest(ctx context.Context, projectID, siteID uuid.UUID) (*KitManifest, error)

	// --- Content (slice B — the CMS editor over the Astro collections) ---

	// RefreshContentSchemas runs the dump script inside the site's
	// environment and caches the result (site_content_schemas). The site
	// must be StatusReady — a workspace that isn't scaffolded has nothing
	// to dump.
	RefreshContentSchemas(ctx context.Context, projectID, siteID uuid.UUID) (*ContentSchemaDump, error)
	// ListContentCollections returns the cached dump's collections,
	// refreshing once when no dump exists yet.
	ListContentCollections(ctx context.Context, projectID, siteID uuid.UUID) ([]ContentCollection, error)
	// GetContentEntry reads one content file live from the environment.
	// The path is collection-relative and validated against traversal.
	GetContentEntry(ctx context.Context, projectID, siteID uuid.UUID, collection, path string) (json.RawMessage, error)
	// SaveContentEntry validates the data against the collection's schema
	// inside the environment, writes the file and — when the site has a Git
	// repository linked — auto-commits and pushes, then refreshes the schema
	// cache (decision 4).
	SaveContentEntry(ctx context.Context, projectID, siteID uuid.UUID, in SaveContentEntryInput) error
	// EnsurePreview brings the site's astro dev server up inside its
	// environment, wires the click-to-edit integration into the Astro config
	// (growth-plan slice J — the CMS preview) and exposes the dev port to the
	// browser, returning the address to embed (see PreviewState). The port
	// forwarding and the restart that publishes it are this method's job, not
	// the caller's: a preview that has to be assembled from three frontend
	// round-trips is a preview that shows mixed content.
	EnsurePreview(ctx context.Context, projectID, siteID uuid.UUID) (*PreviewState, error)
	// ListSiteImages reports the site's image library (public/images and
	// its per-page folders under public/images/pages, with the details each
	// folder stores in .metadata.json — growth-plan slice J). An empty page
	// asks for the whole library, otherwise for that page's folder alone.
	ListSiteImages(ctx context.Context, projectID, siteID uuid.UUID, page string) ([]SiteImage, error)
	// UploadSiteImage lands one uploaded file into the library — the page's
	// folder when the input names one — and auto-commits when the site has a
	// Git repository linked.
	UploadSiteImage(ctx context.Context, projectID, siteID uuid.UUID, in UploadSiteImageInput) (*SiteImage, error)
	// GenerateSiteImage draws one library image with the instance's
	// configured image provider (growth-plan slice K) and lands it through
	// the same write + auto-commit path as an upload.
	GenerateSiteImage(ctx context.Context, projectID, siteID uuid.UUID, in GenerateSiteImageInput) (*SiteImage, error)
	// UpdateSiteImageMetadata writes one image's alt/focalPoint/crop into
	// the .metadata.json of the folder that holds it — only the keys the
	// patch carries change.
	UpdateSiteImageMetadata(ctx context.Context, projectID, siteID uuid.UUID, name, page string, patch SiteImageMetadataPatch) (*SiteImage, error)
	// DeleteSiteImage removes one image and its metadata entry.
	DeleteSiteImage(ctx context.Context, projectID, siteID uuid.UUID, name, page string) error
	// GetSiteImageContent reads one library image's bytes as base64 — the
	// library's thumbnails ride it (the browser has no route to the
	// environment's filesystem).
	GetSiteImageContent(ctx context.Context, projectID, siteID uuid.UUID, name, page string) (string, error)
	// CommitSiteWorkspace commits the whole site workspace (growth-plan slice
	// K, studio stage 2): the landing half of "Править с ИИ" — an agent turn that
	// edited files in the environment finalizes through it and the auto-deploy
	// trigger picks the commit up. The answer is the workspace's own report:
	// whether anything landed, and the commit's sha when it did.
	CommitSiteWorkspace(ctx context.Context, projectID, siteID uuid.UUID, message string) (*WorkspaceCommit, error)

	// --- Import by URL (slice L — decision 13) ---

	// DiscoverSiteImport reads the source site's robots.txt and sitemap.xml
	// and returns the page tree the wizard shows checkboxes for. It is
	// synchronous but bounded: one robots.txt, one sitemap (one level of
	// sitemap index), no page bodies. Catalog paths are announced with
	// ImportPageKindCatalog so the user can pick a section's index without
	// committing to everything under it.
	DiscoverSiteImport(ctx context.Context, projectID, siteID uuid.UUID, rawURL string) ([]SiteImportPage, error)
	// StartSiteImport writes the ledger row for the selected pages and returns
	// immediately — the crawl-plus-write pass runs off the request path over
	// the row, the same shape as Publish. The caller polls GetSiteImport.
	StartSiteImport(ctx context.Context, projectID, siteID uuid.UUID, in ImportSiteInput) (*SiteImport, error)
	// GetSiteImport returns one ledger row of the site (ErrImportNotFound
	// when it belongs to another site).
	GetSiteImport(ctx context.Context, projectID, siteID, importID uuid.UUID) (*SiteImport, error)
	// ListSiteImports returns one page of a site's imports, newest first.
	ListSiteImports(ctx context.Context, projectID, siteID uuid.UUID, limit, offset int) ([]*SiteImport, error)
}

// --- Input types ---

// CreateSiteInput carries the fields required to create a site. Starter is
// validated against the supported set; RepositoryID is optional — a site can
// be scaffolded before a repository is linked and pushed later. Locales /
// DefaultLocale / ThemesEnabled (migration 000140 + 000144) are the creation
// wizard's language and theme choices: the language set normalises through
// the same rules SetSiteLanguages applies, and the provisioner applies the
// whole pass before the first commit.
type CreateSiteInput struct {
	Name          string
	Slug          string
	Starter       string
	Locales       []string
	DefaultLocale string
	ThemesEnabled bool
	RepositoryID  *uuid.UUID
	CreatedBy     *uuid.UUID
}

// DuplicateSiteInput carries the fields required to copy a site. The starter
// is never asked for — the copy gets the source site's. RepositoryID is the
// pre-created empty repository the copy pushes to (the provider SPI cannot
// create repositories, so the user creates one and links it here); nil means
// the workspace lives on in the environment until a repository is linked.
type DuplicateSiteInput struct {
	Name         string
	Slug         string
	RepositoryID *uuid.UUID
	CreatedBy    *uuid.UUID
}

// UpdateSiteInput carries mutable site fields. A nil pointer means "leave
// unchanged"; RepositoryID is a double pointer so an explicit
// &nil can unlink the repository. AutoDeploy is the per-site auto-deploy
// switch (slice G) — nil leaves it unchanged.
type UpdateSiteInput struct {
	Name         *string
	RepositoryID **uuid.UUID
	AutoDeploy   *bool
}

// UpdateSiteHostingInput carries the mutable hosting fields (slice F). A nil
// pointer means "leave unchanged"; the double pointers keep the three JSON
// shapes distinct: key omitted (unchanged), null (clear) and a value
// (set). HostingMode must be 'interstorm' or 'external'.
type UpdateSiteHostingInput struct {
	HostingMode *string
	Domain      **string
	PublicURL   **string
}

// CreatePublishTargetInput carries the fields required to register a publish
// target. Secret is the raw credential — the service seals it through
// internal/platform/secret before it ever reaches storage.
type CreatePublishTargetInput struct {
	Name   string
	Kind   string
	Config json.RawMessage
	Secret string
	// Workspace-wide when true (project_id NULL); the service decides the
	// scope from the caller's permission, never from a client-supplied flag
	// alone — see sitesvc's own doc comment on scope rules.
	Workspace bool
	CreatedBy *uuid.UUID
}

// UpdatePublishTargetInput carries mutable target fields. Secret is nil to
// keep the stored credential, non-nil (possibly empty) to replace it.
type UpdatePublishTargetInput struct {
	Name   *string
	Config *json.RawMessage
	Secret *string
}

// PublishInput carries the fields required to publish a site. TargetID is
// required for an 'external' site; a 'interstorm'-hosted site publishes without
// one — the dist lands in the deployment's hosting volume and the gateway
// picks it up (slice F's variant A).
type PublishInput struct {
	TargetID  uuid.UUID
	CreatedBy *uuid.UUID
}

// SiteLeadIntake is the site's lead intake view: where the site form posts
// and which token authorises it. WebhookPath is the route under /api/v1
// (the web layer builds the absolute URL from its own origin, the same way
// the automation builder shows a node's webhook). Token is the plaintext
// webhook token — empty when no token has been generated yet.
type SiteLeadIntake struct {
	AutomationID uuid.UUID
	NodeID       uuid.UUID
	WebhookPath  string
	Token        string
	HasToken     bool
	// InboxTaskID is the task every lead becomes a child of — the api_trigger
	// node's fixed target. Nil when the graph cannot be read back.
	InboxTaskID *uuid.UUID
	// TargetProjectID is the project the intake lives in — the site's own
	// project unless routing points elsewhere (slice H). The routing echo
	// (tags, assignee) lets the leads panel render the current configuration
	// without a second read.
	TargetProjectID uuid.UUID
	Tags            []string
	AssigneeID      *uuid.UUID
}

// SiteLeadRoutingInput carries the desired lead routing configuration.
// ProjectID nil (or equal to the site's own project) means the default
// routing — the leads land in the site's project. Tags replace the previous
// set wholesale; AssigneeID nil clears the default assignee.
type SiteLeadRoutingInput struct {
	ProjectID  *uuid.UUID
	Tags       []string
	AssigneeID *uuid.UUID
}

// PreviewState is the result of one EnsurePreview call: whether the site's dev
// server answers, and the address the browser should embed.
//
// The three non-ready states are deliberately distinct rather than one boolean,
// because each has a different remedy and the panel has to say which one it is
// waiting for:
//
//   - Installing — the workspace is still npm-installing its dependencies. The
//     install runs on in the background and the next poll finds the server
//     startable, so the caller keeps polling.
//   - PendingRestart — the environment's port forwards exist on paper but the
//     running container does not publish them yet, and the restart that would
//     fix it either failed or is still owed. Nothing is broken; the panel shows
//     its Retry banner.
//   - neither, and Ready is false — reported as an error, never as a state.
//
// PreviewURL is the address to embed. Empty means "no embeddable address for
// this deployment": a plain-HTTP install whose dev port is reachable only by
// host:port, or an HTTPS install with no gateway proxy wired. The panel then
// reports the preview unavailable rather than loading http:// into an https://
// page and letting the browser block it.
type PreviewState struct {
	Ready      bool
	Port       int
	Installing bool
	// PendingRestart marks a preview that needs an environment restart before
	// its port can be published (see above).
	PendingRestart bool
	PreviewURL     string
}
