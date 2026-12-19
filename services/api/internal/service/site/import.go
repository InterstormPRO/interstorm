package sitesvc

// Import by URL (growth-plan slice L, decision 13) — the service half.
//
// Discovery is synchronous and cheap: robots.txt, then the sitemaps the source
// announces, then nothing else. It never fetches a page body, so the wizard can
// answer inside the HTTP server's write deadline.
//
// The import itself is the opposite: fetching every selected page, downloading
// its pictures and writing a content entry per page takes minutes, so it runs
// off the request path over the site_imports ledger row the request created —
// exactly the shape Publish uses (slice C) and for the same reason: the API
// server answers with WriteTimeout 15s. The caller polls the ledger.

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/netguard"
)

const (
	// discoverTimeout bounds one discovery call — robots plus a handful of
	// sitemaps, no page bodies.
	discoverTimeout = 10 * time.Second
	// importPassTimeout bounds one background import pass. Thirty minutes is the
	// budget a full selection actually needs: pages are read one at a time, each
	// bounded by importPageTimeout, and a source that asked for a crawl-delay
	// adds up to maxCrawlDelay between reads — so 30 pages behind a slow host
	// legitimately spend ~20 minutes, which the old ten-minute budget cut off
	// mid-selection and then reported as nothing having happened. Kept clearly
	// below worker.siteImportStaleAfter, the sweep that fails a row whose process
	// died: a pass still running must never be declared dead from the outside.
	importPassTimeout = 30 * time.Minute
	// importPageTimeout bounds one outbound read (a page, a sitemap, a
	// picture) so a single hanging host cannot eat the pass's budget.
	importPageTimeout = 30 * time.Second
	// importClientTimeout bounds the shared client; the per-operation contexts
	// are what actually cut work off.
	importClientTimeout = 60 * time.Second

	// maxSitemapDocuments caps how many sitemap files one discovery reads,
	// index children included.
	maxSitemapDocuments = 6
	// maxDiscoveredPages caps the tree the wizard is handed.
	maxDiscoveredPages = 300
	// maxImportPages caps one import request — the pass has a budget, and a
	// user who wants the whole catalog imports again.
	maxImportPages = 40
	// maxImportPageBytes caps one fetched page (2 MiB of HTML is a huge
	// article, and the extractor is bounded anyway).
	maxImportPageBytes = 2 << 20
	// maxImportSitemapBytes bounds a sitemap document.
	maxImportSitemapBytes = 4 << 20
	// maxImportImageBytes is the library's own cap — an oversized picture
	// stays a remote reference.
	maxImportImageBytes = 2 << 20
)

// importUserAgent identifies the importer to the source site. robots.txt
// groups that name the product match it, and the same tokens are what
// parseRobots looks for.
const importUserAgent = "Interstorm-Sites-Import/1.0 (+https://github.com/InterstormPRO/interstorm)"

// importHTTP is the service's seam to the outbound HTTP client: production
// uses the SSRF-safe client (private, loopback and metadata addresses are
// refused at the dialer), tests answer from an httptest server on loopback.
type importHTTP interface {
	Do(req *http.Request) (*http.Response, error)
}

// WithImportHTTP replaces the import's outbound client. Optional: the default
// is netguard's safe client, wired in New.
func (s *Service) WithImportHTTP(client importHTTP) *Service {
	s.importHTTP = client
	return s
}

// -------------------------------------------------------------------------
// Discovery
// -------------------------------------------------------------------------

// DiscoverSiteImport reads the source's robots.txt and sitemaps and returns the
// page tree the wizard shows checkboxes for. Nothing is fetched beyond those
// documents, and every path robots.txt disallows is dropped here so the wizard
// never offers a page the import would refuse.
func (s *Service) DiscoverSiteImport(ctx context.Context, projectID, siteID uuid.UUID, rawURL string) ([]sitedom.SiteImportPage, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	origin, err := importOrigin(rawURL)
	if err != nil {
		return nil, err
	}
	discCtx, cancel := context.WithTimeout(ctx, discoverTimeout)
	found, err := s.discoverSource(discCtx, origin)
	cancel()
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		// A source that announces no sitemap is not necessarily pageless — a
		// JavaScript app answers its home page through the browser. The
		// fallback is best effort: whatever it cannot do (no ready site, no
		// environment, a failed render) reads as nothing discovered, and the
		// wizard offers the manual page list.
		fbCtx, fbCancel := context.WithTimeout(ctx, renderDiscoverTimeout)
		defer fbCancel()
		found, err = s.discoverByRender(fbCtx, site, origin)
		if err != nil {
			found = nil
		}
		if len(found) == 0 {
			return nil, sitedom.ErrImportNothingDiscovered
		}
	}
	return buildImportTree(found), nil
}

