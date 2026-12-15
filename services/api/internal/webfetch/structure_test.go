package webfetch

import (
	"errors"
	"strings"
	"testing"
)

// The import contract (slice L, decision 13): the page's texts, pictures and
// structure travel, its markup and furniture do not. These tests pin the block
// kinds, the document order, the skip rules and the bounds.

func TestExtractStructure_KeepsBlocksAndDropsFurniture(t *testing.T) {
	const page = `<html><head><title>Acme &amp; Co</title>
<style>.x{color:red}</style><script>var secret=1</script></head>
<body>
<nav><a href="/docs">Docs</a></nav>
<header><p>Site banner</p></header>
<main>
<h2>Pricing that scales</h2>
<p>Three plans, <strong>no</strong> hidden fees.</p>
<ol><li>Startup</li><li>Team</li></ol>
<blockquote>“Best decision this year.”</blockquote>
<pre><code>make deploy
  --prod</code></pre>
<img src="/img/hero.png" alt="The dashboard">
<footer>Copyright</footer>
</main>
</body></html>`

	title, blocks, err := ExtractStructure(strings.NewReader(page))
	if err != nil {
		t.Fatalf("extract structure: %v", err)
	}
	if title != "Acme & Co" {
		t.Fatalf("title = %q, want the decoded <title>", title)
	}
	if len(blocks) != 7 {
		t.Fatalf("blocks = %#v, want 7 content blocks", blocks)
	}
	if blocks[0].Kind != BlockHeading || blocks[0].Level != 2 || blocks[0].Text != "Pricing that scales" {
		t.Fatalf("blocks[0] = %#v, want an h2 heading", blocks[0])
	}
	if blocks[1].Kind != BlockParagraph || blocks[1].Text != "Three plans, no hidden fees." {
		t.Fatalf("blocks[1] = %#v, want one paragraph with inline markup collapsed", blocks[1])
	}
	if blocks[2].Kind != BlockListItem || blocks[2].Text != "Startup" ||
		blocks[3].Kind != BlockListItem || blocks[3].Text != "Team" {
		t.Fatalf("blocks[2:4] = %#v, want the list items in order", blocks[2:4])
	}
	if blocks[4].Kind != BlockQuote || !strings.Contains(blocks[4].Text, "Best decision") {
		t.Fatalf("blocks[4] = %#v, want the quote", blocks[4])
	}
	if blocks[5].Kind != BlockCode || blocks[5].Text != "make deploy\n  --prod" {
		t.Fatalf("blocks[5] = %#v, want code with its layout kept", blocks[5])
	}
	if blocks[6].Kind != BlockImage || blocks[6].Src != "/img/hero.png" || blocks[6].Alt != "The dashboard" {
		t.Fatalf("blocks[6] = %#v, want the hero image last", blocks[6])
	}
}

func TestExtractStructure_Images(t *testing.T) {
	const page = `<main>
<img src="/a.png" alt="Plain">
<img data-src="/lazy.jpg" alt="Lazy">
<img srcset="/s.png 300w, /l.png 1200w" alt="Responsive">
<img alt="Sourceless">
</main>`

	_, blocks, err := ExtractStructure(strings.NewReader(page))
	if err != nil {
		t.Fatalf("extract structure: %v", err)
	}
	if len(blocks) != 3 {
		t.Fatalf("blocks = %#v, want the three pictures with a source", blocks)
	}
	want := []struct{ src, alt string }{
		{"/a.png", "Plain"},
		{"/lazy.jpg", "Lazy"},
		{"/l.png", "Responsive"},
	}
	for i, w := range want {
		b := blocks[i]
		if b.Kind != BlockImage || b.Src != w.src || b.Alt != w.alt {
			t.Fatalf("blocks[%d] = %#v, want image %q alt %q", i, b, w.src, w.alt)
		}
	}
}

func TestExtractStructure_NoContent(t *testing.T) {
	_, blocks, err := ExtractStructure(strings.NewReader(`<html><body><nav><a href="/">Home</a></nav></body></html>`))
	if !errors.Is(err, ErrNoStructure) {
		t.Fatalf("err = %v, blocks = %#v, want ErrNoStructure for a furniture-only page", err, blocks)
	}
}

func TestExtractStructure_BoundsBlocks(t *testing.T) {
	var b strings.Builder
	b.WriteString("<main>")
	for i := 0; i < maxStructBlocks+50; i++ {
		b.WriteString("<p>paragraph</p>")
	}
	b.WriteString("</main>")

	_, blocks, err := ExtractStructure(strings.NewReader(b.String()))
	if err != nil {
		t.Fatalf("extract structure: %v", err)
	}
	if len(blocks) != maxStructBlocks {
		t.Fatalf("len(blocks) = %d, want the cap at %d", len(blocks), maxStructBlocks)
	}
}

func TestLargestSrcsetCandidate(t *testing.T) {
	cases := map[string]string{
		"":                              "",
		"/a.png":                        "/a.png",
		"/s.png 300w, /l.png 1200w":     "/l.png",
		"/a.png, not-a-url 3x":          "/a.png",
		"  /s.webp 400w ,  /l.webp 2x ": "/l.webp",
	}
	for in, want := range cases {
		if got := largestSrcsetCandidate(in); got != want {
			t.Fatalf("largestSrcsetCandidate(%q) = %q, want %q", in, got, want)
		}
	}
}
