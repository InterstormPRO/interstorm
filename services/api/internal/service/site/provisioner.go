package sitesvc

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	gitdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/git"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/gitprovider"
	activitysvc "github.com/InterstormPRO/interstorm/services/api/internal/service/activity"
	gitsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/git"
)

// siteProjectDirRoot mirrors agent-runner's environmentHomeRoot
// (acpbridge.environmentHomeRoot) — the fixed folders root inside every
// environment's container/Pod. The site's Astro project lives directly
// under it, one directory per site, named by the site's slug.
const siteProjectDirRoot = "/home/interstorm/workspaces"

// envWaitTimeout/envPollInterval bound how long provisioning waits for the
// site's environment to finish the asynchronous container/Pod provisioning
// environmentsvc.CreateEnvironment queued. Ten minutes is far beyond a
// healthy container start; a shorter budget would flap on slow registries.
const (
	envWaitTimeout  = 10 * time.Minute
	envPollInterval = 5 * time.Second
)

// siteExecErrorTail caps how much command output travels inside an error
// message — enough to diagnose, small enough for the sites.error_message
// column and the UI.
const siteExecErrorTail = 2000

// siteEnvironmentAccess is the provisioner's view of the environment
// service — satisfied by *environmentsvc.Service (ExecInEnvironment is
// deliberately outside environmentdom.EnvironmentService; see that
// method's doc comment).
type siteEnvironmentAccess interface {
	GetEnvironment(ctx context.Context, projectID, environmentID uuid.UUID) (*environmentdom.Environment, error)
	StartEnvironment(ctx context.Context, projectID, environmentID uuid.UUID) (*environmentdom.Environment, error)
	ExecInEnvironment(ctx context.Context, projectID, environmentID uuid.UUID, cmd []string) (string, int, error)
	// CopyToEnvironment unpacks a tar archive into destPath, a directory
	// inside the environment's filesystem — how any payload larger than one
	// exec argument gets in (see env_files.go).
	CopyToEnvironment(ctx context.Context, projectID, environmentID uuid.UUID, destPath string, tar io.Reader) error
	// ListFolders/AddFolder register the site's workspace as the
	// environment's folder so chat sessions ("Edit with AI") attach to it —
	// a folderless environment fails folder auto-select with
	// ErrFolderNotFound.
	ListFolders(ctx context.Context, projectID, environmentID uuid.UUID, filter environmentdom.FolderFilter, cursorAfter *string, limit int) ([]*environmentdom.EnvironmentFolder, bool, int64, error)
	AddFolder(ctx context.Context, projectID, environmentID uuid.UUID, in environmentdom.AddFolderInput) (*environmentdom.EnvironmentFolder, error)
	// The preview's port-forward half: a dev server answering on 4321 inside
	// the environment is unreachable until a forward row publishes that port
	// and a restart applies it, so EnsurePreview owns both steps rather than
	// leaving the browser to assemble a URL from three round-trips.
	ListPortForwards(ctx context.Context, projectID, environmentID uuid.UUID, cursorAfter *string, limit int) ([]*environmentdom.EnvironmentPortForward, bool, int64, error)
	AddPortForward(ctx context.Context, projectID, environmentID uuid.UUID, in environmentdom.AddPortForwardInput) (*environmentdom.EnvironmentPortForward, error)
	RestartEnvironment(ctx context.Context, projectID, environmentID uuid.UUID) (*environmentdom.Environment, error)
}

// gitCredentialMinter is the provisioner's view of credential minting —
// satisfied by *gitsvc.Service.
type gitCredentialMinter interface {
	MintCredential(ctx context.Context, in gitsvc.MintInput) (gitprovider.Credential, error)
}

// gitRepositoryFinder is the provisioner's view of the Git repository store
// — satisfied by *postgres.GitRepository (gitdom.Store's FindRepository).
// It exists because minting gives a credential, not a clone URL.
type gitRepositoryFinder interface {
	FindRepository(ctx context.Context, id uuid.UUID) (*gitdom.Repository, error)
}

