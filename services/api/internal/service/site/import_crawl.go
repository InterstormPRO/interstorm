package sitesvc

// The source site's own publishing rules (growth-plan slice L, decision 13):
// robots.txt is honored — the product reads it and refuses the paths it
// disallows rather than bypassing them — and the page list comes from the
// sitemaps the source announces. Both parsers are deliberately small: they
// implement the parts of RFC 9309 and the sitemap protocol a page import needs
// (rule precedence with wildcards, <loc> sets, one level of sitemap index), not
// every extension either document may carry.

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/xml"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// robotsUserAgents are the tokens a robots.txt group may name for this
// importer: the wildcard, plus the product's own names for deployments that
// spelled the crawler out explicitly.
var robotsUserAgents = []string{"paca", "interstorm"}

// robotsRule is one Allow/Disallow line, pre-split on '*' for matching.
type robotsRule struct {
	// pattern is the raw value; its length is the specificity the spec ranks
	// conflicting rules by.
	pattern string
	allow   bool
	exact   bool
	parts   []string
}

// robotsPolicy is the parsed file: the rules that apply to this importer, the
// sitemaps it announced and its crawl delay.
type robotsPolicy struct {
	rules      []robotsRule
	sitemaps   []string
	crawlDelay time.Duration
}

// parseRobots reads a robots.txt body. Records are grouped as the spec says:
// a run of user-agent lines followed by their rules; a rule set applies to
// this importer when one of its group's tokens is '*' or names the product.
func parseRobots(body string) *robotsPolicy {
	p := &robotsPolicy{}
	var (
		matches  bool
		inAgents = true // the file may open with a comment run before any group
		sawGroup bool
	)
	for _, raw := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		if comment, _, found := strings.Cut(value, "#"); found {
			value = strings.TrimSpace(comment)
		}
		switch key {
		case "user-agent":
			if !inAgents || !sawGroup {
				// A new record: the rules that follow start from scratch.
				matches = false
				inAgents = true
				sawGroup = true
			}
			token := strings.ToLower(value)
			if token == "*" || containsAny(token, robotsUserAgents) {
				matches = true
			}
		case "allow", "disallow":
			inAgents = false
			if !matches || value == "" {
				continue
			}
			p.rules = append(p.rules, newRobotsRule(value, key == "allow"))
		case "sitemap":
			if value != "" {
				p.sitemaps = append(p.sitemaps, value)
			}
		case "crawl-delay":
			if secs, err := strconv.ParseFloat(value, 64); err == nil && secs > 0 {
				p.crawlDelay = time.Duration(secs * float64(time.Second))
			}
		}
	}
	return p
}

func newRobotsRule(pattern string, allow bool) robotsRule {
	r := robotsRule{pattern: pattern, allow: allow}
	if strings.HasSuffix(pattern, "$") {
		r.exact = true
		pattern = strings.TrimSuffix(pattern, "$")
	}
	r.parts = strings.Split(pattern, "*")
	return r
}

// matches reports whether a path falls under the rule.
func (r robotsRule) matches(path string) bool {
	rest := path
	for i, part := range r.parts {
		if part == "" {
			continue
		}
		if i == 0 {
			if !strings.HasPrefix(rest, part) {
				return false
			}
			rest = rest[len(part):]
			continue
		}
		idx := strings.Index(rest, part)
		if idx < 0 {
			return false
		}
		rest = rest[idx+len(part):]
	}
	return !r.exact || rest == ""
}

// allows reports whether robots.txt lets this importer read a path. The most
// specific matching rule wins, which is the spec's precedence; a file with no
// applicable rule allows everything.
func (p *robotsPolicy) allows(path string) bool {
	if p == nil {
		return true
	}
	best := -1
	allowed := true
	for _, r := range p.rules {
		if !r.matches(path) {
			continue
		}
		if n := len(r.pattern); n > best {
			best, allowed = n, r.allow
		}
	}
	return allowed
}

// anyPageAllowed reports whether robots.txt lets the importer read at least one
// of the selected page URLs. An import of a fully disallowed site is refused as
// a whole rather than fetching nothing forty times and calling it a success.
func anyPageAllowed(policy *robotsPolicy, origin *url.URL, pages []string) bool {
	for _, page := range pages {
		if p, ok := originPath(page, origin); ok && policy.allows(p) {
			return true
		}
	}
	return false
}

// containsAny reports whether s carries one of the needles.
func containsAny(s string, needles []string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}

// -------------------------------------------------------------------------
// sitemaps
// -------------------------------------------------------------------------

// sitemapDoc covers both shapes one sitemap URL can answer with: a <urlset>
// of pages and a <sitemapindex> of child sitemaps. The root element is not
// matched on purpose — the two shapes are told apart by their children, and
// Go's decoder reads a struct tag's second word as a namespace, which is not
// what a document's own <urlset xmlns=…> declares. Field tags name local names
// only, so an extension element spelled <image:title> reads as a child named
// "title" whatever namespace its prefix is bound to.
type sitemapDoc struct {
	URLs     []sitemapURL `xml:"url"`
	Sitemaps []sitemapRef `xml:"sitemap"`
}

type sitemapURL struct {
	Loc string `xml:"loc"`
	// Images are the image-extension entries the sitemap attaches to this page.
	// The first titled one names the node better than the path does.
	Images []sitemapImage `xml:"image"`
	// title is filled in by parseSitemap, not decoded: the caption lives on the
	// picture entry, and a page with three of them still has one title.
	title string
}

type sitemapImage struct {
	Title string `xml:"title"`
}

type sitemapRef struct {
	Loc string `xml:"loc"`
}

