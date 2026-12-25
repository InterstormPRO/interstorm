package sitedom

import "time"

// PublishStatus is the studio header's single read: where the site is served,
// whether what is on the hosting volume matches the workspace, and what the
// publish pipeline is doing right now.
//
// It exists so the studio never has to reason about the pipeline's parts —
// the deploy ledger, the hosting volume, the gateway entry and the workspace's
// git state are joined server-side into one small row the header renders and
// polls. Every field is best effort: an unreachable environment leaves the git
// half empty rather than failing the read.
type PublishStatus struct {
	// HostingMode is the site's own — 'interstorm' sites get a platform
	// address, 'external' ones only whatever they published last.
	HostingMode string
	// PublicURL is the address the site advertises (site.PublicURL), empty
	// while nothing has been published.
	PublicURL string
	// PlatformHost is the built-in hosting address {slug}.<base domain>;
	// empty when the instance serves no site hosting or the site is external.
	PlatformHost string
	// CustomDomain is the site's own hostname, empty when it has none.
	CustomDomain string
	// HasDist reports whether the site's built tree is in place on the
	// hosting volume — the difference between "published" and "advertised".
	HasDist bool
	// Published reports that a visitor already gets this site's content at
	// PublicURL (a successful deploy landed and its dist is in place).
	Published bool

	// HeadSHA is the workspace's current commit, empty when the workspace is
	// unreachable or has no git history yet.
	HeadSHA string
	// HeadCommittedAt is that commit's committer time — the comparison the
	// staleness rule needs, and the reason a rollback does not read as
	// "unpublished changes" (its ledger row is newer than the commit it
	// rebuilt).
	HeadCommittedAt *time.Time
	// Dirty reports uncommitted work in the workspace.
	Dirty bool

	// PublishedSHA is the commit the newest successful deploy built from.
	PublishedSHA string
	// NeedsPublish says the workspace has content the live site does not:
	// uncommitted edits, or a commit newer than the last successful deploy.
	// Never true while a deploy is in flight.
	NeedsPublish bool

	// ActiveDeploy is the ledger row currently building or shipping (nil when
	// the pipeline is idle), LastDeploy the newest row of any status — the
	// header's error surface after a failed pass.
	ActiveDeploy *SiteDeploy
	LastDeploy   *SiteDeploy
}
