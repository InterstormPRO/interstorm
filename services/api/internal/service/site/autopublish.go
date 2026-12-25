package sitesvc

// The publish queue (sites studio plan, stage 2): one pipeline that turns
// "something in the workspace changed" into "the site was rebuilt and shipped".
//
// Every write the studio makes — a CMS save, a new page, an image, a kit
// re-apply, an agent's edit — ends in ScheduleAutoPublish instead of its own
// bespoke deploy call. The queue is deliberately small and lives in this
// process: a debounce window so a burst of saves costs one build, coalescing so
// a write landing mid-build schedules exactly one follow-up rather than
// interrupting the running pass, and a single per-site slot shared with the
// manual «Опубликовать» button and the GitHub push trigger so the same workspace
// is never built twice at once.
//
// Nothing is retried. A failed pass writes a 'failed' ledger row and stays
// failed: the studio shows the error, the next write (or the button) tries
// again. An infinite retry loop against a broken build would only burn the
// environment's CPU and bury the message the user needs.

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// autopublishDebounce is how long a site's queue entry waits before the pass
// runs. Long enough that a page's worth of sequential saves (an agent writing
// three entries, a form re-render touching two files) collapses into one build,
// short enough that the studio header's «Публикуется…» follows the edit the user
// can see.
const autopublishDebounce = 3 * time.Second

// interruptedDeployMessage closes the ledger rows a restart abandoned. It reads
// as an outcome rather than a mystery, and the reconcile right below re-queues
// the site if the workspace still has unpublished work.
const interruptedDeployMessage = "interrupted by a server restart"

// publishSlot is one site's state in the pipeline. The entry exists in the
// service's map only while that site has work armed or in flight, so an idle
// instance holds nothing per site.
type publishSlot struct {
	// timer arms the debounce window. nil means nothing is waiting.
	timer *time.Timer
	// running says a pass holds the slot.
	running bool
	// dirty records that a write arrived while a pass was running: the pass
	// releases and exactly one follow-up runs.
	dirty bool
	// reason is the commit message the pending pass carries — the first write
	// to arm an idle slot names it, so the history says what happened rather
	// than "auto-commit" for every entry.
	reason string
}

// debounce is the configured window, falling back to the production value
// for a Service built without New (the package's own tests do that).
func (s *Service) debounce() time.Duration {
	if s.autopublishDelay > 0 {
		return s.autopublishDelay
	}
	return autopublishDebounce
}

// ScheduleAutoPublish queues one site's publish. It never blocks and never
// fails: the caller has already done the work that matters (the save, the
// upload, the commit), and the publish is the follow-up the user sees a few
// seconds later. A site with nothing to publish is filtered by the pass itself,
// which is where the workspace's real state is known.
func (s *Service) ScheduleAutoPublish(siteID uuid.UUID, reason string) {
	if siteID == uuid.Nil {
		return
	}
	s.publishMu.Lock()
	if s.publish == nil {
		s.publish = map[uuid.UUID]*publishSlot{}
	}
	slot := s.publish[siteID]
	if slot == nil {
		slot = &publishSlot{}
		s.publish[siteID] = slot
	}
	switch {
	case slot.running:
		// A build is already shipping some of this state; one more after it
		// finishes carries the rest. Coalescing, not interrupting.
		slot.dirty = true
	case slot.timer != nil:
		// Extend the window: the user is still typing saves.
		slot.timer.Reset(s.debounce())
	default:
		if reason = strings.TrimSpace(reason); reason == "" {
			reason = "auto: update site"
		}
		slot.reason = reason
		slot.timer = time.AfterFunc(s.debounce(), func() { s.beginAutoPublish(siteID) })
	}
	s.publishMu.Unlock()
}

// beginAutoPublish takes the slot when it is free and runs one pass, re-arming
// the debounce window for whatever arrived while it ran.
func (s *Service) beginAutoPublish(siteID uuid.UUID) {
	s.publishMu.Lock()
	slot := s.publish[siteID]
	if slot == nil {
		s.publishMu.Unlock()
		return
	}
	slot.timer = nil
	if slot.running {
		// Reached only if a release raced the timer; the release re-arms.
		slot.dirty = true
		s.publishMu.Unlock()
		return
	}
	slot.running = true
	reason := slot.reason
	slot.reason = ""
	s.publishMu.Unlock()

	go func() {
		defer s.releaseAutoPublish(siteID)
		passCtx, cancel := context.WithTimeout(context.Background(), deployPassTimeout)
		defer cancel()
		s.runAutoPublish(passCtx, siteID, reason)
	}()
}