// Provisioner runs the off-request half of site creation: for a site the
// worker claimed (StatusProvisioning), it waits for the environment,
// scaffolds the Astro starter into it, and — when a repository is linked —
// makes the initial commit and pushes. Every failure lands the site on
// StatusError with ErrorMessage, which RetryProvisioning turns back into
// StatusCreating.
type Provisioner struct {
	repo     sitedom.Repository
	envs     siteEnvironmentAccess
	git      gitCredentialMinter
	gitRepos gitRepositoryFinder
	activity activitysvc.Recorder
	log      *slog.Logger

	// files/objectBucket are the object store the site's canonical files keep
	// their bytes in (migration 000144) — the branding pass reads the favicon
	// from it before the initial commit. Optional: nil skips the favicon half
	// of the pass, which stays best effort like the rest of it.
	files        siteObjectStore
	objectBucket string

	// apiOrigin is the instance's public origin, carried into the kit pass so a
	// scaffolded site's forms.json already points at this deployment's API.
	apiOrigin string

	envWaitTimeout  time.Duration
	envPollInterval time.Duration
}

// NewProvisioner returns a provisioner over the site repository, the
// environment service, the Git credential minter and the Git repository
// store.
func NewProvisioner(repo sitedom.Repository, envs siteEnvironmentAccess, git gitCredentialMinter, gitRepos gitRepositoryFinder, log *slog.Logger) *Provisioner {
	return &Provisioner{
		repo:            repo,
		envs:            envs,
		git:             git,
		gitRepos:        gitRepos,
		activity:        activitysvc.Discard,
		log:             log,
		envWaitTimeout:  envWaitTimeout,
		envPollInterval: envPollInterval,
	}
}

// WithPublisher wires the shared publisher the provisioner's terminal
// status transitions (ready/error) fan out through, so a client watching a
// freshly created site's status learns of it without polling. Optional:
// without it provisioning works exactly the same, the events just go
// nowhere.
func (p *Provisioner) WithPublisher(sink events.Sink) *Provisioner {
	p.activity = activitysvc.NewRecorderTo(sink)
	return p
}

// WithEnvWait overrides how long provisioning waits for the environment
// (tests only).
func (p *Provisioner) WithEnvWait(timeout, poll time.Duration) *Provisioner {
	p.envWaitTimeout = timeout
	p.envPollInterval = poll
	return p
}

// WithSiteFiles wires the object store the site's canonical files keep their
// bytes in (migration 000144) — the branding pass reads the favicon's canonical
// bytes from it before the initial commit. Optional: without it a site that
// chose a favicon at creation gets its themes and colors but not the icon.
func (p *Provisioner) WithSiteFiles(store siteObjectStore, bucket string) *Provisioner {
	p.files = store
	p.objectBucket = bucket
	return p
}

// WithSiteAPIOrigin wires the instance's public origin. The kit prefixes a
// relative webhook path with it so a site served from its own server posts to
// the right place. Optional: unset leaves forms.json on the same-origin
// relative path, which is right for every site behind the instance gateway.
func (p *Provisioner) WithSiteAPIOrigin(publicURL string) *Provisioner {
	p.apiOrigin = normalizeAPIOrigin(publicURL)
	return p
}