// discoveredPage is one importable page of the source, keyed by its path.
type discoveredPage struct {
	path  string
	url   string
	title string
}

// discoverSource walks robots.txt and the announced sitemaps. A source that
// publishes no sitemap yields an empty list — ErrImportNothingDiscovered —
// rather than a silent crawl: guessing which URLs a site considers pages is
// exactly what the sitemap is for.
func (s *Service) discoverSource(ctx context.Context, origin *url.URL) ([]discoveredPage, error) {
	policy := s.fetchRobots(ctx, origin)

	queue := policy.sitemaps
	if len(queue) == 0 {
		queue = []string{origin.String() + "/sitemap.xml"}
	}
	var (
		seenURL  = map[string]bool{}
		seenPath = map[string]bool{}
		out      []discoveredPage
		docsRead int
		lastErr  error
		blocked  int
	)
	for len(queue) > 0 && docsRead < maxSitemapDocuments && len(out) < maxDiscoveredPages {
		loc := queue[0]
		queue = queue[1:]
		if seenURL[loc] {
			continue
		}
		seenURL[loc] = true
		body, status, err := s.fetchRaw(ctx, loc, maxImportSitemapBytes)
		if err != nil {
			if status >= 400 && status < 500 {
				// A missing announced sitemap is not a failure of the call.
				continue
			}
			lastErr = err
			continue
		}
		docsRead++
		// The source's crawl-delay applies between reads, not before the first
		// one — robots.txt was already read moments ago.
		waitCrawlDelay(ctx, policy.crawlDelay)
		urls, indexes := parseSitemap(body)
		for _, child := range indexes {
			// One level of index is followed, and only to sitemaps of the same
			// origin — a sitemap that points the crawler elsewhere is not what
			// the user pointed this import at.
			if _, ok := originPath(child, origin); ok {
				queue = append(queue, child)
			}
		}
		for _, u := range urls {
			p, ok := originPath(u.Loc, origin)
			if !ok || seenPath[p] || !isImportablePath(p) {
				continue
			}
			// robots.txt decides what the product may read at all — including
			// what it offers the user to select.
			if !policy.allows(p) {
				blocked++
				continue
			}
			seenPath[p] = true
			out = append(out, discoveredPage{path: p, url: sourcePageURL(origin, u.Loc, p), title: u.title})
			if len(out) >= maxDiscoveredPages {
				break
			}
		}
	}
	if len(out) == 0 {
		// Nothing usable: a transport failure is reported as the source being
		// unreachable, a site that closed its announced pages to this importer as
		// a robots.txt refusal, and a site with no announced pages as nothing
		// discovered — the wizard reads the three differently.
		switch {
		case lastErr != nil:
			return nil, lastErr
		case blocked > 0:
			return nil, fmt.Errorf("%w: %s disallows importing its own sitemap", sitedom.ErrImportBlockedByRobots, origin.Host)
		}
		return nil, nil
	}
	return out, nil
}

// fetchRobots reads robots.txt. An absent or unreadable file means no rules —
// the honest reading of a site that declared nothing.
func (s *Service) fetchRobots(ctx context.Context, origin *url.URL) *robotsPolicy {
	body, status, err := s.fetchRaw(ctx, origin.String()+"/robots.txt", maxImportSitemapBytes)
	if err != nil || status < 200 || status > 299 {
		return &robotsPolicy{}
	}
	return parseRobots(string(body))
}

