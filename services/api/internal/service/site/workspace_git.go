package sitesvc

// The workspace's own Git (sites studio plan, stage 2).
//
// A site's versions live in its environment's workspace, not in GitHub: the
// repository link becomes an optional mirror, so the platform needs one local
// commit path that works with no remote at all. This file is that path, shared
// by the three callers that need it — the provisioning pass (the initial
// commit even for a site that will never be pushed), the CMS/agent saves (a
// commit per edit) and the auto-publish queue (commit whatever an agent left
// uncommitted before building it).
//
// Every helper runs over an exec in the site's own environment; none of them
// touches the host filesystem, the same posture the rest of the pipeline keeps.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// workspaceGitAuthor is the identity local commits carry. It is the same one
// the provisioner's initial commit and the CMS auto-commit already use, so a
// linked mirror shows one author for everything the platform wrote instead of
// a mix.
const (
	workspaceGitAuthor    = "interstorm-agent"
	workspaceGitEmail     = "280579135+interstorm-agent@users.noreply.github.com"
	workspaceInitialMsg   = "Initial commit: site workspace"
	workspaceAuthorPrefix = "GIT_AUTHOR_NAME=" + workspaceGitAuthor + " GIT_AUTHOR_EMAIL=" + workspaceGitEmail +
		" GIT_COMMITTER_NAME=" + workspaceGitAuthor + " GIT_COMMITTER_EMAIL=" + workspaceGitEmail + " "
)

// workspaceGitExec is the one exec surface the helpers below need — satisfied
// by both the request-path service's environment access and the provisioner's,
// so neither has to duplicate the scripts.
type workspaceGitExec func(ctx context.Context, projectID, environmentID uuid.UUID, cmd []string) (string, int, error)

// ensureWorkspaceGit makes the site's project directory a git repository with
// at least one commit. Idempotent by design: it is called on every workspace
// read (readyWorkspace) as well as by the provisioner, so an environment that
// was rebuilt from a snapshot, a site provisioned before this existed and a
// workspace that is already a repo all fall through unchanged.
//
// A failure here is only ever reported to the caller that can do something
// about it — the auto-publish pass parks the site's queue entry and the next
// write retries, exactly like the i18n/branding/kit passes of provisioning.
func ensureWorkspaceGit(ctx context.Context, exec workspaceGitExec, site *sitedom.Site, env *environmentdom.Environment, dir string) error {
	script := fmt.Sprintf(`set -e
cd %s
if ! git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  git init -b main >/dev/null 2>&1 || { git init >/dev/null && git symbolic-ref HEAD refs/heads/main; }
fi
git config --local user.name %s
git config --local user.email %s
if ! git rev-parse HEAD >/dev/null 2>&1; then
  git add -A >/dev/null
  %sgit commit --allow-empty -m %s >/dev/null
fi`,
		shellQuote(dir), shellQuote(workspaceGitAuthor), shellQuote(workspaceGitEmail),
		workspaceAuthorPrefix, shellQuote(workspaceInitialMsg))
	out, exitCode, err := exec(ctx, site.ProjectID, env.ID, []string{"bash", "-lc", script})
	if err != nil {
		return fmt.Errorf("prepare workspace git: %w", err)
	}
	if exitCode != 0 {
		return fmt.Errorf("prepare workspace git failed (exit %d): %s", exitCode, tailOutput(out))
	}
	return nil
}

// ensureWorkspaceGitOnce is readyWorkspace's half: one exec per site per
// process, best effort. Reads do not need a repository, they only need one to
// exist by the time a write or the publish queue commits, and the write paths
// (pushWorkspace, runAutoPublish) ensure again on their own so a workspace
// rebuilt mid-session still gets its git back before anything commits into it.
func (s *Service) ensureWorkspaceGitOnce(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment, dir string) {
	if _, done := s.workspaceGitReady.Load(site.ID); done {
		return
	}
	if err := ensureWorkspaceGit(ctx, s.envExec(), site, env, dir); err != nil {
		s.log.Debug("site workspace git not ready", "site_id", site.ID, "slug", site.Slug, "error", err)
		return
	}
	s.workspaceGitReady.Store(site.ID, struct{}{})
}

// workspaceHead is what the pipeline needs to know about the workspace after a
// commit attempt: whether a commit landed, what HEAD is now and when that
// commit was made.
type workspaceHead struct {
	// Committed reports a new commit; false means the tree was clean and the
	// SHA/CommittedAt describe the commit that was already there.
	Committed   bool
	SHA         string
	CommittedAt time.Time
	// Known reports the exec answered at all. A workspace with no git (a
	// stopped environment, a site still provisioning) leaves it false and the
	// caller treats the whole step as "nothing to say", never as a failure.
	Known bool
}

