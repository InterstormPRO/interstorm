package docauto

import (
	"bytes"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
)

// docxBodyPart is the only Word part the editor marks up: the document body.
// Headers and footers are filled by the filler but not offered as markup
// targets, because the preview shows the body and a token placed in a header
// would have no visible position to click.
const docxBodyPart = "word/document.xml"

// --- document model -----------------------------------------------------------

// docxTextRange is the byte range of one <w:t> element's content inside the
// part. Rewriting text never rebuilds the element, only this range, so the
// element's attributes (xml:space, styles) survive.
type docxTextRange struct {
	start int
	end   int
}

// docxRun is one <w:r>. Text is the run's visible text (the concatenation of
// its <w:t> nodes); complex records that the run carries something besides
// formatting and text — a drawing, a tab, a footnote reference — and must be
// edited in place rather than replaced.
type docxRun struct {
	start, end int
	openTag    string
	rpr        string
	complex    bool
	texts      []docxTextRange
	text       string
}

// docxParagraph is one <w:p> in body order.
type docxParagraph struct {
	id      string
	table   string
	row     string
	start   int
	end     int
	openEnd int
	runs    []docxRun
	text    string
}

// docxWalker tracks the enclosing table/row/cell while scanning, so a paragraph
// gets an id that stays valid between requests: "p:12" for a body paragraph,
// "tbl:3/r:2/c:1/p:0" for one inside a cell.
type docxWalker struct {
	kind     string
	path     string
	table    string
	row      string
	para     *docxParagraph
	runIndex int
	rprStart int
	textRng  docxTextRange
	next     map[string]int
}

func (w *docxWalker) bump(key string) int {
	if w.next == nil {
		w.next = map[string]int{}
	}
	n := w.next[key]
	w.next[key] = n + 1
	return n
}

// xmlTag is one element boundary found by nextXMLTag.
type xmlTag struct {
	name        string
	start       int
	end         int
	raw         string
	closing     bool
	selfClosing bool
}

// nextXMLTag finds the next element boundary, skipping comments, processing
// instructions and CDATA. A hand-rolled scan is enough here because the walk
// only needs element positions: the XML itself is never re-serialised, so
// namespace prefixes, attributes and whitespace stay exactly as uploaded.
func nextXMLTag(data []byte, pos int) (xmlTag, int, bool) {
	for pos < len(data) {
		start := indexByteFrom(data, '<', pos)
		if start < 0 {
			return xmlTag{}, len(data), false
		}
		rest := data[start:]
		switch {
		case hasPrefix(rest, "<!--"):
			end := indexFrom(data, "-->", start+4)
			if end < 0 {
				return xmlTag{}, len(data), false
			}
			pos = end + 3
			continue
		case hasPrefix(rest, "<?"):
			end := indexFrom(data, "?>", start+2)
			if end < 0 {
				return xmlTag{}, len(data), false
			}
			pos = end + 2
			continue
		case hasPrefix(rest, "<![CDATA["):
			end := indexFrom(data, "]]>", start+9)
			if end < 0 {
				return xmlTag{}, len(data), false
			}
			pos = end + 3
			continue
		}
		quote := byte(0)
		i := start + 1
		for ; i < len(data); i++ {
			c := data[i]
			if quote != 0 {
				if c == quote {
					quote = 0
				}
				continue
			}
			if c == '"' || c == '\'' {
				quote = c
				continue
			}
			if c == '>' {
				break
			}
		}
		if i >= len(data) {
			return xmlTag{}, len(data), false
		}
		end := i + 1
		tag := xmlTag{start: start, end: end, raw: string(data[start:end])}
		inner := strings.TrimSuffix(strings.TrimPrefix(tag.raw, "<"), ">")
		if strings.HasPrefix(inner, "/") {
			tag.closing = true
			inner = strings.TrimPrefix(inner, "/")
		} else if strings.HasSuffix(inner, "/") {
			tag.selfClosing = true
			inner = strings.TrimSuffix(inner, "/")
		}
		tag.name = elementName(inner)
		return tag, end, true
	}
	return xmlTag{}, len(data), false
}

func elementName(s string) string {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ', '\t', '\n', '\r', '/':
			return s[:i]
		}
	}
	return s
}

func indexByteFrom(data []byte, want byte, from int) int {
	for i := from; i < len(data); i++ {
		if data[i] == want {
			return i
		}
	}
	return -1
}

func hasPrefix(data []byte, prefix string) bool {
	return len(data) >= len(prefix) && string(data[:len(prefix)]) == prefix
}

