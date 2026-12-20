package sitesvc

// Site fonts — the typography half of the branding panel. The model follows
// the favicon's one-for-one (see branding.go): the branding JSONB is the
// source of truth, the canonical bytes live in object storage under
// 'sites/<siteID>/fonts/', and the workspace copy (public/fonts/ plus the
// @font-face block of paca-brand.css) is what brand.mjs regenerates on every
// apply. Two ways a family enters a collection: the user uploads a package
// (a .zip of face files or single files), or the panel searches the open-font
// catalog (Google Fonts, OFL-licensed) and imports chosen weights — latin and
// cyrillic subsets — as stored files.

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
)

const (
	// maxFontZipEntries caps the entries one uploaded archive may hold —
	// well past any real font package, firmly below a zip bomb.
	maxFontZipEntries = 200
	// fontCatalogURL is the Google Fonts metadata dump — no API key, the
	// same list the fonts.google.com search runs on.
	fontCatalogURL = "https://fonts.google.com/metadata/fonts"
	// fontCSS2URL is the Google Fonts css2 API; with a browser User-Agent
	// it answers @font-face blocks pointing at woff2 files on gstatic.
	fontCSS2URL = "https://fonts.googleapis.com/css2"
	// fontCatalogTTL is how long the in-process catalog cache stays fresh.
	// The list changes a few times a week; a day is plenty.
	fontCatalogTTL = 24 * time.Hour
	// fontUserAgent asks css2 for the woff2 shape instead of legacy ttf.
	fontUserAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
	// fontHostGoogleStatic pins the face downloads: the URLs come from an
	// external (css2) response, so they are only fetched when they point at
	// Google's own font host.
	fontHostGoogleStatic = "fonts.gstatic.com"
	// fontFetchTimeout bounds one catalog/css2/download round trip.
	fontFetchTimeout = 30 * time.Second
)

// -------------------------------------------------------------------------
// Parsing uploaded packages
// -------------------------------------------------------------------------

// parsedFontFace is one face file out of an upload: the raw bytes with the
// family/weight/style the file's name announces.
type parsedFontFace struct {
	Family string
	Weight int
	Style  string
	Ext    string
	Bytes  []byte
}

// fontWeightTokens maps the name tokens font packages use to CSS weights.
// Compared on lowercased, non-alphanumeric-stripped fragments.
var fontWeightTokens = []struct {
	token  string
	weight int
}{
	{"extralight", 200}, {"ultralight", 200}, {"thin", 100},
	{"semibold", 600}, {"demibold", 600},
	{"extrabold", 800}, {"ultrabold", 800}, {"black", 900}, {"heavy", 900},
	{"light", 300}, {"medium", 500}, {"bold", 700}, {"regular", 400}, {"roman", 400},
}

// fontItalicTokens mark the italic style in a file name.
var fontItalicTokens = []string{"italic", "oblique"}

// fontWeightOf resolves one cleaned name fragment to a CSS weight: the token
// table first ("bold", "semibold"), then a three-digit numeric weight (400,
// 450) inside the band the @font-face declaration accepts.
func fontWeightOf(clean string) (int, bool) {
	if clean == "" {
		return 0, false
	}
	for _, w := range fontWeightTokens {
		if clean == w.token {
			return w.weight, true
		}
	}
	if len(clean) == 3 {
		if n, err := strconv.Atoi(clean); err == nil && n >= 100 && n <= 950 && n%50 == 0 {
			return n, true
		}
	}
	return 0, false
}

