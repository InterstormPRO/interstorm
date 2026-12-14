package webfetch

import (
	"errors"
	"strings"
	"testing"
)

// The extraction contract from task 4.6: the text that carries content is
// kept, the page's furniture is not, and block boundaries survive as lines so
// the chunker sees paragraphs rather than one run-on string.

func TestExtractText_KeepsContentAndDropsFurniture(t *testing.T) {
	const page = `<html><head><title>Deploy &amp; release</title>
<style>body { color: red }</style>
<script>console.log("secret")</script></head>
<body>
<header><a href="/">Home</a></header>
<nav><a href="/docs">Docs</a></nav>
<main>
<h1>Deploy</h1>
<p>Run <code>make deploy</code> from the root.</p>
<ul><li>First</li><li>Second</li></ul>
<table><tr><th>Env</th><td>Prod</td></tr></table>
<!-- a comment that must not become text -->
<footer>Acme Inc</footer>
</main>
</body></html>`

	title, text, err := ExtractText(strings.NewReader(page))
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if title != "Deploy & release" {
		t.Fatalf("title = %q, want the decoded <title>", title)
	}
	want := strings.Join([]string{
		"Deploy",
		"Run make deploy from the root.",
		"First",
		"Second",
		"Env",
		"Prod",
	}, "\n")
	if text != want {
		t.Fatalf("text =\n%s\nwant\n%s", text, want)
	}
	for _, gone := range []string{"secret", "color", "Docs", "Acme", "comment"} {
		if strings.Contains(text, gone) {
			t.Fatalf("text still contains %q: %s", gone, text)
		}
	}
}

func TestExtractText_NormalisesWhitespaceInsideABlock(t *testing.T) {
	// Non-breaking spaces count as whitespace, and a line break inside a
	// paragraph is the HTML author's formatting, not a new block.
	const page = `<p>Hello&nbsp;&amp;&nbsp;welcome
			to the&nbsp;team</p>`

	_, text, err := ExtractText(strings.NewReader(page))
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if text != "Hello & welcome to the team" {
		t.Fatalf("text = %q, want the entities decoded and the run collapsed", text)
	}
}

func TestExtractText_BlockBoundariesBecomeLines(t *testing.T) {
	const page = `<p>one<br/>two</p><hr><p>three</p>`

	_, text, err := ExtractText(strings.NewReader(page))
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if want := "one\ntwo\nthree"; text != want {
		t.Fatalf("text = %q, want %q", text, want)
	}
}

func TestExtractText_SkipsNestedScriptContent(t *testing.T) {
	// A cut-out element must remove what is inside it without swallowing the
	// text that follows the closing tag.
	const page = `<div><script>var x = 1;</script>after the script</div>`

	_, text, err := ExtractText(strings.NewReader(page))
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if text != "after the script" {
		t.Fatalf("text = %q, want only the text after the script", text)
	}
}

func TestExtractText_PageWithoutContentIsErrEmpty(t *testing.T) {
	for name, page := range map[string]string{
		"script only": `<html><head><title>App</title></head><body><script>boot()</script></body></html>`,
		"blank":       `<html><body>   </body></html>`,
		"comment":     `<html><body><!-- nothing --></body></html>`,
	} {
		t.Run(name, func(t *testing.T) {
			title, text, err := ExtractText(strings.NewReader(page))
			if !errors.Is(err, ErrEmpty) {
				t.Fatalf("extract = %q, %v; want ErrEmpty", text, err)
			}
			// The title is still worth returning: it is the source's name.
			if name == "script only" && title != "App" {
				t.Fatalf("title = %q, want the <title> even for an empty page", title)
			}
		})
	}
}
