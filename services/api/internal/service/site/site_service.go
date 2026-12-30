// Package sitesvc implements the Site application service — the use-case
// layer for the Sites section (see the Astro Sites architecture plan):
// sites are projects' Astro websites, Interstorm being their CMS/backend.
// CreateSite only writes the row and queues the environment; the actual
// scaffolding/commit/push work happens in the site-provisioning worker
// over Provisioner below.
package sitesvc

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/netguard"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/secret"
	activitysvc "github.com/InterstormPRO/interstorm/services/api/internal/service/activity"
)

// defaultStarter is the starter a site gets when the caller doesn't pick
// one — Astro's minimal, the smallest official template.
const defaultStarter = "minimal"

// supportedStarters is the set the provisioning worker knows how to
// scaffold — the official Astro starters approved for MVP (decision 9 of
// the architecture plan). A name outside this set is rejected at CreateSite
// rather than failing deep inside the environment with a raw npm error.
var supportedStarters = map[string]bool{
	"minimal":   true,
	"blog":      true,
	"portfolio": true,
	"marks":     true,
}

// slugPattern is the URL-safe slug shape: lowercase letters, digits and
// single dashes, 1-63 chars — the same convention environments' slugs
// follow.
var slugPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// maxSiteSlugLength is DNS's label ceiling: a site's slug is the leftmost label
// of the address it is served on.
const maxSiteSlugLength = 63

// reservedSiteSlugs are the host labels the deployment itself answers on (or
// conventionally keeps) under the instance's base domain. A site may not take
// one: {slug}.<base domain> would then shadow a real service of the instance
// instead of serving a website.
var reservedSiteSlugs = map[string]bool{
	"www":            true,
	"apex":           true,
	"api":            true,
	"admin":          true,
	"auth":           true,
	"sso":            true,
	"oidc":           true,
	"login":          true,
	"mail":           true,
	"smtp":           true,
	"imap":           true,
	"pop":            true,
	"mx":             true,
	"dmarc":          true,
	"gateway":        true,
	"ws":             true,
	"wss":            true,
	"livekit":        true,
	"rtc":            true,
	"storage":        true,
	"rustfs":         true,
	"minio":          true,
	"s3":             true,
	"files":          true,
	"kb":             true,
	"db":             true,
	"pg":             true,
	"postgres":       true,
	"redis":          true,
	"valkey":         true,
	"git":            true,
	"registry":       true,
	"internal":       true,
	"intranet":       true,
	"status":         true,
	"healthz":        true,
	"plugins":        true,
	"plugins-mcp":    true,
	"plugins-skills": true,
	"agent-bridge":   true,
}

// validateSiteSlug normalizes and checks a site's slug. The slug is the label of
// the address the site is served on, so both its shape and its length are hard
// limits rather than style, and a label the instance keeps for itself is refused.
func validateSiteSlug(raw string) (string, error) {
	slug := strings.TrimSpace(strings.ToLower(raw))
	if len(slug) == 0 || len(slug) > maxSiteSlugLength || !slugPattern.MatchString(slug) {
		return "", sitedom.ErrSiteSlugInvalid
	}
	if reservedSiteSlugs[slug] {
		return "", sitedom.ErrSiteSlugInvalid
	}
	// The preview-proxy namespace belongs to the studio, not to a site: every
	// pv-<hex> label under the base domain is a dev server the gateway is
	// already proxying, and a site allowed to mint one could be served a
	// stranger's preview (or shadow a real one).
	if strings.HasPrefix(slug, previewLabelPrefix) {
		return "", sitedom.ErrSiteSlugInvalid
	}
	return slug, nil
}

// domainPattern is the hostname shape a site's domain must match: dot-
// separated labels of letters, digits and dashes (a label may not start or
// end with a dash), at least two labels, no scheme, no port, no path.
var domainPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

// maxDomainLength is the DNS ceiling a hostname may reach.
const maxDomainLength = 253

const (
	maxSiteNameLength   = 100
	maxTargetNameLength = 100
)