// parseSitemap decodes one sitemap document. A body that is neither shape is
// reported as an empty document rather than an error — one dead candidate in a
// robots-announced list must not fail the whole discovery.
func parseSitemap(body []byte) (urls []sitemapURL, indexes []string) {
	body = maybeGunzip(body)
	if len(body) == 0 {
		return nil, nil
	}
	var doc sitemapDoc
	if err := xml.Unmarshal(body, &doc); err != nil {
		return nil, nil
	}
	for _, u := range doc.URLs {
		loc := strings.TrimSpace(u.Loc)
		if loc == "" {
			continue
		}
		u.title = sitemapImageTitle(u.Images)
		urls = append(urls, u)
	}
	for _, s := range doc.Sitemaps {
		if loc := strings.TrimSpace(s.Loc); loc != "" {
			indexes = append(indexes, loc)
		}
	}
	return urls, indexes
}

// sitemapImageTitle is the caption a page's pictures carry: the first non-empty
// one, since a page that lists three images still has one title worth showing.
func sitemapImageTitle(images []sitemapImage) string {
	for _, img := range images {
		if title := strings.TrimSpace(img.Title); title != "" {
			return title
		}
	}
	return ""
}

// maxGunzipSitemap bounds a decompressed sitemap: the fetch capped the body, and
// a zip bomb must not get a second, uncapped budget here.
const maxGunzipSitemap = 8 << 20

// gzipMagic is the two-byte signature every gzip stream starts with — the only
// check a compressed body needs, since .xml.gz is served with a dozen different
// content types and often without Content-Encoding at all.
var gzipMagic = []byte{0x1f, 0x8b}

// maybeGunzip unpacks a compressed sitemap body and returns it; anything that is
// not gzip, or that fails to decompress, is handed back untouched so the caller
// reports the document as unreadable rather than as a crash.
func maybeGunzip(body []byte) []byte {
	if !bytes.HasPrefix(body, gzipMagic) {
		return body
	}
	zr, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		return body
	}
	defer func() { _ = zr.Close() }()
	out, err := io.ReadAll(io.LimitReader(zr, maxGunzipSitemap))
	if err != nil || len(out) == 0 {
		return body
	}
	return out
}

// maxCrawlDelay bounds a source's declared crawl-delay: the value is a request,
// not a licence to hold one import pass open for a minute per read.
var maxCrawlDelay = 5 * time.Second

// waitCrawlDelay sleeps the source's crawl-delay between reads. Honoring
// robots.txt is both halves of the rule: refuse what it disallows and slow down
// to what it asks for. A cancelled context stops the wait, not the pass.
func waitCrawlDelay(ctx context.Context, delay time.Duration) {
	if delay <= 0 {
		return
	}
	if delay > maxCrawlDelay {
		delay = maxCrawlDelay
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

// siteHostKey is the spelling one host is compared under: lowercase, without a
// trailing dot (the absolute form DNS itself carries, and a sitemap sometimes
// repeats) and without a leading "www." — the one alias a site publishes twice
// while being the same site. Stripping a prefix rather than matching a suffix is
// what keeps this an equality test: "interstorm.ru.evil.example" reduces to
// itself, not to "interstorm.ru", so it stays off-origin.
//
// A port is part of the key, because url.URL.Host carries it: a sitemap that
// points at another port is a different server, and the import does not get to
// assume otherwise.
func siteHostKey(host string) string {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	return strings.TrimPrefix(host, "www.")
}

// sameSiteHost reports whether two host:port spellings name the same site, which
// for a page import means: identical once the www alias and a trailing dot are
// dropped.
func sameSiteHost(a, b string) bool {
	return siteHostKey(a) == siteHostKey(b)
}

// originPath normalizes a discovered <loc> into the tree's key: the URL path
// without a query or fragment, no trailing slash, "" for the site root. A path
// is what the wizard compares, what robots.txt rules are matched against and
// what the entry name is derived from, so two spellings of one page must
// collapse to one key. off-origin links are refused (ok=false) — the import
// crawls the site the user pointed at, never the whole web through it. Only the
// host decides that: a sitemap that spells its own origin with the other scheme
// is still this site, and every URL the import builds is rebuilt on the origin's
// scheme anyway. The host comparison is sameSiteHost, so a site whose sitemap
// lives on www while the user typed the bare domain (or the other way round) is
// still one site rather than an import that announces no pages at all.
func originPath(raw string, origin *url.URL) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", false
	}
	if u.Host != "" && !sameSiteHost(u.Host, origin.Host) {
		return "", false
	}
	p := strings.TrimSuffix(u.Path, "/")
	if p != "" && !strings.HasPrefix(p, "/") {
		p = "/" + p // a relative <loc> still describes a path of this origin
	}
	return p, true
}

// nonPageExt are the files a sitemap sometimes lists that are not pages to
// import — the crawler skips them instead of fetching a binary.
var nonPageExt = []string{
	".pdf", ".zip", ".gz", ".tar", ".rar", ".jpg", ".jpeg", ".png", ".gif",
	".webp", ".avif", ".svg", ".ico", ".css", ".js", ".json", ".xml", ".mp4",
	".webm", ".mp3", ".woff", ".woff2", ".ttf", ".otf", ".ics", ".exe", ".dmg",
}

// isImportablePath reports whether a discovered path looks like a document the
// extractor can read. The check is a deny-list on purpose: a page is
// unrecognizably named more often than it is a binary, so an unknown
// extension stays importable and a failed fetch is reported per page.
func isImportablePath(p string) bool {
	return !hasAnySuffix(strings.ToLower(p), nonPageExt)
}

// hasAnySuffix reports whether s ends with one of the needles.
func hasAnySuffix(s string, needles []string) bool {
	for _, n := range needles {
		if strings.HasSuffix(s, n) {
			return true
		}
	}
	return false
}
