package webfetch

// Structural extraction (growth-plan slice L, decision 13). Importing an
// existing site is a migration to editable content, not a clone: the product
// takes the page's TEXTS, PICTURES and STRUCTURE — headings, paragraphs, list
// items, quotes, code and images — and never its markup, classes or styling.
// ExtractText answers "what does this page say" for the knowledge base; this
// answers "what blocks is the page built from", which is exactly the shape the
// site's content collections and the AI can keep working with.
//
// Links are deliberately not carried over: a link into the old site's routing
// is meaningless in the new one, and rewriting them is the user's (or the
// agent's) call once the pages exist.

import (
	"errors"
	"html"
	"io"
	"strings"

	xhtml "golang.org/x/net/html"
)

// Block kinds ExtractStructure emits. They map onto markdown 1:1 — the import
// renders them into a content entry's body, so nothing here is renderer
// specific.
const (
	BlockHeading   = "heading"
	BlockParagraph = "paragraph"
	BlockListItem  = "list_item"
	BlockQuote     = "quote"
	BlockCode      = "code"
	BlockImage     = "image"
)

// Extraction bounds. A page is a page: a runaway document must not turn into
// an unbounded allocation, and an import pass never needs thousands of blocks.
const (
	maxStructBlocks     = 400
	maxStructBlockRunes = 4000
)

// ErrNoStructure is a document that parsed but carried no content block — a
// redirect stub, a page built entirely by script.
var ErrNoStructure = errors.New("webfetch: the page has no content blocks")

// Block is one piece of a page's structure. Text carries the content of every
// kind but BlockImage, whose picture is named by Src (resolved against the
// page URL by the caller) and described by Alt.
type Block struct {
	Kind string `json:"kind"`
	// Level is a heading's depth, 1..6; zero on every other kind.
	Level int    `json:"level,omitempty"`
	Text  string `json:"text,omitempty"`
	Src   string `json:"src,omitempty"`
	Alt   string `json:"alt,omitempty"`
}

// headingLevels are the six heading tags, mapped to their depth.
var headingLevels = map[string]int{"h1": 1, "h2": 2, "h3": 3, "h4": 4, "h5": 5, "h6": 6}

// containerTags end a text run without being a kind of their own: a div,
// section or table cell is a paragraph boundary, not a paragraph.
var containerTags = map[string]bool{
	"div": true, "section": true, "article": true, "main": true,
	"figure": true, "figcaption": true, "td": true, "th": true,
	"dt": true, "dd": true, "tr": true, "caption": true, "details": true,
	"summary": true,
}

// ExtractStructure reads HTML and returns the page's <title> (possibly empty)
// plus its content blocks in document order. Whitespace inside a block
// collapses to single spaces — except a code block, which keeps the markup's
// layout, since that is what code means.
func ExtractStructure(r io.Reader) (title string, blocks []Block, err error) {
	z := xhtml.NewTokenizer(r)

	var (
		skipDepth int
		inTitle   int
		inPre     int
		inQuote   int
		kind      = BlockParagraph
		level     int
		text      strings.Builder
		titleBuf  strings.Builder
		out       []Block
	)

	flush := func() {
		raw := text.String()
		text.Reset()
		var value string
		if kind == BlockCode {
			// Code keeps its lines; only the surrounding blank space goes.
			value = strings.TrimSpace(uncode(raw))
		} else {
			value = strings.Join(strings.Fields(raw), " ")
		}
		if value == "" || len(out) >= maxStructBlocks {
			kind, level = BlockParagraph, 0
			return
		}
		if len(value) > maxStructBlockRunes {
			value = strings.ToValidUTF8(value[:maxStructBlockRunes], "")
		}
		out = append(out, Block{Kind: kind, Level: level, Text: value})
		kind, level = BlockParagraph, 0
	}
	tagName := func() string {
		b, _ := z.TagName()
		return strings.ToLower(string(b))
	}
	// attrs collects the tag the tokenizer is on: the attribute list is
	// exposed one pair at a time, and an <img> needs three of them.
	attrs := func() map[string]string {
		collected := map[string]string{}
		for {
			key, val, more := z.TagAttr()
			collected[strings.ToLower(string(key))] = html.UnescapeString(string(val))
			if !more {
				return collected
			}
		}
	}

	for {
		tt := z.Next()
		if tt == xhtml.ErrorToken {
			if !errors.Is(z.Err(), io.EOF) {
				return "", nil, z.Err()
			}
			flush()
			if len(out) == 0 {
				return strings.TrimSpace(titleBuf.String()), nil, ErrNoStructure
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
			case len(out) < maxStructBlocks:
				// Raw text keeps newlines and indentation — a code block's
				// layout is what the code means; a plain block collapses it.
				text.WriteString(html.UnescapeString(string(z.Text())))
			}

		case xhtml.StartTagToken, xhtml.SelfClosingTagToken:
			name := tagName()
			if name == "title" {
				inTitle++
				continue
			}
			if skipTags[name] && tt == xhtml.StartTagToken {
				skipDepth++
				continue
			}
			if skipDepth > 0 || len(out) >= maxStructBlocks {
				continue
			}
			switch {
			case name == "img":
				a := attrs()
				src := a["src"]
				if src == "" {
					src = a["data-src"]
				}
				if src == "" {
					src = largestSrcsetCandidate(a["srcset"])
				}
				if src != "" {
					flush()
					out = append(out, Block{Kind: BlockImage, Src: src, Alt: strings.TrimSpace(a["alt"])})
				}
			case name == "br":
				text.WriteString(" ")
			case headingLevels[name] != 0 && inPre == 0:
				flush()
				kind, level = BlockHeading, headingLevels[name]
			case name == "pre":
				flush()
				kind, inPre = BlockCode, inPre+1
			case name == "blockquote":
				flush()
				kind, inQuote = BlockQuote, inQuote+1
			case name == "li":
				flush()
				kind = BlockListItem
			case name == "p":
				flush()
				kind = BlockParagraph
			case containerTags[name]:
				flush()
				kind = BlockParagraph
			}

		case xhtml.EndTagToken:
			name := tagName()
			switch {
			case name == "title":
				if inTitle > 0 {
					inTitle--
				}
				continue
			case skipTags[name]:
				if skipDepth > 0 {
					skipDepth--
				}
				continue
			}
			if skipDepth > 0 {
				continue
			}
			switch {
			case name == "pre":
				if inPre > 0 {
					inPre--
				}
				if inPre == 0 {
					flush()
				}
			case name == "blockquote":
				if inQuote > 0 {
					inQuote--
				}
				if inQuote == 0 {
					flush()
				}
			case headingLevels[name] != 0, name == "li", name == "p", containerTags[name]:
				flush()
			}

		case xhtml.CommentToken, xhtml.DoctypeToken:
			// Comments never carry content.
		}
	}
}

// uncode normalizes a code block's newlines: CRLF becomes LF so the stored
// markdown has one line-ending style.
func uncode(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

// largestSrcsetCandidate picks the last (largest) candidate of a srcset
// attribute: `<url> <descriptor>, <url> <descriptor>`. When the last entry
// carries no file extension the first url is taken instead, which is always
// the plain one.
func largestSrcsetCandidate(srcset string) string {
	srcset = strings.TrimSpace(srcset)
	if srcset == "" {
		return ""
	}
	candidates := strings.Split(srcset, ",")
	last := strings.Fields(candidates[len(candidates)-1])
	if len(last) > 0 && strings.Contains(last[0], ".") {
		return last[0]
	}
	first := strings.Fields(candidates[0])
	if len(first) > 0 {
		return first[0]
	}
	return ""
}
