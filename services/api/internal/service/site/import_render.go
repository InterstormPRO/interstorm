package sitesvc

// JavaScript rendering for the import (block 3 of the branding plan): a source
// that answers its content from JavaScript leaves the raw fetch with an empty
// shell, so a page whose static read came back without text — and whose HTML
// betrays an app mount point — is re-read through headless Chromium inside the
// site's own environment (render.mjs ships in contentScriptFiles and the
// browser in the agent-server image). The same renderer doubles as the
// discovery fallback for a source that announces no sitemap: the home page is
// rendered and its same-origin links become the page tree.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	"github.com/InterstormPRO/interstorm/services/api/internal/webfetch"
)

const (
	// renderPageTimeout bounds one headless render — the script's own waits
	// (navigation, networkidle, the lazy-content scroll) live under it.
	renderPageTimeout = 20 * time.Second
	// renderDiscoverTimeout bounds the rendered discovery fallback: the
	// environment wait, one render and the link walk together.
	renderDiscoverTimeout = 60 * time.Second
	// needsRenderTextRunes is the text floor under which a static read counts
	// as unanswered: a shell page carries a few labels, an article hundreds.
	needsRenderTextRunes = 200
	// maxRenderDiscoveredPages caps the fallback tree — the same ceiling one
	// import pass may carry, so the fallback never offers more than the pass
	// could import.
	maxRenderDiscoveredPages = maxImportPages
	// maxRenderDiscoveryDepth is how deep the fallback follows: home page
	// links and their one level of children, the depth a small site's menu
	// actually reaches.
	maxRenderDiscoveryDepth = 2
)

// renderDomReport is render.mjs 'dom' mode's answer: the rendered HTML with
// its page metadata and the same-origin links the page itself publishes.
type renderDomReport struct {
	OK        bool     `json:"ok"`
	HTML      string   `json:"html"`
	FinalURL  string   `json:"finalUrl"`
	Title     string   `json:"title"`
	Status    int      `json:"status"`
	Links     []string `json:"links"`
	Truncated bool     `json:"truncated"`
}

// isClientRendered reports the html hybrid's branch (decision D4): the page the
// browser answered is a JavaScript shell when the static read carried nothing
// worth reading and the rendered DOM carries the page. The import renders every
// page either way — this only decides which markup the html mode mirrors, so
// the question is asked of the two extractions and not of the markup's shape.
func isClientRendered(staticBlocks, renderedBlocks []webfetch.Block) bool {
	if len(renderedBlocks) == 0 {
		return false
	}
	staticRunes := 0
	for _, blk := range staticBlocks {
		staticRunes += len([]rune(blk.Text))
	}
	if len(staticBlocks) == 0 || staticRunes < needsRenderTextRunes {
		return true
	}
	// The shell's own argument: the render did not just add text, it added
	// structure the static read never had.
	if len(renderedBlocks) > 2*len(staticBlocks) {
		return true
	}
	return textRunes(renderedBlocks) > 2*staticRunes
}

// textRunes is the prose one block list carries.
func textRunes(blocks []webfetch.Block) int {
	n := 0
	for _, blk := range blocks {
		n += len([]rune(blk.Text))
	}
	return n
}

// hasRenderMarker looks for the shapes a JavaScript app publishes: an inline
// or bundled script, the mount points frameworks hydrate into, or Next's own
// runtime global.
func hasRenderMarker(html string) bool {
	h := strings.ToLower(html)
	return strings.Contains(h, "<script") ||
		strings.Contains(h, `id="root"`) || strings.Contains(h, `id='root'`) ||
		strings.Contains(h, `id="app"`) || strings.Contains(h, `id='app'`) ||
		strings.Contains(h, "__next")
}

// renderPage reads one URL through headless Chromium inside the site's
// environment. A render that fails is a degraded read the caller reports per
// page — never the import's to fail over.
func (s *Service) renderPage(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment, dir, pageURL string) (*renderDomReport, error) {
	renderCtx, cancel := context.WithTimeout(ctx, renderPageTimeout)
	defer cancel()
	out, exitCode, err := s.execContentScript(renderCtx, site, env, dir, "render.mjs", "dom", pageURL)
	if err != nil {
		return nil, err
	}
	if exitCode != 0 {
		return nil, fmt.Errorf("%w: render failed (exit %d): %s", sitedom.ErrContentExecFailed, exitCode, tailOutput(out))
	}
	var rep renderDomReport
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &rep); err != nil {
		return nil, fmt.Errorf("%w: malformed render output: %v", sitedom.ErrContentExecFailed, err)
	}
	if !rep.OK {
		return nil, fmt.Errorf("%w: render reported %q", sitedom.ErrContentExecFailed, tailOutput(out))
	}
	return &rep, nil
}

// -------------------------------------------------------------------------
// The capture: one render, three answers
// -------------------------------------------------------------------------

