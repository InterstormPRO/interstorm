package docauto

// Auto markup: the part of a template the system can place by itself.
//
// A blank form usually names its own fields in its own text: "Номер: ______", a
// table whose first row reads "Наименование | Количество | Сумма". The form
// definition carries the same names, sometimes with a mask or a search pattern
// on top, so matching one against the other needs neither a model nor a
// rendered page — and it is exactly the part a user should not have to do by
// hand.
//
// Two rules shape the design:
//
//   - Precision before coverage. A place is only reported when the template
//     offers exactly one of it; two plausible places mean no place, because a
//     wrong token is harder to notice than a missing one.
//   - The result is an ordinary mark. Suggestions are rune offsets into block
//     text written by the same code a hand-made selection uses, so nothing in
//     the file distinguishes them afterwards and every one can be moved or
//     removed like a mark made by hand.
//
// The LLM tier this deliberately leaves out: one call per form could name more
// places, and it would also be able to name wrong ones with the same confidence
// as right ones. What is here either matches or says nothing.

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
	platformdocauto "github.com/InterstormPRO/interstorm/services/api/internal/platform/docauto"
)

// Confidence per rule. The editor shows them so a user can see which guesses
// are a mask hit and which are a shape match; nothing here is applied on the
// strength of a number alone.
const (
	suggestConfPath      = 90
	suggestConfMask      = 90
	suggestConfMaskNamed = 85
	suggestConfBlank     = 80
	suggestConfLabel     = 75
	suggestConfColumn    = 70
	suggestConfShape     = 55
)

// A label shorter than this matches half the document by accident, and a value
// longer than this is a paragraph of text rather than the place one value goes.
const (
	minSuggestedLabelRunes = 3
	maxSuggestedValueRunes = 80
	maxSuggestedSnippet    = 120
)

var (
	// markupTokenSpanRE finds the placeholders already written in a block: they
	// are taken, and a block may well read "Итого: {{sum}}" and still need a
	// mark for the field next to it.
	markupTokenSpanRE = regexp.MustCompile(`\{\{[^{}]+\}\}`)

	// markupBlankSpanRE matches the blanks a blank form leaves for a value:
	// underscores, dashes, "00.00.0000", "ДД.ММ.ГГГГ", "[впишите]", "(указать)".
	markupBlankSpanRE = regexp.MustCompile(`(?i)^(_{2,}|[xхXХ]{3,}|…+|\.{3,}|[-–—]{4,}|0+(?:\.0+)+|д{2}\.м{2}\.г{4}|\[[^\]\n]{1,40}\]|\([^)\n]{1,24}\))`)

	// markupDateSpanRE matches a date the way Russian documents write it.
	markupDateSpanRE = regexp.MustCompile(`\b\d{1,2}\.\d{1,2}\.\d{2,4}\b`)

	markupDocxCellRE = regexp.MustCompile(`/c:(\d+)/p:\d+$`)
	markupDocxRowRE  = regexp.MustCompile(`^(.*r:)(\d+)$`)
	markupXlsxCellRE = regexp.MustCompile(`^([^!]+)!([A-Z]+)(\d+)$`)
)

// --- the matcher's view of a block -----------------------------------------

// suggestBlock is one template block in the shape the matcher works with: the
// text as runes, which is the space the editor counts offsets in; a compact
// view with every separator folded away, which is what labels are matched in
// ("Дата :" and "Дата:" and a non-breaking space between them are one label);
// and the ranges already taken.
type suggestBlock struct {
	block   platformdocauto.Block
	runes   []rune
	compact []rune
	toRune  []int
	claim   []bool
}

func newSuggestBlock(b platformdocauto.Block) *suggestBlock {
	v := &suggestBlock{block: b, runes: []rune(b.Text)}
	v.claim = make([]bool, len(v.runes)+1)
	for i, r := range v.runes {
		if c := compactSuggestRune(r); c != 0 {
			v.compact = append(v.compact, c)
			v.toRune = append(v.toRune, i)
		}
	}
	// Existing placeholders are taken up front.
	for _, loc := range markupTokenSpanRE.FindAllStringIndex(b.Text, -1) {
		start := utf8.RuneCountInString(b.Text[:loc[0]])
		end := start + utf8.RuneCountInString(b.Text[loc[0]:loc[1]])
		v.mark(start, end)
	}
	return v
}