// commitWorkspace stages the whole workspace and commits it under message when
// there is anything to commit. A clean tree is the normal outcome of a repeated
// save, so it is reported rather than treated as an error — that is what lets
// the queue dedupe a burst of edits into one publish.
func commitWorkspace(ctx context.Context, exec workspaceGitExec, site *sitedom.Site, env *environmentdom.Environment, dir, message string) (workspaceHead, error) {
	if strings.TrimSpace(message) == "" {
		message = "auto: update site"
	}
	script := fmt.Sprintf(`set -e
cd %s
git add -A
if git diff --cached --quiet; then
  echo WORKSPACE_CLEAN
else
  %sgit commit -m %s >/dev/null
  echo WORKSPACE_COMMITTED
fi
echo "WORKSPACE_SHA=$(git rev-parse HEAD 2>/dev/null)"
echo "WORKSPACE_TS=$(git log -1 --format=%%cT 2>/dev/null)"`,
		shellQuote(dir), workspaceAuthorPrefix, shellQuote(message))
	out, exitCode, err := exec(ctx, site.ProjectID, env.ID, []string{"bash", "-lc", script})
	if err != nil {
		return workspaceHead{}, fmt.Errorf("commit workspace: %w", err)
	}
	if exitCode != 0 {
		return workspaceHead{}, fmt.Errorf("commit workspace failed (exit %d): %s", exitCode, tailOutput(out))
	}
	head := workspaceHead{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "WORKSPACE_COMMITTED":
			head.Committed = true
			head.Known = true
		case line == "WORKSPACE_CLEAN":
			head.Known = true
		case strings.HasPrefix(line, "WORKSPACE_SHA="):
			head.SHA = strings.TrimSpace(strings.TrimPrefix(line, "WORKSPACE_SHA="))
			head.Known = head.Known || head.SHA != ""
		case strings.HasPrefix(line, "WORKSPACE_TS="):
			if secs, err := parseUnixSeconds(strings.TrimSpace(strings.TrimPrefix(line, "WORKSPACE_TS="))); err == nil {
				head.CommittedAt = secs
			}
		}
	}
	return head, nil
}

// pushWorkspace sends the local commits to the site's linked repository. The
// caller only reaches it with a repository linked; the credential is minted per
// pass, embedded in the remote URL for the push and scrubbed right after, so
// the workspace's git config never keeps a token.
//
// A push failure is the caller's to downgrade: the local commit already landed
// and the publish was built from it, so a dead mirror must never fail an edit —
// GitHub became optional in this plan precisely because it used to be able to.
func (s *Service) pushWorkspace(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment, dir string) error {
	if site.RepositoryID == nil {
		return nil
	}
	if s.contentGitRepos == nil || s.contentGit == nil || s.contentEnv == nil {
		return fmt.Errorf("%w: the site service has no git access", sitedom.ErrSiteRepositoryNotLinked)
	}
	repo, err := s.contentGitRepos.FindRepository(ctx, *site.RepositoryID)
	if err != nil {
		return fmt.Errorf("load git repository: %w", err)
	}
	cred, err := s.contentGit.MintCredential(ctx, gitCredentialMintInput(site.ProjectID, repo.ID))
	if err != nil {
		return fmt.Errorf("mint git credential: %w", err)
	}
	authURL, err := authenticatedCloneURL(repo.CloneURL, cred)
	if err != nil {
		return fmt.Errorf("build authenticated remote URL: %w", err)
	}
	exec := func(ctx context.Context, projectID, environmentID uuid.UUID, cmd []string) (string, int, error) {
		return s.contentEnv.ExecInEnvironment(ctx, projectID, environmentID, cmd)
	}
	if err := ensureWorkspaceGit(ctx, exec, site, env, dir); err != nil {
		return err
	}

	// The rebase fallback is the provisioner's: the workspace only ever pushes,
	// so a rejected push means the remote moved (an edit made on GitHub itself)
	// and the local commit belongs on top of it.
	script := fmt.Sprintf(`set -e
cd %s
git remote remove origin >/dev/null 2>&1 || true
git remote add origin %s
if ! git push origin HEAD; then
  git fetch origin >/dev/null
  git rebase origin/main >/dev/null || git rebase origin/master >/dev/null
  git push origin HEAD >/dev/null
fi
git remote set-url origin %s`,
		shellQuote(dir), shellQuote(authURL), shellQuote(repo.CloneURL))
	out, exitCode, err := s.contentEnv.ExecInEnvironment(ctx, site.ProjectID, env.ID, []string{"bash", "-lc", script})
	if err != nil {
		return fmt.Errorf("push workspace: %w", err)
	}
	if exitCode != 0 {
		return fmt.Errorf("push workspace failed (exit %d): %s", exitCode, tailOutput(out))
	}
	return nil
}

// parseUnixSeconds reads a `git log --format=%cT` timestamp.
func parseUnixSeconds(raw string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, fmt.Errorf("no timestamp")
	}
	var secs int64
	if _, err := fmt.Sscanf(raw, "%d", &secs); err != nil {
		return time.Time{}, fmt.Errorf("parse timestamp %q: %w", raw, err)
	}
	if secs <= 0 {
		return time.Time{}, fmt.Errorf("timestamp %q is not usable", raw)
	}
	return time.Unix(secs, 0), nil
}