// Service implements sitedom.Service.
type Service struct {
	repo      sitedom.Repository
	envs      environmentdom.EnvironmentService
	encryptor *secret.Encryptor
	activity  activitysvc.Recorder
	now       func() time.Time

	// The content pipeline's collaborators (WithContent). Optional — nil
	// keeps the cache-backed methods working while exec-backed operations
	// fail with ErrContentExecFailed.
	contentEnv      siteEnvironmentAccess
	contentGit      gitCredentialMinter
	contentGitRepos gitRepositoryFinder

	// The image library's AI entry (WithImageGen, slice K): the admin-
	// configured provider behind the generate endpoint. Optional — nil
	// fails with ErrSiteImageGenUnavailable.
	imageGen imageGenerator

	// The lead intake's collaborators (WithLeads, slices D/H): the automation
	// engine that owns the webhook node, the task service the inbox task is
	// created through and the project member repository the routing's
	// assignee and the lead notification resolve through. Optional — nil
	// automations/tasks make every leads method fail with
	// ErrLeadIntakeUnavailable instead of provisioning; nil members just
	// resolves no assignee and skips the notify node.
	leadsAutomations leadAutomations
	leadsTasks       leadTasks
	leadsMembers     leadMembers
	// leadsCross is the super admin's cross-project allow-list (WithCrossProjectGate,
	// migration 000155): it decides whether a site project may route its leads — and
	// so provision an automation and tasks — inside another project at all.
	leadsCross leadCrossGate
	// leadTaskTypes validates a lead task's type against the target project
	// (WithLeadTaskTypes, migration 000156). Optional — nil refuses a named
	// type with ErrLeadIntakeUnavailable.
	leadTaskTypes leadTaskTypes
	// leadMailboxes picks the sendable mailbox a lead notification writes
	// through (WithLeadMailboxes, migration 000156). Optional — nil refuses a
	// notification list with ErrLeadNotifyMailboxMissing.
	leadMailboxes leadMailboxes

	// The Interstorm hosting's deployment half (WithInterstormHosting, slice F variant A):
	// the base domain subdomains are minted under, the shared volume published
	// dist lands in, and the gateway Caddy admin client that hot-reloads the
	// site's server entry. Optional — unset keeps Interstorm hosting off, and a
	// 'interstorm' publish fails with ErrSiteHostingUnavailable.
	hostingBaseDomain string
	hostingDir        string
	caddyAdmin        caddyAdminAPI
	// The studio preview's deployment half (WithPreviewConfig): the public
	// address the panel itself is served on, which decides whether an
	// http://dev-port link would be blocked as mixed content, and the two
	// addresses the gateway needs to reach a dev server — the docker host the
	// published ports live on, and the namespace the environment's in-cluster
	// Service lives in. Optional — unset leaves the preview on whatever plain
	// host:port address the deployment can offer.
	previewPublicURL string
	portForwardHost  string
	sandboxNamespace string
	// The connect-domain wizard's deployment facts (slice F3): the instance's
	// public address the DNS instructions point at (INTERSTORM_SITES_PUBLIC_IP),
	// and the two probes the status runs — DNS resolution and the HTTPS
	// handshake against the gateway. The probes are injectable for tests.
	hostingPublicIP string
	dnsLookup       func(ctx context.Context, host string) ([]string, error)
	tlsProbe        func(ctx context.Context, host string) (issued bool)

	// The SSH web-server wizard's client (WithSSHWebServer, slice F variant
	// B): fingerprints the target's web server and configures the domain's
	// vhost on it. Optional — unset keeps the wizard off.
	sshWebServers sshWebServerClient

	// importHTTP is the import pass's outbound client (slice L, decision 13).
	// It defaults to the SSRF-safe client — a site URL is user input, and the
	// product must not turn into a probe of the network it runs in — and is
	// replaced in tests, where the source answers from a loopback server.
	importHTTP importHTTP

	// files/objectBucket are the object store the site's canonical files keep
	// their bytes in (migrations 000144/000146): the favicon under
	// 'sites/<siteID>/favicon/' and the AI-materials documents under
	// 'sites/<siteID>/ai-documents/' — the same model the platform's own
	// favicon follows. Optional — nil keeps those operations failing with
	// ErrSiteStorageUnavailable.
	files        siteObjectStore
	objectBucket string

	// docsExtractor/docsAttacher are the AI-materials' collaborators
	// (migration 000146, WithSiteDocuments): the attachment extractor that
	// reads a document's text at upload and the attachment service the attach
	// step copies the bytes into a conversation through. Optional — nil stores
	// every document 'skipped' and fails the attach step.
	docsExtractor siteDocumentExtractor
	docsAttacher  siteConversationAttacher

	// apiOrigin is the instance's own public origin — the scheme+host of
	// config.PublicURL, which the site kit needs to turn a lead webhook's
	// relative path into an absolute URL for a site served from its own
	// server, where the page origin is not the API origin. Optional — empty
	// keeps forms.json on the same-origin relative path, which is correct for
	// every site behind the instance gateway.
	apiOrigin string

	// hostingHosts remembers the hostname set last pushed to the gateway, per site
	// (site ID -> hosts joined by a space). A Caddy /load is a reload rather than a
	// patch, so the domain wizard's polling must not repeat an identical one.
	hostingHosts sync.Map

	// previewRoutes remembers the gateway route last applied per port forward
	// (forward ID -> "<host> <upstream>"). It exists for the same reason as
	// hostingHosts, and sharper: the studio polls /preview every second and a
	// half while a dev server boots, and each /load drops the connections of
	// every site the gateway serves.
	previewRoutes sync.Map

	// publish is the one-per-site publish pipeline (sites studio plan, stage
	// 2): the auto-publish queue's debounced timers plus the slot every build
	// passes through, so a push burst, a run of CMS saves and the auto-publish
	// worker can never build the same site twice at once. Keyed by site ID;
	// an entry exists only while that site has work pending or in flight.
	// Replaces slice G's autoDeployInFlight flag, which skipped instead of
	// coalescing and knew nothing about the queue.
	publishMu sync.Mutex
	publish   map[uuid.UUID]*publishSlot

	// autopublishDelay is the queue's debounce window — the const in production,
	// shortened by the tests that would otherwise sleep three seconds per case.
	autopublishDelay time.Duration

	// killedBuildDelay is how long a pass lets the environment settle before it
	// runs a killed build again. Same rule as the debounce above: the const in
	// production, shortened by the tests that assert on the retry.
	killedBuildDelay time.Duration

	// log is the pipeline's non-fatal output: a workspace push that failed
	// against a linked mirror, a startup reconcile that found nothing to do.
	// Discards unless bootstrap wires the instance's logger — the request-path
	// methods report through errors and never need it.
	log *slog.Logger

	// refreshInFlight guards the background cache refreshes the read paths serve
	// stale-while-revalidate (content schemas, the image library): one refresh per
	// site per cache at a time, because a page that polls an endpoint whose cache is
	// stale would otherwise start one environment exec per poll. Keyed by
	// "<cache>:<site id>", value always true.
	refreshInFlight sync.Map
	// workspaceGitReady remembers the sites whose workspace this process has
	// already made a git repository. Stage 2 puts ensureWorkspaceGit on the
	// workspace read path, and a preview proxy polls that path — the guarantee
	// the plan asks for is that the repository exists, not that every request
	// pays one exec for it. A failed attempt is never remembered, and the
	// write paths ensure again unconditionally.
	workspaceGitReady sync.Map
}

