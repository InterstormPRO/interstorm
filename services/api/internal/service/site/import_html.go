package sitesvc

// The HTML import mode (block 5 of the branding plan): pages land as raw HTML
// at their own routes with their scripts intact — the migration scenario, where
// the point is the page running as it ran on the source, not its text under a
// starter's design. Same-origin resources are localized into
// public/paca-imported/<host>/<mirror> so the published site does not call home
// to the source for its own scripts, styles and pictures; third-party origins
// stay absolute. Everything travels as one base64 JSON staging file per page
// (import-html.mjs decodes it), the same posture every other workspace write
// takes.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	"github.com/InterstormPRO/interstorm/services/api/internal/webfetch"
)

const (
	// importHTMLStagingName is the file the whole page payload waits as inside
	// the environment and importHTMLStaging its full path — a page with its
	// assets is far larger than one exec argument may carry.
	importHTMLStagingName = "paca-import-html.b64"
	importHTMLStaging     = envScratchDir + "/" + importHTMLStagingName
	// maxImportHTMLPageBytes caps one mirrored page (the rendered-HTML ceiling
	// render.mjs keeps is the same, so a rendered page fits too).
	maxImportHTMLPageBytes = 3 << 20
	// maxImportHTMLAssetsPerPage / maxImportHTMLAssetsTotal bound the
	// localization budget: a page is mirrored, not mirrored-and-mirrored.
	maxImportHTMLAssetsPerPage = 40
	maxImportHTMLAssetsTotal   = 150
	// maxImportHTMLAssetBytes caps one localized resource.
	maxImportHTMLAssetBytes = 5 << 20
)

// importHTMLPayload is the staging JSON import-html.mjs decodes: one page, its
// route, the assets that travel with it and the starter routes they replace.
type importHTMLPayload struct {
	PageHTML string          `json:"pageHtml"`
	HTMLPath string          `json:"htmlPath"`
	Assets   []importedAsset `json:"assets"`
	Remove   []string        `json:"remove"`
}

// importedAsset is one localized resource: its workspace path under public/
// and its base64 bytes. Mirror names the second half of the html mode's asset
// set — a resource the render downloaded but the markup never mentioned, which
// therefore has to keep the path the running page will ask for rather than the
// paca-imported mirror.
type importedAsset struct {
	Path   string `json:"path"`
	B64    string `json:"b64"`
	Mirror bool   `json:"mirror,omitempty"`
}

// importHTMLReport is import-html.mjs's answer.
type importHTMLReport struct {
	OK       bool   `json:"ok"`
	HTMLPath string `json:"htmlPath"`
	Assets   int    `json:"assets"`
	Replaced int    `json:"replaced"`
}

// htmlImportState carries what one HTML pass has already used: the URL cache
// (one download per resource, however many pages reference it), the budgets
// and the routes already claimed — two selected URLs collapsing onto one file
// is one import, not two.
type htmlImportState struct {
	assets     map[string]string // absolute URL → workspace path under public/
	relTaken   map[string]bool   // mirror paths already used this pass
	fresh      []importedAsset   // the bytes the current page must carry
	assetsLeft int
	pageAssets int
	written    map[string]bool // htmlPath → claimed
}

