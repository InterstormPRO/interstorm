// Package webfetch turns a URL into the plain text the knowledge base chunks.
//
// The customer's task 4.6 asks for one specific shape of extraction: script,
// style, comments and navigational wrappers are cut out entirely; the text of
// the markup that carries content (p, h1–h6, li, table cells) is kept and
// joined with the blocks' boundaries intact. Only that clean text reaches the
// chunker, so a web page becomes the same kind of source as an uploaded text
// file — which is what makes one chunker, one embedding call and one search
// path serve both.
package webfetch

import (
	"errors"
	"html"
	"io"
	"strings"

	xhtml "golang.org/x/net/html"
)

// blockTags end a line when they close (or open, for the empty ones), so
// paragraphs, headings, list items and table cells never run together.
var blockTags = map[string]bool{
	"p": true, "div": true, "section": true, "article": true, "main": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"li": true, "ul": true, "ol": true, "dl": true, "dt": true, "dd": true,
	"table": true, "tr": true, "td": true, "th": true, "thead": true,
	"tbody": true, "tfoot": true, "caption": true,
	"blockquote": true, "pre": true, "figure": true, "figcaption": true,
	"br": true, "hr": true, "summary": true, "details": true,
}

// skipTags are cut out with everything inside them: code that would be read
// as text, presentation, form controls, embedded documents, and the wrappers
// around navigation and page furniture. <head> is not listed because the
// tokenizer walks it anyway and only <title> matters there.
var skipTags = map[string]bool{
	"script": true, "style": true, "noscript": true, "template": true,
	"nav": true, "header": true, "footer": true, "aside": true,
	"form": true, "label": true, "button": true, "select": true, "option": true,
	"iframe": true, "object": true, "embed": true, "svg": true, "canvas": true,
	"dialog": true, "menu": true,
}

// maxTitleRunes bounds the captured <title>: a runaway head must not turn into
// an unbounded allocation.
const maxTitleRunes = 300

// ErrEmpty is a page that parsed but carried no text — a redirect stub, a page
// built entirely by script, a PDF behind an HTML content type.
var ErrEmpty = errors.New("webfetch: the page has no text")

// ExtractText reads HTML and returns the page title (possibly empty) and its
// text, one block per line. Entities are decoded; runs of whitespace inside a
// block collapse to single spaces, and blank blocks are dropped.
func ExtractText(r io.Reader) (title string, text string, err error) {
	z := xhtml.NewTokenizer(r)

	var (
		skipDepth int
		inTitle   int
		line      strings.Builder
		titleBuf  strings.Builder
		lines     []string
	)
	flush := func() {
		s := strings.Join(strings.Fields(line.String()), " ")
		if s != "" {
			lines = append(lines, s)
		}
		line.Reset()
	}
	// TagName reports its own error alongside the name; a malformed tag is
	// still worth reading, so the flag is simply dropped here.
	tagName := func() string {
		b, _ := z.TagName()
		return strings.ToLower(string(b))
	}

	for {
		tt := z.Next()
		if tt == xhtml.ErrorToken {
			if !errors.Is(z.Err(), io.EOF) {
				return "", "", z.Err()
			}
			flush()
			out := strings.Join(lines, "\n")
			if out == "" {
				return strings.TrimSpace(titleBuf.String()), "", ErrEmpty
			}
			return strings.TrimSpace(titleBuf.String()), out, nil
		}

		switch tt {
		case xhtml.TextToken:
			switch {
			case inTitle > 0:
				if titleBuf.Len() < maxTitleRunes {
					titleBuf.WriteString(string(z.Text()))
				}
			case skipDepth > 0:
				// Inside cut-out markup: dropped with it.
			default:
				line.WriteString(html.UnescapeString(string(z.Text())))
			}

		case xhtml.StartTagToken:
			name := tagName()
			switch {
			case name == "title":
				inTitle++
			case skipTags[name]:
				skipDepth++
			case blockTags[name] && skipDepth == 0:
				flush()
			}

		case xhtml.SelfClosingTagToken:
			name := tagName()
			// A self-closing cut-out element never opened a scope.
			if !skipTags[name] && blockTags[name] && skipDepth == 0 {
				flush()
			}

		case xhtml.EndTagToken:
			name := tagName()
			switch {
			case name == "title":
				if inTitle > 0 {
					inTitle--
				}
			case skipTags[name]:
				if skipDepth > 0 {
					skipDepth--
				}
			case blockTags[name] && skipDepth == 0:
				flush()
			}

		case xhtml.CommentToken, xhtml.DoctypeToken:
			// Comments never carry content.
		}
	}
}
