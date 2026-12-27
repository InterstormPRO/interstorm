package sitesvc

// The HTML import mode (block 5): route mirroring, base-tag handling and the
// same-origin asset rewrite. The localization runs against a loopback test
// server through the WithImportHTTP seam — the production client refuses
// loopback on purpose (see netguard).

import (
	"context"
	"encoding/base64"
	"encoding/json"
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

// -------------------------------------------------------------------------
// The render inside the mirror (slice D, decisions D3/D4)
// -------------------------------------------------------------------------

// htmlRenderAnswer is render.mjs's 'capture' reply for a mirrored page, written
// with the test source's own addresses so the mirror's same-origin rules apply.
func htmlRenderAnswer(t *testing.T, src *importSource, html string, resources []map[string]any, apiOrigins []string) string {
	t.Helper()
	out, err := json.Marshal(map[string]any{
		"ok":         true,
		"html":       html,
		"finalUrl":   src.URL + "/about",
		"status":     200,
		"resources":  resources,
		"origins":    []string{"https://api.other.example"},
		"apiOrigins": apiOrigins,
		"errors":     []map[string]any{{"type": "console", "text": "a deprecation"}},
	})
	if err != nil {
		t.Fatalf("render fixture: %v", err)
	}
	return string(out)
}

// htmlEnvs answers the two scripts a mirrored page runs besides the render.
func htmlEnvs(t *testing.T, answer string) *fakeContentEnvs {
	t.Helper()
	return &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(script string) (string, int, error){
			nodeScript("render.mjs"): func(string) (string, int, error) { return answer, 0, nil },
			nodeScript("import-html.mjs"): func(string) (string, int, error) {
				return `{"ok":true,"htmlPath":"src/pages/about.html","assets":2,"replaced":0}`, 0, nil
			},
		},
	}
}

// mirrorOnePage runs the html pass over one page of src and returns its result
// together with the payload the workspace script was handed.
func mirrorOnePage(t *testing.T, src *importSource, envs *fakeContentEnvs) (sitedom.SiteImportPageResult, importHTMLPayload) {
	t.Helper()
	svc, _, site := importReadyService(t, envs)
	origin, err := url.Parse(src.URL)
	if err != nil {
		t.Fatalf("origin: %v", err)
	}
	st := &htmlImportState{
		assets:     map[string]string{},
		relTaken:   map[string]bool{},
		assetsLeft: maxImportHTMLAssetsTotal,
		written:    map[string]bool{},
	}
	res := svc.importOneHTMLPage(context.Background(), site, runningEnv(), "/repo", origin, st, src.URL+"/about")

	var payload importHTMLPayload
	for _, c := range envs.copySnapshot() {
		raw, ok := c.files[importHTMLStagingName]
		if !ok {
			continue
		}
		decoded, err := base64.StdEncoding.DecodeString(string(raw))
		if err != nil {
			t.Fatalf("the mirrored payload is not base64: %v", err)
		}
		if err := json.Unmarshal(decoded, &payload); err != nil {
			t.Fatalf("the mirrored payload is not JSON: %v", err)
		}
	}
	if payload.HTMLPath == "" {
		t.Fatalf("the page never landed as an upload: %s", copySummary(envs.copySnapshot()))
	}
	return res, payload
}

// A page the source served complete is mirrored as it was written: its own
// markup, its own scripts, and the chunks its runtime downloaded riding along at
// the paths they will be asked for.
func TestHTMLImportKeepsAServerPageOwnMarkup(t *testing.T) {
	src := newImportSource(t)
	prose := strings.Repeat("The company ships small tools for teams that release every week. ", 6)
	src.files["/about"] = `<html><head><title>About</title></head><body>` +
		`<h1>About</h1><p>` + prose + `</p><script src="/assets/app.js"></script></body></html>`
	src.files["/assets/app.js"] = "console.log('app')"
	src.files["/assets/chunk-7.js"] = "console.log('chunk')"
	answer := htmlRenderAnswer(t, src,
		strings.Replace(src.files["/about"], "</body>", "<p>Line the app added.</p></body>", 1),
		[]map[string]any{
			{"url": src.URL + "/assets/app.js", "kind": "script", "status": 200, "sameOrigin": true, "dynamic": false},
			{"url": src.URL + "/assets/chunk-7.js", "kind": "script", "status": 200, "sameOrigin": true, "dynamic": true},
			{"url": "https://api.other.example/v1/me", "kind": "xhr", "status": 200, "sameOrigin": false, "dynamic": true},
		}, []string{"https://api.other.example"})

	res, payload := mirrorOnePage(t, src, htmlEnvs(t, answer))
	if res.Error != "" {
		t.Fatalf("page error = %q", res.Error)
	}
	if res.HTMLPath != "src/pages/about.html" || !res.Rendered {
		t.Fatalf("report = %+v", res)
	}
	if res.Report == nil || res.Report.Mode != "server" || res.Warning != "" {
		t.Fatalf("report = %+v, warning = %q", res.Report, res.Warning)
	}
	if !strings.Contains(payload.PageHTML, "The company ships small tools") {
		t.Errorf("the served markup was rewritten:\n%s", payload.PageHTML)
	}
	if !strings.Contains(payload.PageHTML, "<script") {
		t.Errorf("a server page keeps its runtime: the page works, and mirroring it must not break it")
	}
	if !strings.Contains(payload.PageHTML, "/paca-imported/") {
		t.Errorf("the markup's own script was not localized:\n%s", payload.PageHTML)
	}
	// The dynamic chunk exists nowhere in the markup: the browser is the only
	// witness, so it is mirrored at the path the page's JavaScript will ask for.
	var mirrored *importedAsset
	for i := range payload.Assets {
		if payload.Assets[i].Mirror {
			mirrored = &payload.Assets[i]
		}
	}
	if mirrored == nil || mirrored.Path != "assets/chunk-7.js" {
		t.Fatalf("mirrored assets = %+v", payload.Assets)
	}
	if strings.Contains(payload.PageHTML, "chunk-7") {
		t.Error("a manifest resource must not be injected into markup that never asked for it")
	}
}

