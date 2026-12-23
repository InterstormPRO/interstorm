package sitedom

// The site kit's domain shapes (sites-kit plan, slice 1). The kit itself is
// derived state — components, a stylesheet, the site's forms and the 'site'
// collection — so nothing is stored for it and no entity travels here. What the
// write reports is whether the workspace could carry it, in the same
// applied/reason/detail shape the branding and language saves use.

// SiteKitResult is POST /sites/:siteId/kit/apply's answer. Applied says the
// files landed; Files/Forms/SiteCollection echo the script's own report so the
// panel can tell the owner what the apply found (a site whose content config
// exports nothing, for instance, reports SiteCollection 'skipped:no-export').
type SiteKitResult struct {
	Site    *Site
	Applied bool
	// Installed is the kit's own read of the workspace: true when every
	// component file is present and marked as product-owned. It is the half the
	// agent reads back through get_site, because a re-apply reports applied
	// without having rewritten anything.
	Installed bool
	Reason    string
	Detail    string
	// Files is what this pass changed, not what the kit holds: 9 on a
	// starter that had no chrome, 0 on a re-apply that found it in place.
	Files          int
	Forms          int
	SiteCollection string
}

// Reasons the kit write reports when the workspace could not carry it — the
// same three strings the branding and language results use, because the panel
// maps them identically.
const (
	// ReasonKitNotReady: the site has no scaffolded workspace yet; the
	// provisioner applies the kit before its initial commit.
	ReasonKitNotReady = "not-ready"
	// ReasonKitNoWorkspace: this deployment wired no environment access.
	ReasonKitNoWorkspace = "no-workspace"
	// ReasonKitWorkspace: the workspace could not be reached or written;
	// Detail carries the diagnosis.
	ReasonKitWorkspace = "workspace-failed"
)
