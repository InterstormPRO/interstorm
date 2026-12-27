package sitesvc

// The render decision (slice D, decisions D1/D3/D4): every imported page is read
// through the browser, the capture answer is what the pass builds its report
// from, and the shell's own shape decides which markup the html mode mirrors.
// A render that fails degrades the page to its static read — it never fails the
// import.

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	"github.com/InterstormPRO/interstorm/services/api/internal/webfetch"
)

// captureJSON is one render.mjs 'capture' answer, in the shape the script prints.
func captureJSON(t *testing.T, over map[string]any) string {
	t.Helper()
	base := map[string]any{
		"ok":       true,
		"html":     "<html><body><h1>Rendered</h1><p>Text the JavaScript wrote.</p></body></html>",
		"finalUrl": "https://example.com/about",
		"title":    "Rendered",
		"status":   200,
		"links":    []string{"https://example.com/pricing"},
		"resources": []map[string]any{
			{"url": "https://example.com/assets/app.js", "kind": "script", "status": 200, "sameOrigin": true, "dynamic": false},
			{"url": "https://example.com/assets/chunk-7.js", "kind": "script", "status": 200, "sameOrigin": true, "dynamic": true},
			{"url": "https://cdn.other.example/lib.js", "kind": "script", "status": 200, "sameOrigin": false, "dynamic": false},
			{"url": "https://api.other.example/v1/me", "kind": "xhr", "status": 200, "sameOrigin": false, "dynamic": true},
			{"url": "https://example.com/img/hero.png", "kind": "image", "status": 200, "sameOrigin": true, "dynamic": true},
		},
		"origins":    []string{"https://cdn.other.example", "https://api.other.example"},
		"apiOrigins": []string{"https://api.other.example"},
		"errors": []map[string]any{
			{"type": "pageerror", "text": "boom", "url": ""},
			{"type": "requestfailed", "text": "net::ERR_FAILED", "url": "https://api.other.example/v1/me"},
		},
		"tokens": map[string]any{
			"colors": map[string]any{
				"background": "#ffffff", "text": "#111111", "brand": "#2266ee",
				"accent": "#ff6600", "palette": []string{"#2266ee", "#ff6600"},
			},
			"fonts":   []string{"Inter", "Georgia"},
			"cssVars": map[string]string{"--brand": "#2266ee"},
			"layout":  map[string]any{"scrollHeight": 4200, "images": 3},
		},
	}
	for k, v := range over {
		base[k] = v
	}
	out, err := json.Marshal(base)
	if err != nil {
		t.Fatalf("capture fixture: %v", err)
	}
	return string(out)
}

// captureEnvs answers the one exec the capture runs.
func captureEnvs(answer string) *fakeContentEnvs {
	return &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(script string) (string, int, error){
			nodeScript("render.mjs"): func(string) (string, int, error) { return answer, 0, nil },
		},
	}
}

func TestCapturePageParsesTheRender(t *testing.T) {
	envs := captureEnvs(captureJSON(t, nil))
	svc, _, site := contentReadySite(t, envs)
	rep, err := svc.capturePage(context.Background(), site, &environmentdom.Environment{}, "/repo", "https://example.com/about")
	if err != nil {
		t.Fatalf("capture: %v", err)
	}
	if rep.Title != "Rendered" || rep.Status != 200 || !strings.Contains(rep.HTML, "Rendered") {
		t.Errorf("page half lost: %+v", rep)
	}
	if len(rep.Resources) != 5 {
		t.Fatalf("manifest = %+v", rep.Resources)
	}
	if got := rep.sameOriginURLs("image"); len(got) != 1 || !strings.HasSuffix(got[0], "/img/hero.png") {
		t.Errorf("manifest images = %v", got)
	}
	// The script list is the page's runtime, external files included — that is
	// what the studio has to show as a third-party dependency.
	scripts := rep.scriptsOf()
	if len(scripts) != 3 {
		t.Fatalf("scripts = %+v, want the two of the site and the CDN one", scripts)
	}
	if !scripts[1].Dynamic || scripts[0].Dynamic {
		t.Errorf("dynamic flags = %+v", scripts)
	}
	if scripts[2].SameOrigin {
		t.Errorf("the CDN script must be reported as off-origin: %+v", scripts[2])
	}
}