// Provision runs the whole provisioning pass for a claimed site and leaves
// it in a terminal status (StatusReady or StatusError). It is safe to call
// again for the same site after a crash: every step is guarded to be
// idempotent against a half-finished workspace.
func (p *Provisioner) Provision(ctx context.Context, site *sitedom.Site) error {
	if site.EnvironmentID == nil {
		return p.fail(ctx, site, fmt.Errorf("site has no environment linked"))
	}
	env, err := p.waitForEnvironment(ctx, site)
	if err != nil {
		return p.fail(ctx, site, err)
	}
	dir := siteProjectDirRoot + "/" + site.Slug
	// A duplicated site (slice L, decision 12) gets the source's files
	// instead of a fresh starter; every other site scaffolds.
	message := "Initial scaffold: " + site.Starter + " astro starter"
	if site.CloneFromSiteID != nil {
		var err error
		if message, err = p.copyWorkspace(ctx, site, env, dir); err != nil {
			return p.fail(ctx, site, err)
		}
	} else if err := p.scaffoldStarter(ctx, site, env, dir); err != nil {
		return p.fail(ctx, site, err)
	} else if err := p.installDependencies(ctx, site, env, dir); err != nil {
		// create-astro's own --install only warns when npm fails and still exits
		// 0, so a workspace can be "scaffolded" without node_modules — and
		// without it neither the preview's dev server nor a publish build can
		// run. The install is retried here and, failing that, on demand by
		// POST /preview, so the site stays ready: a site whose files exist is
		// usable for every other content operation.
		p.log.Warn("site provisioning: dependencies not installed", "site_id", site.ID, "slug", site.Slug, "error", err)
	}
	// The workspace becomes the environment's folder row so "Edit with AI"
	// and any chat session on this environment can attach to it: folder
	// auto-select picks the environment's sole folder, and a folderless
	// environment fails with ErrFolderNotFound. Best effort — a missing
	// folder row costs the chat its workdir, never the site itself.
	p.registerWorkspaceFolder(ctx, site, dir)
	// A site whose languages were chosen before it had a workspace (the
	// creation wizard, or a set that arrived while it was still provisioning)
	// gets the same i18n pass the running site would, written before the
	// initial commit so the config lands in history with the scaffold. It
	// never fails provisioning: the locales stay on the row and the CMS
	// picker comes from them regardless, so a workspace that resists today
	// is one the next languages save retries.
	if len(site.Locales) > 0 {
		if _, err := runLanguagesScript(ctx, p.envs, site, env, dir); err != nil {
			p.log.Warn("site provisioning: i18n config not written", "site_id", site.ID, "slug", site.Slug, "error", err)
		}
	}
	// The branding pass (migration 000144) — the same one the branding panel
	// runs on a ready site: a site created with themes, colors or a favicon
	// gets them written into the workspace before the initial commit, so the
	// identity lands in history with the scaffold. Best effort like the i18n
	// pass: the row keeps the choice either way, and the next branding save
	// retries the workspace write.
	if site.ThemesEnabled || site.Branding.HasColors() || site.FaviconKey != nil || site.Branding.Fonts.HasFonts() {
		var favicon []byte
		var err error
		if site.FaviconKey != nil && *site.FaviconKey != "" {
			favicon, err = readSiteFaviconObject(ctx, p.files, p.objectBucket, site)
			if err != nil {
				p.log.Warn("site provisioning: favicon not readable", "site_id", site.ID, "slug", site.Slug, "error", err)
			}
		}
		var fontPlan *brandingFontsPlan
		var fontBytes map[string][]byte
		if site.Branding.Fonts.HasFonts() {
			fontPlan = buildFontsPlan(site)
			fontBytes, err = readFontPlanBytes(ctx, p.files, p.objectBucket, site, fontPlan)
			if err != nil {
				p.log.Warn("site provisioning: fonts not readable", "site_id", site.ID, "slug", site.Slug, "error", err)
				fontPlan, fontBytes = nil, nil
			}
		}
		if _, err := runBrandingScript(ctx, p.envs, site, env, dir, favicon, fontPlan, fontBytes); err != nil {
			p.log.Warn("site provisioning: branding not written", "site_id", site.ID, "slug", site.Slug, "error", err)
		}
	}
	// The site kit — written for every new site, not only one that chose an
	// identity: the header, footer, button and form components, the
	// stylesheet, the 'site' collection and its wiring land in the workspace
	// before the initial commit, so the first page the owner or the site's AI
	// agent writes already has somewhere to live. Best effort like the passes
	// above; the branding save and POST /kit/apply both retry it. No forms are
	// passed: a site being scaffolded has none yet, and the Forms panel is where
	// the first one gets a destination.
	if _, err := runKitScript(ctx, p.envs, site, env, dir, buildKitInput(site, p.apiOrigin, nil, nil)); err != nil {
		p.log.Warn("site provisioning: site kit not written", "site_id", site.ID, "slug", site.Slug, "error", err)
	}
	// Every site gets its initial commit (stage 2): the workspace's own git
	// is the site's version store, so a site that never links a repository is
	// still versioned — and the publish queue needs a commit to build from.
	if err := ensureWorkspaceGit(ctx, p.envs.ExecInEnvironment, site, env, dir); err != nil {
		return p.fail(ctx, site, err)
	}
	if site.RepositoryID != nil {
		// The mirror. commitAndPush's own initial commit is skipped now that a
		// HEAD exists; what it does is the push.
		if err := p.commitAndPush(ctx, site, env, dir, message); err != nil {
			return p.fail(ctx, site, err)
		}
	}
	p.log.Info("site provisioned", "site_id", site.ID, "project_id", site.ProjectID, "slug", site.Slug)
	if err := p.repo.UpdateSiteStatus(ctx, site.ID, sitedom.StatusReady, nil); err != nil {
		return err
	}
	site.Status = sitedom.StatusReady
	site.ErrorMessage = nil
	recordSiteChange(ctx, p.activity, site, events.TopicSiteUpdated)
	return nil
}