// New returns a Site service over the site repository and the environment
// service (CreateSite creates the site's static environment through it).
func New(repo sitedom.Repository, envs environmentdom.EnvironmentService) *Service {
	return &Service{
		repo:             repo,
		envs:             envs,
		activity:         activitysvc.Discard,
		now:              time.Now,
		dnsLookup:        defaultDNSLookup,
		tlsProbe:         defaultTLSProbe,
		importHTTP:       netguard.NewSafeHTTPClient(importClientTimeout),
		publish:          map[uuid.UUID]*publishSlot{},
		autopublishDelay: autopublishDebounce,
		killedBuildDelay: killedBuildRetryPause,
		log:              slog.New(slog.DiscardHandler),
	}
}

// WithLogger wires the instance logger the publish pipeline's non-fatal
// failures go to (a mirror push that refused, a reconcile that skipped a
// site). Optional by the same rule as every other setter: without it the
// service still works and those notes are simply dropped.
func (s *Service) WithLogger(log *slog.Logger) *Service {
	if log != nil {
		s.log = log
	}
	return s
}

// WithPublisher wires the shared publisher site changes fan out through —
// the activity log and ChannelRealtime together (events.Fanout is their
// only writer). Optional: without it every method still works, the events
// just go nowhere, the same posture as environmentsvc.Service's own
// recorder.
func (s *Service) WithPublisher(sink events.Sink) *Service {
	s.activity = activitysvc.NewRecorderTo(sink)
	return s
}

// record fans a site change out to the activity log and realtime.
func (s *Service) record(ctx context.Context, site *sitedom.Site, topic string) {
	recordSiteChange(ctx, s.activity, site, topic)
}