func TestCapturePageRefusesAnEmptyOrFailedRender(t *testing.T) {
	for name, answer := range map[string]string{
		"not ok":  `{"ok":false,"reason":"no-playwright"}`,
		"no html": `{"ok":true,"html":""}`,
		"garbage": "not json at all",
	} {
		envs := captureEnvs(answer)
		svc, _, site := contentReadySite(t, envs)
		if _, err := svc.capturePage(context.Background(), site, &environmentdom.Environment{}, "/repo", "https://example.com/"); err == nil {
			t.Errorf("%s: a render that answered nothing must report a failure", name)
		}
	}
	// A non-zero exit is the script's own FAIL path.
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(script string) (string, int, error){
			nodeScript("render.mjs"): func(string) (string, int, error) { return `{"ok":false,"reason":"capture: timeout"}`, 1, nil },
		},
	}
	svc, _, site := contentReadySite(t, envs)
	if _, err := svc.capturePage(context.Background(), site, &environmentdom.Environment{}, "/repo", "https://example.com/"); err == nil {
		t.Error("a failed exit code must not read as a rendered page")
	} else if !errors.Is(err, sitedom.ErrContentExecFailed) {
		t.Errorf("error = %v, want the exec failure", err)
	}
}

// The exec contract: capture is render.mjs's third mode, and the URL rides as a
// plain argument — no page prose crosses an argument.
func TestCapturePageInvokesTheCaptureMode(t *testing.T) {
	envs := captureEnvs(captureJSON(t, nil))
	svc, _, site := contentReadySite(t, envs)
	if _, err := svc.capturePage(context.Background(), site, &environmentdom.Environment{}, "/repo", "https://example.com/about"); err != nil {
		t.Fatalf("capture: %v", err)
	}
	line := lastExec(envs, nodeScript("render.mjs"))
	if !strings.Contains(line, "capture") || !strings.Contains(line, "https://example.com/about") {
		t.Errorf("capture invocation = %q", line)
	}
	if strings.Contains(line, "Rendered") {
		t.Errorf("the render's answer leaked back into an argument: %q", line)
	}
}

func TestPageReportCarriesTheDiagnosis(t *testing.T) {
	envs := captureEnvs(captureJSON(t, nil))
	svc, _, site := contentReadySite(t, envs)
	rep, err := svc.capturePage(context.Background(), site, &environmentdom.Environment{}, "/repo", "https://example.com/about")
	if err != nil {
		t.Fatalf("capture: %v", err)
	}
	report := rep.pageReport(true, false, nil, "mirrored without the scripts")
	if report.Mode != "client" || !report.Rendered || report.RenderFailed {
		t.Errorf("mode/render flags = %+v", report)
	}
	if len(report.Scripts) != 3 || len(report.APIOrigins) != 1 || len(report.ExternalOrigins) != 2 {
		t.Errorf("runtime half = %+v", report)
	}
	if len(report.Errors) != 2 || report.Errors[0].Type != "pageerror" {
		t.Errorf("errors = %+v", report.Errors)
	}
	if report.Tokens == nil || report.Tokens.Colors["brand"] != "#2266ee" || len(report.Tokens.Fonts) != 2 {
		t.Fatalf("tokens = %+v", report.Tokens)
	}
	if report.Tokens.CSSVars["--brand"] != "#2266ee" || report.Tokens.Layout["scrollHeight"] != 4200 {
		t.Errorf("tokens = %+v", report.Tokens)
	}
	if report.Warning == "" {
		t.Error("the pass's note must travel in the report")
	}
	// The ledger is JSON: the report has to survive the round trip it takes
	// through site_imports.pages.
	encoded, err := json.Marshal(sitedom.SiteImportPageResult{SourceURL: "https://example.com/about", Report: report})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(encoded), `"mode":"client"`) || !strings.Contains(string(encoded), `"api_origins"`) {
		t.Errorf("ledger JSON = %s", encoded)
	}
}

// A render that failed is a line in the report, not a failed page: the static
// read carries the import and the diagnosis says the browser was missing.
func TestPageReportNamesADegradedRender(t *testing.T) {
	var nilRep *renderCaptureReport
	report := nilRep.pageReport(false, true, errors.New("the workspace refused"), "")
	if !report.RenderFailed || report.Rendered || report.Mode != "server" {
		t.Fatalf("degraded report = %+v", report)
	}
	if report.RenderError == "" || report.Warning == "" {
		t.Errorf("the reason must be readable: %+v", report)
	}
	// A nil report still marshals — a page skipped before its render has none.
	var absent *renderCaptureReport
	if got := absent.pageReport(false, false, nil, ""); got == nil || got.Rendered {
		t.Errorf("absent report = %+v", got)
	}
}