func indexFrom(data []byte, needle string, from int) int {
	if from >= len(data) {
		return -1
	}
	for i := from; i+len(needle) <= len(data); i++ {
		if string(data[i:i+len(needle)]) == needle {
			return i
		}
	}
	return -1
}

// parseDOCXParagraphs reads the body part into paragraphs in document order.
func parseDOCXParagraphs(part []byte) []docxParagraph {
	stack := []*docxWalker{{kind: "body"}}
	top := func() *docxWalker { return stack[len(stack)-1] }
	find := func(kind string) *docxWalker {
		for i := len(stack) - 1; i >= 0; i-- {
			if stack[i].kind == kind {
				return stack[i]
			}
		}
		return nil
	}
	var paragraphs []*docxParagraph
	pos := 0
	for {
		tag, next, ok := nextXMLTag(part, pos)
		if !ok {
			break
		}
		pos = next
		p := top()
		if !tag.closing {
			switch tag.name {
			case "w:tbl":
				path := fmt.Sprintf("tbl:%d", p.bump("tbl"))
				if p.path != "" {
					path = p.path + "/" + path
				}
				if !tag.selfClosing {
					stack = append(stack, &docxWalker{kind: "tbl", path: path, table: path})
				}
			case "w:tr":
				tbl := find("tbl")
				rowPath := fmt.Sprintf("r:%d", p.bump("row"))
				if p.path != "" {
					rowPath = p.path + "/" + rowPath
				}
				w := &docxWalker{kind: "tr", path: rowPath, row: rowPath}
				if tbl != nil {
					w.table = tbl.path
				}
				if !tag.selfClosing {
					w.kind = "tr"
					stack = append(stack, w)
				}
			case "w:tc":
				cellPath := fmt.Sprintf("c:%d", p.bump("cell"))
				if p.path != "" {
					cellPath = p.path + "/" + cellPath
				}
				if !tag.selfClosing {
					stack = append(stack, &docxWalker{
						kind: "tc", path: cellPath, table: p.table, row: p.row,
					})
				}
			case "w:p":
				scope := p
				if scope.kind != "body" && scope.kind != "tc" {
					if tc := find("tc"); tc != nil {
						scope = tc
					} else {
						scope = stack[0]
					}
				}
				para := &docxParagraph{
					id:      fmt.Sprintf("%s/p:%d", scope.path, scope.bump("para")),
					table:   scope.table,
					row:     scope.row,
					start:   tag.start,
					openEnd: tag.end,
					end:     tag.end,
				}
				if scope.kind == "body" {
					para.id = fmt.Sprintf("p:%d", scope.next["para"]-1)
				}
				paragraphs = append(paragraphs, para)
				if !tag.selfClosing {
					stack = append(stack, &docxWalker{kind: "p", para: para})
				}
			case "w:r":
				if p.kind != "p" || p.para == nil || tag.selfClosing {
					continue
				}
				p.para.runs = append(p.para.runs, docxRun{start: tag.start, openTag: tag.raw})
				stack = append(stack, &docxWalker{kind: "r", para: p.para, runIndex: len(p.para.runs) - 1})
			case "w:rPr":
				if r := find("r"); r != nil && !tag.selfClosing {
					r.rprStart = tag.start
					stack = append(stack, &docxWalker{kind: "rPr", para: r.para, runIndex: r.runIndex})
				}
			case "w:t":
				if r := find("r"); r != nil && !tag.selfClosing {
					stack = append(stack, &docxWalker{
						kind: "t", para: r.para, runIndex: r.runIndex,
						textRng: docxTextRange{start: tag.end, end: tag.end},
					})
				}
			default:
				if r := find("r"); r != nil {
					switch tag.name {
					case "w:proofErr", "w:lastRenderedPageBreak", "w:bookmarkStart", "w:bookmarkEnd":
						// Formatting noise: nothing visible, nothing to preserve.
					default:
						r.markComplex()
					}
				}
			}
			continue
		}
		switch tag.name {
		case "w:p":
			if p.kind == "p" && p.para != nil {
				p.para.end = tag.end
			}
			stack = popKind(stack, "p")
		case "w:r":
			if p.kind == "r" && p.para != nil {
				p.para.runs[p.runIndex].end = tag.end
				p.para.runs[p.runIndex].text = runText(part, p.para.runs[p.runIndex])
			}
			stack = popKind(stack, "r")
		case "w:rPr":
			if p.kind == "rPr" && p.para != nil && p.runIndex < len(p.para.runs) {
				p.para.runs[p.runIndex].rpr = string(part[p.rprStart:tag.end])
			}
			stack = popKind(stack, "rPr")
		case "w:t":
			if p.kind == "t" && p.para != nil && p.runIndex < len(p.para.runs) {
				run := &p.para.runs[p.runIndex]
				run.texts = append(run.texts, docxTextRange{start: p.textRng.start, end: tag.start})
			}
			stack = popKind(stack, "t")
		case "w:tc", "w:tr", "w:tbl":
			stack = popKind(stack, map[string]string{"w:tc": "tc", "w:tr": "tr", "w:tbl": "tbl"}[tag.name])
		}
	}
	for _, p := range paragraphs {
		var b strings.Builder
		for j := range p.runs {
			run := &p.runs[j]
			run.text = runText(part, *run)
			b.WriteString(run.text)
		}
		p.text = b.String()
	}
	out := make([]docxParagraph, 0, len(paragraphs))
	for _, p := range paragraphs {
		out = append(out, *p)
	}
	return out
}

