// Visual template markup: the file-level half of the Studio editor.
//
// A user marks a template by selecting text in the preview and naming the field
// that belongs there; the editor then asks this package to write the field's
// placeholder into the OOXML at that position. Two properties matter:
//
//   - Only the selected text changes. Every other zip entry, and every other
//     run in the paragraph, stays byte-identical, so a marked template still
//     opens in Word/Excel exactly like the uploaded one.
//   - The markup is ordinary {{key}} text. The filler keeps working unchanged on
//     a marked template, and a template marked in Word by hand is understood by
//     the editor without a second format.
//
// Blocks are addressed by stable ids the editor can round-trip: a body
// paragraph is "p:12", a paragraph inside a table is "tbl:3/r:2/c:1/p:0", an
// xlsx cell is "Sheet1!B7" and a whole table row is "tbl:3/r:2".
package docauto

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
)

// Markup errors. The API maps them to 4xx responses: they describe a request
// the user can fix in the editor, not a server fault.
var (
	// ErrBlockNotFound means the editor's block id no longer matches the
	// template: the file was re-uploaded or reset while the page was open.
	ErrBlockNotFound = errors.New("template block not found")
	// ErrTokenNotFound means a token the editor asked to remove is not in the
	// template. Most often it was already removed in another tab.
	ErrTokenNotFound = errors.New("template token not found")
	// ErrCellHasFormula refuses to write into a formula cell: the formula owns
	// the cell's value, so a typed token would either be overwritten on open or
	// break the formula.
	ErrCellHasFormula = errors.New("cell holds a formula")
	// ErrBlockNotSelected means the selection spans nothing writable.
	ErrBlockNotSelected = errors.New("the selection is outside the template text")
)

// BlockKind distinguishes the template pieces the editor can mark.
type BlockKind string

// Block kinds.
const (
	BlockParagraph BlockKind = "paragraph"
	BlockCell      BlockKind = "cell"
)

// Rect is a block's box in PDF points, in the text layer's coordinates (the
// origin is the page's bottom-left), so nothing here has to know a page size.
// A block without a rectangle could not be matched to the PDF text (an
// image-only page, a symbol font): the editor shows it in the structure tree
// instead of highlighting it on the page.
type Rect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// Block is one addressable piece of a template: a paragraph (docx) or a cell
// (xlsx). Text is what the editor highlights and what offsets in TokenEdit
// count against.
type Block struct {
	ID   string    `json:"id"`
	Kind BlockKind `json:"kind"`
	Text string    `json:"text"`

	// Table and Row identify the containing table row; the editor uses Row to
	// make the whole row a repeating group.
	Table string `json:"table,omitempty"`
	Row   string `json:"row,omitempty"`

	// Sheet and Cell are the xlsx address of a cell block.
	Sheet string `json:"sheet,omitempty"`
	Cell  string `json:"cell,omitempty"`
	// RowIndex is the 1-based spreadsheet row, used to mark a repeating row.
	RowIndex int `json:"row_index,omitempty"`

	// Repeat is the repeating group this block already belongs to, if its row
	// carries the group's markers.
	Repeat string `json:"repeat,omitempty"`
	// Tokens are the placeholders already written into the block.
	Tokens []string `json:"tokens,omitempty"`

	// Page and Rect are filled in by the document-map layer once the template
	// is rendered to PDF; both stay empty in structural mode.
	Page int   `json:"page,omitempty"`
	Rect *Rect `json:"rect,omitempty"`
}

// TokenEdit writes one token over a text selection of a block. Offset and
// Length count runes in Block.Text, not bytes, because the editor works with
// JavaScript string positions.
type TokenEdit struct {
	BlockID string
	Offset  int
	Length  int
	Token   string
}

// MarkupSupported reports whether the format's template can be marked up.
func MarkupSupported(format docautodom.OutputFormat) bool {
	return format == docautodom.FormatDOCX || format == docautodom.FormatXLSX
}

// templateTokenRE matches {{key}} placeholders. Repeat markers ({{#group}} and
// {{/group}}) match too; callers that list field tokens filter them out.
var templateTokenRE = regexp.MustCompile(`\{\{([^{}]+)\}\}`)

// RepeatMarkerPrefix starts a repeating group's marker token.
const RepeatMarkerPrefix = "#"

// RepeatMarkerEndPrefix closes a repeating group's marker token.
const RepeatMarkerEndPrefix = "/"

// RepeatOpenToken is the token that starts a repeating row.
func RepeatOpenToken(group string) string { return "{{" + RepeatMarkerPrefix + group + "}}" }

// RepeatCloseToken is the token that ends a repeating row.
func RepeatCloseToken(group string) string { return "{{" + RepeatMarkerEndPrefix + group + "}}" }

