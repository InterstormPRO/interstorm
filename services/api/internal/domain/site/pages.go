package sitedom

// Pages (slice 3, studio stage 3): the site's route inventory, one new page's
// write and one page's removal. Unlike the named forms there is nothing to
// persist — the inventory is a live dump of the workspace, so a route an owner
// added by hand, an agent generated or the studio created appears without a row
// to keep in sync. The dump reads two halves: the kit's 'pages' collection under
// src/content/pages, whose entries are inline-editable template pages, and the
// .astro files under src/pages that the kit does not own, which are listed as
// custom. A page is addressed by its file — the create writes a new entry (the
// route is its address: the same URL-safe alphabet the site's slug follows, one
// segment per folder) and the delete unlinks exactly the file the inventory
// reported, except the one answering the site's root.

import (
	"encoding/json"
	"errors"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

// The templates a new page starts from. 'page' is the plain body over the
// site kit's layout; 'landing' adds the hero's call to action, which jumps to
// the site's primary form when the site has one; 'contacts' carries that form
// inline.
const (
	PageTemplatePage     = "page"
	PageTemplateLanding  = "landing"
	PageTemplateContacts = "contacts"
)

// The kinds the inventory reports, and the only distinction the studio cares
// about: 'template' is a page the kit renders from a 'pages' collection entry,
// so every text and picture on it is a field the editor can click; 'custom' is
// a file someone wrote by hand or an agent generated, which the studio lists
// and previews but never edits inline.
const (
	PageKindTemplate = "template"
	PageKindCustom   = "custom"
)

// Caps. A page's route is a path the owner or an agent chose, its title a
// heading and its description a summary for lists and SEO, so the ceilings
// stay small on purpose.
const (
	// MaxSitePageRouteLength is the whole route's ceiling, slashes included.
	MaxSitePageRouteLength = 120
	// MaxSitePageTitleLength and MaxSitePageDescriptionLength are the text
	// ceilings.
	MaxSitePageTitleLength       = 100
	MaxSitePageDescriptionLength = 200
	// MaxSitePageSourceBytes is the ceiling on one page source file read or
	// written through the code view: a page is markup, not an archive, and the
	// body travels through one exec argument and one JSON answer.
	MaxSitePageSourceBytes = 256 * 1024
)

// sitePageSourceExts is the extension whitelist for custom pages under
// src/pages: the formats Astro serves as a page.
var sitePageSourceExts = map[string]bool{
	".astro": true,
	".html":  true,
	".md":    true,
	".mdx":   true,
}

// sitePageRouteSegmentPattern is one route segment's shape: a bare lowercase
// word, dashes allowed — the same URL-safe alphabet the site's own slug
// follows, because the segment names a folder under src/pages.
var sitePageRouteSegmentPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// SitePage is one inventoried route: where it lives, what it is and what it
// says about itself. The json tags are the inventory script's own, so the
// dump decodes straight into it.
type SitePage struct {
	// Route is the site-relative path the page answers at ('/', '/about',
	// '/pricing').
	Route string `json:"route"`
	// File is the workspace path — a collection entry for a template page
	// (src/content/pages/about.json), an .astro file for a custom one.
	File string `json:"file"`
	// Kind is one of the PageKind* constants.
	Kind string `json:"kind"`
	// Entry is the 'pages' collection entry's id ('home', 'about'), empty for
	// a custom page. It is the address the inline editor saves to.
	Entry string `json:"entry"`
	// Editable tells whether the studio may click into the page's fields: a
	// template page's text and pictures are content, a custom page's are code.
	Editable bool `json:"editable"`
	// InMenu reports whether the site settings' menu already links here, so
	// the page strip can offer to add it without reading the settings.
	InMenu bool `json:"inMenu"`
	// Locale is the route's first segment when it names one of the site's
	// languages, empty otherwise.
	Locale string `json:"locale"`
	// Title and Description are what the page declares about itself — from
	// its entry or a literal tag, empty when it declares none.
	Title       string `json:"title"`
	Description string `json:"description"`
	// UpdatedAt is the file's last change, ISO 8601; Size is its bytes.
	UpdatedAt string `json:"updatedAt"`
	Size      int64  `json:"size"`
	// HideHeader and HideFooter report whether this page drops the site chrome
	// the layout would otherwise render around it.
	HideHeader bool `json:"hideHeader"`
	HideFooter bool `json:"hideFooter"`
	// Toggleable tells whether the chrome flags can be changed for this page:
	// true for a template page (an entry of the kit's 'pages' collection),
	// false for a custom .astro file the studio only lists.
	Toggleable bool `json:"toggleable"`
}

// SitePageInput is the payload for one new page. The route becomes the file
// path under src/pages, so it is validated like one; the template decides
// which kit components the page starts with; AddToMenu appends the page to the
// site settings' menu when the settings exist.
//
// Source carries an existing page's own markup: when it is set the page is
// created as a custom file under src/pages (SourceExt picks the extension,
// 'astro' when empty) instead of a kit collection entry, and Template is
// ignored — a page written from a source file is code, not kit data.
type SitePageInput struct {
	Route       string
	Title       string
	Description string
	Template    string
	AddToMenu   bool
	Source      string
	SourceExt   string
}

// HasSource reports whether the create payload carries page markup.
func (in SitePageInput) HasSource() bool {
	return in.Source != ""
}

// CleanSourceExt normalizes the source extension to a bare lowercase word,
// defaulting to 'astro'.
func (in SitePageInput) CleanSourceExt() string {
	ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(in.SourceExt), "."))
	if ext == "" {
		return "astro"
	}
	return ext
}

