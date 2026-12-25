package sitesvc

// The studio's single read (sites studio plan, stage 1): where the site lives,
// whether the live tree matches the workspace and what the publish pipeline is
// doing. Everything the studio header needs, joined server-side from the site
// row, the deploy ledger, the hosting volume and one cheap git probe in the
// site's own environment — so the UI never has to poll three endpoints and
// reconstruct the rule itself.

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// workspaceHeadTimeout bounds the best-effort git probe. The status read backs
// a header the client polls every few seconds, so a slow or stopped environment
// must cost one skipped git half, never a slow (or failed) response: the
// address and the ledger half are already answered from Postgres and the local
// hosting volume.
const workspaceHeadTimeout = 3 * time.Second

// GetPublishStatus implements the studio header's read. The site lookup is the
// only part allowed to fail the call; the workspace's git state is best effort.
func (s *Service) GetPublishStatus(ctx context.Context, projectID, siteID uuid.UUID) (*sitedom.PublishStatus, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}

	st := &sitedom.PublishStatus{HostingMode: site.HostingMode}
	if site.PublicURL != nil {
		st.PublicURL = strings.TrimSpace(*site.PublicURL)
	}
	if site.HostingMode == sitedom.HostingModeInterstorm && s.interstormHostingConfigured() {
		st.PlatformHost = s.platformHost(site)
		st.CustomDomain = siteCustomDomain(site)
		st.HasDist = s.siteHasDist(site)
	}
	// An address to advertise even before a publish synced PublicURL: the same
	// host syncPublicURL would pick (the site's own domain once it reaches this
	// instance, the platform address otherwise), and only once the built tree
	// is actually in place — a bare hostname would only offer a 404.
	if st.PublicURL == "" && st.HasDist {
		host := st.PlatformHost
		if st.CustomDomain != "" && advertises(site, st.CustomDomain) {
			host = st.CustomDomain
		}
		if host != "" {
			st.PublicURL = "https://" + host
		}
	}

	latest, err := s.repo.FindLatestSuccessfulDeploy(ctx, site.ID)
	if err != nil {
		return nil, err
	}
	if latest != nil {
		st.PublishedSHA = latest.CommitSHA
	}

	// The newest rows of any status: the first in-flight one is the pipeline's
	// current pass, the newest overall is what the header reports an error from.
	// Passes are serialized per site, so the newest row is the in-flight one
	// whenever anything is in flight.
	page, err := s.repo.ListDeploys(ctx, site.ID, 5, 0)
	if err != nil {
		return nil, err
	}
	if len(page) > 0 {
		st.LastDeploy = page[0]
	}
	for _, d := range page {
		if d.Status == sitedom.DeployStatusPending || d.Status == sitedom.DeployStatusRunning {
			st.ActiveDeploy = d
			break
		}
	}

	// "Published" is what a visitor sees: an interstorm site is live once its
	// dist is on the hosting volume, an external one is taken at its last
	// successful ship (this instance cannot stat someone else's server).
	if site.HostingMode == sitedom.HostingModeInterstorm {
		st.Published = latest != nil && st.HasDist
	} else {
		st.Published = latest != nil
	}

	if head, committedAt, dirty, ok := s.readWorkspaceHead(ctx, site); ok {
		st.HeadSHA = head
		st.HeadCommittedAt = committedAt
		st.Dirty = dirty
	}
	st.NeedsPublish = needsPublish(site, st, latest)
	return st, nil
}

// needsPublish is the staleness rule behind the header's "есть неопубликованные
// изменения". Comparing the HEAD commit's time against the last successful
// deploy's row is what makes a rollback read as published: the rollback ships an
// older commit but writes a newer ledger row, so nothing looks pending even
// though HEAD is ahead of what was built from it.
func needsPublish(site *sitedom.Site, st *sitedom.PublishStatus, latest *sitedom.SiteDeploy) bool {
	if st.ActiveDeploy != nil {
		// A pass is in flight and will carry the current tree.
		return false
	}
	if latest == nil {
		// Nothing has ever shipped: a ready workspace has something to publish.
		return site.Status == sitedom.StatusReady
	}
	if st.Dirty {
		return true
	}
	return st.HeadCommittedAt != nil && st.HeadCommittedAt.After(latest.CreatedAt)
}

// readWorkspaceHead probes the site workspace's git state over one exec: the
// HEAD commit, its committer time and whether anything is uncommitted. Reports
// ok=false whenever the workspace cannot be read (no environment, a stopped or
// unreachable one, a site still provisioning, a workspace with no git yet) —
// the caller leaves the git half of the status empty rather than failing.
func (s *Service) readWorkspaceHead(ctx context.Context, site *sitedom.Site) (sha string, committedAt *time.Time, dirty bool, ok bool) {
	if site.Status != sitedom.StatusReady || s.contentEnv == nil || site.EnvironmentID == nil {
		return "", nil, false, false
	}
	dir := siteProjectDirRoot + "/" + site.Slug
	probe := `cd ` + shellQuote(dir) + ` 2>/dev/null || exit 0
echo "HEAD_SHA=$(git rev-parse HEAD 2>/dev/null)"
echo "HEAD_TS=$(git log -1 --format=%cT 2>/dev/null)"
if [ -n "$(git status --porcelain 2>/dev/null | head -n 1)" ]; then echo HEAD_DIRTY=yes; else echo HEAD_DIRTY=no; fi`

	probeCtx, cancel := context.WithTimeout(ctx, workspaceHeadTimeout)
	defer cancel()
	out, _, err := s.contentEnv.ExecInEnvironment(probeCtx, site.ProjectID, *site.EnvironmentID,
		[]string{"bash", "-lc", probe})
	if err != nil {
		return "", nil, false, false
	}
	for _, line := range strings.Split(out, "\n") {
		key, value, found := strings.Cut(strings.TrimSpace(line), "=")
		if !found {
			continue
		}
		switch key {
		case "HEAD_SHA":
			sha = strings.TrimSpace(value)
		case "HEAD_TS":
			if secs, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64); err == nil && secs > 0 {
				at := time.Unix(secs, 0)
				committedAt = &at
			}
		case "HEAD_DIRTY":
			dirty = strings.TrimSpace(value) == "yes"
		}
	}
	if sha == "" && committedAt == nil && !dirty {
		// Nothing at all came back: the workspace has no git state to report.
		return "", nil, false, false
	}
	return sha, committedAt, dirty, true
}