// releaseAutoPublish hands the slot back, running one follow-up pass when a
// write arrived during the one that just ended.
func (s *Service) releaseAutoPublish(siteID uuid.UUID) {
	s.publishMu.Lock()
	defer s.publishMu.Unlock()
	slot := s.publish[siteID]
	if slot == nil {
		return
	}
	slot.running = false
	if !slot.dirty {
		delete(s.publish, siteID)
		return
	}
	slot.dirty = false
	if slot.timer == nil {
		slot.reason = "auto: update site"
		slot.timer = time.AfterFunc(s.debounce(), func() { s.beginAutoPublish(siteID) })
	}
}

// reserveSitePass takes the per-site slot for a pass that is not the queue's
// own (the GitHub push trigger, slice G). Busy means busy: the caller skips,
// because its own event source will fire again.
func (s *Service) reserveSitePass(siteID uuid.UUID) bool {
	s.publishMu.Lock()
	defer s.publishMu.Unlock()
	if s.publish == nil {
		s.publish = map[uuid.UUID]*publishSlot{}
	}
	slot := s.publish[siteID]
	if slot != nil && slot.running {
		return false
	}
	if slot == nil {
		slot = &publishSlot{}
		s.publish[siteID] = slot
	}
	slot.running = true
	return true
}

// releaseSitePass gives back a slot taken by reserveSitePass. Unlike the
// queue's own release it never re-arms — the push path has its own event stream
// to be woken by.
func (s *Service) releaseSitePass(siteID uuid.UUID) {
	s.publishMu.Lock()
	defer s.publishMu.Unlock()
	slot := s.publish[siteID]
	if slot == nil {
		return
	}
	slot.running = false
	if !slot.dirty && slot.timer == nil {
		delete(s.publish, siteID)
	}
}

// runAutoPublish is one queued pass: make the workspace's state a commit, mirror
// it when a repository is linked, then publish if the site is set to be
// published automatically and the commit is not already live.
func (s *Service) runAutoPublish(ctx context.Context, siteID uuid.UUID, reason string) {
	// The site is re-read here rather than carried from the trigger: three
	// seconds is long enough for it to be deleted, to leave 'ready' or for
	// auto-deploy to be switched off, and none of those should cost a build.
	site, err := s.repo.FindSiteByID(ctx, siteID)
	if err != nil || site == nil || site.Status != sitedom.StatusReady || site.EnvironmentID == nil || s.contentEnv == nil {
		return
	}
	env, err := waitEnvironmentRunning(ctx, s.contentEnv, site, contentEnvWaitTimeout, contentEnvPollInterval)
	if err != nil {
		return
	}
	dir := siteProjectDirRoot + "/" + site.Slug
	exec := s.envExec()

	if err := ensureWorkspaceGit(ctx, exec, site, env, dir); err != nil {
		s.log.Warn("auto-publish: workspace git unavailable", "site_id", site.ID, "error", err)
		return
	}
	head, err := commitWorkspace(ctx, exec, site, env, dir, reason)
	if err != nil {
		s.log.Warn("auto-publish: workspace commit failed", "site_id", site.ID, "error", err)
		return
	}
	// The mirror first: a push that succeeds is what the Git host's own webhook
	// will report back to this instance, and the sha dedupe below stops that
	// event from starting a second build of the same commit. A push that fails
	// is logged and forgotten — the publish builds from the local commit either
	// way.
	if head.Committed && site.RepositoryID != nil {
		if err := s.pushWorkspace(ctx, site, env, dir); err != nil {
			s.log.Warn("site workspace push failed", "site_id", site.ID, "slug", site.Slug, "error", err)
		}
	}

	latest, err := s.repo.FindLatestSuccessfulDeploy(ctx, site.ID)
	if err != nil {
		s.log.Warn("auto-publish: deploy ledger unreadable", "site_id", site.ID, "error", err)
		return
	}
	if !head.Committed && alreadyPublished(head, latest) {
		// The live site already serves this commit: the write changed nothing
		// the build would notice, or a push-triggered pass shipped it first.
		return
	}
	// Only a site hosted by this instance publishes by itself. An 'external'
	// site keeps slice G's rule — its repository's push is the trigger, and the
	// commit above is what makes that push happen.
	if site.HostingMode != sitedom.HostingModeInterstorm || !site.AutoDeploy {
		return
	}
	if !s.interstormHostingConfigured() {
		return
	}
	s.publishQueuedSite(ctx, site, head)
}