// CleanRoute normalizes the payload's route to the shape the file path
// follows: no surrounding slashes, no surrounding whitespace.
func (in SitePageInput) CleanRoute() string {
	return strings.Trim(strings.TrimSpace(in.Route), "/")
}

// validateSitePagePath checks a workspace path made of the route alphabet: no
// traversal, no doubled slashes, every segment a bare lowercase word.
func validateSitePagePath(path string) error {
	if path == "" || utf8.RuneCountInString(path) > MaxSitePageRouteLength {
		return ErrSitePageRouteInvalid
	}
	if strings.Contains(path, "..") || strings.Contains(path, "//") {
		return ErrSitePageRouteInvalid
	}
	for _, seg := range strings.Split(path, "/") {
		if !sitePageRouteSegmentPattern.MatchString(seg) {
			return ErrSitePageRouteInvalid
		}
	}
	return nil
}

// Validate checks the create payload. The route is the strictest part: it is
// a file path inside the workspace, so traversal and anything the file system
// or a URL would misread are refused before the write.
func (in SitePageInput) Validate() error {
	if err := validateSitePagePath(in.CleanRoute()); err != nil {
		return err
	}
	title := strings.TrimSpace(in.Title)
	if title == "" || utf8.RuneCountInString(title) > MaxSitePageTitleLength {
		return ErrSitePageInvalid
	}
	if utf8.RuneCountInString(strings.TrimSpace(in.Description)) > MaxSitePageDescriptionLength {
		return ErrSitePageInvalid
	}
	if in.HasSource() {
		if strings.TrimSpace(in.Source) == "" {
			return ErrSitePageSourceInvalid
		}
		if len(in.Source) > MaxSitePageSourceBytes {
			return ErrSitePageSourceTooLarge
		}
		if !sitePageSourceExts["."+in.CleanSourceExt()] {
			return ErrSitePageSourceInvalid
		}
	}
	switch strings.TrimSpace(in.Template) {
	case "", PageTemplatePage, PageTemplateLanding, PageTemplateContacts:
	default:
		return ErrSitePageInvalid
	}
	return nil
}

// SitePageChromeInput toggles the header and the footer of one template page.
// The entry names the 'pages' collection entry (the route without its leading
// slash, 'home' for the root) and is validated like a route because it becomes
// a file path under src/content/pages.
type SitePageChromeInput struct {
	Entry      string
	HideHeader bool
	HideFooter bool
}