// fail parks the site on StatusError with the failure message and returns
// the error for the worker's own logging.
func (p *Provisioner) fail(ctx context.Context, site *sitedom.Site, cause error) error {
	errMsg := cause.Error()
	if err := p.repo.UpdateSiteStatus(ctx, site.ID, sitedom.StatusError, &errMsg); err != nil {
		p.log.Error("site provisioning: failed to persist error status", "site_id", site.ID, "error", err)
	}
	site.Status = sitedom.StatusError
	site.ErrorMessage = &errMsg
	recordSiteChange(ctx, p.activity, site, events.TopicSiteUpdated)
	return cause
}

// waitForEnvironment polls the site's environment until it is running with
// a backend_ref. A stopped/suspended environment (the idle reaper may have
// caught it before scaffolding ever ran) is started once and then waited
// on; an errored or deleted environment fails the site outright.
func (p *Provisioner) waitForEnvironment(ctx context.Context, site *sitedom.Site) (*environmentdom.Environment, error) {
	return waitEnvironmentRunning(ctx, p.envs, site, p.envWaitTimeout, p.envPollInterval)
}

// environmentErrorSaysGone reports whether an environment's stored error
// message says the environment itself is gone rather than merely failed to come
// up. A start can only revive the second kind: asking agent-runner to start a
// container/volume that was deleted is guaranteed to fail, and doing it anyway
// would replace the honest "it's gone" message the site row already carries with
// a downstream not-found error. Matched on wording rather than on a sentinel
// error because services/api persists these messages as plain text (and
// agent-runner's are out of this module's reach entirely).
func environmentErrorSaysGone(msg string) bool {
	low := strings.ToLower(msg)
	for _, needle := range []string{
		"no longer exists", "was deleted", "has been deleted", "not found", "is gone",
		// Docker's own not-present wording, which reaches these columns
		// verbatim through agent-runner's wrapped errors.
		"no such container", "no such object", "no such volume",
	} {
		if strings.Contains(low, needle) {
			return true
		}
	}
	return false
}

// waitEnvironmentRunning is the shared environment-wait loop (provisioning
// and the content pipeline): polls until the environment is running with a
// backend_ref, starts a stopped/suspended/errored one once, and fails on a
// deleted environment, on an error that survived that one start, or when the
// deadline passes.
//
// The single start is the whole point of the loop's design. Every caller here
// runs inside a worker turn a person is watching, and an environment parked on
// "error" is the common leftover of exactly the failures this feature used to
// dead-end on (a provisioning command that outlived its reply window, an
// agent-runner restart mid-flight). Refusing to touch such a row meant the site
// failed and stayed failed until someone went to the environments page and
// pressed Start by hand — while the status itself, unlike "stopped", says
// nothing about whether a retry could work. So: retry once, then report the
// stored reason verbatim, because that reason is now the most useful thing this
// function can say.
func waitEnvironmentRunning(ctx context.Context, envs siteEnvironmentAccess, site *sitedom.Site, timeout, poll time.Duration) (*environmentdom.Environment, error) {
	deadline := time.Now().Add(timeout)
	startAttempted := false
	// tryStart issues the one start this wait is allowed to make. The flag is
	// what keeps a start that takes a while (or doesn't take effect at all) from
	// becoming a new start command every `poll` for the whole `timeout`:
	// environmentsvc.StartEnvironment would answer ErrEnvironmentBusy to the
	// repeats anyway, and a rejected repeat must not be mistaken for the
	// failure below.
	tryStart := func() error {
		if startAttempted {
			return nil
		}
		_, err := envs.StartEnvironment(ctx, site.ProjectID, *site.EnvironmentID)
		if !errors.Is(err, environmentdom.ErrEnvironmentBusy) {
			startAttempted = true
		}
		return err
	}
	for {
		env, err := envs.GetEnvironment(ctx, site.ProjectID, *site.EnvironmentID)
		if err != nil {
			return nil, fmt.Errorf("load environment: %w", err)
		}
		switch env.Status {
		case environmentdom.StatusRunning:
			if env.BackendRef != nil && *env.BackendRef != "" {
				return env, nil
			}
			return nil, fmt.Errorf("environment %s is running but has no backend_ref", env.ID)
		case environmentdom.StatusError:
			msg := ""
			if env.ErrorMessage != nil {
				msg = *env.ErrorMessage
			}
			if !startAttempted && !environmentErrorSaysGone(msg) {
				if err := tryStart(); err != nil && !errors.Is(err, environmentdom.ErrEnvironmentBusy) {
					// The start itself was refused — its text is the reason
					// the site can't proceed, and it's more specific than
					// anything the stored error could offer.
					return nil, fmt.Errorf("start environment: %w", err)
				}
				break
			}
			fallback := "environment provisioning failed"
			if msg == "" {
				msg = fallback
			}
			return nil, fmt.Errorf("environment %s: %s", env.ID, msg)
		case environmentdom.StatusDeleting:
			return nil, fmt.Errorf("environment %s was deleted before the site was provisioned", env.ID)
		case environmentdom.StatusStopped, environmentdom.StatusSuspended:
			if err := tryStart(); err != nil && !errors.Is(err, environmentdom.ErrEnvironmentBusy) {
				return nil, fmt.Errorf("start environment: %w", err)
			}
		case environmentdom.StatusCreating, environmentdom.StatusStarting, environmentdom.StatusStopping:
			// In flight — keep waiting.
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("timed out waiting for environment %s (status %q)", env.ID, env.Status)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(poll):
		}
	}
}

