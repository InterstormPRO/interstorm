package docauto

import (
	"bytes"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
)

// Spreadsheet markup works on cells: a user clicks a cell in the preview, names
// the field, and the cell receives the field's {{token}}. The cell is rewritten
// as an inline string, which keeps its style (the s attribute) and its position
// and needs no edit of the shared string table — a shared string is shared, so
// writing a token into it would put the token into every cell that reuses it.

var (
	xlsxSheetRE     = regexp.MustCompile(`<sheet\b([^>]*)/?>`)
	xlsxRelRE       = regexp.MustCompile(`<Relationship\b([^>]*)/?>`)
	xlsxStringItem  = regexp.MustCompile(`(?s)<si>(.*?)</si>`)
	xlsxTextNodeRE  = regexp.MustCompile(`(?s)<t(?:\s[^>]*)?>(.*?)</t>`)
	xlsxRowRE       = regexp.MustCompile(`(?s)<row\b([^>]*?)(?:/>|>(.*?)</row>)`)
	xlsxCellRE      = regexp.MustCompile(`(?s)<c\b([^>]*?)(?:/>|>(.*?)</c>)`)
	xlsxFormulaRE   = regexp.MustCompile(`<f[\s>/]`)
	xlsxAttrRE      = regexp.MustCompile(`\b([A-Za-z:]+)="([^"]*)"`)
	xlsxValueRE     = regexp.MustCompile(`(?s)<v>(.*?)</v>`)
	xlsxInlineStrRE = regexp.MustCompile(`(?s)<is>(.*?)</is>`)
)

// xlsxSheet is one worksheet: its visible name and the zip part behind it.
type xlsxSheet struct {
	Name string
	Part string
}

// xlsxWorkbook is enough of a workbook to read and rewrite cells.
type xlsxWorkbook struct {
	data   []byte
	sheets []xlsxSheet
	shared []string
}

// parseWorkbook resolves sheet names to parts and reads the shared string table.
func parseWorkbook(data []byte) (*xlsxWorkbook, error) {
	bookPart, err := readArchivePart(data, "xl/workbook.xml")
	if err != nil {
		return nil, err
	}
	relsPart, err := readArchivePart(data, "xl/_rels/workbook.xml.rels")
	if err != nil {
		return nil, err
	}
	rels := map[string]string{}
	for _, m := range xlsxRelRE.FindAllSubmatch(relsPart, -1) {
		attrs := attributes(m[1])
		if attrs["Id"] == "" || attrs["Target"] == "" {
			continue
		}
		rels[attrs["Id"]] = resolveXLSXTarget(attrs["Target"])
	}
	book := &xlsxWorkbook{data: data}
	for _, m := range xlsxSheetRE.FindAllSubmatch(bookPart, -1) {
		attrs := attributes(m[1])
		target := rels[attrs["r:id"]]
		if target == "" {
			continue
		}
		book.sheets = append(book.sheets, xlsxSheet{Name: attrs["name"], Part: target})
	}
	if len(book.sheets) == 0 {
		return nil, fmt.Errorf("%w: the workbook declares no sheets", docautodom.ErrInvalidInput)
	}
	if shared, err := readArchivePart(data, "xl/sharedStrings.xml"); err == nil {
		for _, m := range xlsxStringItem.FindAllSubmatch(shared, -1) {
			book.shared = append(book.shared, textNodes(m[1]))
		}
	}
	return book, nil
}

// resolveXLSXTarget turns a relationship target into a zip entry name.
func resolveXLSXTarget(target string) string {
	target = strings.TrimPrefix(target, "/")
	if strings.HasPrefix(target, "xl/") {
		return target
	}
	return "xl/" + target
}

// attributes reads an element's attributes into a map.
func attributes(raw []byte) map[string]string {
	out := map[string]string{}
	for _, m := range xlsxAttrRE.FindAllSubmatch(raw, -1) {
		out[string(m[1])] = string(m[2])
	}
	return out
}