// renderCaptureResource is one entry of the network manifest: what the page
// really downloaded while it ran, with the kind Chromium classified it as and
// the two flags the mirror cares about — whether the resource belongs to the
// source origin, and whether the served markup never mentioned it (a chunk the
// JavaScript pulled in, which is why mirroring only the markup's own references
// leaves a rendered page reaching for files that were never copied).
type renderCaptureResource struct {
	URL        string `json:"url"`
	Kind       string `json:"kind"`
	Status     int    `json:"status"`
	SameOrigin bool   `json:"sameOrigin"`
	Dynamic    bool   `json:"dynamic"`
}

// renderCaptureError is one console error/warning, uncaught exception or failed
// request the page reported about itself.
type renderCaptureError struct {
	Type string `json:"type"`
	Text string `json:"text"`
	URL  string `json:"url"`
}

// renderCaptureTokens is the page's visual vocabulary: the palette its styles
// ended up with, the families it renders text in, the custom properties it
// declares on :root and the shape of its layout.
type renderCaptureTokens struct {
	Colors struct {
		Background string   `json:"background"`
		Text       string   `json:"text"`
		Brand      string   `json:"brand"`
		Accent     string   `json:"accent"`
		Palette    []string `json:"palette"`
	} `json:"colors"`
	Fonts   []string           `json:"fonts"`
	CSSVars map[string]string  `json:"cssVars"`
	Layout  map[string]float64 `json:"layout"`
}

// renderCaptureReport is render.mjs 'capture' mode's answer.
type renderCaptureReport struct {
	OK         bool                    `json:"ok"`
	HTML       string                  `json:"html"`
	FinalURL   string                  `json:"finalUrl"`
	Title      string                  `json:"title"`
	Status     int                     `json:"status"`
	Links      []string                `json:"links"`
	Truncated  bool                    `json:"truncated"`
	Resources  []renderCaptureResource `json:"resources"`
	Origins    []string                `json:"origins"`
	APIOrigins []string                `json:"apiOrigins"`
	Errors     []renderCaptureError    `json:"errors"`
	Tokens     renderCaptureTokens     `json:"tokens"`
	Reason     string                  `json:"reason"`
}

// scriptsOf returns the manifest's script resources — the page's runtime, which
// the report names and the mirror may have to localize.
func (r *renderCaptureReport) scriptsOf() []renderCaptureResource {
	if r == nil {
		return nil
	}
	out := make([]renderCaptureResource, 0, len(r.Resources))
	for _, res := range r.Resources {
		if res.Kind == "script" {
			out = append(out, res)
		}
	}
	return out
}

// sameOriginURLs returns the same-origin resources of the requested kinds, in
// the order the browser saw them. The html mode localizes them (the dynamic
// half of them at their own route, because nothing in the markup names them)
// and the content mode reads its pictures out of the same list.
func (r *renderCaptureReport) sameOriginURLs(kinds ...string) []string {
	if r == nil {
		return nil
	}
	wanted := map[string]bool{}
	for _, k := range kinds {
		wanted[k] = true
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(r.Resources))
	for _, res := range r.Resources {
		if !res.SameOrigin || !wanted[res.Kind] || seen[res.URL] {
			continue
		}
		seen[res.URL] = true
		out = append(out, res.URL)
	}
	return out
}

// pageReport is the ledger's diagnosis of this render (decision D5): what the
// page is, what it loaded, what it complained about and what it looks like.
// client names the branch the html mode chose, degraded marks a page the browser
// could not answer, and warning is the pass's own note about the page.
func (r *renderCaptureReport) pageReport(client bool, degraded bool, renderErr error, warning string) *sitedom.SiteImportPageReport {
	rep := &sitedom.SiteImportPageReport{
		Mode:    "server",
		Warning: strings.TrimSpace(warning),
	}
	if client {
		rep.Mode = "client"
	}
	if r == nil {
		rep.RenderFailed = true
		if renderErr != nil {
			rep.RenderError = importReason(renderErr)
		}
		if rep.Warning == "" && rep.RenderError != "" {
			rep.Warning = "rendered without the browser: " + rep.RenderError
		}
		return rep
	}
	rep.Rendered = true
	rep.RenderFailed = degraded
	if degraded && renderErr != nil {
		rep.RenderError = importReason(renderErr)
	}
	for _, res := range r.scriptsOf() {
		rep.Scripts = append(rep.Scripts, sitedom.SiteImportScriptRef{
			URL:      res.URL,
			External: !res.SameOrigin,
			Status:   res.Status,
			Dynamic:  res.Dynamic,
		})
	}
	rep.ExternalOrigins = append(rep.ExternalOrigins, r.Origins...)
	rep.APIOrigins = append(rep.APIOrigins, r.APIOrigins...)
	for _, e := range r.Errors {
		rep.Errors = append(rep.Errors, sitedom.SiteImportErrorRef{Type: e.Type, Text: e.Text})
	}
	colors := map[string]string{}
	for k, v := range map[string]string{
		"background": r.Tokens.Colors.Background,
		"text":       r.Tokens.Colors.Text,
		"brand":      r.Tokens.Colors.Brand,
		"accent":     r.Tokens.Colors.Accent,
	} {
		if v != "" {
			colors[k] = v
		}
	}
	tokens := &sitedom.SiteImportVisualTokens{
		Colors:  colors,
		Palette: append([]string(nil), r.Tokens.Colors.Palette...),
		Fonts:   append([]string(nil), r.Tokens.Fonts...),
		CSSVars: r.Tokens.CSSVars,
		Layout:  r.Tokens.Layout,
	}
	if len(tokens.Colors) > 0 || len(tokens.Palette) > 0 || len(tokens.Fonts) > 0 || len(tokens.CSSVars) > 0 || len(tokens.Layout) > 0 {
		rep.Tokens = tokens
	}
	return rep
}