// mark claims a range of the block so no second suggestion lands on it.
func (v *suggestBlock) mark(start, end int) {
	for i := start; i < end && i < len(v.claim); i++ {
		if i >= 0 {
			v.claim[i] = true
		}
	}
}

// free reports whether a range is untouched. A zero-length range is a point:
// writing at the end of a block is how an empty cell gets its value.
func (v *suggestBlock) free(start, end int) bool {
	if start < 0 || end > len(v.runes) || end < start {
		return false
	}
	if start >= len(v.claim) {
		return false
	}
	if end == start {
		return !v.claim[start]
	}
	for i := start; i < end; i++ {
		if v.claim[i] {
			return false
		}
	}
	return true
}

// compactSuggestRune folds one rune for label matching: case and "ё" go away,
// everything that is not a letter or a digit disappears rather than becoming a
// separator, so the compact view has no spaces at all.
func compactSuggestRune(r rune) rune {
	switch r {
	case 'ё', 'Ё':
		return 'е'
	}
	r = unicode.ToLower(r)
	if unicode.IsLetter(r) || unicode.IsDigit(r) {
		return r
	}
	return 0
}

func compactText(s string) []rune {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		if c := compactSuggestRune(r); c != 0 {
			out = append(out, c)
		}
	}
	return out
}

// compactOccurrences lists where needle appears in hay, by compact position.
func compactOccurrences(hay, needle []rune) []int {
	if len(needle) == 0 || len(needle) > len(hay) {
		return nil
	}
	hayStr, needleStr := string(hay), string(needle)
	var out []int
	for from := 0; ; {
		at := strings.Index(hayStr[from:], needleStr)
		if at < 0 {
			return out
		}
		pos := from + at
		out = append(out, utf8.RuneCountInString(hayStr[:pos]))
		from = pos + len(needleStr)
	}
}

// compactBoundary rejects a match that sits inside a longer word: "Номер" must
// not read as a label in "Номерной". The check runs on the block's own text,
// because the compact view has no spaces left and would read every label as
// glued to the word after it.
func compactBoundary(v *suggestBlock, start, end int) bool {
	first, last := v.toRune[start], v.toRune[end-1]
	if first > 0 && unicode.IsLetter(v.runes[first-1]) {
		return false
	}
	if next := last + 1; next < len(v.runes) && unicode.IsLetter(v.runes[next]) {
		return false
	}
	return true
}

// --- the engine -------------------------------------------------------------

// suggestMatcher holds the template while the rules take their turns at it.
type suggestMatcher struct {
	views []*suggestBlock
	byID  map[string]*suggestBlock
	found []docautodom.MarkupSuggestion
}

func (m *suggestMatcher) accept(f docautodom.Field, v *suggestBlock, start, end int, reason string, confidence int) docautodom.MarkupSuggestion {
	v.mark(start, end)
	s := docautodom.MarkupSuggestion{
		FieldKey:   f.Key,
		BlockID:    v.block.ID,
		Offset:     start,
		Length:     end - start,
		Snippet:    truncateRunes(strings.TrimSpace(string(v.runes[start:end])), maxSuggestedSnippet),
		Reason:     reason,
		Confidence: confidence,
	}
	// A field that belongs to a group is placed in a row that has to become
	// that group: the positions table is not marked twice.
	if f.Repeat != "" && v.block.Repeat == "" {
		if row := repeatRowOf(v.block); row != "" {
			s.Repeat = f.Repeat
			s.RepeatRow = row
		}
	}
	m.found = append(m.found, s)
	return s
}