// executeHTMLImport is the html-mode pass body: every selected page mirrored
// as raw HTML, then the single commit the batch earns. No collection is
// resolved and no entry is written — the pages ARE the content.
func (s *Service) executeHTMLImport(
	ctx context.Context,
	site *sitedom.Site,
	env *environmentdom.Environment,
	dir string,
	imp *sitedom.SiteImport,
	origin *url.URL,
	pages []string,
	policy *robotsPolicy,
) error {
	st := &htmlImportState{
		assets:     map[string]string{},
		relTaken:   map[string]bool{},
		assetsLeft: maxImportHTMLAssetsTotal,
		written:    map[string]bool{},
	}
	for i, pageURL := range pages {
		if path, ok := originPath(pageURL, origin); ok && !policy.allows(path) {
			imp.Pages = append(imp.Pages, sitedom.SiteImportPageResult{
				SourceURL: pageURL,
				Error:     sitedom.ErrImportBlockedByRobots.Error(),
			})
			imp.UpdatedAt = s.now()
			_ = s.repo.UpdateSiteImport(ctx, imp)
			continue
		}
		res := s.importOneHTMLPage(ctx, site, env, dir, origin, st, pageURL)
		imp.Pages = append(imp.Pages, res)
		if res.Error == "" {
			imp.ImportedCount++
		}
		imp.UpdatedAt = s.now()
		_ = s.repo.UpdateSiteImport(ctx, imp)
		if i < len(pages)-1 {
			waitCrawlDelay(ctx, policy.crawlDelay)
		}
		if ctx.Err() != nil {
			break
		}
	}

	if imp.ImportedCount == 0 {
		reason := "no page of the selection could be mirrored"
		for _, p := range imp.Pages {
			if p.Error != "" {
				reason = p.Error
				break
			}
		}
		return fmt.Errorf("%w: %s", sitedom.ErrImportFailed, reason)
	}

	msg := fmt.Sprintf("content: import %d pages as HTML from %s", imp.ImportedCount, origin.Host)
	if _, err := s.autoCommitContent(ctx, site, env, dir, msg); err != nil {
		return fmt.Errorf("%w: %v", sitedom.ErrImportFailed, err)
	}
	return nil
}

// importOneHTMLPage mirrors one page: fetch, localize its resources, land it
// through import-html.mjs. The result always carries the source URL; Error is
// set when the page never landed.
func (s *Service) importOneHTMLPage(
	ctx context.Context,
	site *sitedom.Site,
	env *environmentdom.Environment,
	dir string,
	origin *url.URL,
	st *htmlImportState,
	pageURL string,
) sitedom.SiteImportPageResult {
	res := sitedom.SiteImportPageResult{SourceURL: pageURL}

	pageCtx, cancel := context.WithTimeout(ctx, importPageTimeout)
	defer cancel()

	body, _, staticErr := s.fetchRaw(pageCtx, pageURL, maxImportHTMLPageBytes)
	// The render runs for every mirrored page (decision D3): it is what decides
	// the shape the page lands in, and its network manifest is the resource set
	// the page really needs.
	capRep, capErr := s.capturePage(pageCtx, site, env, dir, pageURL)
	if staticErr != nil && capRep == nil {
		res.Error = importReason(staticErr)
		res.Report = capRep.pageReport(false, true, capErr, "")
		return res
	}
	pagePath, ok := originPath(pageURL, origin)
	if !ok {
		res.Error = "the page is not of the source site"
		return res
	}
	htmlPath, safe := htmlPagePath(pagePath)
	if !safe {
		res.Error = "the page's route cannot be mirrored into src/pages"
		return res
	}
	if st.written[htmlPath] {
		// Two selected URLs collapsing onto one file: the first import stands,
		// the duplicate is reported rather than written over.
		res.Error = "another selected page already claims this route"
		return res
	}

	// The hybrid's branch (decision D4). A page the source served complete keeps
	// its own markup and its own scripts — it works, and rewriting a working
	// page is not the import's job. A page that only came alive after its
	// JavaScript ran is mirrored as the DOM the browser produced, with the
	// app's scripts stripped: they would only call the source's API and fail.
	source := string(body)
	var staticBlocks []webfetch.Block
	if staticErr == nil {
		_, staticBlocks, _ = webfetch.ExtractStructure(bytes.NewReader(body))
	}
	client := false
	// The marker is the shell's own fingerprint: markup that carried no script
	// and no mount point cannot have been waiting for JavaScript, whatever the
	// two extractions look like next to each other.
	if capRep != nil && (staticErr != nil || hasRenderMarker(source)) {
		if _, renderedBlocks, err := webfetch.ExtractStructure(strings.NewReader(capRep.HTML)); err == nil &&
			isClientRendered(staticBlocks, renderedBlocks) {
			client = true
			source = capRep.HTML
		}
	}

	// The page's own <base>, honored for every relative reference and then
	// removed — a mirrored page must not send its resources home.
	base, html := extractBaseTag(source, pageURL)
	if client {
		html = stripAppScripts(html)
	}

	st.fresh = nil
	st.pageAssets = 0
	html = s.localizeHTMLAssets(pageCtx, base, html, st)
	// The manifest's other half: the chunks, fonts and pictures the page's own
	// JavaScript asked for, mirrored at the path it will ask for again.
	s.localizeManifestResources(pageCtx, base, capRep, st)

	res.Rendered = capRep != nil
	warning := ""
	if client {
		warning = "the page is built by JavaScript: its rendered markup was mirrored without the app's scripts"
		if n := len(capRep.APIOrigins); n > 0 {
			warning = fmt.Sprintf("%s (%d external API origin(s) still called)", warning, n)
		}
	}
	res.Report = capRep.pageReport(client, capRep == nil, capErr, warning)

	payload, err := json.Marshal(importHTMLPayload{
		PageHTML: html,
		HTMLPath: htmlPath,
		Assets:   st.fresh,
		Remove:   starterRouteCollisions(htmlPath),
	})
	if err != nil {
		res.Error = importReason(err)
		return res
	}
	if err := s.uploadTar(ctx, site, env, envScratchDir, map[string][]byte{
		importHTMLStagingName: []byte(base64.StdEncoding.EncodeToString(payload)),
	}); err != nil {
		res.Error = importReason(err)
		return res
	}
	out, exitCode, err := s.execContentScript(pageCtx, site, env, dir, "import-html.mjs")
	if err != nil {
		res.Error = importReason(err)
		return res
	}
	if exitCode != 0 {
		res.Error = importReason(fmt.Errorf("%w: %s", sitedom.ErrContentExecFailed, tailOutput(out)))
		return res
	}
	var rep importHTMLReport
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &rep); err != nil {
		res.Error = importReason(fmt.Errorf("%w: malformed import-html output: %v", sitedom.ErrContentExecFailed, err))
		return res
	}
	if !rep.OK {
		res.Error = "the workspace refused the mirrored page"
		return res
	}

	st.written[htmlPath] = true
	res.HTMLPath = rep.HTMLPath
	res.Assets = rep.Assets
	res.Warning = warning
	if rep.Replaced > 0 {
		res.Warning = joinWarnings(res.Warning, fmt.Sprintf("replaced %d starter route file(s) at %s", rep.Replaced, rep.HTMLPath))
	}
	return res
}

