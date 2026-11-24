package ingest

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTokenCount(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want int
	}{
		{"empty", "", 0},
		{"punctuation only", "— ... !!!", 0},
		{"two words", "hello world", 3}, // ceil(2*4/3)
		{"hyphenated splits into words", "state-of-the-art", 6},
		{"cyrillic words", "база знаний", 3},
		{"cjk characters", "知识库", 3},
		{"mixed", "RAG 知识库 works", 6},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := TokenCount(tt.in); got != tt.want {
				t.Fatalf("TokenCount(%q) = %d, want %d", tt.in, got, tt.want)
			}
		})
	}
}

func TestSplitEmpty(t *testing.T) {
	if got := Split("   \n\n \n", 800, 150); got != nil {
		t.Fatalf("Split of blank text = %v, want nil", got)
	}
}

func TestSplitHonoursTargetAndOverlap(t *testing.T) {
	const (
		target  = 120
		overlap = 30
	)
	text := testParagraphs(40, 3)
	chunks := Split(text, target, overlap)
	if len(chunks) < 5 {
		t.Fatalf("got %d chunks from %d tokens of text, want several", len(chunks), TokenCount(text))
	}
	for _, c := range chunks {
		if c.Content == "" {
			t.Fatalf("chunk %d is empty", c.Index)
		}
		// Packing is by new text; the repeated tail may add up to 2*overlap.
		if c.Tokens > target+2*overlap {
			t.Fatalf("chunk %d has %d tokens, more than target(%d)+2*overlap(%d)", c.Index, c.Tokens, target, 2*overlap)
		}
		if got := TokenCount(c.Content); got != c.Tokens {
			t.Fatalf("chunk %d Tokens=%d, but TokenCount(Content)=%d", c.Index, c.Tokens, got)
		}
		if !utf8.ValidString(c.Content) {
			t.Fatalf("chunk %d is not valid UTF-8", c.Index)
		}
	}
	for i, c := range chunks {
		if c.Index != i {
			t.Fatalf("chunk at position %d has Index=%d", i, c.Index)
		}
	}
}

func TestSplitOverlapRepeatsPreviousChunkTail(t *testing.T) {
	const overlap = 30
	text := testParagraphs(20, 2)
	chunks := Split(text, 120, overlap)
	if len(chunks) < 3 {
		t.Fatalf("need at least 3 chunks, got %d", len(chunks))
	}
	for i := 1; i < len(chunks); i++ {
		// The repeated tail is the run of trailing sentences of the previous
		// chunk that covers about `overlap` tokens; it is prefixed to this
		// chunk before the new text, and ends with the previous chunk's own
		// last sentence.
		prefix := chunks[i].Content
		if j := strings.Index(prefix, "\n\n"); j >= 0 {
			prefix = prefix[:j]
		}
		heads := sentences(prefix)
		if len(heads) == 0 {
			t.Fatalf("chunk %d has no overlap prefix", i)
		}
		prevSentences := sentences(chunks[i-1].Content)
		prevLast := prevSentences[len(prevSentences)-1]
		if heads[len(heads)-1] != prevLast {
			t.Fatalf("chunk %d overlap ends with %q, want the previous chunk's last sentence %q",
				i, heads[len(heads)-1], prevLast)
		}
		if got := TokenCount(strings.Join(heads, " ")); got > 2*overlap {
			t.Fatalf("chunk %d repeats %d tokens, more than 2*overlap(%d)", i, got, 2*overlap)
		}
		// The prefixed sentences must really be the previous chunk's suffix.
		for _, h := range heads {
			if !strings.Contains(chunks[i-1].Content, h) {
				t.Fatalf("chunk %d overlap sentence %q is not from the previous chunk", i, h)
			}
		}
	}
}

func TestSplitKeepsHeadingOnFollowingChunks(t *testing.T) {
	text := "# Installation\n\n" +
		strings.Repeat("Install the server and configure the database before starting the service. ", 20) +
		"\n\n## Upgrades\n\n" +
		strings.Repeat("Upgrade by pulling the new images and restarting the stack in place. ", 20)
	chunks := Split(text, 80, 20)
	if len(chunks) < 3 {
		t.Fatalf("need several chunks, got %d", len(chunks))
	}
	if chunks[0].Heading != "Installation" {
		t.Fatalf("first chunk heading = %q, want Installation", chunks[0].Heading)
	}
	var sawUpgrades bool
	for _, c := range chunks {
		if c.Heading == "Upgrades" {
			sawUpgrades = true
		}
		if c.Heading == "" {
			t.Fatalf("chunk %d lost its heading: %q", c.Index, firstLine(c.Content))
		}
	}
	if !sawUpgrades {
		t.Fatal("no chunk carried the second heading")
	}
}

func TestSplitSplitsOversizeParagraphByWords(t *testing.T) {
	const target = 100
	text := strings.TrimSpace(strings.Repeat("word ", 2000))
	chunks := Split(text, target, 20)
	if len(chunks) < 10 {
		t.Fatalf("got %d chunks for a 2000-word paragraph with target %d", len(chunks), target)
	}
	for _, c := range chunks {
		if c.Tokens > target+2*20 {
			t.Fatalf("chunk %d has %d tokens, over the limit", c.Index, c.Tokens)
		}
	}
	// No text may be lost in the hard split.
	joined := ""
	for _, c := range chunks {
		joined += c.Content + " "
	}
	if got, want := strings.Count(joined, "word"), 2000; got < want {
		t.Fatalf("hard split lost words: %d of %d survived", got, want)
	}
}

func TestSplitDoesNotCompoundOverlap(t *testing.T) {
	chunks := Split(testParagraphs(30, 2), 100, 40)
	for i := 2; i < len(chunks); i++ {
		// The overlap of chunk i comes from chunk i-1's own text, not from
		// the copy chunk i-1 already repeats, so no chunk grows monotonically.
		if chunks[i].Tokens > 100+2*40 {
			t.Fatalf("chunk %d grew to %d tokens", i, chunks[i].Tokens)
		}
	}
}

func testParagraphs(n, sentencesPerParagraph int) string {
	var b strings.Builder
	for p := 0; p < n; p++ {
		for s := 0; s < sentencesPerParagraph; s++ {
			fmt.Fprintf(&b, "Paragraph %d sentence %d explains a step of the ingestion pipeline in detail. ", p, s)
		}
		b.WriteString("\n\n")
	}
	return b.String()
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