// CleanEntry normalizes the entry to the shape the file path follows: no
// surrounding slashes, no surrounding whitespace.
func (in SitePageChromeInput) CleanEntry() string {
	return strings.Trim(strings.TrimSpace(in.Entry), "/")
}

// Validate checks the entry path before the script touches the workspace.
func (in SitePageChromeInput) Validate() error {
	return validateSitePagePath(in.CleanEntry())
}

// SitePageSource is one page's own source text: a template page's 'pages'
// collection entry (still JSON, edited as its document) or a custom page's
// markup under src/pages. The json tags are the script's own, so its report
// decodes straight into it.
type SitePageSource struct {
	File    string `json:"file"`
	Content string `json:"content"`
	Kind    string `json:"kind"`
	Size    int64  `json:"size"`
	// UpdatedAt is the file's last change, ISO 8601.
	UpdatedAt string `json:"updatedAt"`
}

// SitePageSourceInput replaces one page's file content. The file is the
// workspace path the inventory reported (src/content/pages/**/*.json or
// src/pages/**/*.{astro,html,md,mdx}); the content is the whole new text.
type SitePageSourceInput struct {
	File    string
	Content string
}

// ValidateSitePageSourceFile checks a page file path: project-relative,
// forward slashes, no traversal or dotfiles, and one of the two shapes the
// inventory reports — a 'pages' collection entry or a custom page markup file.
// The scripts repeat the check: the two layers never disagree because both
// reject the same shapes.
func ValidateSitePageSourceFile(file string) error {
	if file == "" || len(file) > 240 || strings.HasPrefix(file, "/") || strings.Contains(file, "\\") {
		return ErrSitePageSourceInvalid
	}
	for _, r := range file {
		if r < 0x20 || r == 0x7f {
			return ErrSitePageSourceInvalid
		}
	}
	segments := strings.Split(file, "/")
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
			return ErrSitePageSourceInvalid
		}
	}
	base := segments[len(segments)-1]
	dot := strings.LastIndex(base, ".")
	if dot <= 0 {
		return ErrSitePageSourceInvalid
	}
	ext := strings.ToLower(base[dot:])
	switch {
	case strings.HasPrefix(file, "src/content/pages/"):
		if ext != ".json" {
			return ErrSitePageSourceInvalid
		}
	case strings.HasPrefix(file, "src/pages/"):
		if !sitePageSourceExts[ext] {
			return ErrSitePageSourceInvalid
		}
	default:
		return ErrSitePageSourceInvalid
	}
	// path.Clean is a second net over the segment walk: a file that normalizes
	// to anything but itself has no business reaching the script.
	if path.Clean(file) != file {
		return ErrSitePageSourceInvalid
	}
	return nil
}

// Validate checks the source write before the script touches the workspace:
// a known page file, a non-empty body within the byte cap, and — for a
// 'pages' collection entry — a JSON object, because that file is data the
// content pipeline reads back.
func (in SitePageSourceInput) Validate() error {
	if err := ValidateSitePageSourceFile(in.File); err != nil {
		return err
	}
	if strings.TrimSpace(in.Content) == "" {
		return ErrSitePageSourceInvalid
	}
	if len(in.Content) > MaxSitePageSourceBytes {
		return ErrSitePageSourceTooLarge
	}
	if strings.HasPrefix(in.File, "src/content/pages/") {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal([]byte(in.Content), &obj); err != nil || obj == nil {
			return ErrSitePageSourceInvalid
		}
	}
	return nil
}

// SitePageDeleteInput names the page to remove. It is the workspace path the
// inventory reported — a 'pages' collection entry or a custom file under
// src/pages — so the delete addresses exactly the row the studio shows instead
// of re-deriving a path from a route the site may answer twice.
type SitePageDeleteInput struct {
	File string
}