// parseFontFaceName reads the family name and the face out of a font file's
// name ("MyFont-BoldItalic" → family "MyFont", 700/italic). The weight table
// is ordered so the compound tokens win over their parts ("extralight" before
// "light"); a bare numeric token (400, 700) is honoured too, and a weight
// fused with an italic suffix ("BoldItalic", "400italic") sets both at once so
// the italic face stays inside the same family.
func parseFontFaceName(base string) (family string, weight int, style string) {
	weight, style = 400, "normal"
	parts := regexp.MustCompile(`[-_ +]+`).Split(base, -1)
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		lower := strings.ToLower(p)
		clean := regexp.MustCompile(`[^a-z0-9]`).ReplaceAllString(lower, "")
		if clean == "" {
			continue
		}
		matched := false
		for _, it := range fontItalicTokens {
			if clean == it {
				style = "italic"
				matched = true
				break
			}
		}
		if !matched {
			// "BoldItalic" / "SemiBoldOblique": the face token plus a suffix.
			for _, it := range fontItalicTokens {
				if len(clean) <= len(it) || !strings.HasSuffix(clean, it) {
					continue
				}
				if w, ok := fontWeightOf(clean[:len(clean)-len(it)]); ok {
					weight, style, matched = w, "italic", true
				}
				break
			}
		}
		if !matched {
			if w, ok := fontWeightOf(clean); ok {
				weight, matched = w, true
			}
		}
		if !matched {
			kept = append(kept, p)
		}
	}
	family = strings.Join(kept, " ")
	family = regexp.MustCompile(`\s+`).ReplaceAllString(family, " ")
	return family, weight, style
}

// sanitizeFontName normalises a family name to the CSS-safe shape the domain
// validates: single spaces, trimmed, at most 64 characters, only letters,
// digits, spaces, dots, hyphens and underscores. An empty result gets the
// fallback name — a file called "!!!.ttf" still yields a usable family.
func sanitizeFontName(raw, fallback string) string {
	name := regexp.MustCompile(`[^\p{L}\p{N} ._-]+`).ReplaceAllString(strings.TrimSpace(raw), " ")
	name = regexp.MustCompile(`\s+`).ReplaceAllString(name, " ")
	if len(name) > 64 {
		name = strings.TrimSpace(name[:64])
	}
	if name == "" {
		name = fallback
	}
	// The domain's stricter ASCII shape decides what survives as a family
	// display name; exotic scripts fall back too rather than rejecting the
	// whole upload.
	if !fontNameCSSPattern.MatchString(name) {
		name = fallback
	}
	return name
}

