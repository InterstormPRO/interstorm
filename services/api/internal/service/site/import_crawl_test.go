package sitesvc

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/url"
	"testing"
	"time"
)

// -------------------------------------------------------------------------
// robots.txt
// -------------------------------------------------------------------------

func TestParseRobotsAppliesPrecedenceAndAnnouncements(t *testing.T) {
	p := parseRobots("" +
		"# the site's own note\n" +
		"User-agent: *\r\n" +
		"Disallow: /private/\r\n" +
		"Allow: /private/public.html\r\n" +
		"Crawl-delay: 2\r\n" +
		"Sitemap: https://example.com/sitemap.xml\r\n")

	if !p.allows("/") {
		t.Error("the front page must be allowed")
	}
	if p.allows("/private/secret") {
		t.Error("/private/ must be disallowed")
	}
	// The longer, explicit Allow wins over the shorter Disallow — RFC 9309's
	// precedence, and the reason a plain prefix list is not enough.
	if !p.allows("/private/public.html") {
		t.Error("the more specific Allow must win")
	}
	if len(p.sitemaps) != 1 || p.sitemaps[0] != "https://example.com/sitemap.xml" {
		t.Fatalf("sitemaps = %v", p.sitemaps)
	}
	if p.crawlDelay != 2*time.Second {
		t.Fatalf("crawlDelay = %v, want 2s", p.crawlDelay)
	}
}

func TestParseRobotsWildcardsAndExactAnchors(t *testing.T) {
	p := parseRobots("User-agent: paca-bot\nDisallow: /*.pdf$\nDisallow: /search?q=\n")

	if p.allows("/files/report.pdf") {
		t.Error("the wildcard rule must block a pdf")
	}
	// The '$' anchors the pattern: a file that merely starts like one is fine.
	if !p.allows("/files/report.pdfx") {
		t.Error("an exact-anchored rule must not over-match")
	}
	if p.allows("/search?q=rubber") {
		t.Error("the query-prefix rule must block the search page")
	}
}

func TestParseRobotsIgnoresOtherRecords(t *testing.T) {
	p := parseRobots("User-agent: googlebot\nDisallow: /\n\nUser-agent: *\nDisallow: /tmp/\n")

	if !p.allows("/") {
		t.Error("another crawler's record must not apply to this one")
	}
	if p.allows("/tmp/a") {
		t.Error("the wildcard record's rule must apply")
	}
}

// An absent robots.txt is no rule: everything is allowed.
func TestParseRobotsEmptyAllowsEverything(t *testing.T) {
	p := parseRobots("")
	if !p.allows("/anything/at/all") {
		t.Fatal("no rules must mean no restrictions")
	}
	// Disallow: with no value is the spec's "allow everything" too.
	if !parseRobots("User-agent: *\nDisallow:\n").allows("/x") {
		t.Fatal("an empty Disallow must allow everything")
	}
}

// -------------------------------------------------------------------------
// sitemaps
// -------------------------------------------------------------------------