// publishQueuedSite writes the 'auto' ledger row and runs the existing build +
// ship pass on it. The destination is the instance's hosting volume, so no
// publish target is involved.
func (s *Service) publishQueuedSite(ctx context.Context, site *sitedom.Site, head workspaceHead) {
	deploy := &sitedom.SiteDeploy{
		ID:        uuid.New(),
		SiteID:    site.ID,
		CommitSHA: head.SHA,
		Trigger:   sitedom.DeployTriggerAuto,
		// Explicit status — the ledger's enum invariant, like Publish.
		Status:    sitedom.DeployStatusPending,
		CreatedAt: s.now(),
		UpdatedAt: s.now(),
	}
	if err := s.repo.CreateDeploy(ctx, deploy); err != nil {
		s.log.Warn("auto-publish: ledger row not written", "site_id", site.ID, "error", err)
		return
	}
	// finishDeployPass lands the terminal status and fans a success out on the
	// published topic, the same way the manual publish and the push trigger do.
	// The site is still held in the slot by beginAutoPublish, so no second pass
	// for it can start while this one builds and ships.
	s.finishDeployPass(ctx, site, deploy, s.executeDeploy(ctx, site, nil, deploy))
}

// alreadyPublished is the queue's dedupe: the same rule the studio header's
// needs_publish reads, from the other side. A commit that predates the last
// successful deploy is already live — which is exactly why a rollback does not
// make the queue rebuild the version it just restored.
func alreadyPublished(head workspaceHead, latest *sitedom.SiteDeploy) bool {
	return alreadyPublishedAt(head.SHA, head.CommittedAt, latest)
}

// alreadyPublishedAt is alreadyPublished over the raw pair, so the startup
// reconcile — which reads the workspace through the status probe rather than a
// commit attempt — asks the same question.
func alreadyPublishedAt(sha string, committedAt time.Time, latest *sitedom.SiteDeploy) bool {
	if latest == nil {
		return false
	}
	if sha != "" && sha == latest.CommitSHA {
		return true
	}
	return !committedAt.IsZero() && !committedAt.After(latest.CreatedAt)
}

// envExec adapts the service's environment access to the workspace git
// helpers' one-line exec signature.
func (s *Service) envExec() workspaceGitExec {
	return func(ctx context.Context, projectID, environmentID uuid.UUID, cmd []string) (string, int, error) {
		if s.contentEnv == nil {
			return "", 0, sitedom.ErrContentExecFailed
		}
		return s.contentEnv.ExecInEnvironment(ctx, projectID, environmentID, cmd)
	}
}

// ReconcilePublishQueue runs once at startup (the plan's risk: "потеря очереди
// при рестарте"). Two jobs, both best effort:
//
//   - Close the ledger rows this process abandoned mid-build. They would
//     otherwise hold the studio's header on «Публикуется…» forever, and
//     needs_publish would stay false because a pass is nominally in flight.
//   - Re-queue the sites whose workspace is ahead of what is published, so a
//     restart in the middle of an editing session does not silently drop the
//     publish the user was waiting for.
func (s *Service) ReconcilePublishQueue(ctx context.Context) {
	if n, err := s.repo.FailInterruptedDeploys(ctx, interruptedDeployMessage); err != nil {
		s.log.Warn("publish reconcile: stuck deploys not closed", "error", err)
	} else if n > 0 {
		s.log.Info("publish reconcile: closed interrupted deploys", "count", n)
	}
	sites, err := s.repo.ListAutoPublishSites(ctx)
	if err != nil {
		s.log.Warn("publish reconcile: sites unreadable", "error", err)
		return
	}
	queued := 0
	for _, site := range sites {
		headSHA, committedAt, dirty, ok := s.readWorkspaceHead(ctx, site)
		if !ok {
			continue
		}
		latest, err := s.repo.FindLatestSuccessfulDeploy(ctx, site.ID)
		if err != nil {
			continue
		}
		// An unpublished first version is not a reason to build on boot: that
		// stays the owner's explicit «Опубликовать» (slice G's decision 4).
		if latest == nil {
			continue
		}
		if !dirty && alreadyPublishedAt(headSHA, timeOrZero(committedAt), latest) {
			continue
		}
		s.ScheduleAutoPublish(site.ID, "auto: publish after restart")
		queued++
	}
	if queued > 0 {
		s.log.Info("publish reconcile: sites re-queued", "count", queued)
	}
}

// timeOrZero flattens the status probe's optional commit time.
func timeOrZero(at *time.Time) time.Time {
	if at == nil {
		return time.Time{}
	}
	return *at
}