// buildImportTree turns a flat path list into the wizard's tree: depth from the
// segment count, parent from the nearest discovered ancestor, and the catalog
// kind for any path other pages live under.
func buildImportTree(found []discoveredPage) []sitedom.SiteImportPage {
	byPath := make(map[string]bool, len(found))
	for _, f := range found {
		byPath[f.path] = true
	}
	out := make([]sitedom.SiteImportPage, 0, len(found))
	for _, f := range found {
		segments := splitPath(f.path)
		page := sitedom.SiteImportPage{
			URL:   f.url,
			Path:  f.path,
			Title: importPageTitle(f),
			Depth: len(segments),
			Kind:  sitedom.ImportPageKindPage,
		}
		for i := len(segments) - 1; i > 0; i-- {
			ancestor := "/" + strings.Join(segments[:i], "/")
			if byPath[ancestor] {
				page.Parent = ancestor
				break
			}
		}
		out = append(out, page)
	}
	// A path other pages sit under is a catalog — the user may import the
	// section index without its contents (decision 13).
	for i := range out {
		if out[i].Path == "" {
			continue
		}
		for j := range out {
			if i != j && strings.HasPrefix(out[j].Path, out[i].Path+"/") {
				out[i].Kind = sitedom.ImportPageKindCatalog
				break
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Depth != out[j].Depth {
			return out[i].Depth < out[j].Depth
		}
		return out[i].Path < out[j].Path
	})
	return out
}

// importPageTitle names a node: the sitemap's own title when it carried one,
// else the last path segment, else "Home".
func importPageTitle(f discoveredPage) string {
	if f.title != "" {
		return f.title
	}
	segments := splitPath(f.path)
	if len(segments) > 0 {
		return humanizeSegment(segments[len(segments)-1])
	}
	return "Home"
}

// -------------------------------------------------------------------------
// Import requests
// -------------------------------------------------------------------------

// StartSiteImport writes the ledger row for the selected pages and starts the
// background pass. Validation happens here, on the request path: an off-site or
// oversized page list is the caller's mistake and answers as one, before any
// work exists to unwind.
func (s *Service) StartSiteImport(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.ImportSiteInput) (*sitedom.SiteImport, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	if site.Status != sitedom.StatusReady {
		return nil, sitedom.ErrSiteNotReady
	}
	origin, err := importOrigin(in.SourceURL)
	if err != nil {
		return nil, err
	}
	pages, err := importPageList(origin, in.Pages)
	if err != nil {
		return nil, err
	}
	mode := strings.TrimSpace(in.Mode)
	if mode == "" {
		mode = sitedom.ImportModeContent
	}
	if mode != sitedom.ImportModeContent && mode != sitedom.ImportModeHTML {
		return nil, sitedom.ErrImportModeInvalid
	}
	running, err := s.repo.HasRunningSiteImport(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if running {
		return nil, sitedom.ErrImportInFlight
	}

	now := s.now()
	imp := &sitedom.SiteImport{
		ID:         uuid.New(),
		SiteID:     site.ID,
		SourceURL:  origin.String(),
		Collection: strings.TrimSpace(in.Collection),
		// Explicit mode and status — the ledger's enum invariants, as on every
		// insert: a zero value would be rejected by the CHECK, never defaulted.
		Mode:       mode,
		Status:     sitedom.ImportStatusPending,
		TotalCount: len(pages),
		Pages:      make([]sitedom.SiteImportPageResult, 0, len(pages)),
		CreatedBy:  in.CreatedBy,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if err := s.repo.CreateSiteImport(ctx, imp); err != nil {
		return nil, err
	}

	// The pass runs on its own context: an HTTP client hanging up must not
	// cancel an import that is already halfway written into the workspace.
	go func() {
		passCtx, cancel := context.WithTimeout(context.Background(), importPassTimeout)
		defer cancel()
		s.runImportPass(passCtx, site, imp, pages)
	}()
	return imp, nil
}

// GetSiteImport returns one ledger row of the site. A row belonging to another
// site reads as missing — the same posture the deploy ledger takes.
func (s *Service) GetSiteImport(ctx context.Context, projectID, siteID, importID uuid.UUID) (*sitedom.SiteImport, error) {
	if _, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID); err != nil {
		return nil, err
	}
	imp, err := s.repo.FindSiteImportByID(ctx, importID)
	if err != nil {
		return nil, err
	}
	if imp.SiteID != siteID {
		return nil, sitedom.ErrImportNotFound
	}
	return imp, nil
}

// ListSiteImports returns one page of a site's import history, newest first.
func (s *Service) ListSiteImports(ctx context.Context, projectID, siteID uuid.UUID, limit, offset int) ([]*sitedom.SiteImport, error) {
	if _, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID); err != nil {
		return nil, err
	}
	return s.repo.ListSiteImports(ctx, siteID, limit, offset)
}

// importOrigin turns whatever the user pasted into an origin: a scheme is
// added when missing (the field reads like an address bar), and only public
// http(s) with a host survives. Everything past the host is dropped — the
// import crawls a site, not one of its pages.
func importOrigin(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, sitedom.ErrImportURLInvalid
	}
	if !strings.Contains(strings.ToLower(raw), "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", sitedom.ErrImportURLInvalid, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("%w: %q is not http or https", sitedom.ErrImportURLInvalid, raw)
	}
	if u.Host == "" || u.User != nil {
		return nil, sitedom.ErrImportURLInvalid
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Host)
	if !strings.Contains(host, ".") && !strings.Contains(host, ":") && host != "localhost" {
		return nil, fmt.Errorf("%w: %q is not a host", sitedom.ErrImportURLInvalid, raw)
	}
	return &url.URL{Scheme: scheme, Host: host}, nil
}