func TestParseSitemapReadsNamespacedUrlset(t *testing.T) {
	urls, indexes := parseSitemap([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"
        xmlns:image="http://www.google.com/schemas/sitemap-image/1.1">
  <url>
    <loc>https://example.com/</loc>
    <lastmod>2026-01-02</lastmod>
  </url>
  <url>
    <loc>https://example.com/blog/hello</loc>
    <image:image>
      <image:loc>https://example.com/hello.png</image:loc>
      <image:title>Hello world</image:title>
    </image:image>
  </url>
</urlset>`))

	if len(indexes) != 0 {
		t.Fatalf("indexes = %v, want none", indexes)
	}
	if len(urls) != 2 {
		t.Fatalf("urls = %d, want 2", len(urls))
	}
	if urls[0].Loc != "https://example.com/" || urls[0].title != "" {
		t.Fatalf("first url = %+v", urls[0])
	}
	// The image extension's title names the node better than the path does.
	if urls[1].title != "Hello world" {
		t.Fatalf("title = %q, want the image:title", urls[1].title)
	}
}

func TestParseSitemapReadsIndex(t *testing.T) {
	urls, indexes := parseSitemap([]byte(`<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
  <sitemap><loc>https://example.com/sitemap-posts.xml</loc></sitemap>
  <sitemap><loc>https://cdn.example.com/sitemap-images.xml</loc></sitemap>
</sitemapindex>`))

	if len(urls) != 0 {
		t.Fatalf("urls = %d, want none", len(urls))
	}
	if len(indexes) != 2 {
		t.Fatalf("indexes = %v", indexes)
	}
}

func TestParseSitemapUnpacksGzip(t *testing.T) {
	var packed bytes.Buffer
	zw := gzip.NewWriter(&packed)
	if _, err := zw.Write([]byte(`<urlset><url><loc>https://example.com/a</loc></url></urlset>`)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	urls, _ := parseSitemap(packed.Bytes())
	if len(urls) != 1 || urls[0].Loc != "https://example.com/a" {
		t.Fatalf("urls = %+v, want the gzipped entry", urls)
	}
}

// A dead candidate in a robots-announced list is an empty document, not a failed
// discovery: one broken file must not lose the pages the other files carry.
func TestParseSitemapGarbageIsEmpty(t *testing.T) {
	for _, body := range []string{"", "<html><body>not xml", "<urlset><unclosed>"} {
		urls, indexes := parseSitemap([]byte(body))
		if len(urls) != 0 || len(indexes) != 0 {
			t.Errorf("parseSitemap(%q) = %v/%v, want empty", body, urls, indexes)
		}
	}
}

// -------------------------------------------------------------------------
// paths
// -------------------------------------------------------------------------

func TestOriginPathNormalizesAndRefusesOffSite(t *testing.T) {
	origin := &url.URL{Scheme: "https", Host: "example.com"}
	cases := []struct {
		raw  string
		path string
		ok   bool
	}{
		{"https://example.com/", "", true},
		{"https://example.com", "", true},
		{"https://example.com/about/", "/about", true},
		{"https://example.com/blog/post?utm=1#x", "/blog/post", true},
		{"/plain.html", "/plain.html", true},
		{"plain.html", "/plain.html", true},
		{"https://EXAMPLE.com/Up", "/Up", true},
		{"https://evil.example.com/about", "", false},
		{"http://example.com/about", "/about", true},
		{"//other.example.com/about", "", false},
	}
	for _, c := range cases {
		p, ok := originPath(c.raw, origin)
		if ok != c.ok || p != c.path {
			t.Errorf("originPath(%q) = %q,%v, want %q,%v", c.raw, p, ok, c.path, c.ok)
		}
	}
}

// TestSiteHostKeyCollapsesOnlyTheAlias is the whole of the www/apex rule: one
// host spelled two ways must compare equal, and a name that merely ends with the
// site's own must not.
func TestSiteHostKeyCollapsesOnlyTheAlias(t *testing.T) {
	same := [][2]string{
		{"example.com", "www.example.com"},
		{"WWW.Example.COM", "example.com"},
		{"example.com.", "www.example.com."},
		{"example.com:8080", "www.example.com:8080"},
		{"www.example.com", "www.example.com"},
	}
	for _, pair := range same {
		if !sameSiteHost(pair[0], pair[1]) {
			t.Errorf("sameSiteHost(%q, %q) = false, want true", pair[0], pair[1])
		}
	}

	// Every one of these is a different server, and the first two are the shapes
	// a look-alike domain takes: a suffix match would wave them through.
	different := [][2]string{
		{"example.com", "example.com.evil.example"},
		{"example.com", "www.example.com.evil.example"},
		{"example.com", "evil.example"},
		{"example.com", "blog.example.com"},
		{"example.com", "example.com:8443"},
		{"example.com", ""},
	}
	for _, pair := range different {
		if sameSiteHost(pair[0], pair[1]) {
			t.Errorf("sameSiteHost(%q, %q) = true, want false", pair[0], pair[1])
		}
	}
}

// TestOriginPathAcceptsTheAliasHost covers the failure the user actually hit: the
// site answers on www while the source box says the bare domain, so every
// announced <loc> used to be refused and the import announced no pages at all.
func TestOriginPathAcceptsTheAliasHost(t *testing.T) {
	apex := &url.URL{Scheme: "https", Host: "interstorm.ru"}
	cases := []struct {
		raw  string
		path string
		ok   bool
	}{
		{"https://www.interstorm.ru/about", "/about", true},
		{"https://WWW.InterStorm.ru/about/", "/about", true},
		{"https://interstorm.ru./contact", "/contact", true},
		// A child sitemap spelled with the alias is still this site's sitemap.
		{"https://www.interstorm.ru/sitemap-1.xml", "/sitemap-1.xml", true},
		{"https://interstorm.ru.evil.example/about", "", false},
		{"https://www.interstorm.ru.evil.example/about", "", false},
		{"https://evil.example/about", "", false},
		{"https://www.evil.example/about", "", false},
	}
	for _, c := range cases {
		p, ok := originPath(c.raw, apex)
		if ok != c.ok || p != c.path {
			t.Errorf("originPath(%q) = %q,%v, want %q,%v", c.raw, p, ok, c.path, c.ok)
		}
	}

	// The alias works both ways round: an origin typed as www still owns the
	// bare-domain URLs.
	withWww := &url.URL{Scheme: "https", Host: "www.interstorm.ru"}
	if _, ok := originPath("https://interstorm.ru/about", withWww); !ok {
		t.Error("the bare domain must be this site too when the origin says www")
	}
	// A port is part of the host, so it is still checked.
	if _, ok := originPath("http://localhost:3000/x", &url.URL{Scheme: "http", Host: "localhost:3001"}); ok {
		t.Error("another port is another server")
	}
}

func TestIsImportablePathSkipsBinaries(t *testing.T) {
	importable := []string{"/", "/about", "/blog/post", "/page.html", "/weird-handler"}
	for _, p := range importable {
		if !isImportablePath(p) {
			t.Errorf("isImportablePath(%q) = false, want true", p)
		}
	}
	skipped := []string{"/a.pdf", "/big.PNG", "/archive.zip", "/track.mp3", "/app.js", "/data.json"}
	for _, p := range skipped {
		if isImportablePath(p) {
			t.Errorf("isImportablePath(%q) = true, want false", p)
		}
	}
}

// -------------------------------------------------------------------------
// crawl pacing
// -------------------------------------------------------------------------

func TestWaitCrawlDelayIsBoundedAndCancellable(t *testing.T) {
	// No delay means no wait at all.
	done := make(chan struct{})
	go func() { waitCrawlDelay(context.Background(), 0); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("a zero delay must not wait")
	}

	// A cancelled context cuts the wait short.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	started := time.Now()
	waitCrawlDelay(ctx, time.Hour)
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("a cancelled wait took %v", elapsed)
	}
}
