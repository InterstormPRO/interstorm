package sitedom

// Pages (slice 3): the site's route inventory and one new page's write. Unlike
// the named forms there is nothing to persist — the inventory is a live dump of
// src/pages run inside the site's environment, so a page created by hand, by an
// agent or by the panel all appear without a row to keep in sync. The only
// write is a new file, and the route is its address: the same URL-safe
// alphabet the site's slug follows, one segment per folder.

import (
	"errors"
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

// The kinds the inventory reports: a route with a parameter segment is
// dynamic, a file that pulls the content collections is collection, the rest
// are static.
const (
	PageKindDynamic    = "dynamic"
	PageKindCollection = "collection"
	PageKindStatic     = "static"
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
)

// sitePageRouteSegmentPattern is one route segment's shape: a bare lowercase
// word, dashes allowed — the same URL-safe alphabet the site's own slug
// follows, because the segment names a folder under src/pages.
var sitePageRouteSegmentPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// SitePage is one inventoried route: where it lives, what it is and what it
// says about itself. The json tags are the inventory script's own, so the
// dump decodes straight into it.
type SitePage struct {
	// Route is the site-relative path the page answers at ('/', '/about',
	// '/blog/:slug', '/*' for a catch-all).
	Route string `json:"route"`
	// File is the workspace path (src/pages/about.astro).
	File string `json:"file"`
	// Kind is one of the PageKind* constants.
	Kind string `json:"kind"`
	// Locale is the route's first segment when it names one of the site's
	// languages, empty otherwise.
	Locale string `json:"locale"`
	// Title and Description are what the page declares about itself — from
	// the frontmatter or a literal tag, empty when it declares none.
	Title       string `json:"title"`
	Description string `json:"description"`
	// UpdatedAt is the file's last change, ISO 8601; Size is its bytes.
	UpdatedAt string `json:"updatedAt"`
	Size      int64  `json:"size"`
}

// SitePageInput is the payload for one new page. The route becomes the file
// path under src/pages, so it is validated like one; the template decides
// which kit components the page starts with; AddToMenu appends the page to the
// site settings' menu when the settings exist.
type SitePageInput struct {
	Route       string
	Title       string
	Description string
	Template    string
	AddToMenu   bool
}

// CleanRoute normalizes the payload's route to the shape the file path
// follows: no surrounding slashes, no surrounding whitespace.
func (in SitePageInput) CleanRoute() string {
	return strings.Trim(strings.TrimSpace(in.Route), "/")
}

// Validate checks the create payload. The route is the strictest part: it is
// a file path inside the workspace, so traversal and anything the file system
// or a URL would misread are refused before the write.
func (in SitePageInput) Validate() error {
	route := in.CleanRoute()
	if route == "" || utf8.RuneCountInString(route) > MaxSitePageRouteLength {
		return ErrSitePageRouteInvalid
	}
	if strings.Contains(route, "..") || strings.Contains(route, "//") {
		return ErrSitePageRouteInvalid
	}
	for _, seg := range strings.Split(route, "/") {
		if !sitePageRouteSegmentPattern.MatchString(seg) {
			return ErrSitePageRouteInvalid
		}
	}
	title := strings.TrimSpace(in.Title)
	if title == "" || utf8.RuneCountInString(title) > MaxSitePageTitleLength {
		return ErrSitePageInvalid
	}
	if utf8.RuneCountInString(strings.TrimSpace(in.Description)) > MaxSitePageDescriptionLength {
		return ErrSitePageInvalid
	}
	switch strings.TrimSpace(in.Template) {
	case "", PageTemplatePage, PageTemplateLanding, PageTemplateContacts:
	default:
		return ErrSitePageInvalid
	}
	return nil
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
	// ErrSitePageInvalid rejects a title, description or template the page
	// could not carry.
	ErrSitePageInvalid = errors.New("site page is invalid")
)