// importPageList validates the selected pages against the source origin: at
// least one, at most one pass worth, every one of them a page of that site.
// The result keeps the caller's order — the ledger report reads like the
// selection did — and each page keeps the host it was selected with, so a
// selection that names the site's "www." spelling is fetched from the "www."
// spelling. Duplicates are compared by path, which is what makes one page one
// page.
func importPageList(origin *url.URL, raw []string) ([]string, error) {
	seen := map[string]bool{}
	pages := make([]string, 0, len(raw))
	for _, item := range raw {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		p, ok := originPath(item, origin)
		if !ok || !isImportablePath(p) {
			return nil, fmt.Errorf("%w: %q is not a page of %s", sitedom.ErrImportPagesInvalid, item, origin.Host)
		}
		if seen[p] {
			continue
		}
		seen[p] = true
		pages = append(pages, sourcePageURL(origin, item, p))
	}
	if len(pages) == 0 {
		return nil, fmt.Errorf("%w: no pages were selected", sitedom.ErrImportPagesInvalid)
	}
	if len(pages) > maxImportPages {
		return nil, fmt.Errorf("%w: %d pages selected, the limit is %d", sitedom.ErrImportPagesInvalid, len(pages), maxImportPages)
	}
	return pages, nil
}

// sourcePageURL is the absolute URL one page of the source is read from: the
// origin's scheme, the host the source itself wrote and the normalized path.
//
// Keeping that host is the point. A site is commonly published under two
// spellings of one host, and only originPath decides whether a URL belongs to the
// site at all; once it says yes, the host the sitemap (or the user's selection)
// carried is the URL known to answer, while the origin's spelling may be the one
// that redirects or refuses. Rewriting the alias into the other spelling is how a
// perfectly good page list starts failing on hosts. A URL with no host of its own
// — a relative <loc> or a "/about" the user typed — has nothing to keep, so it
// joins the origin exactly as it always did.
func sourcePageURL(origin *url.URL, raw, p string) string {
	host := origin.Host
	if u, err := url.Parse(strings.TrimSpace(raw)); err == nil && u.Host != "" {
		host = u.Host
	}
	return origin.Scheme + "://" + host + p
}

// -------------------------------------------------------------------------
// Outbound reads
// -------------------------------------------------------------------------

// fetchRaw reads one URL. The error is always sitedom.ErrImportUnreachable —
// the source's availability is never this site's fault to explain — and the
// status travels with it so callers can tell "not there" from "not reachable"
// (a missing robots.txt is no rule, a refused page is a skipped page).
func (s *Service) fetchRaw(ctx context.Context, rawURL string, maxBytes int64) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("%w: %v", sitedom.ErrImportUnreachable, err)
	}
	req.Header.Set("User-Agent", importUserAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,text/plain;q=0.8,image/*;q=0.5,*/*;q=0.1")

	client := s.importHTTP
	if client == nil {
		client = netguard.NewSafeHTTPClient(importClientTimeout)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("%w: %v", sitedom.ErrImportUnreachable, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, resp.StatusCode, fmt.Errorf("%w: %s answered %s", sitedom.ErrImportUnreachable, rawURL, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("%w: reading %s: %v", sitedom.ErrImportUnreachable, rawURL, err)
	}
	if int64(len(body)) > maxBytes {
		return nil, resp.StatusCode, fmt.Errorf("%w: %s is larger than %d bytes", sitedom.ErrImportUnreachable, rawURL, maxBytes)
	}
	return body, resp.StatusCode, nil
}

// splitPath breaks a normalized path into its non-empty segments.
func splitPath(p string) []string {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	out := make([]string, 0, len(parts))
	for _, seg := range parts {
		if seg != "" {
			out = append(out, seg)
		}
	}
	return out
}