// -------------------------------------------------------------------------
// Routes
// -------------------------------------------------------------------------

// htmlPagePath is the workspace file one source path lands at: "/" becomes
// src/pages/index.html and "/blog/intro" src/pages/blog/intro.html — Astro
// serves a .html page from src/pages at exactly that route. A path whose
// segments carry anything outside a safe file-name alphabet is refused rather
// than sanitized: a mirrored route must be the route the user saw.
func htmlPagePath(p string) (string, bool) {
	segments := splitPath(p)
	if len(segments) == 0 {
		return "src/pages/index.html", true
	}
	for _, seg := range segments {
		if seg == "." || seg == ".." {
			return "", false
		}
		for _, r := range seg {
			ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.'
			if !ok {
				return "", false
			}
		}
	}
	return "src/pages/" + strings.Join(segments, "/") + ".html", true
}

// starterRouteCollisions are the starter's own files one mirrored route
// replaces: the same stem in the page extensions Astro would otherwise serve.
// The write script deletes whichever of them exist and counts them.
func starterRouteCollisions(htmlPath string) []string {
	stem := strings.TrimSuffix(htmlPath, ".html")
	out := make([]string, 0, 3)
	for _, ext := range []string{".astro", ".md", ".mdx"} {
		out = append(out, stem+ext)
	}
	return out
}

// -------------------------------------------------------------------------
// Base tag
// -------------------------------------------------------------------------

var baseTagRe = regexp.MustCompile(`(?i)<base\b[^>]*>`)
var baseHrefRe = regexp.MustCompile(`(?i)\bhref\s*=\s*(?:"([^"]*)"|'([^']*)')`)

