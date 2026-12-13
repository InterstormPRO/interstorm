package docauto

import (
	"strings"
	"testing"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
	platformdocauto "github.com/InterstormPRO/interstorm/services/api/internal/platform/docauto"
)

// The matcher is tested as what it is: a pure function over the template's
// blocks and the form's fields. The document formats themselves are the
// platform package's problem; here the question is only whether a name found in
// a blank form points at the right runes.

func paraBlock(id, text string) platformdocauto.Block {
	return platformdocauto.Block{ID: id, Kind: platformdocauto.BlockParagraph, Text: text}
}

// docxCell builds a table cell the way the platform names one: the row id
// carries the table's path, and the paragraph inside the cell continues it.
func docxCell(table string, row int, col string, text string) platformdocauto.Block {
	rowID := table + "/r:" + itoa(row)
	return platformdocauto.Block{
		ID: rowID + "/" + col + "/p:0", Kind: platformdocauto.BlockCell, Text: text,
		Table: table, Row: rowID,
	}
}

func xlsxCell(ref, text string) platformdocauto.Block {
	sheet, column, row := splitRefForTest(ref)
	return platformdocauto.Block{
		ID: ref, Kind: platformdocauto.BlockCell, Text: text,
		Sheet: sheet, Cell: column + row, RowIndex: atoiRunes(row),
	}
}

func splitRefForTest(ref string) (string, string, string) {
	at := strings.Index(ref, "!")
	rest := ref[at+1:]
	letters := 0
	for letters < len(rest) && rest[letters] >= 'A' && rest[letters] <= 'Z' {
		letters++
	}
	return ref[:at], rest[:letters], rest[letters:]
}

// placedOf maps a field key to where the matcher says its value goes.
func placedOf(t *testing.T, out *docautodom.MarkupSuggestions) map[string]docautodom.MarkupSuggestion {
	t.Helper()
	m := make(map[string]docautodom.MarkupSuggestion, len(out.Suggestions))
	for _, s := range out.Suggestions {
		m[s.FieldKey] = s
	}
	return m
}

func TestSuggestLabelWithValue(t *testing.T) {
	blocks := []platformdocauto.Block{
		paraBlock("p:0", "Номер: 26-24"),
		paraBlock("p:1", "Дата: 18.03.2026"),
		paraBlock("p:2", "Сумма: 120 000 руб."),
	}
	fields := []docautodom.Field{
		{Key: "number", Label: "Номер"},
		{Key: "date", Label: "Дата", Type: docautodom.FieldDate},
		{Key: "total", Label: "Сумма", Type: docautodom.FieldNumber},
	}
	out := suggestMarkup(fields, blocks)
	got := placedOf(t, out)
	if len(out.Suggestions) != 3 {
		t.Fatalf("want 3 suggestions, got %d (%+v)", len(out.Suggestions), out.Suggestions)
	}
	if len(out.Unresolved) != 0 {
		t.Fatalf("nothing should be left over, got %v", out.Unresolved)
	}
	for key, wantBlock := range map[string]string{"number": "p:0", "date": "p:1", "total": "p:2"} {
		s, ok := got[key]
		if !ok {
			t.Fatalf("%s was not suggested", key)
		}
		if s.BlockID != wantBlock {
			t.Errorf("%s: block %s, want %s", key, s.BlockID, wantBlock)
		}
		text := blocksBlockText(blocks, s.BlockID)
		want := strings.SplitN(text, ": ", 2)[1]
		runes := []rune(text)
		if got := string(runes[s.Offset : s.Offset+s.Length]); got != want {
			t.Errorf("%s: span = %q, want %q at offset %d", key, got, want, s.Offset)
		}
	}
	if got["number"].Snippet != "26-24" {
		t.Errorf("snippet = %q, want 26-24", got["number"].Snippet)
	}
	if got["total"].Snippet != "120 000 руб." {
		t.Errorf("snippet = %q, want the whole tail", got["total"].Snippet)
	}
	if got["number"].Reason != docautodom.MarkupReasonLabel {
		t.Errorf("reason = %q, want label", got["number"].Reason)
	}
}

func blocksBlockText(blocks []platformdocauto.Block, id string) string {
	for _, b := range blocks {
		if b.ID == id {
			return b.Text
		}
	}
	return ""
}

func TestSuggestBlankAfterLabel(t *testing.T) {
	for _, text := range []string{
		"Номер: ______",
		"Номер: ДД.ММ.ГГГГ",
		"Номер: [впишите]",
		"Номер: 00.00.0000",
	} {
		blocks := []platformdocauto.Block{paraBlock("p:0", text)}
		out := suggestMarkup([]docautodom.Field{{Key: "number", Label: "Номер"}}, blocks)
		if len(out.Suggestions) != 1 {
			t.Fatalf("%q: want one suggestion, got %+v", text, out.Suggestions)
		}
		s := out.Suggestions[0]
		if s.Reason != docautodom.MarkupReasonBlank {
			t.Errorf("%q: reason = %q, want blank", text, s.Reason)
		}
		runes := []rune(text)
		if got := string(runes[s.Offset : s.Offset+s.Length]); got != strings.SplitN(text, ": ", 2)[1] {
			t.Errorf("%q: span = %q, want the blank", text, got)
		}
	}
}