func (w *docxWalker) markComplex() {
	if w.para != nil && w.runIndex < len(w.para.runs) {
		w.para.runs[w.runIndex].complex = true
	}
}

func popKind(stack []*docxWalker, kind string) []*docxWalker {
	for i := len(stack) - 1; i >= 0; i-- {
		if stack[i].kind == kind {
			return stack[:i]
		}
	}
	return stack
}

func runText(part []byte, run docxRun) string {
	var b strings.Builder
	for _, r := range run.texts {
		if r.start > r.end || r.end > len(part) {
			continue
		}
		b.WriteString(unescapeXML(string(part[r.start:r.end])))
	}
	return b.String()
}

// --- blocks -------------------------------------------------------------------

// docxBlocks lists the body's paragraphs with the tokens already written into
// them, plus which repeating group their row belongs to.
func docxBlocks(part []byte) []Block {
	paragraphs := parseDOCXParagraphs(part)
	rowGroups := map[string]string{}
	for _, p := range paragraphs {
		if p.row == "" {
			continue
		}
		if _, ok := rowGroups[p.row]; ok {
			continue
		}
		if group := repeatGroupIn(p.text); group != "" {
			rowGroups[p.row] = group
		}
	}
	blocks := make([]Block, 0, len(paragraphs))
	for _, p := range paragraphs {
		blocks = append(blocks, Block{
			ID:     p.id,
			Kind:   BlockParagraph,
			Text:   p.text,
			Table:  p.table,
			Row:    p.row,
			Repeat: rowGroups[p.row],
			Tokens: BlockTokens(p.text),
		})
	}
	return blocks
}

// repeatGroupIn reports which repeating group a row's markers declare.
func repeatGroupIn(text string) string {
	for _, m := range templateTokenRE.FindAllStringSubmatch(text, -1) {
		name := strings.TrimSpace(m[1])
		if strings.HasPrefix(name, RepeatMarkerPrefix) {
			return strings.TrimPrefix(name, RepeatMarkerPrefix)
		}
	}
	return ""
}

// --- token editing ------------------------------------------------------------

// docxInsertToken writes a token over a selection of one paragraph.
func docxInsertToken(part []byte, edit TokenEdit) ([]byte, error) {
	paragraphs := parseDOCXParagraphs(part)
	var target *docxParagraph
	for i := range paragraphs {
		if paragraphs[i].id == edit.BlockID {
			target = &paragraphs[i]
			break
		}
	}
	if target == nil {
		return nil, fmt.Errorf("%w: %s", ErrBlockNotFound, edit.BlockID)
	}
	total := utf8.RuneCountInString(target.text)
	if edit.Offset < 0 || edit.Length < 0 || edit.Offset+edit.Length > total {
		return nil, fmt.Errorf("%w: selection %d+%d of %q is outside the text", ErrBlockNotSelected, edit.Offset, edit.Length, edit.BlockID)
	}
	if len(target.runs) == 0 {
		paragraph := `<w:r>` + docxTextNode(edit.Token) + `</w:r>`
		return applySplices(part, []splice{{start: target.openEnd, end: target.openEnd, text: paragraph}}), nil
	}
	startRun, startIn := locateRun(target.runs, edit.Offset)
	endRun, endIn := locateRun(target.runs, edit.Offset+edit.Length)
	tokenRun := renderDocxRun(target.runs[startRun], edit.Token)
	splices := make([]splice, 0, 4)
	if startRun == endRun {
		run := target.runs[startRun]
		before := sliceRunes(run.text, 0, startIn)
		after := sliceRunes(run.text, endIn, utf8.RuneCountInString(run.text))
		if run.complex {
			// A run with a drawing or a break cannot be rebuilt from text
			// alone: the token is written into its own text nodes instead and
			// keeps whatever else the run carries.
			splices = append(splices, rewriteRunText(run, before+edit.Token+after)...)
		} else {
			splices = append(splices, splice{start: run.start, end: run.end,
				text: renderDocxRun(run, before) + tokenRun + renderDocxRun(run, after)})
		}
		return applySplices(part, splices), nil
	}
	first := target.runs[startRun]
	before := sliceRunes(first.text, 0, startIn)
	if first.complex {
		splices = append(splices, rewriteRunText(first, before+edit.Token)...)
	} else {
		splices = append(splices, splice{start: first.start, end: first.end,
			text: renderDocxRun(first, before) + tokenRun})
	}
	for i := startRun + 1; i < endRun; i++ {
		run := target.runs[i]
		if run.complex {
			splices = append(splices, rewriteRunText(run, "")...)
			continue
		}
		splices = append(splices, splice{start: run.start, end: run.end})
	}
	last := target.runs[endRun]
	after := sliceRunes(last.text, endIn, utf8.RuneCountInString(last.text))
	if last.complex {
		splices = append(splices, rewriteRunText(last, after)...)
	} else {
		splices = append(splices, splice{start: last.start, end: last.end, text: renderDocxRun(last, after)})
	}
	return applySplices(part, splices), nil
}