// recordSiteChange is the shared fan-out of Service.record and the
// Provisioner's terminal-status transitions (both in this package): the
// name, slug and status travel in the payload so a deleted site's entries
// still read correctly and a client can patch its list without a refetch.
func recordSiteChange(ctx context.Context, rec activitysvc.Recorder, site *sitedom.Site, topic string) {
	rec.Record(ctx, activitysvc.Entry{
		ProjectID:  site.ProjectID,
		EntityType: events.EntitySite,
		EntityID:   site.ID,
		Topic:      topic,
		Payload: map[string]any{
			"project_id": site.ProjectID.String(),
			"site_id":    site.ID.String(),
			"name":       site.Name,
			"slug":       site.Slug,
			"status":     site.Status,
		},
	})
}

// WithEncryptor configures AES-256-GCM sealing of publish targets' secrets,
// mirroring environmentsvc.Service.WithEncryptor. Nil means plaintext
// fallback — deployments without ENCRYPTION_KEY set still work, the same
// posture as every other service's encryptor here.
func (s *Service) WithEncryptor(enc *secret.Encryptor) *Service {
	s.encryptor = enc
	return s
}

// WithSiteAPIOrigin configures the instance's public URL for the site kit; only
// its origin survives (see normalizeAPIOrigin).
func (s *Service) WithSiteAPIOrigin(publicURL string) *Service {
	s.apiOrigin = normalizeAPIOrigin(publicURL)
	return s
}

// encryptSecret seals a target's raw credential; plaintext when no
// encryptor is configured (see WithEncryptor).
func (s *Service) encryptSecret(plaintext string) (string, error) {
	if s.encryptor == nil {
		return plaintext, nil
	}
	return s.encryptor.Encrypt(plaintext)
}

// -------------------------------------------------------------------------
// Sites
// -------------------------------------------------------------------------

