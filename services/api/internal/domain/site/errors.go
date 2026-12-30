package sitedom

import "errors"

// Site errors
var (
	ErrSiteNotFound = errors.New("site not found")
	// A site's slug is the label of the address it is served on, so it is unique
	// across the whole instance rather than per project (migration 000142).
	ErrSiteSlugTaken   = errors.New("site slug already in use on this instance")
	ErrSiteNameInvalid = errors.New("site name is empty or invalid")
	// ErrSiteSlugInvalid guards the slug format (lowercase alphanumerics and
	// single dashes, 1-63 chars) — the same URL-safe shape environments'
	// slugs follow.
	ErrSiteSlugInvalid = errors.New("site slug must be 1-63 lowercase letters, digits or dashes")
	// ErrStarterUnsupported guards CreateSite's starter against the set the
	// provisioning worker knows how to scaffold — an unknown name would
	// otherwise fail deep inside the environment with a raw npm error.
	ErrStarterUnsupported = errors.New("site starter is not supported")
	// ErrSiteNotReady is returned when an operation that needs a scaffolded
	// workspace (publish, content editing) targets a site that is still
	// creating or ended in error.
	ErrSiteNotReady = errors.New("site is not ready — wait for provisioning to finish")
	// ErrSiteNotRetryable guards RetryProvisioning: only a site that ended
	// in StatusError can be moved back to StatusCreating.
	ErrSiteNotRetryable = errors.New("only an errored site can be retried")
	// ErrSiteHostingModeInvalid guards the hosting selector: only 'interstorm'
	// and 'external' are modes (the ck_sites_hosting_mode set).
	ErrSiteHostingModeInvalid = errors.New("site hosting mode must be 'interstorm' or 'external'")
	// ErrSiteDomainInvalid guards the site's domain: a bare hostname
	// (labels of letters, digits and dashes, dot-separated), no scheme,
	// no port, no path.
	ErrSiteDomainInvalid = errors.New("site domain is not a valid hostname")
	// ErrSitePublicURLInvalid guards the site's public URL: an http(s) URL
	// with a host.
	ErrSitePublicURLInvalid = errors.New("site public URL is not a valid http(s) URL")
)

// Publish target errors
var (
	ErrPublishTargetNotFound      = errors.New("publish target not found")
	ErrPublishTargetNameTaken     = errors.New("a publish target with this name already exists")
	ErrPublishTargetNameInvalid   = errors.New("publish target name is empty or invalid")
	ErrPublishTargetKindInvalid   = errors.New("publish target kind must be 'ssh' or 'http'")
	ErrPublishTargetConfigInvalid = errors.New("publish target config is incomplete or invalid for its kind")
)

// Deploy errors
var (
	ErrDeployNotFound = errors.New("site deploy not found")
	// ErrDeployNotRollbackable guards the rollback (slice G, decision 5):
	// only a successful deploy that recorded its CommitSHA can be rolled
	// back to — a failed or pending row has no shipped version to return
	// to, and a commit-less row has nothing to check out.
	ErrDeployNotRollbackable = errors.New("only a successful deploy with a commit can be rolled back to")
	// ErrPublishFailed wraps a failed publish pass — a failed astro build in
	// the site's environment or a refused/failed ship to the target. The
	// output tail travels in the wrapped error for the deploy ledger.
	ErrPublishFailed = errors.New("site publish failed")
	// ErrPublishTargetRequired rejects a publish without a destination.
	ErrPublishTargetRequired = errors.New("publish target is required")
	// ErrSiteHostingUnavailable rejects a Interstorm-hosting publish when the
	// deployment has no hosting configured (no INTERSTORM_SITES_BASE_DOMAIN /
	// hosting collaborators wired) — the operator half of slice F's variant A.
	ErrSiteHostingUnavailable = errors.New("site hosting is not configured")
	// ErrSiteDomainConnectUnsupported rejects the connect-domain wizard on an
	// 'external' site — the wizard's DNS instructions point at the Interstorm
	// instance, which only makes sense for Interstorm hosting (slice F3).
	ErrSiteDomainConnectUnsupported = errors.New("connecting a domain applies to Interstorm-hosted sites only")
	// ErrSSHWebServerUnavailable rejects the SSH web-server wizard when the
	// service has no web-server client wired.
	ErrSSHWebServerUnavailable = errors.New("SSH web server setup is not available")
	// ErrSSHWebServerUndetected means the target has none of the supported
	// web servers installed (caddy, nginx or apache) — there is nothing to
	// configure (slice F, variant B).
	ErrSSHWebServerUndetected = errors.New("no supported web server detected on the target")
	// ErrSSHWebServerSetupFailed wraps a failed vhost setup on the target —
	// the server's refusal tail travels in the wrapped error.
	ErrSSHWebServerSetupFailed = errors.New("web server setup failed on the target")
)

