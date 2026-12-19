package sitesvc

// The HTML import mode (block 5): route mirroring, base-tag handling and the
// same-origin asset rewrite. The localization runs against a loopback test
// server through the WithImportHTTP seam — the production client refuses
// loopback on purpose (see netguard).

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

func TestHTMLPagePath(t *testing.T) {
	cases := []struct {
		path string
		want string
		ok   bool
	}{
		{"", "src/pages/index.html", true},
		{"/", "src/pages/index.html", true},
		{"/about", "src/pages/about.html", true},
		{"/blog/intro", "src/pages/blog/intro.html", true},
		{"/about/", "src/pages/about.html", true},
		{"/../etc/passwd", "", false},
		{"/a b", "", false},
		{"/%2e%2e", "", false},
	}
	for _, c := range cases {
		got, ok := htmlPagePath(c.path)
		if ok != c.ok || (c.ok && got != c.want) {
			t.Errorf("htmlPagePath(%q) = %q, %v; want %q, %v", c.path, got, ok, c.want, c.ok)
		}
	}
}

func TestStarterRouteCollisions(t *testing.T) {
	got := starterRouteCollisions("src/pages/about.html")
	want := []string{"src/pages/about.astro", "src/pages/about.md", "src/pages/about.mdx"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got %v, want %v", got, want)
		}
	}
}

func TestExtractBaseTag(t *testing.T) {
	html := `<html><head><base href="/docs/"><title>x</title></head></html>`
	base, out := extractBaseTag(html, "https://example.com/page")
	if base.String() != "https://example.com/docs/" {
		t.Errorf("base = %q, want the resolved href", base)
	}
	if strings.Contains(out, "<base") {
		t.Error("the base tag must be removed from the mirrored page")
	}
	// No base tag: the page URL itself is the resolution base.
	base, out = extractBaseTag("<html><body>hi</body></html>", "https://example.com/a/b")
	if base.String() != "https://example.com/a/b" {
		t.Errorf("base = %q, want the page URL", base)
	}
	if out != "<html><body>hi</body></html>" {
		t.Error("a page without a base tag must travel untouched")
	}
}

func TestLocalizeHTMLAssets(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "asset-body")
	}))
	defer srv.Close()

	svc, _, _ := importReadyService(t, nil)
	svc.WithImportHTTP(srv.Client())

	base, err := url.Parse(srv.URL + "/page")
	if err != nil {
		t.Fatalf("base URL: %v", err)
	}
	st := &htmlImportState{
		assets:     map[string]string{},
		relTaken:   map[string]bool{},
		assetsLeft: maxImportHTMLAssetsTotal,
		written:    map[string]bool{},
	}
	html := `<html><head>` +
		`<script src="/assets/app.js"></script>` +
		`<link rel="stylesheet" href="/css/site.css">` +
		`<link rel="icon" href="/favicon.ico">` +
		`<img src="/img/a.png" srcset="/img/a.png 1x, /img/b.png 2x">` +
		`<style>.x { background: url(/img/bg.png); }</style>` +
		`</head><body>` +
		`<script src="https://cdn.other.example/lib.js"></script>` +
		`</body></html>`

	out := svc.localizeHTMLAssets(context.Background(), base, html, st)

	// Same-origin references point at the localized copies — the originals,
	// quoted exactly as they were written, are gone.
	if strings.Contains(out, `src="/assets/app.js"`) || strings.Contains(out, `src="/img/a.png"`) {
		t.Errorf("same-origin references must be rewritten:\n%s", out)
	}
	if !strings.Contains(out, `src="/paca-imported/`) {
		t.Errorf("no localized script path in output:\n%s", out)
	}
	// Third-party origins stay absolute.
	if !strings.Contains(out, "https://cdn.other.example/lib.js") {
		t.Error("off-origin scripts must stay absolute")
	}
	// Every localized asset travels with the page under the imported prefix.
	if len(st.fresh) == 0 {
		t.Fatal("no assets collected")
	}
	for _, a := range st.fresh {
		if !strings.HasPrefix(a.Path, "paca-imported/") {
			t.Errorf("asset path %q must sit under paca-imported/", a.Path)
		}
	}
	// The stylesheet link was rewritten to its localized copy.
	if !strings.Contains(out, `href="/paca-imported/`) {
		t.Errorf("stylesheet link must point at the localized copy:\n%s", out)
	}
}

func TestStartSiteImportModeValidation(t *testing.T) {
	svc, _, site := importReadyService(t, nil)
	_, err := svc.StartSiteImport(context.Background(), site.ProjectID, site.ID, sitedom.ImportSiteInput{
		SourceURL: "https://example.com",
		Pages:     []string{"/about"},
		Mode:      "pdf",
	})
	if err == nil || !strings.Contains(err.Error(), sitedom.ErrImportModeInvalid.Error()) {
		t.Fatalf("mode validation failed: %v", err)
	}
}