// ListSites returns one page of a project's sites plus the total count.
func (s *Service) ListSites(ctx context.Context, projectID uuid.UUID, filter sitedom.SiteFilter, limit, offset int) ([]*sitedom.Site, int64, error) {
	sites, err := s.repo.ListSites(ctx, projectID, filter, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	total, err := s.repo.CountSites(ctx, projectID, filter)
	if err != nil {
		return nil, 0, err
	}
	return sites, total, nil
}

// GetSite returns a single site visible in projectID.
func (s *Service) GetSite(ctx context.Context, projectID, siteID uuid.UUID) (*sitedom.Site, error) {
	return s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
}

// CreateSite writes the site row (StatusCreating), creates its static
// environment and returns. The environment itself is provisioned
// asynchronously — environmentsvc.CreateEnvironment only queues the
// agent-runner call — so the site stays StatusCreating until the
// site-provisioning worker claims it, scaffolds the starter, commits and
// (when a repository is linked) pushes. Both creation entries (UI wizard,
// agent API/MCP) funnel through here: the same row, the same worker.
func (s *Service) CreateSite(ctx context.Context, projectID uuid.UUID, in sitedom.CreateSiteInput) (*sitedom.Site, error) {
	name, err := validateSiteName(in.Name)
	if err != nil {
		return nil, err
	}
	slug, err := validateSiteSlug(in.Slug)
	if err != nil {
		return nil, err
	}
	starter := strings.TrimSpace(strings.ToLower(in.Starter))
	if starter == "" {
		starter = defaultStarter
	}
	if !supportedStarters[starter] {
		return nil, sitedom.ErrStarterUnsupported
	}
	// The creation wizard's language set (block 2): the same normalization a
	// languages save runs — trim, dedupe, default resolved and moved to the
	// front — so an INSERT never carries a set the panel would refuse.
	locales, defaultLocale, err := normalizeSiteLocales(sitedom.SetSiteLanguagesInput{
		Locales:       in.Locales,
		DefaultLocale: in.DefaultLocale,
	})
	if err != nil {
		return nil, err
	}
	if err := s.assertSlugFree(ctx, slug); err != nil {
		return nil, err
	}

	now := s.now()
	site := &sitedom.Site{
		ID:           uuid.New(),
		ProjectID:    projectID,
		Name:         name,
		Slug:         slug,
		Starter:      starter,
		RepositoryID: in.RepositoryID,
		// The wizard's languages and theme switch (block 2): the provisioner
		// applies both before the initial commit, exactly the way a save on a
		// ready site would — a choice made at creation is never lost.
		Locales:       locales,
		DefaultLocale: defaultLocale,
		ThemesEnabled: in.ThemesEnabled,
		// Explicit status — the migration's DEFAULT never applies when the
		// INSERT lists the column (the enum invariant), and StatusCreating
		// is exactly what puts the row on the worker's claim path.
		Status: sitedom.StatusCreating,
		// Explicit hosting mode (the same invariant): a new site defaults to
		// Interstorm hosting — the growth plan's variant A for a new site. Sites
		// that predate it keep 'external' via the migration's backfill.
		HostingMode: sitedom.HostingModeInterstorm,
		// The same invariant on the publish switch: a platform-hosted site runs
		// the one pipeline (commit → auto publish) from its first edit, which is
		// what migration 000153 did for the sites that already existed. Without
		// it a new site would sit on "unpublished changes" until its owner found
		// the publish button, and nothing would ever build it.
		AutoDeploy: true,
		CreatedBy:  in.CreatedBy,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	return s.createSiteRow(ctx, site)
}

// DuplicateSite copies an existing site (growth-plan slice L, decision 12).
// What carries over is the project's files: the copy's workspace is cloned
// from the source's, so its code and content are editable from the first
// moment. What deliberately does NOT carry over is everything about where
// the site lives and who its traffic belongs to — the environment, the
// domain, the public URL, the auto-deploy switch and the lead intake are all
// fresh, because a duplicate must never start answering on the original's
// address or stealing its leads. The source has to be StatusReady: only a
// scaffolded workspace has anything to copy.
func (s *Service) DuplicateSite(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.DuplicateSiteInput) (*sitedom.Site, error) {
	src, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	if src.Status != sitedom.StatusReady {
		return nil, sitedom.ErrSiteNotReady
	}
	name, err := validateSiteName(in.Name)
	if err != nil {
		return nil, err
	}
	slug, err := validateSiteSlug(in.Slug)
	if err != nil {
		return nil, err
	}
	if err := s.assertSlugFree(ctx, slug); err != nil {
		return nil, err
	}

	now := s.now()
	site := &sitedom.Site{
		ID:        uuid.New(),
		ProjectID: projectID,
		Name:      name,
		Slug:      slug,
		// The starter is the source's — kept on the row both as provenance and
		// as the fallback the worker scaffolds from should the source's
		// workspace be gone by the time the copy is provisioned.
		Starter:         src.Starter,
		CloneFromSiteID: &src.ID,
		RepositoryID:    in.RepositoryID,
		Status:          sitedom.StatusCreating,
		// A duplicate starts on Interstorm hosting with no domain and no public URL:
		// the original's address is not copied, and connecting one is the
		// copy's own wizard run (slice F).
		HostingMode: sitedom.HostingModeInterstorm,
		// The languages DO carry over: they are part of the content, and the
		// copied workspace arrives with the source's i18n config already
		// written, so a copy that dropped the row's locales would show files
		// the product no longer knows about (slice L, decision 15).
		Locales:       append([]string(nil), src.Locales...),
		DefaultLocale: src.DefaultLocale,
		// The identity carries over too (block 2): the brand colors, the theme
		// switch and the favicon's canonical bytes — the copied workspace
		// arrives with the source's branding files already written, and the
		// row must keep saying so.
		ThemesEnabled: src.ThemesEnabled,
		Branding:      src.Branding,
		// AutoDeploy off, no lead intake pointers and no sealed token: the
		// copy's intake is provisioned on its own first Leads visit.
		CreatedBy: in.CreatedBy,
		CreatedAt: now,
		UpdatedAt: now,
	}
	// The favicon's object travels to the copy under its own prefix — the
	// source's key stays the source's. Best effort: a store that cannot be
	// reached costs the copy its favicon, never the duplication itself, since
	// the copied workspace already carries the file brand.mjs wrote.
	if src.FaviconKey != nil && *src.FaviconKey != "" && s.files != nil && s.objectBucket != "" {
		if data, err := s.files.GetObject(ctx, s.objectBucket, *src.FaviconKey, maxSiteFaviconBytes); err == nil && len(data) > 0 {
			ext := strings.ToLower(path.Ext(src.FaviconName))
			if _, ok := faviconMimeByExt[ext]; !ok {
				ext = ".png"
			}
			key := fmt.Sprintf("sites/%s/favicon/%s%s", site.ID, uuid.NewString(), ext)
			if err := s.files.PutObject(ctx, s.objectBucket, key, src.FaviconMime, data); err == nil {
				site.FaviconKey = &key
				site.FaviconName = src.FaviconName
				site.FaviconMime = src.FaviconMime
			}
		}
	}
	return s.createSiteRow(ctx, site)
}

// assertSlugFree rejects a slug another live site of the instance already
// owns. The site's address is {slug}.<base domain>, so a slug is an
// instance-wide resource: two projects taking the same one would collide on
// the hostname and on the hosting volume's dist directory. The
// uq_sites_slug_live index enforces it; asking here is what turns the
// collision into SITE_SLUG_TAKEN instead of a database error.
func (s *Service) assertSlugFree(ctx context.Context, slug string) error {
	taken, err := s.repo.SlugTaken(ctx, slug)
	if err != nil {
		return fmt.Errorf("check site slug: %w", err)
	}
	if taken {
		return sitedom.ErrSiteSlugTaken
	}
	return nil
}

// createSiteRow is the shared tail of CreateSite and DuplicateSite: write the
// row, create the site's static environment through the environment service,
// link it back and fan the creation out. Every creation entry therefore lands
// the same row shape and the same failure handling — an environment that
// cannot be created parks the row on StatusError instead of leaving it queued
// forever, and the worker picks the rest up off the request path.
func (s *Service) createSiteRow(ctx context.Context, site *sitedom.Site) (*sitedom.Site, error) {
	if err := s.repo.CreateSite(ctx, site); err != nil {
		return nil, err
	}
	env, err := s.envs.CreateEnvironment(ctx, site.ProjectID, environmentdom.CreateEnvironmentInput{
		Name:      site.Name,
		CreatedBy: site.CreatedBy,
	})
	if err != nil {
		// The row exists already — leave it in a visible failed state
		// instead of letting it sit in StatusCreating forever.
		errMsg := fmt.Sprintf("create environment: %s", err)
		_ = s.repo.UpdateSiteStatus(ctx, site.ID, sitedom.StatusError, &errMsg)
		return nil, fmt.Errorf("create site environment: %w", err)
	}
	if err := s.repo.SetSiteEnvironment(ctx, site.ID, &env.ID); err != nil {
		return nil, err
	}
	site.EnvironmentID = &env.ID
	s.record(ctx, site, events.TopicSiteCreated)
	return site, nil
}

// UpdateSite patches the mutable fields of a site. Name is validated like
// CreateSite's; the repository link is a double pointer so an explicit
// &nil unlinks it.
func (s *Service) UpdateSite(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.UpdateSiteInput) (*sitedom.Site, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	if in.Name != nil {
		name, err := validateSiteName(*in.Name)
		if err != nil {
			return nil, err
		}
		site.Name = name
	}
	if in.RepositoryID != nil {
		site.RepositoryID = *in.RepositoryID
	}
	if in.AutoDeploy != nil {
		site.AutoDeploy = *in.AutoDeploy
	}
	site.UpdatedAt = s.now()
	if err := s.repo.UpdateSite(ctx, site); err != nil {
		return nil, err
	}
	s.record(ctx, site, events.TopicSiteUpdated)
	return site, nil
}

// UpdateSiteHosting patches the site's hosting configuration (slice F): the
// hosting mode selector, the domain and the public URL. An absent field is
// left unchanged; an explicit &nil clears it. The mode must be 'interstorm' or
// 'external', the domain a bare hostname, the public URL an http(s) URL —
// everything is validated here so a broken hosting config never reaches the
// publish path.
func (s *Service) UpdateSiteHosting(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.UpdateSiteHostingInput) (*sitedom.Site, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	if in.HostingMode != nil {
		mode := strings.TrimSpace(*in.HostingMode)
		if mode != sitedom.HostingModeInterstorm && mode != sitedom.HostingModeExternal {
			return nil, sitedom.ErrSiteHostingModeInvalid
		}
		site.HostingMode = mode
	}
	if in.Domain != nil {
		if *in.Domain == nil {
			site.Domain = nil
		} else {
			domain := strings.ToLower(strings.TrimSpace(**in.Domain))
			if len(domain) == 0 || len(domain) > maxDomainLength || !domainPattern.MatchString(domain) {
				return nil, sitedom.ErrSiteDomainInvalid
			}
			site.Domain = &domain
		}
	}
	if in.PublicURL != nil {
		if *in.PublicURL == nil {
			site.PublicURL = nil
		} else {
			publicURL := strings.TrimSpace(**in.PublicURL)
			u, err := url.Parse(publicURL)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return nil, sitedom.ErrSitePublicURLInvalid
			}
			site.PublicURL = &publicURL
		}
	}
	site.UpdatedAt = s.now()
	if err := s.repo.UpdateSite(ctx, site); err != nil {
		return nil, err
	}
	s.record(ctx, site, events.TopicSiteUpdated)
	// The gateway serves the site's addresses, so its entry moves with the
	// write: a domain saved now is served without waiting for the next
	// publish, a cleared one stops answering, and a site handed over to its
	// own server leaves the instance's config entirely.
	if site.HostingMode == sitedom.HostingModeInterstorm && s.interstormHostingConfigured() {
		// Best effort: a gateway that cannot be reached keeps the previous
		// entry serving, and the next publish or status read retries.
		_ = s.reconcileSiteServer(ctx, site)
		s.syncPublicURL(ctx, site, s.domainPointsAtInstance(ctx, siteCustomDomain(site)))
	} else {
		s.dropSiteServer(ctx, site.ID)
	}
	return site, nil
}

// DeleteSite soft-deletes the site row. The environment and the repository
// are deliberately NOT touched — a site deletion must never destroy the
// user's code; the environment keeps living as a normal environment and the
// Git repository stays on its provider.
func (s *Service) DeleteSite(ctx context.Context, projectID, siteID uuid.UUID) error {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return err
	}
	if err := s.repo.SoftDeleteSite(ctx, siteID); err != nil {
		return err
	}
	// The instance stops answering for the site's addresses — otherwise a
	// deleted site keeps serving its dist (and holding ACME certificates for
	// domains nobody owns any more).
	s.dropSiteServer(ctx, siteID)
	s.record(ctx, site, events.TopicSiteDeleted)
	return nil
}