// scaffoldStarter runs create-astro in the environment's folders root.
// Idempotent by design: a lease reclaim after a crash can re-enter with the
// project already scaffolded, and package.json is the marker that says so.
func (p *Provisioner) scaffoldStarter(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment, dir string) error {
	script := fmt.Sprintf(
		"if [ -f %s/package.json ]; then echo 'already scaffolded'; "+
			"else cd %s && npm create astro@latest -- --template %s --yes --install --no-git %s; fi",
		dir, siteProjectDirRoot, site.Starter, site.Slug)
	out, exitCode, err := p.envs.ExecInEnvironment(ctx, site.ProjectID, env.ID, []string{"bash", "-lc", script})
	if err != nil {
		return fmt.Errorf("scaffold starter %q: %w", site.Starter, err)
	}
	if exitCode != 0 {
		return fmt.Errorf("scaffold starter %q failed (exit %d): %s", site.Starter, exitCode, tailOutput(out))
	}
	return nil
}

// registerWorkspaceFolder makes the site's workspace directory the
// environment's folder row, idempotently: a lease reclaim re-entering
// Provision must not stack a second folder (auto-select refuses more than
// one). Failures are logged, never fatal — the site stays provisioned.
func (p *Provisioner) registerWorkspaceFolder(ctx context.Context, site *sitedom.Site, dir string) {
	existing, _, _, err := p.envs.ListFolders(ctx, site.ProjectID, *site.EnvironmentID, environmentdom.FolderFilter{}, nil, 1)
	if err != nil {
		p.log.Warn("site provisioning: folder lookup failed", "site_id", site.ID, "slug", site.Slug, "error", err)
		return
	}
	if len(existing) > 0 {
		return
	}
	if _, err := p.envs.AddFolder(ctx, site.ProjectID, *site.EnvironmentID, environmentdom.AddFolderInput{
		Path:      dir,
		CreatedBy: site.CreatedBy,
	}); err != nil {
		p.log.Warn("site provisioning: workspace folder not registered", "site_id", site.ID, "slug", site.Slug, "error", err)
		return
	}
	p.log.Info("site workspace folder registered", "site_id", site.ID, "slug", site.Slug, "path", dir)
}

// -------------------------------------------------------------------------
// Duplication (growth-plan slice L, decision 12)
// -------------------------------------------------------------------------