// byPattern resolves a field whose mask or search pattern is in the text. This
// is the strongest evidence the template offers, and uniqueness is the whole
// rule: a mask that hits three places names none of them.
func (m *suggestMatcher) byPattern(f docautodom.Field) bool {
	if !f.Deterministic() {
		return false
	}
	re, err := fieldSearch(f)
	if err != nil || re == nil {
		return false
	}
	type hit struct {
		v          *suggestBlock
		start, end int
	}
	var hits []hit
	for _, v := range m.views {
		text := string(v.runes)
		for _, loc := range re.FindAllStringSubmatchIndex(text, -1) {
			byteStart, byteEnd := loc[0], loc[1]
			// A capture group is the value; the match around it is the label
			// the pattern anchors on ("Номер: (\S+)").
			if len(loc) >= 4 && loc[2] >= 0 {
				byteStart, byteEnd = loc[2], loc[3]
			}
			if byteStart == byteEnd {
				continue
			}
			start := utf8.RuneCountInString(text[:byteStart])
			end := start + utf8.RuneCountInString(text[byteStart:byteEnd])
			if v.free(start, end) {
				hits = append(hits, hit{v: v, start: start, end: end})
			}
		}
	}
	if len(hits) == 0 {
		return false
	}
	confidence := suggestConfMask
	if len(hits) > 1 {
		// Unless exactly one of the blocks also carries the field's label: that
		// is what separates "Дата поставки" from "Дата отгрузки".
		var named []hit
		label := compactText(f.Label)
		if len(label) >= minSuggestedLabelRunes {
			for _, h := range hits {
				if len(compactOccurrences(h.v.compact, label)) > 0 {
					named = append(named, h)
				}
			}
		}
		if len(named) != 1 {
			return false
		}
		hits, confidence = named, suggestConfMaskNamed
	}
	h := hits[0]
	m.accept(f, h.v, h.start, h.end, docautodom.MarkupReasonMask, confidence)
	return true
}

// byLabel reads the "<метка>: значение" layout: the label, a separator, and
// whatever the blank form left there — a blank to replace or the sample value
// already typed in.
func (m *suggestMatcher) byLabel(f docautodom.Field) bool {
	label := compactText(f.Label)
	if len(label) < minSuggestedLabelRunes {
		return false
	}
	type cand struct {
		v          *suggestBlock
		start, end int
	}
	var blanks, tails []cand
	for _, v := range m.views {
		for _, pos := range compactOccurrences(v.compact, label) {
			if !compactBoundary(v, pos, pos+len(label)) {
				continue
			}
			start := skipSuggestSeparators(v.runes, v.toRune[pos+len(label)-1]+1)
			if start >= len(v.runes) {
				continue
			}
			tail := string(v.runes[start:])
			if loc := markupBlankSpanRE.FindStringIndex(tail); loc != nil && loc[0] == 0 {
				end := start + utf8.RuneCountInString(tail[:loc[1]])
				if v.free(start, end) {
					blanks = append(blanks, cand{v: v, start: start, end: end})
				}
				continue
			}
			end := suggestValueEnd(v.runes, start)
			value := strings.TrimRight(string(v.runes[start:end]), " \t")
			n := len([]rune(value))
			if n == 0 || n > maxSuggestedValueRunes || strings.Contains(value, "{{") {
				continue
			}
			if v.free(start, start+n) {
				tails = append(tails, cand{v: v, start: start, end: start + n})
			}
		}
	}
	// A blank is what the rule was written for; a typed value is nearly as
	// good. Two candidates of the same kind mean the label is used twice.
	best, reason, confidence := blanks, docautodom.MarkupReasonBlank, suggestConfBlank
	if len(best) == 0 {
		best, reason, confidence = tails, docautodom.MarkupReasonLabel, suggestConfLabel
	}
	if len(best) != 1 {
		return false
	}
	m.accept(f, best[0].v, best[0].start, best[0].end, reason, confidence)
	return true
}

// byColumn reads a table: a cell whose whole text is the field's label is a
// heading, and the value belongs to the cell under it. In a spreadsheet the
// same layout runs sideways too — "ИНН:" in one cell, the number in the next.
func (m *suggestMatcher) byColumn(f docautodom.Field) bool {
	label := compactText(f.Label)
	if len(label) < minSuggestedLabelRunes {
		return false
	}
	var hits []*suggestBlock
	for _, v := range m.views {
		if !suggestHeadingMatches(v.compact, label) {
			continue
		}
		for _, target := range m.cellsAfter(v) {
			if !target.free(0, len(target.runes)) {
				continue
			}
			// A heading's neighbour is a heading too: in a docx table only the
			// row below can hold the value, so cellsAfter returns only that one.
			hits = append(hits, target)
		}
	}
	if len(hits) != 1 {
		return false
	}
	t := hits[0]
	end := len(t.runes)
	for end > 0 && unicode.IsSpace(t.runes[end-1]) {
		end--
	}
	m.accept(f, t, 0, end, docautodom.MarkupReasonColumn, suggestConfColumn)
	return true
}