// RetryProvisioning moves an errored site back to StatusCreating so the
// worker picks it up again — the user-facing "try again" after a failed
// provisioning. Only StatusError sites are retryable.
func (s *Service) RetryProvisioning(ctx context.Context, projectID, siteID uuid.UUID) (*sitedom.Site, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	if site.Status != sitedom.StatusError {
		return nil, sitedom.ErrSiteNotRetryable
	}
	if err := s.repo.UpdateSiteStatus(ctx, site.ID, sitedom.StatusCreating, nil); err != nil {
		return nil, err
	}
	site.Status = sitedom.StatusCreating
	site.ErrorMessage = nil
	site.UpdatedAt = s.now()
	s.record(ctx, site, events.TopicSiteUpdated)
	return site, nil
}

// -------------------------------------------------------------------------
// Publish targets
// -------------------------------------------------------------------------

// ListPublishTargets returns the targets visible to projectID (workspace
// rows plus the project's own). Secrets are cleared before returning — the
// sealed value never travels past the service boundary (decision 6).
func (s *Service) ListPublishTargets(ctx context.Context, projectID uuid.UUID) ([]*sitedom.SitePublishTarget, error) {
	targets, err := s.repo.ListPublishTargets(ctx, projectID)
	if err != nil {
		return nil, err
	}
	for _, t := range targets {
		t.SecretSet = t.Secret != ""
		t.Secret = ""
	}
	return targets, nil
}

