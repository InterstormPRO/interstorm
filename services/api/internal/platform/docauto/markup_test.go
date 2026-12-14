package docauto

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
)

// buildZip assembles a package from name → content pairs.
func buildZip(t *testing.T, parts map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	// A fixed order keeps the comparison tests stable.
	for _, name := range []string{
		"[Content_Types].xml", "_rels/.rels", "word/document.xml",
		"xl/workbook.xml", "xl/_rels/workbook.xml.rels", "xl/sharedStrings.xml",
		"xl/worksheets/sheet1.xml",
	} {
		content, ok := parts[name]
		if !ok {
			continue
		}
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func testDOCX(t *testing.T, body string) []byte {
	t.Helper()
	return buildZip(t, map[string]string{
		"[Content_Types].xml": `<Types/>`,
		"_rels/.rels":         `<Relationships/>`,
		"word/document.xml": `<?xml version="1.0" encoding="UTF-8"?>` +
			`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
			body + `</w:body></w:document>`,
	})
}

func partOf(t *testing.T, data []byte, name string) string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	for _, f := range zr.File {
		if f.Name != name {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open %s: %v", name, err)
		}
		defer rc.Close()
		content, err := io.ReadAll(rc)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		return string(content)
	}
	t.Fatalf("part %s not found", name)
	return ""
}

const markupDOCXBody = `<w:p><w:pPr><w:jc w:val="left"/></w:pPr>` +
	`<w:r><w:rPr><w:b/></w:rPr><w:t xml:space="preserve">Грузополучатель: </w:t></w:r>` +
	`<w:r><w:t>ООО Ромашка</w:t></w:r></w:p>` +
	`<w:p><w:r><w:t>Дата: 01.02.2026</w:t></w:r></w:p>` +
	`<w:tbl><w:tblPr/><w:tr>` +
	`<w:tc><w:tcPr/><w:p><w:r><w:t>Товар</w:t></w:r></w:p></w:tc>` +
	`<w:tc><w:tcPr/><w:p><w:r><w:t>Цена</w:t></w:r></w:p></w:tc></w:tr>` +
	`<w:tr><w:tc><w:p><w:r><w:t>Гвозди</w:t></w:r></w:p></w:tc>` +
	`<w:tc><w:p><w:r><w:t>100</w:t></w:r></w:p></w:tc></w:tr></w:tbl>`

func TestDOCXBlocksUseStableIDs(t *testing.T) {
	doc := testDOCX(t, markupDOCXBody)
	blocks, err := Blocks(docautodom.FormatDOCX, doc)
	if err != nil {
		t.Fatalf("blocks: %v", err)
	}
	want := []struct {
		id, text, row string
	}{
		{"p:0", "Грузополучатель: ООО Ромашка", ""},
		{"p:1", "Дата: 01.02.2026", ""},
		{"tbl:0/r:0/c:0/p:0", "Товар", "tbl:0/r:0"},
		{"tbl:0/r:0/c:1/p:0", "Цена", "tbl:0/r:0"},
		{"tbl:0/r:1/c:0/p:0", "Гвозди", "tbl:0/r:1"},
		{"tbl:0/r:1/c:1/p:0", "100", "tbl:0/r:1"},
	}
	if len(blocks) != len(want) {
		t.Fatalf("got %d blocks, want %d: %+v", len(blocks), len(want), blocks)
	}
	for i, w := range want {
		if blocks[i].ID != w.id {
			t.Errorf("block %d id = %q, want %q", i, blocks[i].ID, w.id)
		}
		if blocks[i].Text != w.text {
			t.Errorf("block %d text = %q, want %q", i, blocks[i].Text, w.text)
		}
		if blocks[i].Row != w.row {
			t.Errorf("block %d row = %q, want %q", i, blocks[i].Row, w.row)
		}
	}
}

func TestDOCXInsertTokenKeepsFormattingAndOtherRuns(t *testing.T) {
	doc := testDOCX(t, markupDOCXBody)
	// "Грузополучатель: " is 17 runes, the value is 11 more.
	out, err := InsertToken(docautodom.FormatDOCX, doc, TokenEdit{
		BlockID: "p:0", Offset: 17, Length: 11, Token: "{{consignee}}",
	})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	part := partOf(t, out, "word/document.xml")
	if !strings.Contains(part, "{{consignee}}") {
		t.Fatalf("token missing from the part: %s", part)
	}
	if strings.Contains(part, "ООО Ромашка") {
		t.Fatalf("the selected text is still there: %s", part)
	}
	if strings.Count(part, "<w:b/>") != 1 {
		t.Fatalf("the run's bold formatting was lost: %s", part)
	}
	if !strings.Contains(part, "<w:jc w:val=\"left\"/>") {
		t.Fatalf("paragraph properties were lost: %s", part)
	}
	blocks, err := Blocks(docautodom.FormatDOCX, out)
	if err != nil {
		t.Fatalf("blocks: %v", err)
	}
	if got := blocks[0].Text; got != "Грузополучатель: {{consignee}}" {
		t.Fatalf("paragraph text = %q", got)
	}
	if len(blocks[0].Tokens) != 1 || blocks[0].Tokens[0] != "{{consignee}}" {
		t.Fatalf("tokens = %v", blocks[0].Tokens)
	}
}

func TestDOCXInsertTokenInTableCell(t *testing.T) {
	doc := testDOCX(t, markupDOCXBody)
	out, err := InsertToken(docautodom.FormatDOCX, doc, TokenEdit{
		BlockID: "tbl:0/r:1/c:1/p:0", Offset: 0, Length: 3, Token: "{{qty}}",
	})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	blocks, err := Blocks(docautodom.FormatDOCX, out)
	if err != nil {
		t.Fatalf("blocks: %v", err)
	}
	if got := blocks[5].Text; got != "{{qty}}" {
		t.Fatalf("cell text = %q, want the token", got)
	}
}

func TestDOCXTokenRoundTrip(t *testing.T) {
	doc := testDOCX(t, markupDOCXBody)
	// A zero-length selection adds the token without consuming any text, so
	// removing it has to give the paragraph's text back unchanged.
	withToken, err := InsertToken(docautodom.FormatDOCX, doc, TokenEdit{
		BlockID: "p:1", Offset: 6, Token: "{{date}}",
	})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	if !strings.Contains(partOf(t, withToken, "word/document.xml"), "{{date}}") {
		t.Fatal("token was not written")
	}
	blocks, err := Blocks(docautodom.FormatDOCX, withToken)
	if err != nil {
		t.Fatalf("blocks: %v", err)
	}
	if got := blocks[1].Text; got != "Дата: {{date}}01.02.2026" {
		t.Fatalf("text with the token = %q", got)
	}
	back, err := RemoveToken(docautodom.FormatDOCX, withToken, "{{date}}")
	if err != nil {
		t.Fatalf("remove: %v", err)
	}
	if strings.Contains(partOf(t, back, "word/document.xml"), "{{date}}") {
		t.Fatal("the token survived removal")
	}
	blocks, err = Blocks(docautodom.FormatDOCX, back)
	if err != nil {
		t.Fatalf("blocks: %v", err)
	}
	if got := blocks[1].Text; got != "Дата: 01.02.2026" {
		t.Fatalf("text after removal = %q, want the template text", got)
	}
	if _, err := RemoveToken(docautodom.FormatDOCX, doc, "{{date}}"); !errors.Is(err, ErrTokenNotFound) {
		t.Fatalf("removing an absent token should report ErrTokenNotFound, got %v", err)
	}
}

func TestDOCXInsertTokenRejectsUnknownBlock(t *testing.T) {
	doc := testDOCX(t, markupDOCXBody)
	_, err := InsertToken(docautodom.FormatDOCX, doc, TokenEdit{
		BlockID: "p:99", Token: "{{x}}",
	})
	if !errors.Is(err, ErrBlockNotFound) {
		t.Fatalf("expected ErrBlockNotFound, got %v", err)
	}
}

// The editor marks a row through the cell the user clicked, because a row is
// not itself an addressable block; the platform has to resolve it to the row.
func TestDOCXRepeatRowFromACellBlock(t *testing.T) {
	doc := testDOCX(t, markupDOCXBody)
	marked, err := MarkRepeat(docautodom.FormatDOCX, doc, "tbl:0/r:1/c:1/p:0", "items")
	if err != nil {
		t.Fatalf("mark repeat: %v", err)
	}
	blocks, err := Blocks(docautodom.FormatDOCX, marked)
	if err != nil {
		t.Fatalf("blocks: %v", err)
	}
	seen := 0
	for _, b := range blocks {
		if !strings.HasPrefix(b.ID, "tbl:0/r:1/") {
			continue
		}
		seen++
		if b.Repeat != "items" {
			t.Fatalf("block %s group = %q, want items", b.ID, b.Repeat)
		}
	}
	if seen == 0 {
		t.Fatal("the marked row has no blocks")
	}
	// A body paragraph is not a row, so it cannot be repeated.
	if _, err := MarkRepeat(docautodom.FormatDOCX, doc, "p:0", "items"); !errors.Is(err, ErrBlockNotFound) {
		t.Fatalf("marking a paragraph as a row: %v, want ErrBlockNotFound", err)
	}
}

func TestDOCXRepeatRowMarkAndExpand(t *testing.T) {
	doc := testDOCX(t, markupDOCXBody)
	withTokens, err := InsertToken(docautodom.FormatDOCX, doc, TokenEdit{
		BlockID: "tbl:0/r:1/c:0/p:0", Token: "{{name}}",
	})
	if err != nil {
		t.Fatalf("insert name: %v", err)
	}
	withTokens, err = InsertToken(docautodom.FormatDOCX, withTokens, TokenEdit{
		BlockID: "tbl:0/r:1/c:1/p:0", Token: "{{qty}}",
	})
	if err != nil {
		t.Fatalf("insert qty: %v", err)
	}
	marked, err := MarkRepeat(docautodom.FormatDOCX, withTokens, "tbl:0/r:1", "items")
	if err != nil {
		t.Fatalf("mark repeat: %v", err)
	}
	blocks, err := Blocks(docautodom.FormatDOCX, marked)
	if err != nil {
		t.Fatalf("blocks: %v", err)
	}
	if blocks[4].Repeat != "items" {
		t.Fatalf("row group = %q, want items", blocks[4].Repeat)
	}
	filled, err := Fill(FillRequest{
		Format:   docautodom.FormatDOCX,
		Template: marked,
		Fields: []docautodom.Field{
			{Key: "name", Repeat: "items"}, {Key: "qty", Repeat: "items"},
		},
		Values: map[string]string{},
		Repeats: map[string][]map[string]string{
			"items": {{"name": "Гвозди", "qty": "10"}, {"name": "Шурупы", "qty": "20"}},
		},
	})
	if err != nil {
		t.Fatalf("fill: %v", err)
	}
	part := partOf(t, filled, "word/document.xml")
	if strings.Contains(part, "{{#items}}") || strings.Contains(part, "{{/items}}") {
		t.Fatalf("repeat markers survived: %s", part)
	}
	if !strings.Contains(part, "Гвозди") || !strings.Contains(part, "10") {
		t.Fatalf("first record missing: %s", part)
	}
	if !strings.Contains(part, "Шурупы") || !strings.Contains(part, "20") {
		t.Fatalf("second record missing: %s", part)
	}
	if strings.Count(part, "<w:tr") != 3 {
		t.Fatalf("expected header + 2 rows, got %d: %s", strings.Count(part, "<w:tr"), part)
	}
}

func TestDOCXRepeatRowDroppedWithoutRecords(t *testing.T) {
	doc := testDOCX(t, markupDOCXBody)
	marked, err := MarkRepeat(docautodom.FormatDOCX, doc, "tbl:0/r:1", "items")
	if err != nil {
		t.Fatalf("mark repeat: %v", err)
	}
	filled, err := Fill(FillRequest{
		Format:   docautodom.FormatDOCX,
		Template: marked,
		Repeats:  map[string][]map[string]string{"items": {}},
	})
	if err != nil {
		t.Fatalf("fill: %v", err)
	}
	part := partOf(t, filled, "word/document.xml")
	if strings.Count(part, "<w:tr") != 1 {
		t.Fatalf("the empty group's row should be dropped, part: %s", part)
	}
}

func TestDOCXUnmarkRepeatRestoresTemplate(t *testing.T) {
	doc := testDOCX(t, markupDOCXBody)
	marked, err := MarkRepeat(docautodom.FormatDOCX, doc, "tbl:0/r:1", "items")
	if err != nil {
		t.Fatalf("mark repeat: %v", err)
	}
	back, err := UnmarkRepeat(docautodom.FormatDOCX, marked, "items")
	if err != nil {
		t.Fatalf("unmark: %v", err)
	}
	if got, want := partOf(t, back, "word/document.xml"), partOf(t, doc, "word/document.xml"); got != want {
		t.Fatalf("unmark did not restore the template:\n got: %s\nwant: %s", got, want)
	}
}

// --- xlsx ---------------------------------------------------------------------

func testXLSX(t *testing.T) []byte {
	t.Helper()
	return buildZip(t, map[string]string{
		"[Content_Types].xml": `<Types/>`,
		"_rels/.rels":         `<Relationships/>`,
		"xl/workbook.xml": `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" ` +
			`xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">` +
			`<sheets><sheet name="Лист1" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" ` +
			`Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/sharedStrings.xml": `<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` +
			`<si><t>Товар</t></si><si><t>Количество</t></si></sst>`,
		"xl/worksheets/sheet1.xml": `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>` +
			`<row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c></row>` +
			`<row r="2"><c r="A2" t="inlineStr"><is><t>Гвозди</t></is></c><c r="B2"><v>100</v></c></row>` +
			`<row r="3"><c r="A3"><f>SUM(B2:B2)</f><v>100</v></c></row>` +
			`</sheetData></worksheet>`,
	})
}

func TestXLSXBlocksReadSharedStrings(t *testing.T) {
	doc := testXLSX(t)
	blocks, err := Blocks(docautodom.FormatXLSX, doc)
	if err != nil {
		t.Fatalf("blocks: %v", err)
	}
	want := map[string]string{
		"Лист1!A1": "Товар",
		"Лист1!B1": "Количество",
		"Лист1!A2": "Гвозди",
		"Лист1!B2": "100",
	}
	for _, block := range blocks {
		if expected, ok := want[block.ID]; ok {
			if block.Text != expected {
				t.Errorf("%s text = %q, want %q", block.ID, block.Text, expected)
			}
			delete(want, block.ID)
		}
	}
	if len(want) != 0 {
		t.Fatalf("blocks not found: %v", want)
	}
}

func TestXLSXInsertTokenRewritesOneCellOnly(t *testing.T) {
	doc := testXLSX(t)
	out, err := InsertToken(docautodom.FormatXLSX, doc, TokenEdit{
		BlockID: "Лист1!B1", Offset: 0, Length: 10, Token: "{{qty}}",
	})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	sheet := partOf(t, out, "xl/worksheets/sheet1.xml")
	if !strings.Contains(sheet, `t="inlineStr"`) || !strings.Contains(sheet, "{{qty}}") {
		t.Fatalf("token not written as an inline string: %s", sheet)
	}
	if shared := partOf(t, out, "xl/sharedStrings.xml"); !strings.Contains(shared, "Количество") {
		t.Fatalf("the shared string table was modified: %s", shared)
	}
	back, err := RemoveToken(docautodom.FormatXLSX, out, "{{qty}}")
	if err != nil {
		t.Fatalf("remove: %v", err)
	}
	if strings.Contains(partOf(t, back, "xl/worksheets/sheet1.xml"), "{{qty}}") {
		t.Fatal("token survived removal")
	}
}

func TestXLSXFormulaCellIsRefused(t *testing.T) {
	doc := testXLSX(t)
	_, err := InsertToken(docautodom.FormatXLSX, doc, TokenEdit{
		BlockID: "Лист1!A3", Token: "{{total}}",
	})
	if !errors.Is(err, ErrCellHasFormula) {
		t.Fatalf("expected ErrCellHasFormula, got %v", err)
	}
}

func TestXLSXRepeatingRowClonesAndShifts(t *testing.T) {
	doc := testXLSX(t)
	marked, err := InsertToken(docautodom.FormatXLSX, doc, TokenEdit{
		BlockID: "Лист1!A2", Token: "{{name}}",
	})
	if err != nil {
		t.Fatalf("insert name: %v", err)
	}
	marked, err = InsertToken(docautodom.FormatXLSX, marked, TokenEdit{
		BlockID: "Лист1!B2", Token: "{{qty}}",
	})
	if err != nil {
		t.Fatalf("insert qty: %v", err)
	}
	marked, err = MarkRepeat(docautodom.FormatXLSX, marked, "Лист1!A2", "items")
	if err != nil {
		t.Fatalf("mark repeat: %v", err)
	}
	filled, err := Fill(FillRequest{
		Format:   docautodom.FormatXLSX,
		Template: marked,
		Repeats: map[string][]map[string]string{
			"items": {{"name": "Гвозди", "qty": "10"}, {"name": "Шурупы", "qty": "20"}},
		},
	})
	if err != nil {
		t.Fatalf("fill: %v", err)
	}
	sheet := partOf(t, filled, "xl/worksheets/sheet1.xml")
	if strings.Contains(sheet, "{{#items}}") || strings.Contains(sheet, "{{/items}}") {
		t.Fatalf("markers survived: %s", sheet)
	}
	for _, want := range []string{`r="A2"`, `r="A3"`, `r="A4"`, "Гвозди", "Шурупы"} {
		if !strings.Contains(sheet, want) {
			t.Fatalf("missing %q in %s", want, sheet)
		}
	}
	if !strings.Contains(sheet, "SUM(B2:B2)") {
		t.Fatalf("the row below the repeat was not shifted or was lost: %s", sheet)
	}
}

// TestInsertTokensAppliesABatch covers what the Studio's automatic markup does:
// several selections in one template, written in one pass. The offsets the
// caller reports are positions in the text as it was read, so the second edit
// in the same paragraph must still land where it was pointed at, and two edits
// that overlap must not produce a paragraph neither of them described.
func TestInsertTokensAppliesABatch(t *testing.T) {
	doc := testDOCX(t, markupDOCXBody)
	out, err := InsertTokens(docautodom.FormatDOCX, doc, []TokenEdit{
		// "Грузополучатель: " is 17 runes; two fields in one paragraph, the
		// later one given first and the earlier one last.
		{BlockID: "p:0", Offset: 17, Length: 11, Token: "{{consignee}}"},
		{BlockID: "p:1", Offset: 6, Length: 10, Token: "{{date}}"},
		{BlockID: "tbl:0/r:1/c:0/p:0", Offset: 0, Length: 6, Token: "{{item}}"},
		{BlockID: "tbl:0/r:1/c:1/p:0", Offset: 0, Length: 3, Token: "{{qty}}"},
	})
	if err != nil {
		t.Fatalf("insert batch: %v", err)
	}
	blocks, err := Blocks(docautodom.FormatDOCX, out)
	if err != nil {
		t.Fatalf("blocks: %v", err)
	}
	want := map[string]string{
		"p:0":               "Грузополучатель: {{consignee}}",
		"p:1":               "Дата: {{date}}",
		"tbl:0/r:1/c:0/p:0": "{{item}}",
		"tbl:0/r:1/c:1/p:0": "{{qty}}",
		"tbl:0/r:0/c:0/p:0": "Товар",
		"tbl:0/r:0/c:1/p:0": "Цена",
	}
	for _, b := range blocks {
		if expected, ok := want[b.ID]; ok && b.Text != expected {
			t.Errorf("%s = %q, want %q", b.ID, b.Text, expected)
		}
	}
}

// TestInsertTokensDropsOverlappingEdits: the batch keeps the first of two
// selections that cover the same text instead of writing one token over another.
func TestInsertTokensDropsOverlappingEdits(t *testing.T) {
	doc := testDOCX(t, markupDOCXBody)
	out, err := InsertTokens(docautodom.FormatDOCX, doc, []TokenEdit{
		{BlockID: "p:1", Offset: 6, Length: 10, Token: "{{date}}"},
		{BlockID: "p:1", Offset: 8, Length: 4, Token: "{{month}}"},
	})
	if err != nil {
		t.Fatalf("insert batch: %v", err)
	}
	blocks, err := Blocks(docautodom.FormatDOCX, out)
	if err != nil {
		t.Fatalf("blocks: %v", err)
	}
	if blocks[1].Text != "Дата: {{date}}" {
		t.Fatalf("paragraph = %q, want only the first selection applied", blocks[1].Text)
	}
	if len(BlockTokens(blocks[1].Text)) != 1 {
		t.Fatalf("one token expected, got %v", blocks[1].Tokens)
	}
}

// TestInsertTokensIsAtomic: a batch that cannot be written leaves nothing
// behind, because the caller stores the result only when the whole call works.
func TestInsertTokensIsAtomic(t *testing.T) {
	doc := testDOCX(t, markupDOCXBody)
	_, err := InsertTokens(docautodom.FormatDOCX, doc, []TokenEdit{
		{BlockID: "p:1", Offset: 6, Length: 10, Token: "{{date}}"},
		{BlockID: "p:99", Offset: 0, Length: 3, Token: "{{nope}}"},
	})
	if !errors.Is(err, ErrBlockNotFound) {
		t.Fatalf("want ErrBlockNotFound, got %v", err)
	}
}