const (
	// siteCopyArchiveName is the transfer's scratch file inside the destination
	// environment and siteCopyArchive its full path. Two sites live in two
	// containers with no shared filesystem, so the archive travels out through
	// exec's stdout as base64 and back in as one uploaded file (see
	// env_files.go) — the same route an uploaded library image takes, only with
	// the whole project.
	siteCopyArchiveName = "paca-site-copy.tgz"
	siteCopyArchive     = envScratchDir + "/" + siteCopyArchiveName
	// siteCopyMaxBytes caps the archived workspace. A site's sources without
	// their dependencies are a couple of megabytes; anything past this cap is
	// either a mistake or not a site a person can review.
	siteCopyMaxBytes = 64 << 20
	// copyExitNoWorkspace is the archive script's own code for "the source
	// workspace is not there" — the one failure that has a good fallback (the
	// source's Git repository) rather than being reported as-is.
	copyExitNoWorkspace = 42
)

// siteCopyExcludes are the workspace paths a duplicate does not carry over:
// installed dependencies, build output and the source's Git metadata. Every
// other file — the Astro sources, the content collections, the image library,
// the config — is exactly what "copy my site" means.
var siteCopyExcludes = []string{"node_modules", "dist", ".astro", ".output", ".git"}

// copyWorkspace fills the duplicate's project directory from the site it was
// duplicated from and returns the subject its initial commit should carry.
// The source's live workspace comes first — that is the site as the user sees
// it, uncommitted edits included. When it cannot be reached (its environment
// is gone after a host migration, or it was never scaffolded there) the
// source's Git repository is the fallback, because the repository is a site's
// source of truth. With neither available the copy fails visibly on the
// site's status rather than silently producing an empty starter.
func (p *Provisioner) copyWorkspace(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment, dir string) (string, error) {
	src, err := p.repo.FindSiteByID(ctx, *site.CloneFromSiteID)
	if err != nil {
		return "", fmt.Errorf("load the site being duplicated: %w", err)
	}
	message := "Duplicate of the " + src.Slug + " site"

	archive, archiveErr := p.archiveWorkspace(ctx, src)
	if archiveErr != nil {
		if src.RepositoryID == nil {
			return "", fmt.Errorf("copy the workspace of site %q: %w (and it has no Git repository to fall back to)", src.Slug, archiveErr)
		}
		p.log.Info("site duplicate: source workspace unavailable, copying from its repository",
			"site_id", site.ID, "source_site_id", src.ID, "reason", archiveErr)
		if err := p.copyFromRepository(ctx, site, env, dir, *src.RepositoryID); err != nil {
			return "", err
		}
		return message, p.installDependencies(ctx, site, env, dir)
	}
	if err := p.restoreArchive(ctx, site, env, dir, archive); err != nil {
		return "", err
	}
	return message, p.installDependencies(ctx, site, env, dir)
}

// archiveWorkspace returns the source site's workspace as a base64 tar.gz.
func (p *Provisioner) archiveWorkspace(ctx context.Context, src *sitedom.Site) (string, error) {
	if src.EnvironmentID == nil {
		return "", fmt.Errorf("the source site has no environment")
	}
	// waitEnvironmentRunning reads the environment through the site fields it
	// needs; the source is only being visited for its files, so a stand-in
	// site carrying its project and environment is enough.
	env, err := waitEnvironmentRunning(ctx, p.envs, &sitedom.Site{
		ProjectID:     src.ProjectID,
		EnvironmentID: src.EnvironmentID,
		Slug:          src.Slug,
	}, p.envWaitTimeout, p.envPollInterval)
	if err != nil {
		return "", fmt.Errorf("source environment: %w", err)
	}
	excludes := ""
	for _, name := range siteCopyExcludes {
		excludes += " --exclude=" + shellQuote(name)
	}
	script := fmt.Sprintf(`set -e
SRC=%s
if [ ! -f "$SRC/package.json" ]; then
  echo "no scaffolded workspace at $SRC" >&2
  exit %d
fi
rm -f %s
tar -czf %s%s -C "$SRC" .
size=$(wc -c < %s)
if [ "$size" -gt %d ]; then
  echo "workspace archive is $size bytes, over the %d byte cap" >&2
  rm -f %s
  exit 1
fi
base64 -w0 %s
rm -f %s`,
		shellQuote(siteProjectDirRoot+"/"+src.Slug), copyExitNoWorkspace,
		siteCopyArchive, siteCopyArchive, excludes, siteCopyArchive,
		siteCopyMaxBytes, siteCopyMaxBytes, siteCopyArchive,
		siteCopyArchive, siteCopyArchive)

	out, exitCode, err := p.envs.ExecInEnvironment(ctx, src.ProjectID, env.ID, []string{"bash", "-lc", script})
	if err != nil {
		return "", fmt.Errorf("archive the source workspace: %w", err)
	}
	if exitCode == copyExitNoWorkspace {
		return "", fmt.Errorf("the source site's workspace is not scaffolded")
	}
	if exitCode != 0 {
		return "", fmt.Errorf("archiving failed (exit %d): %s", exitCode, tailOutput(out))
	}
	archive := strings.TrimSpace(out)
	if archive == "" {
		return "", fmt.Errorf("the source workspace archived as an empty payload")
	}
	return archive, nil
}