// byShape is the weakest rule and the most restricted: a date written
// 01.02.2026 that appears exactly once in the whole template, for a field of
// the date type that has nothing else to go on.
func (m *suggestMatcher) byShape(f docautodom.Field) bool {
	if f.Type != docautodom.FieldDate {
		return false
	}
	type hit struct {
		v          *suggestBlock
		start, end int
	}
	var hits []hit
	for _, v := range m.views {
		text := string(v.runes)
		for _, loc := range markupDateSpanRE.FindAllStringIndex(text, -1) {
			start := utf8.RuneCountInString(text[:loc[0]])
			end := start + utf8.RuneCountInString(text[loc[0]:loc[1]])
			if v.free(start, end) {
				hits = append(hits, hit{v: v, start: start, end: end})
			}
		}
	}
	if len(hits) != 1 {
		return false
	}
	m.accept(f, hits[0].v, hits[0].start, hits[0].end, docautodom.MarkupReasonShape, suggestConfShape)
	return true
}

// suggestMarkup runs the rules over a template, strongest first, and reports
// what it found, what was already marked and what it could not place.
func suggestMarkup(fields []docautodom.Field, blocks []platformdocauto.Block) *docautodom.MarkupSuggestions {
	out := &docautodom.MarkupSuggestions{
		Suggestions: []docautodom.MarkupSuggestion{},
		Placed:      []string{},
		Unresolved:  []string{},
	}
	m := &suggestMatcher{byID: make(map[string]*suggestBlock, len(blocks))}
	for _, b := range blocks {
		v := newSuggestBlock(b)
		m.views = append(m.views, v)
		m.byID[b.ID] = v
	}

	// A field whose placeholder is in the file is done: offering it a second
	// place would mean two places to write one value.
	remaining := make([]docautodom.Field, 0, len(fields))
	for _, f := range fields {
		placed := false
		token := f.Token()
		for _, v := range m.views {
			if strings.Contains(v.block.Text, token) {
				placed = true
				break
			}
		}
		if placed {
			out.Placed = append(out.Placed, f.Key)
			continue
		}
		remaining = append(remaining, f)
	}

	rules := []func(docautodom.Field) bool{
		m.byPattern,
		m.byLabel,
		m.byColumn,
		m.byShape,
	}
	for _, rule := range rules {
		if len(remaining) == 0 {
			break
		}
		var still []docautodom.Field
		for _, f := range remaining {
			if !rule(f) {
				still = append(still, f)
			}
		}
		remaining = still
	}
	for _, f := range remaining {
		out.Unresolved = append(out.Unresolved, f.Key)
	}

	// Body order, so the preview reads like the document instead of like the
	// order the rules happened to win in.
	order := make(map[string]int, len(blocks))
	for i, b := range blocks {
		order[b.ID] = i
	}
	sort.SliceStable(m.found, func(i, j int) bool {
		a, b := m.found[i], m.found[j]
		if order[a.BlockID] != order[b.BlockID] {
			return order[a.BlockID] < order[b.BlockID]
		}
		return a.Offset < b.Offset
	})
	out.Suggestions = m.found
	return out
}

// --- json forms -------------------------------------------------------------

// suggestJSONMarkup binds a json form's fields to leaves of its template. The
// key is the name the template already uses, so an exact leaf match is not a
// guess; a leaf already claimed by another field is not offered twice.
func suggestJSONMarkup(fields []docautodom.Field, template []byte) (*docautodom.MarkupSuggestions, error) {
	parsed, err := platformdocauto.ParseJSONTemplate(template)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", docautodom.ErrInvalidInput, err)
	}
	out := &docautodom.MarkupSuggestions{
		Suggestions: []docautodom.MarkupSuggestion{},
		Placed:      []string{},
		Unresolved:  []string{},
	}
	leaves := parsed.ListPaths()
	taken := make(map[string]bool, len(leaves))
	for _, f := range fields {
		if f.Path != "" {
			out.Placed = append(out.Placed, f.Key)
			continue
		}
		leaf, ok := matchJSONLeaf(f, leaves, taken)
		if !ok {
			out.Unresolved = append(out.Unresolved, f.Key)
			continue
		}
		taken[leaf.Path] = true
		out.Suggestions = append(out.Suggestions, docautodom.MarkupSuggestion{
			FieldKey:   f.Key,
			Path:       leaf.Path,
			Snippet:    truncateRunes(strings.TrimSpace(leaf.Value), maxSuggestedSnippet),
			Reason:     docautodom.MarkupReasonPath,
			Confidence: suggestConfPath,
		})
	}
	return out, nil
}

