package ingest

import (
	"strings"
	"unicode"
)

// Chunking parameters. The customer's spec targets ~800 tokens per chunk with
// ~150 tokens of overlap, and treats a chunk as the retrieval unit that later
// becomes a citation, so the boundaries matter as much as the size.
const (
	// DefaultTokenTarget is the size a chunk is packed up to.
	DefaultTokenTarget = 800
	// DefaultTokenOverlap is how much of the previous chunk is repeated at
	// the start of the next one, so a fact split across a boundary is still
	// retrievable from either side.
	DefaultTokenOverlap = 150
	// minChunkTokens stops the packer from emitting slivers at the end of a
	// document when the last paragraph is tiny.
	minChunkTokens = 60
)

// Chunk is one retrieval unit of a document.
type Chunk struct {
	// Index is the chunk's position within its document, from zero.
	Index int
	// Content is the chunk text, including the overlap copied from the
	// previous chunk (when any).
	Content string
	// Heading is the nearest Markdown/docx heading above the chunk, if the
	// document has headings. Stored with the chunk so a citation can show
	// its section instead of just a file name.
	Heading string
	// Tokens is TokenCount(Content).
	Tokens int
}

// TokenCount estimates how many BPE tokens a text will use.
//
// It is a deliberate approximation, not a tokenizer: shipping a real BPE
// vocabulary would add a multi-megabyte data file and pin chunking to one
// model family, while the chunker only needs a stable size measure. A "word"
// (a run of letters/digits) counts as 4/3 tokens, the usual ratio for English
// and Cyrillic text in byte-pair vocabularies; CJK characters count one token
// each, which is also how their vocabularies behave.
func TokenCount(s string) int {
	words, cjk := 0, 0
	inWord := false
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Han, r),
			unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Hangul):
			cjk++
			inWord = false
		case unicode.IsLetter(r), unicode.IsDigit(r), r == '_':
			if !inWord {
				words++
				inWord = true
			}
		default:
			inWord = false
		}
	}
	return cjk + (words*4+2)/3
}

// Split cuts text into chunks of at most roughly target tokens of new text,
// starting each chunk after the first with up to roughly overlap tokens
// repeated from the end of the previous one (so a full chunk is about
// target+overlap tokens).
//
// Boundaries are taken at paragraph breaks first, then at sentence ends, then
// (for a single sentence longer than the target) between words — so a chunk
// never ends mid-word except when one sentence alone exceeds the target.
// Headings are never separated from the paragraph that follows them.
func Split(text string, target, overlap int) []Chunk {
	if target <= 0 {
		target = DefaultTokenTarget
	}
	if overlap < 0 {
		overlap = 0
	}
	if overlap >= target {
		overlap = target / 4
	}
	text = NormalizeText(text)
	if strings.TrimSpace(text) == "" {
		return nil
	}

	// First pass: pack paragraphs greedily, counting only new text against
	// the target. Overlap is added afterwards, from the previous group's own
	// text, so repeated text can never compound from chunk to chunk.
	type group struct {
		text    strings.Builder
		heading string
		tokens  int
	}
	var groups []*group
	cur := &group{}
	for _, seg := range segments(text, target) {
		if cur.tokens > 0 && cur.tokens+seg.tokens > target {
			groups = append(groups, cur)
			cur = &group{}
		}
		if cur.tokens == 0 {
			cur.heading = seg.heading
		} else {
			cur.text.WriteString("\n\n")
		}
		cur.text.WriteString(seg.text)
		cur.tokens += seg.tokens
	}
	if cur.tokens > 0 {
		groups = append(groups, cur)
	}

	// Fold a trailing sliver into its predecessor instead of emitting a
	// chunk of one line at the end of every document.
	if n := len(groups); n >= 2 && groups[n-1].tokens < minChunkTokens {
		groups[n-2].text.WriteString("\n\n")
		groups[n-2].text.WriteString(groups[n-1].text.String())
		groups = groups[:n-1]
	}

	out := make([]Chunk, 0, len(groups))
	for i, g := range groups {
		content := g.text.String()
		if i > 0 && overlap > 0 {
			if tail := overlapTail(groups[i-1].text.String(), overlap); tail != "" {
				content = tail + "\n\n" + content
			}
		}
		out = append(out, Chunk{
			Index:   i,
			Content: content,
			Heading: g.heading,
			Tokens:  TokenCount(content),
		})
	}
	return out
}

// segment is a paragraph-sized piece that already fits within the target.
type segment struct {
	text    string
	heading string
	tokens  int
}

