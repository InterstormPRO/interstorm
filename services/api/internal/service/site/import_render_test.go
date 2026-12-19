package sitesvc

// The render decision (block 3 of the branding plan): a page the static read
// cannot answer is re-read through the browser only when its HTML betrays a
// JavaScript app and the extractor came back empty or thin.

import (
	"strings"
	"testing"

	"github.com/InterstormPRO/interstorm/services/api/internal/webfetch"
)

func TestNeedsRenderAppShell(t *testing.T) {
	// An app shell: a mount point and a bundle, no text at all.
	shell := `<!doctype html><html><head><script src="/assets/app.js"></script></head><body><div id="root"></div></body></html>`
	if !needsRender(shell, nil) {
		t.Error("an app shell with no blocks must ask for the browser")
	}
	blocks := []webfetch.Block{{Kind: "paragraph", Text: "Loading…"}}
	if !needsRender(shell, blocks) {
		t.Error("a shell page's chrome text must still ask for the browser")
	}
}

func TestNeedsRenderReadPage(t *testing.T) {
	// A real article carrying scripts (analytics, a slider) but plenty of text
	// must NOT be rendered — the static read already answered it.
	var b strings.Builder
	b.WriteString("<html><head><script src=\"/a.js\"></script></head><body>")
	for i := 0; i < 40; i++ {
		b.WriteString("<p>The quick brown fox jumps over the lazy dog, repeatedly, for the test to pass.</p>")
	}
	b.WriteString("</body></html>")
	_, blocks, err := webfetch.ExtractStructure(strings.NewReader(b.String()))
	if err != nil || len(blocks) == 0 {
		t.Fatalf("fixture extraction failed: %v (%d blocks)", err, len(blocks))
	}
	if needsRender(b.String(), blocks) {
		t.Error("a page with real text must not be rendered")
	}
}

func TestNeedsRenderStaticPage(t *testing.T) {
	// A static page without any app marker is never rendered, empty or not.
	if needsRender("<html><body><h1>Hi</h1></body></html>", nil) {
		t.Error("a static page must not ask for the browser")
	}
	if needsRender("<html><body></body></html>", nil) {
		t.Error("a marker-less empty page must not ask for the browser")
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
