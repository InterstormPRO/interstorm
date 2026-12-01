package docauto

import "github.com/google/uuid"

// Visual markup of a docx/xlsx template (the Studio page).
//
// The map below is what the editor draws: every addressable piece of the
// template in body order, the tokens already written into it, the repeating
// group its row belongs to, and — when the template could be rendered to PDF
// and matched against its text layer — the box it occupies on the page. A
// block without a box is shown in the structure tree instead, which is the
// fallback for scans-as-templates, symbol fonts and templates whose preview
// could not be produced.

// MarkupRect is a block's box in PDF points with the origin at the page's
// bottom-left, exactly as the text layer reports it. The canvas flips it
// against the page height pdf.js measured, so the editor never has to guess a
// page size the recogniser did not report.
type MarkupRect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// MarkupBlock is one addressable piece of a template.
type MarkupBlock struct {
	// ID is the address the editor sends back: "p:12", "tbl:3/r:2/c:1/p:0"
	// for docx, "Sheet1!B7" for xlsx.
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Text string `json:"text"`

	// Table and Row identify the containing table row; RowIndex is the 1-based
	// spreadsheet row of a cell. The editor turns a row into a repeating group.
	Table    string `json:"table,omitempty"`
	Row      string `json:"row,omitempty"`
	RowIndex int    `json:"row_index,omitempty"`

	// Sheet and Cell are an xlsx cell block's address.
	Sheet string `json:"sheet,omitempty"`
	Cell  string `json:"cell,omitempty"`

	// Repeat is the group whose markers this block's row carries.
	Repeat string `json:"repeat,omitempty"`

	// Tokens are the placeholders already written into the block, repeat
	// markers included.
	Tokens []string `json:"tokens,omitempty"`

	// Page is one-based; Rect is nil when the block could not be placed.
	Page int         `json:"page,omitempty"`
	Rect *MarkupRect `json:"rect,omitempty"`
}

// MarkupMap is the Studio's view of one form's template.
type MarkupMap struct {
	Format OutputFormat  `json:"output_format"`
	Blocks []MarkupBlock `json:"blocks"`

	// Fields and Repeats repeat the draft's definition so the editor can
	// render the field panel without a second request.
	Fields  []Field  `json:"fields"`
	Repeats []Repeat `json:"repeats"`

	// Preview says the rendered PDF is available at the form's markup preview
	// route; Aligned says the blocks carry boxes. Without a preview the editor
	// works in the structure tree alone.
	Preview bool `json:"preview"`
	Aligned bool `json:"aligned"`
}

// MarkupTokenEdit writes one field's placeholder over a text selection of a
// block. Offset and Length count runes in MarkupBlock.Text, because the editor
// works with JavaScript string positions.
type MarkupTokenEdit struct {
	FieldKey string `json:"field_key"`
	BlockID  string `json:"block_id"`
	Offset   int    `json:"offset"`
	Length   int    `json:"length"`
}

// MarkupJSONBinding points a field at a path of the form's JSON template.
type MarkupJSONBinding struct {
	FieldKey string `json:"field_key"`
	Path     string `json:"path"`
}

// MarkupRepeatEdit marks (or unmarks) a template row as a repeating group.
type MarkupRepeatEdit struct {
	Group   string `json:"group"`
	BlockID string `json:"block_id"`
}

// Markup reasons name the rule that found a place for a field. They are stable
// identifiers, not text: the editor turns them into a sentence the user can
// check the guess against.
const (
	// MarkupReasonMask: the field's own mask or search pattern hit the text.
	MarkupReasonMask = "mask"
	// MarkupReasonBlank: a blank ("____", "00.00.0000") sits after the label.
	MarkupReasonBlank = "blank"
	// MarkupReasonLabel: the block reads "<метка>: значение".
	MarkupReasonLabel = "label"
	// MarkupReasonColumn: a table header cell is named like the field.
	MarkupReasonColumn = "column"
	// MarkupReasonShape: a date-shaped run, the only one in the template.
	MarkupReasonShape = "shape"
	// MarkupReasonPath: a leaf of the JSON template named like the field's key.
	MarkupReasonPath = "path"
)

// MarkupSuggestion is one field the system found a place for in the template,
// without a model and without a vision system: masks, search patterns and the
// labels the form already carry, matched against the template's own text.
//
// Offset and Length count runes in MarkupBlock.Text, exactly like
// MarkupTokenEdit, so an accepted suggestion is written by the same code a
// hand-made selection uses and leaves nothing behind that a manual mark would
// not have produced.
type MarkupSuggestion struct {
	FieldKey string `json:"field_key"`
	BlockID  string `json:"block_id"`
	Offset   int    `json:"offset"`
	Length   int    `json:"length"`

	// Snippet is the template text the suggestion points at: the user judges the
	// guess by reading it, not by finding the block on the page.
	Snippet string `json:"snippet,omitempty"`
	Reason  string `json:"reason"`
	// Confidence ranks the guesses, 90 being a mask hit and 55 a shape match.
	// It is reported so the editor can show the unsure ones apart, never so it
	// can apply them on its own.
	Confidence int `json:"confidence"`

	// Repeat is the group the field belongs to and RepeatRow the template row
	// that has to become it: a positions table gets its tokens and its group in
	// one accepted action instead of two.
	Repeat    string `json:"repeat,omitempty"`
	RepeatRow string `json:"repeat_row,omitempty"`

	// Path is set instead of BlockID for a json form, which has no tokens: the
	// suggestion then binds the field to a leaf of the JSON template.
	Path string `json:"path,omitempty"`
}

// MarkupSuggestions is the preview the editor shows before anything is written.
// The three lists together are the honest answer to "how much did you figure
// out": a form with eleven fields reads as "placed 7, 2 already marked, 4 left".
type MarkupSuggestions struct {
	Suggestions []MarkupSuggestion `json:"suggestions"`
	// Placed lists the fields whose placeholder is in the template already.
	Placed []string `json:"placed"`
	// Unresolved lists the fields nothing matched, in form order.
	Unresolved []string `json:"unresolved"`
}

// MarkupPreview is a rendered template: the PDF the canvas shows plus the name
// and type it is served under.
type MarkupPreview struct {
	FileName    string
	ContentType string
	Data        []byte
}

// MarkupFileID is the object-store identity of the template a markup edit
// works against; nil for a form without one.
func (f *Form) MarkupSourceID() *uuid.UUID {
	if f.TemplateFileID != nil {
		return f.TemplateFileID
	}
	return f.SourceFileID
}