// CreatePublishTarget validates and registers a publish target. The
// Workspace flag decides the scope (nil project_id = workspace-wide) — the
// route layer sets it from the caller's permission, never from a
// client-supplied value alone (see sitedom.CreatePublishTargetInput).
func (s *Service) CreatePublishTarget(ctx context.Context, projectID uuid.UUID, in sitedom.CreatePublishTargetInput) (*sitedom.SitePublishTarget, error) {
	name, err := validateTargetName(in.Name)
	if err != nil {
		return nil, err
	}
	if err := validateTargetConfig(in.Kind, in.Config); err != nil {
		return nil, err
	}
	sealed, err := s.encryptSecret(in.Secret)
	if err != nil {
		return nil, fmt.Errorf("seal publish target secret: %w", err)
	}

	now := s.now()
	var scope *uuid.UUID
	if !in.Workspace {
		scope = &projectID
	}
	target := &sitedom.SitePublishTarget{
		ID:        uuid.New(),
		ProjectID: scope,
		Name:      name,
		Kind:      in.Kind,
		Config:    in.Config,
		Secret:    sealed,
		CreatedBy: in.CreatedBy,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := s.repo.CreatePublishTarget(ctx, target); err != nil {
		return nil, err
	}
	target.SecretSet = target.Secret != ""
	target.Secret = ""
	return target, nil
}

// UpdatePublishTarget patches a target's name/config/secret. The kind is
// immutable — a config that doesn't fit the stored kind is rejected, and a
// nil Secret keeps the stored (sealed) credential.
func (s *Service) UpdatePublishTarget(ctx context.Context, projectID, targetID uuid.UUID, in sitedom.UpdatePublishTargetInput) (*sitedom.SitePublishTarget, error) {
	target, err := s.repo.FindVisiblePublishTarget(ctx, projectID, targetID)
	if err != nil {
		return nil, err
	}
	if in.Name != nil {
		name, err := validateTargetName(*in.Name)
		if err != nil {
			return nil, err
		}
		target.Name = name
	}
	if in.Config != nil {
		if err := validateTargetConfig(target.Kind, *in.Config); err != nil {
			return nil, err
		}
		target.Config = *in.Config
	}
	if in.Secret != nil {
		sealed, err := s.encryptSecret(*in.Secret)
		if err != nil {
			return nil, fmt.Errorf("seal publish target secret: %w", err)
		}
		target.Secret = sealed
	}
	target.UpdatedAt = s.now()
	if err := s.repo.UpdatePublishTarget(ctx, target); err != nil {
		return nil, err
	}
	target.SecretSet = target.Secret != ""
	target.Secret = ""
	return target, nil
}

// DeletePublishTarget soft-deletes a target — the name frees for reuse and
// existing deploys keep their history via the SET NULL link.
func (s *Service) DeletePublishTarget(ctx context.Context, projectID, targetID uuid.UUID) error {
	if _, err := s.repo.FindVisiblePublishTarget(ctx, projectID, targetID); err != nil {
		return err
	}
	return s.repo.SoftDeletePublishTarget(ctx, targetID)
}

// -------------------------------------------------------------------------
// Deploys
// -------------------------------------------------------------------------

// ListDeploys returns one page of a site's deploy ledger, newest first.
// The site's visibility in the project is checked first, so a site outside
// projectID 404s the whole call rather than leaking another project's
// history.
func (s *Service) ListDeploys(ctx context.Context, projectID, siteID uuid.UUID, limit, offset int) ([]*sitedom.SiteDeploy, error) {
	if _, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID); err != nil {
		return nil, err
	}
	return s.repo.ListDeploys(ctx, siteID, limit, offset)
}