// extractBaseTag honors the page's <base href> for every relative reference
// and removes the tag itself: a mirrored page whose base still points home
// would send unlocalized references back to the source.
func extractBaseTag(html, pageURL string) (*url.URL, string) {
	base, err := url.Parse(pageURL)
	if err != nil {
		base = &url.URL{Scheme: "https", Host: "unknown", Path: "/"}
	}
	if m := baseTagRe.FindString(html); m != "" {
		if hm := baseHrefRe.FindStringSubmatch(m); hm != nil {
			href := hm[1]
			if href == "" {
				href = hm[2]
			}
			if strings.TrimSpace(href) != "" {
				if u, err := base.Parse(strings.TrimSpace(href)); err == nil && u.Host != "" {
					base = u
				}
			}
		}
		html = baseTagRe.ReplaceAllString(html, "")
	}
	return base, html
}

// -------------------------------------------------------------------------
// Asset localization
// -------------------------------------------------------------------------

var htmlResourceTagRe = regexp.MustCompile(`(?is)<(script|link|img|source|video|audio|iframe|embed)\b[^>]*>`)
var styleBlockRe = regexp.MustCompile(`(?is)<style\b[^>]*>.*?</style>`)
var cssURLRe = regexp.MustCompile(`url\(\s*(?:"([^"]*)"|'([^']*)'|([^)'"]*))\s*\)`)
var cssImportRe = regexp.MustCompile(`(?i)@import\s+(?:"([^"]*)"|'([^']*)'|url\(\s*(?:"([^"]*)"|'([^']*)'|([^)'"]*))\s*\))`)

// localizeHTMLAssets rewrites every same-origin resource reference of one
// page to its localized copy under /paca-imported/, downloading each resource
// once per pass. Third-party origins and anything the budget refuses keep
// their absolute URL — the page stays honest about what it could not carry.
func (s *Service) localizeHTMLAssets(ctx context.Context, base *url.URL, html string, st *htmlImportState) string {
	html = htmlResourceTagRe.ReplaceAllStringFunc(html, func(tag string) string {
		name := strings.ToLower(tagNameOf(tag))
		switch name {
		case "script":
			return rewriteTagAttr(tag, "src", func(ref string) (string, bool) {
				return s.localizeRef(ctx, base, ref, st, nil)
			})
		case "link":
			rel := strings.ToLower(attrOf(tag, "rel"))
			switch {
			case strings.Contains(rel, "stylesheet"):
				return s.localizeCSSLink(ctx, tag, base, st)
			case strings.Contains(rel, "icon"), strings.Contains(rel, "preload"):
				return rewriteTagAttr(tag, "href", func(ref string) (string, bool) {
					return s.localizeRef(ctx, base, ref, st, nil)
				})
			}
			return tag
		case "img":
			tag = rewriteTagAttr(tag, "src", func(ref string) (string, bool) {
				return s.localizeRef(ctx, base, ref, st, nil)
			})
			return rewriteSrcset(tag, func(ref string) (string, bool) {
				return s.localizeRef(ctx, base, ref, st, nil)
			})
		case "source":
			tag = rewriteTagAttr(tag, "src", func(ref string) (string, bool) {
				return s.localizeRef(ctx, base, ref, st, nil)
			})
			return rewriteSrcset(tag, func(ref string) (string, bool) {
				return s.localizeRef(ctx, base, ref, st, nil)
			})
		default:
			// video / audio / iframe / embed: their src is the page's media.
			return rewriteTagAttr(tag, "src", func(ref string) (string, bool) {
				return s.localizeRef(ctx, base, ref, st, nil)
			})
		}
	})
	// Inline styles carry url() references of their own — resolved against the
	// page, localized exactly like a stylesheet's.
	return styleBlockRe.ReplaceAllStringFunc(html, func(block string) string {
		open := strings.Index(block, ">")
		if open < 0 {
			return block
		}
		css := block[open+1 : len(block)-len("</style>")]
		rewritten := s.rewriteCSS(ctx, css, base, st, 0)
		return block[:open+1] + rewritten + "</style>"
	})
}