// matchJSONLeaf picks the leaf named like the field: its key first, then its
// label, which is what a hand-written template tends to use.
func matchJSONLeaf(f docautodom.Field, leaves []platformdocauto.JSONLeaf, taken map[string]bool) (platformdocauto.JSONLeaf, bool) {
	key := strings.ToLower(strings.TrimSpace(f.Key))
	label := string(compactText(f.Label))
	var fallback platformdocauto.JSONLeaf
	found := false
	for _, leaf := range leaves {
		if taken[leaf.Path] {
			continue
		}
		tail := strings.ToLower(jsonLeafTail(leaf.Path))
		if key != "" && tail == key {
			return leaf, true
		}
		if label != "" && tail == label && !found {
			fallback, found = leaf, true
		}
	}
	return fallback, found
}

// jsonLeafTail is the last name of a path: "items[].price" reads as "price".
func jsonLeafTail(path string) string {
	tail := path
	if i := strings.LastIndex(tail, "."); i >= 0 {
		tail = tail[i+1:]
	}
	return strings.TrimSuffix(tail, "[]")
}

// --- helpers ----------------------------------------------------------------

// skipSuggestSeparators walks past what a label ends with: the colon, a dash,
// an equals sign and the spaces around them.
func skipSuggestSeparators(runes []rune, from int) int {
	for from < len(runes) {
		switch runes[from] {
		case ':', '：', '=', '–', '—', '-', ' ', '\t', '\u00a0':
			from++
			continue
		}
		break
	}
	return from
}

// suggestValueEnd returns where the value after a label stops: the end of the
// block, or the next label's separator, so "Итого: 100, НДС: 20" does not read
// as one value.
func suggestValueEnd(runes []rune, from int) int {
	for i := from; i < len(runes); i++ {
		if runes[i] == ':' || runes[i] == '：' {
			return i
		}
	}
	return len(runes)
}

// suggestHeadingMatches reports whether a cell's whole text is the label. Exact
// equality is the normal case; a longer heading is accepted when it starts with
// the label ("Номер товара" for "Номер"), because that is how templates name
// their columns and a five-rune minimum keeps short labels from swallowing them.
func suggestHeadingMatches(cell, label []rune) bool {
	if len(cell) == 0 || len(label) == 0 {
		return false
	}
	if string(cell) == string(label) {
		return true
	}
	if len(label) >= 5 && strings.HasPrefix(string(cell), string(label)) {
		return true
	}
	return len(cell) >= 5 && strings.HasPrefix(string(label), string(cell))
}

// cellsAfter returns the blocks that can hold the value of a heading cell.
func (m *suggestMatcher) cellsAfter(v *suggestBlock) []*suggestBlock {
	if loc := markupXlsxCellRE.FindStringSubmatch(v.block.ID); loc != nil {
		// A spreadsheet reads both ways: a heading above a column of values,
		// and a label in one cell with the value in the next.
		below := m.xlsxCellAt(loc[1], loc[2], atoiRunes(loc[3])+1)
		right := m.xlsxCellAt(loc[1], nextXlsxColumn(loc[2]), atoiRunes(loc[3]))
		candidates := []*suggestBlock{}
		if below != nil {
			candidates = append(candidates, below)
		}
		if right != nil {
			candidates = append(candidates, right)
		}
		return candidates
	}
	if v.block.Table == "" || v.block.Row == "" {
		return nil
	}
	// A docx table row below the heading, same column: the cell to the right of
	// a heading is another heading.
	col := markupDocxCellRE.FindStringSubmatch(v.block.ID)
	row := markupDocxRowRE.FindStringSubmatch(v.block.Row)
	if col == nil || row == nil {
		return nil
	}
	want := row[1] + itoa(atoiRunes(row[2])+1)
	for _, other := range m.views {
		if other.block.Row != want || other.block.Table != v.block.Table {
			continue
		}
		if c := markupDocxCellRE.FindStringSubmatch(other.block.ID); c != nil && c[1] == col[1] {
			return []*suggestBlock{other}
		}
	}
	return nil
}