// The other branch: markup that was only a mount point is mirrored as the DOM
// the browser produced, without the app's runtime — which would only call a
// source API the mirrored site has no business reaching.
func TestHTMLImportMirrorsTheRenderedDOMOfAShell(t *testing.T) {
	src := newImportSource(t)
	src.files["/about"] = `<html><head><title>About</title><script src="/assets/app.js"></script></head>` +
		`<body><div id="root"></div></body></html>`
	src.files["/assets/app.js"] = "console.log('app')"
	rendered := `<html><head><title>About</title></head><body>` +
		`<h1>Built by the app</h1><p>The prose only exists after JavaScript ran.</p>` +
		`<script src="/assets/app.js"></script>` +
		`<script type="application/ld+json">{"@type":"Organization"}</script>` +
		`</body></html>`
	answer := htmlRenderAnswer(t, src, rendered, []map[string]any{
		{"url": src.URL + "/assets/app.js", "kind": "script", "status": 200, "sameOrigin": true, "dynamic": false},
		{"url": "https://api.other.example/v1/me", "kind": "xhr", "status": 200, "sameOrigin": false, "dynamic": true},
	}, []string{"https://api.other.example"})

	res, payload := mirrorOnePage(t, src, htmlEnvs(t, answer))
	if res.Error != "" {
		t.Fatalf("page error = %q", res.Error)
	}
	if res.Report == nil || res.Report.Mode != "client" {
		t.Fatalf("report = %+v, want the shell named as a client page", res.Report)
	}
	if !strings.Contains(res.Warning, "JavaScript") || !strings.Contains(res.Warning, "1 external API origin") {
		t.Errorf("warning = %q, want the shell and its API dependency named", res.Warning)
	}
	if len(res.Report.APIOrigins) != 1 || len(res.Report.Errors) != 1 {
		t.Errorf("report = %+v", res.Report)
	}
	if !strings.Contains(payload.PageHTML, "Built by the app") {
		t.Errorf("the rendered DOM is what must be mirrored:\n%s", payload.PageHTML)
	}
	if strings.Contains(payload.PageHTML, "/assets/app.js") {
		t.Errorf("the app's runtime must be stripped:\n%s", payload.PageHTML)
	}
	if !strings.Contains(payload.PageHTML, "application/ld+json") {
		t.Errorf("structured data is content, not code:\n%s", payload.PageHTML)
	}
}

// No browser, no verdict: the page is mirrored exactly the way the import
// mirrored it before the render existed, and the row says the render failed.
func TestHTMLImportDegradesWithoutTheBrowser(t *testing.T) {
	src := newImportSource(t)
	src.files["/about"] = `<html><head><title>About</title></head><body><h1>About</h1><p>Served text.</p></body></html>`
	src.files["/site.css"] = "body{}"
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(script string) (string, int, error){
			nodeScript("import-html.mjs"): func(string) (string, int, error) {
				return `{"ok":true,"htmlPath":"src/pages/about.html","assets":0,"replaced":0}`, 0, nil
			},
		},
	}

	res, payload := mirrorOnePage(t, src, envs)
	if res.Error != "" {
		t.Fatalf("a missing browser must not lose the page: %q", res.Error)
	}
	if res.Rendered {
		t.Error("rendered = true for a page no browser read")
	}
	if res.Report == nil || !res.Report.RenderFailed || res.Report.RenderError == "" || res.Report.Mode != "server" {
		t.Fatalf("report = %+v, want the degradation named", res.Report)
	}
	if !strings.Contains(payload.PageHTML, "Served text.") {
		t.Errorf("the static markup must still be mirrored:\n%s", payload.PageHTML)
	}
}
