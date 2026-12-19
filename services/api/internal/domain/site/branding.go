package sitedom

// Site branding, themes and favicon (migration 000144): the per-site identity
// the branding panel edits. The site row is the source of truth — the workspace
// copy (public/paca-brand.css, public/paca-theme.js, the favicon file, the
// head injection in src/**) is what brand.mjs writes from it, the same posture
// as the language set (000140): a ready site applies the change in the same
// call, an unready one waits for the provisioner.

import "errors"

// SiteBranding is the site's brand colors in "#rrggbb" hex. The zero value is
// an empty set — no color was chosen, which is a real state (the starter's own
// palette stays in play); the panel submits what it shows, never a patch.
type SiteBranding struct {
	// Background is the page's base background.
	Background string `json:"background,omitempty"`
	// Surface is the base color of cards, inputs and raised elements.
	Surface string `json:"surface,omitempty"`
	// Text is the base text color.
	Text string `json:"text,omitempty"`
	// Brand is the primary brand color (links, buttons, highlights).
	Brand string `json:"brand,omitempty"`
	// BrandSecondary is the secondary brand color (hovers, accents).
	BrandSecondary string `json:"brand_secondary,omitempty"`
}

// HasColors reports whether at least one color was set — the head injection's
// stylesheet link is only needed when there is something to style.
func (b SiteBranding) HasColors() bool {
	return b.Background != "" || b.Surface != "" || b.Text != "" || b.Brand != "" || b.BrandSecondary != ""
}

// SetSiteBrandingInput is the site's whole branding set — colors plus the
// theme switch, submitted together because one save writes both into the row
// and both into the workspace.
type SetSiteBrandingInput struct {
	Branding      SiteBranding
	ThemesEnabled bool
}

// SetSiteFaviconInput carries one favicon upload: the filename (validated
// against the favicon extension whitelist and a bare-name shape) and the
// base64 content. The service refuses an oversized favicon before any byte
// travels into object storage.
type SetSiteFaviconInput struct {
	Name        string
	ContentB64  string
	ContentLen  int64
	ContentType string
	CreatedBy   *string
}

// SiteFaviconContent is the stored favicon's bytes with their MIME type —
// the GET route serves them raw, like an attachment's content.
type SiteFaviconContent struct {
	Bytes []byte
	MIME  string
}

// SiteBrandingResult is the write's answer (the mirror of SetSiteLanguagesResult):
// the set is always persisted; Applied reports whether the workspace was
// configured in the same call, with Reason saying why not and Detail carrying
// the failure when the reason is 'workspace-failed'.
type SiteBrandingResult struct {
	Site    *Site
	Applied bool
	Reason  string
	Detail  string
}

// BrandingProposal is what the site's environment proposes from a URL (the
// render.mjs probe): colors found on the page plus the favicon candidates, so
// the panel can show swatches before the user applies them. Nothing is
// persisted — the proposal is the panel's suggestion, the save is the user's.
type BrandingProposal struct {
	Colors      SiteBranding
	FaviconURLs []string
	SourceURL   string
}

// Reasons the branding write reports when the workspace could not carry the
// set in the same call — the same strings the language reasons use, because
// the panel maps them identically (see languages.go).
const (
	// ReasonBrandingNotReady: the site has no scaffolded workspace yet. The
	// provisioner applies the same pass before its initial commit.
	ReasonBrandingNotReady = "not-ready"
	// ReasonBrandingNoWorkspace: this deployment wired no environment access.
	ReasonBrandingNoWorkspace = "no-workspace"
	// ReasonBrandingWorkspace: the workspace could not be reached or written;
	// Detail carries the diagnosis.
	ReasonBrandingWorkspace = "workspace-failed"
)

// Favicon file shapes the upload accepts (png/ico/svg/webp) and the size cap.
var (
	// ErrSiteBrandingInvalid rejects colors that are not "#rrggbb"/"#rrggbbaa"
	// hex — the stylesheet can only carry what it can validate.
	ErrSiteBrandingInvalid = errors.New("site branding colors are invalid")
	// ErrSiteFaviconInvalid rejects a favicon the product refuses: a
	// non-favicon extension or an unsafe filename.
	ErrSiteFaviconInvalid = errors.New("site favicon content is invalid")
	// ErrSiteFaviconTooLarge caps one uploaded favicon (the check runs before
	// the bytes travel into object storage).
	ErrSiteFaviconTooLarge = errors.New("site favicon is too large")
	// ErrSiteFaviconNotFound guards the reads against a site that never set
	// a favicon.
	ErrSiteFaviconNotFound = errors.New("site favicon not found")
	// ErrSiteStorageUnavailable rejects a canonical-file operation (favicon,
	// AI document) on a deployment wired no object store.
	ErrSiteStorageUnavailable = errors.New("site file storage is not configured")
)