func (m *suggestMatcher) xlsxCellAt(sheet, column string, row int) *suggestBlock {
	if row <= 0 {
		return nil
	}
	return m.byID[sheet+"!"+column+itoa(row)]
}

// nextXlsxColumn shifts a column letter by one: "B" becomes "C", "AZ" becomes
// "BA".
func nextXlsxColumn(column string) string {
	runes := []rune(column)
	for i := len(runes) - 1; i >= 0; i-- {
		if runes[i] < 'Z' {
			runes[i]++
			return string(runes[:i+1]) + strings.Repeat("A", len(runes)-i-1)
		}
	}
	return "A" + string(runes)
}

// repeatRowOf is the block id that has to become a group's row: docx names the
// row itself, a spreadsheet names a cell and derives the row from it.
func repeatRowOf(b platformdocauto.Block) string {
	if b.Row != "" {
		return b.Row
	}
	if b.Sheet != "" && b.Cell != "" {
		return b.ID
	}
	return ""
}

func atoiRunes(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return n
		}
		n = n*10 + int(r-'0')
	}
	return n
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf []rune
	for n > 0 {
		buf = append([]rune{rune('0' + n%10)}, buf...)
		n /= 10
	}
	return string(buf)
}

// --- service ----------------------------------------------------------------

// SuggestFormMarkup implements docautodom.Service: what the system can place
// by itself in this form's template. It reads the form and writes nothing.
func (s *Service) SuggestFormMarkup(ctx context.Context, projectID, formID uuid.UUID) (*docautodom.MarkupSuggestions, error) {
	form, err := s.repo.GetForm(ctx, projectID, formID)
	if err != nil {
		return nil, err
	}
	if !form.OutputFormat.NeedsTemplate() {
		if len(form.JSONTemplate) == 0 {
			return nil, docautodom.ErrTemplateMissing
		}
		return suggestJSONMarkup(form.Fields, form.JSONTemplate)
	}
	if !platformdocauto.MarkupSupported(form.OutputFormat) {
		return nil, fmt.Errorf("%w: %s forms have no template to mark up", docautodom.ErrInvalidInput, form.OutputFormat)
	}
	if form.TemplateFileID == nil {
		return nil, docautodom.ErrTemplateMissing
	}
	data, err := s.readArtifact(ctx, *form.TemplateFileID)
	if err != nil {
		return nil, err
	}
	blocks, err := platformdocauto.Blocks(form.OutputFormat, data)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", docautodom.ErrInvalidInput, err)
	}
	return suggestMarkup(form.Fields, blocks), nil
}