// localizeCSSLink mirrors one stylesheet link: the CSS file itself becomes an
// asset, its url()/@import references are rewritten one level deeper, and the
// link points at the localized copy.
func (s *Service) localizeCSSLink(ctx context.Context, tag string, base *url.URL, st *htmlImportState) string {
	return rewriteTagAttr(tag, "href", func(ref string) (string, bool) {
		cssURL, err := base.Parse(strings.TrimSpace(ref))
		if err != nil || !isImportScheme(cssURL.Scheme) || !sameSiteHost(cssURL.Host, base.Host) {
			return "", false
		}
		rel, ok := s.localizeRef(ctx, base, ref, st, func(body []byte, _ *url.URL) []byte {
			return []byte(s.rewriteCSS(ctx, string(body), cssURL, st, 1))
		})
		if !ok {
			return "", false
		}
		return rel, true
	})
}

// localizeRef downloads one same-origin reference and returns its localized
// workspace path ("/paca-imported/..."), or false when the reference must stay
// as it is: off-origin, a data/blob/javascript URI, a budget the pass has
// spent or a fetch that failed. The URL cache makes a resource referenced by
// several pages one download; transform rewrites a downloaded body (a
// stylesheet's own references) before the bytes are kept.
func (s *Service) localizeRef(ctx context.Context, base *url.URL, ref string, st *htmlImportState, transform func(body []byte, abs *url.URL) []byte) (string, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" || strings.HasPrefix(ref, "#") {
		return "", false
	}
	lower := strings.ToLower(ref)
	if strings.HasPrefix(lower, "data:") || strings.HasPrefix(lower, "blob:") || strings.HasPrefix(lower, "javascript:") || strings.HasPrefix(lower, "mailto:") {
		return "", false
	}
	u, err := base.Parse(ref)
	if err != nil || !isImportScheme(u.Scheme) {
		return "", false
	}
	if !sameSiteHost(u.Host, base.Host) {
		return "", false
	}
	if rel, ok := st.assets[u.String()]; ok {
		return "/" + rel, true
	}
	if st.assetsLeft <= 0 || st.pageAssets >= maxImportHTMLAssetsPerPage {
		return "", false
	}
	body, _, err := s.fetchRaw(ctx, u.String(), maxImportHTMLAssetBytes)
	if err != nil || len(body) == 0 {
		return "", false
	}
	if transform != nil {
		body = transform(body, u)
	}
	rel := s.claimAssetPath(st, u)
	st.assets[u.String()] = rel
	st.assetsLeft--
	st.pageAssets++
	st.fresh = append(st.fresh, importedAsset{
		Path: rel,
		B64:  base64.StdEncoding.EncodeToString(body),
	})
	return "/" + rel, true
}

// claimAssetPath mirrors one URL's path under public/paca-imported/<host>/:
// every segment keeps its file-name-safe characters, and two URLs landing on
// the same mirror are disambiguated with a counter — one resource per file,
// whichever page referenced it first.
func (s *Service) claimAssetPath(st *htmlImportState, u *url.URL) string {
	host := siteHostKey(u.Host)
	mirror := sanitizeMirrorPath(u.Path)
	rel := "paca-imported/" + host + "/" + mirror
	if !st.relTaken[rel] {
		st.relTaken[rel] = true
		return rel
	}
	ext := pathExt(mirror)
	stem := strings.TrimSuffix(mirror, ext)
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("paca-imported/%s/%s-%d%s", host, stem, i, ext)
		if !st.relTaken[candidate] {
			st.relTaken[candidate] = true
			return candidate
		}
	}
}