// docxRemoveToken strips a token from the body, returning whether it found one.
func docxRemoveToken(part []byte, token string) ([]byte, bool) {
	if token == "" {
		return part, false
	}
	paragraphs := parseDOCXParagraphs(part)
	splices := make([]splice, 0, 4)
	found := false
	for _, p := range paragraphs {
		if !strings.Contains(p.text, token) {
			continue
		}
		found = true
		handledAtRunLevel := false
		for _, run := range p.runs {
			if !strings.Contains(run.text, token) {
				continue
			}
			handledAtRunLevel = true
			next := strings.ReplaceAll(run.text, token, "")
			if run.complex {
				splices = append(splices, rewriteRunText(run, next)...)
				continue
			}
			splices = append(splices, splice{start: run.start, end: run.end, text: renderDocxRun(run, next)})
		}
		if handledAtRunLevel {
			continue
		}
		// The token is split across runs — a user typed or re-formatted it in
		// Word. Collapse the paragraph's text into its first run like the
		// filler does: the token goes away and formatting of the first run
		// wins, which is the same trade-off filling makes.
		if len(p.runs) == 0 {
			continue
		}
		joined := replaceDOCXParagraph(part[p.start:p.end], map[string]string{token: ""})
		splices = append(splices, splice{start: p.start, end: p.end, text: string(joined)})
	}
	if !found {
		return part, false
	}
	return applySplices(part, splices), true
}

// --- repeat rows --------------------------------------------------------------

// docxRowRE matches one table row. Rows never nest in valid OOXML, so a
// non-greedy match is exact for a table; a row of a nested table is matched as
// part of the outer row and is left to the paragraph walker.
var docxRowRE = regexp.MustCompile(`(?s)<w:tr(?:\s[^>]*)?>.*?</w:tr>`)

// maxRepeatRounds bounds the marker search: each round removes one template row,
// so a malformed template cannot spin here.
const maxRepeatRounds = 64

// docxExpandRepeats replaces every marked row with one row per record and drops
// the row when the scan produced no records: an unfilled template row must not
// reach the output as a row of placeholders.
func docxExpandRepeats(part []byte, fields []docautodom.Field, repeats map[string][]map[string]string) []byte {
	groups := make([]string, 0, len(repeats))
	for group := range repeats {
		groups = append(groups, group)
	}
	sort.Strings(groups)
	for _, group := range groups {
		records := repeats[group]
		open, close := RepeatOpenToken(group), RepeatCloseToken(group)
		for round := 0; round < maxRepeatRounds; round++ {
			start, end := findRepeatRow(part, open, close)
			if start < 0 {
				break
			}
			row := strings.ReplaceAll(string(part[start:end]), open, "")
			row = strings.ReplaceAll(row, close, "")
			var out strings.Builder
			for _, record := range records {
				out.Write(replaceDOCXPart([]byte(row), expandRecordValues(fields, record)))
			}
			part = applySplices(part, []splice{{start: start, end: end, text: out.String()}})
		}
	}
	return part
}

// findRepeatRow locates the next row that carries both markers of a group.
func findRepeatRow(part []byte, open, close string) (int, int) {
	for _, m := range docxRowRE.FindAllIndex(part, -1) {
		row := part[m[0]:m[1]]
		if bytes.Contains(row, []byte(open)) && bytes.Contains(row, []byte(close)) {
			return m[0], m[1]
		}
	}
	return -1, -1
}

