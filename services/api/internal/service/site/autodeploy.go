package sitesvc

// Slice G of the Astro Sites growth plan: auto-deploy and rollback.
//
// Auto-deploy (decision 4): a per-site switch — once a site has had its
// first successful deploy, every push into its Git repository rebuilds and
// ships to the last successful destination. The trigger arrives from the
// Git router's push handling (the webhook inbox the router already consumes);
// a failed build never takes the live version down — the error lands on the
// deploy ledger row and the site keeps serving its previous dist.
//
// Rollback (decision 5): the journal's "roll back" button rebuilds from a
// past successful deploy's CommitSHA. The checkout runs in a git worktree
// beside the workspace — the main workspace is never detached — and the new
// ledger row links back to the deploy it rolls back to. No artifact store:
// Git is the source of truth, so a rollback costs one build.

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// rollbackWorktreeRoot is where a rollback's detached checkout lives inside
// the environment — under /tmp so it never collides with the site's own
// workspace directory (one per slug) and never travels into the project.
const rollbackWorktreeRoot = "/tmp/site-rollback-"

// AutoDeployOnPush is the auto-deploy trigger (slice G). The Git router
// calls it best-effort on every push event: it deploys the site behind
// repositoryID only when the site opted in (AutoDeploy), is ready and had at
// least one successful deploy — the first deploy is always manual. The
// destination is the last successful deploy's; ref is the pushed branch,
// used to fast-forward the environment workspace before the build. Anything
// else is a no-op; errors are the caller's to log (the router's agent
// routing never depends on this).
func (s *Service) AutoDeployOnPush(ctx context.Context, repositoryID uuid.UUID, ref, sha string) error {
	site, err := s.repo.FindSiteByRepository(ctx, repositoryID)
	if err != nil {
		return err
	}
	if site == nil {
		return nil // the repository belongs to no site
	}
	if site.Status != sitedom.StatusReady || !site.AutoDeploy {
		return nil
	}
	last, err := s.repo.FindLatestSuccessfulDeploy(ctx, site.ID)
	if err != nil {
		return err
	}
	if last == nil {
		return nil // the first successful deploy is always manual (decision 4)
	}
	// The stage-2 pipeline commits the workspace and pushes it as a mirror, so
	// the push webhook regularly announces a commit this instance has already
	// built or is building. Without this check the same sha would ship twice.
	if sha != "" && (sha == last.CommitSHA || s.hasDeployForSHA(ctx, site.ID, sha)) {
		return nil
	}
	target, err := s.deployDestination(ctx, site, last)
	if err != nil {
		return err
	}

	// One build per site at a time: a push burst during a running build
	// skips instead of queueing — the next push's event fires the next pass.
	// The slot is the publish queue's own, so a studio write in flight absorbs
	// this push instead of racing it for the same workspace.
	if !s.reserveSitePass(site.ID) {
		return nil
	}

	var targetID *uuid.UUID
	if target != nil {
		targetID = &target.ID
	}
	deploy := &sitedom.SiteDeploy{
		ID:        uuid.New(),
		SiteID:    site.ID,
		TargetID:  targetID,
		CommitSHA: sha,
		Trigger:   sitedom.DeployTriggerPush,
		// Explicit status — the ledger's enum invariant, like Publish.
		Status:    sitedom.DeployStatusPending,
		CreatedAt: s.now(),
		UpdatedAt: s.now(),
	}
	if err := s.repo.CreateDeploy(ctx, deploy); err != nil {
		s.releaseSitePass(site.ID)
		return err
	}

	go func() {
		defer s.releaseSitePass(site.ID)
		passCtx, cancel := context.WithTimeout(context.Background(), deployPassTimeout)
		defer cancel()
		s.finishDeployPass(passCtx, site, deploy, s.autoDeployDeploy(passCtx, site, target, deploy, ref))
	}()
	return nil
}

// hasDeployForSHA reports whether a build for this commit is already recorded —
// finished or in flight. The ledger is read five rows deep because passes are
// serialized per site: anything older has no chance of being the commit that is
// arriving now.
func (s *Service) hasDeployForSHA(ctx context.Context, siteID uuid.UUID, sha string) bool {
	page, err := s.repo.ListDeploys(ctx, siteID, 5, 0)
	if err != nil {
		return false
	}
	for _, d := range page {
		if d.CommitSHA == sha {
			return true
		}
	}
	return false
}

