package sitedom

// Site branding, themes and favicon (migration 000144): the per-site identity
// the branding panel edits. The site row is the source of truth — the workspace
// copy (public/paca-brand.css, public/paca-theme.js, the favicon file, the
// head injection in src/**) is what brand.mjs writes from it, the same posture
// as the language set (000140): a ready site applies the change in the same
// call, an unready one waits for the provisioner.

import (
	"errors"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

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
	// Fonts is the site's typography set — the three slot choices plus the
	// families the site has collected (uploads and Google imports). The zero
	// value leaves the starter's own fonts in play, like an empty color.
	Fonts SiteFonts `json:"fonts,omitempty"`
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

// SiteFaviconResult is the favicon write's answer — the same three-half story
// the branding save tells: the row and object storage always carry the change,
// while Applied reports whether the workspace copy followed in the same call,
// with Reason naming why not and Detail carrying the failure when a workspace
// pass failed ('workspace-failed').
type SiteFaviconResult struct {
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
	// ErrSiteFontInvalid rejects a font operation the product refuses: a
	// non-font extension, a bad signature, an unsafe name, a slot value that
	// names no known family.
	ErrSiteFontInvalid = errors.New("site font content is invalid")
	// ErrSiteFontTooLarge caps one font file (the check runs before the bytes
	// travel into object storage).
	ErrSiteFontTooLarge = errors.New("site font is too large")
	// ErrSiteFontLimit caps what a site may collect: families per site,
	// files per family, bytes per site.
	ErrSiteFontLimit = errors.New("site font limit reached")
	// ErrSiteFontNotFound guards deletes against a family the site does not
	// have.
	ErrSiteFontNotFound = errors.New("site font family not found")
	// ErrSiteFontSearchFailed reports the open-font catalog being
	// unreachable or unparseable — a network fact the panel shows, never a
	// silent empty list.
	ErrSiteFontSearchFailed = errors.New("site font search failed")
)

// -------------------------------------------------------------------------
// Site fonts (the branding panel's typography section)
// -------------------------------------------------------------------------
//
// The model follows the favicon's: the row (the branding JSONB) is the source
// of truth, the canonical bytes live in object storage under
// 'sites/<siteID>/fonts/', and brand.mjs regenerates the workspace copy
// (public/fonts/ plus the @font-face block of paca-brand.css) from them on
// every apply. No migration — the set rides inside the branding column
// 000144 already made JSONB.

// Font slot values come in two shapes: "std:<id>" names one of the built-in
// stacks below (no files, the visitor's own system renders them), a bare UUID
// names one of the site's collected families. An empty slot leaves the
// starter's font in play, the same real state an empty color has.
const (
	// FontStdPrefix marks a slot value that names a built-in stack.
	FontStdPrefix = "std:"
	// FontSourceUpload / FontSourceGoogle say how a family got into the
	// site's collection — the panel shows it as a badge, the delete path
	// needs nothing beyond the family id.
	FontSourceUpload = "upload"
	FontSourceGoogle = "google"
)

// SiteFonts is the typography set: which family each of the three roles uses
// plus the families the site collected. The roles ARE the answer to "where
// does each font belong": body text, headings, and code.
type SiteFonts struct {
	// Body drives the page text (the stylesheet's body rule).
	Body string `json:"body,omitempty"`
	// Headings drives h1–h6.
	Headings string `json:"headings,omitempty"`
	// Mono drives code/pre/kbd/samp.
	Mono string `json:"mono,omitempty"`
	// Families are the uploaded and imported font families.
	Families []FontFamily `json:"families,omitempty"`
}

// FontFamily is one collected family: a CSS-safe display name, where it came
// from, and the face files that make it up.
type FontFamily struct {
	ID     uuid.UUID  `json:"id"`
	Name   string     `json:"name"`
	Source string     `json:"source"`
	Files  []FontFile `json:"files,omitempty"`
}

// FontFile is one stored face. Key is the object-storage key (never sent to
// the web), Name is the file brand.mjs writes under public/fonts/, Weight and
// Style fill the @font-face declaration.
type FontFile struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	MIME   string `json:"mime,omitempty"`
	Size   int64  `json:"size,omitempty"`
	Weight int    `json:"weight"`
	Style  string `json:"style"`
	// Ranges is the @font-face unicode-range passthrough (Google imports
	// ship one file per script subset; without the range the last declaration
	// would win). Empty means the face covers everything.
	Ranges string `json:"ranges,omitempty"`
}

// StdFontStack is one built-in typography choice — a pure CSS stack, so the
// site downloads nothing and the visitor's own system renders it.
type StdFontStack struct {
	ID    string `json:"id"`
	Stack string `json:"stack"`
}

// StdFontStacks is the catalog the slot selects render from — Go is its only
// source of truth; the web reads it through the branding endpoint.
var StdFontStacks = []StdFontStack{
	{"system", `ui-sans-serif, system-ui, -apple-system, "Segoe UI", Roboto, "Helvetica Neue", Arial, sans-serif`},
	{"arial", `Arial, "Helvetica Neue", Helvetica, sans-serif`},
	{"georgia", `Georgia, Cambria, "Times New Roman", Times, serif`},
	{"times", `"Times New Roman", Times, Georgia, serif`},
	{"courier", `"Courier New", Courier, "Nimbus Mono PS", monospace`},
	{"mono", `ui-monospace, SFMono-Regular, Menlo, Consolas, "Liberation Mono", monospace`},
}

// StdFontStackByID resolves a built-in stack by its id.
func StdFontStackByID(id string) (StdFontStack, bool) {
	for _, s := range StdFontStacks {
		if s.ID == id {
			return s, true
		}
	}
	return StdFontStack{}, false
}