func TestSuggestMaskWinsAndNeedsOnePlace(t *testing.T) {
	blocks := []platformdocauto.Block{
		paraBlock("p:0", "Грузополучатель: ООО Ромашка"),
		paraBlock("p:1", "Грузоотправитель: ООО Ромашка"),
		paraBlock("p:2", "Госномер: А 111 АА 777"),
	}
	fields := []docautodom.Field{
		{Key: "plate", Label: "Госномер", Mask: "@ ### @@ ###"},
		{Key: "receiver", Label: "Грузополучатель"},
		{Key: "sender", Label: "Грузоотправитель"},
	}
	out := suggestMarkup(fields, blocks)
	got := placedOf(t, out)
	plate, ok := got["plate"]
	if !ok {
		t.Fatalf("the masked field was not suggested: %+v", out.Suggestions)
	}
	if plate.Reason != docautodom.MarkupReasonMask || plate.Confidence != suggestConfMask {
		t.Errorf("reason/confidence = %s/%d, want mask/%d", plate.Reason, plate.Confidence, suggestConfMask)
	}
	if plate.BlockID != "p:2" {
		t.Errorf("block = %s, want p:2", plate.BlockID)
	}
	// The two lookalike company names are a label match each, not a guess: the
	// labels differ, so both are placed.
	if _, ok := got["receiver"]; !ok {
		t.Errorf("the labelled field was not suggested")
	}
}

func TestSuggestAmbiguousPatternResolvedByLabel(t *testing.T) {
	blocks := []platformdocauto.Block{
		paraBlock("p:0", "Дата отгрузки: 01.04.2026"),
		paraBlock("p:1", "Дата оплаты: 10.04.2026"),
	}
	fields := []docautodom.Field{{Key: "pay_date", Label: "Дата оплаты", Search: `\d{2}\.\d{2}\.\d{4}`}}
	out := suggestMarkup(fields, blocks)
	if len(out.Suggestions) != 1 {
		t.Fatalf("want one suggestion, got %+v", out.Suggestions)
	}
	s := out.Suggestions[0]
	if s.BlockID != "p:1" || s.Confidence != suggestConfMaskNamed {
		t.Errorf("got %s at confidence %d, want p:1 at %d", s.BlockID, s.Confidence, suggestConfMaskNamed)
	}
}

func TestSuggestSkipsTwoIdenticalPlaces(t *testing.T) {
	blocks := []platformdocauto.Block{
		paraBlock("p:0", "Номер: 12"),
		paraBlock("p:1", "Номер: 13"),
	}
	out := suggestMarkup([]docautodom.Field{{Key: "number", Label: "Номер"}}, blocks)
	if len(out.Suggestions) != 0 {
		t.Fatalf("a label used twice names nothing, got %+v", out.Suggestions)
	}
	if len(out.Unresolved) != 1 || out.Unresolved[0] != "number" {
		t.Errorf("unresolved = %v, want [number]", out.Unresolved)
	}
}

func TestSuggestWordBoundary(t *testing.T) {
	blocks := []platformdocauto.Block{paraBlock("p:0", "Номерной склад: большой")}
	out := suggestMarkup([]docautodom.Field{{Key: "number", Label: "Номер"}}, blocks)
	if len(out.Suggestions) != 0 {
		t.Fatalf("a label inside a longer word is not a match, got %+v", out.Suggestions)
	}
}

func TestSuggestAlreadyMarkedField(t *testing.T) {
	blocks := []platformdocauto.Block{paraBlock("p:0", "Номер: {{number}}")}
	out := suggestMarkup([]docautodom.Field{
		{Key: "number", Label: "Номер"},
		{Key: "date", Label: "Дата"},
	}, blocks)
	if len(out.Placed) != 1 || out.Placed[0] != "number" {
		t.Errorf("placed = %v, want [number]", out.Placed)
	}
	if len(out.Suggestions) != 0 {
		t.Errorf("nothing else can be found here, got %+v", out.Suggestions)
	}
}

func TestSuggestValueStopsAtNextLabel(t *testing.T) {
	blocks := []platformdocauto.Block{paraBlock("p:0", "Итого: 100 руб., НДС: 20 руб.")}
	out := suggestMarkup([]docautodom.Field{{Key: "total", Label: "Итого"}}, blocks)
	if len(out.Suggestions) != 1 {
		t.Fatalf("want one suggestion, got %+v", out.Suggestions)
	}
	s := out.Suggestions[0]
	runes := []rune(blocks[0].Text)
	if got := string(runes[s.Offset : s.Offset+s.Length]); strings.Contains(got, "20 руб") {
		t.Errorf("span = %q, must stop before the next label", got)
	}
}