// localizeManifestResources mirrors the other half of a rendered page's resource
// set: the files the browser downloaded that the markup never named — the chunks
// a router loads on demand, the font a runtime picks, the picture an API response
// inserts. They cannot be rewritten into the HTML, because nothing references
// them; they land at the very path the running page asks for again, under
// public/. The budget is the page's and the URL cache is the pass's, so a
// resource the markup already localized is not downloaded twice, and a source
// that will not answer simply leaves the call pointed at home.
func (s *Service) localizeManifestResources(ctx context.Context, base *url.URL, rep *renderCaptureReport, st *htmlImportState) {
	if rep == nil || base == nil {
		return
	}
	for _, res := range rep.Resources {
		if !res.Dynamic || !res.SameOrigin {
			continue
		}
		switch res.Kind {
		case "script", "stylesheet", "font", "image":
		default:
			continue
		}
		u, err := url.Parse(res.URL)
		if err != nil || !isImportScheme(u.Scheme) || !sameSiteHost(u.Host, base.Host) {
			continue
		}
		key := u.String()
		if _, done := st.assets[key]; done {
			continue
		}
		if st.assetsLeft <= 0 || st.pageAssets >= maxImportHTMLAssetsPerPage {
			return
		}
		rel, ok := claimMirrorPath(st, u)
		if !ok {
			continue
		}
		body, _, err := s.fetchRaw(ctx, key, maxImportHTMLAssetBytes)
		if err != nil || len(body) == 0 {
			st.relTaken[rel] = false
			continue
		}
		st.assets[key] = rel
		st.assetsLeft--
		st.pageAssets++
		st.fresh = append(st.fresh, importedAsset{
			Path:   rel,
			B64:    base64.StdEncoding.EncodeToString(body),
			Mirror: true,
		})
	}
}

// claimMirrorPath turns one manifest URL into the public/ path its request will
// ask for. Only a real asset file may be mirrored this way: a document would
// shadow the routes the import writes itself, and a path that sanitizes to
// nothing has no file name to keep. Two URLs on one path are disambiguated the
// way the paca-imported mirror does it.
func claimMirrorPath(st *htmlImportState, u *url.URL) (string, bool) {
	mirror := sanitizeMirrorPath(u.Path)
	if mirror == "" || mirror == "index" || mirror != strings.Trim(u.Path, "/") {
		return "", false
	}
	switch strings.ToLower(pathExt(mirror)) {
	case ".html", ".htm", ".xhtml", "":
		return "", false
	}
	rel := mirror
	if !st.relTaken[rel] {
		st.relTaken[rel] = true
		return rel, true
	}
	ext := pathExt(mirror)
	stem := strings.TrimSuffix(mirror, ext)
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s-%d%s", stem, i, ext)
		if !st.relTaken[candidate] {
			st.relTaken[candidate] = true
			return candidate, true
		}
	}
}

// appScriptRe matches one script element, attributes and body together.
var appScriptRe = regexp.MustCompile(`(?is)<script\b([^>]*)>(.*?)</script>`)

// stripAppScripts leaves the mirrored shell of a client-rendered page without the
// runtime that built it: a bundled or inline script kept in the snapshot would
// re-mount the app, call the source's API from the new site and answer an empty
// page. Structured data is the exception — application/ld+json is content the
// crawler and the kit both read, and it cannot execute.
func stripAppScripts(html string) string {
	return appScriptRe.ReplaceAllStringFunc(html, func(m string) string {
		sub := appScriptRe.FindStringSubmatch(m)
		if sub == nil {
			return m
		}
		attrs := strings.ToLower(strings.ReplaceAll(sub[1], "'", `"`))
		if strings.Contains(attrs, `type="application/ld+json"`) ||
			strings.Contains(attrs, `type="application/geo+json"`) ||
			strings.Contains(attrs, `type="application/json"`) {
			return m
		}
		return ""
	})
}

// sanitizeMirrorPath keeps a URL path usable as a file name: safe segments
// survive, anything else becomes a dash, and an empty result is "index".
func sanitizeMirrorPath(p string) string {
	segments := strings.Split(strings.Trim(p, "/"), "/")
	out := make([]string, 0, len(segments))
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			continue
		}
		var b strings.Builder
		for _, r := range seg {
			ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.'
			if ok {
				b.WriteRune(r)
			} else {
				b.WriteByte('-')
			}
		}
		if cleaned := strings.Trim(b.String(), ".-"); cleaned != "" {
			out = append(out, cleaned)
		}
	}
	if len(out) == 0 {
		return "index"
	}
	return strings.Join(out, "/")
}