// ApplyMarkupSuggestions implements docautodom.Service: the suggestions the
// user accepted become the template, in one pass and one stored artifact.
//
// fieldKeys selects; an empty list accepts everything the matcher found, which
// is the "mark what you can" button. A key the matcher no longer produces is
// skipped rather than failing the batch: the preview and the template can drift
// apart between two tabs, and the fields that did match are still worth writing.
func (s *Service) ApplyMarkupSuggestions(ctx context.Context, projectID, formID, actorID uuid.UUID, fieldKeys []string) (*docautodom.Form, error) {
	form, err := s.repo.GetForm(ctx, projectID, formID)
	if err != nil {
		return nil, err
	}
	want := make(map[string]bool, len(fieldKeys))
	for _, key := range fieldKeys {
		if key = strings.TrimSpace(key); key != "" {
			want[key] = true
		}
	}
	accept := func(key string) bool { return len(want) == 0 || want[key] }

	if !form.OutputFormat.NeedsTemplate() {
		suggestions, err := suggestJSONMarkup(form.Fields, form.JSONTemplate)
		if err != nil {
			return nil, err
		}
		applied := 0
		for _, s := range suggestions.Suggestions {
			if !accept(s.FieldKey) {
				continue
			}
			if err := bindJSONFieldPath(form, s.FieldKey, s.Path); err != nil {
				return nil, err
			}
			applied++
		}
		if applied == 0 {
			return form, nil
		}
		if err := s.repo.UpdateForm(ctx, form); err != nil {
			return nil, err
		}
		return form, nil
	}

	if !platformdocauto.MarkupSupported(form.OutputFormat) {
		return nil, fmt.Errorf("%w: %s forms have no template to mark up", docautodom.ErrInvalidInput, form.OutputFormat)
	}
	if form.TemplateFileID == nil {
		return nil, docautodom.ErrTemplateMissing
	}
	data, err := s.readArtifact(ctx, *form.TemplateFileID)
	if err != nil {
		return nil, err
	}
	blocks, err := platformdocauto.Blocks(form.OutputFormat, data)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", docautodom.ErrInvalidInput, err)
	}
	suggestions := suggestMarkup(form.Fields, blocks)

	byKey := make(map[string]docautodom.Field, len(form.Fields))
	for _, f := range form.Fields {
		byKey[f.Key] = f
	}
	var edits []platformdocauto.TokenEdit
	type repeatEdit struct{ row, group string }
	var repeats []repeatEdit
	seenRepeat := make(map[string]bool)
	for _, suggestion := range suggestions.Suggestions {
		if !accept(suggestion.FieldKey) {
			continue
		}
		field, ok := byKey[suggestion.FieldKey]
		if !ok {
			continue
		}
		edits = append(edits, platformdocauto.TokenEdit{
			BlockID: suggestion.BlockID,
			Offset:  suggestion.Offset,
			Length:  suggestion.Length,
			Token:   field.Token(),
		})
		if suggestion.Repeat != "" && !seenRepeat[suggestion.Repeat+"/"+suggestion.RepeatRow] {
			seenRepeat[suggestion.Repeat+"/"+suggestion.RepeatRow] = true
			repeats = append(repeats, repeatEdit{row: suggestion.RepeatRow, group: suggestion.Repeat})
		}
	}
	if len(edits) == 0 {
		return form, nil
	}

	out, err := platformdocauto.InsertTokens(form.OutputFormat, data, edits)
	if err != nil {
		return nil, markupError(err)
	}
	for _, rep := range repeats {
		if !fieldKeyRE.MatchString(rep.group) {
			continue
		}
		next, err := platformdocauto.MarkRepeat(form.OutputFormat, out, rep.row, rep.group)
		if err != nil {
			// The row is gone or was never a row: the values still belong where
			// they were put, and the group can be marked in one click.
			continue
		}
		out = next
		if !hasRepeat(form, rep.group) {
			form.Repeats = append(form.Repeats, docautodom.Repeat{Name: rep.group, Label: rep.group})
		}
	}
	return s.saveTemplate(ctx, actorID, form, out)
}

// bindJSONFieldPath points a field at a path of the JSON template, the way the
// editor's manual binding does: the same validation, the same group derived
// from a path that crosses an array.
func bindJSONFieldPath(form *docautodom.Form, fieldKey, path string) error {
	path = strings.TrimSpace(path)
	var field *docautodom.Field
	for i := range form.Fields {
		if form.Fields[i].Key == strings.TrimSpace(fieldKey) {
			field = &form.Fields[i]
			break
		}
	}
	if field == nil {
		return fmt.Errorf("%w: unknown field %q", docautodom.ErrInvalidInput, fieldKey)
	}
	if path == "" {
		// Unbinding: the editor clears a field the same way it sets one.
		field.Path = ""
		field.Repeat = ""
		return nil
	}
	if err := platformdocauto.ValidateJSONPath(path); err != nil {
		return fmt.Errorf("%w: %v", docautodom.ErrInvalidInput, err)
	}
	if len(form.JSONTemplate) > 0 {
		missing, err := platformdocauto.MissingJSONPaths(form.JSONTemplate, []docautodom.Field{{Key: field.Key, Path: path}})
		if err != nil {
			return fmt.Errorf("%w: %v", docautodom.ErrInvalidInput, err)
		}
		if len(missing) > 0 {
			return fmt.Errorf("%w: the JSON template has no path %q", docautodom.ErrInvalidInput, path)
		}
	}
	field.Path = path
	field.Repeat = ""
	if group := platformdocauto.JSONGroupPath(path); group != "" {
		name := jsonRepeatName(group)
		field.Repeat = name
		registerJSONRepeat(form, name, group)
	}
	return nil
}