// restoreArchive unpacks the source workspace's archive over the duplicate's project
// directory: one upload carries the bytes in, one exec extracts them. Re-running it
// onto a half-finished workspace is safe — tar overwrites, and the upload replaces
// the staging file wholesale.
func (p *Provisioner) restoreArchive(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment, dir, b64 string) error {
	archive, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return fmt.Errorf("decode the archived workspace: %w", err)
	}
	if len(archive) == 0 {
		return fmt.Errorf("the archived workspace decoded to nothing")
	}
	if err := p.uploadTar(ctx, site, env, envScratchDir, map[string][]byte{siteCopyArchiveName: archive}); err != nil {
		return err
	}
	script := fmt.Sprintf(`set -e
mkdir -p %s
tar -xzf %s -C %s
rm -f %s`,
		shellQuote(dir), siteCopyArchive, shellQuote(dir), siteCopyArchive)
	out, exitCode, err := p.envs.ExecInEnvironment(ctx, site.ProjectID, env.ID, []string{"bash", "-lc", script})
	if err != nil {
		return fmt.Errorf("unpack the workspace: %w", err)
	}
	if exitCode != 0 {
		return fmt.Errorf("unpacking the workspace failed (exit %d): %s", exitCode, tailOutput(out))
	}
	return nil
}

// copyFromRepository clones the source site's Git repository into the
// duplicate's project directory — the fallback when the source's workspace is
// unreachable. The depth is one commit (a copy needs the files, not the
// history) and the origin is dropped afterwards: the credential rode the
// clone URL, and the copy has no repository of its own until one is linked.
func (p *Provisioner) copyFromRepository(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment, dir string, repositoryID uuid.UUID) error {
	srcRepo, err := p.gitRepos.FindRepository(ctx, repositoryID)
	if err != nil {
		return fmt.Errorf("load the source site's git repository: %w", err)
	}
	cred, err := p.git.MintCredential(ctx, gitsvc.MintInput{
		RepositoryID: srcRepo.ID,
		Access:       gitprovider.AccessRead,
		ProjectID:    &site.ProjectID,
	})
	if err != nil {
		return fmt.Errorf("mint source repository credential: %w", err)
	}
	authURL, err := authenticatedCloneURL(srcRepo.CloneURL, cred)
	if err != nil {
		return fmt.Errorf("build authenticated clone URL: %w", err)
	}
	script := fmt.Sprintf(`set -e
DST=%s
if [ ! -f "$DST/package.json" ]; then
  rm -rf "$DST"
  git clone --depth 1 %s "$DST"
fi
git -C "$DST" remote remove origin >/dev/null 2>&1 || true`, shellQuote(dir), shellQuote(authURL))
	out, exitCode, err := p.envs.ExecInEnvironment(ctx, site.ProjectID, env.ID, []string{"bash", "-lc", script})
	if err != nil {
		return fmt.Errorf("clone the source repository: %w", err)
	}
	if exitCode != 0 {
		return fmt.Errorf("cloning the source repository failed (exit %d): %s", exitCode, tailOutput(out))
	}
	return nil
}