// rewriteCSS localizes the url() and @import references inside one stylesheet.
// depth bounds @import following at one level: a nested stylesheet's own
// references are rewritten, but it is not walked further.
func (s *Service) rewriteCSS(ctx context.Context, css string, cssURL *url.URL, st *htmlImportState, depth int) string {
	if depth < 1 {
		css = cssImportRe.ReplaceAllStringFunc(css, func(m string) string {
			sub := cssImportRe.FindStringSubmatch(m)
			if sub == nil {
				return m
			}
			// The @import target is whichever quoting shape the match used.
			target := firstNonEmpty(sub[1], sub[2], sub[3], sub[4], sub[5])
			if strings.TrimSpace(target) == "" {
				return m
			}
			rel, ok := s.localizeRef(ctx, cssURL, target, st, func(body []byte, nested *url.URL) []byte {
				return []byte(s.rewriteCSS(ctx, string(body), nested, st, depth+1))
			})
			if !ok {
				return m
			}
			return strings.Replace(m, target, rel, 1)
		})
	}
	return cssURLRe.ReplaceAllStringFunc(css, func(m string) string {
		sub := cssURLRe.FindStringSubmatch(m)
		if sub == nil {
			return m
		}
		target := firstNonEmpty(sub[1], sub[2], sub[3])
		if strings.TrimSpace(target) == "" {
			return m
		}
		rel, ok := s.localizeRef(ctx, cssURL, target, st, nil)
		if !ok {
			return m
		}
		return strings.Replace(m, target, rel, 1)
	})
}

// -------------------------------------------------------------------------
// Tag and attribute surgery
// -------------------------------------------------------------------------

// firstNonEmpty is the first of the candidates that carries a value — the
// regex groups of a match where every quoting shape is one alternative.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// tagNameOf is the element name one matched tag opens with.
func tagNameOf(tag string) string {
	trimmed := strings.TrimPrefix(tag, "<")
	if i := strings.IndexAny(trimmed, " \t\n/>"); i >= 0 {
		return trimmed[:i]
	}
	return trimmed
}

// attrOf reads one attribute's value out of a tag — quoted or bare — and
// answers "" when the tag does not carry it.
func attrOf(tag, attr string) string {
	re := regexp.MustCompile(`(?is)\b` + regexp.QuoteMeta(attr) + `\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	m := re.FindStringSubmatch(tag)
	if m == nil {
		return ""
	}
	if m[1] != "" {
		return m[1]
	}
	if m[2] != "" {
		return m[2]
	}
	return m[3]
}

// rewriteTagAttr applies f to one attribute's value and swaps it in place
// when f answers true. The value travels quoted — a localized path is a safe
// alphabet, so the quoting never changes the tag's shape.
func rewriteTagAttr(tag, attr string, f func(ref string) (string, bool)) string {
	re := regexp.MustCompile(`(?is)\b` + regexp.QuoteMeta(attr) + `\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	return re.ReplaceAllStringFunc(tag, func(m string) string {
		sub := re.FindStringSubmatch(m)
		if sub == nil {
			return m
		}
		value := sub[1]
		if value == "" {
			value = sub[2]
		}
		if value == "" {
			value = sub[3]
		}
		local, ok := f(strings.TrimSpace(value))
		if !ok || local == "" {
			return m
		}
		return attr + `="` + local + `"`
	})
}

// rewriteSrcset localizes every URL of a srcset list, keeping each entry's
// descriptors intact.
func rewriteSrcset(tag string, f func(ref string) (string, bool)) string {
	value := attrOf(tag, "srcset")
	if strings.TrimSpace(value) == "" {
		return tag
	}
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		fields := strings.Fields(part)
		if len(fields) == 0 {
			continue
		}
		if local, ok := f(fields[0]); ok && local != "" {
			fields[0] = local
		}
		out = append(out, strings.Join(fields, " "))
	}
	return rewriteTagAttr(tag, "srcset", func(string) (string, bool) {
		return strings.Join(out, ", "), true
	})
}