// segments splits text into paragraphs, carrying the current heading forward,
// and pre-splits any paragraph larger than the target so the packer only ever
// deals with pieces that fit.
func segments(text string, target int) []segment {
	var (
		out     []segment
		para    []string
		heading string
	)
	emit := func() {
		if len(para) == 0 {
			return
		}
		body := strings.TrimSpace(strings.Join(para, "\n"))
		para = para[:0]
		if body == "" {
			return
		}
		for _, piece := range splitOversize(body, target) {
			out = append(out, segment{text: piece, heading: heading, tokens: TokenCount(piece)})
		}
	}

	for _, line := range strings.Split(text, "\n") {
		if h := headingText(line); h != "" {
			emit()
			heading = h
			// The heading stays in the stream as its own paragraph (with its
			// "#" markers) so it is cited together with the text under it,
			// and every following segment carries it as its section name.
			para = append(para, strings.TrimSpace(line))
			continue
		}
		if strings.TrimSpace(line) == "" {
			emit()
			continue
		}
		para = append(para, line)
	}
	emit()
	return out
}

// splitOversize returns body unchanged when it fits, otherwise splits it at
// sentence boundaries, falling back to word boundaries for a single sentence
// that alone exceeds the target.
func splitOversize(body string, target int) []string {
	if TokenCount(body) <= target {
		return []string{body}
	}
	var (
		out  []string
		cur  strings.Builder
		curT int
	)
	push := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		if curT > 0 && curT+TokenCount(s) > target {
			out = append(out, strings.TrimSpace(cur.String()))
			cur.Reset()
			curT = 0
		}
		if TokenCount(s) > target {
			// One sentence longer than a whole chunk: hard-split by words.
			out = append(out, splitWords(s, target)...)
			return
		}
		if cur.Len() > 0 {
			cur.WriteString(" ")
		}
		cur.WriteString(s)
		curT += TokenCount(s)
	}
	for _, s := range sentences(body) {
		push(s)
	}
	if strings.TrimSpace(cur.String()) != "" {
		out = append(out, strings.TrimSpace(cur.String()))
	}
	return out
}

// splitWords cuts one over-long sentence into word-aligned pieces of at most
// target tokens.
func splitWords(s string, target int) []string {
	words := strings.Fields(s)
	var (
		out  []string
		cur  []string
		curT int
	)
	for _, w := range words {
		wt := TokenCount(w)
		if curT > 0 && curT+wt > target {
			out = append(out, strings.Join(cur, " "))
			cur = cur[:0]
			curT = 0
		}
		cur = append(cur, w)
		curT += wt
	}
	if len(cur) > 0 {
		out = append(out, strings.Join(cur, " "))
	}
	return out
}

// sentences splits on terminal punctuation followed by whitespace. It is a
// boundary heuristic, not a linguistic parser: abbreviations like "e.g." may
// start a new segment, which is harmless for chunk sizing.
func sentences(s string) []string {
	var out []string
	runes := []rune(s)
	start := 0
	for i := 0; i < len(runes); i++ {
		if !isSentenceEnd(runes[i]) {
			continue
		}
		// Swallow closing quotes/brackets that belong to this sentence.
		j := i
		for j+1 < len(runes) && strings.ContainsRune("\"'»”)]", runes[j+1]) {
			j++
		}
		if j+1 < len(runes) && !unicode.IsSpace(runes[j+1]) {
			continue
		}
		if seg := strings.TrimSpace(string(runes[start : j+1])); seg != "" {
			out = append(out, seg)
		}
		start = j + 1
		i = j
	}
	if seg := strings.TrimSpace(string(runes[start:])); seg != "" {
		out = append(out, seg)
	}
	return out
}

func isSentenceEnd(r rune) bool {
	switch r {
	case '.', '!', '?', '…', '。', '！', '？':
		return true
	}
	return false
}

// overlapTail returns the last sentences of prev whose combined size is at
// least overlap tokens, capped at twice the overlap so the repetition cannot
// itself dominate the next chunk. When prev is one long sentence, it degrades
// to a word-window cut.
func overlapTail(prev string, overlap int) string {
	parts := sentences(prev)
	if len(parts) == 0 {
		return ""
	}
	total := 0
	start := len(parts)
	for i := len(parts) - 1; i >= 0; i-- {
		t := TokenCount(parts[i])
		if total > 0 && total+t > overlap*2 {
			break
		}
		total += t
		start = i
		if total >= overlap {
			break
		}
	}
	if start < len(parts) {
		return strings.Join(parts[start:], " ")
	}
	// A single sentence longer than 2*overlap: keep its last words only.
	return lastWords(prev, overlap)
}

// lastWords returns the trailing words of s worth at most maxTokens.
func lastWords(s string, maxTokens int) string {
	words := strings.Fields(s)
	total := 0
	start := len(words)
	for i := len(words) - 1; i >= 0; i-- {
		total += TokenCount(words[i])
		if total > maxTokens {
			break
		}
		start = i
	}
	if start >= len(words) {
		return ""
	}
	return strings.Join(words[start:], " ")
}

// headingText extracts a Markdown-style heading's text ("## Foo" → "Foo").
// Only ATX headings count: setext headings are indistinguishable from short
// paragraphs without a Markdown parser, and a false positive here would put
// an arbitrary line in every citation.
func headingText(line string) string {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "#") {
		return ""
	}
	level := 0
	for level < len(line) && line[level] == '#' {
		level++
	}
	if level > 6 || level >= len(line) || line[level] != ' ' {
		return ""
	}
	return strings.TrimSpace(line[level+1:])
}
