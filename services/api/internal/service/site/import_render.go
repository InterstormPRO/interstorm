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
	// needsRenderTextRunes is the text floor under which a page still counts
	// as unread: a shell page carries a few labels, an article carries hundreds.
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

// needsRender reports whether a page's static read deserves the browser: the
// HTML names an app mount point or carries scripts, and the extractor came
// back with nothing — or with less text than a shell page's chrome alone.
func needsRender(html string, blocks []webfetch.Block) bool {
	if !hasRenderMarker(html) {
		return false
	}
	if len(blocks) == 0 {
		return true
	}
	runes := 0
	for _, blk := range blocks {
		runes += len([]rune(blk.Text))
	}
	return runes < needsRenderTextRunes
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