func TestSuggestTableColumnAndRepeatRow(t *testing.T) {
	blocks := []platformdocauto.Block{
		docxCell("tbl:0", 0, "c:0", "Наименование"),
		docxCell("tbl:0", 0, "c:1", "Количество"),
		docxCell("tbl:0", 1, "c:0", "Стол письменный"),
		docxCell("tbl:0", 1, "c:1", "2"),
	}
	fields := []docautodom.Field{
		{Key: "name", Label: "Наименование", Repeat: "items"},
		{Key: "qty", Label: "Количество", Repeat: "items", Type: docautodom.FieldNumber},
	}
	out := suggestMarkup(fields, blocks)
	if len(out.Suggestions) != 2 {
		t.Fatalf("want both columns placed, got %+v", out.Suggestions)
	}
	for _, s := range out.Suggestions {
		if s.Reason != docautodom.MarkupReasonColumn {
			t.Errorf("%s: reason = %s, want column", s.FieldKey, s.Reason)
		}
		if !strings.Contains(s.BlockID, "r:1/") {
			t.Errorf("%s: block %s is not the data row", s.FieldKey, s.BlockID)
		}
		if s.Repeat != "items" || s.RepeatRow != "tbl:0/r:1" {
			t.Errorf("%s: repeat = %q/%q, want items and the data row", s.FieldKey, s.Repeat, s.RepeatRow)
		}
		if s.Offset != 0 {
			t.Errorf("%s: a column mark replaces the whole cell, offset = %d", s.FieldKey, s.Offset)
		}
	}
}

func TestSuggestSpreadsheetLabelToTheRight(t *testing.T) {
	blocks := []platformdocauto.Block{
		xlsxCell("Лист1!A1", "ИНН"),
		xlsxCell("Лист1!B1", "7712345678"),
	}
	out := suggestMarkup([]docautodom.Field{{Key: "inn", Label: "ИНН"}}, blocks)
	if len(out.Suggestions) != 1 {
		t.Fatalf("want one suggestion, got %+v", out.Suggestions)
	}
	s := out.Suggestions[0]
	if s.BlockID != "Лист1!B1" {
		t.Errorf("block = %s, want the cell to the right", s.BlockID)
	}
	if s.Reason != docautodom.MarkupReasonColumn {
		t.Errorf("reason = %s, want column", s.Reason)
	}
	if s.RepeatRow != "" {
		t.Errorf("no group here, repeat row = %q", s.RepeatRow)
	}
}

func TestSuggestDateShapeOnlyWhenUnique(t *testing.T) {
	fields := []docautodom.Field{{Key: "date", Type: docautodom.FieldDate}}
	one := suggestMarkup(fields, []platformdocauto.Block{paraBlock("p:0", "от 18 марта 2026 г."), paraBlock("p:1", "Срок: 01.04.2026")})
	if len(one.Suggestions) != 1 || one.Suggestions[0].Reason != docautodom.MarkupReasonShape {
		t.Fatalf("a unique date should be placed by shape, got %+v", one.Suggestions)
	}
	two := suggestMarkup(fields, []platformdocauto.Block{paraBlock("p:0", "01.04.2026"), paraBlock("p:1", "02.04.2026")})
	if len(two.Suggestions) != 0 {
		t.Errorf("two dates name nothing, got %+v", two.Suggestions)
	}
}

func TestSuggestJSONPaths(t *testing.T) {
	template := []byte(`{"invoice":{"number":"СЧ-1","date":"01.01.2026"},"items":[{"price":"100"}]}`)
	out, err := suggestJSONMarkup([]docautodom.Field{
		{Key: "number", Label: "Номер"},
		{Key: "bound", Label: "Привязано", Path: "invoice.date"},
		{Key: "price", Label: "Цена"},
		{Key: "unknown", Label: "Нет такого"},
	}, template)
	if err != nil {
		t.Fatalf("suggest: %v", err)
	}
	if len(out.Placed) != 1 || out.Placed[0] != "bound" {
		t.Errorf("placed = %v, want [bound]", out.Placed)
	}
	if len(out.Unresolved) != 1 || out.Unresolved[0] != "unknown" {
		t.Errorf("unresolved = %v, want [unknown]", out.Unresolved)
	}
	got := placedOf(t, out)
	if got["number"].Path != "invoice.number" {
		t.Errorf("number path = %q, want invoice.number", got["number"].Path)
	}
	if got["price"].Path != "items[].price" {
		t.Errorf("price path = %q, want items[].price", got["price"].Path)
	}
	if got["number"].Snippet != "СЧ-1" {
		t.Errorf("snippet = %q, want the template's own value", got["number"].Snippet)
	}
}

func TestSuggestDoesNotReuseOnePlace(t *testing.T) {
	// Two fields, one blank: whoever gets there first claims it, and the second
	// is reported as unresolved rather than written on top.
	blocks := []platformdocauto.Block{paraBlock("p:0", "Номер: ______")}
	out := suggestMarkup([]docautodom.Field{
		{Key: "number", Label: "Номер"},
		{Key: "copy", Label: "Номер"},
	}, blocks)
	if len(out.Suggestions) != 1 {
		t.Fatalf("one blank, one suggestion, got %+v", out.Suggestions)
	}
	if out.Suggestions[0].FieldKey != "number" {
		t.Errorf("the first field in form order should win, got %s", out.Suggestions[0].FieldKey)
	}
}