// installDependencies gives the project directory the node_modules it is
// missing — recreated for a duplicate after the archive excluded them, and
// verified for a fresh starter, whose create-astro --install step can warn and
// exit 0 without leaving anything behind. Without it neither the preview's dev
// server nor a publish build can run.
func (p *Provisioner) installDependencies(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment, dir string) error {
	script := fmt.Sprintf("cd %s && npm install --no-fund --no-audit", shellQuote(dir))
	out, exitCode, err := p.envs.ExecInEnvironment(ctx, site.ProjectID, env.ID, []string{"bash", "-lc", script})
	if err != nil {
		return fmt.Errorf("install dependencies: %w", err)
	}
	if exitCode != 0 {
		return fmt.Errorf("npm install failed (exit %d): %s", exitCode, tailOutput(out))
	}
	return nil
}

// commitAndPush makes the initial commit in the scaffolded project and
// pushes it to the linked repository. message is the commit's subject — the
// scaffold and the duplicate word it differently. The credential is minted
// fresh per pass (gitsvc caches it only briefly), embedded in the remote URL
// for the push only, and scrubbed from the remote right after — the
// workspace's git config never keeps a token.
func (p *Provisioner) commitAndPush(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment, dir, message string) error {
	repo, err := p.gitRepos.FindRepository(ctx, *site.RepositoryID)
	if err != nil {
		return fmt.Errorf("load git repository: %w", err)
	}
	cred, err := p.git.MintCredential(ctx, gitsvc.MintInput{
		RepositoryID: repo.ID,
		Access:       gitprovider.AccessWrite,
		ProjectID:    &site.ProjectID,
	})
	if err != nil {
		return fmt.Errorf("mint git credential: %w", err)
	}
	authURL, err := authenticatedCloneURL(repo.CloneURL, cred)
	if err != nil {
		return fmt.Errorf("build authenticated remote URL: %w", err)
	}

	// The same git identity an ephemeral sandbox would get — see
	// agent-runner executor.go's GIT_AUTHOR_*/GIT_COMMITTER_* folding.
	// One guarded script: init only when the project isn't a repo yet
	// (lease reclaim), commit only when there are no commits yet, push with
	// a rebase fallback for a remote that already has history, and always
	// end by resetting the remote to the credential-free URL.
	script := fmt.Sprintf(`set -e
cd %s
if ! git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  git init -b main >/dev/null 2>&1 || { git init >/dev/null && git symbolic-ref HEAD refs/heads/main; }
fi
if ! git rev-parse HEAD >/dev/null 2>&1; then
  git add -A >/dev/null
  GIT_AUTHOR_NAME=interstorm-agent GIT_AUTHOR_EMAIL=280579135+interstorm-agent@users.noreply.github.com \
  GIT_COMMITTER_NAME=interstorm-agent GIT_COMMITTER_EMAIL=280579135+interstorm-agent@users.noreply.github.com \
  git commit --allow-empty -m %s >/dev/null
fi
git remote remove origin >/dev/null 2>&1 || true
git remote add origin %s
if ! git push -u origin main; then
  git pull --rebase origin main >/dev/null
  git push -u origin main >/dev/null
fi
git remote set-url origin %s`, dir, shellQuote(message), shellQuote(authURL), shellQuote(repo.CloneURL))
	out, exitCode, err := p.envs.ExecInEnvironment(ctx, site.ProjectID, env.ID, []string{"bash", "-lc", script})
	if err != nil {
		return fmt.Errorf("push initial commit: %w", err)
	}
	if exitCode != 0 {
		return fmt.Errorf("push initial commit failed (exit %d): %s", exitCode, tailOutput(out))
	}
	return nil
}

// authenticatedCloneURL embeds the minted credential into the repository's
// https clone URL for the push only. url.UserPassword percent-encodes
// special characters in the secret, so a token with '/' or '@' in it can't
// break the URL's structure.
func authenticatedCloneURL(cloneURL string, cred gitprovider.Credential) (string, error) {
	u, err := url.Parse(cloneURL)
	if err != nil {
		return "", fmt.Errorf("parse clone URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("clone URL is not https (%q) — credential embedding needs https", u.Scheme)
	}
	u.User = url.UserPassword(cred.Username, cred.Secret)
	return u.String(), nil
}

// shellQuote wraps s in single quotes for the bash scripts above — the
// only quoting the scripts need, since every interpolated value is either a
// platform-controlled slug/starter or a credential-built URL.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// tailOutput trims command output to what fits in an error message.
func tailOutput(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= siteExecErrorTail {
		return s
	}
	return "..." + s[len(s)-siteExecErrorTail:]
}
