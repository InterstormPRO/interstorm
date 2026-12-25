package sitedom

import "strings"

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
	// RouteFile and IndexFile report the kit's claim on the routing (studio
	// stage 3): the catch-all that renders the 'pages' collection and the home
	// page. 'written' means this pass created or refreshed the file, 'kept'
	// that it was already in place, 'skipped:*' that the kit left the owner's
	// file alone — and an owner's index.astro is exactly why a site's home can
	// still read as a custom page.
	RouteFile string
	IndexFile string
	// Shadowed lists the routes an owner's file answers before the collection
	// gets a chance, so the panel can say why a page is not inline-editable.
	Shadowed []string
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

// The kit's field manifest (studio stage 3). kit.mjs writes it next to the
// components as src/paca-kit/kit.manifest.json: one entry per field the kit
// marks on the preview, addressed the way the preview marks it
// ('pages/home/hero.title', 'site/site/name'). The studio reads it to label the
// popover the click produces and to know what a field expects, so a kit that
// grows a field needs no frontend change — and the agent reads the same file
// through paca-kit/README.md, which documents it.
const (
	// KitManifestRelPath is the manifest's location inside the site's project
	// directory.
	KitManifestRelPath = "src/paca-kit/kit.manifest.json"

	// The field kinds the manifest speaks, mirroring the preview's
	// data-paca-kind: a one-line text, a paragraph, a picture.
	KitFieldText      = "text"
	KitFieldMultiline = "multiline"
	KitFieldImage     = "image"
)

// KitField is one editable field's contract: what to render an editor for, how
// to name it in the owner's language, and whether the page looks unfinished
// without it.
type KitField struct {
	// Kind is one of the KitField* constants; an unknown kind is left to the
	// studio's text editor rather than dropped.
	Kind string `json:"kind"`
	// Label carries the field's name per locale, with the site's default
	// locale used first and English as the fallback.
	Label map[string]string `json:"label"`
	// Required marks a field the 'Заполнить' block offers to fill in.
	Required bool `json:"required,omitempty"`
}

// KitManifest is the decoded manifest. Fields is keyed by the full field path,
// so the studio's lookup is one map read from the preview's postMessage.
type KitManifest struct {
	Version int                 `json:"version"`
	Fields  map[string]KitField `json:"fields"`
}

// Empty reports a workspace that answers with no manifest at all: a site whose
// kit was never applied. The studio degrades to path-labelled fields.
func (m *KitManifest) Empty() bool {
	return m == nil || len(m.Fields) == 0
}

// Field returns one field's spec by path.
func (m *KitManifest) Field(path string) (KitField, bool) {
	if m == nil {
		return KitField{}, false
	}
	f, ok := m.Fields[path]
	return f, ok
}

// LabelFor picks the display name for a locale: that locale first, then the
// manifest's English, then the path itself, which is always a readable address
// even for a field the manifest does not know.
func (f KitField) LabelFor(locale string) string {
	if f.Label != nil {
		if v := strings.TrimSpace(f.Label[locale]); v != "" {
			return v
		}
		base := locale
		if i := strings.IndexAny(locale, "-_"); i > 0 {
			base = locale[:i]
		}
		if v := strings.TrimSpace(f.Label[base]); v != "" {
			return v
		}
		if v := strings.TrimSpace(f.Label["en"]); v != "" {
			return v
		}
	}
	return ""
}
