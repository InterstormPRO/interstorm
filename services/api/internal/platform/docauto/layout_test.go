package docauto

import "testing"

// word is a text-layer word at a position; the coordinates are PDF points with
// the origin at the page's bottom-left, which is what the doc-worker reports.
func word(text string, page int, x, y float64) Word {
	return Word{Text: text, Page: page, X: x, Y: y, W: 20, H: 8}
}

func TestAlignBlocksPlacesParagraphsInReadingOrder(t *testing.T) {
	blocks := []Block{
		{ID: "p:0", Kind: BlockParagraph, Text: "Грузополучатель: ООО Ромашка"},
		{ID: "p:1", Kind: BlockParagraph, Text: "Дата: 01.02.2026"},
	}
	words := []Word{
		// Deliberately out of order: the text layer reports per content stream.
		word("01.02.2026", 1, 120, 700),
		word("Грузополучатель:", 1, 60, 780),
		word("Дата:", 1, 60, 700),
		word("ООО", 1, 150, 780),
		word("Ромашка", 1, 185, 780),
	}

	got, aligned := AlignBlocks(blocks, words)
	if !aligned {
		t.Fatalf("AlignBlocks reported no box, want aligned")
	}
	if got[0].Page != 1 {
		t.Errorf("p:0 page = %d, want 1", got[0].Page)
	}
	if got[0].Rect == nil {
		t.Fatalf("p:0 has no rect")
	}
	// The union of the three label words spans from the label's left edge to
	// the last word's right edge, at the higher y of the first line.
	if got[0].Rect.Y != 780 {
		t.Errorf("p:0 rect y = %v, want 780", got[0].Rect.Y)
	}
	if got[0].Rect.X != 60 {
		t.Errorf("p:0 rect x = %v, want 60", got[0].Rect.X)
	}
	if got[1].Rect == nil || got[1].Rect.Y != 700 {
		t.Errorf("p:1 rect = %+v, want y 700", got[1].Rect)
	}
}

func TestAlignBlocksLeavesUnmatchedBlockWithoutRect(t *testing.T) {
	blocks := []Block{
		{ID: "p:0", Kind: BlockParagraph, Text: "Дата: 01.02.2026"},
		{ID: "p:1", Kind: BlockParagraph, Text: "Подпись получателя"},
	}
	words := []Word{
		word("Дата:", 1, 60, 700),
		word("01.02.2026", 1, 120, 700),
	}

	got, aligned := AlignBlocks(blocks, words)
	if !aligned {
		t.Fatalf("AlignBlocks reported no box, want the first block placed")
	}
	if got[0].Rect == nil {
		t.Errorf("p:0 should be placed")
	}
	if got[1].Rect != nil {
		t.Errorf("p:1 rect = %+v, want nil for a block the page does not contain", got[1].Rect)
	}
	if got[1].Page != 0 {
		t.Errorf("p:1 page = %d, want 0", got[1].Page)
	}
}

func TestAlignBlocksIgnoresTokensAndPunctuation(t *testing.T) {
	blocks := []Block{
		// The rendered page shows the template before markup, so a placeholder
		// has no word of its own and must not stop the match.
		{ID: "p:0", Kind: BlockParagraph, Text: "Итого: {{total}} руб."},
	}
	words := []Word{
		word("ИТОГО", 1, 60, 700),
		word("руб", 1, 120, 700),
	}

	got, aligned := AlignBlocks(blocks, words)
	if !aligned {
		t.Fatalf("AlignBlocks reported no box, want the token-free words matched")
	}
	if got[0].Rect == nil {
		t.Fatalf("p:0 has no rect")
	}
	if got[0].Rect.X != 60 || got[0].Rect.W != 80 {
		t.Errorf("p:0 rect = %+v, want x 60 w 80", got[0].Rect)
	}
}

func TestAlignBlocksWithoutWords(t *testing.T) {
	blocks := []Block{{ID: "p:0", Kind: BlockParagraph, Text: "Дата: 01.02.2026"}}

	got, aligned := AlignBlocks(blocks, nil)
	if aligned {
		t.Errorf("AlignBlocks reported aligned without any words")
	}
	if got[0].Rect != nil {
		t.Errorf("p:0 rect = %+v, want nil", got[0].Rect)
	}
}

func TestAlignBlocksMatchesAcrossPages(t *testing.T) {
	blocks := []Block{
		{ID: "p:0", Kind: BlockParagraph, Text: "Первая страница"},
		{ID: "p:1", Kind: BlockParagraph, Text: "Вторая страница"},
	}
	words := []Word{
		word("Первая", 1, 60, 700),
		word("страница", 1, 120, 700),
		word("Вторая", 2, 60, 780),
		word("страница", 2, 120, 780),
	}

	got, aligned := AlignBlocks(blocks, words)
	if !aligned {
		t.Fatalf("AlignBlocks reported no box")
	}
	if got[0].Page != 1 || got[1].Page != 2 {
		t.Errorf("pages = %d, %d; want 1, 2", got[0].Page, got[1].Page)
	}
}