// CleanFile trims the path the way the source write trims its own; the shape is
// checked by Validate, not here.
func (in SitePageDeleteInput) CleanFile() string {
	return strings.TrimSpace(in.File)
}

// Validate refuses anything the source surface would not hand out either: an
// unsafe or unknown path shape, and the site's own home page — a site without a
// root has nothing left to open, and the studio cannot offer to walk a visitor
// into a 404.
func (in SitePageDeleteInput) Validate() error {
	file := in.CleanFile()
	if err := ValidateSitePageSourceFile(file); err != nil {
		return err
	}
	if IsSiteHomePageFile(file) {
		return ErrSitePageHomeProtected
	}
	return nil
}

// IsSiteHomePageFile reports whether a page file answers the site's root route.
// Two shapes do: the kit's root entry (home.json, or the index.json a hand-made
// workspace uses) and the top-level src/pages/index.* — a nested index answers
// its own folder, not the root, so it stays deletable. The inventory's own
// routeOfEntry and routeOf rules are what this follows.
func IsSiteHomePageFile(file string) bool {
	file = strings.TrimSpace(file)
	switch {
	case strings.HasPrefix(file, "src/content/pages/"):
		id := strings.TrimSuffix(strings.TrimPrefix(file, "src/content/pages/"), ".json")
		return id == "home" || id == "index"
	case strings.HasPrefix(file, "src/pages/"):
		rest := strings.TrimPrefix(file, "src/pages/")
		if strings.Contains(rest, "/") {
			return false
		}
		ext := path.Ext(rest)
		return sitePageSourceExts[strings.ToLower(ext)] &&
			strings.EqualFold(strings.TrimSuffix(rest, ext), "index")
	default:
		return false
	}
}

// SitePageDeletion is what one removed page leaves behind for the studio to
// report: which file went, what kind of page it was and the route that stopped
// answering. The json tags are the delete script's own.
type SitePageDeletion struct {
	File  string `json:"file"`
	Kind  string `json:"kind"`
	Route string `json:"route"`
}

// Page errors (slice 3).
var (
	// ErrSitePageRouteInvalid refuses a route that is not a relative path of
	// bare lowercase segments: traversal, doubled slashes, spaces or anything
	// a URL or the file system would misread.
	ErrSitePageRouteInvalid = errors.New("site page route must be 1-120 characters of lowercase segments")
	// ErrSitePageExists refuses a page at a route the workspace already
	// answers — overwriting a page is not what this write does.
	ErrSitePageExists = errors.New("the site already has a page at this route")
	// ErrSitePageMissing refuses a chrome write for a page the workspace does
	// not have — the studio refreshes its inventory instead of writing an
	// orphan entry.
	ErrSitePageMissing = errors.New("the site has no page at this route")
	// ErrSitePageInvalid rejects a title, description or template the page
	// could not carry.
	ErrSitePageInvalid = errors.New("site page is invalid")
	// ErrSitePageSourceNotFound refuses a source read or write for a page file
	// the workspace does not have.
	ErrSitePageSourceNotFound = errors.New("the site has no page file at this path")
	// ErrSitePageSourceInvalid rejects a page source path or body the write
	// could not carry — an unsafe path, an unsupported extension, an empty body
	// or an entry that is not a JSON object.
	ErrSitePageSourceInvalid = errors.New("site page source is invalid")
	// ErrSitePageSourceTooLarge refuses a page source past the byte cap.
	ErrSitePageSourceTooLarge = errors.New("site page source is too large")
	// ErrSitePageSourceKit refuses to hand the kit's own generated markup to
	// the code editor: the kit re-applies it from its templates, so an edit
	// there would be overwritten; and a created page must not claim to be kit
	// output it is not.
	ErrSitePageSourceKit = errors.New("the kit's own page files are not editable here")
	// ErrSitePageHomeProtected refuses to delete the page answering the site's
	// root route: a site without a home has nothing left to open, so the danger
	// zone names the route instead of offering the action.
	ErrSitePageHomeProtected = errors.New("the site's home page cannot be deleted")
)