// autoDeployDeploy is the auto-deploy's build+ship body: the environment
// workspace only ever pushes (CMS saves, agent edits), so an external push
// leaves it behind — the pass fast-forwards it onto the pushed branch first
// (fetch + reset to FETCH_HEAD; the workspace is disposable by design and a
// diverged state fails the pass rather than guessing). A failed build then
// lands on the ledger row and the live version stays untouched.
func (s *Service) autoDeployDeploy(ctx context.Context, site *sitedom.Site, target *sitedom.SitePublishTarget, deploy *sitedom.SiteDeploy, ref string) error {
	if err := s.repo.UpdateDeployStatus(ctx, deploy.ID, sitedom.DeployStatusRunning, nil); err != nil {
		return err
	}
	if s.contentEnv == nil || site.EnvironmentID == nil {
		return fmt.Errorf("%w: the publish pipeline has no environment access", sitedom.ErrPublishFailed)
	}
	env, err := waitEnvironmentRunning(ctx, s.contentEnv, site, contentEnvWaitTimeout, contentEnvPollInterval)
	if err != nil {
		return fmt.Errorf("%w: %v", sitedom.ErrPublishFailed, err)
	}
	dir := siteProjectDirRoot + "/" + site.Slug

	if branch := strings.TrimSpace(ref); branch != "" {
		sync := fmt.Sprintf(`set -e
cd %s
git fetch origin %s
git reset --hard FETCH_HEAD`, shellQuote(dir), shellQuote(branch))
		out, exitCode, err := s.contentEnv.ExecInEnvironment(ctx, site.ProjectID, env.ID, []string{"bash", "-lc", sync})
		if err != nil {
			return fmt.Errorf("%w: sync workspace: %v", sitedom.ErrPublishFailed, err)
		}
		if exitCode != 0 {
			return fmt.Errorf("%w: sync workspace failed (exit %d): %s", sitedom.ErrPublishFailed, exitCode, tailOutput(out))
		}
	}

	archive, err := s.buildDistArchive(ctx, site, env, dir)
	if err != nil {
		return err
	}
	return s.shipArchive(ctx, site, target, archive)
}

// RollbackDeploy rebuilds the site from a past successful deploy's commit
// (slice G, decision 5). The new ledger row links back to the source via
// RollbackOf and carries its CommitSHA; the build runs in a git worktree so
// the main workspace stays on its branch, and the dist ships to the source
// deploy's destination. Off the request path like Publish.
func (s *Service) RollbackDeploy(ctx context.Context, projectID, siteID, deployID uuid.UUID, createdBy *uuid.UUID) (*sitedom.SiteDeploy, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	if site.Status != sitedom.StatusReady {
		return nil, sitedom.ErrSiteNotReady
	}
	source, err := s.repo.FindDeployByID(ctx, deployID)
	if err != nil {
		return nil, err
	}
	// The deploy belongs to the site — a foreign row 404s like a missing
	// one rather than leaking another site's history.
	if source.SiteID != site.ID {
		return nil, sitedom.ErrDeployNotFound
	}
	if source.Status != sitedom.DeployStatusSuccess || strings.TrimSpace(source.CommitSHA) == "" {
		return nil, sitedom.ErrDeployNotRollbackable
	}
	target, err := s.deployDestination(ctx, site, source)
	if err != nil {
		return nil, err
	}

	var targetID *uuid.UUID
	if target != nil {
		targetID = &target.ID
	}
	deploy := &sitedom.SiteDeploy{
		ID:         uuid.New(),
		SiteID:     site.ID,
		TargetID:   targetID,
		CommitSHA:  source.CommitSHA,
		RollbackOf: &source.ID,
		Trigger:    sitedom.DeployTriggerRollback,
		// Explicit status — the ledger's enum invariant, like Publish.
		Status:    sitedom.DeployStatusPending,
		CreatedBy: createdBy,
		CreatedAt: s.now(),
		UpdatedAt: s.now(),
	}
	if err := s.repo.CreateDeploy(ctx, deploy); err != nil {
		return nil, err
	}

	go func() {
		passCtx, cancel := context.WithTimeout(context.Background(), deployPassTimeout)
		defer cancel()
		s.finishDeployPass(passCtx, site, deploy, s.rollbackDeploy(passCtx, site, target, deploy))
	}()
	return deploy, nil
}