// fontNameCSSPattern mirrors the domain's fontNamePattern (kept here so the
// service can pre-normalise before calling the shared validator).
var fontNameCSSPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _.-]{0,63}$`)

// fontSignatureOK checks the bytes really are the font shape their extension
// claims — the product stores no arbitrary blob under a font name.
func fontSignatureOK(ext string, data []byte) bool {
	head := data
	if len(head) > 8 {
		head = head[:8]
	}
	switch ext {
	case ".woff2":
		return len(head) >= 4 && string(head[:4]) == "wOF2"
	case ".woff":
		return len(head) >= 4 && string(head[:4]) == "wOFF"
	case ".ttf":
		return len(head) >= 4 && (string(head[:4]) == "\x00\x01\x00\x00" || string(head[:4]) == "true")
	case ".otf":
		return len(head) >= 4 && (string(head[:4]) == "OTTO" || string(head[:4]) == "ttcf")
	}
	return false
}

// ExtractFontFaces turns one uploaded payload (a font file or a .zip of them)
// into faces. Every rejection is ErrSiteFontInvalid / TooLarge / Limit — the
// same errors the presenter maps.
func extractFontFaces(name string, data []byte) ([]parsedFontFace, error) {
	if len(data) == 0 {
		return nil, sitedom.ErrSiteFontInvalid
	}
	if strings.EqualFold(path.Ext(name), ".zip") {
		return extractFontFacesFromZip(name, data)
	}
	ext := strings.ToLower(path.Ext(name))
	if !sitedom.IsFontExt(ext) {
		return nil, sitedom.ErrSiteFontInvalid
	}
	if len(data) > sitedom.MaxSiteFontBytes {
		return nil, sitedom.ErrSiteFontTooLarge
	}
	if !fontSignatureOK(ext, data) {
		return nil, sitedom.ErrSiteFontInvalid
	}
	base := strings.TrimSuffix(path.Base(name), path.Ext(name))
	family, weight, style := parseFontFaceName(base)
	return []parsedFontFace{{
		Family: sanitizeFontName(family, "Font"),
		Weight: weight, Style: style, Ext: ext, Bytes: data,
	}}, nil
}

// extractFontFacesFromZip walks an archive: directories and non-font entries
// are skipped, the zip-bomb gates run before any entry is decompressed, and a
// family name comes from the entry's top folder when it has one (the shape
// font packages ship in: Inter/Inter-Bold.ttf), else from the file name.
func extractFontFacesFromZip(zipName string, data []byte) ([]parsedFontFace, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("%w: unreadable archive: %v", sitedom.ErrSiteFontInvalid, err)
	}
	if len(zr.File) > maxFontZipEntries {
		return nil, fmt.Errorf("%w: archive holds too many entries", sitedom.ErrSiteFontInvalid)
	}
	var total uint64
	for _, f := range zr.File {
		total += f.UncompressedSize64
	}
	if total > sitedom.MaxSiteFontsTotalBytes {
		return nil, sitedom.ErrSiteFontTooLarge
	}
	var out []parsedFontFace
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		clean := path.Clean(strings.ReplaceAll(f.Name, "\\", "/"))
		if strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
			continue // traversal inside the archive: skipped, not stored
		}
		ext := strings.ToLower(path.Ext(clean))
		if !sitedom.IsFontExt(ext) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("%w: open archive entry: %v", sitedom.ErrSiteFontInvalid, err)
		}
		content, err := io.ReadAll(io.LimitReader(rc, sitedom.MaxSiteFontBytes+1))
		_ = rc.Close()
		if err != nil {
			return nil, fmt.Errorf("%w: read archive entry: %v", sitedom.ErrSiteFontInvalid, err)
		}
		if len(content) > sitedom.MaxSiteFontBytes {
			return nil, sitedom.ErrSiteFontTooLarge
		}
		if !fontSignatureOK(ext, content) {
			continue // a mislabelled entry is skipped, the rest of the pack ships
		}
		dir, baseName := path.Split(clean)
		base := strings.TrimSuffix(baseName, path.Ext(baseName))
		fam, weight, style := parseFontFaceName(base)
		// A package's top folder is the family name when it means something
		// ("Inter/Inter-Bold.ttf"); generic folders ("fonts", "static",
		// "web") do not name a family, the file base does.
		if dir != "" {
			parts := strings.Split(strings.Trim(dir, "/"), "/")
			top := parts[len(parts)-1]
			if top != "" {
				switch strings.ToLower(top) {
				case "fonts", "static", "web", "otf", "ttf", "woff", "woff2":
				default:
					fam = top
				}
			}
		}
		fallback := sanitizeFontName(strings.TrimSuffix(path.Base(zipName), path.Ext(zipName)), "Font")
		out = append(out, parsedFontFace{
			Family: sanitizeFontName(fam, fallback),
			Weight: weight, Style: style, Ext: ext, Bytes: content,
		})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: the archive carries no font files", sitedom.ErrSiteFontInvalid)
	}
	return out, nil
}

// -------------------------------------------------------------------------
// The upload path
// -------------------------------------------------------------------------

// UploadSiteFonts stores a font package: every payload is decoded, split into
// faces, checked against the caps, written under the site's fonts prefix and
// merged into the branding set by family name. Like the favicon write, the
// row lands first and the workspace pass is best effort.
func (s *Service) UploadSiteFonts(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.UploadSiteFontsInput) (*sitedom.Site, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	if len(in.Files) == 0 {
		return nil, sitedom.ErrSiteFontInvalid
	}
	if s.files == nil || s.objectBucket == "" {
		return nil, sitedom.ErrSiteStorageUnavailable
	}
	var faces []parsedFontFace
	for _, f := range in.Files {
		content, err := base64.StdEncoding.DecodeString(f.ContentB64)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", sitedom.ErrSiteFontInvalid, err)
		}
		parsed, err := extractFontFaces(strings.TrimSpace(f.Name), content)
		if err != nil {
			return nil, err
		}
		faces = append(faces, parsed...)
	}
	if len(faces) == 0 {
		return nil, sitedom.ErrSiteFontInvalid
	}

	fonts := site.Branding.Fonts
	byName := map[string]int{}
	for i, fam := range fonts.Families {
		byName[strings.ToLower(fam.Name)] = i
	}
	var storedBytes int64
	for _, fam := range fonts.Families {
		for _, file := range fam.Files {
			storedBytes += file.Size
		}
	}
	var newKeys []string
	rollback := func() {
		for _, k := range newKeys {
			_ = s.files.DeleteObject(ctx, s.objectBucket, k)
		}
	}

	// The caps count what the row will hold AFTER the merge, so they are
	// checked face by face while the objects are written.
	for _, face := range faces {
		if storedBytes+int64(len(face.Bytes)) > sitedom.MaxSiteFontsTotalBytes {
			rollback()
			return nil, sitedom.ErrSiteFontLimit
		}
		key := fmt.Sprintf("sites/%s/fonts/%s%s", siteID, uuid.NewString(), face.Ext)
		if err := s.files.PutObject(ctx, s.objectBucket, key, sitedom.FontExtensions[face.Ext], face.Bytes); err != nil {
			rollback()
			return nil, fmt.Errorf("site fonts: store object: %w", err)
		}
		newKeys = append(newKeys, key)
		storedBytes += int64(len(face.Bytes))

		file := sitedom.FontFile{
			Key:    key,
			Name:   fontStoredName(face.Family, face.Ext),
			MIME:   sitedom.FontExtensions[face.Ext],
			Size:   int64(len(face.Bytes)),
			Weight: face.Weight,
			Style:  face.Style,
		}
		if idx, ok := byName[strings.ToLower(face.Family)]; ok {
			if len(fonts.Families[idx].Files) >= sitedom.MaxSiteFontFamilyFiles {
				rollback()
				return nil, sitedom.ErrSiteFontLimit
			}
			fonts.Families[idx].Files = append(fonts.Families[idx].Files, file)
			continue
		}
		if len(fonts.Families) >= sitedom.MaxSiteFontFamilies {
			rollback()
			return nil, sitedom.ErrSiteFontLimit
		}
		fonts.Families = append(fonts.Families, sitedom.FontFamily{
			ID: uuid.New(), Name: face.Family, Source: sitedom.FontSourceUpload, Files: []sitedom.FontFile{file},
		})
		byName[strings.ToLower(face.Family)] = len(fonts.Families) - 1
	}
	fonts = mergeSameNameFamilies(fonts)
	if err := fonts.Validate(); err != nil {
		rollback()
		return nil, err
	}
	site.Branding.Fonts = fonts
	site.UpdatedAt = s.now()
	if err := s.repo.UpdateSite(ctx, site); err != nil {
		rollback()
		return nil, err
	}
	s.record(ctx, site, events.TopicSiteUpdated)
	s.applyBrandingQuiet(ctx, projectID, siteID, site)
	return site, nil
}

// mergeSameNameFamilies folds families that ended up sharing a name (an
// upload parsed "Inter" twice in one package, a pre-existing near-collision)
// into one entry, so the panel and the slot selects see one "Inter".
func mergeSameNameFamilies(fonts sitedom.SiteFonts) sitedom.SiteFonts {
	seen := map[string]int{}
	var out []sitedom.FontFamily
	for _, fam := range fonts.Families {
		k := strings.ToLower(fam.Name)
		if i, ok := seen[k]; ok {
			out[i].Files = append(out[i].Files, fam.Files...)
			continue
		}
		seen[k] = len(out)
		out = append(out, fam)
	}
	fonts.Families = out
	return fonts
}

// fontStoredName is the public/fonts/ file name for one stored face: a 'paca-'
// marker, a lowercase family slug and a short unique suffix — so brand.mjs can
// clean its own files (the marker is the ownership flag), two similar families
// never collide, and the name stays free of user-controlled text.
func fontStoredName(family, ext string) string {
	slug := strings.ToLower(regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(family, "-"))
	slug = strings.Trim(slug, "-")
	if slug == "" {
		slug = "font"
	}
	if len(slug) > 34 {
		slug = strings.Trim(slug[:34], "-")
	}
	return "paca-" + slug + "-" + uuid.NewString()[:8] + ext
}

// -------------------------------------------------------------------------
// The open-font catalog (Google Fonts)
// -------------------------------------------------------------------------

// catalogFamily is one entry of the metadata dump — only the fields the
// panel's search result shows.
type catalogFamily struct {
	Family   string   `json:"family"`
	Category string   `json:"category"`
	Subsets  []string `json:"subsets"`
}

// catalogCache keeps the fetched list for fontCatalogTTL across requests; a
// deployment searches the same global catalog, and the dump is a couple of
// megabytes the panel should not pay per keystroke.
var catalogCache struct {
	mu       sync.Mutex
	at       time.Time
	families []catalogFamily
}

// SearchSiteFonts answers the panel's open-font search from the cached
// catalog: prefix matches first, then substring matches, capped at the
// result limit. An empty query lists the catalog's head.
func (s *Service) SearchSiteFonts(ctx context.Context, query string) ([]sitedom.FontSearchItem, error) {
	catalog, err := s.loadFontCatalog(ctx)
	if err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(query))
	var prefix, inside []sitedom.FontSearchItem
	for _, f := range catalog {
		if f.Family == "" || !fontNameCSSPattern.MatchString(sanitizeFontName(f.Family, "")) {
			continue
		}
		item := sitedom.FontSearchItem{Family: f.Family, Category: f.Category, Subsets: f.Subsets}
		if q == "" {
			prefix = append(prefix, item)
		} else if strings.HasPrefix(strings.ToLower(f.Family), q) {
			prefix = append(prefix, item)
		} else if strings.Contains(strings.ToLower(f.Family), q) {
			inside = append(inside, item)
		}
		if len(prefix)+len(inside) >= sitedom.MaxSiteFontSearchResults*2 {
			break
		}
	}
	items := append(prefix, inside...)
	if len(items) > sitedom.MaxSiteFontSearchResults {
		items = items[:sitedom.MaxSiteFontSearchResults]
	}
	return items, nil
}

// loadFontCatalog reads the metadata dump through the import's outbound
// client, serving the in-process cache while it is fresh.
func (s *Service) loadFontCatalog(ctx context.Context) ([]catalogFamily, error) {
	catalogCache.mu.Lock()
	defer catalogCache.mu.Unlock()
	if time.Since(catalogCache.at) < fontCatalogTTL && catalogCache.families != nil {
		return catalogCache.families, nil
	}
	ctx, cancel := context.WithTimeout(ctx, fontFetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fontCatalogURL, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", sitedom.ErrSiteFontSearchFailed, err)
	}
	resp, err := s.importHTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: catalog: %v", sitedom.ErrSiteFontSearchFailed, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("%w: catalog answered %d", sitedom.ErrSiteFontSearchFailed, resp.StatusCode)
	}
	// The dump is a few megabytes; the ceiling keeps a confused endpoint
	// from buffering unbounded.
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, fmt.Errorf("%w: read catalog: %v", sitedom.ErrSiteFontSearchFailed, err)
	}
	// The list the search needs is "familyMetadataList"; the dump wraps it
	// in axis and stroke catalogs the panel never shows.
	var doc struct {
		Families []catalogFamily `json:"familyMetadataList"`
	}
	if err := json.Unmarshal(body, &doc); err != nil || len(doc.Families) == 0 {
		return nil, fmt.Errorf("%w: parse catalog", sitedom.ErrSiteFontSearchFailed)
	}
	catalogCache.at = time.Now()
	catalogCache.families = doc.Families
	return doc.Families, nil
}

// AddGoogleFont imports a chosen family: css2 is asked for the requested
// weights (plus italics when asked), the latin and cyrillic @font-face blocks
// are kept, their woff2 files downloaded and stored, and the family lands in
// the collection with source 'google'. Re-importing a google family replaces
// it; a name owned by an upload is refused.
func (s *Service) AddGoogleFont(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.AddGoogleFontInput) (*sitedom.Site, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	if s.files == nil || s.objectBucket == "" {
		return nil, sitedom.ErrSiteStorageUnavailable
	}
	family := sanitizeFontName(in.Family, "")
	if family == "" || family == "Font" {
		return nil, sitedom.ErrSiteFontInvalid
	}
	weights := in.Weights
	if len(weights) == 0 {
		weights = []int{400}
	}
	if len(weights) > sitedom.MaxSiteFontWeights {
		return nil, fmt.Errorf("%w: too many weights", sitedom.ErrSiteFontInvalid)
	}
	for _, w := range weights {
		if w < 100 || w > 900 || w%100 != 0 {
			return nil, fmt.Errorf("%w: weight %d", sitedom.ErrSiteFontInvalid, w)
		}
	}
	if existing, ok := findFontFamilyByName(site.Branding.Fonts, family); ok {
		if existing.Source != sitedom.FontSourceGoogle {
			return nil, fmt.Errorf("%w: the site already has an uploaded family named %q", sitedom.ErrSiteFontInvalid, family)
		}
	}

	fontsCSS, err := s.fetchGoogleFontCSS(ctx, family, weights, in.IncludeItalic)
	if err != nil {
		return nil, err
	}
	parsed := parseGoogleFontCSS(fontsCSS)
	if len(parsed) == 0 {
		return nil, fmt.Errorf("%w: no latin or cyrillic faces for %q", sitedom.ErrSiteFontSearchFailed, family)
	}
	if len(parsed) > sitedom.MaxSiteFontFamilyFiles {
		return nil, fmt.Errorf("%w: too many faces", sitedom.ErrSiteFontInvalid)
	}
	faces, err := s.downloadGoogleFaces(ctx, family, parsed)
	if err != nil {
		return nil, err
	}

	// Store the faces; replacing a google family drops its old objects.
	var newKeys []string
	rollback := func() {
		for _, k := range newKeys {
			_ = s.files.DeleteObject(ctx, s.objectBucket, k)
		}
	}
	newFamily := sitedom.FontFamily{ID: uuid.New(), Name: family, Source: sitedom.FontSourceGoogle}
	for _, face := range faces {
		if face.Size > sitedom.MaxSiteFontBytes {
			rollback()
			return nil, sitedom.ErrSiteFontTooLarge
		}
		key := fmt.Sprintf("sites/%s/fonts/%s%s", siteID, uuid.NewString(), face.Ext)
		if err := s.files.PutObject(ctx, s.objectBucket, key, sitedom.FontExtensions[face.Ext], face.Bytes); err != nil {
			rollback()
			return nil, fmt.Errorf("site fonts: store google face: %w", err)
		}
		newKeys = append(newKeys, key)
		newFamily.Files = append(newFamily.Files, sitedom.FontFile{
			Key: key, Name: fontStoredName(family, face.Ext), MIME: sitedom.FontExtensions[face.Ext],
			Size: int64(len(face.Bytes)), Weight: face.Weight, Style: face.Style, Ranges: face.Ranges,
		})
	}

	fonts := site.Branding.Fonts
	var droppedKeys []string
	replaced := false
	out := make([]sitedom.FontFamily, 0, len(fonts.Families)+1)
	for _, fam := range fonts.Families {
		if strings.EqualFold(fam.Name, family) {
			for _, file := range fam.Files {
				droppedKeys = append(droppedKeys, file.Key)
			}
			// Keep the old family's id when the slots point at it, so an
			// already-chosen slot survives a re-import.
			newFamily.ID = fam.ID
			replaced = true
			continue
		}
		out = append(out, fam)
	}
	if !replaced && len(out) >= sitedom.MaxSiteFontFamilies {
		rollback()
		return nil, sitedom.ErrSiteFontLimit
	}
	out = append(out, newFamily)
	fonts.Families = out
	if err := fonts.Validate(); err != nil {
		rollback()
		return nil, err
	}
	site.Branding.Fonts = fonts
	site.UpdatedAt = s.now()
	if err := s.repo.UpdateSite(ctx, site); err != nil {
		rollback()
		return nil, err
	}
	for _, k := range droppedKeys {
		_ = s.files.DeleteObject(ctx, s.objectBucket, k)
	}
	s.record(ctx, site, events.TopicSiteUpdated)
	s.applyBrandingQuiet(ctx, projectID, siteID, site)
	return site, nil
}

func findFontFamilyByName(fonts sitedom.SiteFonts, name string) (*sitedom.FontFamily, bool) {
	for i := range fonts.Families {
		if strings.EqualFold(fonts.Families[i].Name, name) {
			return &fonts.Families[i], true
		}
	}
	return nil, false
}

// fetchGoogleFontCSS asks css2 for the family's faces. The weights list must
// be sorted and deduplicated — the API rejects an unsorted axis tuple.
func (s *Service) fetchGoogleFontCSS(ctx context.Context, family string, weights []int, italic bool) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, fontFetchTimeout)
	defer cancel()
	sorted := append([]int(nil), weights...)
	sort.Ints(sorted)
	dedup := sorted[:0]
	for i, w := range sorted {
		if i == 0 || w != sorted[i-1] {
			dedup = append(dedup, w)
		}
	}
	var axes []string
	for _, w := range dedup {
		if italic {
			axes = append(axes, fmt.Sprintf("0,%d", w), fmt.Sprintf("1,%d", w))
		} else {
			axes = append(axes, fmt.Sprintf("%d", w))
		}
	}
	q := url.Values{}
	if italic {
		q.Set("family", fmt.Sprintf("%s:ital,wght@%s", strings.ReplaceAll(family, " ", "+"), strings.Join(axes, ";")))
	} else {
		q.Set("family", fmt.Sprintf("%s:wght@%s", strings.ReplaceAll(family, " ", "+"), strings.Join(axes, ";")))
	}
	q.Set("display", "swap")
	endpoint := fontCSS2URL + "?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", fmt.Errorf("%w: %v", sitedom.ErrSiteFontSearchFailed, err)
	}
	req.Header.Set("User-Agent", fontUserAgent)
	resp, err := s.importHTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: css2: %v", sitedom.ErrSiteFontSearchFailed, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("%w: css2 answered %d", sitedom.ErrSiteFontSearchFailed, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("%w: read css2: %v", sitedom.ErrSiteFontSearchFailed, err)
	}
	return string(body), nil
}

// googleFace is one downloaded woff2 with the face it declares. Until the
// download step swaps it, the Family field carries the face's URL.
type googleFace struct {
	Family string
	Weight int
	Style  string
	Ext    string
	Ranges string
	Bytes  []byte
	Size   int64
}

var (
	googleSubsetPattern = regexp.MustCompile(`/\*\s*([a-z0-9-]+)\s*\*/`)
	googleBlockPattern  = regexp.MustCompile(`(?s)@font-face\s*\{([^}]*)\}`)
	googleURLPattern    = regexp.MustCompile(`url\(([^)\s]+)`)
	googleWeightPattern = regexp.MustCompile(`font-weight:\s*(\d+)`)
	googleStylePattern  = regexp.MustCompile(`font-style:\s*(\w+)`)
	googleRangePattern  = regexp.MustCompile(`unicode-range:\s*([^;]+);`)
)

// parseGoogleFontCSS keeps the latin and cyrillic blocks of a css2 answer:
// the site's readers write both scripts, and shipping every subset the family
// has would pack megabytes of unused ranges into the workspace. Each returned
// face carries its download URL in the Family field until downloadGoogleFaces
// swaps it for the real family name.
func parseGoogleFontCSS(css string) []googleFace {
	var out []googleFace
	seen := map[string]bool{}
	cursor := 0
	subset := ""
	for _, loc := range googleBlockPattern.FindAllStringIndex(css, -1) {
		prefix := css[cursor:loc[0]]
		if subs := googleSubsetPattern.FindAllStringSubmatch(prefix, -1); len(subs) > 0 {
			subset = strings.ToLower(subs[len(subs)-1][1])
		}
		cursor = loc[1]
		if subset != "latin" && subset != "cyrillic" {
			continue
		}
		body := css[loc[0]:loc[1]]
		u := googleURLPattern.FindStringSubmatch(body)
		w := googleWeightPattern.FindStringSubmatch(body)
		if u == nil || w == nil {
			continue
		}
		faceURL := strings.Trim(u[1], "'\"")
		faceURL = strings.TrimPrefix(faceURL, "//")
		if !strings.HasPrefix(faceURL, "https://") && !strings.HasPrefix(faceURL, "http://") {
			faceURL = "https://" + faceURL
		}
		parsed, err := url.Parse(faceURL)
		if err != nil || parsed.Host != fontHostGoogleStatic {
			continue // css2 pointing anywhere else is not a face we download
		}
		ext := strings.ToLower(path.Ext(parsed.Path))
		if !sitedom.IsFontExt(ext) {
			continue
		}
		weight := 400
		_, _ = fmt.Sscanf(w[1], "%d", &weight)
		style := "normal"
		if st := googleStylePattern.FindStringSubmatch(body); st != nil && st[1] == "italic" {
			style = "italic"
		}
		ranges := ""
		if rg := googleRangePattern.FindStringSubmatch(body); rg != nil {
			ranges = strings.TrimSpace(rg[1])
		}
		// One file per (weight, style, subset) — the URL is the identity:
		// latin and cyrillic share weight/style but ship different files, and
		// it is the unicode-range passthrough that keeps both declarations
		// from overriding each other.
		if seen[faceURL] {
			continue
		}
		seen[faceURL] = true
		out = append(out, googleFace{Family: faceURL, Weight: weight, Style: style, Ext: ext, Ranges: ranges})
	}
	return out
}

// downloadGoogleFaces fetches every face's bytes (the Family field of the
// parse step carries its URL) and caps each at the per-file ceiling.
func (s *Service) downloadGoogleFaces(ctx context.Context, family string, faces []googleFace) ([]googleFace, error) {
	ctx, cancel := context.WithTimeout(ctx, fontFetchTimeout)
	defer cancel()
	out := make([]googleFace, 0, len(faces))
	for _, f := range faces {
		faceURL := f.Family
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, faceURL, nil)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", sitedom.ErrSiteFontSearchFailed, err)
		}
		resp, err := s.importHTTP.Do(req)
		if err != nil {
			return nil, fmt.Errorf("%w: download %s: %v", sitedom.ErrSiteFontSearchFailed, family, err)
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, sitedom.MaxSiteFontBytes+1))
		_ = resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("%w: read %s: %v", sitedom.ErrSiteFontSearchFailed, family, err)
		}
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			return nil, fmt.Errorf("%w: %s answered %d", sitedom.ErrSiteFontSearchFailed, family, resp.StatusCode)
		}
		if int64(len(body)) > sitedom.MaxSiteFontBytes {
			return nil, sitedom.ErrSiteFontTooLarge
		}
		if !fontSignatureOK(f.Ext, body) {
			return nil, fmt.Errorf("%w: %s sent a non-font body", sitedom.ErrSiteFontSearchFailed, family)
		}
		f.Family = family
		f.Bytes = body
		f.Size = int64(len(body))
		out = append(out, f)
	}
	return out, nil
}

// -------------------------------------------------------------------------
// Deleting and applying
// -------------------------------------------------------------------------

// DeleteSiteFont removes one collected family: its stored bytes (best
// effort), the row's entry, and every slot that pointed at it.
func (s *Service) DeleteSiteFont(ctx context.Context, projectID, siteID, familyID uuid.UUID) error {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return err
	}
	fonts := site.Branding.Fonts
	idx := -1
	for i := range fonts.Families {
		if fonts.Families[i].ID == familyID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return sitedom.ErrSiteFontNotFound
	}
	id := familyID.String()
	for _, file := range fonts.Families[idx].Files {
		if s.files != nil && s.objectBucket != "" {
			_ = s.files.DeleteObject(ctx, s.objectBucket, file.Key)
		}
	}
	fonts.Families = append(fonts.Families[:idx], fonts.Families[idx+1:]...)
	if fonts.Body == id {
		fonts.Body = ""
	}
	if fonts.Headings == id {
		fonts.Headings = ""
	}
	if fonts.Mono == id {
		fonts.Mono = ""
	}
	site.Branding.Fonts = fonts
	site.UpdatedAt = s.now()
	if err := s.repo.UpdateSite(ctx, site); err != nil {
		return err
	}
	s.record(ctx, site, events.TopicSiteUpdated)
	s.applyBrandingQuiet(ctx, projectID, siteID, site)
	return nil
}

// applyBrandingQuiet is the font writes' workspace half: the row is already
// saved, and the pass failing (no workspace yet, environment busy) leaves the
// next branding save or the provisioner to retry — the favicon's posture.
func (s *Service) applyBrandingQuiet(ctx context.Context, projectID, siteID uuid.UUID, site *sitedom.Site) {
	if site.Status == sitedom.StatusReady && s.contentEnv != nil && site.EnvironmentID != nil {
		_ = s.applySiteBranding(ctx, projectID, siteID, site)
	}
}