// textNodes concatenates the <t> nodes of an XML fragment.
func textNodes(fragment []byte) string {
	var b strings.Builder
	for _, m := range xlsxTextNodeRE.FindAllSubmatch(fragment, -1) {
		b.WriteString(unescapeXML(string(m[1])))
	}
	return b.String()
}

// sheet finds a sheet by name.
func (b *xlsxWorkbook) sheet(name string) (xlsxSheet, error) {
	for _, s := range b.sheets {
		if s.Name == name {
			return s, nil
		}
	}
	return xlsxSheet{}, fmt.Errorf("%w: the workbook has no sheet %q", docautodom.ErrInvalidInput, name)
}

// blocks lists the non-empty cells of every sheet, in row then column order.
func (b *xlsxWorkbook) blocks() ([]Block, error) {
	var blocks []Block
	for _, sheet := range b.sheets {
		part, err := readArchivePart(b.data, sheet.Part)
		if err != nil {
			return nil, err
		}
		for _, cell := range b.cells(part) {
			if cell.text == "" {
				continue
			}
			blocks = append(blocks, Block{
				ID:       sheet.Name + "!" + cell.ref,
				Kind:     BlockCell,
				Text:     cell.text,
				Sheet:    sheet.Name,
				Cell:     cell.ref,
				RowIndex: cell.row,
				Tokens:   BlockTokens(cell.text),
				Repeat:   repeatGroupIn(cell.text),
			})
		}
	}
	return blocks, nil
}

// xlsxCell is one cell with its address, text and formula flag.
type xlsxCell struct {
	ref       string
	row       int
	text      string
	formula   bool
	style     string
	selfClose bool
}

// cells reads a sheet's cells in document order.
func (b *xlsxWorkbook) cells(part []byte) []xlsxCell {
	var out []xlsxCell
	for _, rowMatch := range xlsxRowRE.FindAllSubmatchIndex(part, -1) {
		rowAttrs := attributes(part[rowMatch[2]:rowMatch[3]])
		rowIndex, _ := strconv.Atoi(rowAttrs["r"])
		bodyStart, bodyEnd := rowMatch[4], rowMatch[5]
		if bodyStart < 0 || bodyEnd < 0 || bodyEnd > len(part) {
			continue
		}
		// The row's own cells only: a cell scanned with the whole part would be
		// attributed to every later row as well.
		body := part[bodyStart:bodyEnd]
		for _, m := range xlsxCellRE.FindAllSubmatchIndex(body, -1) {
			attrs := attributes(body[m[2]:m[3]])
			ref := attrs["r"]
			if ref == "" {
				continue
			}
			cellBody := []byte{}
			if m[4] >= 0 && m[5] >= 0 {
				cellBody = body[m[4]:m[5]]
			}
			cell := xlsxCell{
				ref:       ref,
				row:       rowIndex,
				style:     attrs["s"],
				formula:   xlsxFormulaRE.Match(cellBody),
				selfClose: m[4] < 0,
			}
			cell.text = b.cellText(attrs["t"], cellBody)
			out = append(out, cell)
		}
	}
	return out
}

// cellText is a cell's visible value.
func (b *xlsxWorkbook) cellText(kind string, body []byte) string {
	switch kind {
	case "s":
		m := xlsxValueRE.FindSubmatch(body)
		if m == nil {
			return ""
		}
		idx, err := strconv.Atoi(strings.TrimSpace(string(m[1])))
		if err != nil || idx < 0 || idx >= len(b.shared) {
			return ""
		}
		return b.shared[idx]
	case "inlineStr":
		if m := xlsxInlineStrRE.FindSubmatch(body); m != nil {
			return textNodes(m[1])
		}
		return ""
	default:
		if m := xlsxValueRE.FindSubmatch(body); m != nil {
			return unescapeXML(string(m[1]))
		}
		return ""
	}
}

// --- row repeats --------------------------------------------------------------

// xlsxRefRE matches the row number of a cell reference ("B12") or of a row
// element ("<row r="12">"), which is what duplicating a row has to renumber.
var xlsxRefRE = regexp.MustCompile(`(\br=")([A-Za-z]*)(\d+)(")`)