// capturePage reads one URL through the browser and returns everything the
// render learned. The failure is the caller's to report per page — a source
// that will not render degrades to its static read, it does not fail the
// import.
func (s *Service) capturePage(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment, dir, pageURL string) (*renderCaptureReport, error) {
	captureCtx, cancel := context.WithTimeout(ctx, renderPageTimeout)
	defer cancel()
	out, exitCode, err := s.execContentScript(captureCtx, site, env, dir, "render.mjs", "capture", pageURL)
	if err != nil {
		return nil, err
	}
	if exitCode != 0 {
		return nil, fmt.Errorf("%w: capture failed (exit %d): %s", sitedom.ErrContentExecFailed, exitCode, tailOutput(out))
	}
	var rep renderCaptureReport
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &rep); err != nil {
		return nil, fmt.Errorf("%w: malformed capture output: %v", sitedom.ErrContentExecFailed, err)
	}
	if !rep.OK || rep.HTML == "" {
		return nil, fmt.Errorf("%w: the render answered nothing for the page", sitedom.ErrContentExecFailed)
	}
	return &rep, nil
}

// -------------------------------------------------------------------------
// The discovery fallback
// -------------------------------------------------------------------------

// discoverByRender is the fallback for a source that announces no usable
// sitemap: the home page is rendered in the site's environment and its
// same-origin links become the tree, under the same robots.txt rules the
// sitemap path honors. It needs a ready site — the browser lives in the
// site's own environment — and answers an empty list whenever any part of
// that is unavailable, which the caller reads as "nothing discovered" and
// offers the manual page list.
func (s *Service) discoverByRender(ctx context.Context, site *sitedom.Site, origin *url.URL) ([]discoveredPage, error) {
	if site.Status != sitedom.StatusReady || site.EnvironmentID == nil || s.contentEnv == nil {
		return nil, nil
	}
	env, err := waitEnvironmentRunning(ctx, s.contentEnv, site, contentEnvWaitTimeout, contentEnvPollInterval)
	if err != nil {
		return nil, nil
	}
	dir := siteProjectDirRoot + "/" + site.Slug
	policy := s.fetchRobots(ctx, origin)
	rep, err := s.renderPage(ctx, site, env, dir, origin.String()+"/")
	if err != nil || rep.HTML == "" {
		return nil, nil
	}

	seen := map[string]bool{"": true}
	out := []discoveredPage{{path: "", url: sourcePageURL(origin, rep.FinalURL, "")}}
	frontier := rep.Links
	for depth := 1; depth <= maxRenderDiscoveryDepth && len(out) < maxRenderDiscoveredPages; depth++ {
		var next []string
		for _, link := range frontier {
			p, ok := originPath(link, origin)
			if !ok || seen[p] || !isImportablePath(p) || len(splitPath(p)) > maxRenderDiscoveryDepth {
				continue
			}
			if !policy.allows(p) {
				continue
			}
			seen[p] = true
			out = append(out, discoveredPage{path: p, url: sourcePageURL(origin, link, p)})
			if len(out) >= maxRenderDiscoveredPages {
				break
			}
			// One level deeper: the page's own links are worth one more read
			// each, but only within the pass's budget — a render per page is
			// the fallback's last resort, not its loop.
			next = append(next, link)
		}
		if depth == maxRenderDiscoveryDepth || len(next) == 0 {
			break
		}
		frontier = s.renderLinks(ctx, site, env, dir, next)
	}
	return out, nil
}

// renderLinks collects the same-origin links of the given pages, in render
// order, bounded by the discovery budget. A page that cannot be rendered
// simply contributes no links.
func (s *Service) renderLinks(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment, dir string, urls []string) []string {
	var out []string
	for _, u := range urls {
		if ctx.Err() != nil {
			break
		}
		rep, err := s.renderPage(ctx, site, env, dir, u)
		if err != nil || !rep.OK {
			continue
		}
		out = append(out, rep.Links...)
	}
	return out
}
