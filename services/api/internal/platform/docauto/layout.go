// Document map: matching a template's blocks to the words of its rendered PDF.
//
// The editor highlights a block on the page, so a block needs a box. Neither
// OOXML nor a spreadsheet carries one: the page is laid out by whatever
// application opens the file. The server therefore renders the template to PDF
// (the same LibreOffice conversion the attachment preview uses), reads the PDF's
// own text layer and matches the two by text — block order on one side, reading
// order on the other.
//
// Text, not coordinates, is the source of truth: a block is what the filler
// writes into, and where it sits on the page is only presentation. That is also
// why an unmatched block is not an error — it simply has no box and the editor
// shows it in the structure tree.
package docauto

import (
	"math"
	"sort"
	"strings"
	"unicode"
)

// matchLookahead bounds how far past the cursor a block's first word may sit.
// A form's template is read in one forward pass, so without the bound one
// mismatched block could push every later block to the end of the document —
// and matching a block against a distant page is never right.
const matchLookahead = 400

// AlignBlocks places blocks on the words of a rendered PDF. It returns the
// blocks with Page and Rect set where they could be placed, and whether any box
// was found — no box at all means the editor works in structure mode.
func AlignBlocks(blocks []Block, words []Word) ([]Block, bool) {
	out := make([]Block, len(blocks))
	copy(out, blocks)
	ordered := readingOrder(words)
	if len(ordered) == 0 {
		return out, false
	}
	cursor := 0
	placed := 0
	for i := range out {
		tokens := blockWords(out[i].Text)
		if len(tokens) == 0 {
			continue
		}
		start, ok := findSequence(ordered, cursor, tokens)
		if !ok {
			continue
		}
		out[i].Page = ordered[start].Page
		out[i].Rect = wordUnion(ordered[start : start+len(tokens)])
		cursor = start + len(tokens)
		placed++
	}
	return out, placed > 0
}

// readingOrder puts the text layer into the order the blocks are read in: page
// by page, top to bottom, left to right. The text layer's y grows upwards, so
// the vertical comparison is reversed.
func readingOrder(words []Word) []Word {
	out := make([]Word, 0, len(words))
	for _, w := range words {
		if strings.TrimSpace(w.Text) == "" || w.Page <= 0 {
			continue
		}
		out = append(out, w)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Page != out[j].Page {
			return out[i].Page < out[j].Page
		}
		if out[i].Y != out[j].Y {
			return out[i].Y > out[j].Y
		}
		return out[i].X < out[j].X
	})
	return out
}

// findSequence looks for the block's words at or after from and returns the
// index of its first word. The words must be consecutive: a skipped word means
// the two texts are not the same run, and accepting it would bind a block to a
// paragraph it does not belong to.
func findSequence(words []Word, from int, tokens []string) (int, bool) {
	if len(tokens) == 0 {
		return 0, false
	}
	last := len(words) - len(tokens)
	if last < 0 {
		return 0, false
	}
	if from < 0 {
		from = 0
	}
	end := from + matchLookahead
	if end > last {
		end = last
	}
	for start := from; start <= end; start++ {
		if !wordMatches(words[start].Text, tokens[0]) {
			continue
		}
		matched := true
		for k := 1; k < len(tokens); k++ {
			if !wordMatches(words[start+k].Text, tokens[k]) {
				matched = false
				break
			}
		}
		if matched {
			return start, true
		}
	}
	return 0, false
}

// blockWords splits a block's text into the words the text layer reports.
// Template tokens are dropped: the rendered page shows the template before
// markup, so a placeholder has no word of its own.
func blockWords(text string) []string {
	fields := strings.Fields(text)
	out := make([]string, 0, len(fields))
	for _, field := range fields {
		if strings.HasPrefix(field, "{{") && strings.HasSuffix(field, "}}") {
			continue
		}
		if trimmed := normalizeWord(field); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// wordMatches compares a text-layer word with a block word. Punctuation and
// case are ignored: a PDF often puts a label's colon in its own text run and a
// table cell carries no punctuation at all.
func wordMatches(word, token string) bool {
	return normalizeWord(word) == token
}

// normalizeWord lowercases a word and drops the punctuation around it.
func normalizeWord(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	return strings.TrimFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// wordUnion returns the box covering a run of words, in the text layer's own
// coordinates (points, origin at the page's bottom-left).
func wordUnion(words []Word) *Rect {
	if len(words) == 0 {
		return nil
	}
	rect := Rect{X: math.Inf(1), Y: math.Inf(1)}
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, w := range words {
		rect.X = math.Min(rect.X, w.X)
		rect.Y = math.Min(rect.Y, w.Y)
		maxX = math.Max(maxX, w.X+w.W)
		maxY = math.Max(maxY, w.Y+w.H)
	}
	return &Rect{X: rect.X, Y: rect.Y, W: maxX - rect.X, H: maxY - rect.Y}
}
