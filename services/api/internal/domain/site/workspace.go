package sitedom

// WorkspaceCommit is what a workspace commit reports (sites studio plan,
// stage 2). The local commit and the push to a linked repository are two
// separate facts ever since GitHub stopped being mandatory: a site with no
// repository still gets its versions in the workspace's own git, and a push
// that fails (an expired token, a host that is down) never un-does the commit
// that the publish was built from.
type WorkspaceCommit struct {
	// Committed says a commit actually landed; false when the workspace was
	// already clean.
	Committed bool
	// SHA is the workspace HEAD after the commit — the commit that was already
	// there when nothing changed. Empty when the workspace has no git state.
	SHA string
	// Pushed says the commit reached the site's linked repository. False when
	// the site has no repository (the usual case) and false when the push
	// failed — the error is logged, not returned.
	Pushed bool
}