// ValidateToken rejects tokens that would produce an unreadable template.
// Keeping the shape strict means an existing {{key}} in a template is always
// recognised as either a field or a repeat marker, never as stray text.
func ValidateToken(token string) error {
	m := templateTokenRE.FindStringSubmatch(token)
	if m == nil || m[0] != token {
		return fmt.Errorf("%w: %q is not a {{token}}", docautodom.ErrInvalidInput, token)
	}
	name := strings.TrimSpace(m[1])
	if name == "" {
		return fmt.Errorf("%w: the token name is empty", docautodom.ErrInvalidInput)
	}
	if strings.ContainsAny(name, "{}") {
		return fmt.Errorf("%w: the token name contains braces", docautodom.ErrInvalidInput)
	}
	return nil
}

// BlockTokens lists the field tokens in a block's text, in order. Repeat
// markers are left out: they describe the row, not a value.
func BlockTokens(text string) []string {
	var tokens []string
	for _, m := range templateTokenRE.FindAllStringSubmatch(text, -1) {
		name := strings.TrimSpace(m[1])
		if strings.HasPrefix(name, RepeatMarkerPrefix) || strings.HasPrefix(name, RepeatMarkerEndPrefix) {
			continue
		}
		tokens = append(tokens, m[0])
	}
	return tokens
}

// Blocks lists the template's addressable pieces in body order. It is the
// structural view the editor falls back to when a block cannot be placed on the
// page, and the source of the geometry-free map in tests.
func Blocks(format docautodom.OutputFormat, data []byte) ([]Block, error) {
	switch format {
	case docautodom.FormatDOCX:
		part, err := readArchivePart(data, docxBodyPart)
		if err != nil {
			return nil, err
		}
		return docxBlocks(part), nil
	case docautodom.FormatXLSX:
		book, err := parseWorkbook(data)
		if err != nil {
			return nil, err
		}
		return book.blocks()
	default:
		return nil, fmt.Errorf("%w: %q has no template to mark up", docautodom.ErrInvalidInput, format)
	}
}

// InsertToken writes a token over a selection of a block.
func InsertToken(format docautodom.OutputFormat, data []byte, edit TokenEdit) ([]byte, error) {
	if err := ValidateToken(edit.Token); err != nil {
		return nil, err
	}
	switch format {
	case docautodom.FormatDOCX:
		return rewriteArchivePart(data, docxBodyPart, func(part []byte) ([]byte, error) {
			return docxInsertToken(part, edit)
		})
	case docautodom.FormatXLSX:
		return xlsxInsertToken(data, edit)
	default:
		return nil, fmt.Errorf("%w: %q has no template to mark up", docautodom.ErrInvalidInput, format)
	}
}

// InsertTokens writes several placeholders in one pass over the template.
//
// The Studio's "mark whatever you can find" produces a batch, and a batch sent
// through InsertToken one request at a time would both re-render the file per
// field and shift every offset that follows the first insert inside a block.
// Edits are therefore applied per block from the last selection to the first,
// which keeps the offsets the editor reported valid, and an edit that overlaps
// one already accepted in the same block is dropped instead of cutting the
// text in half. Nothing is written when any edit fails, so a batch is atomic
// from the caller's point of view: it either produced a new template or left
// the form exactly as it was.
func InsertTokens(format docautodom.OutputFormat, data []byte, edits []TokenEdit) ([]byte, error) {
	if len(edits) == 0 {
		return data, nil
	}
	out := data
	for _, edit := range planTokenEdits(edits) {
		next, err := InsertToken(format, out, edit)
		if err != nil {
			return nil, err
		}
		out = next
	}
	return out, nil
}

// planTokenEdits orders a batch for application and resolves conflicts. Which
// edit wins an overlap is decided in the order the caller gave — that is the
// form's own field order, or the order the editor listed the selections in —
// and only the application order is reversed, so the offsets stay valid.
func planTokenEdits(edits []TokenEdit) []TokenEdit {
	byBlock := make(map[string][]TokenEdit)
	var order []string
	for _, edit := range edits {
		if _, seen := byBlock[edit.BlockID]; !seen {
			order = append(order, edit.BlockID)
		}
		byBlock[edit.BlockID] = append(byBlock[edit.BlockID], edit)
	}
	var plan []TokenEdit
	for _, blockID := range order {
		group := byBlock[blockID]
		var taken [][2]int
		accepted := make([]TokenEdit, 0, len(group))
		for _, edit := range group {
			start, length := edit.Offset, edit.Length
			if start < 0 || length < 0 {
				continue
			}
			end := start + length
			overlap := false
			for _, other := range taken {
				// A zero-length insert is a point: two of them at the same
				// position would write one token over the other.
				if start < other[1] && other[0] < end || length == 0 && start == other[0] {
					overlap = true
					break
				}
			}
			if overlap {
				continue
			}
			taken = append(taken, [2]int{start, end})
			accepted = append(accepted, edit)
		}
		sort.SliceStable(accepted, func(i, j int) bool { return accepted[i].Offset > accepted[j].Offset })
		plan = append(plan, accepted...)
	}
	return plan
}