// rollbackDeploy is the rollback's build+ship body: check the source
// deploy's CommitSHA out into a worktree beside the workspace, build there
// (node_modules symlinked from the main workspace — a fresh checkout has
// none), ship, then remove the worktree whatever the outcome. The main
// workspace is never detached — a detached HEAD there would break the next
// CMS save's commit.
func (s *Service) rollbackDeploy(ctx context.Context, site *sitedom.Site, target *sitedom.SitePublishTarget, deploy *sitedom.SiteDeploy) error {
	if err := s.repo.UpdateDeployStatus(ctx, deploy.ID, sitedom.DeployStatusRunning, nil); err != nil {
		return err
	}
	if s.contentEnv == nil || site.EnvironmentID == nil {
		return fmt.Errorf("%w: the publish pipeline has no environment access", sitedom.ErrPublishFailed)
	}
	env, err := waitEnvironmentRunning(ctx, s.contentEnv, site, contentEnvWaitTimeout, contentEnvPollInterval)
	if err != nil {
		return fmt.Errorf("%w: %v", sitedom.ErrPublishFailed, err)
	}
	dir := siteProjectDirRoot + "/" + site.Slug
	wt := rollbackWorktreeRoot + deploy.ID.String()

	checkout := fmt.Sprintf(`set -e
cd %s
git worktree remove --force %s >/dev/null 2>&1 || true
git worktree prune
git worktree add %s %s
if [ -d %s/node_modules ]; then ln -sfn %s/node_modules %s/node_modules; fi`,
		shellQuote(dir), shellQuote(wt), shellQuote(wt), shellQuote(deploy.CommitSHA),
		shellQuote(dir), shellQuote(dir), shellQuote(wt))
	out, exitCode, err := s.contentEnv.ExecInEnvironment(ctx, site.ProjectID, env.ID, []string{"bash", "-lc", checkout})
	if err != nil {
		s.removeRollbackWorktree(context.Background(), site, env, dir, wt)
		return fmt.Errorf("%w: checkout %s: %v", sitedom.ErrPublishFailed, deploy.CommitSHA, err)
	}
	if exitCode != 0 {
		s.removeRollbackWorktree(context.Background(), site, env, dir, wt)
		return fmt.Errorf("%w: checkout %s failed (exit %d): %s", sitedom.ErrPublishFailed, deploy.CommitSHA, exitCode, tailOutput(out))
	}

	archive, err := s.buildDistArchive(ctx, site, env, wt)
	s.removeRollbackWorktree(context.Background(), site, env, dir, wt)
	if err != nil {
		return err
	}
	return s.shipArchive(ctx, site, target, archive)
}

// removeRollbackWorktree removes a rollback's detached checkout — best
// effort, whatever the pass's outcome left behind.
func (s *Service) removeRollbackWorktree(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment, dir, wt string) {
	script := fmt.Sprintf("cd %s && git worktree remove --force %s >/dev/null 2>&1 || true", shellQuote(dir), shellQuote(wt))
	_, _, _ = s.contentEnv.ExecInEnvironment(ctx, site.ProjectID, env.ID, []string{"bash", "-lc", script})
}

// deployDestination resolves where one deploy ships to (slice G, shared by
// the auto-deploy and the rollback): the source deploy's target when it had
// one; targetless Interstorm hosting when the deploy went to the instance; an
// 'external' site without a target has nowhere to go and fails.
func (s *Service) deployDestination(ctx context.Context, site *sitedom.Site, source *sitedom.SiteDeploy) (*sitedom.SitePublishTarget, error) {
	if source.TargetID != nil {
		return s.repo.FindVisiblePublishTarget(ctx, site.ProjectID, *source.TargetID)
	}
	if site.HostingMode == sitedom.HostingModeInterstorm {
		if !s.interstormHostingConfigured() {
			return nil, sitedom.ErrSiteHostingUnavailable
		}
		return nil, nil
	}
	return nil, sitedom.ErrPublishTargetRequired
}