// docxMarkRepeat writes the group's markers into the first and last paragraph
// of a table row.
//
// The row itself is not an addressable block — the editor selects the cell the
// user clicked, and its id is the row's first paragraph — so a block id is
// resolved to the row it sits in before the markers are written.
func docxMarkRepeat(part []byte, blockID, group string) ([]byte, error) {
	paragraphs := parseDOCXParagraphs(part)
	rowID := blockID
	for _, p := range paragraphs {
		if p.id == blockID && p.row != "" {
			rowID = p.row
			break
		}
	}
	var row []docxParagraph
	for _, p := range paragraphs {
		if p.row == rowID {
			row = append(row, p)
		}
	}
	if len(row) == 0 {
		return nil, fmt.Errorf("%w: %s", ErrBlockNotFound, blockID)
	}
	if repeatGroupIn(row[0].text) == group {
		return part, nil
	}
	// Close first: its offset is the end of the last paragraph, which the
	// opening marker's insertion at the start of the first paragraph leaves
	// untouched even when the row is a single paragraph.
	next, err := docxInsertToken(part, TokenEdit{
		BlockID: row[len(row)-1].id,
		Offset:  utf8.RuneCountInString(row[len(row)-1].text),
		Token:   RepeatCloseToken(group),
	})
	if err != nil {
		return nil, err
	}
	return docxInsertToken(next, TokenEdit{
		BlockID: row[0].id,
		Token:   RepeatOpenToken(group),
	})
}

// --- run rendering ------------------------------------------------------------

// renderDocxRun rebuilds a run around new text, keeping the original element's
// attributes and formatting properties. An empty text drops the run: a run with
// no <w:t> is invisible, but leaving hundreds of them behind bloats the file.
func renderDocxRun(run docxRun, text string) string {
	if text == "" {
		return ""
	}
	return run.openTag + run.rpr + docxTextNode(text) + `</w:r>`
}

// docxTextNode writes a run's text. xml:space="preserve" is added only when it
// is needed, because a word processor drops the leading and trailing spaces of
// a text node otherwise; stamping it on every node would rewrite runs that the
// user never touched, and unmarking a repeat would no longer restore the file.
func docxTextNode(text string) string {
	if strings.TrimSpace(text) != text {
		return `<w:t xml:space="preserve">` + escapeXML(text) + `</w:t>`
	}
	return `<w:t>` + escapeXML(text) + `</w:t>`
}

// rewriteRunText edits only the text nodes of a run that must keep its other
// children. The first node receives the text so the run's formatting and its
// siblings stay where they were.
func rewriteRunText(run docxRun, text string) []splice {
	if len(run.texts) == 0 {
		if text == "" {
			return nil
		}
		return []splice{{start: run.end, end: run.end, text: renderDocxRun(run, text)}}
	}
	splices := make([]splice, 0, len(run.texts))
	for i, r := range run.texts {
		value := ""
		if i == 0 {
			value = escapeXML(text)
		}
		splices = append(splices, splice{start: r.start, end: r.end, text: value})
	}
	return splices
}

// locateRun maps a rune offset in the paragraph text to the run that holds it.
// An offset at the end of the paragraph belongs to the last run.
func locateRun(runs []docxRun, offset int) (int, int) {
	remaining := offset
	for i, run := range runs {
		length := utf8.RuneCountInString(run.text)
		if remaining <= length {
			return i, remaining
		}
		remaining -= length
	}
	last := len(runs) - 1
	return last, utf8.RuneCountInString(runs[last].text)
}

// sliceRunes cuts a string by rune offsets.
func sliceRunes(s string, from, to int) string {
	if from < 0 {
		from = 0
	}
	runes := []rune(s)
	if to > len(runes) {
		to = len(runes)
	}
	if from > to {
		return ""
	}
	return string(runes[from:to])
}

// splice replaces part[start:end] with text.
type splice struct {
	start int
	end   int
	text  string
}

// applySplices applies edits back-to-front so each one's offsets stay valid.
func applySplices(part []byte, splices []splice) []byte {
	if len(splices) == 0 {
		return part
	}
	sort.SliceStable(splices, func(i, j int) bool { return splices[i].start > splices[j].start })
	out := make([]byte, len(part))
	copy(out, part)
	for _, s := range splices {
		if s.start < 0 || s.end > len(out) || s.start > s.end {
			continue
		}
		next := make([]byte, 0, len(out)-(s.end-s.start)+len(s.text))
		next = append(next, out[:s.start]...)
		next = append(next, s.text...)
		next = append(next, out[s.end:]...)
		out = next
	}
	return out
}