// RemoveToken deletes every occurrence of a token from the template text,
// wherever it sits. The editor calls it when a field is unbound; it also cleans
// a token a user typed by hand in the wrong place.
func RemoveToken(format docautodom.OutputFormat, data []byte, token string) ([]byte, error) {
	switch format {
	case docautodom.FormatDOCX:
		var removed bool
		out, err := rewriteArchivePart(data, docxBodyPart, func(part []byte) ([]byte, error) {
			next, ok := docxRemoveToken(part, token)
			removed = removed || ok
			return next, nil
		})
		if err != nil {
			return nil, err
		}
		if !removed {
			return nil, fmt.Errorf("%w: %s", ErrTokenNotFound, token)
		}
		return out, nil
	case docautodom.FormatXLSX:
		return xlsxRemoveToken(data, token)
	default:
		return nil, fmt.Errorf("%w: %q has no template to mark up", docautodom.ErrInvalidInput, format)
	}
}

// MarkRepeat turns a table row (docx) or a spreadsheet row (xlsx) into a
// repeating group: the filler duplicates the row once per extracted record and
// drops it when the scan produced none.
func MarkRepeat(format docautodom.OutputFormat, data []byte, blockID, group string) ([]byte, error) {
	if strings.TrimSpace(group) == "" {
		return nil, fmt.Errorf("%w: the repeat group has no name", docautodom.ErrInvalidInput)
	}
	if err := ValidateToken(RepeatOpenToken(group)); err != nil {
		return nil, err
	}
	switch format {
	case docautodom.FormatDOCX:
		return rewriteArchivePart(data, docxBodyPart, func(part []byte) ([]byte, error) {
			return docxMarkRepeat(part, blockID, group)
		})
	case docautodom.FormatXLSX:
		return xlsxMarkRepeat(data, blockID, group)
	default:
		return nil, fmt.Errorf("%w: %q has no template to mark up", docautodom.ErrInvalidInput, format)
	}
}

// UnmarkRepeat removes a repeating group's markers from the template.
func UnmarkRepeat(format docautodom.OutputFormat, data []byte, group string) ([]byte, error) {
	var firstErr error
	out := data
	for _, token := range []string{RepeatOpenToken(group), RepeatCloseToken(group)} {
		next, err := RemoveToken(format, out, token)
		if errors.Is(err, ErrTokenNotFound) {
			continue
		}
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		out = next
	}
	if firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

// --- archive helpers ----------------------------------------------------------

// readArchivePart returns one entry of a zip package.
func readArchivePart(data []byte, name string) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("%w: not a zip package: %v", docautodom.ErrInvalidInput, err)
	}
	for _, f := range zr.File {
		if f.Name != name {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("docauto: open %s: %w", name, err)
		}
		defer rc.Close()
		part, err := io.ReadAll(rc)
		if err != nil {
			return nil, fmt.Errorf("docauto: read %s: %w", name, err)
		}
		return part, nil
	}
	return nil, fmt.Errorf("%w: the package has no %s", docautodom.ErrInvalidInput, name)
}

// rewriteArchivePart replaces one entry of a zip package and copies every other
// entry through untouched. Markup must never change what it did not edit: the
// produced template is opened in a desktop editor right after saving.
func rewriteArchivePart(data []byte, name string, rewrite func([]byte) ([]byte, error)) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("%w: not a zip package: %v", docautodom.ErrInvalidInput, err)
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	found := false
	for _, f := range zr.File {
		if !safeArchiveName(f.Name) {
			return nil, fmt.Errorf("%w: archive entry %q has an unsafe path", docautodom.ErrInvalidInput, f.Name)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("docauto: open %s: %w", f.Name, err)
		}
		content, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			return nil, fmt.Errorf("docauto: read %s: %w", f.Name, err)
		}
		if f.Name == name {
			found = true
			content, err = rewrite(content)
			if err != nil {
				return nil, err
			}
		}
		hdr := f.FileHeader
		hdr.Method = zip.Deflate
		w, err := zw.CreateHeader(&hdr)
		if err != nil {
			return nil, fmt.Errorf("docauto: write %s: %w", f.Name, err)
		}
		if _, err := w.Write(content); err != nil {
			return nil, fmt.Errorf("docauto: write %s: %w", f.Name, err)
		}
	}
	if !found {
		return nil, fmt.Errorf("%w: the package has no %s", docautodom.ErrInvalidInput, name)
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("docauto: close archive: %w", err)
	}
	return out.Bytes(), nil
}