func TestIsClientRenderedBranches(t *testing.T) {
	// The shell: the served markup carried nothing to read, the render did.
	shell := []webfetch.Block{}
	loaded := []webfetch.Block{
		{Kind: webfetch.BlockHeading, Text: "Plans"},
		{Kind: webfetch.BlockParagraph, Text: strings.Repeat("Words the app rendered. ", 40)},
	}
	if !isClientRendered(shell, loaded) {
		t.Error("a static read that answered nothing against a full render is a shell")
	}
	// No render blocks: there is nothing to mirror, so the branch stays server.
	if isClientRendered(shell, nil) {
		t.Error("a render that produced no blocks cannot call the page a shell")
	}
	// The server page: the static markup already carried the article, and the
	// render only agreed with it.
	var article []webfetch.Block
	for i := 0; i < 40; i++ {
		article = append(article, webfetch.Block{Kind: webfetch.BlockParagraph, Text: strings.Repeat("A paragraph the source served itself. ", 4)})
	}
	if isClientRendered(article, article) {
		t.Error("a page the source served complete is not a shell")
	}
	// Structure appearing out of nowhere is the shell's other face: the static
	// read answered with prose, the render laid a whole page out on top of it.
	var rendered []webfetch.Block
	rendered = append(rendered, article[0])
	for i := 0; i < 4*len(article); i++ {
		rendered = append(rendered, webfetch.Block{Kind: webfetch.BlockListItem, Text: "One"})
	}
	if !isClientRendered(article, rendered) {
		t.Error("the structure the static markup never had makes the page a shell")
	}
}

func TestHasRenderMarkerShapes(t *testing.T) {
	for _, html := range []string{
		`<div id="root"></div>`,
		`<div id='app'></div>`,
		`<script>window.__next_f=1</script>`,
		`<script src="/bundle.js"></script>`,
	} {
		if !hasRenderMarker(html) {
			t.Errorf("marker missing in %q", html)
		}
	}
	if hasRenderMarker("<p>plain text only</p>") {
		t.Error("plain HTML must carry no marker")
	}
}

// The capture mode is part of the shipped script: the Go half calls it by name,
// so the script has to answer for it or the import degrades on every page.
func TestRenderScriptCarriesTheCaptureMode(t *testing.T) {
	for _, want := range []string{
		"mode === 'capture'",
		"resources.push",
		"page.on('console'",
		"page.on('pageerror'",
		"page.on('requestfailed'",
		"apiOrigins",
		"cssVars",
		"MAX_MANIFEST",
		"MAX_ERRORS",
	} {
		if !strings.Contains(renderScript, want) {
			t.Errorf("render.mjs is missing %q", want)
		}
	}
	// The modes the plan keeps: discovery and branding still run through them.
	if !strings.Contains(renderScript, "mode === 'dom'") || !strings.Contains(renderScript, "mode === 'probe'") {
		t.Error("dom and probe modes must survive the capture")
	}
}

func TestImportHTMLScriptAcceptsMirroredAssets(t *testing.T) {
	if !strings.Contains(importHtmlScript, "a.mirror !== true") {
		t.Fatal("import-html.mjs must allow the manifest's mirrored paths")
	}
	if !strings.Contains(importHtmlScript, "path.isAbsolute(a.path)") {
		t.Error("a mirrored path must still be refused when it is absolute")
	}
}

// stripAppScripts is the shell branch's surgery: the runtime goes, the data stays.
func TestStripAppScriptsKeepsStructuredData(t *testing.T) {
	html := `<html><body>` +
		`<script src="/assets/app.js"></script>` +
		`<script>hydrate()</script>` +
		`<script type="application/ld+json">{"@type":"Organization"}</script>` +
		`<h1>Priced</h1>` +
		`</body></html>`
	out := stripAppScripts(html)
	if strings.Contains(out, "/assets/app.js") || strings.Contains(out, "hydrate()") {
		t.Errorf("the app's runtime must be gone:\n%s", out)
	}
	if !strings.Contains(out, "application/ld+json") || !strings.Contains(out, "Organization") {
		t.Errorf("structured data is content, not code:\n%s", out)
	}
	if !strings.Contains(out, "<h1>Priced</h1>") {
		t.Error("the mirrored DOM must keep the page's own markup")
	}
}

func TestClaimMirrorPath(t *testing.T) {
	st := &htmlImportState{assets: map[string]string{}, relTaken: map[string]bool{}}
	mustParse := func(raw string) *url.URL {
		t.Helper()
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("parse %q: %v", raw, err)
		}
		return u
	}
	if got, ok := claimMirrorPath(st, mustParse("https://example.com/assets/chunk-7.js")); !ok || got != "assets/chunk-7.js" {
		t.Errorf("mirror path = %q, %v", got, ok)
	}
	// The same path is claimed by the next file, not written over.
	if got, ok := claimMirrorPath(st, mustParse("https://example.com/assets/chunk-7.js")); !ok || got != "assets/chunk-7-2.js" {
		t.Errorf("collision path = %q, %v", got, ok)
	}
	// A document would shadow the routes the import writes; a root path has no
	// file name to keep.
	if _, ok := claimMirrorPath(st, mustParse("https://example.com/docs/index.html")); ok {
		t.Error("a document must not be mirrored at its own path")
	}
	if _, ok := claimMirrorPath(st, mustParse("https://example.com/")); ok {
		t.Error("a bare root has no asset path to mirror")
	}
}