// xlsxExpandRepeats replaces every marked spreadsheet row with one row per
// record, shifting the rows below it so the sheet keeps its layout.
func xlsxExpandRepeats(data []byte, fields []docautodom.Field, repeats map[string][]map[string]string) ([]byte, error) {
	book, err := parseWorkbook(data)
	if err != nil {
		return nil, err
	}
	groups := make([]string, 0, len(repeats))
	for group := range repeats {
		groups = append(groups, group)
	}
	sort.Strings(groups)
	out := data
	for _, sheet := range book.sheets {
		part, err := readArchivePart(out, sheet.Part)
		if err != nil {
			return nil, err
		}
		updated := part
		for _, group := range groups {
			updated, err = expandSheetRows(updated, group, fields, repeats[group])
			if err != nil {
				return nil, err
			}
		}
		if string(updated) == string(part) {
			continue
		}
		out, err = rewriteArchivePart(out, sheet.Part, func([]byte) ([]byte, error) {
			return updated, nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// expandSheetRows expands one group's marked row inside a sheet part.
func expandSheetRows(part []byte, group string, fields []docautodom.Field, records []map[string]string) ([]byte, error) {
	open, close := RepeatOpenToken(group), RepeatCloseToken(group)
	rows := xlsxRowRE.FindAllSubmatchIndex(part, -1)
	template := -1
	for i, m := range rows {
		raw := part[m[0]:m[1]]
		if bytes.Contains(raw, []byte(open)) && bytes.Contains(raw, []byte(close)) {
			template = i
			break
		}
	}
	if template < 0 {
		return part, nil
	}
	delta := len(records) - 1
	splices := make([]splice, 0, len(rows))
	for i := len(rows) - 1; i >= 0; i-- {
		m := rows[i]
		raw := string(part[m[0]:m[1]])
		rowNum := rowIndexOf(rowsAttrs(part, m))
		switch {
		case i == template:
			clean := strings.ReplaceAll(strings.ReplaceAll(raw, open, ""), close, "")
			var out strings.Builder
			for j, record := range records {
				cloned := replaceXLSXPart([]byte(clean), expandRecordValues(fields, record))
				out.WriteString(renumberRow(string(cloned), rowNum+j))
			}
			splices = append(splices, splice{start: m[0], end: m[1], text: out.String()})
		case i > template && delta != 0:
			splices = append(splices, splice{start: m[0], end: m[1], text: renumberRow(raw, rowNum+delta)})
		}
	}
	return applySplices(part, splices), nil
}

// rowsAttrs returns a row element's attribute bytes.
func rowsAttrs(part []byte, m []int) []byte {
	if len(m) < 4 || m[2] < 0 || m[3] < 0 {
		return nil
	}
	return part[m[2]:m[3]]
}

// rowIndexOf reads the r attribute of a row element.
func rowIndexOf(attrs []byte) int {
	index, _ := strconv.Atoi(attributes(attrs)["r"])
	return index
}

// renumberRow moves a row and its cells to another row number.
func renumberRow(row string, newRow int) string {
	return xlsxRefRE.ReplaceAllString(row, "${1}${2}"+strconv.Itoa(newRow)+"${4}")
}

// --- editing ------------------------------------------------------------------

// xlsxInsertToken writes a token over a selection of one cell.
func xlsxInsertToken(data []byte, edit TokenEdit) ([]byte, error) {
	sheetName, ref, err := splitCellID(edit.BlockID)
	if err != nil {
		return nil, err
	}
	book, err := parseWorkbook(data)
	if err != nil {
		return nil, err
	}
	sheet, err := book.sheet(sheetName)
	if err != nil {
		return nil, err
	}
	out, found, err := rewriteSheetCell(data, sheet, ref, func(cell xlsxCell) (string, error) {
		total := utf8.RuneCountInString(cell.text)
		if edit.Offset < 0 || edit.Length < 0 || edit.Offset+edit.Length > total {
			return "", fmt.Errorf("%w: selection %d+%d of %s is outside the text",
				ErrBlockNotSelected, edit.Offset, edit.Length, edit.BlockID)
		}
		return sliceRunes(cell.text, 0, edit.Offset) + edit.Token +
			sliceRunes(cell.text, edit.Offset+edit.Length, total), nil
	})
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("%w: %s", ErrBlockNotFound, edit.BlockID)
	}
	return out, nil
}

// xlsxRemoveToken strips a token from every cell and from the shared string
// table, where a hand-marked template keeps its placeholders.
func xlsxRemoveToken(data []byte, token string) ([]byte, error) {
	if token == "" {
		return data, nil
	}
	book, err := parseWorkbook(data)
	if err != nil {
		return nil, err
	}
	out := data
	removed := false
	for _, sheet := range book.sheets {
		part, err := readArchivePart(out, sheet.Part)
		if err != nil {
			return nil, err
		}
		var untouched []xlsxCell
		for _, cell := range book.cells(part) {
			if strings.Contains(cell.text, token) {
				untouched = append(untouched, cell)
			}
		}
		for _, cell := range untouched {
			next, found, err := rewriteSheetCell(out, sheet, cell.ref, func(c xlsxCell) (string, error) {
				return strings.ReplaceAll(c.text, token, ""), nil
			})
			if err != nil {
				return nil, err
			}
			if found {
				out = next
				removed = true
			}
		}
	}
	if next, changed, err := removeSharedStringToken(out, token); err != nil {
		return nil, err
	} else if changed {
		out = next
		removed = true
	}
	if !removed {
		return nil, fmt.Errorf("%w: %s", ErrTokenNotFound, token)
	}
	return out, nil
}

// removeSharedStringToken drops a token from the shared string table. A shared
// string may back several cells, so removing its token removes the token
// everywhere it was used — which is what the editor means by unbinding a field.
func removeSharedStringToken(data []byte, token string) ([]byte, bool, error) {
	part, err := readArchivePart(data, "xl/sharedStrings.xml")
	if err != nil {
		return data, false, nil
	}
	if !strings.Contains(string(part), token) {
		return data, false, nil
	}
	out, err := rewriteArchivePart(data, "xl/sharedStrings.xml", func(content []byte) ([]byte, error) {
		return []byte(strings.ReplaceAll(string(content), token, "")), nil
	})
	if err != nil {
		return data, false, err
	}
	return out, true, nil
}

// xlsxMarkRepeat marks a spreadsheet row as a repeating group by wrapping its
// first and last non-empty cells in the group's markers.
func xlsxMarkRepeat(data []byte, cellID, group string) ([]byte, error) {
	sheetName, ref, err := splitCellID(cellID)
	if err != nil {
		return nil, err
	}
	book, err := parseWorkbook(data)
	if err != nil {
		return nil, err
	}
	sheet, err := book.sheet(sheetName)
	if err != nil {
		return nil, err
	}
	part, err := readArchivePart(data, sheet.Part)
	if err != nil {
		return nil, err
	}
	row := 0
	for _, cell := range book.cells(part) {
		if cell.ref == ref {
			row = cell.row
			break
		}
	}
	if row == 0 {
		return nil, fmt.Errorf("%w: %s", ErrBlockNotFound, cellID)
	}
	var rowCells []xlsxCell
	for _, cell := range book.cells(part) {
		if cell.row == row && strings.TrimSpace(cell.text) != "" {
			rowCells = append(rowCells, cell)
		}
	}
	if len(rowCells) == 0 {
		return nil, fmt.Errorf("%w: row %d of %s has no text to mark", ErrBlockNotFound, row, sheetName)
	}
	if repeatGroupIn(rowCells[0].text) == group {
		return data, nil
	}
	next, err := xlsxInsertToken(data, TokenEdit{
		BlockID: sheetName + "!" + rowCells[len(rowCells)-1].ref,
		Offset:  utf8.RuneCountInString(rowCells[len(rowCells)-1].text),
		Token:   RepeatCloseToken(group),
	})
	if err != nil {
		return nil, err
	}
	return xlsxInsertToken(next, TokenEdit{
		BlockID: sheetName + "!" + rowCells[0].ref,
		Token:   RepeatOpenToken(group),
	})
}

// rewriteSheetCell replaces one cell's text with the result of mutate, writing
// it as an inline string so no shared string is touched.
func rewriteSheetCell(data []byte, sheet xlsxSheet, ref string, mutate func(xlsxCell) (string, error)) ([]byte, bool, error) {
	book, err := parseWorkbook(data)
	if err != nil {
		return data, false, err
	}
	return book.rewriteCell(sheet, ref, mutate)
}

// rewriteCell rewrites one cell of a parsed workbook.
func (b *xlsxWorkbook) rewriteCell(sheet xlsxSheet, ref string, mutate func(xlsxCell) (string, error)) ([]byte, bool, error) {
	part, err := readArchivePart(b.data, sheet.Part)
	if err != nil {
		return b.data, false, err
	}
	for _, m := range xlsxCellRE.FindAllSubmatchIndex(part, -1) {
		attrs := attributes(part[m[2]:m[3]])
		if attrs["r"] != ref {
			continue
		}
		body := []byte{}
		if m[4] >= 0 && m[5] >= 0 {
			body = part[m[4]:m[5]]
		}
		if xlsxFormulaRE.Match(body) {
			return b.data, false, fmt.Errorf("%w: %s!%s", ErrCellHasFormula, sheet.Name, ref)
		}
		cell := xlsxCell{ref: ref, style: attrs["s"], text: b.cellText(attrs["t"], body)}
		text, err := mutate(cell)
		if err != nil {
			return b.data, false, err
		}
		next := applySplices(part, []splice{{
			start: m[0], end: m[1], text: inlineCellXML(ref, cell.style, text),
		}})
		out, err := rewriteArchivePart(b.data, sheet.Part, func([]byte) ([]byte, error) {
			return next, nil
		})
		if err != nil {
			return b.data, false, err
		}
		return out, true, nil
	}
	return b.data, false, nil
}

// inlineCellXML renders a cell holding a literal string.
func inlineCellXML(ref, style, text string) string {
	attrs := ` r="` + ref + `"`
	if style != "" {
		attrs += ` s="` + style + `"`
	}
	return `<c` + attrs + ` t="inlineStr"><is><t xml:space="preserve">` + escapeXML(text) + `</t></is></c>`
}

// splitCellID parses "Sheet1!B7".
func splitCellID(id string) (string, string, error) {
	idx := strings.LastIndex(id, "!")
	if idx <= 0 || idx == len(id)-1 {
		return "", "", fmt.Errorf("%w: %q is not a Sheet!A1 cell id", ErrBlockNotFound, id)
	}
	return id[:idx], id[idx+1:], nil
}

// sheetCellText reads one cell's text straight from a workbook.
func (b *xlsxWorkbook) sheetCellText(sheet xlsxSheet, ref string) (string, bool) {
	part, err := readArchivePart(b.data, sheet.Part)
	if err != nil {
		return "", false
	}
	for _, cell := range b.cells(part) {
		if cell.ref == ref {
			return cell.text, true
		}
	}
	return "", false
}

// sortedRefs orders cell references by column then row, which is how a
// spreadsheet writes them.
func sortedRefs(cells []xlsxCell) []string {
	refs := make([]string, 0, len(cells))
	for _, cell := range cells {
		refs = append(refs, cell.ref)
	}
	sort.SliceStable(refs, func(i, j int) bool { return columnOf(refs[i]) < columnOf(refs[j]) })
	return refs
}

// columnOf turns "AB12" into a sortable column number.
func columnOf(ref string) int {
	n := 0
	for i := 0; i < len(ref); i++ {
		c := ref[i]
		if c < 'A' || c > 'Z' {
			break
		}
		n = n*26 + int(c-'A'+1)
	}
	return n
}
