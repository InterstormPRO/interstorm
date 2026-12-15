package sitesvc

import (
	"context"
	"fmt"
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
	if err := p.scaffoldStarter(ctx, site, env, dir); err != nil {
		return p.fail(ctx, site, err)
	}
	if site.RepositoryID != nil {
		if err := p.commitAndPush(ctx, site, env, dir); err != nil {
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

// waitEnvironmentRunning is the shared environment-wait loop (provisioning
// and the content pipeline): polls until the environment is running with a
// backend_ref, starts a stopped/suspended one once, and fails on an
// errored/deleted environment or when the deadline passes.
func waitEnvironmentRunning(ctx context.Context, envs siteEnvironmentAccess, site *sitedom.Site, timeout, poll time.Duration) (*environmentdom.Environment, error) {
	deadline := time.Now().Add(timeout)
	started := false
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
			msg := "environment provisioning failed"
			if env.ErrorMessage != nil && *env.ErrorMessage != "" {
				msg = *env.ErrorMessage
			}
			return nil, fmt.Errorf("environment %s: %s", env.ID, msg)
		case environmentdom.StatusDeleting:
			return nil, fmt.Errorf("environment %s was deleted before the site was provisioned", env.ID)
		case environmentdom.StatusStopped, environmentdom.StatusSuspended:
			if !started {
				started = true
				if _, err := envs.StartEnvironment(ctx, site.ProjectID, env.ID); err != nil {
					return nil, fmt.Errorf("start environment: %w", err)
				}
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

// commitAndPush makes the initial commit in the scaffolded project and
// pushes it to the linked repository. The credential is minted fresh per
// pass (gitsvc caches it only briefly), embedded in the remote URL for the
// push only, and scrubbed from the remote right after — the workspace's
// git config never keeps a token.
func (p *Provisioner) commitAndPush(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment, dir string) error {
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
  git commit --allow-empty -m "Initial scaffold: %s astro starter" >/dev/null
fi
git remote remove origin >/dev/null 2>&1 || true
git remote add origin %s
if ! git push -u origin main; then
  git pull --rebase origin main >/dev/null
  git push -u origin main >/dev/null
fi
git remote set-url origin %s`, dir, site.Starter, shellQuote(authURL), shellQuote(repo.CloneURL))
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
