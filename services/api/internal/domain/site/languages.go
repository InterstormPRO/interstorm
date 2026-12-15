package sitedom

// Multilingual sites (growth-plan slice L, decision 15). One site serves
// several languages through Astro's own i18n routing — "/" for the default
// language, "/ru/", "/de/" for the rest. Nothing here reinvents that: the
// site row stores the language set (migration 000140), the workspace's Astro
// config is written to match it, and the content collections gain a locale
// field so one entry belongs to one language. Choosing the languages in the
// product is the user's half; the config block and the schema field are the
// product's, both applied through the site's environment so the files stay
// hand-editable afterwards.

import "errors"

// MaxSiteLocales caps how many languages one site can serve. Generous for a
// marketing site, and a bound on the config the workspace receives.
const MaxSiteLocales = 20

// ErrSiteLanguagesInvalid rejects a language set the product cannot carry: a
// tag outside the BCP 47 shape, a repeated tag, more than MaxSiteLocales of
// them, or a default language that is not among them.
var ErrSiteLanguagesInvalid = errors.New("site languages are invalid")

// SetSiteLanguagesInput is the site's whole language set, not a patch — the
// panel always submits what it shows. Locales travel in display order (the
// first is the default unless DefaultLocale names another). An empty Locales
// returns the site to a single language: the i18n block leaves the Astro
// config and the language picker leaves the CMS forms.
type SetSiteLanguagesInput struct {
	Locales       []string
	DefaultLocale string
}

// SetSiteLanguagesResult is the write's answer. The set is always persisted;
// Applied reports whether the site's workspace could be configured in the same
// call, with Reason saying why not and Detail carrying the failure when the
// reason is 'workspace-failed'.
type SetSiteLanguagesResult struct {
	Site    *Site
	Applied bool
	Reason  string
	Detail  string
}

// Why the workspace was not configured in the same call. Machine tokens — the
// UI maps them to copy, the detail carries the diagnosis.
const (
	// ReasonLanguagesNotReady: the site has no scaffolded workspace yet. The
	// provisioner applies the same pass before its initial commit.
	ReasonLanguagesNotReady = "not-ready"
	// ReasonLanguagesNoWorkspace: this deployment wired no environment access
	// for the content pipeline, so no site's files can be configured.
	ReasonLanguagesNoWorkspace = "no-workspace"
	// ReasonLanguagesWorkspace: the workspace could not be reached or written;
	// Detail says what happened.
	ReasonLanguagesWorkspace = "workspace-failed"
)