// Lead intake errors (slice D — a lead is a task)
var (
	// ErrLeadIntakeUnavailable rejects a leads operation when the service has
	// no automation/task collaborators wired — provisioning the intake is
	// impossible without them.
	ErrLeadIntakeUnavailable = errors.New("site lead intake is not available")
	// ErrLeadRoutingTargetForbidden rejects routing a site's leads into a
	// project the caller is not a member of (slice H, decision 8).
	ErrLeadRoutingTargetForbidden = errors.New("caller is not a member of the lead routing target project")
	// ErrLeadRoutingTargetNotAllowed rejects routing a site project's leads into a
	// target its cross-project allow-list does not name. Membership says the
	// caller could do this by hand; only a super admin's grant says the site may.
	ErrLeadRoutingTargetNotAllowed = errors.New("lead routing target is not on the project's cross-project allow-list")
	// ErrLeadAssigneeInvalid rejects a default assignee who is not a member
	// of the routing's target project — the task could never be assigned.
	ErrLeadAssigneeInvalid = errors.New("lead assignee is not a member of the target project")
	// ErrLeadTaskTypeInvalid rejects a lead task's type that is not a task type
	// of the routing's target project.
	ErrLeadTaskTypeInvalid = errors.New("lead task type is not part of the target project")
	// ErrLeadDueDaysInvalid rejects a due offset outside 0..365 days.
	ErrLeadDueDaysInvalid = errors.New("lead due days must be between 0 and 365")
	// ErrLeadNotifyEmailsInvalid rejects a notification list that is empty of
	// valid addresses, too long or carries an address that is not one.
	ErrLeadNotifyEmailsInvalid = errors.New("lead notification emails must be up to 10 valid addresses")
	// ErrLeadNotifyMailboxMissing rejects a notification list for a target
	// project that holds no mailbox allowed to send: connect one in that
	// project's mail settings or remove the recipients.
	ErrLeadNotifyMailboxMissing = errors.New("lead notification needs a sendable mailbox in the target project: connect one in that project's mail settings or remove the notification emails")
)

// Content errors (slice B — the CMS editor over the Astro content
// collections)
var (
	// ErrContentCollectionNotFound guards every content operation against a
	// collection the site's dump doesn't know.
	ErrContentCollectionNotFound = errors.New("content collection not found")
	// ErrContentPathInvalid rejects an entry path that escapes its
	// collection directory (traversal, absolute path, wrong shape).
	ErrContentPathInvalid = errors.New("content entry path is invalid")
	// ErrContentEntryInvalid rejects data the collection's schema refuses —
	// the validation runs inside the environment against the real Zod schema.
	ErrContentEntryInvalid = errors.New("content entry failed validation")
	// ErrContentExecFailed wraps a failed node/exec step in the site's
	// environment (dump, read, write, validate) — the output tail travels in
	// the wrapped error for the UI.
	ErrContentExecFailed = errors.New("content operation failed in the site environment")
	// ErrPreviewFailed wraps a failed step of the live preview: the astro dev
	// server did not come up inside the site's environment, or the deployment
	// cannot publish its port at all (the reason travels in the wrapped error
	// for the UI).
	//
	// The states that are not failures — dependencies still installing, a
	// restart still owed — are reported as PreviewState rather than as an
	// error, because a panel that has to distinguish them from a real failure
	// by string-matching is a panel that will get it wrong.
	ErrPreviewFailed = errors.New("site preview failed to start")
)

// Image library errors (slice J — the site's public/images library)
var (
	// ErrSiteImageInvalid rejects an upload or a name the library refuses:
	// a non-image extension, an unsafe filename (traversal, separators) —
	// and an unsafe page folder name, which is the same kind of mistake.
	ErrSiteImageInvalid = errors.New("site image name or content is invalid")
	// ErrSiteImageTooLarge caps one uploaded image (the check runs before
	// the bytes travel into the environment).
	ErrSiteImageTooLarge = errors.New("site image is too large")
	// ErrSiteImageNotFound guards the metadata and delete operations
	// against an image the library does not hold.
	ErrSiteImageNotFound = errors.New("site image not found")
	// ErrSiteImageMetadataInvalid rejects a metadata patch whose keys are
	// outside alt/focalPoint/crop or whose values fail their shape.
	ErrSiteImageMetadataInvalid = errors.New("site image metadata is invalid")
	// ErrSiteImageGenUnavailable means the AI image entry cannot run: no
	// provider is configured on this instance (or the service was built
	// without one) — the same answer the chat's generate tool gives.
	ErrSiteImageGenUnavailable = errors.New("site image provider is not configured")
	// ErrSiteImageGenFailed wraps a provider-side generation failure (the
	// generated bytes never reach the library on this path).
	ErrSiteImageGenFailed = errors.New("site image generation failed")
	// ErrSiteImagesCacheMissing means no cached library listing exists — never
	// dumped, or dropped by a mutation. Callers list live rather than treat it
	// as a failure, the same posture as ErrContentSchemaMissing.
	ErrSiteImagesCacheMissing = errors.New("the site has no cached image listing")
	// ErrSiteRepositoryNotLinked guards the operations that need a remote
	// to push to (the agent workspace commit, slice K).
	ErrSiteRepositoryNotLinked = errors.New("the site has no Git repository linked")
)