// -------------------------------------------------------------------------
// Validation helpers
// -------------------------------------------------------------------------

func validateSiteName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > maxSiteNameLength {
		return "", sitedom.ErrSiteNameInvalid
	}
	return name, nil
}

func validateTargetName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > maxTargetNameLength {
		return "", sitedom.ErrPublishTargetNameInvalid
	}
	return name, nil
}

// sshTargetConfig is the non-secret half of an SSH publish target's config.
type sshTargetConfig struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	User string `json:"user"`
	Path string `json:"path"`
}

// httpTargetConfig is the non-secret half of an HTTP publish target's
// config.
type httpTargetConfig struct {
	Method string `json:"method"`
	URL    string `json:"url"`
}

// validateTargetConfig checks the config JSON against the target's kind —
// every field the publish flow (slice C) will need must be present and
// well-formed at registration time, so a broken target fails here and not
// mid-deploy.
func validateTargetConfig(kind string, config json.RawMessage) error {
	switch kind {
	case sitedom.TargetKindSSH:
		var cfg sshTargetConfig
		if err := json.Unmarshal(config, &cfg); err != nil {
			return sitedom.ErrPublishTargetConfigInvalid
		}
		if strings.TrimSpace(cfg.Host) == "" || strings.TrimSpace(cfg.User) == "" || strings.TrimSpace(cfg.Path) == "" {
			return sitedom.ErrPublishTargetConfigInvalid
		}
		if cfg.Port == 0 {
			cfg.Port = 22
		}
		if cfg.Port < 1 || cfg.Port > 65535 {
			return sitedom.ErrPublishTargetConfigInvalid
		}
	case sitedom.TargetKindHTTP:
		var cfg httpTargetConfig
		if err := json.Unmarshal(config, &cfg); err != nil {
			return sitedom.ErrPublishTargetConfigInvalid
		}
		u, err := url.Parse(strings.TrimSpace(cfg.URL))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return sitedom.ErrPublishTargetConfigInvalid
		}
		method := strings.ToUpper(strings.TrimSpace(cfg.Method))
		if method == "" {
			method = "POST"
		}
		if method != "POST" && method != "PUT" {
			return sitedom.ErrPublishTargetConfigInvalid
		}
	default:
		return sitedom.ErrPublishTargetKindInvalid
	}
	return nil
}