// The ceilings the font operations enforce before a byte reaches storage.
const (
	// MaxSiteFontBytes caps one font file.
	MaxSiteFontBytes = 4 << 20
	// MaxSiteFontFamilies caps how many families a site collects.
	MaxSiteFontFamilies = 8
	// MaxSiteFontFamilyFiles caps the faces inside one family.
	MaxSiteFontFamilyFiles = 24
	// MaxSiteFontsTotalBytes caps the whole collection's stored bytes.
	MaxSiteFontsTotalBytes = 32 << 20
	// MaxSiteFontSearchResults caps one catalog answer.
	MaxSiteFontSearchResults = 30
	// MaxSiteFontWeights caps the weights one Google import asks for.
	MaxSiteFontWeights = 9
)

// FontExtensions is the stored-file whitelist, each with the MIME its object
// is kept under (and the @font-face format() hint brand.mjs emits).
var FontExtensions = map[string]string{
	".woff2": "font/woff2",
	".woff":  "font/woff",
	".ttf":   "font/ttf",
	".otf":   "font/otf",
}

// IsFontExt reports whether an extension (lowercase, leading dot) is a
// stored font shape.
func IsFontExt(ext string) bool {
	_, ok := FontExtensions[strings.ToLower(ext)]
	return ok
}

// fontNamePattern is a family display name: CSS-safe without quoting games —
// letters, digits, spaces, hyphens and underscores only.
var fontNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _.-]{0,63}$`)

// fontFileNamePattern is a public/fonts/ file name the service itself
// produced: lowercase, slug-shaped, ending in a font extension, and never a
// traversal or a dotfile.
var fontFileNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,95}$`)

// HasFonts reports whether any slot was chosen — the stylesheet's font section
// (and the file staging) is only needed when there is one.
func (f SiteFonts) HasFonts() bool {
	return f.Body != "" || f.Headings != "" || f.Mono != ""
}

// StdID extracts the built-in stack id from a "std:<id>" slot value.
func StdID(slot string) (string, bool) {
	if !strings.HasPrefix(slot, FontStdPrefix) {
		return "", false
	}
	return strings.TrimPrefix(slot, FontStdPrefix), true
}

// FamilyByID finds a collected family by its UUID string (the bare shape a
// slot value carries).
func (f SiteFonts) FamilyByID(id string) (*FontFamily, bool) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return nil, false
	}
	for i := range f.Families {
		if f.Families[i].ID == parsed {
			return &f.Families[i], true
		}
	}
	return nil, false
}

// Validate checks the whole set the way the save path needs it checked before
// the row is written: slots resolve, names are CSS-safe, limits hold. The
// uploaded-bytes checks (signatures, sizes) live with the upload itself.
func (f SiteFonts) Validate() error {
	if len(f.Families) > MaxSiteFontFamilies {
		return ErrSiteFontLimit
	}
	var total int64
	for i := range f.Families {
		fam := &f.Families[i]
		if fam.ID == uuid.Nil {
			return ErrSiteFontInvalid
		}
		if !fontNamePattern.MatchString(fam.Name) {
			return ErrSiteFontInvalid
		}
		if fam.Source != FontSourceUpload && fam.Source != FontSourceGoogle {
			return ErrSiteFontInvalid
		}
		if len(fam.Files) == 0 || len(fam.Files) > MaxSiteFontFamilyFiles {
			return ErrSiteFontInvalid
		}
		for j := range fam.Files {
			file := &fam.Files[j]
			if file.Key == "" || !fontFileNamePattern.MatchString(file.Name) || !IsFontExt(fontFileExt(file.Name)) {
				return ErrSiteFontInvalid
			}
			if file.Weight < 100 || file.Weight > 950 || file.Weight%50 != 0 {
				return ErrSiteFontInvalid
			}
			if file.Style != "normal" && file.Style != "italic" {
				return ErrSiteFontInvalid
			}
			total += file.Size
		}
	}
	if total > MaxSiteFontsTotalBytes {
		return ErrSiteFontLimit
	}
	for _, slot := range []string{f.Body, f.Headings, f.Mono} {
		if err := f.validateSlot(slot); err != nil {
			return err
		}
	}
	return nil
}

func (f SiteFonts) validateSlot(slot string) error {
	if slot == "" {
		return nil
	}
	if id, ok := StdID(slot); ok {
		if _, found := StdFontStackByID(id); !found {
			return ErrSiteFontInvalid
		}
		return nil
	}
	if _, found := f.FamilyByID(slot); !found {
		return ErrSiteFontInvalid
	}
	return nil
}

// fontFileExt is the lowercase extension of a stored font file name.
func fontFileExt(name string) string {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return strings.ToLower(name[i:])
	}
	return ""
}

// UploadSiteFontsInput carries a font-package upload: each file is either one
// font (.woff2/.woff/.ttf/.otf) or a .zip archive of them, base64-encoded.
// The service enforces the size caps and the signature checks before any
// byte travels into object storage.
type UploadSiteFontsInput struct {
	Files []SiteFontUploadFile
}

// SiteFontUploadFile is one uploaded payload: the user-visible name (it seeds
// the family name) and the base64 content.
type SiteFontUploadFile struct {
	Name       string
	ContentB64 string
}

// AddGoogleFontInput asks the service to import one open-licensed family from
// the Google Fonts catalog: the family's catalog name, the weights to keep
// and whether to include the italics.
type AddGoogleFontInput struct {
	Family        string
	Weights       []int
	IncludeItalic bool
}

// FontSearchItem is one catalog hit in the open-font search — the panel
// shows family, category and a "supports Cyrillic" chip from Subsets.
type FontSearchItem struct {
	Family   string   `json:"family"`
	Category string   `json:"category"`
	Subsets  []string `json:"subsets,omitempty"`
}
